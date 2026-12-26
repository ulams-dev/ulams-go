package auth_test

import (
	"context"
	"net/http"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/laraveltest"

	"app/auth"
	"app/settings"
	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
)

// This file ports the auth package's administrable config API test 1:1
// (task 101336): the single test method of
// api/packages/auth/tests/API/Admin/ConfigApiTest.php — every assertion,
// not just one method — as a Go test with the same name, against the
// settings package's admin config endpoints (GET/POST api/admin/config) and
// the public config endpoint (GET api/config), with the auth package's
// ulams_auth.* and services.* config keys.
//
// The PHP test's setUp seeds the permission table and assigns the admin
// role; the Go port grants the two settings config permissions the routes'
// permissions middleware checks (settings_config_list for the read,
// settings_config_update for the update). The client runs with
// CONFIG_USE_DATABASE=true, the PHP ulams_settings.use_database set, so the
// update's storeConfig writes the tenant's config table row.
//
// The PHP config repository is pre-populated from the package's config.php
// at boot, so the first GET answers the config.php defaults. The Go
// settings service answers nil for keys no value was ever set, so the port
// seeds the config.php defaults through the service's Set — the Go
// counterpart of the PHP boot population — keeping every PHP assertion
// exact. See port/packages/auth/deviations.md.

// configEnvelope decodes the compat.OK body around the config: the admin
// config answers the nested entry objects, the public config the nested
// values.
type configEnvelope struct {
	Success bool           `json:"success"`
	Message string         `json:"message"`
	Data    map[string]any `json:"data"`
}

// seedAuthConfigDefaults seeds the config.php defaults the PHP config
// repository carries at boot, through the settings service's Set — the Go
// counterpart of the PHP population. The services.* keys stay unset: their
// PHP default is null, which the Go service answers for unset keys.
func seedAuthConfigDefaults(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant) {
	t.Helper()

	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		svc := laravel.ServicesOf[*settings.AdministrableConfigService](ctx)
		svc.Set(ctx, "ulams_auth.registration", string(auth.SettingEnabled))
		svc.Set(ctx, "ulams_auth.account_must_be_enabled_by_admin", string(auth.SettingDisabled))
		svc.Set(ctx, "ulams_auth.auto_verified_email", string(auth.SettingDisabled))
		svc.Set(ctx, "ulams_auth.return_url", nil)
		svc.Set(ctx, "ulams_auth.socialite_remember_me", false)
		svc.Set(ctx, "ulams_auth.token_expiration_minutes", int(auth.TokenExpirationShortTime))

		return nil
	}); err != nil {
		t.Fatalf("seeding the config defaults: %v", err)
	}
}

// configEntryAt navigates the config data by the dotted path segments and
// answers the entry object at the path.
func configEntryAt(t *testing.T, data map[string]any, path ...string) map[string]any {
	t.Helper()

	var current any = data
	for _, segment := range path {
		asMap, ok := current.(map[string]any)
		if !ok {
			t.Fatalf("the config data carries no object at %v", path)
		}

		current, ok = asMap[segment]
		if !ok {
			t.Fatalf("the config data carries no %v", path)
		}
	}

	entry, ok := current.(map[string]any)
	if !ok {
		t.Fatalf("the config entry at %v = %v, want an object", path, current)
	}

	return entry
}

// assertConfigEntry asserts one registered key's entry carries the full_key,
// key, rules, value, readonly and public fields the PHP test asserts.
func assertConfigEntry(t *testing.T, data map[string]any, path []string, fullKey, key string, rules []string, value any, readonly, public bool) {
	t.Helper()

	entry := configEntryAt(t, data, path...)

	if entry["full_key"] != fullKey {
		t.Errorf("the entry %q's full_key = %v, want %q", fullKey, entry["full_key"], fullKey)
	}
	if entry["key"] != key {
		t.Errorf("the entry %q's key = %v, want %q", fullKey, entry["key"], key)
	}

	gotRules, ok := entry["rules"].([]any)
	if !ok || len(gotRules) != len(rules) {
		t.Errorf("the entry %q's rules = %v, want %v", fullKey, entry["rules"], rules)
	} else {
		for i := range rules {
			if gotRules[i] != rules[i] {
				t.Errorf("the entry %q's rules = %v, want %v", fullKey, gotRules, rules)

				break
			}
		}
	}

	assertConfigValue(t, fullKey, entry["value"], value)

	if entry["readonly"] != readonly {
		t.Errorf("the entry %q's readonly = %v, want %v", fullKey, entry["readonly"], readonly)
	}
	if entry["public"] != public {
		t.Errorf("the entry %q's public = %v, want %v", fullKey, entry["public"], public)
	}
}

// assertConfigValue asserts the entry's value against the expected one: the
// JSON number decodes as a float64, so the numeric comparison accepts it.
func assertConfigValue(t *testing.T, fullKey string, got, want any) {
	t.Helper()

	switch expected := want.(type) {
	case nil:
		if got != nil {
			t.Errorf("the entry %q's value = %v, want null", fullKey, got)
		}
	case string:
		if got != expected {
			t.Errorf("the entry %q's value = %v, want %q", fullKey, got, expected)
		}
	case bool:
		if got != expected {
			t.Errorf("the entry %q's value = %v, want %v", fullKey, got, expected)
		}
	case int:
		var number float64
		switch value := got.(type) {
		case float64:
			number = value
		case int:
			number = float64(value)
		default:
			t.Errorf("the entry %q's value = %v, want %d", fullKey, got, expected)

			return
		}
		if number != float64(expected) {
			t.Errorf("the entry %q's value = %v, want %d", fullKey, got, expected)
		}
	}
}

// TestAdministrableConfigApi ports ConfigApiTest::testAdministrableConfigApi
// in full: the admin reads the registered config — every ulams_auth and
// services entry with its full_key, key, rules, value, readonly and public
// fields — updates the six admin-editable keys, and the public config
// endpoint answers the new public values.
func TestAdministrableConfigApi(t *testing.T) {
	client := tests.New(t, laraveltest.Env(map[string]string{"CONFIG_USE_DATABASE": "true"}))
	a, _ := tenancytest.TwoTenants(t, client)
	setupUserTokensTenant(t, client, &a)

	admin, adminToken := newUserTokenUser(t, client, a, "Admin", "admin@a.test")
	grantPolicyPermission(t, client, a, &admin, string(settings.PermissionSettingsConfigList))
	grantPolicyPermission(t, client, a, &admin, string(settings.PermissionSettingsConfigUpdate))

	seedAuthConfigDefaults(t, client, a)

	// --- GET api/admin/config: the registered keys with their defaults. ---

	list := client.Do(apiRequest(http.MethodGet, "/api/admin/config", tenancytest.HostA, "Bearer "+adminToken, nil))
	list.AssertOK()

	data := list.JSON[configEnvelope]().Data

	statusRules := []string{"required", "string", "in:enabled,disabled"}

	assertConfigEntry(t, data, []string{"ulams_auth", "registration"},
		"ulams_auth.registration", "registration", statusRules, string(auth.SettingEnabled), false, true)
	assertConfigEntry(t, data, []string{"ulams_auth", "account_must_be_enabled_by_admin"},
		"ulams_auth.account_must_be_enabled_by_admin", "account_must_be_enabled_by_admin", statusRules, string(auth.SettingDisabled), false, true)
	assertConfigEntry(t, data, []string{"ulams_auth", "auto_verified_email"},
		"ulams_auth.auto_verified_email", "auto_verified_email", statusRules, string(auth.SettingDisabled), false, true)
	assertConfigEntry(t, data, []string{"ulams_auth", "return_url"},
		"ulams_auth.return_url", "return_url", []string{"required", "url"}, nil, false, true)
	assertConfigEntry(t, data, []string{"ulams_auth", "socialite_remember_me"},
		"ulams_auth.socialite_remember_me", "socialite_remember_me", []string{"required", "boolean"}, false, false, true)
	assertConfigEntry(t, data, []string{"ulams_auth", "token_expiration_minutes"},
		"ulams_auth.token_expiration_minutes", "token_expiration_minutes", []string{"required", "integer"}, int(auth.TokenExpirationShortTime), false, false)

	for _, service := range []string{"facebook", "google"} {
		assertConfigEntry(t, data, []string{"services", service, "client_id"},
			"services."+service+".client_id", service+".client_id", []string{"nullable", "string"}, nil, false, false)
		assertConfigEntry(t, data, []string{"services", service, "client_secret"},
			"services."+service+".client_secret", service+".client_secret", []string{"nullable", "string"}, nil, false, false)
		assertConfigEntry(t, data, []string{"services", service, "redirect"},
			"services."+service+".redirect", service+".redirect", []string{"nullable", "url"}, nil, false, false)
	}

	// --- POST api/admin/config: the six admin-editable keys. ---

	updated := client.Do(apiRequest(http.MethodPost, "/api/admin/config", tenancytest.HostA, "Bearer "+adminToken, map[string]any{
		"config": []map[string]any{
			{"key": "ulams_auth.registration", "value": string(auth.SettingDisabled)},
			{"key": "ulams_auth.account_must_be_enabled_by_admin", "value": string(auth.SettingEnabled)},
			{"key": "ulams_auth.auto_verified_email", "value": string(auth.SettingEnabled)},
			{"key": "ulams_auth.return_url", "value": "https://example.com"},
			{"key": "ulams_auth.socialite_remember_me", "value": true},
			{"key": "ulams_auth.token_expiration_minutes", "value": int(auth.TokenExpirationShortTime)},
		},
	}))
	updated.AssertOK()

	// --- GET api/config: the public config answers the new values. ---

	public := client.Do(apiRequest(http.MethodGet, "/api/config", tenancytest.HostA, "", nil))
	public.AssertOK()

	publicData := public.JSON[configEnvelope]().Data
	ulamsAuth, ok := publicData["ulams_auth"].(map[string]any)
	if !ok {
		t.Fatalf("the public config carries no ulams_auth group: %v", publicData)
	}

	assertConfigValue(t, "ulams_auth.registration", ulamsAuth["registration"], string(auth.SettingDisabled))
	assertConfigValue(t, "ulams_auth.account_must_be_enabled_by_admin", ulamsAuth["account_must_be_enabled_by_admin"], string(auth.SettingEnabled))
	assertConfigValue(t, "ulams_auth.auto_verified_email", ulamsAuth["auto_verified_email"], string(auth.SettingEnabled))
	assertConfigValue(t, "ulams_auth.return_url", ulamsAuth["return_url"], "https://example.com")
	assertConfigValue(t, "ulams_auth.socialite_remember_me", ulamsAuth["socialite_remember_me"], true)

	// The non-public token_expiration_minutes stays out of the public config.
	if _, present := ulamsAuth["token_expiration_minutes"]; present {
		t.Errorf("the public config carries token_expiration_minutes, want it private")
	}
}