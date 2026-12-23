package tenancy

import (
	"reflect"
	"strings"
	"testing"

	"go.laravel.com/config"
)

// These tests cover the package Config (config.go) at the unit level: every
// ulams_tenancy key reads its environment variable with the PHP default
// (api/packages/tenancy/src/config.php), the PHP env fallback chains hold,
// and the storage identity selection answers the PHP driver rules. The
// wiring that registers the provisioners per config is tested in
// config_test.go.

// TestConfigDefaultsMatchThePHPConfig proves every ulams_tenancy key answers
// its PHP default when its environment variable is unset.
func TestConfigDefaultsMatchThePHPConfig(t *testing.T) {
	cfg := readConfig(config.NewEnv(nil))

	emptyInherited := map[string]string{}
	for _, key := range InheritedEnvKeys {
		emptyInherited[key] = ""
	}

	rows := []struct {
		key  string
		got  any
		want any
	}{
		{"tenant_slug", cfg.TenantSlug, ""},
		{"enforce_known_hosts", cfg.EnforceKnownHosts, true},
		{"platform_command_host", cfg.PlatformCommandHost, "api.localhost"},
		{"new_sites", cfg.NewSites, false},
		{"platform_hosts", cfg.PlatformHosts, []string{"api.localhost", "localhost", "127.0.0.1", "caddy", "api"}},
		{"scheme", cfg.Scheme, "http"},
		{"port", cfg.Port, ""},
		{"api_host", cfg.APIHost, "{slug}.localhost"},
		{"front_host", cfg.FrontHost, "{slug}.app.localhost"},
		{"admin_host", cfg.AdminHost, "{slug}.admin.localhost"},
		{"content_host", cfg.ContentHost, "{slug}.content.localhost"},
		{"email_domain", cfg.EmailDomain, "{slug}.ulams.app"},
		{"database", cfg.Database, "ulams_{slug}"},
		{"bucket", cfg.Bucket, "ulams-{slug}"},
		{"redis_prefix", cfg.RedisPrefix, "ulams_{slug}_"},
		{"storage_public_url", cfg.StoragePublicURL, "http://storage.localhost"},
		{"bucket_public_url", cfg.BucketPublicURL, ""},
		{"inherited_env", cfg.InheritedEnv, emptyInherited},
		{"derived.max_per_parent", cfg.MaxDerivedPerParent, 5},
		{"demo_password", cfg.DemoPassword, "secret"},
		{"s3.endpoint", cfg.S3.Endpoint, ""},
		{"s3.region", cfg.S3.Region, "us-east-1"},
		{"s3.key", cfg.S3.Key, ""},
		{"s3.secret", cfg.S3.Secret, ""},
		{"s3.use_path_style_endpoint", cfg.S3.UsePathStyleEndpoint, true},
		{"s3.public_read_policy", cfg.S3.PublicReadPolicy, true},
		{"storage_identity.driver", cfg.StorageIdentity.Driver, "none"},
		{"storage_identity.endpoint", cfg.StorageIdentity.Endpoint, ""},
		{"admin_connection", cfg.AdminConnection, "pgsql_admin"},
		{"database_provisioner", cfg.DatabaseProvisioner, "admin"},
		{"scheduler_lock", cfg.SchedulerLock, true},
		{"platform_api", cfg.PlatformAPI, false},
		{"php_binary", cfg.PHPBinary, "php"},
		{"process_timeout", cfg.ProcessTimeout, 900},
		{"h5p_service_config_dir", cfg.H5PServiceConfigDir, ""},
	}

	for _, row := range rows {
		if !reflect.DeepEqual(row.got, row.want) {
			t.Errorf("ulams_tenancy.%s defaults to %v, want %v", row.key, row.got, row.want)
		}
	}
}

// TestConfigReadsEveryEnvVar proves every ulams_tenancy key reads its
// environment variable when it is set.
func TestConfigReadsEveryEnvVar(t *testing.T) {
	cfg := readConfig(config.NewEnv(map[string]string{
		"TENANT_SLUG":                    "acme",
		"TENANCY_ENFORCE_HOSTS":          "false",
		"TENANCY_PLATFORM_HOST":          "platform.test",
		"TENANCY_NEW_SITES":              "true",
		"TENANCY_PLATFORM_HOSTS":         "A.test, B.test",
		"TENANCY_SCHEME":                 "https",
		"TENANCY_PORT":                   "8443",
		"TENANCY_API_HOST":               "{slug}.api.test",
		"TENANCY_FRONT_HOST":             "{slug}.front.test",
		"TENANCY_ADMIN_HOST":             "{slug}.admin.test",
		"TENANCY_CONTENT_HOST":           "{slug}.content.test",
		"TENANCY_EMAIL_DOMAIN":           "{slug}.mail.test",
		"TENANCY_DATABASE":               "db_{slug}",
		"TENANCY_BUCKET":                 "bkt-{slug}",
		"TENANCY_REDIS_PREFIX":           "rd_{slug}_",
		"TENANCY_STORAGE_PUBLIC_URL":     "https://files.test",
		"TENANCY_BUCKET_PUBLIC_URL":      "https://{slug}.files.test",
		"ANTHROPIC_API_KEY":              "sk-anthropic",
		"ANTHROPIC_BASE_URL":             "https://ai.test",
		"AI_DRIVER":                      "driver",
		"AI_MODEL_DEFAULT":               "default-model",
		"AI_MODEL_LIGHT":                 "light-model",
		"AI_MODEL_PREMIUM":               "premium-model",
		"AI_MODEL_DEFAULT_LABEL":         "Default",
		"AI_MODEL_LIGHT_LABEL":           "Light",
		"AI_MODEL_PREMIUM_LABEL":         "Premium",
		"COMMERCE_CURRENCY":              "EUR",
		"COMMERCE_LOCALE":                "de",
		"TENANCY_MAX_DERIVED_PER_PARENT": "3",
		"TENANT_DEMO_PASSWORD":           "demo-pass",
		"TENANCY_S3_ENDPOINT":            "https://s3.test",
		"TENANCY_S3_REGION":              "eu-central-1",
		"TENANCY_S3_KEY":                 "s3-key",
		"TENANCY_S3_SECRET":              "s3-secret",
		"AWS_USE_PATH_STYLE_ENDPOINT":    "false",
		"TENANCY_S3_PUBLIC_READ_POLICY":  "false",
		"TENANCY_S3_IDENTITY_DRIVER":     "seaweedfs",
		"TENANCY_S3_IAM_ENDPOINT":        "https://iam.test",
		"TENANCY_ADMIN_CONNECTION":       "admin-conn",
		"TENANCY_DATABASE_PROVISIONER":   "manual",
		"TENANCY_SCHEDULER_LOCK":         "false",
		"TENANCY_PLATFORM_API":           "true",
		"TENANCY_PHP_BINARY":             "/usr/bin/php83",
		"TENANCY_PROCESS_TIMEOUT":        "60",
		"H5P_SERVICE_CONFIG_DIR":         "/srv/h5p-config",
	}))

	rows := []struct {
		key  string
		got  any
		want any
	}{
		{"tenant_slug", cfg.TenantSlug, "acme"},
		{"enforce_known_hosts", cfg.EnforceKnownHosts, false},
		{"platform_command_host", cfg.PlatformCommandHost, "platform.test"},
		{"new_sites", cfg.NewSites, true},
		{"platform_hosts", cfg.PlatformHosts, []string{"a.test", "b.test"}},
		{"scheme", cfg.Scheme, "https"},
		{"port", cfg.Port, "8443"},
		{"api_host", cfg.APIHost, "{slug}.api.test"},
		{"front_host", cfg.FrontHost, "{slug}.front.test"},
		{"admin_host", cfg.AdminHost, "{slug}.admin.test"},
		{"content_host", cfg.ContentHost, "{slug}.content.test"},
		{"email_domain", cfg.EmailDomain, "{slug}.mail.test"},
		{"database", cfg.Database, "db_{slug}"},
		{"bucket", cfg.Bucket, "bkt-{slug}"},
		{"redis_prefix", cfg.RedisPrefix, "rd_{slug}_"},
		{"storage_public_url", cfg.StoragePublicURL, "https://files.test"},
		{"bucket_public_url", cfg.BucketPublicURL, "https://{slug}.files.test"},
		{"inherited_env", cfg.InheritedEnv, map[string]string{
			"ANTHROPIC_API_KEY":      "sk-anthropic",
			"ANTHROPIC_BASE_URL":     "https://ai.test",
			"AI_DRIVER":              "driver",
			"AI_MODEL_DEFAULT":       "default-model",
			"AI_MODEL_LIGHT":         "light-model",
			"AI_MODEL_PREMIUM":       "premium-model",
			"AI_MODEL_DEFAULT_LABEL": "Default",
			"AI_MODEL_LIGHT_LABEL":   "Light",
			"AI_MODEL_PREMIUM_LABEL": "Premium",
			"COMMERCE_CURRENCY":      "EUR",
			"COMMERCE_LOCALE":        "de",
		}},
		{"derived.max_per_parent", cfg.MaxDerivedPerParent, 3},
		{"demo_password", cfg.DemoPassword, "demo-pass"},
		{"s3.endpoint", cfg.S3.Endpoint, "https://s3.test"},
		{"s3.region", cfg.S3.Region, "eu-central-1"},
		{"s3.key", cfg.S3.Key, "s3-key"},
		{"s3.secret", cfg.S3.Secret, "s3-secret"},
		{"s3.use_path_style_endpoint", cfg.S3.UsePathStyleEndpoint, false},
		{"s3.public_read_policy", cfg.S3.PublicReadPolicy, false},
		{"storage_identity.driver", cfg.StorageIdentity.Driver, "seaweedfs"},
		{"storage_identity.endpoint", cfg.StorageIdentity.Endpoint, "https://iam.test"},
		{"admin_connection", cfg.AdminConnection, "admin-conn"},
		{"database_provisioner", cfg.DatabaseProvisioner, "manual"},
		{"scheduler_lock", cfg.SchedulerLock, false},
		{"platform_api", cfg.PlatformAPI, true},
		{"php_binary", cfg.PHPBinary, "/usr/bin/php83"},
		{"process_timeout", cfg.ProcessTimeout, 60},
		{"h5p_service_config_dir", cfg.H5PServiceConfigDir, "/srv/h5p-config"},
	}

	for _, row := range rows {
		if !reflect.DeepEqual(row.got, row.want) {
			t.Errorf("ulams_tenancy.%s reads %v, want %v", row.key, row.got, row.want)
		}
	}
}

// TestConfigFollowsThePHPEnvFallbackChains proves the PHP env('A', env('B'))
// chains of api/packages/tenancy/src/config.php: the AWS_* variables back
// the s3 block and the legacy ANTROPHIC_API_KEY backs ANTHROPIC_API_KEY,
// and the TENANCY_* variables win over the fallbacks.
func TestConfigFollowsThePHPEnvFallbackChains(t *testing.T) {
	fallbacks := readConfig(config.NewEnv(map[string]string{
		"AWS_ENDPOINT":          "https://aws-s3.test",
		"AWS_DEFAULT_REGION":    "eu-west-1",
		"AWS_ACCESS_KEY_ID":     "aws-key",
		"AWS_SECRET_ACCESS_KEY": "aws-secret",
		"ANTROPHIC_API_KEY":     "sk-legacy",
	}))

	if fallbacks.S3.Endpoint != "https://aws-s3.test" {
		t.Errorf("s3.endpoint reads %q, want the AWS_ENDPOINT fallback", fallbacks.S3.Endpoint)
	}
	if fallbacks.S3.Region != "eu-west-1" {
		t.Errorf("s3.region reads %q, want the AWS_DEFAULT_REGION fallback", fallbacks.S3.Region)
	}
	if fallbacks.S3.Key != "aws-key" {
		t.Errorf("s3.key reads %q, want the AWS_ACCESS_KEY_ID fallback", fallbacks.S3.Key)
	}
	if fallbacks.S3.Secret != "aws-secret" {
		t.Errorf("s3.secret reads %q, want the AWS_SECRET_ACCESS_KEY fallback", fallbacks.S3.Secret)
	}
	if fallbacks.InheritedEnv["ANTHROPIC_API_KEY"] != "sk-legacy" {
		t.Errorf("ANTHROPIC_API_KEY reads %q, want the ANTROPHIC_API_KEY fallback", fallbacks.InheritedEnv["ANTHROPIC_API_KEY"])
	}

	primary := readConfig(config.NewEnv(map[string]string{
		"TENANCY_S3_ENDPOINT": "https://tenancy-s3.test",
		"AWS_ENDPOINT":        "https://aws-s3.test",
		"TENANCY_S3_REGION":   "us-west-2",
		"AWS_DEFAULT_REGION":  "eu-west-1",
		"ANTHROPIC_API_KEY":   "sk-new",
		"ANTROPHIC_API_KEY":   "sk-legacy",
	}))

	if primary.S3.Endpoint != "https://tenancy-s3.test" {
		t.Errorf("s3.endpoint reads %q, want the TENANCY_S3_ENDPOINT value", primary.S3.Endpoint)
	}
	if primary.S3.Region != "us-west-2" {
		t.Errorf("s3.region reads %q, want the TENANCY_S3_REGION value", primary.S3.Region)
	}
	if primary.InheritedEnv["ANTHROPIC_API_KEY"] != "sk-new" {
		t.Errorf("ANTHROPIC_API_KEY reads %q, want the ANTHROPIC_API_KEY value", primary.InheritedEnv["ANTHROPIC_API_KEY"])
	}
}

// TestMaxPerParentCastsThePHPEnvWay proves the PHP (int) cast of
// TENANCY_MAX_DERIVED_PER_PARENT: unset answers 5, a numeric value its
// value, a non-numeric value 0 — which refuses every registration until the
// variable is fixed.
func TestMaxPerParentCastsThePHPEnvWay(t *testing.T) {
	if got := readConfig(config.NewEnv(nil)).MaxDerivedPerParent; got != 5 {
		t.Errorf("the unset quota is %d, want 5", got)
	}
	if got := readConfig(config.NewEnv(map[string]string{"TENANCY_MAX_DERIVED_PER_PARENT": "3"})).MaxDerivedPerParent; got != 3 {
		t.Errorf("the quota is %d, want 3", got)
	}
	if got := readConfig(config.NewEnv(map[string]string{"TENANCY_MAX_DERIVED_PER_PARENT": "abc"})).MaxDerivedPerParent; got != 0 {
		t.Errorf("the non-numeric quota is %d, want 0", got)
	}
}

// TestSelectStorageIdentityProvisionerFollowsTheDriver proves the selection
// helper behind the wiring: the driver is matched case-insensitively, an
// empty driver is the "none" default and any other value answers the PHP
// InvalidArgumentException message.
func TestSelectStorageIdentityProvisionerFollowsTheDriver(t *testing.T) {
	null, err := selectStorageIdentityProvisioner(Config{})
	if err != nil {
		t.Fatalf("the empty driver: %v", err)
	}
	if _, ok := null.(NullStorageIdentityProvisioner); !ok {
		t.Errorf("the empty driver selected %T, want the null provisioner", null)
	}

	seaweed, err := selectStorageIdentityProvisioner(Config{
		S3:              S3Config{Region: "us-east-1", Key: "k", Secret: "s"},
		StorageIdentity: StorageIdentityConfig{Driver: "SeaweedFS"},
	})
	if err != nil {
		t.Fatalf("the seaweedfs driver: %v", err)
	}
	if _, ok := seaweed.(*SeaweedFsIdentityProvisioner); !ok {
		t.Errorf("the seaweedfs driver selected %T, want the SeaweedFS provisioner", seaweed)
	}

	_, err = selectStorageIdentityProvisioner(Config{StorageIdentity: StorageIdentityConfig{Driver: "typo"}})
	if err == nil {
		t.Fatal("the unknown driver answered no error")
	}
	if !strings.Contains(err.Error(), "TENANCY_S3_IDENTITY_DRIVER must be seaweedfs or none, got 'typo'.") {
		t.Errorf("the error is %q, want the PHP message", err.Error())
	}
}