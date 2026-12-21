package pages

import (
	"go.laravel.com/config"
	"go.laravel.com/routing"

	"app/passport"
	"app/permissions"
)

// routes registers the package's routes on the API group, the way
// api/packages/pages/src/routes.php does: the five admin endpoints under
// /api/admin/pages behind passport.Auth and the Spatie permission checks
// the PHP policies carry (PagePolicy: list → page_list, read → page_read,
// create → page_create, update → page_update, delete → page_delete), and
// the two public reads under /api/pages. The tenant is already resolved by
// the time they run: the tenancy package's Identify middleware is global.
//
// The front read names the parameter after the model and the column after
// a colon — /pages/{page:slug} — so model.FromRoute[Page] looks the page
// up by its slug column, the way the PHP route binds {slug}.
func routes(route *routing.Router, cfg *config.Config) {
	admin := route.Prefix("/admin/pages").Middleware(passport.Auth)
	admin.Get("", AdminList).Middleware(permissions.Require(PermissionList))
	admin.Post("", Create).Middleware(permissions.Require(PermissionCreate))
	admin.Get("/{id}", AdminRead).Middleware(permissions.Require(PermissionRead))
	admin.Delete("/{id}", Destroy).Middleware(permissions.Require(PermissionDelete))
	admin.Patch("/{id}", Update).Middleware(permissions.Require(PermissionUpdate))

	route.Get("/pages", FrontList)
	route.Get("/pages/{page:slug}", FrontRead)
}