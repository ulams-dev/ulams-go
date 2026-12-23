package tenancy

import (
	"cmp"
	"context"
	"strconv"
	"strings"

	laravel "go.laravel.com"
	"go.laravel.com/config"
)

// This file holds the package Config: every ulams_tenancy setting the PHP
// config file (api/packages/tenancy/src/config.php) declares, with its
// environment variable and PHP default. The Go port has no config files —
// mergeConfigFrom has no counterpart — so Register reads the settings from
// the environment once, through readConfig, and registers them as a service;
// ConfigFrom reads them back. This is the single key→env→default map of the
// package: the naming functions (naming.go), the derived quota
// (derivations.go) and the provisioner wiring (tenancy.go) all read through
// it (port/packages/tenancy/deviations.md).

// defaultPlatformHosts mirrors the PHP config's default
// (ulams_tenancy.platform_hosts): the hosts the platform itself answers on.
const defaultPlatformHosts = "api.localhost,localhost,127.0.0.1,caddy,api"

// The ulams-platform rate limiter: the PHP service provider registers
// RateLimiter::for('ulams-platform', Limit::perMinute(60)->by('platform:' .
// the authenticated user id or the IP)) in its boot. The framework's
// Throttle counts by the logged-in user's id and by the IP otherwise — the
// same keying — and the bucket isolates the counter the way the PHP named
// limiter does. The platform routes (routes.go) attach it; this is the one
// place its configuration lives, the PHP provider's boot.
const (
	// PlatformRateLimitPerMinute is the PHP Limit::perMinute(60).
	PlatformRateLimitPerMinute = 60
	// PlatformRateLimitBucket is the PHP limiter's name, 'ulams-platform'.
	PlatformRateLimitBucket = "ulams-platform"
)

// Config holds every ulams_tenancy setting, read from the environment at
// registration (readConfig). The field comments name the environment
// variable and the PHP default of each key.
type Config struct {
	// TenantSlug is ulams_tenancy.tenant_slug (env TENANT_SLUG): the slug of
	// the tenant this process serves, empty on the platform.
	TenantSlug string
	// EnforceKnownHosts is ulams_tenancy.enforce_known_hosts (env
	// TENANCY_ENFORCE_HOSTS, on unless set to false): hosts that are neither
	// platform hosts nor active tenants get a 404.
	EnforceKnownHosts bool
	// PlatformCommandHost is ulams_tenancy.platform_command_host (env
	// TENANCY_PLATFORM_HOST, default "api.localhost"): the host platform
	// commands run under.
	PlatformCommandHost string
	// NewSites is ulams_tenancy.new_sites (env TENANCY_NEW_SITES, off unless
	// set to true): "new site" in the course builder (ADR 0048).
	NewSites bool
	// PlatformHosts is ulams_tenancy.platform_hosts (env TENANCY_PLATFORM_HOSTS,
	// comma-separated, default "api.localhost,localhost,127.0.0.1,caddy,api"):
	// the hosts the platform answers on.
	PlatformHosts []string

	// Scheme is ulams_tenancy.scheme (env TENANCY_SCHEME, default "http").
	Scheme string
	// Port is ulams_tenancy.port (env TENANCY_PORT, empty for none): the
	// optional non-standard gateway port.
	Port string
	// APIHost is ulams_tenancy.api_host (env TENANCY_API_HOST, default
	// "{slug}.localhost").
	APIHost string
	// FrontHost is ulams_tenancy.front_host (env TENANCY_FRONT_HOST, default
	// "{slug}.app.localhost").
	FrontHost string
	// AdminHost is ulams_tenancy.admin_host (env TENANCY_ADMIN_HOST, default
	// "{slug}.admin.localhost").
	AdminHost string
	// ContentHost is ulams_tenancy.content_host (env TENANCY_CONTENT_HOST,
	// default "{slug}.content.localhost").
	ContentHost string
	// EmailDomain is ulams_tenancy.email_domain (env TENANCY_EMAIL_DOMAIN,
	// default "{slug}.ulams.app").
	EmailDomain string
	// Database is ulams_tenancy.database (env TENANCY_DATABASE, default
	// "ulams_{slug}").
	Database string
	// Bucket is ulams_tenancy.bucket (env TENANCY_BUCKET, default
	// "ulams-{slug}").
	Bucket string
	// RedisPrefix is ulams_tenancy.redis_prefix (env TENANCY_REDIS_PREFIX,
	// default "ulams_{slug}_").
	RedisPrefix string
	// StoragePublicURL is ulams_tenancy.storage_public_url (env
	// TENANCY_STORAGE_PUBLIC_URL, default "http://storage.localhost"): the
	// public base URL of the object store.
	StoragePublicURL string
	// BucketPublicURL is ulams_tenancy.bucket_public_url (env
	// TENANCY_BUCKET_PUBLIC_URL, empty for none): the public URL pattern of
	// one tenant bucket for stores that give every bucket its own host name
	// (ADR 0092).
	BucketPublicURL string

	// InheritedEnv is ulams_tenancy.inherited_env (ADR 0063): the
	// platform-level settings every tenant inherits, keyed by the env name
	// each reads. ANTHROPIC_API_KEY falls back to the legacy ANTROPHIC_API_KEY.
	// Values may be empty (the variable unset); InheritedValues filters them.
	InheritedEnv map[string]string
	// MaxDerivedPerParent is ulams_tenancy.derived.max_per_parent (env
	// TENANCY_MAX_DERIVED_PER_PARENT, default 5): at most this many active
	// derived tenants per parent (ADR 0141). A non-numeric value answers 0,
	// the PHP (int) cast, which refuses every registration until the
	// variable is fixed.
	MaxDerivedPerParent int
	// DemoPassword is ulams_tenancy.demo_password (env TENANT_DEMO_PASSWORD,
	// default "secret"): the password of every demo user
	// ulams:tenant:create makes. DEV ONLY.
	DemoPassword string

	// S3 is ulams_tenancy.s3: the object store tenant buckets are created on.
	S3 S3Config
	// StorageIdentity is ulams_tenancy.storage_identity: the per-tenant
	// object-store identity driver (ADR 0041).
	StorageIdentity StorageIdentityConfig

	// AdminConnection is ulams_tenancy.admin_connection (env
	// TENANCY_ADMIN_CONNECTION, default "pgsql_admin"): the connection with
	// CREATEROLE/CREATEDB rights the Postgres database provisioner runs on.
	AdminConnection string
	// DatabaseProvisioner is ulams_tenancy.database_provisioner (env
	// TENANCY_DATABASE_PROVISIONER, default "admin"): "admin" creates each
	// tenant's role and database through AdminConnection, "manual" only
	// checks that the tenant can log in (ADR 0091).
	DatabaseProvisioner string
	// SchedulerLock is ulams_tenancy.scheduler_lock (env
	// TENANCY_SCHEDULER_LOCK, on unless set to false): only the replica that
	// takes the per-minute lock runs the scheduler tick.
	SchedulerLock bool
	// PlatformAPI is ulams_tenancy.platform_api (env TENANCY_PLATFORM_API,
	// off unless set to true): the platform API answers its JSON only while
	// it is true and the request is on a platform host (ADR 0078).
	PlatformAPI bool
	// PHPBinary is ulams_tenancy.php_binary (env TENANCY_PHP_BINARY, default
	// "php"). The in-process command runner spawns no process, so the setting
	// has no counterpart under in-process execution (deviations.md).
	PHPBinary string
	// ProcessTimeout is ulams_tenancy.process_timeout (env
	// TENANCY_PROCESS_TIMEOUT, default 900). As PHPBinary: no counterpart
	// under in-process execution (deviations.md).
	ProcessTimeout int
	// H5PServiceConfigDir is ulams_tenancy.h5p_service_config_dir (env
	// H5P_SERVICE_CONFIG_DIR, empty for none): the production directory with
	// the least-privilege env files and Passport public keys the H5P service
	// mounts.
	H5PServiceConfigDir string
}

// S3Config is ulams_tenancy.s3: the object store tenant buckets are created
// on (MinIO or S3).
type S3Config struct {
	// Endpoint is ulams_tenancy.s3.endpoint (env TENANCY_S3_ENDPOINT,
	// falling back to AWS_ENDPOINT, empty for none).
	Endpoint string
	// Region is ulams_tenancy.s3.region (env TENANCY_S3_REGION, falling back
	// to AWS_DEFAULT_REGION, then "us-east-1").
	Region string
	// Key is ulams_tenancy.s3.key (env TENANCY_S3_KEY, falling back to
	// AWS_ACCESS_KEY_ID).
	Key string
	// Secret is ulams_tenancy.s3.secret (env TENANCY_S3_SECRET, falling back
	// to AWS_SECRET_ACCESS_KEY).
	Secret string
	// UsePathStyleEndpoint is ulams_tenancy.s3.use_path_style_endpoint (env
	// AWS_USE_PATH_STYLE_ENDPOINT, on unless set to false).
	UsePathStyleEndpoint bool
	// PublicReadPolicy is ulams_tenancy.s3.public_read_policy (env
	// TENANCY_S3_PUBLIC_READ_POLICY, on unless set to false): attach the
	// anonymous read-only policy to every tenant bucket; off for Cloudflare
	// R2 (ADR 0091).
	PublicReadPolicy bool
}

// StorageIdentityConfig is ulams_tenancy.storage_identity: the per-tenant
// object-store identities (ADR 0041).
type StorageIdentityConfig struct {
	// Driver is ulams_tenancy.storage_identity.driver (env
	// TENANCY_S3_IDENTITY_DRIVER, default "none"): "seaweedfs" gives every
	// tenant its own key pair through the store's embedded IAM API, "none"
	// keeps the platform keys.
	Driver string
	// Endpoint is ulams_tenancy.storage_identity.endpoint (env
	// TENANCY_S3_IAM_ENDPOINT, empty for none): where the IAM API listens;
	// empty falls back to the object store's endpoint.
	Endpoint string
}

// InheritedEnvKeys lists the ulams_tenancy.inherited_env keys in the PHP
// config's order; Config.InheritedEnv carries their values.
var InheritedEnvKeys = []string{
	"ANTHROPIC_API_KEY",
	"ANTHROPIC_BASE_URL",
	"AI_DRIVER",
	"AI_MODEL_DEFAULT",
	"AI_MODEL_LIGHT",
	"AI_MODEL_PREMIUM",
	"AI_MODEL_DEFAULT_LABEL",
	"AI_MODEL_LIGHT_LABEL",
	"AI_MODEL_PREMIUM_LABEL",
	"COMMERCE_CURRENCY",
	"COMMERCE_LOCALE",
}

// readConfig reads every ulams_tenancy setting from the environment, with
// the PHP defaults and fallback chains of api/packages/tenancy/src/config.php.
func readConfig(env *config.Env) Config {
	return Config{
		TenantSlug:          env.String("TENANT_SLUG"),
		EnforceKnownHosts:   env.Bool("TENANCY_ENFORCE_HOSTS", true),
		PlatformCommandHost: env.String("TENANCY_PLATFORM_HOST", "api.localhost"),
		NewSites:            env.Bool("TENANCY_NEW_SITES", false),
		PlatformHosts:       hostList(env.String("TENANCY_PLATFORM_HOSTS", defaultPlatformHosts)),

		Scheme:           env.String("TENANCY_SCHEME", "http"),
		Port:             env.String("TENANCY_PORT"),
		APIHost:          env.String("TENANCY_API_HOST", "{slug}.localhost"),
		FrontHost:        env.String("TENANCY_FRONT_HOST", "{slug}.app.localhost"),
		AdminHost:        env.String("TENANCY_ADMIN_HOST", "{slug}.admin.localhost"),
		ContentHost:      env.String("TENANCY_CONTENT_HOST", "{slug}.content.localhost"),
		EmailDomain:      env.String("TENANCY_EMAIL_DOMAIN", "{slug}.ulams.app"),
		Database:         env.String("TENANCY_DATABASE", "ulams_{slug}"),
		Bucket:           env.String("TENANCY_BUCKET", "ulams-{slug}"),
		RedisPrefix:      env.String("TENANCY_REDIS_PREFIX", "ulams_{slug}_"),
		StoragePublicURL: env.String("TENANCY_STORAGE_PUBLIC_URL", "http://storage.localhost"),
		BucketPublicURL:  env.String("TENANCY_BUCKET_PUBLIC_URL"),

		InheritedEnv:        readInheritedEnv(env),
		MaxDerivedPerParent: maxPerParent(env),
		DemoPassword:        env.String("TENANT_DEMO_PASSWORD", "secret"),

		S3: S3Config{
			// the PHP env('TENANCY_S3_ENDPOINT', env('AWS_ENDPOINT')) chain:
			// the first variable that is set wins, none answers empty.
			Endpoint:             cmp.Or(env.String("TENANCY_S3_ENDPOINT"), env.String("AWS_ENDPOINT")),
			Region:               cmp.Or(env.String("TENANCY_S3_REGION"), env.String("AWS_DEFAULT_REGION", "us-east-1")),
			Key:                  cmp.Or(env.String("TENANCY_S3_KEY"), env.String("AWS_ACCESS_KEY_ID")),
			Secret:               cmp.Or(env.String("TENANCY_S3_SECRET"), env.String("AWS_SECRET_ACCESS_KEY")),
			UsePathStyleEndpoint: env.Bool("AWS_USE_PATH_STYLE_ENDPOINT", true),
			PublicReadPolicy:     env.Bool("TENANCY_S3_PUBLIC_READ_POLICY", true),
		},
		StorageIdentity: StorageIdentityConfig{
			Driver:   env.String("TENANCY_S3_IDENTITY_DRIVER", "none"),
			Endpoint: env.String("TENANCY_S3_IAM_ENDPOINT"),
		},

		AdminConnection:     cmp.Or(env.String("TENANCY_ADMIN_CONNECTION"), "pgsql_admin"),
		DatabaseProvisioner: env.String("TENANCY_DATABASE_PROVISIONER", "admin"),
		SchedulerLock:       env.Bool("TENANCY_SCHEDULER_LOCK", true),
		PlatformAPI:         env.Bool("TENANCY_PLATFORM_API", false),
		// the PHP default is PHP_BINARY ?: 'php'; the Go process has no PHP
		// binary, so "php" is the default (deviations.md).
		PHPBinary:           cmp.Or(env.String("TENANCY_PHP_BINARY"), "php"),
		ProcessTimeout:      env.Int("TENANCY_PROCESS_TIMEOUT", 900),
		H5PServiceConfigDir: env.String("H5P_SERVICE_CONFIG_DIR"),
	}
}

// readInheritedEnv reads ulams_tenancy.inherited_env: every key with the
// environment variable it reads. ANTHROPIC_API_KEY falls back to the legacy
// ANTROPHIC_API_KEY, the PHP env('ANTHROPIC_API_KEY', env('ANTROPHIC_API_KEY')).
func readInheritedEnv(env *config.Env) map[string]string {
	values := make(map[string]string, len(InheritedEnvKeys))
	for _, key := range InheritedEnvKeys {
		values[key] = env.String(key)
	}
	values["ANTHROPIC_API_KEY"] = cmp.Or(env.String("ANTHROPIC_API_KEY"), env.String("ANTROPHIC_API_KEY"))

	return values
}

// maxPerParent reads ulams_tenancy.derived.max_per_parent the way the PHP
// (int) env cast does: unset answers 5, a numeric value its value, a
// non-numeric value 0 — which refuses every registration until the variable
// is fixed.
func maxPerParent(env *config.Env) int {
	raw, ok := env.Lookup("TENANCY_MAX_DERIVED_PER_PARENT")
	if !ok {
		return 5
	}

	max, err := strconv.Atoi(raw)
	if err != nil {
		return 0
	}

	return max
}

// pattern returns the naming pattern the Config holds for key, the PHP
// TenantNaming::pattern's config lookup: an unknown key answers the empty
// string.
func (c Config) pattern(key string) string {
	switch key {
	case "api_host":
		return c.APIHost
	case "front_host":
		return c.FrontHost
	case "admin_host":
		return c.AdminHost
	case "content_host":
		return c.ContentHost
	case "email_domain":
		return c.EmailDomain
	case "database":
		return c.Database
	case "bucket":
		return c.Bucket
	case "redis_prefix":
		return c.RedisPrefix
	default:
		return ""
	}
}

// ConfigFrom returns the ulams_tenancy Config the application registered. It
// panics when ctx carries no application, the way the framework's config
// helpers do.
func ConfigFrom(ctx context.Context) *Config {
	return laravel.ServicesOf[*Config](ctx)
}

// hostList splits a comma-separated environment value into lower-cased,
// trimmed hosts, dropping empty items, the way the PHP config's $list helper
// does.
func hostList(value string) []string {
	var hosts []string
	for item := range strings.SplitSeq(value, ",") {
		if item = strings.ToLower(strings.TrimSpace(item)); item != "" {
			hosts = append(hosts, item)
		}
	}

	return hosts
}