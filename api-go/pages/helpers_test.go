package pages_test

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

	"github.com/google/uuid"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/models"
	"app/pages"
	"app/passport"
	"app/permissions"
	"app/tenancy"
)

// The helpers set up the tenants the HTTP tests send requests to: a tenant
// with a Passport key pair, a personal access client, a user holding the
// package's five permissions and a bearer token issued for it. The fixture
// helpers the service tests use (createAuthor, createPage) live in
// service_test.go in this same package.

// pageItem is one page as the API answers it: the six PageResource fields,
// no timestamps.
type pageItem struct {
	ID       int64  `json:"id"`
	Title    string `json:"title"`
	Slug     string `json:"slug"`
	AuthorID int64  `json:"author_id"`
	Content  string `json:"content"`
	Active   bool   `json:"active"`
}

// pageEnvelope decodes the compat.OK body around a single page.
type pageEnvelope struct {
	Success bool     `json:"success"`
	Message string   `json:"message"`
	Data    pageItem `json:"data"`
}

// listMeta carries the pagination meta keys the tests assert.
type listMeta struct {
	CurrentPage int `json:"current_page"`
	Total       int `json:"total"`
	PerPage     int `json:"per_page"`
}

// listEnvelope decodes the compat.Paginated body around a list of pages.
type listEnvelope struct {
	Success bool       `json:"success"`
	Data    []pageItem `json:"data"`
	Meta    listMeta   `json:"meta"`
	Message string     `json:"message"`
}

// setupTenant prepares tenant for an HTTP test: it stores a fresh Passport
// key pair on the tenant, creates the personal access client passport.Issue
// issues tokens for, drops the registry's cached entry so requests resolve
// the tenant with its new keys, creates a user holding the five page
// permissions the PHP admin role carries and returns the user with a bearer
// token issued for it, plus the tenant struct carrying the new keys — later
// helpers need it to issue more tokens for the same tenant.
func setupTenant(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, name, email string) (models.User, string, tenancy.Tenant) {
	t.Helper()

	setPassportKeys(t, client, &tenant)
	tenancy.RegistryFrom(client.Context()).Forget(tenant.APIHost)
	createPersonalAccessClient(t, client, tenant)

	user := createUser(t, client, tenant, name, email)

	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		for _, permission := range []string{
			pages.PermissionList, pages.PermissionRead, pages.PermissionCreate,
			pages.PermissionUpdate, pages.PermissionDelete,
		} {
			if err := permissions.GivePermission(ctx, &user, permission); err != nil {
				return err
			}
		}

		return nil
	}); err != nil {
		t.Fatalf("granting the permissions: %v", err)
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
// it is not nil. The test client has no host option, so the tenant tests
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

// strPtr answers a pointer to s; the users table's email column is
// nullable, so the model field is a pointer.
func strPtr(s string) *string { return &s }