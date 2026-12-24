package auth

import (
	laravel "go.laravel.com"

	"app/contracts"
)

// This file ports the PHP SettingsServiceProvider
// (api/packages/auth/src/Providers/SettingsServiceProvider.php): at
// registration it registers the package's admin-editable config keys —
// and the socialite client keys — through the settings package's
// AdministrableConfigService, the PHP AdministrableConfig facade. The Go
// port reaches the service through the contracts.AdministrableConfig
// interface (contracts.Provider), because the auth package may not import
// the settings package; when no package provided the interface — the
// settings package is not installed — the registration is skipped, the
// PHP provider's class_exists(UlamsSettingsServiceProvider) guard.
//
// The settings service keeps the registrations globally (every tenant
// shares them) and the values per tenant, so registering the keys at
// every application build is idempotent: re-registering a key replaces
// its registration. See port/packages/auth/deviations.md.

// settingStatusRule is the PHP
// 'in:' . implode(',', SettingStatusEnum::getValues()) validation rule:
// the setting-status keys accept only the enum's two values, in the
// declaration order the PHP implode produces.
var settingStatusRule = "in:" + string(SettingEnabled) + "," + string(SettingDisabled)

// registerSettings registers the package's administrable config keys,
// the PHP SettingsServiceProvider::register. Package.Register calls it;
// every call produces the same registrations.
func registerSettings(app *laravel.Registrar) {
	config, err := contracts.Provider[contracts.AdministrableConfig](app)
	if err != nil {
		// The PHP provider checks class_exists(UlamsSettingsServiceProvider):
		// without the settings package there is no facade to register
		// through, and the package's config readers answer the PHP
		// config.php defaults (config.go).
		return
	}

	// The six admin-editable ulams_auth keys, the PHP provider's
	// registerConfig calls. The public and readonly flags match the PHP
	// signature's defaults (public true, readonly false) except where the
	// PHP call passes public=false.
	statusRules := []string{"required", "string", settingStatusRule}
	config.RegisterConfig(ConfigKey+".registration", statusRules, true, false)
	config.RegisterConfig(ConfigKey+".account_must_be_enabled_by_admin", statusRules, true, false)
	config.RegisterConfig(ConfigKey+".auto_verified_email", statusRules, true, false)
	config.RegisterConfig(ConfigKey+".return_url", []string{"required", "url"}, true, false)
	config.RegisterConfig(ConfigKey+".socialite_remember_me", []string{"required", "boolean"}, true, false)
	config.RegisterConfig(ConfigKey+".token_expiration_minutes", []string{"required", "integer"}, false, false)

	// The socialite client keys, the PHP provider's SOCIALITE block:
	// private (public=false), nullable, shared by every tenant.
	config.RegisterConfig("services.facebook.client_id", []string{"nullable", "string"}, false, false)
	config.RegisterConfig("services.facebook.client_secret", []string{"nullable", "string"}, false, false)
	config.RegisterConfig("services.facebook.redirect", []string{"nullable", "url"}, false, false)
	config.RegisterConfig("services.google.client_id", []string{"nullable", "string"}, false, false)
	config.RegisterConfig("services.google.client_secret", []string{"nullable", "string"}, false, false)
	config.RegisterConfig("services.google.redirect", []string{"nullable", "url"}, false, false)
}

// registeredAuthConfigKeys lists the keys registerSettings registers, in
// the PHP provider's order; the tests assert the registration against
// it.
var registeredAuthConfigKeys = []string{
	ConfigKey + ".registration",
	ConfigKey + ".account_must_be_enabled_by_admin",
	ConfigKey + ".auto_verified_email",
	ConfigKey + ".return_url",
	ConfigKey + ".socialite_remember_me",
	ConfigKey + ".token_expiration_minutes",
	"services.facebook.client_id",
	"services.facebook.client_secret",
	"services.facebook.redirect",
	"services.google.client_id",
	"services.google.client_secret",
	"services.google.redirect",
}

