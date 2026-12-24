package auth_test

import (
	"context"
	"slices"
	"testing"

	laravel "go.laravel.com"

	"app/auth"
	"app/settings"
	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
)

// This file proves the package's settings provider (settings_provider.go,
// the port of the PHP SettingsServiceProvider): the six admin-editable
// ulams_auth keys and the six socialite client keys are registered
// through the settings package's contracts.AdministrableConfig
// implementation, with the PHP provider's rules and flags, and the
// registration is idempotent — the application build runs every
// package's Register more than once and the registrations come out the
// same. The two-tenant check proves the tenant's config values do not
// leak between tenants.

// expectedRegistrations lists the keys registerSettings registers, with
// the PHP provider's rules and public/readonly flags.
var expectedRegistrations = []struct {
	key      string
	rules    []string
	public   bool
	readonly bool
}{
	{"ulams_auth.registration", []string{"required", "string", "in:enabled,disabled"}, true, false},
	{"ulams_auth.account_must_be_enabled_by_admin", []string{"required", "string", "in:enabled,disabled"}, true, false},
	{"ulams_auth.auto_verified_email", []string{"required", "string", "in:enabled,disabled"}, true, false},
	{"ulams_auth.return_url", []string{"required", "url"}, true, false},
	{"ulams_auth.socialite_remember_me", []string{"required", "boolean"}, true, false},
	{"ulams_auth.token_expiration_minutes", []string{"required", "integer"}, false, false},
	{"services.facebook.client_id", []string{"nullable", "string"}, false, false},
	{"services.facebook.client_secret", []string{"nullable", "string"}, false, false},
	{"services.facebook.redirect", []string{"nullable", "url"}, false, false},
	{"services.google.client_id", []string{"nullable", "string"}, false, false},
	{"services.google.client_secret", []string{"nullable", "string"}, false, false},
	{"services.google.redirect", []string{"nullable", "url"}, false, false},
}

// TestAuthSettingsProviderRegistersKeys proves the registration: every
// expected key is registered on the settings service with the PHP
// provider's rules and flags, and a key the provider does not register
// stays unregistered. The application build has already run the auth
// package's Register more than once (the migration collection and the
// build), so the registrations being exactly right proves the
// idempotency.
func TestAuthSettingsProviderRegistersKeys(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	tenancyRun(t, client, a, func(ctx context.Context) error {
		service := laravel.ServicesOf[*settings.AdministrableConfigService](ctx)

		for _, want := range expectedRegistrations {
			entry, err := service.GetConfig(ctx, want.key)
			if err != nil {
				t.Fatalf("GetConfig(%s): %v", want.key, err)
			}
			if len(entry) == 0 {
				t.Fatalf("%s is not registered", want.key)
			}
			if entry["full_key"] != want.key {
				t.Errorf("%s: full_key = %v", want.key, entry["full_key"])
			}
			rules, _ := entry["rules"].([]string)
			if !slices.Equal(rules, want.rules) {
				t.Errorf("%s: rules = %v, want %v", want.key, rules, want.rules)
			}
			if entry["public"] != want.public {
				t.Errorf("%s: public = %v, want %v", want.key, entry["public"], want.public)
			}
			if entry["readonly"] != want.readonly {
				t.Errorf("%s: readonly = %v, want %v", want.key, entry["readonly"], want.readonly)
			}
		}

		// A key the PHP provider does not register stays unregistered:
		// the static config values are not admin-editable.
		entry, err := service.GetConfig(ctx, "ulams_auth.version")
		if err != nil {
			t.Fatalf("GetConfig(ulams_auth.version): %v", err)
		}
		if len(entry) != 0 {
			t.Errorf("ulams_auth.version must not be registered, got %v", entry)
		}

		return nil
	})
}

// TestAuthSettingsProviderTwoTenants proves the tenant isolation of the
// admin-editable config: a value written for tenant a answers in tenant
// a and not in tenant b, and the registered keys — global, the PHP
// registrations — answer in both.
func TestAuthSettingsProviderTwoTenants(t *testing.T) {
	client := tests.New(t)
	a, b := tenancytest.TwoTenants(t, client)

	// Write the registration setting for tenant a through the settings
	// service's Set (the test seed the PHP config repository's set does).
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		service := laravel.ServicesOf[*settings.AdministrableConfigService](ctx)
		service.Set(ctx, "ulams_auth.registration", string(auth.SettingDisabled))

		return nil
	}); err != nil {
		t.Fatalf("seeding tenant a's config: %v", err)
	}

	// Tenant a reads the value it carries.
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		if got := auth.Registration(ctx); got != auth.SettingDisabled {
			t.Errorf("tenant a Registration() = %q, want %q", got, auth.SettingDisabled)
		}

		return nil
	}); err != nil {
		t.Fatalf("tenant a read: %v", err)
	}

	// Tenant b does not see it: the PHP config.php default answers.
	if err := tenancy.Run(client.Context(), b, func(ctx context.Context) error {
		if got := auth.Registration(ctx); got != auth.SettingEnabled {
			t.Errorf("tenant b Registration() = %q, want the %q default", got, auth.SettingEnabled)
		}

		// The registrations are global: tenant b sees the keys too.
		service := laravel.ServicesOf[*settings.AdministrableConfigService](ctx)
		entry, err := service.GetConfig(ctx, "ulams_auth.registration")
		if err != nil {
			t.Fatalf("tenant b GetConfig: %v", err)
		}
		if len(entry) == 0 {
			t.Errorf("tenant b does not see the registered key")
		}

		return nil
	}); err != nil {
		t.Fatalf("tenant b read: %v", err)
	}
}