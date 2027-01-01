package translations

import (
	"go.laravel.com/config"
	"go.laravel.com/routing"

	"app/passport"
	"app/permissions"
)

// routes registers the package's admin routes on the API group, the way
// api/packages/translations/src/routes.php does: the admin translation
// endpoints under /api/admin/translations behind passport.Auth and the
// permissions the PHP LanguageLinePolicy's checks carry — the list check
// allows translation_list or translation_list_readonly (RequireAny), the read
// check is translation_read. The remaining admin endpoints (store, update,
// delete, retrieve) and the public list are later tasks. The tenant is
// already resolved by the time they run: the tenancy package's Identify
// middleware is global.
//
// The member route binds {id}, the way the PHP routes bind {id}; the handler
// loads the row with model.FromRoute and answers the 404 a missing id raises.
func routes(route *routing.Router, cfg *config.Config) {
	admin := route.Prefix("/admin/translations").Middleware(passport.Auth)
	admin.Get("", Index).Middleware(permissions.RequireAny(PermissionList, PermissionListReadonly))
	admin.Get("/{id}", Show).Middleware(permissions.Require(PermissionRead))
}
