// Package migrations holds the auth package's database migrations: the
// sixteen PHP migrations under api/packages/auth/database/migrations, each
// ported as one guarded Go migration under the same name and in the same
// order, so running them against a database the PHP application already
// migrated is a no-op. The columns follow the PHP schema's naming exactly.
//
// Two of the sixteen are no-ops against a database this port already
// migrated: users.deleted_at (2022_05_05) already exists — the scaffold's
// users migration and the core package carry it — and the migration still
// guards on the column so it is a no-op either way. See
// port/packages/auth/deviations.md.
package migrations

import (
	"context"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/schema"
)

// createCategoryUserTable creates the category_user pivot, the Go port of
// the PHP migration 2020_12_28_103405_create_category_user_table: user_id
// and category_id, both indexed, the timestamps, the composite primary key
// and the user_id foreign key to the users table with cascade delete. The
// PHP migration's foreign key to the categories table is commented out and
// stays out: the categories table belongs to the categories package, which
// is not ported yet.
func createCategoryUserTable(ctx context.Context) error {
	exists, err := schema.HasTable(ctx, "category_user")
	if err != nil {
		return err
	}
	if exists {
		return nil
	}

	return schema.Create(ctx, "category_user", func(table *schema.Blueprint) {
		table.BigInteger("user_id").Unsigned().Index()
		table.BigInteger("category_id").Unsigned().Index()
		table.Timestamps()

		table.Foreign("user_id").References("users").CascadeOnDelete()
		// The PHP migration's foreign key to categories is commented out:
		// $table->foreign('category_id')->references('id')->on('categories')->onDelete('cascade');

		table.Primary("user_id", "category_id")
	})
}

// createUserGroupsTables creates the groups and group_user tables, the Go
// port of the PHP migration 2021_08_31_000000_create_user_groups_tables:
// groups (id, timestamps, name) and the group_user pivot (group_id, user_id,
// the composite primary key and both foreign keys with cascade delete).
func createUserGroupsTables(ctx context.Context) error {
	groupsExist, err := schema.HasTable(ctx, "groups")
	if err != nil {
		return err
	}
	if !groupsExist {
		if err := schema.Create(ctx, "groups", func(table *schema.Blueprint) {
			table.ID()
			table.Timestamps()
			table.String("name")
		}); err != nil {
			return err
		}
	}

	pivotExists, err := schema.HasTable(ctx, "group_user")
	if err != nil {
		return err
	}
	if pivotExists {
		return nil
	}

	return schema.Create(ctx, "group_user", func(table *schema.Blueprint) {
		table.BigInteger("group_id").Unsigned().Index()
		table.BigInteger("user_id").Unsigned().Index()

		table.Foreign("group_id").References("groups").CascadeOnDelete()
		table.Foreign("user_id").References("users").CascadeOnDelete()

		table.Primary("user_id", "group_id")
	})
}

// addFieldsToGroupsTable adds the registerable flag and the parent_id
// column to the groups table, the Go port of the PHP migration
// 2021_09_16_000000_add_fields_to_groups_table. The PHP migration uses
// foreignId('parent_id') without a foreign key constraint; the column is a
// plain unsigned bigint here, matching it.
func addFieldsToGroupsTable(ctx context.Context) error {
	existing, err := schema.Columns(ctx, "groups")
	if err != nil {
		return err
	}

	have := make(map[string]bool, len(existing))
	for _, column := range existing {
		have[strings.ToLower(column.Name)] = true
	}

	if have["registerable"] && have["parent_id"] {
		return nil
	}

	return schema.Alter(ctx, "groups", func(table *schema.Blueprint) {
		if !have["registerable"] {
			table.Boolean("registerable").Default(false)
		}
		if !have["parent_id"] {
			table.BigInteger("parent_id").Unsigned().Nullable()
		}
	})
}

// changeUserSettingsValueFieldType changes the user_settings value column
// to text, the Go port of the PHP migration
// 2022_01_26_130000_change_user_settings_value_field_type_. The table is
// the core package's (migration 2021_02_01_181131, which sorts before this
// one); only the column change is ported here. The guard skips a column
// that already holds text, so a PHP-migrated database is left alone.
func changeUserSettingsValueFieldType(ctx context.Context) error {
	exists, err := schema.HasTable(ctx, "user_settings")
	if err != nil {
		return err
	}
	if !exists {
		return nil
	}

	existing, err := schema.Columns(ctx, "user_settings")
	if err != nil {
		return err
	}

	for _, column := range existing {
		if strings.ToLower(column.Name) != "value" {
			continue
		}
		if strings.Contains(column.Type, "text") && column.Nullable {
			return nil
		}
	}

	return schema.Alter(ctx, "user_settings", func(table *schema.Blueprint) {
		table.Text("value").Nullable().Change()
	})
}

// addSoftDeleteToUsersTable adds the deleted_at column to the users table,
// the Go port of the PHP migration 2022_05_05_120500_add_soft_delete_to_users_table.
// The column already exists in this port — the scaffold's users migration
// creates it and the core package's models.User carries it — so against a
// database this port or the PHP application migrated, the guard makes the
// migration a no-op. See port/packages/auth/deviations.md.
func addSoftDeleteToUsersTable(ctx context.Context) error {
	has, err := schema.HasColumns(ctx, "users", "deleted_at")
	if err != nil {
		return err
	}
	if has {
		return nil
	}

	return schema.Alter(ctx, "users", func(table *schema.Blueprint) {
		table.Timestamp("deleted_at").Nullable()
	})
}

// createSocialAccountsTable creates the social_accounts table, the Go port
// of the PHP migration 2023_02_12_080500_create_social_accounts_table: the
// id, the user_id foreign key to the users table (no cascade, matching the
// PHP migration), the provider pair and the timestamps. The unique
// (provider, provider_id) index arrives with migration
// 2026_10_22_100100, as in PHP.
func createSocialAccountsTable(ctx context.Context) error {
	exists, err := schema.HasTable(ctx, "social_accounts")
	if err != nil {
		return err
	}
	if exists {
		return nil
	}

	return schema.Create(ctx, "social_accounts", func(table *schema.Blueprint) {
		table.ID()
		table.BigInteger("user_id").Unsigned()
		table.String("provider")
		table.String("provider_id")
		table.Timestamps()

		table.Foreign("user_id").References("users")
	})
}

// createPreUsersTable creates the pre_users table, the Go port of the PHP
// migration 2023_02_12_090500_create_pre_users_table: the id, the nullable
// name columns, the token, the provider pair and the timestamps.
func createPreUsersTable(ctx context.Context) error {
	exists, err := schema.HasTable(ctx, "pre_users")
	if err != nil {
		return err
	}
	if exists {
		return nil
	}

	return schema.Create(ctx, "pre_users", func(table *schema.Blueprint) {
		table.ID()
		table.String("first_name").Nullable()
		table.String("last_name").Nullable()
		table.String("token")
		table.String("provider")
		table.String("provider_id")
		table.Timestamps()
	})
}

// addDeleteUserTokenColumnToUsersTable adds the delete_user_token column to
// the users table, the Go port of the PHP migration
// 2023_07_05_113318_add_delete_user_token_column_to_users_table: a nullable
// longText column.
func addDeleteUserTokenColumnToUsersTable(ctx context.Context) error {
	has, err := schema.HasColumns(ctx, "users", "delete_user_token")
	if err != nil {
		return err
	}
	if has {
		return nil
	}

	return schema.Alter(ctx, "users", func(table *schema.Blueprint) {
		table.LongText("delete_user_token").Nullable()
	})
}

// addSoftDeleteToGroupsTable adds the deleted_at column to the groups
// table, the Go port of the PHP migration
// 2023_10_17_095647_add_soft_delete_to_groups_table.
func addSoftDeleteToGroupsTable(ctx context.Context) error {
	has, err := schema.HasColumns(ctx, "groups", "deleted_at")
	if err != nil {
		return err
	}
	if has {
		return nil
	}

	return schema.Alter(ctx, "groups", func(table *schema.Blueprint) {
		table.Timestamp("deleted_at").Nullable()
	})
}

// createApiTokenMetaTable creates the api_token_meta table, the Go port of
// the PHP migration 2026_10_10_100000_create_api_token_meta_table: the id,
// the unique token_id foreign key to the oauth_access_tokens table with
// cascade delete, the kind and created_via flags with their PHP defaults,
// the nullable rate limit, last-used columns and the timestamps. The
// resource_ids column arrives with migration 2026_10_30_110000, as in PHP.
func createApiTokenMetaTable(ctx context.Context) error {
	exists, err := schema.HasTable(ctx, "api_token_meta")
	if err != nil {
		return err
	}
	if exists {
		return nil
	}

	return schema.Create(ctx, "api_token_meta", func(table *schema.Blueprint) {
		table.ID()
		table.String("token_id").Length(100).Unique()
		table.String("kind").Length(16).Default("cli") // cli | agent | ci | integration
		table.String("agent_name").Length(100).Nullable()
		table.String("created_via").Length(16).Default("admin") // admin | cli | device
		table.Integer("rate_limit_per_minute").Unsigned().Nullable()
		table.Timestamp("last_used_at").Nullable()
		table.String("last_used_ip").Length(45).Nullable()
		table.Timestamps()

		table.Foreign("token_id").References("oauth_access_tokens").CascadeOnDelete()
	})
}

// createAgentAuditLogTable creates the agent_audit_log table, the Go port
// of the PHP migration 2026_10_10_100100_create_agent_audit_log_table: the
// append-only record of what scoped tokens did (ADR 0074). No foreign keys
// on purpose — the rows must outlive a revoked or purged token — and no
// updated_at: the rows are immutable.
func createAgentAuditLogTable(ctx context.Context) error {
	exists, err := schema.HasTable(ctx, "agent_audit_log")
	if err != nil {
		return err
	}
	if exists {
		return nil
	}

	return schema.Create(ctx, "agent_audit_log", func(table *schema.Blueprint) {
		table.ID()
		table.String("token_id").Length(100).Nullable()
		table.BigInteger("user_id").Unsigned().Nullable()
		table.String("agent_name").Length(100).Nullable()
		table.String("client").Length(32).Nullable() // X-Ulams-Client: cli | mcp | ...
		table.String("user_agent").Length(255).Nullable()
		table.String("method").Length(8)
		table.String("route_name").Length(150).Nullable()
		table.String("path").Length(500)
		table.JSON("route_params").Nullable()
		table.SmallInteger("status").Unsigned()
		table.Boolean("dry_run").Default(false)
		table.String("idempotency_key").Length(255).Nullable()
		table.String("request_id").Length(64).Nullable()
		table.Integer("duration_ms").Unsigned().Nullable()
		table.String("ip").Length(45).Nullable()
		table.Timestamp("created_at").UseCurrent()

		table.Index("token_id", "created_at")
		table.Index("user_id", "created_at")
		table.Index("created_at")
	})
}

// createDeviceAuthorizationsTable creates the device_authorizations table,
// the Go port of the PHP migration
// 2026_10_10_100200_create_device_authorizations_table: RFC 8628 device
// login (ADR 0075). Codes are kept only as keyed hashes; the scoped token
// minted on approval waits encrypted until the first poll collects it.
func createDeviceAuthorizationsTable(ctx context.Context) error {
	exists, err := schema.HasTable(ctx, "device_authorizations")
	if err != nil {
		return err
	}
	if exists {
		return nil
	}

	return schema.Create(ctx, "device_authorizations", func(table *schema.Blueprint) {
		table.ID()
		table.String("device_code_hash").Length(64).Unique()
		table.String("user_code_hash").Length(64).Index()
		table.String("client_name").Length(100)
		table.String("agent_name").Length(100).Nullable()
		table.JSON("requested_scopes")
		table.JSON("approved_scopes").Nullable()
		table.String("status").Length(16).Default("pending") // pending | approved | denied | consumed | expired
		table.BigInteger("user_id").Unsigned().Nullable()
		table.String("token_id").Length(100).Nullable()
		table.Text("access_token_encrypted").Nullable()
		table.String("ip").Length(45).Nullable()
		table.String("user_agent").Length(255).Nullable()
		table.Timestamp("last_polled_at").Nullable()
		table.Timestamp("expires_at").Index()
		table.Timestamps()
	})
}

// createApiTokenUsageDailyTable creates the api_token_usage_daily table,
// the Go port of the PHP migration
// 2026_10_20_310000_create_api_token_usage_daily_table: request counters
// per scoped token and day (Phase 7.3 "usage stats"). Counts only; a row is
// created on the first request of a day.
func createApiTokenUsageDailyTable(ctx context.Context) error {
	exists, err := schema.HasTable(ctx, "api_token_usage_daily")
	if err != nil {
		return err
	}
	if exists {
		return nil
	}

	return schema.Create(ctx, "api_token_usage_daily", func(table *schema.Blueprint) {
		table.ID()
		table.String("token_id").Length(100)
		table.Date("day")
		table.Integer("requests").Unsigned().Default(0)
		// 4xx and 5xx answers except 429
		table.Integer("errors").Unsigned().Default(0)
		// refused by the token's own rate limit
		table.Integer("rate_limited").Unsigned().Default(0)
		table.Timestamps()

		table.Unique("token_id", "day")
		table.Foreign("token_id").References("oauth_access_tokens").CascadeOnDelete()
	})
}

// createLoginHandoffTables creates the login_handoff_states and
// login_handoff_codes tables, the Go port of the PHP migration
// 2026_10_22_100000_create_login_handoff_tables: the browser login hand-off
// (ADR 0121). Only hashes of the secrets are stored; both kinds of row are
// single use.
func createLoginHandoffTables(ctx context.Context) error {
	statesExist, err := schema.HasTable(ctx, "login_handoff_states")
	if err != nil {
		return err
	}
	if !statesExist {
		if err := schema.Create(ctx, "login_handoff_states", func(table *schema.Blueprint) {
			table.ID()
			table.String("state_hash").Length(64).Unique()
			table.String("protocol").Length(16)
			table.String("provider").Length(64)
			// host of the tenant API that started the login; the callback must arrive on the same host
			table.String("host").Length(255)
			table.Text("return_to")
			// S256 challenge of the verifier the front end keeps in its own httpOnly cookie
			table.String("challenge").Length(64)
			table.Text("data").Nullable()
			table.Timestamp("expires_at").Index()
			table.Timestamp("consumed_at").Nullable()
			table.Timestamps()
		}); err != nil {
			return err
		}
	}

	codesExist, err := schema.HasTable(ctx, "login_handoff_codes")
	if err != nil {
		return err
	}
	if codesExist {
		return nil
	}

	return schema.Create(ctx, "login_handoff_codes", func(table *schema.Blueprint) {
		table.ID()
		table.String("code_hash").Length(64).Unique()
		table.String("kind").Length(16) // login | complete
		table.String("host").Length(255)
		table.BigInteger("user_id").Unsigned().Nullable()
		table.String("challenge").Length(64)
		table.Boolean("remember_me").Default(false)
		table.Text("payload").Nullable() // encrypted
		table.Timestamp("expires_at").Index()
		table.Timestamp("consumed_at").Nullable()
		table.Timestamps()
	})
}

// addUniqueProviderIndexToSocialAccounts removes the duplicate social
// accounts and adds the unique (provider, provider_id) index, the Go port
// of the PHP migration
// 2026_10_22_100100_add_unique_provider_index_to_social_accounts: one
// account per provider identity, duplicates removed first (the oldest kept,
// MIN(id) per provider+provider_id). The data step runs only when the index
// is missing, so a database that already carries it is a no-op.
func addUniqueProviderIndexToSocialAccounts(ctx context.Context) error {
	has, err := schema.HasUnique(ctx, "social_accounts", "social_accounts_provider_provider_id_unique")
	if err != nil {
		return err
	}
	if has {
		return nil
	}

	// The PHP migration's data step, verbatim: delete every row whose id is
	// not the smallest id of its provider+provider_id group.
	if _, err := db.Exec(ctx,
		"DELETE FROM social_accounts WHERE id NOT IN "+
			"(SELECT keep_id FROM (SELECT MIN(id) AS keep_id FROM social_accounts GROUP BY provider, provider_id) AS kept)",
	); err != nil {
		return err
	}

	return schema.Alter(ctx, "social_accounts", func(table *schema.Blueprint) {
		table.Unique("provider", "provider_id").Name("social_accounts_provider_provider_id_unique")
	})
}

// addResourceIdsToApiTokenMetaTable adds the resource_ids column to the
// api_token_meta table, the Go port of the PHP migration
// 2026_10_30_110000_add_resource_ids_to_api_token_meta_table: a scoped
// token can be limited to named resources (ADR 0194); null means no limit.
func addResourceIdsToApiTokenMetaTable(ctx context.Context) error {
	has, err := schema.HasColumns(ctx, "api_token_meta", "resource_ids")
	if err != nil {
		return err
	}
	if has {
		return nil
	}

	return schema.Alter(ctx, "api_token_meta", func(table *schema.Blueprint) {
		table.JSON("resource_ids").Nullable()
	})
}

// All lists the package's migrations; the application registers them with
// Registrar.Migrations. The migrator orders migrations by name, so these
// run after the users, user_settings and oauth_access_tokens tables exist
// and their foreign keys resolve.
var All = []db.Migration{
	{Name: "2020_12_28_103405_create_category_user_table", Run: createCategoryUserTable},
	{Name: "2021_08_31_000000_create_user_groups_tables", Run: createUserGroupsTables},
	{Name: "2021_09_16_000000_add_fields_to_groups_table", Run: addFieldsToGroupsTable},
	{Name: "2022_01_26_130000_change_user_settings_value_field_type_", Run: changeUserSettingsValueFieldType},
	{Name: "2022_05_05_120500_add_soft_delete_to_users_table", Run: addSoftDeleteToUsersTable},
	{Name: "2023_02_12_080500_create_social_accounts_table", Run: createSocialAccountsTable},
	{Name: "2023_02_12_090500_create_pre_users_table", Run: createPreUsersTable},
	{Name: "2023_07_05_113318_add_delete_user_token_column_to_users_table", Run: addDeleteUserTokenColumnToUsersTable},
	{Name: "2023_10_17_095647_add_soft_delete_to_groups_table", Run: addSoftDeleteToGroupsTable},
	{Name: "2026_10_10_100000_create_api_token_meta_table", Run: createApiTokenMetaTable},
	{Name: "2026_10_10_100100_create_agent_audit_log_table", Run: createAgentAuditLogTable},
	{Name: "2026_10_10_100200_create_device_authorizations_table", Run: createDeviceAuthorizationsTable},
	{Name: "2026_10_20_310000_create_api_token_usage_daily_table", Run: createApiTokenUsageDailyTable},
	{Name: "2026_10_22_100000_create_login_handoff_tables", Run: createLoginHandoffTables},
	{Name: "2026_10_22_100100_add_unique_provider_index_to_social_accounts", Run: addUniqueProviderIndexToSocialAccounts},
	{Name: "2026_10_30_110000_add_resource_ids_to_api_token_meta_table", Run: addResourceIdsToApiTokenMetaTable},
}
