package files

import (
	"go.laravel.com/config"
	"go.laravel.com/routing"

	"app/passport"
	"app/permissions"
)

// routes registers the package's routes on the API group, the way
// api/packages/files/src/routes.php does: the two read endpoints under
// /api/admin/file behind passport.Auth (the auth:api guard) and the
// permissions.RequireAny the two FormRequests' authorize() carries —
// file_list OR file_list_self; the middleware answers the 403 "This action
// is unauthorized." the PHP AuthorizationException renders. The three write
// endpoints (task 101705) ride behind the single permission each one's
// FormRequest authorize() checks — upload → file_create, move → file_update,
// delete → file_delete — as permissions.Require on the routes, the way the
// settings and tags packages carry their admin write permissions. The tenant
// is already resolved by the time they run: the tenancy package's Identify
// middleware is global.
func routes(route *routing.Router, cfg *config.Config) {
	admin := route.Prefix("/admin/file").Middleware(passport.Auth)

	// The two read endpoints behind the file_list OR file_list_self check.
	admin.Get("/list", List).Middleware(
		permissions.RequireAny(PermissionFileList, PermissionFileListSelf))
	admin.Get("/find", FindByName).Middleware(
		permissions.RequireAny(PermissionFileList, PermissionFileListSelf))

	// The three write endpoints, each behind its single permission.
	admin.Post("/upload", Upload).Middleware(permissions.Require(PermissionFileCreate))
	admin.Post("/move", Move).Middleware(permissions.Require(PermissionFileUpdate))
	admin.Delete("/delete", Delete).Middleware(permissions.Require(PermissionFileDelete))
}
