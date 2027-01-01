// Package translations is the Go port of the ULAMS translations package
// (api/packages/translations): the language_lines table — one row per
// translation group and key, its text holding a JSON object mapping a locale
// code to the translation — the LanguageLine model, the permission seeder
// (TranslationsPermissionSeeder, as the translations:permissions seeder),
// the permission declarations, the list and show services behind them and
// the admin list and show endpoints. The remaining admin endpoints and the
// public endpoints are later tasks.
package translations

import (
	laravel "go.laravel.com"

	"app/permissions"
	"app/translations/migrations"
)

// The permission names the PHP package's TranslationsPermissionsEnum declares
// and its seeder grants to the admin and tutor roles. The Go port declares
// them the same way, so permissions:sync inserts them into the tenant
// databases.
const (
	PermissionList         = "translation_list"
	PermissionCreate       = "translation_create"
	PermissionRead         = "translation_read"
	PermissionUpdate       = "translation_update"
	PermissionDelete       = "translation_delete"
	PermissionListReadonly = "translation_list_readonly"
)

// allPermissions lists the six permission names in the enum's declaration
// order.
var allPermissions = []string{
	PermissionList,
	PermissionCreate,
	PermissionRead,
	PermissionUpdate,
	PermissionDelete,
	PermissionListReadonly,
}

// Package installs the translations package: its migration, its seeders and
// its permission declarations.
type Package struct{}

// New returns the package.
func New() *Package {
	return &Package{}
}

// Register installs the package's components. Laravel may call it more than
// once; every call produces the same registrations: the migration list is
// fixed, the seeder list is fixed and the seeder is idempotent,
// permissions.Define deduplicates the names it is given, and app.API
// registers the same route table again.
func (p *Package) Register(app *laravel.Registrar) error {
	app.API(routes)
	app.Migrations(migrations.All...)
	app.Seeders(seeders...)
	app.Commands(&MergeTranslationsOfPermissions{})
	permissions.Define(allPermissions...)

	return nil
}
