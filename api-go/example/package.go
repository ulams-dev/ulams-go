// Package example is the worked example every ported package follows: a tiny
// CRUD resource over the example_notes table, written the house way — a
// migration with the PHP column names, a model, a service, handlers that
// validate their input, routes behind passport.Auth and permissions.Require,
// responses through the compat envelopes, and tests that include the
// two-tenant isolation proof. Read this package before porting a package;
// .agents/skills/porting-ulams-package/SKILL.md walks through it.
package example

import (
	laravel "go.laravel.com"

	"app/example/migrations"
	"app/permissions"
)

// Permission is the permission the package's routes require, the name the
// PHP application's permission seeder would carry for this resource.
const Permission = "example_notes"

// Package installs the example package: its routes, its migration and its
// permission declaration.
type Package struct{}

// New returns the package.
func New() *Package {
	return &Package{}
}

// Register installs the package's components. Laravel may call it more than
// once; every call produces the same registrations.
func (p *Package) Register(app *laravel.Registrar) error {
	app.API(routes)
	app.Migrations(migrations.All...)
	permissions.Define(Permission)

	return nil
}