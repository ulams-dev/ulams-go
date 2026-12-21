package example

import (
	"go.laravel.com/config"
	"go.laravel.com/routing"

	"app/passport"
	"app/permissions"
)

// routes registers the package's routes on the API group. The tenant is
// already resolved by the time they run: the tenancy package's Identify
// middleware is global, so a package's routes only add the authentication
// (passport.Auth) and the permission check (permissions.Require).
//
// Resource registers the CRUD actions at once; Parameter names the member
// path segment, /api/example-notes/{note}, so model.FromRoute[Note] finds
// its parameter under the default name.
func routes(route *routing.Router, cfg *config.Config) {
	guarded := route.Middleware(passport.Auth, permissions.Require(Permission))

	guarded.Resource("example-notes", routing.Resource{
		Parameter: "note",
		Index:     Index,
		Show:      Show,
		Store:     Store,
		Update:    Update,
		Destroy:   Destroy,
	})
}