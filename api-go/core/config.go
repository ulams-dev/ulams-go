package core

import (
	"context"
	"strings"

	laravel "go.laravel.com"
	"go.laravel.com/config"
)

// This file holds the Go counterpart of the PHP ulams.core config
// (api/packages/core/src/config.php). The framework has no config files: the
// settings are read from the environment once, at registration, into a Config
// the middleware carry (port/LARAVEL-GO-NOTES.md section 8). The Go key names
// and the differences from the PHP config are recorded in
// port/packages/core/deviations.md.

// defaultMetricsCIDRs is the PHP config's default for
// ulams.core.metrics.allowed_cidrs: the loopback and private ranges.
const defaultMetricsCIDRs = "127.0.0.0/8,10.0.0.0/8,172.16.0.0/12,192.168.0.0/16,::1/128,fc00::/7"

// defaultMetricsQueues is the PHP config's default for
// ulams.core.metrics.queues.
const defaultMetricsQueues = "default,broadcast,video,builder,queue-long-job"

// originExempt is the PHP config's fixed ulams.core.security.origin_exempt
// list: the endpoints authenticated by something other than the browser's
// ambient state, called by design from other origins or none (the sandboxed
// players send `Origin: null`). The patterns match the request path the way
// the PHP `$request->is(...)` does; the Go middleware matches them with
// web.Request.Is.
var originExempt = []string{
	// CSP reports of browsers: no credentials, any page (content origins
	// included) may send them
	"api/csp-report",
	"api/scorm/content/*/track",
	"api/liascript/progress/*",
	// cmi5 AUs on the content origin, authenticated by the one-time token of
	// the launch URL
	"api/cmi5/fetch",
	"trax/api/*/xapi/std/*",
	"api/lti/jwks",
	"api/lti/platform/authorize",
	"api/lti/platform/token",
	"api/lti/platform/deep-links",
	"api/lti/platform/ags/*",
	"api/lti/tool/login",
	"api/lti/tool/launch",
	// second step of a launch that used the platform's storage: posted by our
	// own page, whose referrer policy makes the browser send Origin: null
	"api/lti/tool/launch/verify",
	"api/lti/tool/deep-link",
	// SAML: the identity provider's browser POST (response, logout request)
	// comes from its own origin and is authenticated by the XML signature and
	// the single-use state, not by the browser's ambient state
	"api/identity/saml/*/acs",
	"api/identity/saml/*/slo",
	"api/payments-gateways/callback/*",
	"api/payments-gateways/webhook/*",
}

// Config holds the ulams.core settings, read from the environment at
// registration. It is the Go counterpart of the PHP `ulams.core` config array.
type Config struct {
	// IgnoreMigrations is ulams.core.ignore_migrations: skip loading the
	// package migrations. The PHP default is false; the Go port reads
	// CORE_IGNORE_MIGRATIONS (the PHP config carries no env for it).
	IgnoreMigrations bool
	// Security holds ulams.core.security.
	Security SecurityConfig
	// Csp holds ulams.core.csp.
	Csp CspConfig
	// Metrics holds ulams.core.metrics.
	Metrics MetricsConfig
}

// SecurityConfig holds the ulams.core.security settings the origin check
// reads.
type SecurityConfig struct {
	// OriginCheck is ulams.core.security.origin_check (env ORIGIN_CHECK,
	// default true): whether state-changing requests are checked against the
	// trusted origins.
	OriginCheck bool
	// AdminURL is ulams.core.security.admin_url (env ADMIN_URL): an origin of
	// the tenant's own apps, always trusted.
	AdminURL string
	// TrustedOrigins is ulams.core.security.trusted_origins (env
	// TRUSTED_ORIGINS, comma separated): extra trusted origins.
	TrustedOrigins []string
	// TrustLocalhostOutsideProduction is
	// ulams.core.security.trust_localhost_outside_production (fixed true):
	// outside production, localhost and *.localhost (any port) are trusted.
	TrustLocalhostOutsideProduction bool
	// OriginExempt is ulams.core.security.origin_exempt: the route patterns
	// the origin check skips.
	OriginExempt []string
	// FrontendURL is app.frontend_url (env FRONTEND_URL, default
	// http://localhost:1000/email): an origin of the tenant's own apps, always
	// trusted. The PHP config carries it under app, not ulams.core; the origin
	// check reads it, so the port keeps it here.
	FrontendURL string
	// AppURL is app.url (env APP_URL): an origin of the tenant's own apps,
	// always trusted. Read from the framework's config, not the environment.
	AppURL string
	// ContentOrigin is `config('ulams_uploads.content_origin') ?:
	// config('scorm.content_origin')` — both PHP configs read the CONTENT_ORIGIN
	// environment variable. The origin check reads it as a config value only,
	// without importing the uploads or scorm packages.
	ContentOrigin string
}

// CspConfig holds the ulams.core.csp settings.
type CspConfig struct {
	// RetentionDays is ulams.core.csp.retention_days (env
	// CSP_REPORT_RETENTION_DAYS, default 30): aggregated CSP report rows not
	// seen for this many days are deleted by csp-reports:prune.
	RetentionDays int
}

// MetricsConfig holds the ulams.core.metrics settings.
type MetricsConfig struct {
	// AllowedCIDRs is ulams.core.metrics.allowed_cidrs (env
	// METRICS_ALLOWED_CIDRS, default the loopback and private ranges): the
	// callers GET /metrics serves without a token.
	AllowedCIDRs []string
	// Token is ulams.core.metrics.token (env METRICS_TOKEN): the bearer token
	// GET /metrics accepts.
	Token string
	// Queues is ulams.core.metrics.queues (env METRICS_QUEUES, default
	// "default,broadcast,video,builder,queue-long-job"): the queues whose
	// depth and oldest job GET /metrics reports.
	Queues []string
}

// readConfig reads the ulams.core settings from the environment, the way the
// PHP config file does. appURL is the framework's app.url (APP_URL); the
// FrontendURL and ContentOrigin come from the environment.
func readConfig(env *config.Env, appURL string) Config {
	return Config{
		IgnoreMigrations: env.Bool("CORE_IGNORE_MIGRATIONS", false),
		Security: SecurityConfig{
			OriginCheck:                     env.Bool("ORIGIN_CHECK", true),
			AdminURL:                        env.String("ADMIN_URL"),
			TrustedOrigins:                  env.List("TRUSTED_ORIGINS"),
			TrustLocalhostOutsideProduction: true,
			OriginExempt:                    originExempt,
			FrontendURL:                     env.String("FRONTEND_URL", "http://localhost:1000/email"),
			AppURL:                          appURL,
			ContentOrigin:                   env.String("CONTENT_ORIGIN"),
		},
		Csp: CspConfig{
			RetentionDays: env.Int("CSP_REPORT_RETENTION_DAYS", 30),
		},
		Metrics: MetricsConfig{
			AllowedCIDRs: listEnv(env, "METRICS_ALLOWED_CIDRS", defaultMetricsCIDRs),
			Token:        env.String("METRICS_TOKEN"),
			Queues:       listEnv(env, "METRICS_QUEUES", defaultMetricsQueues),
		},
	}
}

// listEnv reads the comma-separated list env stores under name, falling back
// to parsing fallback the same way when the variable is unset. It mirrors the
// PHP config's `$list(env('NAME', 'a,b,c'))`: the fallback applies only when
// the variable is unset, and both paths split on commas, trim and drop empty
// items.
func listEnv(env *config.Env, name, fallback string) []string {
	raw, ok := env.Lookup(name)
	if !ok {
		raw = fallback
	}

	var items []string
	for item := range strings.SplitSeq(raw, ",") {
		if item = strings.TrimSpace(item); item != "" {
			items = append(items, item)
		}
	}

	return items
}

// ConfigFrom returns the ulams.core Config the application registered. It
// panics when ctx carries no application, the way the framework's config
// helpers do.
func ConfigFrom(ctx context.Context) *Config {
	return laravel.ServicesOf[*Config](ctx)
}