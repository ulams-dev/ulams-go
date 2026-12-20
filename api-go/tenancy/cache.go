package tenancy

import (
	"context"
	"fmt"

	"go.laravel.com/cache"
	"go.laravel.com/config"
)

// Cache returns the application's cache with every key prefixed by the
// tenant's id, so tenants that share one cache store never read each other's
// keys: the same key written by two tenants holds two values. Lock names are
// prefixed the same way. The prefix sits behind the application's own
// CACHE_PREFIX, so the keys stay distinct from the platform's as well.
//
// A context that belongs to no tenant — a platform request or job — gets the
// application's default cache, unprefixed.
//
//	c := tenancy.Cache(ctx)
//	err := c.Put(ctx, "settings", settings, time.Hour)
func Cache(ctx context.Context) *cache.Cache {
	tenant, ok := From(ctx)
	if !ok {
		return cache.From(ctx)
	}

	prefix := config.From(ctx).Cache.Prefix + fmt.Sprintf("tenant:%d:", tenant.ID)

	return cache.New(cache.From(ctx).Store(), prefix)
}