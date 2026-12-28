package identity

import (
	"go.laravel.com/config"
	"go.laravel.com/rate"
	"go.laravel.com/routing"

	"app/auth"
	"app/passport"
	"app/permissions"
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
// prefix keeps the counters apart. The limit reads the ulams_identity
// config (ic.PublicRateLimit); Register passes the config it read. The admin
// limiter (ulams-identity-admin) rides on the admin routes.
//
// The whole group is skipped when ulams_identity.enabled is false: the
// package's Register registers these routes only when the config carries the
// enabled value, the way the PHP routes.php skips the group. See
// port/packages/identity/deviations.md.
func routes(route *routing.Router, cfg *config.Config, ic Config) {
	sso := route.Prefix("/identity").Middleware(
		auth.TenantThrottle{Bucket: "ulams-identity", Limit: rate.PerMinute(ic.PublicRateLimit)},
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
		auth.TenantThrottle{Bucket: "ulams-identity", Limit: rate.PerMinute(ic.PublicRateLimit)},
	)

	signedOut.Post("/saml/{slug}/logout", Logout)
}

// adminRoutes registers the identity package's admin provider routes, the way
// api/packages/identity/src/routes.php registers the admin group: the provider
// list and the single provider under /api/admin/identity/providers behind the
// auth:api middleware, the throttle:ulams-identity-admin limiter (per user, 60
// per minute) and the identity_provider_manage permission the controller's
// authorizeManage checks. The tenant is already resolved by the time they run:
// the tenancy package's Identify middleware is global.
//
// The admin group stays registered whatever the ulams_identity.enabled config
// carries, the way the PHP routes.php registers the admin group outside the
// enabled check (see port/packages/identity/deviations.md). The PHP routes
// carry no names, so the port registers none either.
//
// The ulams-identity-admin limiter is the PHP named rate limiter
// (RateLimiter::for in UlamsIdentityServiceProvider::boot): 60 requests per
// minute (ulams_identity.admin_rate_limit), counted per user. The limit
// reads the ulams_identity config (ic.AdminRateLimit); Register passes the
// config it read.
func adminRoutes(route *routing.Router, cfg *config.Config, ic Config) {
	admin := route.Prefix("/admin/identity").Middleware(
		passport.Auth,
		auth.TenantThrottle{Bucket: "ulams-identity-admin", Limit: rate.PerMinute(ic.AdminRateLimit)},
		permissions.Require(PermissionProviderManage),
	)

	admin.Get("/providers", AdminProviderIndex)
	admin.Post("/providers", AdminProviderStore)
	admin.Get("/providers/{provider}", AdminProviderShow)
	admin.Put("/providers/{provider}", AdminProviderUpdate)

	// The remaining admin actions (task 101413): deleting a provider, the
	// SAML metadata refresh and the two-step SP key rotation. They ride the
	// same middleware, throttle and permission as the rest of the group.
	admin.Delete("/providers/{provider}", AdminProviderDestroy)
	admin.Post("/providers/{provider}/metadata/refresh", AdminProviderRefreshMetadata)
	admin.Post("/providers/{provider}/sp-keys/rotate", AdminProviderRotateSpKeys)

	// The SCIM token endpoints of a provider (ScimTokenController, task
	// 101414): the token list, the create and the revoke. They ride the same
	// auth and throttle as the rest of the admin group but the
	// identity_scim_manage permission the controller's authorizeManage
	// checks, so they register in their own group.
	scimTokens := route.Prefix("/admin/identity").Middleware(
		passport.Auth,
		auth.TenantThrottle{Bucket: "ulams-identity-admin", Limit: rate.PerMinute(ic.AdminRateLimit)},
		permissions.Require(PermissionScimManage),
	)

	scimTokens.Get("/providers/{provider}/scim-tokens", AdminScimTokenIndex)
	scimTokens.Post("/providers/{provider}/scim-tokens", AdminScimTokenStore)
	scimTokens.Delete("/providers/{provider}/scim-tokens/{token}", AdminScimTokenDestroy)

	// The audit endpoints (AuditController, task 101414): the trail list and
	// the hash-chain verification. They ride the same auth and throttle but
	// the identity_audit_read permission the controller's authorizeRead
	// checks, so they register in their own group.
	audit := route.Prefix("/admin/identity").Middleware(
		passport.Auth,
		auth.TenantThrottle{Bucket: "ulams-identity-admin", Limit: rate.PerMinute(ic.AdminRateLimit)},
		permissions.Require(PermissionAuditRead),
	)

	audit.Get("/audit", AdminAuditIndex)
	audit.Get("/audit/verify", AdminAuditVerify)
}

// scimRoutes registers the SCIM 2.0 server's discovery routes, the way
// api/packages/identity/src/routes.php registers the api/scim/v2 group: the
// five discovery endpoints of ScimDiscoveryController (task 101416), behind
// the ScimAuthenticate middleware and the auth:api (passport.Auth) middleware.
//
// ScimAuthenticate runs first and answers in the SCIM error format; auth:api
// stays on the route so the route walk of TenantIsolationCoverageTest (every
// route needs a token or is listed as public) holds for these too, the PHP
// comment. The path sits in the auth package's token-scopes map under the
// api/scim/* entry, so a SCIM token reaches the middleware instead of being
// denied by EnforceTokenScopes first.
//
// The PHP group registers the whole SCIM server; the discovery endpoints
// (task 101416), the seven Users endpoints of tasks 101417 and 101418 and the
// seven Groups endpoints of tasks 101419 and 101420 are registered here. The
// PHP Schemas/{id} route
// constrains its id with `.*` because a URN carries colons; the Go route
// parameter matches any text in its segment, so no Where constraint is needed
// (port/packages/identity/deviations.md).
//
// The group is skipped when ulams_identity.enabled is false: Register
// registers these routes only when the config carries the enabled value, the
// way the PHP routes.php skips the group.
func scimRoutes(route *routing.Router, cfg *config.Config) {
	scim := route.Prefix("/scim/v2").Middleware(ScimAuthenticate{}, passport.Auth)

	scim.Get("/ServiceProviderConfig", ScimDiscoveryConfig)
	scim.Get("/ResourceTypes", ScimDiscoveryResourceTypes)
	scim.Get("/ResourceTypes/{id}", ScimDiscoveryResourceType)
	scim.Get("/Schemas", ScimDiscoverySchemas)
	scim.Get("/Schemas/{id}", ScimDiscoverySchema)

	// The SCIM Users endpoints (ScimUsersController, tasks 101417 and
	// 101418): the list with filtering and pagination, the POST search
	// variant, the single user with the conditional-get, the create, the full
	// replace, the RFC 7644 PATCH and the destroy. They ride the same
	// ScimAuthenticate and auth:api middleware as the discovery endpoints.
	// The PHP routes.php registers the Users routes in this order; the
	// framework routes by specificity, so the static Users/.search wins over
	// the Users/{id} parameter whichever order they register in.
	scim.Get("/Users", ScimUserIndex)
	scim.Post("/Users", ScimUserStore)
	scim.Post("/Users/.search", ScimUserSearch)
	scim.Get("/Users/{id}", ScimUserShow)
	scim.Put("/Users/{id}", ScimUserReplace)
	scim.Patch("/Users/{id}", ScimUserPatch)
	scim.Delete("/Users/{id}", ScimUserDestroy)

	// The SCIM Groups endpoints (ScimGroupsController, tasks 101419 and
	// 101420): the list with filtering and pagination, the POST search
	// variant, the single group with the conditional-get, the create, the
	// full replace, the RFC 7644 PATCH and the destroy. They ride the same
	// ScimAuthenticate and auth:api middleware as the Users endpoints. The
	// PHP routes.php registers the Groups routes in this order; the framework
	// routes by specificity, so the static Groups/.search wins over the
	// Groups/{id} parameter whichever order they register in.
	scim.Get("/Groups", ScimGroupIndex)
	scim.Post("/Groups", ScimGroupStore)
	scim.Post("/Groups/.search", ScimGroupSearch)
	scim.Get("/Groups/{id}", ScimGroupShow)
	scim.Put("/Groups/{id}", ScimGroupReplace)
	scim.Patch("/Groups/{id}", ScimGroupPatch)
	scim.Delete("/Groups/{id}", ScimGroupDestroy)
}