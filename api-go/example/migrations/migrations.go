// Package migrations holds the example package's database migration. The
// columns follow the PHP schema's naming exactly. The migration guards on the
// table's absence, the way the tenancy and permissions packages' migrations
// do, so running it against a database the PHP application already migrated
// is a no-op.
package migrations

import (
	"context"

	"go.laravel.com/db"
	"go.laravel.com/schema"
)

// createExampleNotesTable creates the example_notes table: an auto-increment
// id, a user_id foreign key to the users table, a title, a nullable body and
// the timestamps.
func createExampleNotesTable(ctx context.Context) error {
	exists, err := schema.HasTable(ctx, "example_notes")
	if err != nil {
		return err
	}
	if exists {
		return nil
	}

	return schema.Create(ctx, "example_notes", func(table *schema.Blueprint) {
		table.ID()
		table.ForeignID("user_id").Constrained()
		table.String("title")
		table.Text("body").Nullable()
		table.Timestamps()
	})
}

// All lists the package's migrations; the application registers them with
// Registrar.Migrations. The migrator orders migrations by name, so this one
// runs after the users table exists and its foreign key resolves.
var All = []db.Migration{
	{Name: "2026_12_21_000000_create_example_notes_table", Run: createExampleNotesTable},
}