// Package migrations holds the pages package's database migrations: the
// 2021 migration that creates the pages table and the 2023 migration that
// adds its timestamps, the PHP pair
// (api/packages/pages/database/migrations/2021_05_12_000001_create_pages_table.php
// and 2023_05_24_000001_add_timestamps_to_pages_table.php).
//
// The columns follow the PHP schema's naming exactly. Every migration guards
// on the absence of what it creates, the way the tenancy, permissions and
// tags packages' migrations do, so running the Go migrations against a
// database the PHP application already migrated is a no-op.
package migrations

import (
	"context"

	"go.laravel.com/db"
	"go.laravel.com/schema"
)

// createPagesTable creates the pages table, as the 2021 PHP migration's
// Schema::create block does: an auto-increment id, a slug and a title
// (strings, no unique index on the slug — the PHP schema has none, uniqueness
// is enforced by the create and update validation only), an author_id foreign
// key to the users table, a longText content and an active boolean defaulting
// to true.
func createPagesTable(ctx context.Context) error {
	exists, err := schema.HasTable(ctx, "pages")
	if err != nil {
		return err
	}
	if exists {
		return nil
	}

	return schema.Create(ctx, "pages", func(table *schema.Blueprint) {
		table.ID()
		table.String("slug")
		table.String("title")
		table.ForeignID("author_id").References("users")
		table.LongText("content")
		table.Boolean("active").Default(true)
	})
}

// addTimestampsToPagesTable adds the created_at and updated_at columns, as
// the 2023 PHP migration's Schema::table block does. The guard skips the
// migration when the columns already exist, which makes it a no-op against a
// PHP-migrated database.
func addTimestampsToPagesTable(ctx context.Context) error {
	has, err := schema.HasColumns(ctx, "pages", "created_at", "updated_at")
	if err != nil {
		return err
	}
	if has {
		return nil
	}

	return schema.Alter(ctx, "pages", func(table *schema.Blueprint) {
		table.Timestamps()
	})
}

// All lists the package's migrations; the application registers them with
// Registrar.Migrations. The names keep the PHP migration dates; the migrator
// orders migrations by name, so the create migration runs after the users
// table exists and its author_id foreign key resolves.
var All = []db.Migration{
	{Name: "2021_05_12_000001_create_pages_table", Run: createPagesTable},
	{Name: "2023_05_24_000001_add_timestamps_to_pages_table", Run: addTimestampsToPagesTable},
}