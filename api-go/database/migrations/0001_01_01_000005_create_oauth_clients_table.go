package migrations

import (
	"context"

	"go.laravel.com/schema"
)

// createOauthClientsTable creates the oauth_clients table with its final
// column set: the PHP base migration
// api/database/migrations/2016_06_01_000004_create_oauth_clients_table.php
// plus the Passport 13 upgrade
// api/database/migrations/2026_10_08_140000_upgrade_oauth_clients_to_passport_13.php.
// The upgrade replaced user_id with the owner_type/owner_id morph pair,
// redirect with the redirect_uris JSON array, and personal_access_client and
// password_client with the grant_types JSON array, and changed secret to an
// unbounded nullable string holding a hash. The Go model is
// app/passport.Client.
func createOauthClientsTable(ctx context.Context) error {
	return schema.Create(ctx, "oauth_clients", func(table *schema.Blueprint) {
		table.UUID("id").Primary()
		table.NullableMorphs("owner")
		table.String("name")
		table.String("secret").Nullable()
		table.String("provider").Nullable()
		table.Text("redirect_uris")
		table.Text("grant_types")
		table.Boolean("revoked")
		table.Timestamps()
	})
}