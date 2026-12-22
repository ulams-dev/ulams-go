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

// createTenantUpgradeStepsTable creates tenant_upgrade_steps: which one-off
// ulams:upgrade steps already ran for the platform (target = "platform") and
// for each tenant (target = the tenant slug). The PHP application keeps this
// table in the platform database only; the Go port guards on the table's
// absence, the way createTenantsTable does (see
// port/packages/tenancy/deviations.md, deviations 5 and 10).
func createTenantUpgradeStepsTable(ctx context.Context) error {
	exists, err := schema.HasTable(ctx, "tenant_upgrade_steps")
	if err != nil {
		return err
	}
	if exists {
		return nil
	}

	return schema.Create(ctx, "tenant_upgrade_steps", func(table *schema.Blueprint) {
		table.ID()
		table.String("target").Length(191)
		table.String("step").Length(191)
		table.String("since").Length(64).Nullable()
		table.Timestamp("ran_at").UseCurrent()
		table.Unique("target", "step")
	})
}

// createTenantOperationsTable creates tenant_operations: one row per tenant
// creation or deletion requested through the platform API (ADR 0078), with
// the steps and their state, so a client can poll
// GET /api/platform/operations/{id}. The id is a 26-character ULID string
// primary key, not an auto-increment. The PHP application keeps this table in
// the platform database only; the Go port guards on the table's absence.
func createTenantOperationsTable(ctx context.Context) error {
	exists, err := schema.HasTable(ctx, "tenant_operations")
	if err != nil {
		return err
	}
	if exists {
		return nil
	}

	return schema.Create(ctx, "tenant_operations", func(table *schema.Blueprint) {
		table.String("id").Length(26).Primary()
		table.String("kind").Length(16)
		table.String("tenant_slug").Length(64).Index()
		table.String("status").Length(16).Index()
		table.JSON("steps").Nullable()
		table.JSON("input").Nullable()
		table.Text("error").Nullable()
		table.BigInteger("requested_by").Unsigned().Nullable()
		table.Timestamp("started_at").Nullable()
		table.Timestamp("finished_at").Nullable()
		table.Timestamps()
	})
}

// createTenantTemplatesAndDerivationsTables creates tenant_templates and
// tenant_derivations (ADR 0141, amendment): a template is a named starting
// point for new tenants; a derivation records that a tenant was created for a
// purpose by a parent tenant, once per (parent, purpose, reference). The PHP
// application keeps both tables in the platform database only; the Go port
// guards on each table's absence.
func createTenantTemplatesAndDerivationsTables(ctx context.Context) error {
	exists, err := schema.HasTable(ctx, "tenant_templates")
	if err != nil {
		return err
	}
	if !exists {
		if err := schema.Create(ctx, "tenant_templates", func(table *schema.Blueprint) {
			table.ID()
			table.String("slug").Length(40).Unique()
			table.String("name").Length(100)
			table.String("theme").Length(40).Nullable()
			table.String("accent").Length(7).Nullable()
			table.Boolean("demo").Default(false)
			table.SmallInteger("users").Unsigned().Default(0)
			// Encrypted by the model cast, allow-listed keys only
			// (TenantNaming::inheritableKeys).
			table.Text("env_overrides").Nullable()
			table.Timestamps()
		}); err != nil {
			return err
		}
	}

	exists, err = schema.HasTable(ctx, "tenant_derivations")
	if err != nil {
		return err
	}
	if !exists {
		return schema.Create(ctx, "tenant_derivations", func(table *schema.Blueprint) {
			table.ID()
			table.String("tenant_slug").Length(30).Unique()
			table.String("parent_slug").Length(30).Index()
			table.String("template_slug").Length(40).Nullable()
			table.String("purpose").Length(32)
			table.String("reference").Length(128)
			table.String("requested_by").Length(190).Nullable()
			// active | deleted (the row stays as the record of who created
			// what and when).
			table.String("status").Length(12).Default("active")
			table.Timestamp("deleted_at").Nullable()
			table.Timestamps()
			table.Unique("parent_slug", "purpose", "reference")
		})
	}

	return nil
}

// All lists the package's migrations; the application registers them with
// Registrar.Migrations.
var All = []db.Migration{
	{Name: "2026_12_20_000000_create_tenants_table", Run: createTenantsTable},
	{Name: "2026_12_21_000000_create_tenant_upgrade_steps_table", Run: createTenantUpgradeStepsTable},
	{Name: "2026_12_22_000000_create_tenant_operations_table", Run: createTenantOperationsTable},
	{Name: "2026_12_23_000000_create_tenant_templates_and_derivations_table", Run: createTenantTemplatesAndDerivationsTables},
}