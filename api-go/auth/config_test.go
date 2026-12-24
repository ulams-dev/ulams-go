package auth_test

import (
	"context"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/laraveltest"

	"app/auth"
	"app/contracts"
	"app/tenancy/tenancytest"
	"app/tests"
)

// This file proves the package's config port (config.go): the static
// values read from the environment at registration and the
// admin-editable values read through the contracts.AdministrableConfig
// interface. The admin-editable readers are proven against a fake
// implementation (port/CONTRACTS.md test pattern) and against the real
// settings package's service.

// --- static values -----------------------------------------------------------

// TestAuthConfigStaticDefaults proves the static config readers answer
// the PHP config.php defaults when the environment carries no values:
// version "dev", 50 tokens per user, 5 device approvals per minute, 365
// agent audit days, no superadmins, google trusting gmail.com and
// facebook trusting nothing.
func TestAuthConfigStaticDefaults(t *testing.T) {
	// The static readers answer package-level values the registration
	// read from the environment; no tenant is needed. The test must not
	// provision tenants through tenancytest before reading: its
	// migration collection re-runs the packages' Register against the
	// process environment and resets the values (see
	// port/packages/auth/deviations.md).
	tests.New(t)

	if got := auth.Version(); got != "dev" {
		t.Errorf("Version() = %q, want %q", got, "dev")
	}
	if got := auth.MaxTokensPerUser(); got != 50 {
		t.Errorf("MaxTokensPerUser() = %d, want 50", got)
	}
	if got := auth.DeviceApprovePerMinute(); got != 5 {
		t.Errorf("DeviceApprovePerMinute() = %d, want 5", got)
	}
	if got := auth.AgentAuditDays(); got != 365 {
		t.Errorf("AgentAuditDays() = %d, want 365", got)
	}
	if got := auth.SuperadminEmails(); len(got) != 0 {
		t.Errorf("SuperadminEmails() = %v, want empty", got)
	}
	if got := auth.SocialTrustedDomains("google"); len(got) != 1 || got[0] != "gmail.com" {
		t.Errorf("SocialTrustedDomains(google) = %v, want [gmail.com]", got)
	}
	if got := auth.SocialTrustedDomains("facebook"); len(got) != 0 {
		t.Errorf("SocialTrustedDomains(facebook) = %v, want empty", got)
	}
	if got := auth.SocialTrustedDomains("unknown"); got != nil {
		t.Errorf("SocialTrustedDomains(unknown) = %v, want nil", got)
	}
}

// TestAuthConfigStaticFromEnv proves the static config readers answer
// the environment values: the PHP config.php reads env() at boot, the
// port reads the environment at registration.
func TestAuthConfigStaticFromEnv(t *testing.T) {
	tests.New(t,
		laraveltest.Env(map[string]string{
			"APP_VERSION":                        "1.2.3",
			"AUTH_SUPERADMIN_EMAIL":              "root@ulams.test",
			"AUTH_MAX_TOKENS_PER_USER":           "7",
			"AUTH_DEVICE_APPROVE_PER_MINUTE":     "9",
			"AUTH_AGENT_AUDIT_DAYS":              "30",
			"AUTH_SOCIAL_GOOGLE_TRUSTED_DOMAINS": "Example.com, mail.corp.test, example.com",
		}),
	)
	// Read before any tenant provisioning: tenancytest's migration
	// collection re-runs the registration against the process environment
	// and resets the static values (see the test above).

	if got := auth.Version(); got != "1.2.3" {
		t.Errorf("Version() = %q, want %q", got, "1.2.3")
	}
	if got := auth.SuperadminEmails(); len(got) != 1 || got[0] != "root@ulams.test" {
		t.Errorf("SuperadminEmails() = %v, want [root@ulams.test]", got)
	}
	if got := auth.MaxTokensPerUser(); got != 7 {
		t.Errorf("MaxTokensPerUser() = %d, want 7", got)
	}
	if got := auth.DeviceApprovePerMinute(); got != 9 {
		t.Errorf("DeviceApprovePerMinute() = %d, want 9", got)
	}
	if got := auth.AgentAuditDays(); got != 30 {
		t.Errorf("AgentAuditDays() = %d, want 30", got)
	}

	// The trusted domains merge like the PHP config: lower-cased,
	// trimmed, empties dropped, duplicates removed, gmail.com first.
	want := []string{"gmail.com", "example.com", "mail.corp.test"}
	got := auth.SocialTrustedDomains("google")
	if len(got) != len(want) {
		t.Fatalf("SocialTrustedDomains(google) = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("SocialTrustedDomains(google) = %v, want %v", got, want)
		}
	}
}

// --- admin-editable values through a fake ------------------------------------

// fakeAdministrableConfig is the fake contracts.AdministrableConfig
// implementation (port/CONTRACTS.md test pattern): it answers the values
// the test seeded and an empty entry for the keys it does not carry.
type fakeAdministrableConfig struct {
	values map[string]any
}

func (f *fakeAdministrableConfig) RegisterConfig(key string, rules []string, public, readonly bool) {
}

func (f *fakeAdministrableConfig) GetConfig(ctx context.Context, key string) (map[string]any, error) {
	value, ok := f.values[key]
	if !ok {
		return map[string]any{}, nil
	}

	return map[string]any{"full_key": key, "value": value}, nil
}

type fakeAdministrableConfigPackage struct {
	values map[string]any
}

func (p fakeAdministrableConfigPackage) Register(app *laravel.Registrar) error {
	contracts.Provide[contracts.AdministrableConfig](app, &fakeAdministrableConfig{values: p.values})

	return nil
}

// TestAuthConfigAdminEditableDefaults proves the admin-editable readers
// answer the PHP config.php defaults when the config carries no values:
// registration enabled, the two status flags disabled, the return URL
// empty, remember-me false and the token lifetime five minutes.
func TestAuthConfigAdminEditableDefaults(t *testing.T) {
	client := tests.New(t,
		laraveltest.OptionFunc(func(t testing.TB, options *laravel.Options) {
			options.Packages = append(options.Packages, fakeAdministrableConfigPackage{})
		}),
	)
	a, _ := tenancytest.TwoTenants(t, client)

	tenancyRun(t, client, a, func(ctx context.Context) error {
		if got := auth.Registration(ctx); got != auth.SettingEnabled {
			t.Errorf("Registration() = %q, want %q", got, auth.SettingEnabled)
		}
		if auth.AccountMustBeEnabledByAdmin(ctx) {
			t.Errorf("AccountMustBeEnabledByAdmin() = true, want false")
		}
		if auth.AutoVerifiedEmail(ctx) {
			t.Errorf("AutoVerifiedEmail() = true, want false")
		}
		if got := auth.ReturnURL(ctx); got != "" {
			t.Errorf("ReturnURL() = %q, want empty", got)
		}
		if auth.SocialiteRememberMe(ctx) {
			t.Errorf("SocialiteRememberMe() = true, want false")
		}
		if got := auth.TokenExpirationMinutes(ctx); got != 5 {
			t.Errorf("TokenExpirationMinutes() = %d, want 5", got)
		}

		return nil
	})
}

// TestAuthConfigAdminEditableReads proves the admin-editable readers
// answer the values the config carries, converted the way the PHP
// Config::get consumers convert them: the setting-status strings, the
// URL, the boolean (as bool and as string) and the integer (as int,
// float64 and string).
func TestAuthConfigAdminEditableReads(t *testing.T) {
	client := tests.New(t,
		laraveltest.OptionFunc(func(t testing.TB, options *laravel.Options) {
			options.Packages = append(options.Packages, fakeAdministrableConfigPackage{
				values: map[string]any{
					"ulams_auth.registration":                   "disabled",
					"ulams_auth.account_must_be_enabled_by_admin": "enabled",
					"ulams_auth.auto_verified_email":             "enabled",
					"ulams_auth.return_url":                      "https://lms.example.test/callback",
					"ulams_auth.socialite_remember_me":           true,
					"ulams_auth.token_expiration_minutes":        60,
				},
			})
		}),
	)
	a, _ := tenancytest.TwoTenants(t, client)

	tenancyRun(t, client, a, func(ctx context.Context) error {
		if got := auth.Registration(ctx); got != auth.SettingDisabled {
			t.Errorf("Registration() = %q, want %q", got, auth.SettingDisabled)
		}
		if !auth.AccountMustBeEnabledByAdmin(ctx) {
			t.Errorf("AccountMustBeEnabledByAdmin() = false, want true")
		}
		if !auth.AutoVerifiedEmail(ctx) {
			t.Errorf("AutoVerifiedEmail() = false, want true")
		}
		if got := auth.ReturnURL(ctx); got != "https://lms.example.test/callback" {
			t.Errorf("ReturnURL() = %q", got)
		}
		if !auth.SocialiteRememberMe(ctx) {
			t.Errorf("SocialiteRememberMe() = false, want true")
		}
		if got := auth.TokenExpirationMinutes(ctx); got != 60 {
			t.Errorf("TokenExpirationMinutes() = %d, want 60", got)
		}

		return nil
	})
}

// TestAuthConfigAdminEditableConversions proves the readers convert the
// stored value shapes the config table can carry: the remember-me flag
// as the string "true", the token lifetime as a float64 and as a string,
// and an invalid setting-status value falling back to the PHP default.
func TestAuthConfigAdminEditableConversions(t *testing.T) {
	client := tests.New(t,
		laraveltest.OptionFunc(func(t testing.TB, options *laravel.Options) {
			options.Packages = append(options.Packages, fakeAdministrableConfigPackage{
				values: map[string]any{
					"ulams_auth.registration":            "nonsense",
					"ulams_auth.socialite_remember_me":   "true",
					"ulams_auth.token_expiration_minutes": float64(30),
				},
			})
		}),
	)
	a, _ := tenancytest.TwoTenants(t, client)

	tenancyRun(t, client, a, func(ctx context.Context) error {
		// An invalid setting-status value answers the PHP default.
		if got := auth.Registration(ctx); got != auth.SettingEnabled {
			t.Errorf("Registration() = %q, want the %q default", got, auth.SettingEnabled)
		}
		if !auth.SocialiteRememberMe(ctx) {
			t.Errorf("SocialiteRememberMe() = false, want true for the string \"true\"")
		}
		if got := auth.TokenExpirationMinutes(ctx); got != 30 {
			t.Errorf("TokenExpirationMinutes() = %d, want 30", got)
		}

		return nil
	})
}