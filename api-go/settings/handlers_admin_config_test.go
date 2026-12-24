package settings_test

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/eventtest"
	"go.laravel.com/laraveltest"

	"app/settings"
	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
)

// This file ports the settings package's admin config endpoint tests: the
// ConfigApiTest PHPUnit test
// (api/packages/settings/tests/API/ConfigApiTest.php) — the admin config
// list (test_get_admin) and the admin config update (test_update, including
// the SettingPackageConfigUpdated dispatch assertion) — plus the
// two-tenant isolation test every new endpoint gets. The public config
// endpoint (test_get_public) is already ported in handlers_test.go
// (TestAnonymousConfigList).
//
// The config fixtures come from the Go counterpart of the PHP test's setUp:
// the two config keys the PHP test registers — test_config_file.test_key
// (private, readonly) and test_config_file.test_key2 (public, writable) —
// with their initial test_value. The clients run with
// CONFIG_USE_DATABASE=true so the update endpoint's storeConfig writes the
// tenant's config table row inside the test's transaction instead of the
// published config files; the PHP test's assertions read the API answers,
// which the persistence backend does not change.

// newConfigClient builds the test client with administrable config
// persisting to the config table, the PHP ulams_settings.use_database set,
// so the update endpoint's storeConfig writes the tenant's config table row
// instead of the published config files.
func newConfigClient(t *testing.T) *laraveltest.Client {
	t.Helper()

	return tests.New(t, laraveltest.Env(map[string]string{"CONFIG_USE_DATABASE": "true"}))
}

// registerTestConfigKeys registers the two config keys the PHP
// ConfigApiTest's setUp registers — test_config_file.test_key (private,
// readonly) and test_config_file.test_key2 (public, writable) — and gives
// both the initial value test_value, the PHP Config::set calls.
func registerTestConfigKeys(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant) {
	t.Helper()

	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		svc := configService(ctx)
		svc.RegisterConfig("test_config_file.test_key", []string{"required", "string"}, false, true)
		svc.RegisterConfig("test_config_file.test_key2", []string{"required", "string"}, true, false)
		svc.Set(ctx, "test_config_file.test_key", "test_value")
		svc.Set(ctx, "test_config_file.test_key2", "test_value")

		return nil
	}); err != nil {
		t.Fatalf("registering the config keys: %v", err)
	}
}

// TestAdminConfigList ports ConfigApiTest::test_get_admin: an authenticated
// user holding settings_config_list reads the registered config keys with
// their current values — each entry the full_key, key, rules, value,
// readonly and public fields the PHP getConfig answers.
func TestAdminConfigList(t *testing.T) {
	client := newConfigClient(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, token, _ := setupUser(t, client, a, "Alice", "alice@a.test",
		string(settings.PermissionSettingsConfigList))
	registerTestConfigKeys(t, client, a)

	response := client.Do(apiRequest(http.MethodGet, "/api/admin/config", tenancytest.HostA, token, nil))
	response.AssertOK()
	response.AssertJSONPath("success", true)
	response.AssertJSONPath("message", "")

	// The private readonly key.
	response.AssertJSONPath("data.test_config_file.test_key.full_key", "test_config_file.test_key")
	response.AssertJSONPath("data.test_config_file.test_key.key", "test_key")
	response.AssertJSONPath("data.test_config_file.test_key.rules", []any{"required", "string"})
	response.AssertJSONPath("data.test_config_file.test_key.value", "test_value")
	response.AssertJSONPath("data.test_config_file.test_key.readonly", true)
	response.AssertJSONPath("data.test_config_file.test_key.public", false)

	// The public writable key.
	response.AssertJSONPath("data.test_config_file.test_key2.full_key", "test_config_file.test_key2")
	response.AssertJSONPath("data.test_config_file.test_key2.key", "test_key2")
	response.AssertJSONPath("data.test_config_file.test_key2.rules", []any{"required", "string"})
	response.AssertJSONPath("data.test_config_file.test_key2.value", "test_value")
	response.AssertJSONPath("data.test_config_file.test_key2.readonly", false)
	response.AssertJSONPath("data.test_config_file.test_key2.public", true)
}

// TestAdminConfigUpdate ports ConfigApiTest::test_update: the update stores
// the submitted values, dispatches the SettingPackageConfigUpdated event
// carrying the user and the config after the change (the PHP
// Event::assertDispatched), the readonly key keeps its value, and the
// public config endpoint answers the new value.
func TestAdminConfigUpdate(t *testing.T) {
	client := newConfigClient(t)
	a, _ := tenancytest.TwoTenants(t, client)
	// The PHP test's user holds the admin role, which carries every
	// permission; the update needs settings_config_update and the final
	// admin config read needs settings_config_list.
	user, token, _ := setupUser(t, client, a, "Alice", "alice@a.test",
		string(settings.PermissionSettingsConfigList), string(settings.PermissionSettingsConfigUpdate))
	registerTestConfigKeys(t, client, a)

	dispatched := eventtest.New(client)

	// The public config does not carry the new value yet.
	before := client.Do(apiRequest(http.MethodGet, "/api/config", tenancytest.HostA, "", nil))
	before.AssertOK()
	before.AssertJSONPath("data.test_config_file.test_key2", "test_value")

	updated := client.Do(apiRequest(http.MethodPost, "/api/admin/config", tenancytest.HostA, token, map[string]any{
		"config": []any{
			map[string]any{"key": "test_config_file.test_key", "value": "foobar"},
			map[string]any{"key": "test_config_file.test_key2", "value": "foobar"},
		},
	}))
	updated.AssertOK()
	updated.AssertJSONPath("success", true)
	updated.AssertJSONPath("message", "")

	// The event carries the user who made the change and the config after
	// it, the PHP Event::assertDispatched assertion.
	dispatched.AssertDispatched(func(e settings.SettingPackageConfigUpdated) bool {
		return e.User.ID == user.ID && len(e.Config) > 0
	})

	// The response answers the config after the change: the readonly key
	// keeps its value, the writable key carries the new one.
	updated.AssertJSONPath("data.test_config_file.test_key.value", "test_value")
	updated.AssertJSONPath("data.test_config_file.test_key2.value", "foobar")

	// The public config endpoint answers the new value.
	public := client.Do(apiRequest(http.MethodGet, "/api/config", tenancytest.HostA, "", nil))
	public.AssertOK()
	public.AssertJSONPath("data.test_config_file.test_key2", "foobar")

	// The admin config shows the same.
	admin := client.Do(apiRequest(http.MethodGet, "/api/admin/config", tenancytest.HostA, token, nil))
	admin.AssertOK()
	admin.AssertJSONPath("data.test_config_file.test_key.value", "test_value")
	admin.AssertJSONPath("data.test_config_file.test_key2.value", "foobar")
}

// TestAdminConfigUpdateValidatesItsInput proves the ConfigUpdateRequest
// rules: a config entry without a value fails the present rule with the
// 422 the PHP ValidationException produces.
func TestAdminConfigUpdateValidatesItsInput(t *testing.T) {
	client := newConfigClient(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, token, _ := setupUser(t, client, a, "Alice", "alice@a.test",
		string(settings.PermissionSettingsConfigUpdate))
	registerTestConfigKeys(t, client, a)

	invalid := client.Do(apiRequest(http.MethodPost, "/api/admin/config", tenancytest.HostA, token, map[string]any{
		"config": []any{
			map[string]any{"key": "test_config_file.test_key2"},
		},
	}))
	invalid.AssertUnprocessable()

	// The error key carries the item's position in the list, the PHP
	// wildcard validation's config.0.value; the JSON path assertions split
	// on every dot, so the body decodes and the errors map is checked
	// directly.
	body := invalid.JSON[struct {
		Errors map[string][]string `json:"errors"`
	}]()
	if len(body.Errors["config.0.value"]) == 0 {
		t.Errorf("expected a validation error on config.0.value, got %v", body.Errors)
	}
}

// TestAdminConfigAreInvisibleAcrossTenants is the isolation test every new
// endpoint gets: a config value set on tenant a is invisible to tenant b —
// the config table is per-tenant (each tenant database has its own config
// row id=1). The key registrations are global (the Go counterpart of the
// PHP service providers' boot registrations), so tenant b sees the key
// with no value.
func TestAdminConfigAreInvisibleAcrossTenants(t *testing.T) {
	client := newConfigClient(t)
	a, b := tenancytest.TwoTenants(t, client)
	_, tokenA, _ := setupUser(t, client, a, "Alice", "alice@a.test",
		string(settings.PermissionSettingsConfigList), string(settings.PermissionSettingsConfigUpdate))
	_, tokenB, _ := setupUser(t, client, b, "Bob", "bob@b.test",
		string(settings.PermissionSettingsConfigList))
	registerTestConfigKeys(t, client, a)

	// Set the value on tenant a...
	updated := client.Do(apiRequest(http.MethodPost, "/api/admin/config", tenancytest.HostA, tokenA, map[string]any{
		"config": []any{
			map[string]any{"key": "test_config_file.test_key2", "value": "a-value"},
		},
	}))
	updated.AssertOK()

	// ...visible on tenant a...
	listA := client.Do(apiRequest(http.MethodGet, "/api/admin/config", tenancytest.HostA, tokenA, nil))
	listA.AssertOK()
	listA.AssertJSONPath("data.test_config_file.test_key2.value", "a-value")

	// ...and invisible on tenant b: the key is registered (registrations
	// are global) but carries no value.
	listB := client.Do(apiRequest(http.MethodGet, "/api/admin/config", tenancytest.HostB, tokenB, nil))
	listB.AssertOK()
	listB.AssertJSONPath("data.test_config_file.test_key2.value", nil)

	// The config table is per-tenant: tenant a's row id 1 holds the value
	// and tenant b's database has no row.
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		value, err := readConfigRow(ctx)
		if err != nil {
			return err
		}
		if value["test_config_file.test_key2"] != "a-value" {
			t.Errorf("tenant a's config row: got %v, want a-value", value["test_config_file.test_key2"])
		}

		return nil
	}); err != nil {
		t.Fatalf("reading tenant a's config row: %v", err)
	}

	if err := tenancy.Run(client.Context(), b, func(ctx context.Context) error {
		_, err := readConfigRow(ctx)

		var notFound *db.NotFoundError
		if errors.As(err, &notFound) {
			return nil
		}
		if err != nil {
			return err
		}

		t.Errorf("tenant b's config row exists, want none")

		return nil
	}); err != nil {
		t.Fatalf("reading tenant b's config row: %v", err)
	}
}