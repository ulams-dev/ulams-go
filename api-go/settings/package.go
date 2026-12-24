// Package settings is the Go port of the ULAMS settings package
// (api/packages/settings): the tenant's named settings — currency, config
// references, texts, images and files — over the settings table, and the
// single application config row over the config table.
//
// This file ports the package's data layer: the settings and config table
// migrations, the Setting and Config models (including the computed data
// accessor as the Setting.Data method), the SettingTypes and
// SettingsPermissions enums, and the two seeders (DatabaseSeeder and
// PermissionTableSeeder). The service layer — the SettingsService functions
// (service.go), the SettingsRepository (repository.go) and the
// contracts.Settings provider (contracts.go) — is ported by task 101202.
// The public HTTP layer — the settings list, the settings show and the
// public config list (handlers.go, routes.go) — is ported by task 101206.
// The admin HTTP layer — the settings and config controllers behind
// passport.Auth and the permission checks — is ported by a later task. See
// port/packages/settings/deviations.md.
package settings

import (
	laravel "go.laravel.com"

	"app/contracts"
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
// seeders are idempotent, permissions.Define deduplicates the names it is
// given, and contracts.Provide writes to the same registry.
func (p *Package) Register(app *laravel.Registrar) error {
	app.Migrations(migrations.All...)
	app.Seeders(seeders...)
	app.API(routes)

	names := make([]string, 0, len(SettingsPermissions))
	for _, permission := range SettingsPermissions {
		names = append(names, string(permission))
	}
	permissions.Define(names...)

	// The tenancy demo seeder (ulams:tenant:seed-demo) reads the public
	// settings through the contracts.Settings interface; the package
	// provides the implementation over the Setting model.
	contracts.Provide[contracts.Settings](app, settingsService{})

	// The administrable-config service is the singleton other packages
	// register config keys through and the config endpoints read and write.
	// It is registered as an application service so laravel.ServicesOf
	// resolves it; its per-tenant config load runs lazily on first use, the
	// Go counterpart of the PHP provider's boot() load. When
	// ulams_settings.use_database is not set, the service persists the
	// writable config to the published PHP config files through the package's
	// ConfigRewriter — the port of the vendored daftspunk/laravel-config-writer
	// logic in config_rewriter.go. The Go framework has no config repository
	// to extend, so the rewriter is a package helper the service calls, not a
	// config-repository extension. See
	// port/packages/settings/deviations.md.
	configService := NewAdministrableConfigService(app.Env())
	app.Services(configService)

	// The contracts.AdministrableConfig interface: the Go counterpart of
	// the PHP AdministrableConfig facade the other ported packages call.
	// The auth package's settings provider (task 101309) registers its
	// admin-editable config keys through it while the application builds
	// (contracts.Provider), and the auth config reads the values back
	// (contracts.Use). The adapter carries only the two operations the
	// contract names.
	contracts.Provide[contracts.AdministrableConfig](app, administrableConfigProvider{configService})

	return nil
}