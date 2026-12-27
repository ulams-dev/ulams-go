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

// Config holds the ulams_identity settings the OIDC client reads. It is the
// Go counterpart of the PHP `ulams_identity` config array.
type Config struct {
	// OIDC holds ulams_identity.oidc.
	OIDC OIDCConfig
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
		AllowInsecureURLs: env.Bool("IDENTITY_ALLOW_INSECURE_URLS", false),
	}
}

// ConfigFrom returns the ulams_identity Config the application registered.
// It panics when ctx carries no application, the way the framework's config
// helpers do.
func ConfigFrom(ctx context.Context) *Config {
	return laravel.ServicesOf[*Config](ctx)
}