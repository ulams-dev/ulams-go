package identity

import (
	"go.laravel.com/config"
	"go.laravel.com/rate"
	"go.laravel.com/routing"

	"app/auth"
)

// routes registers the identity package's public sign-in routes, the way
// api/packages/identity/src/routes.php registers them: the provider list,
// the sign-in start, the OIDC callback and the one-time code exchange under
// /api/identity, all behind the throttle:ulams-identity limiter the PHP route
// group carries. The tenant is already resolved by the time they run: the
// tenancy package's Identify middleware is global.
//
// The PHP routes.php wraps the group in Route::prefix('api/identity'); the
// Go API group carries the /api prefix already, so the routes register the
// /identity prefix here. The PHP routes carry no names, so the port registers
// none either.
//
// The ulams-identity limiter is the PHP named rate limiter
// (RateLimiter::for in UlamsIdentityServiceProvider::boot): 30 requests per
// minute (ulams_identity.public_rate_limit), counted per IP address. The Go
// counterpart is the auth package's TenantThrottle, which counts per tenant
// and per IP — the tenant joins the key the way the PHP per-tenant cache
// prefix keeps the counters apart. The admin limiter (ulams-identity-admin)
// rides on the admin routes, a later task.
//
// The whole group is skipped when ulams_identity.enabled is false: the
// package's Register registers these routes only when the config carries the
// enabled value, the way the PHP routes.php skips the group. See
// port/packages/identity/deviations.md.
func routes(route *routing.Router, cfg *config.Config) {
	sso := route.Prefix("/identity").Middleware(
		auth.TenantThrottle{Bucket: "ulams-identity", Limit: rate.PerMinute(30)},
	)

	sso.Get("/providers", Providers)
	sso.Get("/sso/{slug}/start", Start)
	sso.Get("/oidc/{slug}/callback", Callback)
	sso.Post("/sso/exchange", Exchange)
}