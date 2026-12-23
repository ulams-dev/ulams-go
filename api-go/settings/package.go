// Package settings is the Go port of the ULAMS settings package
// (api/packages/settings): the tenant's named settings — currency, config
// references, texts, images and files — over the settings table, and the
// single application config row over the config table.
//
// This file ports the package's data layer: the settings and config table
// migrations, the Setting and Config models (including the computed data
// accessor as the Setting.Data method), the SettingTypes and
// SettingsPermissions enums, and the two seeders (DatabaseSeeder and
// PermissionTableSeeder). The HTTP layer — the settings and config
// controllers behind passport.Auth and the permission checks, the routes and
// the SettingPackageConfigUpdated event — is ported by task 101206. See
// port/packages/settings/deviations.md.
package settings

import (
	laravel "go.laravel.com"

	"app/permissions"
	"app/settings/migrations"
)

// Package installs the settings package: its migrations, its seeders and its
// permission declarations.
type Package struct{}

// New returns the package.
func New() *Package {
	return &Package{}
}

// Register installs the package's components. Laravel may call it more than
// once; every call produces the same registrations: the migration list is
// fixed and guarded on the tables' absence, the seeder list is fixed and the
// seeders are idempotent, and permissions.Define deduplicates the names it is
// given.
func (p *Package) Register(app *laravel.Registrar) error {
	app.Migrations(migrations.All...)
	app.Seeders(seeders...)

	names := make([]string, 0, len(SettingsPermissions))
	for _, permission := range SettingsPermissions {
		names = append(names, string(permission))
	}
	permissions.Define(names...)

	return nil
}