package tenancy

import (
	"context"
	"fmt"

	laravel "go.laravel.com"
)

// Go runs fn in the background, bound to the tenant ctx carries, for the
// in-process work that does not need to survive a restart: cache warming,
// counters, statistics, activity logs, fan-out to other listeners. The work
// runs in a goroutine of its own, detached from the request's cancellation
// and from the enclosing transaction, which must have committed first; a
// panic inside it is recovered, and an error it returns is reported with the
// work's name and the tenant's id. Shutdown waits for the work up to the
// server's shutdown timeout, then cuts it off.
//
// Call it from a request handler with the request, or from any context that
// carries the application:
//
//	tenancy.Go(r, "warm-search-index", func(ctx context.Context) error {
//		return search.Index(ctx, course)
//	})
//
// A context that carries no tenant runs the work on the platform connection.
// Work that must survive a restart or a deploy, or that has an external
// effect that may not be lost, belongs on the queue instead (port notes §7,
// "Durable or in-process").
func Go(ctx context.Context, name string, fn func(ctx context.Context) error) {
	tenant, hasTenant := From(ctx)

	laravel.Background(ctx, func(ctx context.Context) error {
		err := run(tenant, hasTenant, fn)(ctx)
		if err != nil {
			return fmt.Errorf("tenancy: background %s%s: %w", name, tenantLabel(tenant, hasTenant), err)
		}

		return nil
	})
}

// run returns fn bound to tenant, or to the platform connection when ctx
// carries no tenant. A panic inside fn becomes an error here, not in the
// framework's background runner, so the report names the work and the
// tenant; an error value keeps its identity, so errors.Is still matches it.
func run(tenant Tenant, hasTenant bool, fn func(ctx context.Context) error) func(ctx context.Context) error {
	return func(ctx context.Context) (err error) {
		defer func() {
			if recovered := recover(); recovered != nil {
				if asError, ok := recovered.(error); ok {
					err = asError
				} else {
					err = fmt.Errorf("panic: %v", recovered)
				}
			}
		}()

		if hasTenant {
			return Run(ctx, tenant, fn)
		}

		return fn(ctx)
	}
}

// tenantLabel returns the " (tenant <id>)" suffix an error report carries,
// or the empty string for work that runs on the platform connection.
func tenantLabel(tenant Tenant, hasTenant bool) string {
	if !hasTenant {
		return ""
	}

	return fmt.Sprintf(" (tenant %d)", tenant.ID)
}