package migrations

import (
	"context"

	"go.laravel.com/schema"
)

// addNameColumnsToUsersTable adds the first_name and last_name columns the
// PHP users table carries (Ulams\Core\Models\User; the PHP migration
// 2019_02_18_000001_ulams_create_users_table declares both as
// $table->string(...), not null). The Go scaffold's users migration predates
// them and the create migration already ran elsewhere, so the columns are
// added by a guarded migration the way every package migration guards on the
// state it changes: against a database that already carries the columns
// (a PHP-migrated one, or one this migration already ran on) it is a no-op.
//
// The columns carry an empty-string default so the ALTER succeeds against a
// users table that already holds rows; the Go models always write the field,
// so the default never applies in practice.
func addNameColumnsToUsersTable(ctx context.Context) error {
	exists, err := schema.HasTable(ctx, "users")
	if err != nil {
		return err
	}
	if !exists {
		return nil
	}

	has, err := schema.HasColumns(ctx, "users", "first_name", "last_name")
	if err != nil {
		return err
	}
	if has {
		return nil
	}

	return schema.Alter(ctx, "users", func(table *schema.Blueprint) {
		table.String("first_name").Default("")
		table.String("last_name").Default("")
	})
}