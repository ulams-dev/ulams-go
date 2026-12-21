// Package pages is the Go port of the ULAMS pages package
// (api/packages/pages): static content pages — a slug, a title, an author,
// markdown content and an active flag — over the pages table. The data layer
// (the two migrations, the Page model) and the five permission declarations
// are ported; the service layer and the HTTP layer (the two public and five
// admin endpoints of PagesApiController and PagesAdminApiController) follow
// in the later tasks.
package pages

import (
	laravel "go.laravel.com"

	"app/pages/migrations"
	"app/permissions"
)

// The permission names the PHP package's PagesPermissionsEnum declares
// (api/packages/pages/src/Enums/PagesPermissionsEnum.php) and its
// PermissionTableSeeder grants to the admin role. The Go port declares them
// the same way, so permissions:sync inserts them into the tenant databases.
const (
	PermissionList   = "page_list"
	PermissionRead   = "page_read"
	PermissionCreate = "page_create"
	PermissionUpdate = "page_update"
	PermissionDelete = "page_delete"
)

// Package installs the pages package: its migrations and its permission
// declarations.
type Package struct{}

// New returns the package.
func New() *Package {
	return &Package{}
}

// Register installs the package's components. Laravel may call it more than
// once; every call produces the same registrations: the migration list is
// fixed and both migrations guard on the absence of what they create, and
// permissions.Define deduplicates the names it is given.
func (p *Package) Register(app *laravel.Registrar) error {
	app.Migrations(migrations.All...)
	permissions.Define(PermissionList, PermissionRead, PermissionCreate, PermissionUpdate, PermissionDelete)

	return nil
}