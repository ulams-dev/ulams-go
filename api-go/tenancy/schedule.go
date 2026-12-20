package tenancy

import "context"

// Schedule returns fn as a scheduled function: when the scheduler runs it, fn
// runs once per active tenant, each with a context bound to that tenant's
// database. An error in one tenant does not stop the others: Schedule returns
// the errors joined and labelled with the tenant, as Each does.
//
// Pass the result to the scheduler:
//
//	s.Call("demo-reset", tenancy.Schedule(resetDemo)).DailyAt("03:00")
//
// The context the scheduler passes must carry the platform connection, so the
// tenants table is read from the platform database, and the application, so
// the tenant pools can be found.
func Schedule(fn func(ctx context.Context, tenant Tenant) error) func(ctx context.Context) error {
	return func(ctx context.Context) error {
		return Each(ctx, fn)
	}
}