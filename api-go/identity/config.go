package identity

import (
	"context"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/config"
)

// This file holds the Go counterpart of the PHP ulams_identity config
// (api/packages/identity/src/config.php). The framework has no config files:
// the settings are read from the environment once, at registration, into a
// Config the services carry (port/LARAVEL-GO-NOTES.md section 8). The Go key
// names and the differences from the PHP config are recorded in
// port/packages/identity/deviations.md.

// OIDCConfig holds the ulams_identity.oidc settings. The PHP config carries
// fixed values for these (not env-driven); the Go port keeps the same fixed
// defaults.
type OIDCConfig struct {
	// DiscoveryTTL is ulams_identity.oidc.discovery_ttl (fixed 86400): how
	// long a discovery document is cached.
	DiscoveryTTL time.Duration
	// JWKSTTL is ulams_identity.oidc.jwks_ttl (fixed 3600): how long a JWKS
	// key set is cached.
	JWKSTTL time.Duration
	// Leeway is ulams_identity.oidc.leeway (fixed 60): clock skew allowed on
	// exp, nbf and iat of ID tokens.
	Leeway time.Duration
	// Timeout is ulams_identity.oidc.timeout (fixed 10): the whole-request
	// timeout for outbound calls to the provider.
	Timeout time.Duration
	// MaxResponseBytes is ulams_identity.oidc.max_response_bytes (fixed
	// 1048576): the largest response body accepted from the provider.
	MaxResponseBytes int
}

// SAMLConfig holds the ulams_identity.saml settings. The PHP config carries
// fixed values for most of these; only max_age reads an environment variable.
type SAMLConfig struct {
	// MaxAge is ulams_identity.saml.max_age (env IDENTITY_SAML_MAX_AGE,
	// default 300): an assertion older than this, from its IssueInstant, is
	// refused even when its own validity window is longer.
	MaxAge time.Duration
	// ClockSkew is ulams_identity.saml.clock_skew (fixed 180): the allowed
	// clock difference between this server and the IdP, in seconds.
	ClockSkew time.Duration
	// MaxBodyBytes is ulams_identity.saml.max_body_bytes (fixed 262144):
	// the largest SAMLResponse / SAMLRequest / LogoutResponse body read, in
	// bytes, before base64 decoding.
	MaxBodyBytes int
	// Timeout is ulams_identity.saml.timeout (fixed 10): the whole-request
	// timeout for outbound calls to fetch IdP metadata, in seconds.
	Timeout time.Duration
	// MetadataMaxBytes is ulams_identity.saml.metadata_max_bytes (fixed
	// 2097152): the largest IdP metadata document accepted.
	MetadataMaxBytes int
	// SPKeyBits is ulams_identity.saml.sp_key_bits (fixed 3072): the RSA size
	// of the SP key pairs generated per provider.
	SPKeyBits int
	// SPCertYears is ulams_identity.saml.sp_cert_years (fixed 5): the validity
	// of the generated SP certificates, in years.
	SPCertYears int
	// SLOTTl is ulams_identity.saml.slo_ttl (fixed 600): how long a
	// LogoutRequest we sent waits for the IdP's answer, in seconds.
	SLOTTl time.Duration
	// MetadataRefreshAt is ulams_identity.saml.metadata_refresh_at (fixed
	// '03:30'): the time of day the daily identity:refresh-metadata schedule
	// entry runs.
	MetadataRefreshAt string
}

// SCIMConfig holds the ulams_identity.scim settings. The PHP config carries
// fixed values for most of these; only rate_limit and delete_behaviour read
// environment variables.
type SCIMConfig struct {
	// RateLimit is ulams_identity.scim.rate_limit (env IDENTITY_SCIM_RATE,
	// default 600): SCIM requests per minute and token. Entra ID bursts on
	// the first sync, hence the generous default.
	RateLimit int
	// DeleteBehaviour is ulams_identity.scim.delete_behaviour (env
	// IDENTITY_SCIM_DELETE, default 'deactivate'): `deactivate` keeps the
	// account and the learning record; `anonymise` soft-deletes and masks the
	// personal data.
	DeleteBehaviour string
	// DefaultCount is ulams_identity.scim.default_count (fixed 100): the
	// default page size of a SCIM list request.
	DefaultCount int
	// MaxCount is ulams_identity.scim.max_count (fixed 200): the largest page
	// size a SCIM list request may ask for.
	MaxCount int
	// MaxBodyBytes is ulams_identity.scim.max_body_bytes (fixed 1048576): the
	// largest SCIM request body accepted, in bytes.
	MaxBodyBytes int
	// DocsURL is ulams_identity.scim.docs_url (env ULAMS_DOCS_URL): published
	// as documentationUri in ServiceProviderConfig when set.
	DocsURL string
}

// Config holds the ulams_identity settings the OIDC, SAML and SCIM services
// read. It is the Go counterpart of the PHP `ulams_identity` config array.
type Config struct {
	// Enabled is ulams_identity.enabled (env IDENTITY_ENABLED, default
	// true): switches the public sign-in and SCIM route groups off, the way
	// the PHP routes.php skips them when the config is false. The admin
	// routes stay.
	Enabled bool
	// OIDC holds ulams_identity.oidc.
	OIDC OIDCConfig
	// SAML holds ulams_identity.saml.
	SAML SAMLConfig
	// SCIM holds ulams_identity.scim.
	SCIM SCIMConfig
	// MaxProviders is ulams_identity.max_providers (env IDENTITY_MAX_PROVIDERS,
	// default 10): the identity providers one tenant may configure.
	MaxProviders int
	// AllowInsecureURLs is ulams_identity.allow_insecure_urls (env
	// IDENTITY_ALLOW_INSECURE_URLS, default false): lifts the SSRF guard for
	// provider URLs in development.
	AllowInsecureURLs bool
	// PublicRateLimit is ulams_identity.public_rate_limit (fixed 30): requests
	// per minute on the public sign-in routes, counted per IP address — the
	// PHP ulams-identity named rate limiter's limit.
	PublicRateLimit int
	// AdminRateLimit is ulams_identity.admin_rate_limit (fixed 60): requests
	// per minute on the admin routes, counted per user — the PHP
	// ulams-identity-admin named rate limiter's limit.
	AdminRateLimit int
}

// readConfig reads the ulams_identity settings from the environment, the way
// the PHP config file does. The oidc.* values are fixed (the PHP config
// carries no env for them); enabled and allow_insecure_urls read environment
// variables.
func readConfig(env *config.Env) Config {
	return Config{
		Enabled: env.Bool("IDENTITY_ENABLED", true),
		OIDC: OIDCConfig{
			DiscoveryTTL:     86400 * time.Second,
			JWKSTTL:          3600 * time.Second,
			Leeway:           60 * time.Second,
			Timeout:          10 * time.Second,
			MaxResponseBytes: 1048576,
		},
		SAML: SAMLConfig{
			MaxAge:           time.Duration(env.Int("IDENTITY_SAML_MAX_AGE", 300)) * time.Second,
			ClockSkew:        180 * time.Second,
			MaxBodyBytes:     262144,
			Timeout:          10 * time.Second,
			MetadataMaxBytes: 2097152,
			SPKeyBits:        3072,
			SPCertYears:      5,
			SLOTTl:           600 * time.Second,

			MetadataRefreshAt: "03:30",
		},
		SCIM: SCIMConfig{
			RateLimit:       env.Int("IDENTITY_SCIM_RATE", 600),
			DeleteBehaviour: env.String("IDENTITY_SCIM_DELETE", "deactivate"),
			DefaultCount:    100,
			MaxCount:        200,
			MaxBodyBytes:    1048576,
			DocsURL:         env.String("ULAMS_DOCS_URL", ""),
		},
		MaxProviders:      env.Int("IDENTITY_MAX_PROVIDERS", 10),
		AllowInsecureURLs: env.Bool("IDENTITY_ALLOW_INSECURE_URLS", false),
		PublicRateLimit:   30,
		AdminRateLimit:    60,
	}
}

// ConfigFrom returns the ulams_identity Config the application registered.
// It panics when ctx carries no application, the way the framework's config
// helpers do.
func ConfigFrom(ctx context.Context) *Config {
	return laravel.ServicesOf[*Config](ctx)
}