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
}

// Config holds the ulams_identity settings the OIDC and SAML clients read. It
// is the Go counterpart of the PHP `ulams_identity` config array.
type Config struct {
	// OIDC holds ulams_identity.oidc.
	OIDC OIDCConfig
	// SAML holds ulams_identity.saml.
	SAML SAMLConfig
	// MaxProviders is ulams_identity.max_providers (env IDENTITY_MAX_PROVIDERS,
	// default 10): the identity providers one tenant may configure.
	MaxProviders int
	// AllowInsecureURLs is ulams_identity.allow_insecure_urls (env
	// IDENTITY_ALLOW_INSECURE_URLS, default false): lifts the SSRF guard for
	// provider URLs in development.
	AllowInsecureURLs bool
}

// readConfig reads the ulams_identity settings from the environment, the way
// the PHP config file does. The oidc.* values are fixed (the PHP config
// carries no env for them); only allow_insecure_urls reads an environment
// variable.
func readConfig(env *config.Env) Config {
	return Config{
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
		},
		MaxProviders:      env.Int("IDENTITY_MAX_PROVIDERS", 10),
		AllowInsecureURLs: env.Bool("IDENTITY_ALLOW_INSECURE_URLS", false),
	}
}

// ConfigFrom returns the ulams_identity Config the application registered.
// It panics when ctx carries no application, the way the framework's config
// helpers do.
func ConfigFrom(ctx context.Context) *Config {
	return laravel.ServicesOf[*Config](ctx)
}