package tenancy

import (
	"context"
	"errors"
	"sync"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/model"
)

// cacheTTL is how long a resolved tenant stays in the registry's memory. The
// PHP application re-reads the domain registry on every request; the Go port
// reads the platform database, so it caches the answer briefly instead.
const cacheTTL = time.Minute

// Registry resolves hosts to tenants from the platform database's tenants
// table, caching each resolved tenant in memory for cacheTTL. It is safe for
// concurrent use.
type Registry struct {
	mu      sync.Mutex
	entries map[string]registryEntry
	ttl     time.Duration
	now     func() time.Time
}

type registryEntry struct {
	tenant  Tenant
	expires time.Time
}

// NewRegistry returns an empty registry.
func NewRegistry() *Registry {
	return &Registry{
		entries: map[string]registryEntry{},
		ttl:     cacheTTL,
		now:     time.Now,
	}
}

// Lookup returns the tenant whose api, front or admin host equals host. The
// answer is cached for cacheTTL; Forget drops it early. A host no tenant
// owns is not cached, so a tenant provisioned under it is found on the next
// request.
func (reg *Registry) Lookup(ctx context.Context, host string) (Tenant, bool, error) {
	if host == "" {
		return Tenant{}, false, nil
	}

	reg.mu.Lock()
	entry, cached := reg.entries[host]
	reg.mu.Unlock()
	if cached && reg.now().Before(entry.expires) {
		return entry.tenant, true, nil
	}

	tenant, found, err := loadTenant(ctx, host)
	if err != nil {
		return Tenant{}, false, err
	}

	if found {
		reg.mu.Lock()
		reg.entries[host] = registryEntry{tenant: tenant, expires: reg.now().Add(reg.ttl)}
		reg.mu.Unlock()
	}

	return tenant, found, nil
}

// Forget drops host from the cache, so the next Lookup reads the database
// again. The platform API calls it after it changes a tenant's hosts or
// status.
func (reg *Registry) Forget(host string) {
	reg.mu.Lock()
	delete(reg.entries, host)
	reg.mu.Unlock()
}

// loadTenant reads the tenant that owns host from the platform database. The
// ctx must carry the platform connection: after the Identify middleware binds
// a tenant's connection to a request, code holding that request must not call
// Lookup with it (task 000040 binds connections after resolution).
func loadTenant(ctx context.Context, host string) (Tenant, bool, error) {
	tenant, err := model.Query[Tenant]().
		WhereGroup(func(q *model.Builder[Tenant]) *model.Builder[Tenant] {
			return q.WhereEq("api_host", host).
				OrWhereEq("front_host", host).
				OrWhereEq("admin_host", host)
		}).
		First(ctx)
	if err != nil {
		var notFound *db.NotFoundError
		if errors.As(err, &notFound) {
			return Tenant{}, false, nil
		}

		return Tenant{}, false, err
	}

	return tenant, true, nil
}