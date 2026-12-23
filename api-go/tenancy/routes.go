package tenancy

import (
	"go.laravel.com/middleware"
	"go.laravel.com/routing"
	"go.laravel.com/web"
)

// PlatformPermission is the permission every platform API request requires,
// the Go counterpart of Ulams\Auth\Enums\AuthPermissionsEnum::PLATFORM_ADMIN
// that the PHP PlatformRequest::authorize checks. The auth package is not
// ported, so the name is a constant; DefinePermission records it so
// permissions:sync inserts it into the tenant databases.
const PlatformPermission = "platform_admin"

// The platform API's authentication, permission and declaration middleware.
//
// The tenancy package cannot import the passport and permissions packages:
// passport reaches tenancy through models (models.User.AvatarURL resolves the
// tenant disk), and the permissions package imports tenancy for its
// permissions:sync command. The platform route group therefore cannot name
// passport.Auth and permissions.Require directly. The permissions package —
// which imports both — installs these during its init (permissions/platform.go),
// which runs before any package Register and before the route functions, so
// the values are in place by the time platformRoutes reads them.
var (
	// PlatformAuth authenticates the platform API's bearer tokens; the
	// permissions package installs passport.Auth into it.
	PlatformAuth web.Middleware
	// PlatformRequire returns the middleware that checks a permission; the
	// permissions package installs permissions.Require into it.
	PlatformRequire func(name string) web.Middleware
	// DefinePermission records permission names for permissions:sync; the
	// permissions package installs permissions.Define into it.
	DefinePermission func(names ...string)
)

// platformRoutes registers the platform API's route group, the PHP
// Route::group in api/packages/tenancy/src/routes.php. The Go API group
// already adds the /api prefix, so the group's prefix is "platform".
//
// The middleware chain follows the PHP one: EnsurePlatformApi answers the 404
// before authentication unless the platform API is on and the request is on a
// platform host; passport.Auth authenticates the bearer token; PlatformScopes
// enforces the platform:read|write scopes of a scoped token (the PHP
// EnforceTokenScopes middleware, whose home package is not ported yet); the
// throttle limits every authenticated user (or IP, for a guest) to
// PlatformRateLimitPerMinute requests per minute, the PHP RateLimiter
// 'ulams-platform' (Limit::perMinute(60) keyed on the user id or the IP),
// its configuration consolidated in config.go. The framework's Throttle counts by the logged-in
// user's id when a request guard authenticated one and by the IP otherwise,
// the same keying the PHP limiter uses, placed after passport.Auth so it sees
// the user. The bucket isolates the counter the way the PHP named limiter
// does, so the platform routes do not share a counter with another 60/min
// throttle (core's csp-report).
//
// permissions.Require runs last, after the throttle, the way the PHP
// PlatformRequest::authorize runs after the route's middleware: a request over
// the limit answers 429 before the permission check, and a request whose user
// lacks platform_admin answers the 403 after the throttle counted it.
//
// The slug constraint is the PHP route's where('slug', '[a-z0-9]{2,30}'): a
// non-matching slug answers the routing 404 before the middleware runs.
//
// The write endpoints (POST/PATCH/DELETE tenants) came in task 101116, the
// template endpoints in task 101117 and the operation endpoints in task
// 101118.
func platformRoutes(route *routing.Router, pkg *Package) {
	platform := route.
		Prefix("platform").
		Middleware(
			EnsurePlatformApi{pkg: pkg},
			PlatformAuth,
			PlatformScopes{},
			middleware.ThrottlePerMinute(PlatformRateLimitPerMinute).WithBucket(PlatformRateLimitBucket),
			PlatformRequire(PlatformPermission),
		).
		Where("slug", routing.Matches(`[a-z0-9]{2,30}`))

	platform.Get("/tenants", Index)
	platform.Post("/tenants", Store)
	platform.Get("/tenants/{slug}", Show)
	platform.Patch("/tenants/{slug}/env", Env)
	platform.Delete("/tenants/{slug}", Destroy)
	platform.Get("/tenants/{slug}/derived", Derived)

	// The template routes carry their own slug constraint, the PHP route's
	// where('slug', '[a-z][a-z0-9-]{1,38}'): a template slug allows
	// hyphens, so the group's tenant-slug constraint does not fit. A
	// route's own Where replaces the router's for the same parameter.
	templateSlug := routing.Matches(TemplateSlugPattern.String())
	platform.Get("/templates", TemplatesIndex)
	platform.Post("/templates", TemplatesStore)
	platform.Get("/templates/{slug}", TemplatesShow).Where("slug", templateSlug)
	platform.Delete("/templates/{slug}", TemplatesDestroy).Where("slug", templateSlug)

	// The operation endpoints (task 101118): the platform's tenant
	// operations, newest first. The id is a 26-character ULID, the PHP
	// route's where('id', '[0-9a-z]{26}'): an id outside the pattern answers
	// the routing 404 before the middleware runs.
	platform.Get("/operations", OperationsIndex)
	platform.Get("/operations/{id}", OperationsShow).Where("id", routing.Matches(`[0-9a-z]{26}`))
}