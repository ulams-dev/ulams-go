package tenancy_test

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/routing"
	"go.laravel.com/web"
	"go.laravel.com/webtest"

	"app/tenancy"
	"app/tests"
)

// get sends a GET request to path as the given host.
func get(t *testing.T, client *laraveltest.Client, host, path string) *webtest.Response {
	t.Helper()

	request := httptest.NewRequest(http.MethodGet, path, nil)
	request.Host = host
	request.Header.Set("Accept", "application/json")

	return client.Do(request)
}

// createTenant writes a tenant row to the platform database, with its secret
// columns encrypted by the application key.
func createTenant(t *testing.T, client *laraveltest.Client, slug, apiHost, status string) tenancy.Tenant {
	t.Helper()

	tenant := tenancy.Tenant{
		Slug:        slug,
		Name:        slug,
		APIHost:     apiHost,
		FrontHost:   slug + ".app.localhost",
		AdminHost:   slug + ".admin.localhost",
		DBName:      "ulams_" + slug,
		DBUser:      "ulams_" + slug,
		DBPassword:  &crypt.Encrypted[string]{Value: "db-secret-" + slug},
		AppKey:      &crypt.Encrypted[string]{Value: "base64:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="},
		Bucket:      "ulams-" + slug,
		RedisPrefix: "ulams_" + slug + "_",
		Status:      status,
	}
	if err := model.Create(client.Context(), &tenant); err != nil {
		t.Fatalf("creating the %s tenant: %v", slug, err)
	}

	return tenant
}

// whoamiOption adds an API route that reports the tenant the Identify
// middleware resolved, so tests read tenancy.From through the real pipeline.
type whoamiOption struct{}

func (whoamiOption) Install(_ testing.TB, options *laravel.Options) {
	api := options.Routes.API
	options.Routes.API = func(route *routing.Router, cfg *config.Config) {
		api(route, cfg)
		route.Get("/whoami", func(r *web.Request) *web.Response {
			tenant, _ := tenancy.From(r)

			return web.JSON(map[string]any{"tenant": tenant.Slug})
		})
	}
}

func TestAKnownTenantHostPasses(t *testing.T) {
	client := tests.New(t)
	createTenant(t, client, "acme", "acme.localhost", tenancy.StatusActive)

	get(t, client, "acme.localhost", "/api/version").AssertOK()
}

func TestATenantsOtherHostsResolveToTheTenant(t *testing.T) {
	client := tests.New(t, whoamiOption{})
	createTenant(t, client, "acme", "acme.localhost", tenancy.StatusActive)

	get(t, client, "acme.app.localhost", "/api/whoami").
		AssertOK().
		AssertJSON(map[string]any{"tenant": "acme"})
}

func TestAnUnknownHostGets404(t *testing.T) {
	client := tests.New(t)

	get(t, client, "nope.localhost", "/api/version").
		AssertStatus(http.StatusNotFound).
		AssertJSON(map[string]any{"success": false, "message": "Unknown host."})
}

func TestAnInactiveTenantGets404(t *testing.T) {
	client := tests.New(t)
	createTenant(t, client, "acme", "acme.localhost", tenancy.StatusProvisioning)

	get(t, client, "acme.localhost", "/api/version").
		AssertStatus(http.StatusNotFound).
		AssertJSON(map[string]any{"success": false, "message": "Unknown host."})
}

func TestAPlatformHostPassesWithoutATenant(t *testing.T) {
	client := tests.New(t, whoamiOption{})

	get(t, client, "localhost", "/api/whoami").
		AssertOK().
		AssertJSON(map[string]any{"tenant": ""})
}

func TestTheForwardedHostDecides(t *testing.T) {
	client := tests.New(t)
	createTenant(t, client, "acme", "acme.localhost", tenancy.StatusActive)

	request := httptest.NewRequest(http.MethodGet, "/api/version", nil)
	request.Host = "caddy"
	request.Header.Set("X-Forwarded-Host", "acme.localhost")
	client.Do(request).AssertOK()

	request = httptest.NewRequest(http.MethodGet, "/api/version", nil)
	request.Host = "caddy"
	request.Header.Set("Accept", "application/json")
	request.Header.Set("X-Forwarded-Host", "nope.localhost")
	client.Do(request).AssertStatus(http.StatusNotFound)
}

func TestFromReturnsTheResolvedTenant(t *testing.T) {
	client := tests.New(t, whoamiOption{})
	createTenant(t, client, "acme", "acme.localhost", tenancy.StatusActive)

	get(t, client, "acme.localhost", "/api/whoami").
		AssertOK().
		AssertJSON(map[string]any{"tenant": "acme"})
}

func TestTheRegistryCachesAndForgets(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	tenant := createTenant(t, client, "acme", "acme.localhost", tenancy.StatusActive)
	registry := tenancy.RegistryFrom(ctx)

	cached, found, err := registry.Lookup(ctx, "acme.localhost")
	if err != nil {
		t.Fatal(err)
	}
	if !found || cached.Slug != "acme" {
		t.Fatalf("the first lookup found %v (%q), want the acme tenant", found, cached.Slug)
	}

	// The cache answers from memory: rename the tenant and look again.
	if _, err := db.Exec(ctx, "update tenants set slug = ? where id = ?", "renamed", tenant.ID); err != nil {
		t.Fatal(err)
	}

	stale, found, err := registry.Lookup(ctx, "acme.localhost")
	if err != nil {
		t.Fatal(err)
	}
	if !found || stale.Slug != "acme" {
		t.Errorf("the cached lookup returned %q (%v), want the tenant as it was when cached", stale.Slug, found)
	}

	registry.Forget("acme.localhost")

	fresh, found, err := registry.Lookup(ctx, "acme.localhost")
	if err != nil {
		t.Fatal(err)
	}
	if !found || fresh.Slug != "renamed" {
		t.Errorf("the lookup after Forget returned %q (%v), want the renamed tenant", fresh.Slug, found)
	}
}

func TestAnUnknownHostIsNotCached(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	registry := tenancy.RegistryFrom(ctx)

	if _, found, err := registry.Lookup(ctx, "later.localhost"); err != nil {
		t.Fatal(err)
	} else if found {
		t.Fatal("later.localhost is unknown, but the registry found a tenant")
	}

	createTenant(t, client, "later", "later.localhost", tenancy.StatusActive)

	tenant, found, err := registry.Lookup(ctx, "later.localhost")
	if err != nil {
		t.Fatal(err)
	}
	if !found || tenant.Slug != "later" {
		t.Errorf("the lookup after provisioning found %v (%q), want the later tenant", found, tenant.Slug)
	}
}

// fixedKey is a fixed APP_KEY for the encryption compatibility tests: the
// base64 of the bytes 0 through 31.
const fixedKey = "base64:AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8="

// phpEncrypt produces a payload the way PHP's encrypt() does: AES-256-CBC
// over PKCS#7-padded plaintext under a fixed IV, base64-encoded JSON with
// iv, value, mac and an empty tag, and an HMAC-SHA256 mac in hex over the
// two base64 strings.
func phpEncrypt(t *testing.T, plaintext string) string {
	t.Helper()

	key, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(fixedKey, "base64:"))
	if err != nil {
		t.Fatal(err)
	}

	iv := make([]byte, aes.BlockSize)
	for i := range iv {
		iv[i] = byte(i)
	}

	pad := aes.BlockSize - len(plaintext)%aes.BlockSize
	padded := append([]byte(plaintext), bytes.Repeat([]byte{byte(pad)}, pad)...)

	block, err := aes.NewCipher(key)
	if err != nil {
		t.Fatal(err)
	}
	ciphertext := make([]byte, len(padded))
	cipher.NewCBCEncrypter(block, iv).CryptBlocks(ciphertext, padded)

	ivB64 := base64.StdEncoding.EncodeToString(iv)
	valueB64 := base64.StdEncoding.EncodeToString(ciphertext)

	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(ivB64))
	mac.Write([]byte(valueB64))

	payload := fmt.Sprintf(`{"iv":"%s","value":"%s","mac":"%s","tag":""}`,
		ivB64, valueB64, hex.EncodeToString(mac.Sum(nil)))

	return base64.StdEncoding.EncodeToString([]byte(payload))
}

// tamper flips a character inside a payload's encrypted value.
func tamper(t *testing.T, payload string) string {
	t.Helper()

	raw, err := base64.StdEncoding.DecodeString(payload)
	if err != nil {
		t.Fatal(err)
	}

	text := string(raw)
	index := strings.Index(text, `"value":"`) + len(`"value":"`)
	flipped := []byte(text)
	if flipped[index] == 'A' {
		flipped[index] = 'B'
	} else {
		flipped[index] = 'A'
	}

	return base64.StdEncoding.EncodeToString(flipped)
}

func TestTheAppDecryptsPayloadsInThePHPEncrypterFormat(t *testing.T) {
	client := tests.New(t, laraveltest.Env(map[string]string{"APP_KEY": fixedKey}))
	ctx := client.Context()

	payload := phpEncrypt(t, "ulams-db-secret")

	got, err := crypt.DecryptString(ctx, payload)
	if err != nil {
		t.Fatalf("decrypting the PHP payload: %v", err)
	}
	if got != "ulams-db-secret" {
		t.Errorf("decrypted %q, want %q", got, "ulams-db-secret")
	}

	if _, err := crypt.DecryptString(ctx, tamper(t, payload)); !errors.Is(err, crypt.ErrInvalidMAC) {
		t.Errorf("the tampered payload returned %v, want %v", err, crypt.ErrInvalidMAC)
	}
}

func TestTenantSecretsAreEncryptedAtRest(t *testing.T) {
	client := tests.New(t, laraveltest.Env(map[string]string{"APP_KEY": fixedKey}))
	ctx := client.Context()

	tenant := createTenant(t, client, "acme", "acme.localhost", tenancy.StatusActive)

	raw, err := db.SelectOne[string](ctx, "select db_password from tenants where id = ?", tenant.ID)
	if err != nil {
		t.Fatal(err)
	}
	if raw == "db-secret-acme" {
		t.Error("the db_password column holds the plain value, want ciphertext")
	}

	found, err := model.Find[tenancy.Tenant](ctx, tenant.ID)
	if err != nil {
		t.Fatal(err)
	}
	if found.DBPassword == nil || found.DBPassword.Value != "db-secret-acme" {
		t.Errorf("the loaded tenant holds %v, want the decrypted db password", found.DBPassword)
	}
}