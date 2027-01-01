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
// allows translation_list or translation_list_readonly (RequireAny), the
// read check is translation_read, and the write checks are translation_create,
// translation_update and translation_delete. The update route is a PUT, the
// way the PHP Route::put('{id}', ...) binds it. The retrieve endpoint and the
// public list are later tasks. The tenant is already resolved by the time
// they run: the tenancy package's Identify middleware is global.
//
// The member routes bind {id}, the way the PHP routes bind {id}; the handlers
// load the row with model.FromRoute and answer the 404 a missing id raises.
func routes(route *routing.Router, cfg *config.Config) {
	admin := route.Prefix("/admin/translations").Middleware(passport.Auth)
	admin.Get("", Index).Middleware(permissions.RequireAny(PermissionList, PermissionListReadonly))
	admin.Get("/{id}", Show).Middleware(permissions.Require(PermissionRead))
	admin.Post("", Store).Middleware(permissions.Require(PermissionCreate))
	admin.Put("/{id}", Update).Middleware(permissions.Require(PermissionUpdate))
	admin.Delete("/{id}", Destroy).Middleware(permissions.Require(PermissionDelete))
}
