package settings_test

import (
	"context"
	"reflect"
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/settings"
	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
)

// newSettingsClient builds the test client with the platform's S3 disk
// pointed at a fixed public URL. The settings Data method resolves image and
// file values to the tenant disk URL (tenancy.Disk), so the tests give the
// tenant an S3 disk whose publicURL is http://example.storage — the Go
// counterpart of the PHP test's Storage::url mock
// (fn($path) => 'http://example.storage/' . ltrim($path, '/')). disk.URL
// builds the link from the configured URL and makes no network request.
func newSettingsClient(t *testing.T) *laraveltest.Client {
	t.Helper()

	return tests.New(t, laraveltest.Env(map[string]string{
		"AWS_BUCKET":            "platform-bucket",
		"AWS_DEFAULT_REGION":    "us-east-1",
		"AWS_ACCESS_KEY_ID":     "key",
		"AWS_SECRET_ACCESS_KEY": "secret",
		"AWS_URL":               "http://example.storage",
	}))
}

// TestSettingsMigrationCreatesThePHPTable proves the migrations create the
// settings and config tables with the PHP columns: the settings table holds
// an id, the key and group varchar columns, the value text, the public and
// enumerable booleans, the sort integer, the type enum and the timestamps;
// the config table holds the id and the value JSON. The tables are read from
// a tenant database, so the test also proves the migrations run on the
// tenant databases the tenancytest helper provisions.
func TestSettingsMigrationCreatesThePHPTable(t *testing.T) {
	client := newSettingsClient(t)
	a, _ := tenancytest.TwoTenants(t, client)

	var columns []string
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		columns, err = db.Select[string](ctx, "select column_name from information_schema.columns where table_name = 'settings' order by column_name")
		return err
	}); err != nil {
		t.Fatalf("reading the settings columns: %v", err)
	}

	want := []string{"created_at", "enumerable", "group", "id", "key", "public", "sort", "type", "updated_at", "value"}
	if len(columns) != len(want) {
		t.Fatalf("the settings table holds %d columns (%v), want %d (%v)", len(columns), columns, len(want), want)
	}
	for i := range want {
		if columns[i] != want[i] {
			t.Errorf("the settings table column %d = %q, want %q", i, columns[i], want[i])
		}
	}

	var configColumns []string
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		configColumns, err = db.Select[string](ctx, "select column_name from information_schema.columns where table_name = 'config' order by column_name")
		return err
	}); err != nil {
		t.Fatalf("reading the config columns: %v", err)
	}

	wantConfig := []string{"id", "value"}
	if len(configColumns) != len(wantConfig) {
		t.Fatalf("the config table holds %d columns (%v), want %d (%v)", len(configColumns), configColumns, len(wantConfig), wantConfig)
	}
	for i := range wantConfig {
		if configColumns[i] != wantConfig[i] {
			t.Errorf("the config table column %d = %q, want %q", i, configColumns[i], wantConfig[i])
		}
	}
}

// TestModelCast ports RepositoryTest::test_model_cast: a setting updated to
// type file resolves its data to the tenant disk URL of the value, and a
// setting updated to type json resolves its data to the decoded array.
func TestModelCast(t *testing.T) {
	client := newSettingsClient(t)
	a, _ := tenancytest.TwoTenants(t, client)

	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		if err := settings.SeedDatabase(ctx); err != nil {
			return err
		}

		setting, err := model.Query[settings.Setting]().OrderBy("id").First(ctx)
		if err != nil {
			return err
		}

		// type file: the data is the tenant disk URL of the value.
		if err := model.Update(ctx, &setting, db.Values{"type": settings.SettingTypeFile, "value": "format_c"}); err != nil {
			return err
		}
		data, err := setting.Data(ctx)
		if err != nil {
			return err
		}
		if data != "http://example.storage/format_c" {
			t.Errorf("the file setting's data = %v, want http://example.storage/format_c", data)
		}

		// type json: the data is the decoded array.
		if err := model.Update(ctx, &setting, db.Values{"type": settings.SettingTypeJSON, "value": `["a","b","c"]`}); err != nil {
			return err
		}
		data, err = setting.Data(ctx)
		if err != nil {
			return err
		}
		if want := []any{"a", "b", "c"}; !reflect.DeepEqual(data, want) {
			t.Errorf("the json setting's data = %#v, want %#v", data, want)
		}

		return nil
	}); err != nil {
		t.Fatalf("porting test_model_cast: %v", err)
	}
}

// TestSettingDataCast ports RepositoryTest::test_setting_data_cast: the
// computed data accessor types the raw value by type. The table-driven cases
// cover file, image, image-as-url, boolean true, boolean false, number and
// the default text.
func TestSettingDataCast(t *testing.T) {
	client := newSettingsClient(t)
	a, _ := tenancytest.TwoTenants(t, client)

	cases := []struct {
		name     string
		setting  settings.SettingType
		value    string
		expected any
	}{
		{"file", settings.SettingTypeFile, "example.jpg", "http://example.storage/example.jpg"},
		{"image", settings.SettingTypeImage, "//image.jpg", "http://example.storage/image.jpg"},
		{"image as url", settings.SettingTypeImage, "http://example.com/image.jpg", "http://example.com/image.jpg"},
		{"boolean true", settings.SettingTypeBoolean, "true", true},
		{"boolean false", settings.SettingTypeBoolean, "false", false},
		{"number", settings.SettingTypeNumber, "42.5", 42.5},
		{"default", settings.SettingTypeText, "hello ulams", "hello ulams"},
	}

	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
				setting := settings.Setting{
					Group: "example",
					Key:   "test_key_" + string(rune('0'+i)),
					Type:  tc.setting,
					Value: tc.value,
				}
				if err := model.Create(ctx, &setting); err != nil {
					return err
				}

				data, err := setting.Data(ctx)
				if err != nil {
					return err
				}
				if !reflect.DeepEqual(data, tc.expected) {
					t.Errorf("the %s setting's data = %#v, want %#v", tc.name, data, tc.expected)
				}

				return nil
			}); err != nil {
				t.Fatalf("porting test_setting_data_cast (%s): %v", tc.name, err)
			}
		})
	}
}

// TestSettingsArePerTenant proves the settings table is tenant-isolated: the
// DatabaseSeeder seeds the eight sample settings into tenant a's database and
// tenant b's database stays empty. The settings package has no endpoints yet
// (task 101206 adds them), so this is the data layer's two-tenant proof.
func TestSettingsArePerTenant(t *testing.T) {
	client := newSettingsClient(t)
	a, b := tenancytest.TwoTenants(t, client)

	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		return settings.SeedDatabase(ctx)
	}); err != nil {
		t.Fatalf("seeding tenant a: %v", err)
	}

	count := func(tenant tenancy.Tenant) int {
		t.Helper()

		var n int
		if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
			var err error
			n, err = db.SelectOne[int](ctx, "select count(*) from settings")
			return err
		}); err != nil {
			t.Fatalf("counting the settings: %v", err)
		}

		return n
	}

	if got := count(a); got != 8 {
		t.Errorf("tenant a holds %d settings, want 8", got)
	}
	if got := count(b); got != 0 {
		t.Errorf("tenant b holds %d settings, want 0", got)
	}
}