package settings

import (
	"go.laravel.com/config"
	"go.laravel.com/routing"

	"app/passport"
	"app/permissions"
)

// routes registers the package's routes, the way
// api/packages/settings/src/routes.php does: the settings list and the
// single-setting read under /api/settings and the public config list under
// /api/config, none of them carrying the auth:api middleware the admin group
// carries — the SettingsAnonymousTest PHPUnit test confirms anonymous
// access; the admin read endpoints under /admin/settings behind
// passport.Auth and the policy checks the PHP SettingsPolicy carries; and
// the admin config endpoints under /admin/config behind passport.Auth and
// the settings_config_list / settings_config_update permissions the PHP
// ConfigListRequest and ConfigUpdateRequest authorize (task 101209). The
// tenant is already resolved by the time they run: the tenancy package's
// Identify middleware is global.
//
// The admin groups route registers before the settings resource, the way the
// PHP routes file registers it before Route::resource('settings', ...). The
// Go router answers the static segment over the parameter whichever order
// the routes register in, so the order is parity, not a requirement (see
// port/packages/settings/deviations.md). The routes register individually
// rather than through routing.Resource because the two read actions carry
// different permission checks: the list policy (settings_list OR
// settings_list_readonly) on the groups and index routes, the view policy
// (settings_read) on the show route.
//
// The PHP routes carry no names, so the port registers none either.
func routes(route *routing.Router, cfg *config.Config) {
	route.Prefix("/settings").Get("", Index)
	route.Prefix("/settings").Get("/{group}/{key}", Show)
	route.Prefix("/config").Get("", ConfigList)

	// The admin read endpoints behind the auth:api middleware the PHP admin
	// route group carries. The list policy allows settings_list OR
	// settings_list_readonly, so the groups and index routes carry
	// permissions.RequireAny with both names; the view policy allows
	// settings_read, so the show route carries permissions.Require.
	admin := route.Prefix("/admin/settings").Middleware(passport.Auth)
	admin.Get("/groups", AdminGroups).Middleware(permissions.RequireAny(
		string(PermissionSettingsList), string(PermissionSettingsListReadonly)))
	admin.Get("", AdminIndex).Middleware(permissions.RequireAny(
		string(PermissionSettingsList), string(PermissionSettingsListReadonly)))
	admin.Get("/{setting}", AdminShow).Middleware(permissions.Require(
		string(PermissionSettingsRead)))

	// The admin write endpoints behind the auth:api middleware the PHP admin
	// route group carries (Route::resource registers store, update and
	// destroy). The policy checks ride on the routes as permissions
	// middleware: the create policy allows settings_create, the update policy
	// settings_update and the delete policy settings_delete
	// (SettingsPolicy::create/update/delete). The update route carries both
	// PUT and PATCH, the way the PHP resource route does.
	admin.Post("", Store).Middleware(permissions.Require(
		string(PermissionSettingsCreate)))
	admin.Match([]string{"PUT", "PATCH"}, "/{setting}", Update).Middleware(
		permissions.Require(string(PermissionSettingsUpdate)))
	admin.Delete("/{setting}", Destroy).Middleware(permissions.Require(
		string(PermissionSettingsDelete)))

	// The admin config endpoints behind the auth:api middleware the PHP
	// admin route group carries (Route::get('config', ...) and
	// Route::post('config', ...), task 101209): the config list requires
	// settings_config_list (ConfigListRequest::authorize) and the update
	// requires settings_config_update (ConfigUpdateRequest::authorize).
	adminConfig := route.Prefix("/admin/config").Middleware(passport.Auth)
	adminConfig.Get("", AdminConfigList).Middleware(permissions.Require(
		string(PermissionSettingsConfigList)))
	adminConfig.Post("", AdminConfigUpdate).Middleware(permissions.Require(
		string(PermissionSettingsConfigUpdate)))
}
