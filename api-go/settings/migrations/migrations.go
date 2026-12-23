// Package migrations holds the settings package's database migrations. The
// columns follow the PHP schema's naming exactly. The migrations guard on the
// table's absence, the way the tenancy, permissions and example packages'
// migrations do, so running them against a database the PHP application
// already migrated is a no-op.
package migrations

import (
	"context"

	"go.laravel.com/db"
	"go.laravel.com/schema"
)

// createSettingsTable creates the settings table: an auto-increment big id,
// the key and group varchar(100) columns, the value text, the public and
// enumerable booleans (default false), the sort integer (default 0), the type
// enum (default text) and the timestamps.
//
// The PHP schema (2021_09_01_110218_create_settings_tables.php) creates the
// type enum with six values; the migrations of 2023-03-23, 2023-03-24 and
// 2023-05-29 widen it with boolean, number and array. The Go port folds the
// three widenings into this one migration and creates the column with all
// nine values at once; against a PHP-migrated database the guard skips the
// table and the nine-value enum is already there (see
// port/packages/settings/deviations.md).
func createSettingsTable(ctx context.Context) error {
	exists, err := schema.HasTable(ctx, "settings")
	if err != nil {
		return err
	}
	if exists {
		return nil
	}

	return schema.Create(ctx, "settings", func(table *schema.Blueprint) {
		table.ID()
		table.String("key").Length(100)
		table.String("group").Length(100)
		table.Text("value")
		table.Boolean("public").Default(false)
		table.Boolean("enumerable").Default(false)
		table.Integer("sort").Default(0)
		table.Enum("type",
			"text", "markdown", "json", "image", "file", "config",
			"boolean", "number", "array",
		).Default("text")
		table.Timestamps()
	})
}

// createConfigTable creates the config table: a small integer id defaulting
// to 1 and serving as the primary key, and the value JSON column. Only the
// row with id 1 is used (the PHP Config model is non-incrementing).
func createConfigTable(ctx context.Context) error {
	exists, err := schema.HasTable(ctx, "config")
	if err != nil {
		return err
	}
	if exists {
		return nil
	}

	return schema.Create(ctx, "config", func(table *schema.Blueprint) {
		table.SmallInteger("id").Default(1).Primary()
		table.JSON("value")
	})
}

// All lists the package's migrations; the application registers them with
// Registrar.Migrations. The migrator orders migrations by name, so these run
// after the base migrations.
var All = []db.Migration{
	{Name: "2021_09_01_110218_create_settings_table", Run: createSettingsTable},
	{Name: "2021_11_08_000000_create_config_table", Run: createConfigTable},
}