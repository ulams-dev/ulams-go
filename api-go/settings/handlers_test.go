package settings_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"go.laravel.com/laraveltest"

	"app/settings"
	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
)

// This file ports the settings package's public-endpoint tests: the
// SettingsAnonymousTest PHPUnit test
// (api/packages/settings/tests/API/SettingsAnonymousTest.php) — the
// anonymous settings list and the anonymous settings show — plus the
// two-tenant isolation test every new endpoint gets and an anonymous test
// for the public config list. The three routes carry no auth middleware, so
// the tests send requests without a bearer token; the tenants come from the
// tenancytest helper and the settings are stored through the model, the way
// the PHP test's setUp stores them with Setting::firstOrCreate.

// apiRequest builds a request to path on the given host, carrying token as
// a bearer token when it is not empty and body as a JSON request body when
// it is not nil. The test client has no host option, so the tests send
// requests this way and hand them to client.Do.
func apiRequest(method, path, host, token string, body any) *http.Request {
	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			panic(err)
		}

		reader = strings.NewReader(string(encoded))
	}

	request := httptest.NewRequest(method, path, reader)
	request.Host = host
	request.Header.Set("Accept", "application/json")
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}

	return request
}

// newAnonymousClient builds the test client with the application name the
// PHP test's TestCase sets ($app['config']->set('app.name', 'Lorem IPSUM')),
// so the config-type setting's data — the PHP config($key) accessor —
// resolves to it the way the PHP test asserts.
func newAnonymousClient(t *testing.T) *laraveltest.Client {
	t.Helper()

	return tests.New(t, laraveltest.Env(map[string]string{"APP_NAME": "Lorem IPSUM"}))
}

// seedPublicSettings stores the five settings the PHP test's setUp creates
// with Setting::firstOrCreate: the public enumerable currency default and
// enum, the public non-enumerable description, the private hidden setting
// and the config-type name setting.
func seedPublicSettings(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant) {
	t.Helper()

	fixtures := []struct {
		group      string
		key        string
		value      string
		public     bool
		enumerable bool
		typ        settings.SettingType
	}{
		{"currencies", "default", "USD", true, true, settings.SettingTypeText},
		{"currencies", "enum", `["USD","EUR"]`, true, true, settings.SettingTypeJSON},
		{"currencies", "description", "Lorem Ipsum", true, false, settings.SettingTypeText},
		{"currencies", "hidden", "Lorem Ipsum", false, false, settings.SettingTypeText},
		{"config", "name", "app.name", true, true, settings.SettingTypeConfig},
	}

	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		for _, fixture := range fixtures {
			if _, err := createSetting(ctx, fixture.group, fixture.key, fixture.value, fixture.public, fixture.enumerable, fixture.typ, 0); err != nil {
				return err
			}
		}

		return nil
	}); err != nil {
		t.Fatalf("seeding the settings: %v", err)
	}
}

// TestAnonymousFetch ports SettingsAnonymousTest::test_anonymous_fetch: an
// anonymous request to GET /api/settings answers the SettingsCollection
// nested map — data[group][key] = the setting's computed data — holding the
// public enumerable settings and leaving out the private and the
// non-enumerable ones.
func TestAnonymousFetch(t *testing.T) {
	client := newAnonymousClient(t)
	a, _ := tenancytest.TwoTenants(t, client)
	seedPublicSettings(t, client, a)

	response := client.Do(apiRequest(http.MethodGet, "/api/settings", tenancytest.HostA, "", nil))
	response.AssertOK()
	response.AssertJSONPath("success", true)
	response.AssertJSONPath("message", "index success")

	// The public enumerable settings, typed by the data accessor: the text
	// value as-is and the json value decoded.
	response.AssertJSONPath("data.currencies.default", "USD")
	response.AssertJSONPath("data.currencies.enum", []any{"USD", "EUR"})

	// The config-type setting's data is the application config value, the
	// PHP config('app.name') the test's TestCase sets to 'Lorem IPSUM'.
	response.AssertJSONPath("data.config.name", "Lorem IPSUM")

	// public = false: the hidden setting is missing.
	response.AssertJSONMissingPath("data.currencies.hidden")

	// enumerable = false: the description setting is missing.
	response.AssertJSONMissingPath("data.currencies.description")
}

// TestAnonymousShow ports SettingsAnonymousTest::test_anonymous_show: an
// anonymous request to GET /api/settings/{group}/{key} answers the
// SettingResource shape — id, key, group, value, public, enumerable, sort,
// type and the computed data — for a public setting, and the 404 the PHP
// firstOrFail throws for a missing or a non-public one.
func TestAnonymousShow(t *testing.T) {
	client := newAnonymousClient(t)
	a, _ := tenancytest.TwoTenants(t, client)
	seedPublicSettings(t, client, a)

	// The description setting is public but not enumerable: the show
	// answers it, the way the PHP find($group, $key, true) checks only the
	// public flag.
	response := client.Do(apiRequest(http.MethodGet, "/api/settings/currencies/description", tenancytest.HostA, "", nil))
	response.AssertOK()
	response.AssertJSONPath("success", true)
	response.AssertJSONPath("message", "show success")
	response.AssertJSONPath("data.key", "description")
	response.AssertJSONPath("data.group", "currencies")
	response.AssertJSONPath("data.value", "Lorem Ipsum")
	response.AssertJSONPath("data.public", true)
	response.AssertJSONPath("data.enumerable", false)
	response.AssertJSONPath("data.sort", 0)
	response.AssertJSONPath("data.type", "text")
	response.AssertJSONPath("data.data", "Lorem Ipsum")
	response.AssertJSONPathWhere("data.id", func(id int64) bool { return id > 0 })

	// public = false: the hidden setting answers the 404.
	hidden := client.Do(apiRequest(http.MethodGet, "/api/settings/currencies/hidden", tenancytest.HostA, "", nil))
	hidden.AssertNotFound()

	// A missing key answers the 404 too.
	missing := client.Do(apiRequest(http.MethodGet, "/api/settings/currencies/does-not-exist", tenancytest.HostA, "", nil))
	missing.AssertNotFound()
}

// TestAnonymousConfigList proves the public config endpoint answers the
// registered public config keys with their values through the compat
// envelope without a message, the PHP ConfigController@list, and that the
// non-public keys stay out.
func TestAnonymousConfigList(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	// Register one public and one private config key and give the public
	// one a value, the way the PHP service providers register their keys.
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		svc := configService(ctx)
		svc.RegisterConfig("test_config_file.public_key", []string{"required", "string"}, true, false)
		svc.RegisterConfig("test_config_file.private_key", []string{"required", "string"}, false, false)
		svc.Set(ctx, "test_config_file.public_key", "public_value")

		return nil
	}); err != nil {
		t.Fatalf("registering the config keys: %v", err)
	}

	response := client.Do(apiRequest(http.MethodGet, "/api/config", tenancytest.HostA, "", nil))
	response.AssertOK()
	response.AssertJSONPath("success", true)
	response.AssertJSONPath("message", "")
	response.AssertJSONPath("data.test_config_file.public_key", "public_value")
	response.AssertJSONMissingPath("data.test_config_file.private_key")
}

// TestSettingsAreInvisibleAcrossTenants is the isolation test every new
// endpoint gets: a setting stored on tenant a is invisible to tenant b —
// the list is empty and the setting's group and key answer 404 on b's
// host. The two tenants run on separate databases the tenancytest helper
// provisions; the handlers carry no tenancy code, the Identify middleware
// binds the database.
func TestSettingsAreInvisibleAcrossTenants(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	// Store a setting on tenant a and give a public config key a value on
	// tenant a.
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		if _, err := createSetting(ctx, "currencies", "default", "USD", true, true, settings.SettingTypeText, 0); err != nil {
			return err
		}

		svc := configService(ctx)
		svc.RegisterConfig("test_config_file.public_key", []string{"required", "string"}, true, false)
		svc.Set(ctx, "test_config_file.public_key", "public_value")

		return nil
	}); err != nil {
		t.Fatalf("storing the setting on tenant a: %v", err)
	}

	// The setting is visible on tenant a...
	listA := client.Do(apiRequest(http.MethodGet, "/api/settings", tenancytest.HostA, "", nil))
	listA.AssertOK()
	listA.AssertJSONPath("data.currencies.default", "USD")

	// ...and the config value too...
	configA := client.Do(apiRequest(http.MethodGet, "/api/config", tenancytest.HostA, "", nil))
	configA.AssertOK()
	configA.AssertJSONPath("data.test_config_file.public_key", "public_value")

	// ...while both are invisible on tenant b: the list is empty...
	listB := client.Do(apiRequest(http.MethodGet, "/api/settings", tenancytest.HostB, "", nil))
	listB.AssertOK()
	listB.AssertJSONPath("data", []any{})

	// ...the show answers 404 there...
	missing := client.Do(apiRequest(http.MethodGet, "/api/settings/currencies/default", tenancytest.HostB, "", nil))
	missing.AssertNotFound()

	// ...and the config key — registered globally, the way the PHP service
	// providers register theirs — carries no value on tenant b.
	configB := client.Do(apiRequest(http.MethodGet, "/api/config", tenancytest.HostB, "", nil))
	configB.AssertOK()
	configB.AssertJSONPath("data.test_config_file.public_key", nil)
}

