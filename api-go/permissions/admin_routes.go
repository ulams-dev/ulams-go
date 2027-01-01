package permissions

import (
	"go.laravel.com/config"
	"go.laravel.com/routing"

	"app/passport"
)

// routes registers the permissions admin API's routes on the API group, the
// Go port of api/packages/permissions/src/routes.php: the PHP file wraps the
// five /api/admin/roles routes in a Route::group with the prefix
// 'api/admin/roles' and the 'auth:api' middleware; the Go API group carries
// the /api prefix already, so the routes register here directly, each behind
// the passport.Auth guard and the permissions.Require check the PHP
// FormRequests' authorize() methods carry (the Gate::check of the
// PermissionsPermissionsEnum constants).
//
// The member parameter is named "name" so the handlers read the role name
// from the path with r.PathValue("name").
//
// The tenant is already resolved by the time the routes run: the tenancy
// package's Identify middleware is global, so the routes only add the
// authentication and the permission check.
func routes(route *routing.Router, cfg *config.Config) {
	// GET /api/admin/roles — permission_role_list.
	route.Middleware(passport.Auth, Require(PermissionRoleList)).
		Get("/admin/roles", Index)

	// GET /api/admin/roles/{name} — permission_role_read.
	route.Middleware(passport.Auth, Require(PermissionRoleRead)).
		Get("/admin/roles/{name}", Show)

	// POST /api/admin/roles — permission_role_create.
	route.Middleware(passport.Auth, Require(PermissionRoleCreate)).
		Post("/admin/roles", Create)

	// DELETE /api/admin/roles/{name} — permission_role_delete.
	route.Middleware(passport.Auth, Require(PermissionRoleDelete)).
		Delete("/admin/roles/{name}", Delete)

	// PATCH /api/admin/roles/{name} — permission_role_update.
	route.Middleware(passport.Auth, Require(PermissionRoleUpdate)).
		Patch("/admin/roles/{name}", Update)
}
