// Package files is the Go port of the ULAMS files package
// (api/packages/files): the migration that adds the access_to_directories
// column to the users table, the models.User field that maps it, the
// permission seeder that creates the five file_* permissions on the api
// guard and grants all five to the admin and tutor roles, the FileService
// directory-access logic and the five endpoints of the FileApiController
// (GET /api/admin/file/list, GET /api/admin/file/find, POST
// /api/admin/file/upload, POST /api/admin/file/move, DELETE
// /api/admin/file/delete). The package has no Eloquent models of its own;
// the only table it touches is users, owned by core.
package files

import (
	laravel "go.laravel.com"

	"app/contracts"
	"app/files/migrations"
	"app/permissions"
)

// filesListeners lists the files package's event listeners, registered with
// app.Listeners. The PHP EventServiceProvider
// (api/packages/files/src/Providers/EventServiceProvider.php) maps seven
// events to closure listeners that add or remove an access_to_directories
// entry on a user. listeners.go fills this list with laravel.ListenAtDispatch
// entries; all seven are in-process (the classification is recorded in
// port/packages/files/deviations.md), and only the AccountConfirmed
// listener registers until the courses, webinar and stationary-events
// packages land with their event types.
var filesListeners []laravel.Listener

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
// seeder list is fixed and the seeder is idempotent,
// permissions.Define deduplicates the names it is given, and the route
// registration replaces the group's routes with the same set.
func (p *Package) Register(app *laravel.Registrar) error {
	app.API(routes)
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

	// The package's event listeners (listeners.go): the AccountConfirmed
	// listener that grants the confirmed user access to their avatars
	// directory. The six listeners whose events belong to the unported
	// courses, webinar and stationary-events packages register when those
	// packages land.
	app.Listeners(filesListeners...)

	return nil
}
