package tenancy

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/crypt"
)

// This file holds the Go counterpart of the PHP ulams/tenancy TenantNaming
// (api/packages/tenancy/src/Support/TenantNaming.php): the slug validation,
// the resource-name patterns, the `.env.<host>` value map and the dotenv
// quoting. Go has no static classes, so the PHP static methods are
// package-level functions.
//
// The PHP reads its settings from the ulams_tenancy config file
// (src/config.php); the Go port reads them from the package Config
// (config.go), which Register builds from the environment with the PHP
// defaults. The functions take the context they need for the config read
// (namingConfig); port/packages/tenancy/deviations.md records the
// consolidation.

// SlugPattern matches a valid tenant slug: 2-30 characters, a lowercase
// letter first, then lowercase letters and digits. The PHP
// TenantNaming::SLUG_PATTERN is '/^[a-z][a-z0-9]{1,29}$/'; the Go pattern
// drops the PHP delimiters.
var SlugPattern = regexp.MustCompile(`^[a-z][a-z0-9]{1,29}$`)

// ReservedSlugs are the host names a tenant may not take, the PHP
// TenantNaming::RESERVED_SLUGS.
var ReservedSlugs = []string{
	"api", "app", "admin", "www", "storage", "minio", "ws", "metrics",
	"platform", "default", "test", "postgres", "docs", "files", "content",
	"status", "mail", "cdn", "assets",
}

// namingConfig returns the package Config the naming functions read: the
// Config the application registered when ctx carries an application, and a
// fresh read of the process environment otherwise — the unit tests call the
// naming functions with a bare context after setting the variables with
// t.Setenv. Both paths go through readConfig (config.go), the single
// key→env→default map of the package.
func namingConfig(ctx context.Context) Config {
	if cfg, ok := registeredConfig(ctx); ok {
		return *cfg
	}

	return readConfig(config.ReadEnv(""))
}

// registeredConfig returns the package Config the application registered,
// reporting whether ctx carries an application with one. laravel.ServicesOf
// panics without an application scope, so the panic is recovered here.
func registeredConfig(ctx context.Context) (cfg *Config, ok bool) {
	defer func() {
		if recover() != nil {
			cfg, ok = nil, false
		}
	}()

	return laravel.ServicesOf[*Config](ctx), true
}

// Origin builds the scheme + host + optional non-default port URL of host,
// the PHP TenantNaming::origin. The ulams_tenancy.port setting must be an
// integer between 1 and 65535 or Origin fails; a port equal to the scheme's
// default (443 for https, 80 for http) is left out, the way the PHP does.
func Origin(ctx context.Context, host string) (string, error) {
	cfg := namingConfig(ctx)
	scheme := cfg.Scheme

	if cfg.Port == "" {
		// the PHP config reads env('TENANCY_PORT') ?: null: an unset or
		// empty variable means no port
		return scheme + "://" + host, nil
	}

	port, err := strconv.Atoi(cfg.Port)
	if err != nil || port < 1 || port > 65535 {
		return "", fmt.Errorf("TENANCY_PORT must be between 1 and 65535.")
	}

	defaultPort := 80
	if scheme == "https" {
		defaultPort = 443
	}
	if port == defaultPort {
		return scheme + "://" + host, nil
	}

	return scheme + "://" + host + ":" + strconv.Itoa(port), nil
}

// AssertValidSlug fails for a slug that does not match SlugPattern or that
// is reserved, the PHP TenantNaming::assertValidSlug.
func AssertValidSlug(slug string) error {
	if !SlugPattern.MatchString(slug) {
		return fmt.Errorf("invalid tenant slug '%s': use 2-30 lowercase letters and digits, starting with a letter.", slug)
	}
	if slices.Contains(ReservedSlugs, slug) {
		return fmt.Errorf("tenant slug '%s' is reserved.", slug)
	}

	return nil
}

// InheritableKeys returns the keys a tenant can inherit from the platform or
// override, the PHP TenantNaming::inheritableKeys: the keys of the
// ulams_tenancy.inherited_env config. Secrets never travel through any other
// key.
func InheritableKeys(_ context.Context) []string {
	return slices.Clone(InheritedEnvKeys)
}

// InheritedValues returns the platform defaults (non-empty only) overlaid
// with the tenant's own overrides, the PHP TenantNaming::inheritedValues:
// the ulams_tenancy.inherited_env values that are set and non-empty,
// replaced by the tenant's env_overrides for the allow-listed keys with a
// non-empty value.
func InheritedValues(ctx context.Context, tenant Tenant) map[string]string {
	values := map[string]string{}
	for key, value := range namingConfig(ctx).InheritedEnv {
		if value != "" {
			values[key] = value
		}
	}

	if tenant.EnvOverrides != nil {
		allowed := InheritableKeys(ctx)
		for key, value := range tenant.EnvOverrides.Value {
			if value != "" && slices.Contains(allowed, key) {
				values[key] = value
			}
		}
	}

	return values
}

// Pattern returns the naming pattern for key with {slug} replaced by slug,
// the PHP TenantNaming::pattern. An unknown key answers the empty string,
// the PHP (string) null cast.
func Pattern(ctx context.Context, key, slug string) string {
	pattern := namingConfig(ctx).pattern(key)
	if pattern == "" {
		return ""
	}

	return strings.ReplaceAll(pattern, "{slug}", slug)
}

// TenantAttributes is the attribute set of a tenant that has not been
// provisioned yet, the PHP array TenantNaming::newTenantAttributes returns.
// The secrets are plain: the Tenant model's encrypted casts encrypt them on
// save, the way the PHP model's encrypted casts do.
type TenantAttributes struct {
	Slug        string
	Name        string
	APIHost     string
	FrontHost   string
	AdminHost   string
	DBName      string
	DBUser      string
	DBPassword  string
	AppKey      string
	Bucket      string
	RedisPrefix string
	Status      string
	Steps       map[string]string
}

// NewTenantAttributes builds the attributes of a tenant with the given slug
// that has not been provisioned yet, the PHP
// TenantNaming::newTenantAttributes: the derived resource names, a random
// 40-character database password and a "base64:"-prefixed random
// application key.
func NewTenantAttributes(ctx context.Context, slug string) (TenantAttributes, error) {
	if err := AssertValidSlug(slug); err != nil {
		return TenantAttributes{}, err
	}

	database := Pattern(ctx, "database", slug)

	return TenantAttributes{
		Slug:        slug,
		Name:        strTitle(slug),
		APIHost:     Pattern(ctx, "api_host", slug),
		FrontHost:   Pattern(ctx, "front_host", slug),
		AdminHost:   Pattern(ctx, "admin_host", slug),
		DBName:      database,
		DBUser:      database,
		DBPassword:  strRandom(40),
		AppKey:      "base64:" + base64.StdEncoding.EncodeToString(randomBytes(32)),
		Bucket:      Pattern(ctx, "bucket", slug),
		RedisPrefix: Pattern(ctx, "redis_prefix", slug),
		Status:      StatusProvisioning,
		Steps:       map[string]string{},
	}, nil
}

// EmailDomain returns the tenant's email domain, the PHP
// TenantNaming::emailDomain: the ulams_tenancy.email_domain pattern with
// {slug} replaced.
func EmailDomain(ctx context.Context, tenant Tenant) string {
	return Pattern(ctx, "email_domain", tenant.Slug)
}

// AdminEmail returns the tenant's admin email address, the PHP
// TenantNaming::adminEmail.
func AdminEmail(ctx context.Context, tenant Tenant) string {
	return "admin@" + EmailDomain(ctx, tenant)
}

// BucketPublicURL returns the browser-facing base URL of the tenant bucket,
// the PHP TenantNaming::bucketPublicUrl: the ulams_tenancy.bucket_public_url
// pattern with {slug} replaced when the store gives every bucket its own
// host name (R2 custom domain, ADR 0092), else the storage_public_url with
// the bucket in the path.
func BucketPublicURL(ctx context.Context, tenant Tenant) string {
	cfg := namingConfig(ctx)
	if cfg.BucketPublicURL != "" {
		return strings.TrimRight(strings.ReplaceAll(cfg.BucketPublicURL, "{slug}", tenant.Slug), "/")
	}

	return strings.TrimRight(cfg.StoragePublicURL, "/") + "/" + tenant.Bucket
}

// EnvValues returns the values written to `.env.<api_host>` on top of the
// platform `.env`, the PHP TenantNaming::envValues: the inherited platform
// values, the tenant's own object-store keys and sales channel, and the
// tenant's app identity, database, storage, cache and mail settings. It is
// the contract with the H5P service and the provisioner's env step.
func EnvValues(ctx context.Context, tenant Tenant) (map[string]string, error) {
	cfg := namingConfig(ctx)
	prefix := tenant.RedisPrefix

	// the tenant's own object-store key pair (ADR 0041); without one the
	// platform keys apply
	storageKeys := map[string]string{}
	if storage := tenant.StorageCredentials(); storage != nil {
		storageKeys["AWS_ACCESS_KEY_ID"] = storage.AccessKey
		storageKeys["AWS_SECRET_ACCESS_KEY"] = storage.Secret()
	}

	// the tenant's sales channel and the secret its order-event webhook is
	// signed with (ADR 0130)
	commerce := map[string]string{}
	if tenant.CommerceChannel != nil && *tenant.CommerceChannel != "" &&
		tenant.CommerceWebhookSecret != nil && tenant.CommerceWebhookSecret.Value != "" {
		commerce["COMMERCE_CHANNEL"] = *tenant.CommerceChannel
		commerce["COMMERCE_WEBHOOK_SECRET"] = tenant.CommerceWebhookSecret.Value
	}

	appURL, err := tenant.APIURL(ctx)
	if err != nil {
		return nil, err
	}
	frontURL, err := tenant.FrontURL(ctx)
	if err != nil {
		return nil, err
	}
	adminURL, err := tenant.AdminURL(ctx)
	if err != nil {
		return nil, err
	}
	contentOrigin, err := Origin(ctx, Pattern(ctx, "content_host", tenant.Slug))
	if err != nil {
		return nil, err
	}

	appKey := decrypted(tenant.AppKey)
	values := map[string]string{
		"APP_NAME":         tenant.Name,
		"APP_URL":          appURL,
		"APP_KEY":          appKey,
		"TENANT_SLUG":      tenant.Slug,
		"FRONTEND_URL":     frontURL,
		"ADMIN_URL":        adminURL,
		// packages/demo: password-less login and an hourly reset of the tenant
		"DEMO_MODE": "false",
		// the tenant's own token for API <-> H5P service calls (the service
		// reads it from this env file); derived from the tenant APP_KEY, so
		// it needs no extra secret storage
		"H5P_INTERNAL_TOKEN": h5pInternalToken(appKey),
		"CONTENT_ORIGIN":     contentOrigin,
		"DB_DATABASE":        tenant.DBName,
		"DB_USERNAME":        tenant.DBUser,
		"DB_PASSWORD":        decrypted(tenant.DBPassword),
		"FILESYSTEM_DRIVER":  "s3",
		"AWS_BUCKET":         tenant.Bucket,
		"AWS_URL":            BucketPublicURL(ctx, tenant),
		"REDIS_PREFIX":       prefix,
		"CACHE_PREFIX":       prefix + "cache",
		"HORIZON_PREFIX":     prefix + "horizon:",
		"MAIL_FROM_ADDRESS":  "no-reply@" + EmailDomain(ctx, tenant),
		"MAIL_FROM_NAME":     tenant.Name,
		"INITIAL_USER_EMAIL": AdminEmail(ctx, tenant),
		// DEV ONLY: the password of every demo user ulams:tenant:create makes
		"INITIAL_USER_PASSWORD": cfg.DemoPassword,
	}
	if tenant.Demo {
		values["DEMO_MODE"] = "true"
	}

	// The PHP `+` operator keeps the left-hand value on a key collision:
	// the inherited values win over the storage keys, the storage keys over
	// the commerce keys, and all of them over the fixed list above.
	for _, overlay := range []map[string]string{commerce, storageKeys, InheritedValues(ctx, tenant)} {
		for key, value := range overlay {
			if _, exists := values[key]; !exists {
				values[key] = value
			}
		}
	}

	return values, nil
}

// plainToken matches the dotenv values that need no quoting: letters,
// digits and the characters ._: /@+=,- (the inline pattern of the PHP
// TenantNaming::envValue).
var plainToken = regexp.MustCompile(`^[A-Za-z0-9_.:/@+=,-]+$`)

// EnvValue quotes a value for a dotenv file when it is not a plain token,
// the PHP TenantNaming::envValue: backslashes, double quotes and dollar
// signs are escaped and the value wrapped in double quotes.
func EnvValue(value string) string {
	if value == "" || plainToken.MatchString(value) {
		return value
	}

	escaped := strings.ReplaceAll(value, `\`, `\\`)
	escaped = strings.ReplaceAll(escaped, `"`, `\"`)
	escaped = strings.ReplaceAll(escaped, `$`, `\$`)

	return `"` + escaped + `"`
}

// h5pInternalToken derives the tenant's token for API <-> H5P service calls
// from its app key, the PHP
// hash_hmac('sha256', 'ulams-h5p-internal-token', $tenant->app_key): a
// 64-character lowercase hex digest.
func h5pInternalToken(appKey string) string {
	mac := hmac.New(sha256.New, []byte(appKey))
	mac.Write([]byte("ulams-h5p-internal-token"))

	return hex.EncodeToString(mac.Sum(nil))
}

// strTitle upper-cases the first letter of the slug, the PHP Str::title. A
// slug is a single lowercase word (SlugPattern), so the PHP word-by-word
// title casing reduces to this.
func strTitle(slug string) string {
	if slug == "" {
		return ""
	}

	return strings.ToUpper(slug[:1]) + slug[1:]
}

// strRandom mirrors Laravel's Str::random: base64 of random bytes with the
// padding and the / and + characters removed, truncated to length, repeated
// until the length is reached.
func strRandom(length int) string {
	var builder strings.Builder
	for builder.Len() < length {
		size := length - builder.Len()
		encoded := base64.StdEncoding.EncodeToString(randomBytes(size))
		encoded = strings.Map(func(r rune) rune {
			switch r {
			case '/', '+', '=':
				return -1
			}

			return r
		}, encoded)
		if len(encoded) > size {
			encoded = encoded[:size]
		}
		builder.WriteString(encoded)
	}

	return builder.String()
}

// randomBytes returns n bytes from the crypto-random source, which never
// fails in practice.
func randomBytes(n int) []byte {
	buffer := make([]byte, n)
	if _, err := rand.Read(buffer); err != nil {
		panic(err)
	}

	return buffer
}

// decrypted reads an encrypted column's value, the empty string when the
// column is null, the PHP (string) cast of a null encrypted attribute.
func decrypted(column *crypt.Encrypted[string]) string {
	if column == nil {
		return ""
	}

	return column.Value
}

// namingEnv reads name the way PHP's env() does: the variable's value when
// it is set (an empty value counts as set, the way PHP's env() returns ""),
// the fallback when it is not. It reads the process environment directly and
// serves the environment keys that are not ulams_tenancy settings (the demo
// seeder's INITIAL_USER_PASSWORD and INITIAL_USER_EMAIL); the ulams_tenancy
// settings go through the package Config (namingConfig, config.go). Tests
// set the variables with t.Setenv.
func namingEnv(_ context.Context, name, fallback string) string {
	if value, ok := lookupEnv(name); ok {
		return value
	}

	return fallback
}

// lookupEnv reads name from the process environment, reporting whether it
// is set.
func lookupEnv(name string) (string, bool) {
	return os.LookupEnv(name)
}