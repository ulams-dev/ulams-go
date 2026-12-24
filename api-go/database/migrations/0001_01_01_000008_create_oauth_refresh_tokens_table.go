package migrations

import (
	"context"

	"go.laravel.com/schema"
)

// createOauthRefreshTokensTable creates the oauth_refresh_tokens table
// exactly as the PHP migration
// api/database/migrations/2016_06_01_000003_create_oauth_refresh_tokens_table.php
// does: a string(100) primary key, an indexed access_token_id, a not-null
// revoked flag and a nullable expires_at. The Go code reaches the table
// through the query builder — the RevokeUserTokens listener revokes the
// refresh tokens of a blocked or deleted user, the way the PHP listener does
// through DB::table — so the table carries no model.
func createOauthRefreshTokensTable(ctx context.Context) error {
	return schema.Create(ctx, "oauth_refresh_tokens", func(table *schema.Blueprint) {
		table.String("id").Length(100).Primary()
		table.String("access_token_id").Length(100).Index()
		table.Boolean("revoked")
		table.DateTime("expires_at").Nullable()
	})
}