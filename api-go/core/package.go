// Package core is the Go port of the ULAMS core package's data layer
// (api/packages/core): the morph-alias registry every package's polymorphic
// columns store their aliases in, the users-table completion, the
// user_settings and csp_reports migrations, the CspReport model, the
// StatusEnum and UserRole enums, and the role seeder that creates the
// student, tutor and admin roles.
//
// The PHP core package is much larger — the base controller envelopes, the
// BaseRepository and criteria system, the HTTP middleware, the
// observability stack and the artisan commands — and those parts port in
// later tasks. See port/packages/core/inventory.md and
// port/packages/core/deviations.md.
package core

import (
	laravel "go.laravel.com"

	"app/core/migrations"
	"app/permissions"
)

// Package installs the core package: its migrations, its seeders, the user
// morph alias and the permission declarations the role seeder creates.
type Package struct{}

// New returns the package.
func New() *Package {
	return &Package{}
}

// Register installs the package's components. Laravel may call it more than
// once; every call produces the same registrations: the user alias
// registration and the enforcement are idempotent, the migration list is
// fixed, the seeder list is fixed and the seeder is idempotent, and
// permissions.Define deduplicates the names it is given.
func (p *Package) Register(app *laravel.Registrar) error {
	// Register the user morph alias and enforce the map, the way the PHP
	// core provider does: MorphMap::register([MorphMap::USER =>
	// User::class]) and MorphMap::enforce() once every provider has
	// booted (api/packages/core/src/UlamsServiceProvider.php).
	if err := Register(map[string]string{User: userClass}); err != nil {
		return err
	}
	Enforce()

	app.Migrations(migrations.All...)
	app.Seeders(seeders...)

	// The permissions the RoleTableSeeder creates, declared so the
	// permissions:sync command inserts them into the tenant databases.
	permissions.Define(PermissionAccessDashboard, PermissionUserManage)

	return nil
}