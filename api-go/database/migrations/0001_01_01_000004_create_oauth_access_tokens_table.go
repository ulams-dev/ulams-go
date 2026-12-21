package migrations

import (
	"context"

	"go.laravel.com/schema"
)

// createOauthAccessTokensTable creates the oauth_access_tokens table exactly
// as the PHP migration
// api/database/migrations/2016_06_01_000002_create_oauth_access_tokens_table.php
// does: a string(100) primary key (the JWT's jti), an indexed nullable
// user_id, a uuid client_id, nullable name, scopes and expires_at, and a
// not-null revoked flag. The Go model is app/passport.AccessToken.
func createOauthAccessTokensTable(ctx context.Context) error {
	return schema.Create(ctx, "oauth_access_tokens", func(table *schema.Blueprint) {
		table.String("id").Length(100).Primary()
		table.BigInteger("user_id").Nullable().Unsigned().Index()
		table.UUID("client_id")
		table.String("name").Nullable()
		table.Text("scopes").Nullable()
		table.Boolean("revoked")
		table.Timestamps()
		table.DateTime("expires_at").Nullable()
	})
}