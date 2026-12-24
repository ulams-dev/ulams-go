package migrations

import "go.laravel.com/db"

var All = []db.Migration{
	{Name: "0001_01_01_000000_create_users_table", Run: createUsersTable},
	{Name: "0001_01_01_000001_create_sessions_table", Run: createSessionsTable},
	{Name: "0001_01_01_000002_create_cache_table", Run: createCacheTable},
	{Name: "0001_01_01_000003_create_jobs_table", Run: createJobsTable},
	{Name: "0001_01_01_000004_create_oauth_access_tokens_table", Run: createOauthAccessTokensTable},
	{Name: "0001_01_01_000005_create_oauth_clients_table", Run: createOauthClientsTable},
	{Name: "0001_01_01_000006_add_name_columns_to_users_table", Run: addNameColumnsToUsersTable},
	{Name: "0001_01_01_000007_add_ulams_user_columns", Run: addUlamsUserColumns},
	{Name: "0001_01_01_000008_create_oauth_refresh_tokens_table", Run: createOauthRefreshTokensTable},
}
