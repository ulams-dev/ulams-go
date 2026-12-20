package tenancy

import (
	"context"

	"go.laravel.com/log"
	"go.laravel.com/model"
	"go.laravel.com/queue"
)

// TenantIDKey is the key the tenant id travels under: a hidden context value
// the queue's payload carries from the dispatching context into every job
// dispatched inside a tenant context. The Identify middleware and Run store
// it; the Bind middleware reads it. Nothing else should use the key directly.
const TenantIDKey = "ulams.tenant_id"

// withTenantID returns ctx carrying the tenant's id as a hidden value: out of
// its log lines, but into every job dispatched from it. The queue stores the
// hidden values of the dispatching context in the job's payload and restores
// them into the job's context, so a job dispatched from a tenant request or
// from inside Run carries the tenant to the worker.
func withTenantID(ctx context.Context, tenant Tenant) context.Context {
	return log.WithHidden(ctx, TenantIDKey, tenant.ID)
}

// Bind is the tenancy job middleware. A job dispatched inside a tenant
// context carries the tenant's id in its payload; Bind reads that id, loads
// the tenant from the platform database, and runs the rest of the job on the
// tenant's database, so the job's handler sees the tenant's data and writes
// to the tenant's database.
//
// A job dispatched without a tenant carries no id and runs on the platform
// connection. A job whose context is already bound to a tenant — a
// synchronous dispatch from a tenant request — runs as it is.
//
// Add it to a job's middleware to make the job tenant-aware:
//
//	func (j ProcessBookmark) Middleware() []queue.Middleware {
//		return []queue.Middleware{tenancy.Bind}
//	}
var Bind queue.Middleware = func(ctx context.Context, next func(ctx context.Context) error) error {
	if _, ok := From(ctx); ok {
		// Already bound: a synchronous dispatch from a tenant context.
		return next(ctx)
	}

	id, ok := log.Hidden[int64](ctx, TenantIDKey)
	if !ok {
		// A platform job: it runs on the platform connection.
		return next(ctx)
	}

	tenant, err := model.Find[Tenant](ctx, id)
	if err != nil {
		return err
	}

	return Run(ctx, tenant, next)
}