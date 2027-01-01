// Package permissions is the Go port of the roles and permissions mechanism
// the PHP application gets from spatie/laravel-permission v6: the roles,
// permissions, model_has_roles, model_has_permissions and role_has_permissions
// tables of the tenant database, the checks a user holds a role or a
// permission, the Require middleware routes protect themselves with, and the
// Define registry plus the permissions:sync command that insert the
// permissions the application's packages declare.
//
// The PHP reference is the Ulams\Core\Models\User model, which uses Spatie's
// HasRoles trait, and the api/packages/permissions package, whose HTTP API
// manages the roles; that API ports later into this directory as a normal
// package.
//
// The values the PHP application writes are fixed here: every roles and
// permissions row carries guard_name "api" (User::guardName), and every
// model_has_roles and model_has_permissions row for a user carries model_type
// "user", the morph alias Ulams\Core\Support\MorphMap::USER stores.
package permissions

import (
	"slices"
	"sync"

	laravel "go.laravel.com"

	"app/contracts"
	"app/permissions/migrations"
)

// Guard is the guard name every roles and permissions row carries: the PHP
// application's user model answers "api" from guardName(), and its seeders
// and services pass 'api' to Spatie's findOrCreate and where clauses.
const Guard = "api"

// ModelType is the morph type stored in model_has_roles.model_type and
// model_has_permissions.model_type for users. The PHP application stores the
// morph alias "user" (Ulams\Core\Support\MorphMap::USER), never a class name.
const ModelType = "user"

// Package installs the permissions mechanism: the five tables' migrations and
// the permissions:sync command. Install it with laravel.Options.Packages.
type Package struct{}

// New returns the package.
func New() *Package {
	return &Package{}
}

// Register installs the package's migrations, command, admin API routes,
// permission declarations and the cross-package sync contract. Laravel may
// call it more than once; every call produces the same registrations.
func (p *Package) Register(app *laravel.Registrar) error {
	app.API(routes)
	app.Migrations(migrations.All...)
	app.Commands(&SyncPermissions{})
	app.Seeders(seeders...)

	// The six admin-role permissions the admin API's routes require, the
	// names the PHP PermissionTableSeeder
	// (api/packages/permissions/database/seeders/PermissionTableSeeder.php)
	// seeds with Permission::findOrCreate. Declaring them here lets the
	// permissions:sync command insert the missing ones into the tenant
	// databases; Define deduplicates, so repeated registrations record
	// them once.
	Define(
		PermissionRoleManage,
		PermissionRoleList,
		PermissionRoleRead,
		PermissionRoleCreate,
		PermissionRoleUpdate,
		PermissionRoleDelete,
	)
	// The tenancy provisioner's permissions step reaches the tenant sync
	// through this contract: the permissions package imports tenancy, so
	// tenancy cannot import it back (port/CONTRACTS.md).
	contracts.Provide[contracts.PermissionsSync](app, permissionsSync{})

	return nil
}

// defined holds the permission names packages declared with Define, in
// declaration order, deduplicated. It is process-wide: Define runs during
// registration and the command reads it when it runs.
var (
	definedMu sync.Mutex
	defined   []string
)

// Define declares permission names the application's packages need, so the
// permissions:sync command can insert the missing ones into the tenant
// databases. A package calls it from its Register method, the way the PHP
// packages seed their permissions with Permission::findOrCreate in their
// seeders. Names are deduplicated, so calling Define twice with the same name
// — Laravel may register a package more than once — records it once.
func Define(names ...string) {
	definedMu.Lock()
	defer definedMu.Unlock()

	for _, name := range names {
		if name == "" {
			continue
		}
		if !slices.Contains(defined, name) {
			defined = append(defined, name)
		}
	}
}

// Defined returns the permission names packages declared with Define, in
// declaration order.
func Defined() []string {
	definedMu.Lock()
	defer definedMu.Unlock()

	return slices.Clone(defined)
}