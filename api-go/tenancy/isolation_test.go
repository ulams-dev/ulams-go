package tenancy_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/models"
	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
)

// This file ports the tenancy-level subset of the PHP integration test
// api/packages/tenancy/tests/Integration/TenantIsolationTest.php: the
// properties the Go stack supports today, proved against two real tenant
// databases tenancytest.TwoTenants provisions. The PHP test's per-feature
// coverage (tokens, learner insights, identity providers, SAML, SCIM, social
// login, LTI keys, layout topics, LiaScript, interactive packages,
// course-builder sessions, course-as-code endpoints) belongs to packages
// that are not ported yet; the deferred list is recorded in
// port/packages/tenancy/deviations.md.
//
// Every test carries a timeout: the isolation tests provision real databases.

// isolationTimeout bounds the database provisioning and the queries of one
// isolation test.
const isolationTimeout = 120 * time.Second

// TestTenantsAreServedOnTheirOwnHosts ports the PHP
// testTenantsAreServedOnTheirOwnHosts: the registry resolves each tenant's
// host to that tenant, and a host no tenant owns answers the 404 the PHP
// RejectUnknownHost middleware answers.
func TestTenantsAreServedOnTheirOwnHosts(t *testing.T) {
	client := tests.New(t, whoamiOption{})
	ctx, cancel := context.WithTimeout(client.Context(), isolationTimeout)
	defer cancel()

	a, b := tenancytest.TwoTenants(t, client)

	// The registry resolves each host from the platform database; read both
	// rows back through the timeout-bound context to prove the databases are
	// reachable and the hosts resolve.
	registry := tenancy.RegistryFrom(ctx)
	resolvedA, foundA, err := registry.Lookup(ctx, tenancytest.HostA)
	if err != nil {
		t.Fatalf("looking up tenant a's host: %v", err)
	}
	if !foundA || resolvedA.Slug != a.Slug {
		t.Fatalf("tenant a's host resolved to %v (%v), want %q", resolvedA.Slug, foundA, a.Slug)
	}
	resolvedB, foundB, err := registry.Lookup(ctx, tenancytest.HostB)
	if err != nil {
		t.Fatalf("looking up tenant b's host: %v", err)
	}
	if !foundB || resolvedB.Slug != b.Slug {
		t.Fatalf("tenant b's host resolved to %v (%v), want %q", resolvedB.Slug, foundB, b.Slug)
	}

	// Each host resolves to its own tenant: the identity the middleware
	// reports is the tenant's own row's slug.
	get(t, client, tenancytest.HostA, "/api/whoami").
		AssertOK().
		AssertJSON(map[string]any{"tenant": a.Slug})
	get(t, client, tenancytest.HostB, "/api/whoami").
		AssertOK().
		AssertJSON(map[string]any{"tenant": b.Slug})

	// An unknown host 404s with the PHP body, the RejectUnknownHost parity.
	get(t, client, "isoprobenope.localhost", "/api/whoami").
		AssertStatus(http.StatusNotFound).
		AssertJSON(map[string]any{"success": false, "message": "Unknown host."})
}

// TestTenantDataIsInvisibleAcrossTenants ports the PHP
// testDataAndTokensDoNotCrossTenants data half: a row written on tenant a's
// database is invisible to tenant b — the per-tenant pools keep the data
// apart, the way the PHP application's per-tenant databases do. The token
// half of the PHP test (every tenant signs with its own Passport keys) needs
// the auth package, which is not ported yet.
func TestTenantDataIsInvisibleAcrossTenants(t *testing.T) {
	client := tests.New(t)
	ctx, cancel := context.WithTimeout(client.Context(), isolationTimeout)
	defer cancel()

	a, b := tenancytest.TwoTenants(t, client)

	// A user created on tenant a's database.
	email := "alice@a.test"
	user := models.User{Name: "Alice", Email: &email, Password: "secret"}
	if err := tenancy.Run(ctx, a, func(ctx context.Context) error {
		return model.Create(ctx, &user)
	}); err != nil {
		t.Fatalf("creating the user on tenant a: %v", err)
	}

	// Tenant a reads it back...
	var countA int64
	if err := tenancy.Run(ctx, a, func(ctx context.Context) error {
		users, err := model.Query[models.User]().WhereEq("email", email).Get(ctx)
		countA = int64(len(users))

		return err
	}); err != nil {
		t.Fatalf("querying tenant a: %v", err)
	}
	if countA != 1 {
		t.Errorf("tenant a sees %d users with the email, want 1", countA)
	}

	// ...and tenant b does not: its own database holds no such row.
	var countB int64
	if err := tenancy.Run(ctx, b, func(ctx context.Context) error {
		users, err := model.Query[models.User]().WhereEq("email", email).Get(ctx)
		countB = int64(len(users))

		return err
	}); err != nil {
		t.Fatalf("querying tenant b: %v", err)
	}
	if countB != 0 {
		t.Errorf("tenant b sees %d users with the email, want 0", countB)
	}
}

// TestTheTenantIdentityComesFromItsOwnRow ports the PHP identity assertions:
// the tenant a host serves is the tenant whose row carries that host, and its
// status is read from its own row — a tenant whose row goes inactive stops
// answering on its host while the other tenant keeps serving.
func TestTheTenantIdentityComesFromItsOwnRow(t *testing.T) {
	client := tests.New(t, whoamiOption{})
	ctx, cancel := context.WithTimeout(client.Context(), isolationTimeout)
	defer cancel()

	a, b := tenancytest.TwoTenants(t, client)

	// Both hosts serve their own tenant while both rows are active.
	get(t, client, tenancytest.HostA, "/api/whoami").AssertOK()
	get(t, client, tenancytest.HostB, "/api/whoami").AssertOK()

	// Tenant a's row goes inactive; the registry cache must not hide it.
	if _, err := db.Exec(ctx, "update tenants set status = ? where id = ?", tenancy.StatusFailed, a.ID); err != nil {
		t.Fatalf("failing tenant a: %v", err)
	}
	tenancy.RegistryFrom(ctx).Forget(tenancytest.HostA)

	// Tenant a's host now 404s — its own row's status decides — while
	// tenant b keeps serving on its own row.
	get(t, client, tenancytest.HostA, "/api/whoami").
		AssertStatus(http.StatusNotFound).
		AssertJSON(map[string]any{"success": false, "message": "Unknown host."})
	get(t, client, tenancytest.HostB, "/api/whoami").
		AssertOK().
		AssertJSON(map[string]any{"tenant": b.Slug})
}

// TestThePlatformApiSeesAllTenantsButAnswersOnlyOnPlatformHosts ports the PHP
// platform assertions: the platform API lists every tenant from the platform
// database, and it answers only on platform hosts — a tenant host does not
// even reveal that the routes are there (the EnsurePlatformApi 404).
func TestThePlatformApiSeesAllTenantsButAnswersOnlyOnPlatformHosts(t *testing.T) {
	keys := generatePlatformKeys(t)
	client := newPlatformClient(t, keys)
	ctx, cancel := context.WithTimeout(client.Context(), isolationTimeout)
	defer cancel()

	tenancytest.TwoTenants(t, client)

	_, token := platformUser(ctx, t, client, keys, true)

	// On a platform host the API answers and sees both tenants.
	onPlatform := platformGet(t, client, "/api/platform/tenants", platformHost, token)
	onPlatform.AssertOK()

	body := onPlatform.JSON[map[string]any]()
	data, ok := body["data"].([]any)
	if !ok {
		t.Fatalf("the envelope data is %T, want an array", body["data"])
	}
	if len(data) != 2 {
		t.Fatalf("the platform index answers %d tenants, want the 2 provisioned", len(data))
	}
	// Ordered by slug: a before b.
	first, _ := data[0].(map[string]any)
	second, _ := data[1].(map[string]any)
	if first["slug"] != "a" || second["slug"] != "b" {
		t.Errorf("the platform index lists %v and %v, want a and b", first["slug"], second["slug"])
	}

	// On a tenant host the platform API does not exist: the same request
	// 404s before authentication, the PHP EnsurePlatformApi parity.
	onTenant := platformGet(t, client, "/api/platform/tenants", tenancytest.HostA, token)
	onTenant.AssertStatus(http.StatusNotFound)
	onTenant.AssertJSON(map[string]any{"success": false, "message": "Not found."})
}

// TestProvisioningWritesStayOnTheTenantRow ports the PHP provisioning
// assertions: the writes provisioning makes — the env overrides, the storage
// credentials and the Passport keys — land on the tenant's own row and never
// leak into another tenant's context.
func TestProvisioningWritesStayOnTheTenantRow(t *testing.T) {
	client := tests.New(t)
	ctx, cancel := context.WithTimeout(client.Context(), isolationTimeout)
	defer cancel()

	a, b := tenancytest.TwoTenants(t, client)

	// The provisioning writes for tenant a: env overrides, the storage key
	// pair and the Passport key pair.
	if err := model.Update(ctx, &a, db.Values{
		"env_overrides":        map[string]string{"AI_DRIVER": "fake"},
		"storage_key":          "a-storage-key",
		"storage_secret":       "a-storage-secret",
		"passport_private_key": "a-private-key",
		"passport_public_key":  "a-public-key",
	}); err != nil {
		t.Fatalf("writing the provisioning values for tenant a: %v", err)
	}

	// Tenant a's row carries them, decrypted on load.
	reloadedA, err := model.Find[tenancy.Tenant](ctx, a.ID)
	if err != nil {
		t.Fatalf("reloading tenant a: %v", err)
	}
	if reloadedA.EnvOverrides == nil || reloadedA.EnvOverrides.Value["AI_DRIVER"] != "fake" {
		t.Errorf("tenant a's env overrides are %v, want {AI_DRIVER: fake}", reloadedA.EnvOverrides)
	}
	if reloadedA.StorageKey == nil || reloadedA.StorageKey.Value != "a-storage-key" {
		t.Errorf("tenant a's storage key is %v, want a-storage-key", reloadedA.StorageKey)
	}
	credentials := reloadedA.StorageCredentials()
	if credentials == nil || credentials.AccessKey != "a-storage-key" || credentials.Secret() != "a-storage-secret" {
		t.Errorf("tenant a's storage credentials are %v, want its own key pair", credentials)
	}
	if reloadedA.PassportPrivateKey == nil || reloadedA.PassportPrivateKey.Value != "a-private-key" {
		t.Errorf("tenant a's passport private key is %v, want a-private-key", reloadedA.PassportPrivateKey)
	}

	// Tenant b's row holds none of them: the writes stayed on a's row.
	reloadedB, err := model.Find[tenancy.Tenant](ctx, b.ID)
	if err != nil {
		t.Fatalf("reloading tenant b: %v", err)
	}
	if reloadedB.EnvOverrides != nil {
		t.Errorf("tenant b's env overrides are %v, want none", reloadedB.EnvOverrides)
	}
	if reloadedB.StorageKey != nil || reloadedB.StorageSecret != nil {
		t.Errorf("tenant b holds storage credentials %v/%v, want none", reloadedB.StorageKey, reloadedB.StorageSecret)
	}
	if reloadedB.PassportPrivateKey != nil || reloadedB.PassportPublicKey != nil {
		t.Errorf("tenant b holds passport keys, want none")
	}
	if reloadedB.StorageCredentials() != nil {
		t.Errorf("tenant b's storage credentials are %v, want nil", reloadedB.StorageCredentials())
	}

	// And the resolution of b's host carries no trace of a's writes: the
	// tenant b's host resolves to holds no storage credentials.
	registry := tenancy.RegistryFrom(ctx)
	resolvedB, found, err := registry.Lookup(ctx, tenancytest.HostB)
	if err != nil {
		t.Fatalf("looking up tenant b's host: %v", err)
	}
	if !found {
		t.Fatal("tenant b's host resolved to no tenant")
	}
	if resolvedB.StorageCredentials() != nil {
		t.Errorf("the tenant resolved on tenant b's host carries storage credentials %v, want none", resolvedB.StorageCredentials())
	}
}