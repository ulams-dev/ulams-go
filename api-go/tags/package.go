// Package tags is the Go port of the ULAMS tags package
// (api/packages/tags): polymorphic tags — a free-text title attached to any
// morphable entity — over the tags table. This task ports the data layer:
// the migration, the Tag model, the morph-alias helpers and the package
// skeleton; the endpoints come with a later task.
package tags

import (
	laravel "go.laravel.com"

	"app/permissions"
	"app/tags/migrations"
)

// The permission names the PHP package's TagsPermissionsEnum declares and
// its seeder grants to the admin and tutor roles. The Go port declares them
// the same way, so permissions:sync inserts them into the tenant databases.
// tags_update has no endpoint and no policy method in PHP either; the
// seeder creates it all the same (see port/packages/tags/deviations.md).
const (
	PermissionCreate = "tags_create"
	PermissionDelete = "tags_delete"
	PermissionList   = "tags_list"
	PermissionUpdate = "tags_update"
)

// Package installs the tags package: its migration and its permission
// declarations.
type Package struct{}

// New returns the package.
func New() *Package {
	return &Package{}
}

// Register installs the package's components. Laravel may call it more than
// once; every call produces the same registrations: the migration list is
// fixed and permissions.Define deduplicates the names it is given.
func (p *Package) Register(app *laravel.Registrar) error {
	app.Migrations(migrations.All...)
	permissions.Define(PermissionCreate, PermissionDelete, PermissionList, PermissionUpdate)

	return nil
}
