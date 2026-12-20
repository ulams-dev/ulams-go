package tenancy

import (
	"context"
	"errors"
	"fmt"

	"go.laravel.com/model"
)

// Run runs fn with a context bound to tenant: queries, models and transactions
// made with that context run on the tenant's database, and tenancy.From reports
// the tenant. Jobs, console commands and the scheduler use it to do their work
// on one tenant; the ctx it receives must carry the application, so the pools
// service can be found.
func Run(ctx context.Context, tenant Tenant, fn func(ctx context.Context) error) error {
	ctx = context.WithValue(ctx, contextKey{}, tenant)
	// The tenant's id travels as a hidden context value, so a job dispatched
	// from inside Run carries the tenant to the worker, which binds it with
	// the Bind middleware.
	ctx = withTenantID(ctx, tenant)

	bound, err := PoolsFrom(ctx).Connection(ctx, tenant)
	if err != nil {
		return err
	}

	return fn(bound)
}

// Each runs fn for every active tenant, one after another, each with a context
// bound to that tenant. An error in one tenant does not stop the others: Each
// collects the errors, labels them with the tenant, and returns them joined.
// The ctx it receives must carry the platform connection, so the tenants table
// is read from the platform database, and the application, so the pools service
// can be found.
func Each(ctx context.Context, fn func(ctx context.Context, tenant Tenant) error) error {
	tenants, err := model.Query[Tenant]().
		WhereEq("status", StatusActive).
		OrderBy("id").
		Get(ctx)
	if err != nil {
		return err
	}

	var errs []error
	for _, tenant := range tenants {
		if err := Run(ctx, tenant, func(ctx context.Context) error {
			return fn(ctx, tenant)
		}); err != nil {
			errs = append(errs, fmt.Errorf("tenant %s: %w", tenant.Slug, err))
		}
	}

	return errors.Join(errs...)
}