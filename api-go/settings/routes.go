package settings

import (
	"go.laravel.com/config"
	"go.laravel.com/routing"
)

// routes registers the package's public routes, the way
// api/packages/settings/src/routes.php does: the settings list and the
// single-setting read under /api/settings, and the public config list under
// /api/config. None of them carries the auth:api middleware the admin group
// carries — the SettingsAnonymousTest PHPUnit test confirms anonymous
// access — so the routes register without passport.Auth and
// permissions.Require. The tenant is already resolved by the time they run:
// the tenancy package's Identify middleware is global.
//
// The PHP routes carry no names, so the port registers none either.
func routes(route *routing.Router, cfg *config.Config) {
	route.Prefix("/settings").Get("", Index)
	route.Prefix("/settings").Get("/{group}/{key}", Show)
	route.Prefix("/config").Get("", ConfigList)
}