// Package tags is the Go port of the ULAMS tags package
// (api/packages/tags): polymorphic tags — a free-text title attached to any
// morphable entity — over the tags table. The data layer (the migration,
// the Tag model, the morph-alias registration), the service layer (the tag
// queries and writes behind the handlers, the tag_model_map resolution and
// the contracts.Tags provider), the HTTP layer (the six endpoints of
// TagsAPIController behind passport.Auth and the permission checks the PHP
// policies carry) and the permission seeder (TagsPermissionSeeder, as the
// tags:permissions seeder) are ported. The demo-data seeder (TagsSeeder)
// is deferred until the courses package exists.
package tags

import (
	"context"

	laravel "go.laravel.com"

	"app/contracts"
	"app/core"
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

// morphAliases are the morph aliases of the model classes that own tags,
// registered with the core registry (core.Register) during package
// registration, the way the PHP application's service providers register
// them into Ulams\Core\Support\MorphMap. The PHP tags package registers no
// aliases of its own — the courses, cart, webinar and core providers do —
// but those packages are not ported yet, so the tags package registers the
// eight tag owners the PHP application maps (see
// port/packages/tags/deviations.md). The database stores the alias and the
// API shows the class name; core.Canonical and core.ClassOf resolve the
// two directions.
var morphAliases = map[string]string{
	"course":     `Ulams\Courses\Models\Course`,
	"lesson":     `Ulams\Courses\Models\Lesson`,
	"topic":      `Ulams\Courses\Models\Topic`,
	"product":    `Ulams\Cart\Models\Product`,
	"order":      `Ulams\Cart\Models\Order`,
	"order_item": `Ulams\Cart\Models\OrderItem`,
	"webinar":    `Ulams\Webinar\Models\Webinar`,
	"user":       `Ulams\Core\Models\User`,
}

// Package installs the tags package: its routes, its migration, its
// seeders, its permission declarations and its contracts.Tags provider.
type Package struct{}

// New returns the package.
func New() *Package {
	return &Package{}
}

// tagsService is the package's implementation of the contracts.Tags
// interface: the courses package calls it through the contract for its
// GET /api/tags/uniqueTags endpoint (task 102900).
type tagsService struct{}

// UniqueTagsFromActiveCourses answers the distinct titles of the tags
// attached to published courses.
func (tagsService) UniqueTagsFromActiveCourses(ctx context.Context) ([]string, error) {
	return UniqueTagsFromActiveCourses(ctx)
}

// Register installs the package's components. Laravel may call it more than
// once; every call produces the same registrations: the morph-alias
// registration is idempotent (the same alias for the same class again is
// allowed), the migration list is fixed, the seeder list is fixed and the
// seeder is idempotent, permissions.Define deduplicates the names it is
// given, and contracts.Provide writes to the same registry.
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
	permissions.Define(PermissionCreate, PermissionDelete, PermissionList, PermissionUpdate)
	contracts.Provide[contracts.Tags](app, tagsService{})

	return nil
}
