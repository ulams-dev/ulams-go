package tenancy_test

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"go.laravel.com/config"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/webtest"

	"app/models"
	"app/passport"
	"app/permissions"
	"app/tenancy"
	"app/tests"
)

// The platform API's read endpoints (task 101115), proved over HTTP on the
// platform host. The platform authenticates with its own Passport key pair —
// the files storage/oauth-private.key and storage/oauth-public.key the
// EnsurePlatformApi middleware reads — so every test that reaches a handler
// writes that key pair into the application's storage directory and signs its
// bearer token with the private key.

// platformHost is the host the test client answers on by default and one the
// tenancy package lists as a platform host (tests.New sets it).
const platformHost = "example.com"

// platformKeys is an RSA key pair: the private key signs the test's bearer
// tokens, the public PEM is what the platform tenant stores and
// passport.Verify checks the signature against.
type platformKeys struct {
	private    *rsa.PrivateKey
	publicPEM  string
	privatePEM string
}

// generatePlatformKeys makes a 2048-bit RSA key pair and answers it in the
// PEM forms passport:keys writes: the public key as SPKI ("BEGIN PUBLIC KEY",
// what jwt.ParseRSAPublicKeyFromPEM parses) and the private key as PKCS8.
func generatePlatformKeys(t *testing.T) platformKeys {
	t.Helper()

	private, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generating the RSA key pair: %v", err)
	}

	publicDER, err := x509.MarshalPKIXPublicKey(&private.PublicKey)
	if err != nil {
		t.Fatalf("marshalling the public key: %v", err)
	}
	privateDER, err := x509.MarshalPKCS8PrivateKey(private)
	if err != nil {
		t.Fatalf("marshalling the private key: %v", err)
	}

	return platformKeys{
		private:    private,
		publicPEM:  string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: publicDER})),
		privatePEM: string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: privateDER})),
	}
}

// newPlatformClient builds a test client with the platform API enabled and the
// platform's Passport key pair written into the application's storage
// directory, the files EnsurePlatformApi's platform tenant reads. The keys are
// removed when the test finishes so they leak into no other test.
func newPlatformClient(t *testing.T, keys platformKeys) *laraveltest.Client {
	t.Helper()

	client := tests.New(t, laraveltest.Env(map[string]string{
		"TENANCY_PLATFORM_API": "true",
	}))

	storagePath := config.From(client.Context()).App.StoragePath()
	if err := os.MkdirAll(storagePath, 0o755); err != nil {
		t.Fatalf("creating the storage directory: %v", err)
	}

	privatePath := filepath.Join(storagePath, tenancy.PassportPrivateKeyFile)
	publicPath := filepath.Join(storagePath, tenancy.PassportPublicKeyFile)
	if err := os.WriteFile(privatePath, []byte(keys.privatePEM), 0o600); err != nil {
		t.Fatalf("writing the platform private key: %v", err)
	}
	if err := os.WriteFile(publicPath, []byte(keys.publicPEM), 0o640); err != nil {
		t.Fatalf("writing the platform public key: %v", err)
	}

	t.Cleanup(func() {
		_ = os.Remove(privatePath)
		_ = os.Remove(publicPath)
	})

	return client
}

// createPlatformTenant writes a tenant row to the platform database with the
// optional theme, accent, demo flag, steps and env overrides, the fields the
// platform API's tenant JSON carries.
func createPlatformTenant(ctx context.Context, t *testing.T, client *laraveltest.Client, slug, host string, envOverrides map[string]string, steps map[string]string) tenancy.Tenant {
	t.Helper()

	theme := "ulams"
	accent := "#000000"
	tenant := tenancy.Tenant{
		Slug:        slug,
		Name:        slug,
		Theme:       &theme,
		Accent:      &accent,
		Demo:        slug == "demo",
		APIHost:     host,
		FrontHost:   slug + ".app.localhost",
		AdminHost:   slug + ".admin.localhost",
		DBName:      "ulams_" + slug,
		DBUser:      "ulams_" + slug,
		DBPassword:  &crypt.Encrypted[string]{Value: "db-secret-" + slug},
		AppKey:      &crypt.Encrypted[string]{Value: "base64:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="},
		Bucket:      "ulams-" + slug,
		RedisPrefix: "ulams_" + slug + "_",
		Status:      tenancy.StatusActive,
	}
	if envOverrides != nil {
		tenant.EnvOverrides = &crypt.Encrypted[map[string]string]{Value: envOverrides}
	}
	if steps != nil {
		tenant.Steps = &db.JSON[map[string]string]{V: steps}
	}
	if err := model.Create(ctx, &tenant); err != nil {
		t.Fatalf("creating the %s tenant: %v", slug, err)
	}

	return tenant
}

// platformUser creates a user in the platform database and answers it with a
// bearer token signed with the platform's private key, the token the HTTP
// tests send. When withPermission is true the user holds platform_admin, the
// permission the platform routes require.
func platformUser(ctx context.Context, t *testing.T, client *laraveltest.Client, keys platformKeys, withPermission bool) (models.User, string) {
	t.Helper()

	email := "platform@test"
	user := models.User{Name: "Platform", Email: &email}
	if err := model.Create(ctx, &user); err != nil {
		t.Fatalf("creating the platform user: %v", err)
	}

	if withPermission {
		if err := permissions.GivePermission(ctx, &user, tenancy.PlatformPermission); err != nil {
			t.Fatalf("granting %s: %v", tenancy.PlatformPermission, err)
		}
	}

	clientID, err := uuid.NewV7()
	if err != nil {
		t.Fatalf("generating the client id: %v", err)
	}
	jti := uuid.Must(uuid.NewV7()).String()

	scopes := []string{"*"}
	encoded, err := json.Marshal(scopes)
	if err != nil {
		t.Fatalf("encoding the scopes: %v", err)
	}
	scopesJSON := string(encoded)

	row := passport.AccessToken{
		ID:       jti,
		UserID:   &user.ID,
		ClientID: clientID,
		Scopes:   &scopesJSON,
		Revoked:  false,
	}
	if err := model.Create(ctx, &row); err != nil {
		t.Fatalf("creating the access token row: %v", err)
	}

	token, err := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{
		"sub":    strconv.FormatInt(user.ID, 10),
		"jti":    jti,
		"aud":    clientID.String(),
		"scopes": scopes,
		"exp":    time.Now().Add(time.Hour).Unix(),
	}).SignedString(keys.private)
	if err != nil {
		t.Fatalf("signing the platform token: %v", err)
	}

	return user, token
}

// platformGet sends a GET to path as the given host, carrying token as a
// bearer token when it is not empty.
func platformGet(t *testing.T, client *laraveltest.Client, path, host, token string) *webtest.Response {
	t.Helper()

	request := httptest.NewRequest(http.MethodGet, path, nil)
	request.Host = host
	request.Header.Set("Accept", "application/json")
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}

	return client.Do(request)
}

// secretColumns are the tenant's secret columns the PHP TenantResource hides
// and the Go tenantResponse leaves out; none of them may appear in the JSON.
var secretColumns = []string{
	"db_password", "app_key", "passport_private_key", "passport_public_key",
	"storage_key", "storage_secret", "commerce_webhook_secret", "env_overrides",
}

// assertNoSecrets fails the test when any secret column appears in a tenant
// object.
func assertNoSecrets(t *testing.T, tenant map[string]any) {
	t.Helper()

	for _, secret := range secretColumns {
		if _, present := tenant[secret]; present {
			t.Errorf("the tenant JSON carries the secret column %q", secret)
		}
	}
}

// TestPlatformTenantIndexListsTenantsWithoutSecrets proves the index endpoint:
// every tenant ordered by slug under the sendResponse envelope, each shaped
// like the PHP TenantResource — the public fields, the urls, the steps object
// and the env_override_keys — and none of the secret columns.
func TestPlatformTenantIndexListsTenantsWithoutSecrets(t *testing.T) {
	keys := generatePlatformKeys(t)
	client := newPlatformClient(t, keys)

	ctx, cancel := context.WithTimeout(client.Context(), 60*time.Second)
	defer cancel()

	createPlatformTenant(ctx, t, client, "beta", "beta.localhost", nil, nil)
	createPlatformTenant(ctx, t, client, "alpha", "alpha.localhost",
		map[string]string{"FOO": "bar", "BAZ": "qux"},
		map[string]string{"env": "2026-01-02T03:04:05Z"})

	_, token := platformUser(ctx, t, client, keys, true)

	res := platformGet(t, client, "/api/platform/tenants", platformHost, token)
	res.AssertOK()

	body := res.JSON[map[string]any]()
	if body["success"] != true {
		t.Errorf("the envelope success is %v, want true", body["success"])
	}
	if body["message"] != "Tenants" {
		t.Errorf("the envelope message is %v, want %q", body["message"], "Tenants")
	}

	data, ok := body["data"].([]any)
	if !ok {
		t.Fatalf("the envelope data is %T, want an array", body["data"])
	}
	if len(data) != 2 {
		t.Fatalf("the index answers %d tenants, want 2", len(data))
	}

	// Ordered by slug: alpha before beta.
	alpha, ok := data[0].(map[string]any)
	if !ok {
		t.Fatalf("the first tenant is %T, want an object", data[0])
	}
	if alpha["slug"] != "alpha" {
		t.Errorf("the first tenant's slug is %v, want alpha", alpha["slug"])
	}
	if alpha["name"] != "alpha" {
		t.Errorf("the first tenant's name is %v, want alpha", alpha["name"])
	}
	if alpha["status"] != "active" {
		t.Errorf("the first tenant's status is %v, want active", alpha["status"])
	}
	if alpha["theme"] != "ulams" || alpha["accent"] != "#000000" {
		t.Errorf("the first tenant lost its theme/accent: %v", alpha)
	}

	urls, ok := alpha["urls"].(map[string]any)
	if !ok {
		t.Fatalf("the first tenant's urls is %T, want an object", alpha["urls"])
	}
	if urls["api"] != "http://alpha.localhost" || urls["front"] != "http://alpha.app.localhost" || urls["admin"] != "http://alpha.admin.localhost" {
		t.Errorf("the first tenant's urls are %v", urls)
	}

	// The steps object and the sorted env_override_keys.
	steps, ok := alpha["steps"].(map[string]any)
	if !ok {
		t.Fatalf("the first tenant's steps is %T, want an object", alpha["steps"])
	}
	if steps["env"] != "2026-01-02T03:04:05Z" {
		t.Errorf("the first tenant's steps are %v", steps)
	}
	envKeys, ok := alpha["env_override_keys"].([]any)
	if !ok {
		t.Fatalf("the first tenant's env_override_keys is %T, want an array", alpha["env_override_keys"])
	}
	if len(envKeys) != 2 || envKeys[0] != "BAZ" || envKeys[1] != "FOO" {
		t.Errorf("the first tenant's env_override_keys are %v, want [BAZ FOO]", envKeys)
	}
	assertNoSecrets(t, alpha)

	beta, ok := data[1].(map[string]any)
	if !ok {
		t.Fatalf("the second tenant is %T, want an object", data[1])
	}
	if beta["slug"] != "beta" {
		t.Errorf("the second tenant's slug is %v, want beta", beta["slug"])
	}
	// A tenant without overrides answers an empty env_override_keys array and
	// an empty steps object.
	if envKeys, ok := beta["env_override_keys"].([]any); !ok || len(envKeys) != 0 {
		t.Errorf("the second tenant's env_override_keys are %v, want an empty array", beta["env_override_keys"])
	}
	if steps, ok := beta["steps"].(map[string]any); !ok || len(steps) != 0 {
		t.Errorf("the second tenant's steps are %v, want an empty object", beta["steps"])
	}
	assertNoSecrets(t, beta)
}

// TestPlatformTenantShowAnswersOneTenantAnd404sAnUnknownSlug proves the show
// endpoint: one tenant under the envelope, and the 404 the PHP find() throws
// for a slug no tenant carries.
func TestPlatformTenantShowAnswersOneTenantAnd404sAnUnknownSlug(t *testing.T) {
	keys := generatePlatformKeys(t)
	client := newPlatformClient(t, keys)

	ctx, cancel := context.WithTimeout(client.Context(), 60*time.Second)
	defer cancel()

	createPlatformTenant(ctx, t, client, "alpha", "alpha.localhost", nil, nil)
	_, token := platformUser(ctx, t, client, keys, true)

	res := platformGet(t, client, "/api/platform/tenants/alpha", platformHost, token)
	res.AssertOK()

	body := res.JSON[map[string]any]()
	if body["message"] != "Tenant" {
		t.Errorf("the envelope message is %v, want %q", body["message"], "Tenant")
	}
	tenant, ok := body["data"].(map[string]any)
	if !ok {
		t.Fatalf("the envelope data is %T, want an object", body["data"])
	}
	if tenant["slug"] != "alpha" {
		t.Errorf("the tenant's slug is %v, want alpha", tenant["slug"])
	}
	assertNoSecrets(t, tenant)

	// An unknown slug answers the 404 the PHP NotFoundHttpException renders.
	missing := platformGet(t, client, "/api/platform/tenants/unknown", platformHost, token)
	missing.AssertStatus(http.StatusNotFound)
	missing.AssertExactJSON(map[string]any{
		"success": false,
		"message": "Tenant not found.",
	})
}

// TestPlatformTenantDerivedAnswersTheActiveChildren proves the derived
// endpoint: the tenant's active tenant_derivations rows mapped to the tenant,
// template, purpose, reference, requester and created_at the PHP derived
// method answers.
func TestPlatformTenantDerivedAnswersTheActiveChildren(t *testing.T) {
	keys := generatePlatformKeys(t)
	client := newPlatformClient(t, keys)

	ctx, cancel := context.WithTimeout(client.Context(), 60*time.Second)
	defer cancel()

	createPlatformTenant(ctx, t, client, "policy", "policy.localhost", nil, nil)
	if _, err := tenancy.RegisterDerivation(ctx, "dept-academy", "policy", "academy", "ref-1", strPtr("school-template"), strPtr("admin")); err != nil {
		t.Fatalf("registering the derivation: %v", err)
	}

	_, token := platformUser(ctx, t, client, keys, true)

	res := platformGet(t, client, "/api/platform/tenants/policy/derived", platformHost, token)
	res.AssertOK()

	body := res.JSON[map[string]any]()
	if body["message"] != "Derived tenants" {
		t.Errorf("the envelope message is %v, want %q", body["message"], "Derived tenants")
	}
	items, ok := body["data"].([]any)
	if !ok {
		t.Fatalf("the envelope data is %T, want an array", body["data"])
	}
	if len(items) != 1 {
		t.Fatalf("the derived endpoint answers %d items, want 1", len(items))
	}
	item, ok := items[0].(map[string]any)
	if !ok {
		t.Fatalf("the first derived item is %T, want an object", items[0])
	}
	if item["tenant"] != "dept-academy" {
		t.Errorf("the derived tenant is %v, want dept-academy", item["tenant"])
	}
	if item["template"] != "school-template" {
		t.Errorf("the derived template is %v, want school-template", item["template"])
	}
	if item["purpose"] != "academy" {
		t.Errorf("the derived purpose is %v, want academy", item["purpose"])
	}
	if item["reference"] != "ref-1" {
		t.Errorf("the derived reference is %v, want ref-1", item["reference"])
	}
	if item["requested_by"] != "admin" {
		t.Errorf("the derived requested_by is %v, want admin", item["requested_by"])
	}
	if item["created_at"] == nil {
		t.Errorf("the derived item carries no created_at")
	}

	// An unknown slug answers the 404 the PHP find() throws.
	missing := platformGet(t, client, "/api/platform/tenants/unknown/derived", platformHost, token)
	missing.AssertStatus(http.StatusNotFound)
	missing.AssertExactJSON(map[string]any{
		"success": false,
		"message": "Tenant not found.",
	})
}

// TestPlatformApiAnswers404OnATenantHost proves the platform analogue of the
// two-tenant isolation test: the same platform requests on a tenant host
// answer the EnsurePlatformApi 404 before authentication, so a tenant never
// sees the platform API.
func TestPlatformApiAnswers404OnATenantHost(t *testing.T) {
	keys := generatePlatformKeys(t)
	client := newPlatformClient(t, keys)

	ctx, cancel := context.WithTimeout(client.Context(), 60*time.Second)
	defer cancel()

	createPlatformTenant(ctx, t, client, "acme", "acme.localhost", nil, nil)
	_, token := platformUser(ctx, t, client, keys, true)

	for _, path := range []string{
		"/api/platform/tenants",
		"/api/platform/tenants/acme",
		"/api/platform/tenants/acme/derived",
	} {
		// On the tenant host the request answers the 404 even with a valid
		// platform token: EnsurePlatformApi runs before passport.Auth.
		platformGet(t, client, path, "acme.localhost", token).
			AssertStatus(http.StatusNotFound).
			AssertExactJSON(map[string]any{
				"success": false,
				"message": "Not found.",
			})
	}
}

// TestPlatformApiAnswers404WhenDisabled proves the platform routes answer the
// EnsurePlatformApi 404 even on a platform host while TENANCY_PLATFORM_API is
// unset (the default false), the PHP ulams_tenancy.platform_api off.
func TestPlatformApiAnswers404WhenDisabled(t *testing.T) {
	// No TENANCY_PLATFORM_API: the default installation leaves the platform
	// API off.
	client := tests.New(t)

	platformGet(t, client, "/api/platform/tenants", platformHost, "").
		AssertStatus(http.StatusNotFound).
		AssertExactJSON(map[string]any{
			"success": false,
			"message": "Not found.",
		})
}

// TestPlatformApiAnswers401WithoutAToken proves the passport.Auth step: a
// request on a platform host with the platform API on but no bearer token
// answers the 401 the PHP auth:api guard answers.
func TestPlatformApiAnswers401WithoutAToken(t *testing.T) {
	keys := generatePlatformKeys(t)
	client := newPlatformClient(t, keys)

	platformGet(t, client, "/api/platform/tenants", platformHost, "").
		AssertStatus(http.StatusUnauthorized)
}

// TestPlatformApiAnswers403WithoutThePermission proves the platform_admin
// authorization: an authenticated user who does not hold platform_admin gets
// the 403 the PHP application answers a denied check with.
func TestPlatformApiAnswers403WithoutThePermission(t *testing.T) {
	keys := generatePlatformKeys(t)
	client := newPlatformClient(t, keys)

	ctx, cancel := context.WithTimeout(client.Context(), 60*time.Second)
	defer cancel()

	// A user without platform_admin.
	_, token := platformUser(ctx, t, client, keys, false)

	platformGet(t, client, "/api/platform/tenants", platformHost, token).
		AssertStatus(http.StatusForbidden).
		AssertExactJSON(map[string]any{
			"error": "This action is unauthorized.",
		})
}