package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createUsersTable(ctx context.Context) error {
	return schema.Create(ctx, "users", func(table *schema.Blueprint) {
		table.ID()
		table.String("name")
		table.String("email").Unique()
		table.Timestamp("email_verified_at").Nullable()
		table.String("password")
		table.RememberToken()
		table.Timestamps()
		// The PHP users table carries deleted_at: the auth package's
		// 2022_05_05_120500_add_soft_delete_to_users_table migration adds
		// it with $table->softDeletes(), and Ulams\Core\Models\User uses
		// Eloquent's SoftDeletes trait.
		table.SoftDeletes()
	})
}
