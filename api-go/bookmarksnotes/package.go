// Package bookmarksnotes is the Go port of the ULAMS bookmarks_notes
// package (api/packages/bookmarks_notes): the bookmarks table migrations,
// the Bookmark model with the core morph-alias convention, the service, the
// four learner HTTP endpoints of BookmarkController (task 100303), the four
// admin HTTP endpoints of AdminBookmarkController (task 100304) and the
// permission seeder (BookmarkPermissionSeeder, as the
// bookmarksnotes:permissions seeder, task 100305). The policy is replaced by
// the permissions middleware and the handler-level owner check (see
// port/packages/bookmarks_notes/deviations.md).
package bookmarksnotes

import (
	laravel "go.laravel.com"

	"app/bookmarksnotes/migrations"
	"app/core"
	"app/permissions"
)

// The permission names the PHP package's BookmarkPermissionEnum declares
// (api/packages/bookmarks_notes/src/Enums/BookmarkPermissionEnum.php): the
// four admin permissions and the four learner permissions with the -own
// suffix. The Go port declares them the same way, so permissions:sync
// inserts them into the tenant databases.
const (
	PermissionCreate    = "bookmark_create"
	PermissionUpdate    = "bookmark_update"
	PermissionDelete    = "bookmark_delete"
	PermissionList      = "bookmark_list"
	PermissionCreateOwn = "bookmark_create-own"
	PermissionUpdateOwn = "bookmark_update-own"
	PermissionDeleteOwn = "bookmark_delete-own"
	PermissionListOwn   = "bookmark_list-own"
)

// morphAliases are the morph aliases of the model classes that own
// bookmarks, registered with the core registry (core.Register) during
// package registration, the way the PHP application's service providers
// register them into Ulams\Core\Support\MorphMap. The PHP bookmarks package
// registers no aliases of its own — the courses and core providers do — but
// those packages are not ported yet, so the bookmarks package registers the
// bookmark owners the PHP application maps (see
// port/packages/bookmarks_notes/deviations.md). The database stores the
// alias and the API shows the class name; core.Canonical and core.ClassOf
// resolve the two directions.
var morphAliases = map[string]string{
	"course": `Ulams\Courses\Models\Course`,
	"lesson": `Ulams\Courses\Models\Lesson`,
	"topic":  `Ulams\Courses\Models\Topic`,
	"user":   `Ulams\Core\Models\User`,
}

// Package installs the bookmarks_notes package: its migrations and its
// permission declarations.
type Package struct{}

// New returns the package.
func New() *Package {
	return &Package{}
}

// Register installs the package's components. Laravel may call it more than
// once; every call produces the same registrations: the morph-alias
// registration is idempotent (the same alias for the same class again is
// allowed), the migration list is fixed and both migrations guard on the
// state they change, the seeder list is fixed and the seeder is idempotent,
// and permissions.Define deduplicates the names it is given.
func (p *Package) Register(app *laravel.Registrar) error {
	// Register the package's morph aliases with the core registry, the way
	// the PHP application's service providers register them into MorphMap
	// (the user alias is already registered by the core package; registering
	// the same alias for the same class again is allowed).
	if err := core.Register(morphAliases); err != nil {
		return err
	}

	app.API(routes)
	app.Migrations(migrations.All...)
	app.Seeders(seeders...)
	permissions.Define(
		PermissionCreate, PermissionUpdate, PermissionDelete, PermissionList,
		PermissionCreateOwn, PermissionUpdateOwn, PermissionDeleteOwn, PermissionListOwn,
	)

	return nil
}