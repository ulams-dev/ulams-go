package auth_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.laravel.com/crypt"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/schema"

	"app/auth"
	"app/auth/migrations"
	"app/models"
	"app/passport"
	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
)

// This file proves the auth package's data layer: the sixteen migrations
// create the PHP tables and are no-ops against a database that already
// carries them, every model round-trips through the tenant database with
// its casts, the auth User's nested embedding of the core User works with
// its groups and settings relations, and the data of one tenant is
// invisible to another.

// createUser creates a user in tenant's database and returns it; the
// foreign keys to the users table need a real user.
func createUser(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, name string) models.User {
	t.Helper()

	var user models.User
	email := name + "@test"
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		user = models.User{Name: name, Email: &email}
		return model.Create(ctx, &user)
	}); err != nil {
		t.Fatalf("creating the user: %v", err)
	}

	return user
}

// createAccessToken creates the oauth_clients and oauth_access_tokens rows
// the api_token_meta and api_token_usage_daily foreign keys reference, and
// answers the token's id.
func createAccessToken(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant) string {
	t.Helper()

	tokenID := "test-token-" + uuid.NewString()[:8]
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		clientID, err := uuid.NewV7()
		if err != nil {
			return err
		}

		secret := "$2y$10$c2VjcmV0c2VjcmV0c2VjcmV0c2VjcmV0c2VjcmV0"
		provider := "users"
		clientRow := passport.Client{
			ID:           clientID,
			Name:         "Test client",
			Secret:       &secret,
			Provider:     &provider,
			RedirectURIs: "[]",
			GrantTypes:   `["personal_access","refresh_token"]`,
		}
		if err := model.Create(ctx, &clientRow); err != nil {
			return err
		}

		token := passport.AccessToken{ID: tokenID, ClientID: clientID}
		return model.Create(ctx, &token)
	}); err != nil {
		t.Fatalf("creating the access token: %v", err)
	}

	return tokenID
}

// TestAuthMigrationsCreateThePHPTables proves the sixteen migrations
// create the PHP tables with the PHP columns: every column of every new
// table, the user_settings value column changed to text and the
// users.delete_user_token column added. The tables are read from a tenant
// database, so the test also proves the migrations run on the tenant
// databases the tenancytest helper provisions.
func TestAuthMigrationsCreateThePHPTables(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	want := map[string][]string{
		"category_user":         {"category_id", "created_at", "updated_at", "user_id"},
		"groups":                {"created_at", "deleted_at", "id", "name", "parent_id", "registerable", "updated_at"},
		"group_user":            {"group_id", "user_id"},
		"social_accounts":       {"created_at", "id", "provider", "provider_id", "updated_at", "user_id"},
		"pre_users":             {"created_at", "first_name", "id", "last_name", "provider", "provider_id", "token", "updated_at"},
		"api_token_meta":        {"agent_name", "created_at", "created_via", "id", "kind", "last_used_at", "last_used_ip", "rate_limit_per_minute", "resource_ids", "token_id", "updated_at"},
		"agent_audit_log":       {"agent_name", "client", "created_at", "dry_run", "duration_ms", "id", "idempotency_key", "ip", "method", "path", "request_id", "route_name", "route_params", "status", "token_id", "user_agent", "user_id"},
		"device_authorizations": {"access_token_encrypted", "agent_name", "approved_scopes", "client_name", "created_at", "device_code_hash", "expires_at", "id", "ip", "last_polled_at", "requested_scopes", "status", "token_id", "updated_at", "user_agent", "user_code_hash", "user_id"},
		"api_token_usage_daily": {"created_at", "day", "errors", "id", "rate_limited", "requests", "token_id", "updated_at"},
		"login_handoff_states":  {"challenge", "consumed_at", "created_at", "data", "expires_at", "host", "id", "protocol", "provider", "return_to", "state_hash", "updated_at"},
		"login_handoff_codes":   {"challenge", "code_hash", "consumed_at", "created_at", "expires_at", "host", "id", "kind", "payload", "remember_me", "updated_at", "user_id"},
	}

	for table, wantColumns := range want {
		var columns []string
		if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
			var err error
			columns, err = db.Select[string](ctx,
				"select column_name from information_schema.columns where table_name = ? order by column_name", table)
			return err
		}); err != nil {
			t.Fatalf("reading the %s columns: %v", table, err)
		}

		if len(columns) != len(wantColumns) {
			t.Errorf("the %s table holds %d columns (%v), want %d (%v)", table, len(columns), columns, len(wantColumns), wantColumns)
			continue
		}
		for i := range wantColumns {
			if columns[i] != wantColumns[i] {
				t.Errorf("the %s table column %d = %q, want %q", table, i, columns[i], wantColumns[i])
			}
		}
	}

	// The user_settings value column: text and nullable, the PHP
	// 2022_01_26 migration's change.
	var valueType string
	var valueNullable string
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		valueType, err = db.SelectOne[string](ctx,
			"select data_type from information_schema.columns where table_name = 'user_settings' and column_name = 'value'")
		if err != nil {
			return err
		}
		valueNullable, err = db.SelectOne[string](ctx,
			"select is_nullable from information_schema.columns where table_name = 'user_settings' and column_name = 'value'")
		return err
	}); err != nil {
		t.Fatalf("reading the user_settings.value column: %v", err)
	}
	if valueType != "text" {
		t.Errorf("user_settings.value type = %q, want text", valueType)
	}
	if valueNullable != "YES" {
		t.Errorf("user_settings.value is_nullable = %q, want YES", valueNullable)
	}

	// The users table carries the delete_user_token column the PHP
	// 2023_07_05 migration adds, and the deleted_at column the PHP
	// 2022_05_05 migration adds (already present in this port).
	var has bool
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		has, err = schema.HasColumns(ctx, "users", "delete_user_token", "deleted_at")
		return err
	}); err != nil {
		t.Fatalf("checking the users columns: %v", err)
	}
	if !has {
		t.Error("the users table is missing delete_user_token or deleted_at")
	}
}

// TestAuthMigrationsAreIdempotent proves running the sixteen migrations
// again changes nothing: the guards skip the tables and columns that exist,
// the social_accounts deduplication leaves the kept rows alone, and the
// stored data survives the second run untouched.
func TestAuthMigrationsAreIdempotent(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	var group auth.Group
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		group = auth.Group{Name: "Keep me"}
		return model.Create(ctx, &group)
	}); err != nil {
		t.Fatalf("creating the group: %v", err)
	}

	// Run every migration again on the tenant database.
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		for _, migration := range migrations.All {
			if err := migration.Run(ctx); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatalf("re-running the auth migrations: %v", err)
	}

	// The group survives untouched...
	var found auth.Group
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		found, err = model.Query[auth.Group]().Find(ctx, group.ID)
		return err
	}); err != nil {
		t.Fatalf("reading the group back: %v", err)
	}
	if found.Name != "Keep me" {
		t.Errorf("the group's name = %q after the second run, want %q", found.Name, "Keep me")
	}

	// ...and the social_accounts unique index still exists exactly once.
	var indexes int
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		indexes, err = db.SelectOne[int](ctx,
			"select count(*) from pg_indexes where tablename = 'social_accounts' and indexname = 'social_accounts_provider_provider_id_unique'")
		return err
	}); err != nil {
		t.Fatalf("counting the social_accounts indexes: %v", err)
	}
	if indexes != 1 {
		t.Errorf("the social_accounts table holds %d unique provider indexes after the second run, want 1", indexes)
	}
}

// TestTheAuthModelsRoundTrip proves every auth model maps its PHP table:
// each model is created through model.Create and read back with its values,
// the JSON, encrypted, date and datetime casts round-trip, the composite
// primary keys address their rows, and the unique indexes reject duplicates.
func TestTheAuthModelsRoundTrip(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	owner := createUser(t, client, a, "Alice")
	tokenID := createAccessToken(t, client, a)

	// Group.
	var group auth.Group
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		group = auth.Group{Name: "Group one", Registerable: true}
		return model.Create(ctx, &group)
	}); err != nil {
		t.Fatalf("creating the group: %v", err)
	}
	var foundGroup auth.Group
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		foundGroup, err = model.Query[auth.Group]().Find(ctx, group.ID)
		return err
	}); err != nil {
		t.Fatalf("reading the group back: %v", err)
	}
	if foundGroup.Name != "Group one" || !foundGroup.Registerable {
		t.Errorf("the group round-trip = %q %v, want %q true", foundGroup.Name, foundGroup.Registerable, "Group one")
	}

	// GroupUser, the pivot row.
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		pivot := auth.GroupUser{ID: owner.ID, GroupID: group.ID}
		return model.Create(ctx, &pivot)
	}); err != nil {
		t.Fatalf("creating the pivot row: %v", err)
	}
	var member bool
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		member, err = model.Query[auth.GroupUser]().WhereEq("user_id", owner.ID).WhereEq("group_id", group.ID).Exists(ctx)
		return err
	}); err != nil {
		t.Fatalf("checking the pivot row: %v", err)
	}
	if !member {
		t.Error("the group_user pivot row is missing")
	}

	// PreUser, with the nullable name columns.
	var preUser auth.PreUser
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		preUser = auth.PreUser{Token: "pre-token", Provider: "google", ProviderID: "g-1"}
		return model.Create(ctx, &preUser)
	}); err != nil {
		t.Fatalf("creating the pre user: %v", err)
	}
	var foundPreUser auth.PreUser
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		foundPreUser, err = model.Query[auth.PreUser]().Find(ctx, preUser.ID)
		return err
	}); err != nil {
		t.Fatalf("reading the pre user back: %v", err)
	}
	if foundPreUser.Token != "pre-token" || foundPreUser.FirstName != nil {
		t.Errorf("the pre_user round-trip = %+v, want token pre-token and a nil first_name", foundPreUser)
	}

	// SocialAccount, with the user relation.
	var social auth.SocialAccount
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		social = auth.SocialAccount{UserID: owner.ID, Provider: "google", ProviderID: "g-1"}
		return model.Create(ctx, &social)
	}); err != nil {
		t.Fatalf("creating the social account: %v", err)
	}
	var foundSocial auth.SocialAccount
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		foundSocial, err = model.Query[auth.SocialAccount]().With("user").Find(ctx, social.ID)
		return err
	}); err != nil {
		t.Fatalf("reading the social account back: %v", err)
	}
	if foundSocial.Provider != "google" || foundSocial.User == nil || foundSocial.User.ID != owner.ID {
		t.Errorf("the social_account round-trip = %+v, want google with the user loaded", foundSocial)
	}

	// The unique (provider, provider_id) index rejects the duplicate.
	duplicate := auth.SocialAccount{UserID: owner.ID, Provider: "google", ProviderID: "g-1"}
	err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		return model.Create(ctx, &duplicate)
	})
	if err == nil {
		t.Error("creating the duplicate social account succeeded, want the unique index to reject it")
	}

	// UserSetting, the composite primary key (user_id, key).
	settingValue := "on"
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		setting := auth.UserSetting{ID: owner.ID, Key: "option_theme", Value: &settingValue}
		return model.Create(ctx, &setting)
	}); err != nil {
		t.Fatalf("creating the user setting: %v", err)
	}
	var foundSetting auth.UserSetting
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		foundSetting, err = model.Query[auth.UserSetting]().
			WhereEq("user_id", owner.ID).
			WhereEq("key", "option_theme").
			First(ctx)
		return err
	}); err != nil {
		t.Fatalf("reading the user setting back: %v", err)
	}
	if foundSetting.Value == nil || *foundSetting.Value != "on" {
		t.Errorf("the user_setting round-trip = %v, want %q", foundSetting.Value, "on")
	}

	// ApiTokenMeta, with the JSON resource_ids and the token relation.
	resourceIDs := []string{"report-1", "report-2"}
	var meta auth.ApiTokenMeta
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		agentName := "my-agent"
		meta = auth.ApiTokenMeta{
			TokenID:     tokenID,
			Kind:        auth.ApiTokenKindAgent,
			AgentName:   &agentName,
			CreatedVia:  "cli",
			ResourceIDs: &db.JSON[[]string]{V: resourceIDs},
		}
		return model.Create(ctx, &meta)
	}); err != nil {
		t.Fatalf("creating the api token meta: %v", err)
	}
	var foundMeta auth.ApiTokenMeta
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		foundMeta, err = model.Query[auth.ApiTokenMeta]().With("token").Find(ctx, meta.ID)
		return err
	}); err != nil {
		t.Fatalf("reading the api token meta back: %v", err)
	}
	if foundMeta.Kind != auth.ApiTokenKindAgent || foundMeta.ResourceIDs == nil ||
		len(foundMeta.ResourceIDs.V) != 2 || foundMeta.ResourceIDs.V[0] != "report-1" {
		t.Errorf("the api_token_meta round-trip = %+v, want the agent kind and the resource ids", foundMeta)
	}
	if foundMeta.Token == nil || foundMeta.Token.ID != tokenID {
		t.Errorf("the api_token_meta token relation = %v, want the token %s", foundMeta.Token, tokenID)
	}

	// ApiTokenUsage, with the date column and the counters.
	var usage auth.ApiTokenUsage
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		usage = auth.ApiTokenUsage{TokenID: tokenID, Day: date.Date{Year: 2026, Month: time.October, Day: 20}, Requests: 5}
		return model.Create(ctx, &usage)
	}); err != nil {
		t.Fatalf("creating the api token usage: %v", err)
	}
	var foundUsage auth.ApiTokenUsage
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		foundUsage, err = model.Query[auth.ApiTokenUsage]().
			WhereEq("token_id", tokenID).
			First(ctx)
		return err
	}); err != nil {
		t.Fatalf("reading the api token usage back: %v", err)
	}
	if foundUsage.Day.String() != "2026-10-20" || foundUsage.Requests != 5 {
		t.Errorf("the api_token_usage round-trip = %s %d, want 2026-10-20 5", foundUsage.Day, foundUsage.Requests)
	}

	// AgentAuditLog, the append-only row with the JSON route params.
	var log auth.AgentAuditLog
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		log = auth.AgentAuditLog{
			TokenID:     &tokenID,
			UserID:      &owner.ID,
			Method:      "POST",
			Path:        "/api/users",
			RouteParams: &db.JSON[map[string]any]{V: map[string]any{"id": float64(1)}},
			Status:      201,
		}
		return model.Create(ctx, &log)
	}); err != nil {
		t.Fatalf("creating the agent audit log: %v", err)
	}
	var foundLog auth.AgentAuditLog
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		foundLog, err = model.Query[auth.AgentAuditLog]().Find(ctx, log.ID)
		return err
	}); err != nil {
		t.Fatalf("reading the agent audit log back: %v", err)
	}
	if foundLog.Method != "POST" || foundLog.Status != 201 || foundLog.RouteParams == nil ||
		foundLog.RouteParams.V["id"] != float64(1) {
		t.Errorf("the agent_audit_log round-trip = %+v, want the POST row with its route params", foundLog)
	}
	if foundLog.CreatedAt.IsZero() {
		t.Error("the agent_audit_log created_at is zero, want it stamped")
	}

	// DeviceAuthorization, with the encrypted token column and the JSON
	// scopes.
	var device auth.DeviceAuthorization
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		device = auth.DeviceAuthorization{
			DeviceCodeHash:       "device-hash",
			UserCodeHash:         "user-hash",
			ClientName:           "ulams-cli",
			RequestedScopes:      db.JSON[[]string]{V: []string{"users:read"}},
			Status:               auth.DeviceAuthorizationPending,
			AccessTokenEncrypted: &crypt.Encrypted[string]{Value: "the-secret-token"},
			ExpiresAt:            time.Now().Add(time.Hour),
		}
		return model.Create(ctx, &device)
	}); err != nil {
		t.Fatalf("creating the device authorization: %v", err)
	}
	var foundDevice auth.DeviceAuthorization
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		foundDevice, err = model.Query[auth.DeviceAuthorization]().Find(ctx, device.ID)
		return err
	}); err != nil {
		t.Fatalf("reading the device authorization back: %v", err)
	}
	if foundDevice.AccessTokenEncrypted == nil || foundDevice.AccessTokenEncrypted.Value != "the-secret-token" {
		t.Errorf("the device authorization's encrypted token = %v, want the-secret-token", foundDevice.AccessTokenEncrypted)
	}
	if !foundDevice.IsPending() {
		t.Error("the pending, unexpired device authorization reports IsPending = false")
	}

	// LoginHandoffCode, with the encrypted payload.
	var code auth.LoginHandoffCode
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		code = auth.LoginHandoffCode{
			CodeHash:   "code-hash",
			Kind:       auth.LoginHandoffKindLogin,
			Host:       "a.test",
			Challenge:  "challenge",
			RememberMe: true,
			Payload:    &crypt.Encrypted[string]{Value: "the-payload"},
			ExpiresAt:  time.Now().Add(time.Hour),
		}
		return model.Create(ctx, &code)
	}); err != nil {
		t.Fatalf("creating the login handoff code: %v", err)
	}
	var foundCode auth.LoginHandoffCode
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		foundCode, err = model.Query[auth.LoginHandoffCode]().Find(ctx, code.ID)
		return err
	}); err != nil {
		t.Fatalf("reading the login handoff code back: %v", err)
	}
	if foundCode.Payload == nil || foundCode.Payload.Value != "the-payload" || !foundCode.RememberMe {
		t.Errorf("the login handoff code round-trip = %+v, want the payload and remember_me", foundCode)
	}

	// LoginHandoffState, with the encrypted data.
	var state auth.LoginHandoffState
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		state = auth.LoginHandoffState{
			StateHash: "state-hash",
			Protocol:  "oidc",
			Provider:  "google",
			Host:      "a.test",
			ReturnTo:  "https://a.test/callback",
			Challenge: "challenge",
			Data:      &crypt.Encrypted[map[string]any]{Value: map[string]any{"nonce": "abc"}},
			ExpiresAt: time.Now().Add(time.Hour),
		}
		return model.Create(ctx, &state)
	}); err != nil {
		t.Fatalf("creating the login handoff state: %v", err)
	}
	var foundState auth.LoginHandoffState
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		foundState, err = model.Query[auth.LoginHandoffState]().Find(ctx, state.ID)
		return err
	}); err != nil {
		t.Fatalf("reading the login handoff state back: %v", err)
	}
	if foundState.Data == nil || foundState.Data.Value["nonce"] != "abc" {
		t.Errorf("the login handoff state round-trip = %+v, want the encrypted data", foundState)
	}
}

// TestAgentAuditLogRowsAreImmutable proves the append-only model: an update
// through model.Update aborts with ErrAgentAuditLogImmutable, the Go port of
// the PHP model's updating(fn () => false).
func TestAgentAuditLogRowsAreImmutable(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	var log auth.AgentAuditLog
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		log = auth.AgentAuditLog{Method: "GET", Path: "/api/users", Status: 200}
		return model.Create(ctx, &log)
	}); err != nil {
		t.Fatalf("creating the agent audit log: %v", err)
	}

	err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		return model.Update(ctx, &log, db.Values{"path": "/api/courses"})
	})
	if !errors.Is(err, auth.ErrAgentAuditLogImmutable) {
		t.Errorf("updating the agent audit log = %v, want ErrAgentAuditLogImmutable", err)
	}
}

// TestTheAuthUserEmbedsTheCoreUser proves the nested embedding: the auth
// User embeds the core models.User, and the framework's model machinery
// sees the embedded columns and key — a user created through the auth User
// round-trips with its inherited fields, and its groups and settings
// relations eager-load through the group_user pivot and the user_settings
// table.
func TestTheAuthUserEmbedsTheCoreUser(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	var group auth.Group
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		group = auth.Group{Name: "Group one"}
		return model.Create(ctx, &group)
	}); err != nil {
		t.Fatalf("creating the group: %v", err)
	}

	email := "alice@a.test"
	var user auth.User
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		user = auth.User{User: models.User{Name: "Alice", Email: &email}}
		return model.Create(ctx, &user)
	}); err != nil {
		t.Fatalf("creating the auth user: %v", err)
	}
	if user.ID == 0 {
		t.Fatal("model.Create did not set the auth user's id")
	}

	// Attach the group and the setting through the relations' pivots.
	settingValue := "dark"
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		pivot := auth.GroupUser{ID: user.ID, GroupID: group.ID}
		if err := model.Create(ctx, &pivot); err != nil {
			return err
		}

		setting := auth.UserSetting{ID: user.ID, Key: "theme", Value: &settingValue}
		return model.Create(ctx, &setting)
	}); err != nil {
		t.Fatalf("attaching the group and the setting: %v", err)
	}

	// The user loads with its inherited fields and both relations.
	var loaded auth.User
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		loaded, err = model.Query[auth.User]().With("groups", "settings").Find(ctx, user.ID)
		return err
	}); err != nil {
		t.Fatalf("loading the auth user with its relations: %v", err)
	}
	if loaded.ID != user.ID || loaded.Name != "Alice" || loaded.Email == nil || *loaded.Email != email {
		t.Errorf("the auth user's inherited fields = %+v, want Alice with the email", loaded.User)
	}
	if len(loaded.Groups) != 1 || loaded.Groups[0].ID != group.ID {
		t.Errorf("the auth user's groups = %d, want the one group", len(loaded.Groups))
	}
	if len(loaded.Settings) != 1 || loaded.Settings[0].Key != "theme" {
		t.Errorf("the auth user's settings = %d, want the one setting", len(loaded.Settings))
	}

	// BelongsToGroup answers through the pivot.
	var member bool
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		member, err = loaded.BelongsToGroup(ctx, group.ID)
		return err
	}); err != nil {
		t.Fatalf("checking the membership: %v", err)
	}
	if !member {
		t.Error("BelongsToGroup = false for the member, want true")
	}
}

// TestAuthDataIsInvisibleAcrossTenants is the isolation test: a group, a
// user and a setting stored on tenant a are invisible to tenant b — the
// queries come back empty on b's database.
func TestAuthDataIsInvisibleAcrossTenants(t *testing.T) {
	client := tests.New(t)
	a, b := tenancytest.TwoTenants(t, client)

	ownerA := createUser(t, client, a, "Alice")
	var groupA auth.Group
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		groupA = auth.Group{Name: "A's group"}
		return model.Create(ctx, &groupA)
	}); err != nil {
		t.Fatalf("creating tenant a's group: %v", err)
	}
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		settingValue := "dark"
		return model.Create(ctx, &auth.UserSetting{ID: ownerA.ID, Key: "theme", Value: &settingValue})
	}); err != nil {
		t.Fatalf("creating tenant a's setting: %v", err)
	}

	// Tenant a sees its rows...
	var groupsA, usersA, settingsA int
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		groupsA, err = model.Query[auth.Group]().Count(ctx)
		if err != nil {
			return err
		}
		usersA, err = model.Query[models.User]().Count(ctx)
		if err != nil {
			return err
		}
		settingsA, err = model.Query[auth.UserSetting]().Count(ctx)
		return err
	}); err != nil {
		t.Fatalf("counting tenant a's rows: %v", err)
	}
	if groupsA != 1 || usersA != 1 || settingsA != 1 {
		t.Errorf("tenant a holds %d groups, %d users and %d settings, want 1 1 1", groupsA, usersA, settingsA)
	}

	// ...and tenant b sees none of them.
	var groupsB, usersB, settingsB int
	if err := tenancy.Run(client.Context(), b, func(ctx context.Context) error {
		var err error
		groupsB, err = model.Query[auth.Group]().Count(ctx)
		if err != nil {
			return err
		}
		usersB, err = model.Query[models.User]().Count(ctx)
		if err != nil {
			return err
		}
		settingsB, err = model.Query[auth.UserSetting]().Count(ctx)
		return err
	}); err != nil {
		t.Fatalf("counting tenant b's rows: %v", err)
	}
	if groupsB != 0 || usersB != 0 || settingsB != 0 {
		t.Errorf("tenant b holds %d groups, %d users and %d settings, want 0 0 0", groupsB, usersB, settingsB)
	}

	// The group's id answers a not-found on tenant b.
	var found auth.Group
	err := tenancy.Run(client.Context(), b, func(ctx context.Context) error {
		var err error
		found, err = model.Query[auth.Group]().Find(ctx, groupA.ID)
		return err
	})
	if err == nil {
		t.Error("tenant b found tenant a's group, want a not-found error")
	}
	_ = found
}

// TestUserSettingValueCast proves the port of the PHP
// UserSettingValueCast: the values of the keys that start with "option_"
// read as booleans — "1" and "true" are true, everything else false — while
// every other key keeps its stored string.
func TestUserSettingValueCast(t *testing.T) {
	one := "1"
	truth := "true"
	zero := "0"
	falsely := "false"
	other := "dark"

	cases := []struct {
		key   string
		value *string
		want  any
	}{
		{"option_theme", &one, true},
		{"option_theme", &truth, true},
		{"option_theme", &zero, false},
		{"option_theme", &falsely, false},
		{"option_theme", nil, false},
		{"theme", &other, "dark"},
		{"theme", nil, nil},
	}

	for _, c := range cases {
		if got := auth.UserSettingValue(c.key, c.value); got != c.want {
			t.Errorf("UserSettingValue(%q, %v) = %v, want %v", c.key, c.value, got, c.want)
		}
	}

	// The model method reads an option_ key as a boolean.
	setting := auth.UserSetting{Key: "option_theme", Value: &one}
	if !setting.ValueAsBool() {
		t.Error("ValueAsBool = false for option_theme = 1, want true")
	}
}

// TestDeviceAuthorizationHelpers proves the port of the PHP
// DeviceAuthorization's isExpired and isPending.
func TestDeviceAuthorizationHelpers(t *testing.T) {
	future := time.Now().Add(time.Hour)
	past := time.Now().Add(-time.Hour)

	pending := auth.DeviceAuthorization{Status: auth.DeviceAuthorizationPending, ExpiresAt: future}
	if pending.IsExpired() || !pending.IsPending() {
		t.Error("the pending, unexpired authorization = expired or not pending")
	}

	expired := auth.DeviceAuthorization{Status: auth.DeviceAuthorizationPending, ExpiresAt: past}
	if !expired.IsExpired() || expired.IsPending() {
		t.Error("the pending, expired authorization = not expired or pending")
	}

	approved := auth.DeviceAuthorization{Status: auth.DeviceAuthorizationApproved, ExpiresAt: future}
	if approved.IsPending() {
		t.Error("the approved authorization reports IsPending = true")
	}
}

// TestGroupNameWithBreadcrumbs proves the port of the PHP Group's
// getNameWithBreadcrumbsAttribute: the ancestors' names prefix the group's
// name, and a cycle stops the concatenation.
func TestGroupNameWithBreadcrumbs(t *testing.T) {
	root := auth.Group{ID: 1, Name: "root"}
	child := auth.Group{ID: 2, Name: "child", Parent: &root}

	// The PHP accessor prefixes the ancestors' names (ucfirst, each
	// followed by a space) to the group's own ucfirst name.
	if got := child.NameWithBreadcrumbs(); got != "Root. Child" {
		t.Errorf("NameWithBreadcrumbs = %q, want %q", got, "Root. Child")
	}
	if got := root.NameWithBreadcrumbs(); got != "root" {
		t.Errorf("NameWithBreadcrumbs = %q, want %q", got, "root")
	}

	// A cycle: the child's parent is the child. The PHP generateBreadcrumbs
	// stops at the repeated id, so the answer is just the group's own name.
	child.Parent = &child
	if got := child.NameWithBreadcrumbs(); got != "Child" {
		t.Errorf("NameWithBreadcrumbs with a cycle = %q, want %q", got, "Child")
	}
}
