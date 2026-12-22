package tenancy_test

import (
	"context"
	"encoding/base64"
	"strings"
	"testing"

	"go.laravel.com/crypt"

	"app/tenancy"
)

// The tests in this file port the PHP package's
// tests/Unit/TenantNamingTest.php and cover the naming and support layer:
// the slug validation, the resource-name derivation, the `.env.<host>`
// value map and the dotenv quoting.
//
// The PHP tests set the ulams_tenancy config at runtime; the Go port reads
// the environment directly (until task 101119 consolidates the reads), so
// the tests set the variables with t.Setenv.

// newTenant builds the Tenant the PHP test would construct from the
// attribute array: new Tenant(TenantNaming::newTenantAttributes($slug)).
func newTenant(t *testing.T, ctx context.Context, slug string) tenancy.Tenant {
	t.Helper()

	attrs, err := tenancy.NewTenantAttributes(ctx, slug)
	if err != nil {
		t.Fatalf("building the attributes of %s: %v", slug, err)
	}

	return tenantFromAttributes(attrs)
}

// tenantFromAttributes builds the Tenant row the provisioning would store
// from the attributes: the secrets go into the encrypted columns as plain
// values, the way the PHP model's encrypted casts store them.
func tenantFromAttributes(attrs tenancy.TenantAttributes) tenancy.Tenant {
	return tenancy.Tenant{
		Slug:        attrs.Slug,
		Name:        attrs.Name,
		APIHost:     attrs.APIHost,
		FrontHost:   attrs.FrontHost,
		AdminHost:   attrs.AdminHost,
		DBName:      attrs.DBName,
		DBUser:      attrs.DBUser,
		DBPassword:  &crypt.Encrypted[string]{Value: attrs.DBPassword},
		AppKey:      &crypt.Encrypted[string]{Value: attrs.AppKey},
		Bucket:      attrs.Bucket,
		RedisPrefix: attrs.RedisPrefix,
		Status:      attrs.Status,
	}
}

// envValues builds the `.env.<host>` value map of the tenant and fails the
// test when the build fails.
func envValues(t *testing.T, ctx context.Context, tenant tenancy.Tenant) map[string]string {
	t.Helper()

	values, err := tenancy.EnvValues(ctx, tenant)
	if err != nil {
		t.Fatalf("building the env values of %s: %v", tenant.Slug, err)
	}

	return values
}

// TestNonstandardGatewayPortIsIncludedWithoutChangingTenantHosts ports
// TenantNamingTest::testNonstandardGatewayPortIsIncludedWithoutChangingTenantHosts.
func TestNonstandardGatewayPortIsIncludedWithoutChangingTenantHosts(t *testing.T) {
	t.Setenv("TENANCY_PORT", "18480")
	ctx := context.Background()

	attrs, err := tenancy.NewTenantAttributes(ctx, "academy")
	if err != nil {
		t.Fatalf("building the attributes: %v", err)
	}
	if attrs.APIHost != "academy.localhost" {
		t.Errorf("api_host = %q, want academy.localhost", attrs.APIHost)
	}

	tenant := tenantFromAttributes(attrs)

	apiURL, err := tenant.APIURL(ctx)
	if err != nil {
		t.Fatalf("building the api url: %v", err)
	}
	if apiURL != "http://academy.localhost:18480" {
		t.Errorf("api url = %q, want http://academy.localhost:18480", apiURL)
	}

	frontURL, err := tenant.FrontURL(ctx)
	if err != nil {
		t.Fatalf("building the front url: %v", err)
	}
	if frontURL != "http://academy.app.localhost:18480" {
		t.Errorf("front url = %q, want http://academy.app.localhost:18480", frontURL)
	}

	adminURL, err := tenant.AdminURL(ctx)
	if err != nil {
		t.Fatalf("building the admin url: %v", err)
	}
	if adminURL != "http://academy.admin.localhost:18480" {
		t.Errorf("admin url = %q, want http://academy.admin.localhost:18480", adminURL)
	}

	if origin := envValues(t, ctx, tenant)["CONTENT_ORIGIN"]; origin != "http://academy.content.localhost:18480" {
		t.Errorf("content origin = %q, want http://academy.content.localhost:18480", origin)
	}
}

// TestDefaultPortsRemainCanonicalAndInvalidPortsAreRejected ports
// TenantNamingTest::testDefaultPortsRemainCanonicalAndInvalidPortsAreRejected.
func TestDefaultPortsRemainCanonicalAndInvalidPortsAreRejected(t *testing.T) {
	ctx := context.Background()

	t.Setenv("TENANCY_SCHEME", "https")
	t.Setenv("TENANCY_PORT", "443")

	origin, err := tenancy.Origin(ctx, "api.example.org")
	if err != nil {
		t.Fatalf("building the origin: %v", err)
	}
	if origin != "https://api.example.org" {
		t.Errorf("origin = %q, want https://api.example.org", origin)
	}

	t.Setenv("TENANCY_PORT", "0")
	if _, err := tenancy.Origin(ctx, "api.example.org"); err == nil {
		t.Error("TENANCY_PORT=0: want an error, got none")
	}
}

// TestDerivesResourceNamesFromTheSlug ports
// TenantNamingTest::testDerivesResourceNamesFromTheSlug.
func TestDerivesResourceNamesFromTheSlug(t *testing.T) {
	ctx := context.Background()

	attrs, err := tenancy.NewTenantAttributes(ctx, "nightsky")
	if err != nil {
		t.Fatalf("building the attributes: %v", err)
	}

	for _, check := range []struct {
		key  string
		got  string
		want string
	}{
		{"api_host", attrs.APIHost, "nightsky.localhost"},
		{"front_host", attrs.FrontHost, "nightsky.app.localhost"},
		{"admin_host", attrs.AdminHost, "nightsky.admin.localhost"},
		{"db_name", attrs.DBName, "ulams_nightsky"},
		{"bucket", attrs.Bucket, "ulams-nightsky"},
		{"redis_prefix", attrs.RedisPrefix, "ulams_nightsky_"},
		{"status", attrs.Status, tenancy.StatusProvisioning},
	} {
		if check.got != check.want {
			t.Errorf("%s = %q, want %q", check.key, check.got, check.want)
		}
	}
}

// TestTheSixDemoSlugsFitTheMyDevilDatabaseNameLimit ports
// TenantNamingTest::testTheSixDemoSlugsFitTheMyDevilDatabaseNameLimit.
func TestTheSixDemoSlugsFitTheMyDevilDatabaseNameLimit(t *testing.T) {
	ctx := context.Background()

	for _, slug := range []string{"coffee", "oncall", "nightsky", "gravity", "poland", "ulam"} {
		if err := tenancy.AssertValidSlug(slug); err != nil {
			t.Errorf("slug %q: %v", slug, err)
		}
		if len(slug) > 10 {
			t.Errorf("slug %q is longer than 10 characters", slug)
		}

		attrs, err := tenancy.NewTenantAttributes(ctx, slug)
		if err != nil {
			t.Fatalf("building the attributes of %s: %v", slug, err)
		}
		if want := slug + ".app.localhost"; attrs.FrontHost != want {
			t.Errorf("front_host of %s = %q, want %q", slug, attrs.FrontHost, want)
		}
	}
}

// TestEveryTenantGetsItsOwnSecrets ports
// TenantNamingTest::testEveryTenantGetsItsOwnSecrets.
func TestEveryTenantGetsItsOwnSecrets(t *testing.T) {
	ctx := context.Background()

	a, err := tenancy.NewTenantAttributes(ctx, "alpha")
	if err != nil {
		t.Fatalf("building the attributes of alpha: %v", err)
	}
	b, err := tenancy.NewTenantAttributes(ctx, "bravo")
	if err != nil {
		t.Fatalf("building the attributes of bravo: %v", err)
	}

	if a.DBPassword == b.DBPassword {
		t.Error("the two tenants share the database password")
	}
	if a.AppKey == b.AppKey {
		t.Error("the two tenants share the app key")
	}

	// the app key is "base64:" plus the base64 of 32 random bytes, the PHP
	// substr($app_key, 7) check
	decoded, err := base64.StdEncoding.DecodeString(a.AppKey[7:])
	if err != nil {
		t.Fatalf("decoding the app key: %v", err)
	}
	if len(decoded) != 32 {
		t.Errorf("the app key holds %d bytes, want 32", len(decoded))
	}
}

// TestEnvValuesIsolateRedisDatabaseAndStorage ports
// TenantNamingTest::testEnvValuesIsolateRedisDatabaseAndStorage.
func TestEnvValuesIsolateRedisDatabaseAndStorage(t *testing.T) {
	ctx := context.Background()

	tenant := newTenant(t, ctx, "coffee")
	tenant.Name = "The Coffee Atlas"

	values := envValues(t, ctx, tenant)

	for _, check := range []struct{ key, want string }{
		{"REDIS_PREFIX", "ulams_coffee_"},
		{"CACHE_PREFIX", "ulams_coffee_cache"},
		{"HORIZON_PREFIX", "ulams_coffee_horizon:"},
		{"AWS_URL", "http://storage.localhost/ulams-coffee"},
		{"FRONTEND_URL", "http://coffee.app.localhost"},
		{"CONTENT_ORIGIN", "http://coffee.content.localhost"},
		{"INITIAL_USER_EMAIL", "admin@coffee.ulams.app"},
		{"MAIL_FROM_ADDRESS", "no-reply@coffee.ulams.app"},
	} {
		if got := values[check.key]; got != check.want {
			t.Errorf("%s = %q, want %q", check.key, got, check.want)
		}
	}
}

// TestContentOriginSupportsASameSiteSubdomainOfTheApp ports
// TenantNamingTest::testContentOriginSupportsASameSiteSubdomainOfTheApp.
func TestContentOriginSupportsASameSiteSubdomainOfTheApp(t *testing.T) {
	t.Setenv("TENANCY_SCHEME", "https")
	t.Setenv("TENANCY_API_HOST", "{slug}.api.ulams.app")
	t.Setenv("TENANCY_FRONT_HOST", "{slug}.app.ulams.app")
	t.Setenv("TENANCY_ADMIN_HOST", "{slug}.admin.ulams.app")
	t.Setenv("TENANCY_CONTENT_HOST", "{slug}.content.ulams.app")
	ctx := context.Background()

	values := envValues(t, ctx, newTenant(t, ctx, "coffee"))

	for _, check := range []struct{ key, want string }{
		{"CONTENT_ORIGIN", "https://coffee.content.ulams.app"},
		{"FRONTEND_URL", "https://coffee.app.ulams.app"},
		{"ADMIN_URL", "https://coffee.admin.ulams.app"},
		{"APP_URL", "https://coffee.api.ulams.app"},
	} {
		if got := values[check.key]; got != check.want {
			t.Errorf("%s = %q, want %q", check.key, got, check.want)
		}
	}

	// a different tenant gets a different content origin
	tea := envValues(t, ctx, newTenant(t, ctx, "tea"))
	if got := tea["CONTENT_ORIGIN"]; got != "https://tea.content.ulams.app" {
		t.Errorf("content origin of tea = %q, want https://tea.content.ulams.app", got)
	}
}

// TestContentOriginSupportsASeparateDomain ports
// TenantNamingTest::testContentOriginSupportsASeparateDomain.
func TestContentOriginSupportsASeparateDomain(t *testing.T) {
	t.Setenv("TENANCY_SCHEME", "https")
	t.Setenv("TENANCY_CONTENT_HOST", "{slug}.ulams-content.net")
	ctx := context.Background()

	values := envValues(t, ctx, newTenant(t, ctx, "coffee"))

	if got := values["CONTENT_ORIGIN"]; got != "https://coffee.ulams-content.net" {
		t.Errorf("content origin = %q, want https://coffee.ulams-content.net", got)
	}
}

// TestBucketPublicUrlPatternGivesEveryTenantItsOwnHost ports
// TenantNamingTest::testBucketPublicUrlPatternGivesEveryTenantItsOwnHost.
func TestBucketPublicUrlPatternGivesEveryTenantItsOwnHost(t *testing.T) {
	t.Setenv("TENANCY_BUCKET_PUBLIC_URL", "https://{slug}-files.ulams.app/")
	ctx := context.Background()

	coffee := envValues(t, ctx, newTenant(t, ctx, "coffee"))
	if got := coffee["AWS_URL"]; got != "https://coffee-files.ulams.app" {
		t.Errorf("aws url of coffee = %q, want https://coffee-files.ulams.app", got)
	}

	tea := envValues(t, ctx, newTenant(t, ctx, "tea"))
	if got := tea["AWS_URL"]; got != "https://tea-files.ulams.app" {
		t.Errorf("aws url of tea = %q, want https://tea-files.ulams.app", got)
	}
}

// TestBucketPublicUrlFallsBackToTheStoreUrlWithTheBucket ports
// TenantNamingTest::testBucketPublicUrlFallsBackToTheStoreUrlWithTheBucket.
func TestBucketPublicUrlFallsBackToTheStoreUrlWithTheBucket(t *testing.T) {
	t.Setenv("TENANCY_BUCKET_PUBLIC_URL", "")
	t.Setenv("TENANCY_STORAGE_PUBLIC_URL", "https://files.ulams.app/")
	ctx := context.Background()

	values := envValues(t, ctx, newTenant(t, ctx, "coffee"))

	if got := values["AWS_URL"]; got != "https://files.ulams.app/ulams-coffee" {
		t.Errorf("aws url = %q, want https://files.ulams.app/ulams-coffee", got)
	}
}

// TestEveryTenantGetsItsOwnH5PInternalToken ports
// TenantNamingTest::testEveryTenantGetsItsOwnH5PInternalToken.
func TestEveryTenantGetsItsOwnH5PInternalToken(t *testing.T) {
	ctx := context.Background()

	coffee := envValues(t, ctx, newTenant(t, ctx, "coffee"))["H5P_INTERNAL_TOKEN"]
	tea := envValues(t, ctx, newTenant(t, ctx, "tea"))["H5P_INTERNAL_TOKEN"]

	if len(coffee) != 64 {
		t.Errorf("the h5p token is %d characters long, want 64", len(coffee))
	}
	if coffee == tea {
		t.Error("the two tenants share the h5p internal token")
	}
}

// TestRejectsInvalidSlugs ports TenantNamingTest::testRejectsInvalidSlugs
// with its invalidSlugs data provider.
func TestRejectsInvalidSlugs(t *testing.T) {
	for _, slug := range []string{
		"a", "Coffee", "1abc", "with-dash", "under_score", "a.b",
		strings.Repeat("a", 31), "admin", "api", "docs", "files", "content",
	} {
		if err := tenancy.AssertValidSlug(slug); err == nil {
			t.Errorf("slug %q: want an error, got none", slug)
		}
	}
}

// TestQuotesEnvValuesOnlyWhenNeeded ports
// TenantNamingTest::testQuotesEnvValuesOnlyWhenNeeded.
func TestQuotesEnvValuesOnlyWhenNeeded(t *testing.T) {
	for _, check := range []struct{ value, want string }{
		{"ulams_coffee_horizon:", "ulams_coffee_horizon:"},
		{"base64:abc+/=", "base64:abc+/="},
		{"The Coffee Atlas", `"The Coffee Atlas"`},
		{`a "b" $c`, `"a \"b\" \$c"`},
	} {
		if got := tenancy.EnvValue(check.value); got != check.want {
			t.Errorf("env value of %q = %q, want %q", check.value, got, check.want)
		}
	}
}

// TestNewTenantAttributesProducesAValidSlugSetWithUniqueSecrets is the Go
// counterpart of the property the PHP suite checks across its tests: the
// attributes of every tenant pass the slug validation, carry the derived
// resource names and unique secrets.
func TestNewTenantAttributesProducesAValidSlugSetWithUniqueSecrets(t *testing.T) {
	ctx := context.Background()

	seen := map[string]string{}
	for _, slug := range []string{"coffee", "oncall", "nightsky", "gravity", "poland", "ulam"} {
		attrs, err := tenancy.NewTenantAttributes(ctx, slug)
		if err != nil {
			t.Fatalf("building the attributes of %s: %v", slug, err)
		}
		if err := tenancy.AssertValidSlug(attrs.Slug); err != nil {
			t.Errorf("the attributes of %s carry an invalid slug: %v", slug, err)
		}
		if attrs.Status != tenancy.StatusProvisioning {
			t.Errorf("status of %s = %q, want provisioning", slug, attrs.Status)
		}
		for _, secret := range []string{attrs.DBPassword, attrs.AppKey} {
			if other, clash := seen[secret]; clash {
				t.Errorf("the tenants %s and %s share the secret %q", other, slug, secret)
			}
			seen[secret] = slug
		}
	}
}

// TestEnvValuesOfTwoTenantsDifferInEveryTenantSpecificKey is the isolation
// property the PHP test checks for one tenant, stated for two: every
// tenant-specific key of the `.env.<host>` value map differs between two
// tenants.
func TestEnvValuesOfTwoTenantsDifferInEveryTenantSpecificKey(t *testing.T) {
	ctx := context.Background()

	coffee := envValues(t, ctx, newTenant(t, ctx, "coffee"))
	tea := envValues(t, ctx, newTenant(t, ctx, "tea"))

	for _, key := range []string{
		"APP_NAME", "APP_URL", "APP_KEY", "TENANT_SLUG", "FRONTEND_URL",
		"ADMIN_URL", "H5P_INTERNAL_TOKEN", "CONTENT_ORIGIN", "DB_DATABASE",
		"DB_USERNAME", "DB_PASSWORD", "AWS_BUCKET", "AWS_URL", "REDIS_PREFIX",
		"CACHE_PREFIX", "HORIZON_PREFIX", "MAIL_FROM_ADDRESS", "MAIL_FROM_NAME",
		"INITIAL_USER_EMAIL",
	} {
		if coffee[key] == "" || tea[key] == "" {
			t.Errorf("%s: a tenant holds the empty value (coffee %q, tea %q)", key, coffee[key], tea[key])
			continue
		}
		if coffee[key] == tea[key] {
			t.Errorf("%s: coffee and tea share the value %q", key, coffee[key])
		}
	}
}