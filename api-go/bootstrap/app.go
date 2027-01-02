package bootstrap

import (
	laravel "go.laravel.com"
	"go.laravel.com/auth"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/db/postgres"

	ulamsauth "app/auth"
	"app/bookmarksnotes"
	"app/commands"
	"app/compat"
	"app/contracts"
	"app/core"
	"app/database/migrations"
	"app/database/schema"
	"app/database/seeders"
	"app/example"
	"app/files"
	"app/identity"
	"app/jobs"
	"app/listeners"
	"app/models"
	"app/pages"
	"app/permissions"
	"app/routes"
	"app/services"
	"app/settings"
	"app/tags"
	"app/tenancy"
	"app/translations"
	"app/uploads"
)

func Options() laravel.Options {
	options := laravel.Options{
		Routes: laravel.Routes{
			Web:      routes.Web,
			API:      routes.API,
			Channels: routes.Channels,
			Health:   "/up",
		},
		Middleware: func(m *laravel.Middleware, cfg *config.Config) {
			m.Web.Append(auth.Session[models.User]{})
			// The PHP app trusts its proxy (App\Http\Middleware\TrustProxies),
			// so X-Forwarded-Host decides the tenant host behind the load
			// balancer.
			m.Proxies = []string{"*"}
		},

		Packages: []laravel.Package{core.New(), tenancy.New(), permissions.New(), compat.New(), contracts.New(), example.New(), tags.New(), pages.New(), bookmarksnotes.New(), settings.New(), ulamsauth.New(), identity.New(), translations.New(), files.New(), uploads.New()},

		Drivers:    []db.Driver{postgres.Driver},
		Migrations: migrations.All,
		Schema:     schema.Dumps,
		Seeders:    seeders.All,

		Commands:  commands.All,
		Schedule:  commands.Schedule,
		Listeners: listeners.All,
		Jobs:      jobs.All,

		// services.New registers the application itself as a service, so
		// package code (the tenancy command runner) can reach *laravel.App
		// and call console commands in-process (task 101105).
		Services: services.New,
	}

	// The tenancy migrate step runs this list against a tenant's database.
	// laravel.Migrations combines the packages' migrations with
	// Options.Migrations, the same list laraveltest.RefreshDatabase runs on
	// the platform database, so every tenant database gets the same schema.
	if migrations, err := laravel.Migrations(options); err == nil {
		tenancy.SetTenantMigrations(migrations)
	}

	return options
}
