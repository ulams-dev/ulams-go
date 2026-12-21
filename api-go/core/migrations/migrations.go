// Package migrations holds the core package's database migrations: the
// user_settings and csp_reports tables. The columns follow the PHP schema's
// naming exactly. Each migration guards on the table's absence, the way the
// tenancy and permissions packages' migrations do, so running it against a
// database the PHP application already migrated is a no-op.
//
// The PHP core package's other migrations are not ported here: the users
// table is the app-level table the scaffold creates and the guarded
// database/migrations alters complete (0001_01_01_000006 and
// 0001_01_01_000007), the permission tables belong to the permissions
// package and the Passport install to the passport package. See
// port/packages/core/deviations.md.
package migrations

import (
	"context"

	"go.laravel.com/db"
	"go.laravel.com/schema"
)

// createUserSettingsTable creates the user_settings table, the Go port of
// the PHP migration 2021_02_01_181131_create_user_settings_table: a
// user_id foreign key to the users table with cascade delete, a key, a
// nullable value, and a composite primary key (key, user_id). No model
// exists in PHP; the migration only.
func createUserSettingsTable(ctx context.Context) error {
	exists, err := schema.HasTable(ctx, "user_settings")
	if err != nil {
		return err
	}
	if exists {
		return nil
	}

	return schema.Create(ctx, "user_settings", func(table *schema.Blueprint) {
		table.BigInteger("user_id").Unsigned()
		table.String("key")
		table.String("value").Nullable()
		table.Primary("key", "user_id")
		table.Foreign("user_id").References("users").CascadeOnDelete()
	})
}

// createCspReportsTable creates the csp_reports table, the Go port of the
// PHP migration 2026_10_09_200000_create_csp_reports_table: aggregated
// Content Security Policy violation reports (ADR 0044), one row per
// directive, blocked host and page path.
func createCspReportsTable(ctx context.Context) error {
	exists, err := schema.HasTable(ctx, "csp_reports")
	if err != nil {
		return err
	}
	if exists {
		return nil
	}

	return schema.Create(ctx, "csp_reports", func(table *schema.Blueprint) {
		table.ID()
		table.String("directive").Length(64)
		table.String("blocked_host").Length(255)
		table.String("document_path").Length(255)
		table.BigInteger("count").Unsigned().Default(0)
		table.Timestamp("first_seen_at")
		table.Timestamp("last_seen_at").Index()
		table.Unique("directive", "blocked_host", "document_path")
	})
}

// All lists the package's migrations; the application registers them with
// Registrar.Migrations. The migrator orders migrations by name, so these run
// after the users table exists and the user_settings foreign key resolves.
var All = []db.Migration{
	{Name: "2021_02_01_181131_create_user_settings_table", Run: createUserSettingsTable},
	{Name: "2026_10_09_200000_create_csp_reports_table", Run: createCspReportsTable},
}