package settings_test

import (
	"context"
	"errors"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/settings"
	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
)

// configService answers the administrable config service the package
// registered, the Go counterpart of the PHP AdministrableConfig facade.
func configService(ctx context.Context) *settings.AdministrableConfigService {
	return laravel.ServicesOf[*settings.AdministrableConfigService](ctx)
}

// storeConfigRow writes the config table's row id 1 with the given value map,
// the helper the load tests seed their database row with (the PHP
// ModelsConfig::create(['id' => 1, 'value' => ...])).
func storeConfigRow(ctx context.Context, value map[string]any) error {
	_, _, err := model.UpdateOrCreate[settings.Config](ctx,
		db.Values{"id": 1},
		db.Values{"value": value},
	)

	return err
}

// readConfigRow answers the config table's row id 1 value map, the Go
// counterpart of the PHP ModelsConfig::find(1)->value.
func readConfigRow(ctx context.Context) (map[string]any, error) {
	config, err := model.Query[settings.Config]().WhereEq("id", 1).First(ctx)
	if err != nil {
		return nil, err
	}
	if config.Value == nil {
		return map[string]any{}, nil
	}

	return config.Value.V, nil
}

// nestedValue navigates a nested config map by the given keys and answers the
// value at the path, or nil when any segment is missing.
func nestedValue(m map[string]any, keys ...string) any {
	var current any = m
	for _, key := range keys {
		asMap, ok := current.(map[string]any)
		if !ok {
			return nil
		}
		current, ok = asMap[key]
		if !ok {
			return nil
		}
	}

	return current
}

// hasFieldError reports whether err is a *web.InputError carrying the given
// field key, the Go counterpart of the PHP ValidationException errors() array
// carrying the key.
func hasFieldError(err error, field string) bool {
	var inputErr *web.InputError
	if !errors.As(err, &inputErr) {
		return false
	}
	for _, fieldError := range inputErr.Fields {
		if fieldError.Field == field {
			return true
		}
	}

	return false
}

// TestRegisterAndUpdateConfig ports ConfigServiceTest::test_register_and_update_config:
// registered keys answer their current value through getConfig, setConfig
// updates the writable (non-readonly) keys and skips the readonly ones,
// getPublicConfig answers only the public keys, and an invalid value answers
// the validation error keyed by the key with its dots replaced by "__".
func TestRegisterAndUpdateConfig(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		svc := configService(ctx)

		// Seed the config repository the way the PHP Config::set does.
		svc.Set(ctx, "test_config_file.test_key", "test_value")
		svc.Set(ctx, "test_config_file.test_key2", "test_value")

		svc.RegisterConfig("test_config_file.test_key", []string{"required", "string"}, false, true)
		svc.RegisterConfig("test_config_file.test_key2", []string{"required", "string"}, true, false)

		// getConfig answers every registered key merged with its value.
		config, err := svc.GetConfig(ctx, "")
		if err != nil {
			return err
		}
		if nestedValue(config, "test_config_file", "test_key", "value") != "test_value" {
			t.Errorf("getConfig test_key value = %v, want test_value", nestedValue(config, "test_config_file", "test_key", "value"))
		}
		if nestedValue(config, "test_config_file", "test_key2", "value") != "test_value" {
			t.Errorf("getConfig test_key2 value = %v, want test_value", nestedValue(config, "test_config_file", "test_key2", "value"))
		}

		// setConfig updates the writable key and skips the readonly one.
		if err := svc.SetConfig(ctx, map[string]any{
			"test_config_file.test_key":  "foobar",
			"test_config_file.test_key2": "foobar",
		}); err != nil {
			return err
		}

		config, err = svc.GetConfig(ctx, "")
		if err != nil {
			return err
		}
		if nestedValue(config, "test_config_file", "test_key", "value") != "test_value" {
			t.Errorf("after setConfig the readonly test_key value = %v, want test_value (unchanged)", nestedValue(config, "test_config_file", "test_key", "value"))
		}
		if nestedValue(config, "test_config_file", "test_key", "public") != false {
			t.Errorf("test_key public = %v, want false", nestedValue(config, "test_config_file", "test_key", "public"))
		}
		if nestedValue(config, "test_config_file", "test_key", "readonly") != true {
			t.Errorf("test_key readonly = %v, want true", nestedValue(config, "test_config_file", "test_key", "readonly"))
		}
		if nestedValue(config, "test_config_file", "test_key2", "value") != "foobar" {
			t.Errorf("after setConfig test_key2 value = %v, want foobar", nestedValue(config, "test_config_file", "test_key2", "value"))
		}
		if nestedValue(config, "test_config_file", "test_key2", "public") != true {
			t.Errorf("test_key2 public = %v, want true", nestedValue(config, "test_config_file", "test_key2", "public"))
		}
		if nestedValue(config, "test_config_file", "test_key2", "readonly") != false {
			t.Errorf("test_key2 readonly = %v, want false", nestedValue(config, "test_config_file", "test_key2", "readonly"))
		}

		// getPublicConfig answers only the public keys.
		publicConfig, err := svc.GetPublicConfig(ctx)
		if err != nil {
			return err
		}
		if nestedValue(publicConfig, "test_config_file", "test_key2") != "foobar" {
			t.Errorf("getPublicConfig test_key2 = %v, want foobar", nestedValue(publicConfig, "test_config_file", "test_key2"))
		}
		if nestedValue(publicConfig, "test_config_file", "test_key") != nil {
			t.Errorf("getPublicConfig answered the non-public test_key = %v, want it absent", nestedValue(publicConfig, "test_config_file", "test_key"))
		}

		// An invalid value answers the validation error keyed by the key with
		// its dots replaced by "__".
		err = svc.SetConfig(ctx, map[string]any{"test_config_file.test_key2": false})
		if !hasFieldError(err, "test_config_file__test_key2") {
			t.Errorf("setConfig with a non-string value = %v, want a validation error on test_config_file__test_key2", err)
		}

		return nil
	}); err != nil {
		t.Fatalf("porting test_register_and_update_config: %v", err)
	}
}

// TestStoreToDatabase ports ConfigServiceTest::test_store_to_database: with
// ulams_settings.use_database set, storeConfig saves the writable (non-readonly)
// config to the config table's row id 1, leaving the readonly key out.
func TestStoreToDatabase(t *testing.T) {
	client := tests.New(t, laraveltest.Env(map[string]string{"CONFIG_USE_DATABASE": "true"}))
	a, _ := tenancytest.TwoTenants(t, client)

	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		svc := configService(ctx)

		svc.Set(ctx, "test_config_file.test_key", "test_value")
		svc.Set(ctx, "test_config_file.test_key2", "test_value")

		svc.RegisterConfig("test_config_file.test_key", []string{"required", "string"}, false, true)
		svc.RegisterConfig("test_config_file.test_key2", []string{"required", "string"}, false, false)

		if err := svc.SetConfig(ctx, map[string]any{
			"test_config_file.test_key":  "foobar",
			"test_config_file.test_key2": "foobar",
		}); err != nil {
			return err
		}
		if err := svc.StoreConfig(ctx); err != nil {
			return err
		}

		row, err := readConfigRow(ctx)
		if err != nil {
			return err
		}
		if row["test_config_file.test_key2"] != "foobar" {
			t.Errorf("the config row's test_key2 = %v, want foobar", row["test_config_file.test_key2"])
		}
		if _, ok := row["test_config_file.test_key"]; ok {
			t.Errorf("the config row holds the readonly test_key = %v, want it absent", row["test_config_file.test_key"])
		}

		return nil
	}); err != nil {
		t.Fatalf("porting test_store_to_database: %v", err)
	}
}

// TestLoadFromDatabase ports ConfigServiceTest::test_load_from_database: with
// use_database set, loadConfigFromDatabase(true) restores the registered
// non-readonly keys from the config table's row id 1.
func TestLoadFromDatabase(t *testing.T) {
	client := tests.New(t, laraveltest.Env(map[string]string{"CONFIG_USE_DATABASE": "true"}))
	a, _ := tenancytest.TwoTenants(t, client)

	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		svc := configService(ctx)

		svc.Set(ctx, "test_config_file.test_key", "test_value")
		svc.RegisterConfig("test_config_file.test_key", []string{"required", "string"}, true, false)

		publicConfig, err := svc.GetPublicConfig(ctx)
		if err != nil {
			return err
		}
		if nestedValue(publicConfig, "test_config_file", "test_key") != "test_value" {
			t.Errorf("getPublicConfig test_key = %v, want test_value", nestedValue(publicConfig, "test_config_file", "test_key"))
		}

		if err := storeConfigRow(ctx, map[string]any{"test_config_file.test_key": "foobar"}); err != nil {
			return err
		}

		loaded, err := svc.LoadConfigFromDatabase(ctx, true)
		if err != nil {
			return err
		}
		if !loaded {
			t.Error("loadConfigFromDatabase(true) = false, want true")
		}

		publicConfig, err = svc.GetPublicConfig(ctx)
		if err != nil {
			return err
		}
		if nestedValue(publicConfig, "test_config_file", "test_key") != "foobar" {
			t.Errorf("after loadConfigFromDatabase test_key = %v, want foobar", nestedValue(publicConfig, "test_config_file", "test_key"))
		}

		return nil
	}); err != nil {
		t.Fatalf("porting test_load_from_database: %v", err)
	}
}

// TestLoadFromCache ports ConfigServiceTest::test_load_from_cache: with
// use_database set, loadConfigFromCache(true) restores the registered keys
// from the cache entry stored under the service's cache key.
func TestLoadFromCache(t *testing.T) {
	client := tests.New(t, laraveltest.Env(map[string]string{"CONFIG_USE_DATABASE": "true"}))
	a, _ := tenancytest.TwoTenants(t, client)

	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		svc := configService(ctx)

		svc.Set(ctx, "test_config_file.test_key", "test_value")
		svc.RegisterConfig("test_config_file.test_key", []string{"required", "string"}, true, false)

		publicConfig, err := svc.GetPublicConfig(ctx)
		if err != nil {
			return err
		}
		if nestedValue(publicConfig, "test_config_file", "test_key") != "test_value" {
			t.Errorf("getPublicConfig test_key = %v, want test_value", nestedValue(publicConfig, "test_config_file", "test_key"))
		}

		// Seed the cache the way the PHP Cache::forever(CACHE_KEY, ...) does.
		// The ttl is the cacheForever stand-in (the framework has no forever).
		if err := tenancy.Cache(ctx).Put(ctx, settings.CacheKey,
			map[string]any{"test_config_file.test_key": "foobar"},
			100*365*24*time.Hour); err != nil {
			return err
		}

		loaded, err := svc.LoadConfigFromCache(ctx, true)
		if err != nil {
			return err
		}
		if !loaded {
			t.Error("loadConfigFromCache(true) = false, want true")
		}

		publicConfig, err = svc.GetPublicConfig(ctx)
		if err != nil {
			return err
		}
		if nestedValue(publicConfig, "test_config_file", "test_key") != "foobar" {
			t.Errorf("after loadConfigFromCache test_key = %v, want foobar", nestedValue(publicConfig, "test_config_file", "test_key"))
		}

		return nil
	}); err != nil {
		t.Fatalf("porting test_load_from_cache: %v", err)
	}
}

// TestLoadFromDatabaseFailsIfNotEnabledOrForced ports
// ConfigServiceTest::test_load_from_database_fails_if_not_enabled_or_forced:
// with use_database unset and not forced, loadConfigFromDatabase answers false
// and leaves the current values alone even though the config row exists.
func TestLoadFromDatabaseFailsIfNotEnabledOrForced(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		svc := configService(ctx)

		svc.Set(ctx, "test_config_file.test_key", "test_value")
		svc.RegisterConfig("test_config_file.test_key", []string{"required", "string"}, true, false)

		publicConfig, err := svc.GetPublicConfig(ctx)
		if err != nil {
			return err
		}
		if nestedValue(publicConfig, "test_config_file", "test_key") != "test_value" {
			t.Errorf("getPublicConfig test_key = %v, want test_value", nestedValue(publicConfig, "test_config_file", "test_key"))
		}

		if err := storeConfigRow(ctx, map[string]any{"test_config_file.test_key": "foobar"}); err != nil {
			return err
		}

		loaded, err := svc.LoadConfigFromDatabase(ctx, false)
		if err != nil {
			return err
		}
		if loaded {
			t.Error("loadConfigFromDatabase() without use_database or force = true, want false")
		}

		publicConfig, err = svc.GetPublicConfig(ctx)
		if err != nil {
			return err
		}
		if nestedValue(publicConfig, "test_config_file", "test_key") != "test_value" {
			t.Errorf("after the refused load test_key = %v, want test_value (unchanged)", nestedValue(publicConfig, "test_config_file", "test_key"))
		}

		return nil
	}); err != nil {
		t.Fatalf("porting test_load_from_database_fails_if_not_enabled_or_forced: %v", err)
	}
}

// TestGetSingleConfigKey ports ConfigServiceTest::test_get_single_config_key:
// getConfig with a key answers that one key's registration merged with its
// value, and an unregistered key answers an empty map.
func TestGetSingleConfigKey(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		svc := configService(ctx)

		svc.Set(ctx, "test_config_file.test_key", "test_value")
		svc.RegisterConfig("test_config_file.test_key", []string{"required", "string"}, true, false)

		config, err := svc.GetConfig(ctx, "test_config_file.test_key")
		if err != nil {
			return err
		}
		if config["value"] != "test_value" {
			t.Errorf("getConfig(test_key) value = %v, want test_value", config["value"])
		}
		if config["public"] != true {
			t.Errorf("getConfig(test_key) public = %v, want true", config["public"])
		}
		if config["readonly"] != false {
			t.Errorf("getConfig(test_key) readonly = %v, want false", config["readonly"])
		}

		missing, err := svc.GetConfig(ctx, "test_config_file.key_does_not_exist")
		if err != nil {
			return err
		}
		if len(missing) != 0 {
			t.Errorf("getConfig on an unregistered key = %v, want an empty map", missing)
		}

		return nil
	}); err != nil {
		t.Fatalf("porting test_get_single_config_key: %v", err)
	}
}

// TestSetConfigSkipsUnregisteredKeys proves setConfig ignores keys that are not
// registered: they are neither validated nor stored, while the registered key
// is updated. The PHP setConfig skips keys outside its administrableConfig map.
func TestSetConfigSkipsUnregisteredKeys(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		svc := configService(ctx)

		svc.RegisterConfig("test_config_file.test_key", []string{"required", "string"}, true, false)

		// The unregistered key is skipped; the registered key is updated.
		if err := svc.SetConfig(ctx, map[string]any{
			"test_config_file.unregistered": "value",
			"test_config_file.test_key":     "value2",
		}); err != nil {
			t.Fatalf("setConfig with an unregistered key = %v, want no error (it is skipped)", err)
		}

		config, err := svc.GetConfig(ctx, "test_config_file.test_key")
		if err != nil {
			return err
		}
		if config["value"] != "value2" {
			t.Errorf("the registered key's value = %v, want value2", config["value"])
		}

		// The unregistered key never reaches the cached writable config.
		cached, found, err := tenancy.Cache(ctx).Get[map[string]any](ctx, settings.CacheKey)
		if err != nil {
			return err
		}
		if !found {
			t.Fatal("the writable config cache is missing after setConfig")
		}
		if _, ok := cached["test_config_file.unregistered"]; ok {
			t.Errorf("the cache holds the unregistered key = %v, want it absent", cached["test_config_file.unregistered"])
		}
		if cached["test_config_file.test_key"] != "value2" {
			t.Errorf("the cache holds test_key = %v, want value2", cached["test_config_file.test_key"])
		}

		return nil
	}); err != nil {
		t.Fatalf("testing setConfig with an unregistered key: %v", err)
	}
}

// TestReadonlyKeysNotOverwrittenByLoadFromDatabase proves loadConfigFromDatabase
// sets the registered non-readonly keys it holds but leaves the readonly keys
// at their current values, the PHP loadConfigFromDatabase's readonly check.
func TestReadonlyKeysNotOverwrittenByLoadFromDatabase(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		svc := configService(ctx)

		svc.RegisterConfig("test_config_file.readonly_key", []string{"required", "string"}, true, true)
		svc.RegisterConfig("test_config_file.writable_key", []string{"required", "string"}, true, false)

		svc.Set(ctx, "test_config_file.readonly_key", "original")
		svc.Set(ctx, "test_config_file.writable_key", "original")

		if err := storeConfigRow(ctx, map[string]any{
			"test_config_file.readonly_key": "from_db",
			"test_config_file.writable_key": "from_db",
		}); err != nil {
			return err
		}

		loaded, err := svc.LoadConfigFromDatabase(ctx, true)
		if err != nil {
			return err
		}
		if !loaded {
			t.Fatal("loadConfigFromDatabase(true) = false, want true")
		}

		readonly, err := svc.GetConfig(ctx, "test_config_file.readonly_key")
		if err != nil {
			return err
		}
		if readonly["value"] != "original" {
			t.Errorf("the readonly key's value = %v, want original (not overwritten by the load)", readonly["value"])
		}

		writable, err := svc.GetConfig(ctx, "test_config_file.writable_key")
		if err != nil {
			return err
		}
		if writable["value"] != "from_db" {
			t.Errorf("the writable key's value = %v, want from_db (overwritten by the load)", writable["value"])
		}

		return nil
	}); err != nil {
		t.Fatalf("testing readonly keys under loadConfigFromDatabase: %v", err)
	}
}