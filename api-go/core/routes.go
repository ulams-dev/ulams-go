package core

import (
	"go.laravel.com/config"
	"go.laravel.com/middleware"
	"go.laravel.com/routing"

	"app/passport"
)

// routes registers the package's routes on the API group, the way
// api/packages/core/src/routes.php does: the packages list under /api/core
// behind passport.Auth (the PHP auth:api guard), the health check under
// /api/core public, the CSP report collector at /api/csp-report public behind
// the throttle:60,1 the PHP route carries, and the admin CSP report list at
// /api/admin/csp-reports behind passport.Auth — the admin role check is the
// PHP FormRequest's authorize(), which runs inside the handler before the
// rules (CspReportIndex).
//
// The LivenessController's GET /up is not registered here: the framework
// kernel answers /up before the handler pipeline (Options Routes.Health),
// the way the PHP liveness route answers without touching a dependency
// (port/packages/tenancy/deviations.md #6). The tenant is already resolved
// by the time these run: the tenancy package's Identify middleware is global.
func routes(route *routing.Router, cfg *config.Config) {
	route.Get("/core/packages", Packages).Middleware(passport.Auth)
	route.Get("/core/health-check", HealthCheck)
	route.Post("/csp-report", CspReportStore).Middleware(middleware.ThrottlePerMinute(60))
	route.Get("/admin/csp-reports", CspReportIndex).Middleware(passport.Auth)
}