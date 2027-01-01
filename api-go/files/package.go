// Package files is the Go port of the ULAMS files package's data layer
// (api/packages/files): the migration that adds the access_to_directories
// column to the users table, the models.User field that maps it, and the
// permission seeder that creates the five file_* permissions on the api
// guard and grants all five to the admin and tutor roles. The package has
// no Eloquent models of its own; the only table it touches is users, owned
// by core. The HTTP layer ports in a later task.
package files

import (
	laravel "go.laravel.com"

	"app/contracts"
	"app/files/migrations"
	"app/permissions"
)

// Package installs the files package: its migration, its seeder and its
// permission declarations.
type Package struct{}

// New returns the package.
func New() *Package {
	return &Package{}
}

// Register installs the package's components. Laravel may call it more than
// once; every call produces the same registrations: the migration list is
// fixed and its column guard makes it a no-op once the column exists, the
// seeder list is fixed and the seeder is idempotent, and
// permissions.Define deduplicates the names it is given.
func (p *Package) Register(app *laravel.Registrar) error {
	app.Migrations(migrations.All...)
	app.Seeders(seeders...)

	// The five file_* permissions the PHP PermissionTableSeeder creates,
	// declared so the permissions:sync command inserts them into the tenant
	// databases; the grant to the admin and tutor roles stays in the seeder.
	permissions.Define(
		PermissionFileList,
		PermissionFileListSelf,
		PermissionFileCreate,
		PermissionFileDelete,
		PermissionFileUpdate,
	)

	// The contracts.Files implementation, the GetFilePath upload branch, so
	// the unported packages (topic-types, courses, categories,
	// stationary-events, webinar, cart, consultations) can store uploads
	// through the contract once they are ported. No ported package consumes
	// it yet.
	contracts.Provide[contracts.Files](app, filesService{})

	return nil
}
