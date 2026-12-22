// Package core is the Go port of the ULAMS core package's data layer and
// HTTP layer (api/packages/core): the morph-alias registry every package's
// polymorphic columns store their aliases in, the users-table completion,
// the user_settings and csp_reports migrations, the CspReport model, the
// StatusEnum and UserRole enums, the role seeder that creates the student,
// tutor and admin roles, the global HTTP middleware, the CSP report
// collector and health check services, the four core HTTP endpoints
// (task 101005), the SafeHttp SSRF guard and the EventStream SSE loop.
//
// The PHP core package is much larger — the BaseRepository and criteria
// system, the observability stack and the artisan commands — and those
// parts port in later tasks. See port/packages/core/inventory.md and
// port/packages/core/deviations.md.
package core

import (
	laravel "go.laravel.com"

	"app/core/migrations"
	"app/permissions"
)

// Package installs the core package: its migrations, its seeders, the user
// morph alias, the permission declarations the role seeder creates, the
// ulams.core settings and the global HTTP middleware the PHP core provider
// applies to every request.
type Package struct {
	config Config
}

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

	// The HTTP layer: the four core endpoints (task 101005). The packages
	// endpoint enumerates the registry below, which the PHP
	// CoreController::packages fills from composer's installed packages and
	// the vendored packages/versions.json manifest; the Go binary has no
	// composer, so the core package records its own entry here and later
	// ported packages add theirs the same way (deviations.md).
	RegisterPackage(PackageName, PackageVersion)
	app.API(routes)

	app.Migrations(migrations.All...)
	app.Seeders(seeders...)

	// The permissions the RoleTableSeeder creates, declared so the
	// permissions:sync command inserts them into the tenant databases.
	permissions.Define(PermissionAccessDashboard, PermissionUserManage)

	// Read the ulams.core settings from the environment once, the way the
	// PHP config file is read at boot, and register them as a service so
	// ConfigFrom reads them.
	p.config = readConfig(app.Env(), app.Config().App.URL)
	app.Services(&p.config)

	// The global HTTP middleware the PHP core provider applies to every
	// request (UlamsServiceProvider::boot). The PHP prepend/push order maps
	// onto the Go global stack as recorded in
	// port/packages/core/deviations.md: RequestId and EnforceTrustedOrigin
	// are prepended ahead of the framework defaults, and SetTimezoneForUser,
	// ProtectJsonResponses and Idempotency are appended after them.
	cfg := &p.config
	env := app.Config().App.Env
	app.Middleware(func(m *laravel.Middleware) {
		m.Global.Prepend(EnforceTrustedOrigin{cfg: cfg, env: env})
		m.Global.Prepend(RequestId{})
		m.Global.Append(SetTimezoneForUser{})
		m.Global.Append(ProtectJsonResponses{})
		m.Global.Append(Idempotency{})
	})

	return nil
}