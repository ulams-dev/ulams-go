package files

import (
	"go.laravel.com/config"
	"go.laravel.com/routing"

	"app/passport"
	"app/permissions"
)

// routes registers the package's read routes on the API group, the way
// api/packages/files/src/routes.php does: the two read endpoints under
// /api/admin/file behind passport.Auth (the auth:api guard) and the
// permissions.RequireAny the two FormRequests' authorize() carries —
// file_list OR file_list_self; the middleware answers the 403 "This action
// is unauthorized." the PHP AuthorizationException renders. The three write
// endpoints (upload, move, delete) belong to task 101705. The tenant is
// already resolved by the time they run: the tenancy package's Identify
// middleware is global.
func routes(route *routing.Router, cfg *config.Config) {
	guarded := route.Prefix("/admin/file").Middleware(passport.Auth,
		permissions.RequireAny(PermissionFileList, PermissionFileListSelf))

	guarded.Get("/list", List)
	guarded.Get("/find", FindByName)
}