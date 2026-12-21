// Package migrations holds the bookmarks_notes package's database
// migrations: the 2023 migration that creates the bookmarks table and the
// 2023 migration that makes its value column nullable, the PHP pair
// (api/packages/bookmarks_notes/database/migrations/2023_02_23_125723_create_bookmarks_table.php
// and 2023_03_20_140703_make_value_field_nullable_in_bookmarks_table.php).
//
// The columns follow the PHP schema's naming exactly. Every migration guards
// on the state it changes, the way the tenancy, permissions and tags
// packages' migrations do, so running the Go migrations against a database
// the PHP application already migrated is a no-op.
package migrations

import (
	"context"

	"go.laravel.com/db"
	"go.laravel.com/schema"
)

// createBookmarksTable creates the bookmarks table, as the first PHP
// migration's Schema::create block does: an auto-increment id, a NOT NULL
// text value (the second migration alters it to nullable), the bookmarkable
// morph pair (bookmarkable_type string and bookmarkable_id unsigned big
// integer, not null, with their index) and the timestamps. The user_id
// foreign key references the users table, as the PHP
// foreignId('user_id')->constrained('users') does.
func createBookmarksTable(ctx context.Context) error {
	exists, err := schema.HasTable(ctx, "bookmarks")
	if err != nil {
		return err
	}
	if exists {
		return nil
	}

	return schema.Create(ctx, "bookmarks", func(table *schema.Blueprint) {
		table.ID()
		table.Text("value")
		table.Morphs("bookmarkable")
		table.ForeignID("user_id").Constrained()
		table.Timestamps()
	})
}

// makeValueFieldNullableInBookmarksTable makes the bookmarks value column
// nullable, as the second PHP migration's Schema::table block does. The
// schema package has no nullability helper, so the migration guards on the
// column's nullability in information_schema: against a PHP-migrated
// database the column is already nullable and the migration is a no-op;
// against a database the first Go migration created it is NOT NULL and the
// Alter runs.
func makeValueFieldNullableInBookmarksTable(ctx context.Context) error {
	exists, err := schema.HasTable(ctx, "bookmarks")
	if err != nil {
		return err
	}
	if !exists {
		return nil
	}

	rows, err := db.Select[string](ctx, "select is_nullable from information_schema.columns where table_name = 'bookmarks' and column_name = 'value'")
	if err != nil {
		return err
	}
	if len(rows) == 0 || rows[0] == "YES" {
		return nil
	}

	return schema.Alter(ctx, "bookmarks", func(table *schema.Blueprint) {
		table.Text("value").Nullable().Change()
	})
}

// All lists the package's migrations; the application registers them with
// Registrar.Migrations. The names keep the PHP migration dates; the migrator
// orders migrations by name, so the create migration runs after the users
// table exists and its user_id foreign key resolves, and the alter migration
// runs after the create.
var All = []db.Migration{
	{Name: "2023_02_23_125723_create_bookmarks_table", Run: createBookmarksTable},
	{Name: "2023_03_20_140703_make_value_field_nullable_in_bookmarks_table", Run: makeValueFieldNullableInBookmarksTable},
}