package identity_test

// The identity package's wiring tests (task 101421): the ulams_identity
// config defaults, the two named rate limiters (ulams-identity per IP,
// ulams-identity-admin per user), the schedule registration (the metadata
// refresh daily at 03:30 and the prune daily at 03:50, the PHP
// UlamsIdentityServiceProvider::boot) and the identity:prune command. The
// full feature tests port in tasks 101423-101429.

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/identity"
	"app/models"
	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
)

// TestIdentityConfigDefaults proves the ulams_identity config the package
// registers carries the PHP config's defaults (api/packages/identity/src/
// config.php): enabled, max_providers 10, the fixed oidc.*, saml.* and
// scim.* values, allow_insecure_urls off, the metadata refresh time '03:30'
// and the two rate limits 30 and 60.
func TestIdentityConfigDefaults(t *testing.T) {
	client := tests.New(t)

	cfg := identity.ConfigFrom(client.Context())
	if cfg == nil {
		t.Fatal("the ulams_identity config is not registered")
	}

	if !cfg.Enabled {
		t.Error("enabled = false, want the default true")
	}
	if cfg.MaxProviders != 10 {
		t.Errorf("max_providers = %d, want 10", cfg.MaxProviders)
	}
	if cfg.PublicRateLimit != 30 {
		t.Errorf("public_rate_limit = %d, want 30", cfg.PublicRateLimit)
	}
	if cfg.AdminRateLimit != 60 {
		t.Errorf("admin_rate_limit = %d, want 60", cfg.AdminRateLimit)
	}
	if cfg.AllowInsecureURLs {
		t.Error("allow_insecure_urls = true, want the default false")
	}

	// The fixed oidc.* values.
	if cfg.OIDC.DiscoveryTTL != 86400*time.Second {
		t.Errorf("oidc.discovery_ttl = %s, want 24h", cfg.OIDC.DiscoveryTTL)
	}
	if cfg.OIDC.JWKSTTL != 3600*time.Second {
		t.Errorf("oidc.jwks_ttl = %s, want 1h", cfg.OIDC.JWKSTTL)
	}
	if cfg.OIDC.Leeway != 60*time.Second {
		t.Errorf("oidc.leeway = %s, want 60s", cfg.OIDC.Leeway)
	}
	if cfg.OIDC.Timeout != 10*time.Second {
		t.Errorf("oidc.timeout = %s, want 10s", cfg.OIDC.Timeout)
	}
	if cfg.OIDC.MaxResponseBytes != 1048576 {
		t.Errorf("oidc.max_response_bytes = %d, want 1048576", cfg.OIDC.MaxResponseBytes)
	}

	// The fixed saml.* values and the refresh time the schedule reads.
	if cfg.SAML.MaxAge != 300*time.Second {
		t.Errorf("saml.max_age = %s, want 300s", cfg.SAML.MaxAge)
	}
	if cfg.SAML.ClockSkew != 180*time.Second {
		t.Errorf("saml.clock_skew = %s, want 180s", cfg.SAML.ClockSkew)
	}
	if cfg.SAML.MaxBodyBytes != 262144 {
		t.Errorf("saml.max_body_bytes = %d, want 262144", cfg.SAML.MaxBodyBytes)
	}
	if cfg.SAML.Timeout != 10*time.Second {
		t.Errorf("saml.timeout = %s, want 10s", cfg.SAML.Timeout)
	}
	if cfg.SAML.MetadataMaxBytes != 2097152 {
		t.Errorf("saml.metadata_max_bytes = %d, want 2097152", cfg.SAML.MetadataMaxBytes)
	}
	if cfg.SAML.SPKeyBits != 3072 {
		t.Errorf("saml.sp_key_bits = %d, want 3072", cfg.SAML.SPKeyBits)
	}
	if cfg.SAML.SPCertYears != 5 {
		t.Errorf("saml.sp_cert_years = %d, want 5", cfg.SAML.SPCertYears)
	}
	if cfg.SAML.SLOTTl != 600*time.Second {
		t.Errorf("saml.slo_ttl = %s, want 600s", cfg.SAML.SLOTTl)
	}
	if cfg.SAML.MetadataRefreshAt != "03:30" {
		t.Errorf("saml.metadata_refresh_at = %q, want 03:30", cfg.SAML.MetadataRefreshAt)
	}

	// The fixed scim.* values.
	if cfg.SCIM.RateLimit != 600 {
		t.Errorf("scim.rate_limit = %d, want 600", cfg.SCIM.RateLimit)
	}
	if cfg.SCIM.DeleteBehaviour != "deactivate" {
		t.Errorf("scim.delete_behaviour = %q, want deactivate", cfg.SCIM.DeleteBehaviour)
	}
	if cfg.SCIM.DefaultCount != 100 {
		t.Errorf("scim.default_count = %d, want 100", cfg.SCIM.DefaultCount)
	}
	if cfg.SCIM.MaxCount != 200 {
		t.Errorf("scim.max_count = %d, want 200", cfg.SCIM.MaxCount)
	}
	if cfg.SCIM.MaxBodyBytes != 1048576 {
		t.Errorf("scim.max_body_bytes = %d, want 1048576", cfg.SCIM.MaxBodyBytes)
	}
}

// burst sends count GET requests to path on host, carrying token as the
// bearer token (the apiRequest helper prepends "Bearer "), and answers the
// statuses in order.
func burst(t *testing.T, client *laraveltest.Client, host, path, token string, count int) []int {
	t.Helper()

	statuses := make([]int, 0, count)
	for range count {
		res := client.Do(apiRequest(http.MethodGet, path, host, token, nil))
		statuses = append(statuses, res.Status)
	}

	return statuses
}

// TestIdentityRateLimitersAnswerThePHPLimits proves the two named rate
// limiters the PHP boot registers (RateLimiter::for in
// UlamsIdentityServiceProvider::boot): ulams-identity counts 30 requests per
// minute per IP address on the public sign-in routes, and
// ulams-identity-admin counts 60 requests per minute per user on the admin
// routes. The clock is frozen so the framework's token bucket does not refill
// between the requests — the bucket starts full at the limit, the limit-th
// request drains it and the next is refused.
func TestIdentityRateLimitersAnswerThePHPLimits(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	client.Freeze()

	// ulams-identity: 30 per minute per IP on the public providers route.
	public := burst(t, client, tenancytest.HostA, "/api/identity/providers", "", 31)
	for i, status := range public[:30] {
		if status != http.StatusOK {
			t.Fatalf("public request %d = %d, want 200", i+1, status)
		}
	}
	if public[30] != http.StatusTooManyRequests {
		t.Fatalf("public request 31 = %d, want 429", public[30])
	}

	// The 429 carries the Retry-After header.
	refused := client.Do(apiRequest(http.MethodGet, "/api/identity/providers", tenancytest.HostA, "", nil))
	refused.AssertStatus(http.StatusTooManyRequests)
	refused.AssertHeaderPresent("Retry-After")

	// ulams-identity-admin: 60 per minute per user on the admin providers
	// route. The admin user holds the identity_provider_manage permission.
	token := setupAdminUser(t, client, a, "Alice", "alice@a.test", identity.PermissionProviderManage)
	admin := burst(t, client, tenancytest.HostA, "/api/admin/identity/providers", token, 61)
	for i, status := range admin[:60] {
		if status != http.StatusOK {
			t.Fatalf("admin request %d = %d, want 200", i+1, status)
		}
	}
	if admin[60] != http.StatusTooManyRequests {
		t.Fatalf("admin request 61 = %d, want 429", admin[60])
	}
}

// TestIdentityScheduleListsTheCommandEntries proves the schedule the PHP
// boot registers (UlamsIdentityServiceProvider::boot): the metadata refresh
// daily at ulams_identity.saml.metadata_refresh_at ('03:30') and the prune
// daily at '03:50', each listed exactly once.
func TestIdentityScheduleListsTheCommandEntries(t *testing.T) {
	client := tests.New(t)

	result := client.Command("schedule:list --json").AssertSuccessful()

	var rows []struct {
		Expression string `json:"expression"`
		Command    string `json:"command"`
	}
	if err := json.Unmarshal([]byte(result.Stdout), &rows); err != nil {
		t.Fatalf("parsing the schedule JSON: %v\n%s", err, result.Stdout)
	}

	// The PHP frequencies as five-field UTC cron expressions: daily at
	// 03:30 is "30 3 * * *" and daily at 03:50 is "50 3 * * *".
	want := map[string]string{
		"identity:refresh-metadata": "30 3 * * *",
		"identity:prune":            "50 3 * * *",
	}

	counts := map[string]int{}
	expressions := map[string]string{}
	for _, row := range rows {
		for command := range want {
			if strings.Contains(row.Command, command) {
				counts[command]++
				expressions[command] = row.Expression
			}
		}
	}

	for command, expression := range want {
		if counts[command] != 1 {
			t.Errorf("the schedule lists %s %d times, want exactly 1", command, counts[command])

			continue
		}
		if expressions[command] != expression {
			t.Errorf("%s runs with %q, want %q", command, expressions[command], expression)
		}
	}
}

// TestIdentityPruneDeletesExpiredReplaysAndOldSessions ports the
// identity:prune command (PruneIdentityCommand.php): it deletes the SAML
// replay records that can no longer matter and the identity sessions older
// than 60 days, and keeps the fresh ones.
func TestIdentityPruneDeletesExpiredReplaysAndOldSessions(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	now := date.Now(client.Context())
	oldTime := now.AddDate(0, 0, -61)
	freshTime := now.AddDate(0, 0, -59)

	err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		provider := identity.IdentityProvider{
			Slug:     "a-idp",
			Name:     "A IdP",
			Protocol: identity.ProtocolSAML,
		}
		if err := model.Create(ctx, &provider); err != nil {
			return err
		}

		email := "alice@a.test"
		user := models.User{Name: "Alice", Email: &email}
		if err := model.Create(ctx, &user); err != nil {
			return err
		}

		// An expired replay (two hours past its expiry) and a fresh one.
		expired := identity.SamlReplay{
			ProviderID: provider.ID,
			IDHash:     strings.Repeat("b", 64),
			ExpiresAt:  now.Add(-2 * time.Hour),
		}
		if err := model.Create(ctx, &expired); err != nil {
			return err
		}
		fresh := identity.SamlReplay{
			ProviderID: provider.ID,
			IDHash:     strings.Repeat("c", 64),
			ExpiresAt:  now.Add(24 * time.Hour),
		}
		if err := model.Create(ctx, &fresh); err != nil {
			return err
		}

		// An old session (61 days) and a fresh one (59 days).
		old := identity.IdentitySession{
			ProviderID: provider.ID,
			UserID:     user.ID,
			TokenID:    "old-token",
			NameID:     "alice@a.test",
			CreatedAt:  &oldTime,
		}
		if err := model.Create(ctx, &old); err != nil {
			return err
		}
		freshSession := identity.IdentitySession{
			ProviderID: provider.ID,
			UserID:     user.ID,
			TokenID:    "fresh-token",
			NameID:     "alice@a.test",
			CreatedAt:  &freshTime,
		}
		if err := model.Create(ctx, &freshSession); err != nil {
			return err
		}

		return nil
	})
	if err != nil {
		t.Fatalf("creating the rows: %v", err)
	}

	// The command's info message lands on the console's messages stream
	// (standard error), the way the framework routes Console.Info.
	client.Command("identity:prune").
		AssertSuccessful().
		AssertErrorOutputContains("Deleted 1 replay record(s) and 1 session(s).")

	// The expired replay and the old session are gone; the fresh ones stay.
	err = tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		replays, err := model.Query[identity.SamlReplay]().Get(ctx)
		if err != nil {
			return err
		}
		if len(replays) != 1 || replays[0].IDHash != strings.Repeat("c", 64) {
			t.Errorf("replays left = %d, want the fresh one only", len(replays))
		}

		sessions, err := model.Query[identity.IdentitySession]().Get(ctx)
		if err != nil {
			return err
		}
		if len(sessions) != 1 || sessions[0].TokenID != "fresh-token" {
			t.Errorf("sessions left = %d, want the fresh one only", len(sessions))
		}

		return nil
	})
	if err != nil {
		t.Fatalf("checking the pruned rows: %v", err)
	}
}
