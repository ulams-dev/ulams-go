package settings_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.laravel.com/laraveltest"

	"app/settings"
	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
)

// TestStoreToFiles ports ConfigServiceTest::test_store_to_files: with
// ulams_settings.use_database not set, storeConfig persists the writable
// config to the published PHP config files. The first storeConfig publishes a
// file that does not exist yet (the whole-file var_export branch); the second
// rewrites it in place through the regex rewriter, changing the writable
// test_key2 and leaving the readonly test_key alone. The PHP test writes to
// the application's config path; the Go test writes to a temp dir.
func TestStoreToFiles(t *testing.T) {
	configDir := t.TempDir()

	client := tests.New(t, laraveltest.Env(map[string]string{
		settings.ConfigPathEnv: configDir,
	}))
	a, _ := tenancytest.TwoTenants(t, client)

	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		svc := configService(ctx)

		// Seed the config repository the way the PHP Config::set does.
		svc.Set(ctx, "test_config_file.test_key", "test_value")
		svc.Set(ctx, "test_config_file.test_key2", "test_value")
		svc.Set(ctx, "test_config_file.test_key3", "test\"value")
		svc.Set(ctx, "test_config_file.test_key_bool", false)
		svc.Set(ctx, "test_config_file.test_key_array", []any{float64(21), float64(37), float64(69), float64(420)})
		svc.Set(ctx, "test_config_file.test_key_array2", []any{"foo'bar", "bar\"foo"})
		svc.Set(ctx, "test_config_file.test_key_object.id", float64(1))
		svc.Set(ctx, "test_config_file.test_key_object.tags", []any{"foo", "bar"})
		svc.Set(ctx, "test_config_file.test_key_null", nil)
		svc.Set(ctx, "test_config_file.test_key_integer", float64(1337))

		svc.RegisterConfig("test_config_file.test_key", []string{"required", "string"}, false, true)
		svc.RegisterConfig("test_config_file.test_key2", []string{"required", "string"}, false, false)
		svc.RegisterConfig("test_config_file.test_key3", []string{"required", "string"}, true, false)
		svc.RegisterConfig("test_config_file.test_key_bool", []string{"required", "boolean"}, true, false)
		svc.RegisterConfig("test_config_file.test_key_array", []string{"required", "array"}, true, false)
		svc.RegisterConfig("test_config_file.test_key_array2", []string{"required", "array"}, true, false)
		svc.RegisterConfig("test_config_file.test_key_object.id", []string{"required", "integer"}, true, false)
		svc.RegisterConfig("test_config_file.test_key_object.tags", []string{"required", "array"}, true, false)
		svc.RegisterConfig("test_config_file.test_key_null", []string{"required", "nullable", "integer"}, true, false)
		svc.RegisterConfig("test_config_file.test_key_integer", []string{"required", "integer"}, true, false)

		if err := svc.SetConfig(ctx, map[string]any{
			"test_config_file.test_key":  "foobar",
			"test_config_file.test_key2": "foobar",
		}); err != nil {
			return err
		}

		// The first storeConfig publishes the file: it does not exist yet,
		// so the whole file is written from the tenant's values.
		if err := svc.StoreConfig(ctx); err != nil {
			return err
		}

		path := filepath.Join(configDir, "test_config_file.php")
		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}

		for _, want := range []string{
			"'test_key' => 'test_value'",
			"'test_key2' => 'foobar'",
			`'test_key3' => 'test"value'`,
			"'test_key_bool' => false",
			"0 => 21",
			`'foo\'bar'`,
			"'test_key_null' => NULL",
			"'test_key_integer' => 1337",
		} {
			if !strings.Contains(string(content), want) {
				t.Errorf("the published file lacks %s", want)
			}
		}

		// The runtime config reflects the value.
		config, err := svc.GetConfig(ctx, "")
		if err != nil {
			return err
		}
		if nestedValue(config, "test_config_file", "test_key2", "value") != "foobar" {
			t.Errorf("the runtime test_key2 = %v, want foobar", nestedValue(config, "test_config_file", "test_key2", "value"))
		}

		// The second storeConfig rewrites the file in place: the writable
		// test_key2 changes, the readonly test_key does not.
		if err := svc.SetConfig(ctx, map[string]any{
			"test_config_file.test_key":  "foobar2",
			"test_config_file.test_key2": "foobar2",
		}); err != nil {
			return err
		}
		if err := svc.StoreConfig(ctx); err != nil {
			return err
		}

		content, err = os.ReadFile(path)
		if err != nil {
			return err
		}

		// The writable test_key2 changed; the readonly test_key and the other
		// values the rewrite left alone did not.
		for _, want := range []string{
			"'test_key2' => 'foobar2'",
			"'test_key' => 'test_value'",
			`'test_key3' => 'test"value'`,
			"'test_key_bool' => false",
			"0 => 21",
			`'foo\'bar'`,
			"'id' => 1",
			"'test_key_integer' => 1337",
		} {
			if !strings.Contains(string(content), want) {
				t.Errorf("after the second storeConfig the file lacks %s", want)
			}
		}

		return nil
	}); err != nil {
		t.Fatalf("porting test_store_to_files: %v", err)
	}
}

// TestConfigRewriterExceptionOnMissingKey ports
// ConfigServiceTest::test_config_rewriter_exception_on_missing_key: writing a
// key the config file does not hold answers the error the PHP
// ConfigRewriter::getPath throws.
func TestConfigRewriterExceptionOnMissingKey(t *testing.T) {
	configDir := t.TempDir()

	// The package's published config file, the PHP
	// api/packages/settings/src/config.php.
	fixture := "<?php\n\nreturn [\n    'use_database' => env('CONFIG_USE_DATABASE', false),\n];\n"
	if err := os.WriteFile(filepath.Join(configDir, "ulams_settings.php"), []byte(fixture), 0o644); err != nil {
		t.Fatalf("writing the fixture: %v", err)
	}

	rewriter := settings.NewConfigRewriter(configDir)

	err := rewriter.Write("test_key", "test_value", "ulams_settings")
	if err == nil {
		t.Fatal("Write with a missing key answered nil, want the missing-key error")
	}

	want := "Config file 'ulams_settings' does not exist or doesn't have key 'test_key'"
	if err.Error() != want {
		t.Errorf("error = %q, want %q", err.Error(), want)
	}
}

// TestFileRewriterExceptionOnMissingKey ports
// ConfigServiceTest::test_file_rewriter_exception_on_missing_key: rewriting a
// key the file does not hold answers the error the PHP FileRewriter::toContent
// throws.
func TestFileRewriterExceptionOnMissingKey(t *testing.T) {
	rewriter := &settings.FileRewriter{}

	_, err := rewriter.ToContent("<?php ['bar'=>'foo'];", map[string]any{"foo": "bar"})
	if err == nil {
		t.Fatal("ToContent with a missing key answered nil, want the missing-key error")
	}

	want := `Unable to rewrite key "foo" in config, does it exist?`
	if err.Error() != want {
		t.Errorf("error = %q, want %q", err.Error(), want)
	}
}