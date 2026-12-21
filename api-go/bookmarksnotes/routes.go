package bookmarksnotes

import (
	"go.laravel.com/config"
	"go.laravel.com/routing"

	"app/passport"
	"app/permissions"
)

// routes registers the package's learner routes on the API group, the way
// api/packages/bookmarks_notes/src/routes.php does: the four
// BookmarkController endpoints under /api/bookmarks behind passport.Auth and
// the -own permissions the PHP BookmarkPolicy's learner checks carry
// (createOwn → bookmark_create-own, updateOwn → bookmark_update-own,
// deleteOwn → bookmark_delete-own, listOwn → bookmark_list-own). The admin
// task (100304) adds the /api/admin/bookmarks routes. The tenant is already
// resolved by the time they run: the tenancy package's Identify middleware
// is global.
//
// The member routes bind {id}, the way the PHP routes bind {id}; the
// handlers load the row with model.FromRoute and answer the 404 a missing id
// raises.
func routes(route *routing.Router, cfg *config.Config) {
	bookmarks := route.Prefix("/bookmarks").Middleware(passport.Auth)
	bookmarks.Post("", Create).Middleware(permissions.Require(PermissionCreateOwn))
	bookmarks.Patch("/{id}", Update).Middleware(permissions.Require(PermissionUpdateOwn))
	bookmarks.Delete("/{id}", Delete).Middleware(permissions.Require(PermissionDeleteOwn))
	bookmarks.Get("", List).Middleware(permissions.Require(PermissionListOwn))
}