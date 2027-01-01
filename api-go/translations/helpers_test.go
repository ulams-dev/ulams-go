package translations_test

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/models"
	"app/passport"
	"app/permissions"
	"app/tenancy"
	"app/translations"
)

// lineEnvelope decodes the compat.OK body around a single language line.
type lineEnvelope struct {
	Success bool                      `json:"success"`
	Message string                    `json:"message"`
	Data    translations.LanguageLine `json:"data"`
}

// setupTenant prepares tenant for an HTTP test: it stores a fresh Passport
// key pair on the tenant, creates the personal access client passport.Issue
// issues tokens for, drops the registry's cached entry so requests resolve
// the tenant with its new keys, creates a user holding the given permissions
// and returns the user with a bearer token issued for it, plus the tenant
// struct carrying the new keys — later helpers need it to issue more tokens
// for the same tenant.
func setupTenant(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, name, email string, perms ...string) (models.User, string, tenancy.Tenant) {
	t.Helper()

	setPassportKeys(t, client, &tenant)
	tenancy.RegistryFrom(client.Context()).Forget(tenant.APIHost)
	createPersonalAccessClient(t, client, tenant)

	user := createUser(t, client, tenant, name, email)

	for _, permission := range perms {
		if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
			return permissions.GivePermission(ctx, &user, permission)
		}); err != nil {
			t.Fatalf("granting the permission %s: %v", permission, err)
		}
	}

	return user, issueToken(t, client, tenant, &user), tenant
}

// newToken creates a user of tenant and returns a bearer token issued for
// it, without granting any permission.
func newToken(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, name, email string) string {
	t.Helper()

	user := createUser(t, client, tenant, name, email)

	return issueToken(t, client, tenant, &user)
}

// setPassportKeys stores a fresh RSA key pair on tenant: the private key PEM
// signs the tokens passport.Issue issues and the public key PEM is what
// passport.Verify checks them against. Both the tenant row and the struct
// are updated, the row first: model.Update drops a column whose field
// already holds the value.
func setPassportKeys(t *testing.T, client *laraveltest.Client, tenant *tenancy.Tenant) {
	t.Helper()

	private, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generating the RSA key pair: %v", err)
	}

	privatePEM := string(pem.EncodeToMemory(&pem.Block{
		Type:  "RSA PRIVATE KEY",
		Bytes: x509.MarshalPKCS1PrivateKey(private),
	}))

	der, err := x509.MarshalPKIXPublicKey(&private.PublicKey)
	if err != nil {
		t.Fatalf("marshalling the public key: %v", err)
	}
	publicPEM := string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))

	if err := model.Update(client.Context(), tenant, db.Values{
		"passport_private_key": privatePEM,
		"passport_public_key":  publicPEM,
	}); err != nil {
		t.Fatalf("persisting the %s tenant's passport keys: %v", tenant.Slug, err)
	}

	tenant.PassportPrivateKey = &crypt.Encrypted[string]{Value: privatePEM}
	tenant.PassportPublicKey = &crypt.Encrypted[string]{Value: publicPEM}
}

// createPersonalAccessClient writes the oauth_clients row
// `php artisan passport:client --personal` creates for the tenant: the
// client passport.Issue issues tokens for.
func createPersonalAccessClient(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant) {
	t.Helper()

	clientID, err := uuid.NewV7()
	if err != nil {
		t.Fatalf("generating the client id: %v", err)
	}

	provider := "users"
	secret := "$2y$10$c2VjcmV0c2VjcmV0c2VjcmV0c2VjcmV0c2VjcmV0c2VjcmV0"
	row := passport.Client{
		ID:           clientID,
		Name:         tenant.Name + " Personal Access Client",
		Secret:       &secret,
		Provider:     &provider,
		RedirectURIs: "[]",
		GrantTypes:   `["personal_access","refresh_token"]`,
	}

	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		return model.Create(ctx, &row)
	}); err != nil {
		t.Fatalf("creating the %s personal access client: %v", tenant.Slug, err)
	}
}

// createUser creates a user in tenant's database and returns it.
func createUser(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, name, email string) models.User {
	t.Helper()

	var user models.User
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		user = models.User{Name: name, Email: &email}

		return model.Create(ctx, &user)
	}); err != nil {
		t.Fatalf("creating the user: %v", err)
	}

	return user
}

// issueToken issues a personal access token for user in tenant's context.
func issueToken(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, user *models.User) string {
	t.Helper()

	var issued passport.IssuedToken
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		var err error
		issued, err = passport.Issue(ctx, user, "test", []string{"*"})

		return err
	}); err != nil {
		t.Fatalf("issuing the token: %v", err)
	}

	return issued.Token
}

// apiRequest builds a request to path on the given host, carrying token as
// a bearer token when it is not empty and body as a JSON request body when
// it is not nil. The test client has no host option, so the isolation tests
// send requests this way and hand them to client.Do.
func apiRequest(method, path, host, token string, body any) *http.Request {
	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			panic(err)
		}

		reader = strings.NewReader(string(encoded))
	}

	request := httptest.NewRequest(method, path, reader)
	request.Host = host
	request.Header.Set("Accept", "application/json")
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}

	return request
}

// createStoredLine stores a language line on tenant with an explicit
// created_at, so the ordering tests can control the timestamps, and returns
// the stored row. model.Create keeps a timestamp the field already holds, so
// the given times survive.
func createStoredLine(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, group, key string, text map[string]string, public bool, createdAt time.Time) translations.LanguageLine {
	t.Helper()

	var line translations.LanguageLine
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		line = translations.LanguageLine{
			Group:     group,
			Key:       key,
			Text:      db.NewJSON(text),
			Public:    public,
			CreatedAt: createdAt,
			UpdatedAt: createdAt,
		}

		return model.Create(ctx, &line)
	}); err != nil {
		t.Fatalf("creating the language line %s.%s: %v", group, key, err)
	}

	return line
}
