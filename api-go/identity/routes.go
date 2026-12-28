package identity

import (
	"go.laravel.com/config"
	"go.laravel.com/rate"
	"go.laravel.com/routing"

	"app/auth"
	"app/passport"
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

	// The SAML 2.0 service provider endpoints (SamlController): the SP
	// metadata an administrator gives the identity provider, the assertion
	// consumer service the IdP's browser posts to and the single logout
	// service. The PHP routes.php registers the ACS and the SLO in this same
	// public group; the core package's ulams.core.security.origin_exempt
	// lists api/identity/saml/*/acs and api/identity/saml/*/slo, so the
	// IdP's cross-origin browser POST passes the trusted-origin middleware
	// without a route middleware change (core/config.go).
	sso.Get("/saml/{slug}/metadata", Metadata)
	sso.Post("/saml/{slug}/acs", Acs)
	sso.Get("/saml/{slug}/slo", Slo)
	sso.Post("/saml/{slug}/slo", Slo)

	// The sign-out call needs the user's token: the PHP routes.php puts it in
	// a second group behind auth:api and the same throttle.
	signedOut := route.Prefix("/identity").Middleware(
		passport.Auth,
		auth.TenantThrottle{Bucket: "ulams-identity", Limit: rate.PerMinute(30)},
	)

	signedOut.Post("/saml/{slug}/logout", Logout)
}