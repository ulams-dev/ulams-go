package tags

import (
	"go.laravel.com/config"
	"go.laravel.com/routing"

	"app/passport"
	"app/permissions"
)

// routes registers the package's routes on the API group, the way
// api/packages/tags/src/routes.php does: the two public reads under
// /api/tags and the four admin endpoints under /api/admin/tags behind
// passport.Auth and the Spatie permission checks the PHP policies carry
// (TagPolicy: create → tags_create, delete → tags_delete, list → tags_list).
// The tenant is already resolved by the time they run: the tenancy package's
// Identify middleware is global.
//
// The static /admin/tags/unique route is registered before the
// /admin/tags/{tag} parameter route, the way the PHP routes file orders
// them, so the static route is not shadowed by the parameter.
func routes(route *routing.Router, cfg *config.Config) {
	route.Get("/tags", Index)
	route.Get("/tags/unique", Unique)

	admin := route.Prefix("/admin/tags").Middleware(passport.Auth)
	admin.Post("", Create).Middleware(permissions.Require(PermissionCreate))
	admin.Delete("", Destroy).Middleware(permissions.Require(PermissionDelete))
	admin.Get("/unique", UniqueAdmin).Middleware(permissions.Require(PermissionList))
	admin.Get("/{tag}", Show).Middleware(permissions.Require(PermissionList))
}
