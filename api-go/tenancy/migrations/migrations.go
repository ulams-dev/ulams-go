// Package migrations holds the tenancy package's database migrations.
package migrations

import (
	"context"

	"go.laravel.com/db"
	"go.laravel.com/schema"
)

// createTenantsTable creates the tenant registry. The PHP application keeps
// this table in the platform database only and skips it on tenant databases;
// the Go port guards on the table's absence so running the migration against
// an existing platform database is a no-op (see
// port/packages/tenancy/deviations.md).
func createTenantsTable(ctx context.Context) error {
	exists, err := schema.HasTable(ctx, "tenants")
	if err != nil {
		return err
	}
	if exists {
		return nil
	}

	return schema.Create(ctx, "tenants", func(table *schema.Blueprint) {
		table.ID()
		table.String("slug").Unique()
		table.String("name")
		table.String("theme").Nullable()
		table.String("accent").Length(16).Nullable()
		table.Boolean("demo").Default(false)
		table.String("api_host").Unique()
		table.String("front_host")
		table.String("admin_host")
		table.String("db_name")
		table.String("db_user")
		table.Text("db_password")
		table.Text("app_key")
		table.Text("passport_private_key").Nullable()
		table.Text("passport_public_key").Nullable()
		table.String("bucket")
		table.String("redis_prefix")
		table.String("status").Default("provisioning")
		table.JSON("steps").Nullable()
		table.Text("last_error").Nullable()
		table.Timestamps()
		// Columns the PHP migrations added after the table was created, in
		// the order the PHP database holds them.
		table.Text("env_overrides").Nullable()
		table.Text("storage_key").Nullable()
		table.Text("storage_secret").Nullable()
		table.String("commerce_channel").Length(64).Nullable()
		table.Text("commerce_webhook_secret").Nullable()
	})
}

// All lists the package's migrations; the application registers them with
// Registrar.Migrations.
var All = []db.Migration{
	{Name: "2026_12_20_000000_create_tenants_table", Run: createTenantsTable},
}