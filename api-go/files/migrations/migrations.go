// Package migrations holds the files package's database migration. The
// column follows the PHP schema's naming exactly. The migration guards on
// the column's absence, the way the auth package's guarded column additions
// do, so running it against a database the PHP application already migrated
// is a no-op.
package migrations

import (
	"context"

	"go.laravel.com/db"
	"go.laravel.com/schema"
)

// addAccessToDirectoriesToUsersTable adds the access_to_directories column
// to the users table, the Go port of the PHP migration
// 2022_04_05_120000_add_access_to_directories_to_users_table: a nullable
// json column holding the JSON array of directory paths the user may access
// (for example ["avatars/1", "course/5"]). The PHP down() drops the column;
// the port is forward-only.
func addAccessToDirectoriesToUsersTable(ctx context.Context) error {
	has, err := schema.HasColumns(ctx, "users", "access_to_directories")
	if err != nil {
		return err
	}
	if has {
		return nil
	}

	return schema.Alter(ctx, "users", func(table *schema.Blueprint) {
		table.JSON("access_to_directories").Nullable()
	})
}

// All lists the package's migrations; the application registers them with
// Registrar.Migrations. The name sorts after the users-table migrations
// (0001_01_01_000000_create_users_table), so the column lands after the
// users table exists.
var All = []db.Migration{
	{Name: "2022_04_05_120000_add_access_to_directories_to_users_table", Run: addAccessToDirectoriesToUsersTable},
}
