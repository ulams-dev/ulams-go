// Package migrations holds the translations package's database migrations.
// The columns follow the PHP schema's naming exactly. Each migration guards
// on the absence of what it creates, the way the tenancy and permissions
// packages' migrations do, so running them against a database the PHP
// application already migrated is a no-op.
package migrations

import (
	"context"

	"go.laravel.com/db"
	"go.laravel.com/schema"
)

// createLanguageLinesTable creates the language_lines table, as the PHP
// migration's Schema::create block does: an auto-increment id, an indexed
// group, a key, the text column holding the JSON object of translations and
// the timestamps.
func createLanguageLinesTable(ctx context.Context) error {
	exists, err := schema.HasTable(ctx, "language_lines")
	if err != nil {
		return err
	}
	if exists {
		return nil
	}

	return schema.Create(ctx, "language_lines", func(table *schema.Blueprint) {
		table.ID()
		table.String("group").Index()
		table.String("key")
		table.Text("text")
		table.Timestamps()
	})
}

// addPublicColumnToLanguageLinesTable adds the public column to the
// language_lines table, as the PHP migration's Schema::table block does: a
// boolean defaulting to false. It guards on the column's absence, so it is a
// no-op against a database the PHP application already migrated.
func addPublicColumnToLanguageLinesTable(ctx context.Context) error {
	has, err := schema.HasColumn(ctx, "language_lines", "public")
	if err != nil {
		return err
	}
	if has {
		return nil
	}

	return schema.Alter(ctx, "language_lines", func(table *schema.Blueprint) {
		table.Boolean("public").Default(false)
	})
}

// All lists the package's migrations; the application registers them with
// Registrar.Migrations. The names keep the PHP migrations' dates; the
// language_lines table references no other table, so the names' sort order
// is free.
var All = []db.Migration{
	{Name: "2022_06_20_182151_create_language_lines_table", Run: createLanguageLinesTable},
	{Name: "2022_07_22_081643_add_public_column_to_language_lines_table", Run: addPublicColumnToLanguageLinesTable},
}
