// Package migrations holds the tags package's database migration. The
// columns follow the PHP schema's naming exactly. The migration guards on
// the table's absence, the way the tenancy and permissions packages'
// migrations do, so running it against a database the PHP application
// already migrated is a no-op.
package migrations

import (
	"context"

	"go.laravel.com/db"
	"go.laravel.com/schema"
)

// createTagsTable creates the tags table, as the PHP migration's
// Schema::create block does: an auto-increment id, a nullable title, the
// morphable morph pair (morphable_type string and morphable_id unsigned big
// integer, not null, with their composite index) and the timestamps.
func createTagsTable(ctx context.Context) error {
	exists, err := schema.HasTable(ctx, "tags")
	if err != nil {
		return err
	}
	if exists {
		return nil
	}

	return schema.Create(ctx, "tags", func(table *schema.Blueprint) {
		table.ID()
		table.String("title").Nullable()
		table.Morphs("morphable")
		table.Timestamps()
	})
}

// All lists the package's migrations; the application registers them with
// Registrar.Migrations. The name keeps the PHP migration's date; the tags
// table references no other table, so the name's sort order is free.
var All = []db.Migration{
	{Name: "2021_04_26_092614_create_tags_table", Run: createTagsTable},
}
