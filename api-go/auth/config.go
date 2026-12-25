package auth

import (
	"context"
	"strconv"

	"go.laravel.com/config"

	"app/contracts"
)

// This file ports the package's config file
// (api/packages/auth/src/config.php), which the PHP application merges
// under the UlamsAuthServiceProvider::CONFIG_KEY "ulams_auth". The
// config.php values split in two:
//
//   - the static values — superadmins, version, max_tokens_per_user,
//     device_approve_per_minute, agent_audit_days and
//     social_login.trusted_domains — read from the environment at
//     registration (loadStaticConfig), the way the PHP config.php reads
//     env() at boot;
//   - the admin-editable values — registration,
//     account_must_be_enabled_by_admin, auto_verified_email, return_url,
//     socialite_remember_me and token_expiration_minutes — carried by the
//     settings package's AdministrableConfigService, read here through
//     the contracts.AdministrableConfig interface. The settings package's
//     provider (task 101309) registers the keys; see
//     port/packages/auth/deviations.md.
//
// The Go framework has no config files and no generic config('key')
// getter; the static values live in package variables the registration
// fills, the way the compat package reads its language settings, and the
// admin-editable values go through the contract.

// ConfigKey is the PHP UlamsAuthServiceProvider::CONFIG_KEY: the prefix
// of every ulams_auth config key.
const ConfigKey = "ulams_auth"

// The PHP config.php defaults of the env-driven static values.
const (
	defaultVersion                = "dev"
	defaultMaxTokensPerUser       = 50
	defaultDeviceApprovePerMinute = 5
	defaultAgentAuditDays         = 365
)

// The static config values, read from the environment at registration
// (loadStaticConfig), the way the PHP config.php reads env() at boot.
var (
	// superadminEmails carries the ulams_auth.superadmins config — the
	// env AUTH_SUPERADMIN_EMAIL the PHP config reads — read at
	// registration the way the compat package reads its language
	// settings. UserService::login auto-verifies one of these emails
	// (checkIfSuperadmin).
	superadminEmails []string

	// socialTrustedDomains carries the ulams_auth.social_login.
	// trusted_domains config — the PHP config reads: google trusts
	// gmail.com plus the env AUTH_SOCIAL_GOOGLE_TRUSTED_DOMAINS (comma
	// separated), facebook trusts none. SocialAccountService links an
	// existing local account to a social identity by e-mail only when
	// the provider vouches for the address and its domain is listed here
	// for that provider. The defaults are the PHP config's values with
	// an empty env; loadStaticConfig re-reads the env.
	socialTrustedDomains = map[string][]string{
		"google":   {"gmail.com"},
		"facebook": {},
	}

	configVersion                string
	configMaxTokensPerUser       int
	configDeviceApprovePerMinute int
	configAgentAuditDays         int

	// configDemoEnabled carries the ulams_demo.enabled config — the demo
	// package's config.php reads env('DEMO_MODE'). The demo package is not
	// ported, so the meta handler's demo flag reads this value the auth
	// package loads at registration (see port/packages/auth/deviations.md).
	configDemoEnabled bool
)

// loadStaticConfig reads the package's static config from the
// environment, the env() reads the PHP config.php makes at boot.
// Package.Register calls it; every call re-reads the environment, so the
// registration stays idempotent.
func loadStaticConfig(env *config.Env) {
	// The ulams_auth.superadmins config: the env AUTH_SUPERADMIN_EMAIL
	// the PHP config reads, empty when the variable is unset (the PHP
	// array_filter drops the empty entry).
	superadminEmails = nil
	if email := env.String("AUTH_SUPERADMIN_EMAIL"); email != "" {
		superadminEmails = []string{email}
	}

	// The ulams_auth.social_login.trusted_domains config: google trusts
	// gmail.com plus the env AUTH_SOCIAL_GOOGLE_TRUSTED_DOMAINS (comma
	// separated); facebook trusts none — the PHP config.php.
	socialTrustedDomains = map[string][]string{
		"google":   trustedDomains("gmail.com", env.String("AUTH_SOCIAL_GOOGLE_TRUSTED_DOMAINS")),
		"facebook": {},
	}

	configVersion = env.String("APP_VERSION", defaultVersion)
	configMaxTokensPerUser = env.Int("AUTH_MAX_TOKENS_PER_USER", defaultMaxTokensPerUser)
	configDeviceApprovePerMinute = env.Int("AUTH_DEVICE_APPROVE_PER_MINUTE", defaultDeviceApprovePerMinute)
	configAgentAuditDays = env.Int("AUTH_AGENT_AUDIT_DAYS", defaultAgentAuditDays)

	// The ulams_demo.enabled config: the demo package's config.php reads
	// env('DEMO_MODE'). The demo package is not ported, so the meta
	// handler's demo flag reads this value.
	configDemoEnabled = env.Bool("DEMO_MODE", false)

	// The socialite provider credentials (api/config/services.php):
	// socialite_client.go reads them; the tenant's admin-editable
	// services.<provider>.* values override them at call time.
	loadSocialiteConfig(env)
}

// SuperadminEmails answers the ulams_auth.superadmins config: the
// email(s) whose login auto-verifies the account, the PHP
// config('ulams_auth.superadmins').
func SuperadminEmails() []string {
	return superadminEmails
}

// SocialTrustedDomains answers the ulams_auth.social_login.
// trusted_domains config of the provider: the domains the provider
// vouches for an e-mail address in, the PHP
// config('ulams_auth.social_login.trusted_domains.' . $provider). An
// unknown provider trusts nothing, the PHP Config::get default of [].
func SocialTrustedDomains(provider string) []string {
	return socialTrustedDomains[provider]
}

// Version answers the ulams_auth.version config: the env APP_VERSION,
// "dev" when the variable is unset, the PHP config('ulams_auth.version',
// 'dev').
func Version() string {
	return configVersion
}

// MaxTokensPerUser answers the ulams_auth.max_tokens_per_user config:
// the env AUTH_MAX_TOKENS_PER_USER, 50 when the variable is unset, the
// PHP config('ulams_auth.max_tokens_per_user', 50) — the most active
// scoped tokens one user may hold (ADR 0074).
func MaxTokensPerUser() int {
	return configMaxTokensPerUser
}

// DeviceApprovePerMinute answers the ulams_auth.
// device_approve_per_minute config: the env
// AUTH_DEVICE_APPROVE_PER_MINUTE, 5 when the variable is unset, the PHP
// config default of the ulams-device-approve rate limiter.
func DeviceApprovePerMinute() int {
	return configDeviceApprovePerMinute
}

// AgentAuditDays answers the ulams_auth.agent_audit_days config: the env
// AUTH_AGENT_AUDIT_DAYS, 365 when the variable is unset, the PHP
// config default — how long the agent audit log keeps its rows.
func AgentAuditDays() int {
	return configAgentAuditDays
}

// DemoEnabled answers the ulams_demo.enabled config: whether the tenant runs
// in demo mode, the PHP config('ulams_demo.enabled', false), which the demo
// package's config.php reads from the env DEMO_MODE. The demo package is not
// ported, so the meta handler's demo flag reads this value the auth package
// loads at registration (see port/packages/auth/deviations.md).
func DemoEnabled() bool {
	return configDemoEnabled
}

// The admin-editable config values below read the settings package's
// AdministrableConfigService through the contracts.AdministrableConfig
// interface. The PHP code reads the same values with Config::get, which
// answers the merged config.php default when the key carries no value;
// the Go readers answer the PHP config.php defaults the same way when
// the settings package is not installed, the key is not registered or it
// carries no value, so a missing provider never breaks a request.

// administrableValue answers the current value of the admin-editable
// config key, or nil when the settings package is not installed, the key
// is not registered or it carries no value.
func administrableValue(ctx context.Context, key string) any {
	service, err := contracts.Use[contracts.AdministrableConfig](ctx)
	if err != nil {
		return nil
	}

	entry, err := service.GetConfig(ctx, key)
	if err != nil {
		return nil
	}

	value, _ := entry["value"]

	return value
}

// Registration answers the ulams_auth.registration config: whether new
// accounts may register, the PHP config('ulams_auth.registration'),
// SettingStatusEnum::ENABLED by default.
func Registration(ctx context.Context) SettingStatus {
	value, ok := administrableValue(ctx, ConfigKey+".registration").(string)
	if !ok || !SettingStatusEnum.IsValidValue(SettingStatus(value)) {
		return SettingEnabled
	}

	return SettingStatus(value)
}

// AccountMustBeEnabledByAdmin answers the
// ulams_auth.account_must_be_enabled_by_admin config: whether a new
// account waits for an admin to activate it, the PHP
// config('ulams_auth.account_must_be_enabled_by_admin'),
// SettingStatusEnum::DISABLED (false) by default.
func AccountMustBeEnabledByAdmin(ctx context.Context) bool {
	return settingStatusEnabled(ctx, ConfigKey+".account_must_be_enabled_by_admin")
}

// AutoVerifiedEmail answers the ulams_auth.auto_verified_email config:
// whether new accounts start verified, the PHP
// config('ulams_auth.auto_verified_email'), SettingStatusEnum::DISABLED
// (false) by default.
func AutoVerifiedEmail(ctx context.Context) bool {
	return settingStatusEnabled(ctx, ConfigKey+".auto_verified_email")
}

// settingStatusEnabled answers whether the setting-status key carries
// the ENABLED value; a missing or invalid value answers false, the PHP
// config() answering the DISABLED default.
func settingStatusEnabled(ctx context.Context, key string) bool {
	value, ok := administrableValue(ctx, key).(string)

	return ok && value == string(SettingEnabled)
}

// ReturnURL answers the ulams_auth.return_url config: the URL the login
// flow returns to, the PHP config('ulams_auth.return_url'), null by
// default — the Go port answers the empty string.
func ReturnURL(ctx context.Context) string {
	value, _ := administrableValue(ctx, ConfigKey+".return_url").(string)

	return value
}

// SocialiteRememberMe answers the ulams_auth.socialite_remember_me
// config: whether a social login's token is a remember-me token, the PHP
// config('ulams_auth.socialite_remember_me', false), false by default.
func SocialiteRememberMe(ctx context.Context) bool {
	switch typed := administrableValue(ctx, ConfigKey+".socialite_remember_me").(type) {
	case bool:
		return typed
	case string:
		parsed, err := strconv.ParseBool(typed)

		return err == nil && parsed
	}

	return false
}

// TokenExpirationMinutes answers the ulams_auth.token_expiration_minutes
// config: the personal access token lifetime in minutes, the PHP
// config('ulams_auth.token_expiration_minutes'),
// TokenExpirationEnum::SHORT_TIME_IN_MINUTES (5) by default. A value
// that is not a positive number answers the default.
func TokenExpirationMinutes(ctx context.Context) int {
	minutes := int(TokenExpirationShortTime)

	switch typed := administrableValue(ctx, ConfigKey+".token_expiration_minutes").(type) {
	case int:
		if typed > 0 {
			minutes = typed
		}
	case float64:
		if typed > 0 {
			minutes = int(typed)
		}
	case string:
		if parsed, err := strconv.Atoi(typed); err == nil && parsed > 0 {
			minutes = parsed
		}
	}

	return minutes
}