package passport_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/webtest"

	"app/models"
	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
)

// getMe sends a GET to the passport-protected /api/me route as the given host,
// carrying token as a bearer token when it is not empty.
func getMe(t *testing.T, client *laraveltest.Client, host, token string) *webtest.Response {
	t.Helper()

	request := httptest.NewRequest(http.MethodGet, "/api/me", nil)
	request.Host = host
	request.Header.Set("Accept", "application/json")
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}

	return client.Do(request)
}

// assertUnauthenticated fails the test unless res is the 401 the PHP auth:api
// guard answers a guest: status 401 and the body {"message":"Unauthenticated."}.
func assertUnauthenticated(t *testing.T, res *webtest.Response) {
	t.Helper()

	res.
		AssertStatus(http.StatusUnauthorized).
		AssertExactJSON(map[string]string{"message": "Unauthenticated."})
}

// TestAuthMiddleware proves the passport.Auth request guard over HTTP. A token
// signed with the tenant's key, backed by an unrevoked oauth_access_tokens row
// and naming a user of the tenant database, reaches the protected route and the
// current-user helpers return that user. A missing token, an expired token, a
// revoked token, a token signed with another key and a token of another tenant
// all get the same 401.
func TestAuthMiddleware(t *testing.T) {
	client := tests.New(t)
	a, b := tenancytest.TwoTenants(t, client)

	keyA := generateKey(t)
	keyB := generateKey(t)

	setPassportKey(t, client, &a, keyA.publicPEM)
	setPassportKey(t, client, &b, keyB.publicPEM)

	// The registry caches resolved tenants; drop the entries so the next
	// request reads the tenant rows with their new passport keys.
	registry := tenancy.RegistryFrom(client.Context())
	registry.Forget(tenancytest.HostA)
	registry.Forget(tenancytest.HostB)

	// A user of tenant a's database, the user the tokens name.
	var user models.User
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		user = models.User{
			Name:  "Alice",
			Email: strPtr("alice@a.test"),
		}

		return model.Create(ctx, &user)
	}); err != nil {
		t.Fatalf("creating the user: %v", err)
	}

	clientID, err := uuid.NewV7()
	if err != nil {
		t.Fatalf("generating the client id: %v", err)
	}
	clientAud := clientID.String()
	scopes := []string{"*"}

	const (
		validJTI   = "me-valid-token"
		revokedJTI = "me-revoked-token"
	)
	createTokenRow(t, client, a, clientID, validJTI, user.ID, scopes, false)
	createTokenRow(t, client, a, clientID, revokedJTI, user.ID, scopes, true)

	t.Run("a valid token reaches the handler", func(t *testing.T) {
		token := signToken(t, keyA, user.ID, validJTI, clientAud, scopes, time.Now().Add(time.Hour))

		getMe(t, client, tenancytest.HostA, token).
			AssertOK().
			AssertJSONPath("id", user.ID).
			AssertJSONPath("name", user.Name).
			AssertJSONPath("email", user.Email)
	})

	t.Run("a missing token gets 401", func(t *testing.T) {
		assertUnauthenticated(t, getMe(t, client, tenancytest.HostA, ""))
	})

	t.Run("an expired token gets 401", func(t *testing.T) {
		token := signToken(t, keyA, user.ID, validJTI, clientAud, scopes, time.Now().Add(-time.Hour))

		assertUnauthenticated(t, getMe(t, client, tenancytest.HostA, token))
	})

	t.Run("a revoked token gets 401", func(t *testing.T) {
		token := signToken(t, keyA, user.ID, revokedJTI, clientAud, scopes, time.Now().Add(time.Hour))

		assertUnauthenticated(t, getMe(t, client, tenancytest.HostA, token))
	})

	t.Run("a wrong-signature token gets 401", func(t *testing.T) {
		token := signToken(t, keyB, user.ID, validJTI, clientAud, scopes, time.Now().Add(time.Hour))

		assertUnauthenticated(t, getMe(t, client, tenancytest.HostA, token))
	})

	t.Run("a token of another tenant gets 401", func(t *testing.T) {
		token := signToken(t, keyA, user.ID, validJTI, clientAud, scopes, time.Now().Add(time.Hour))

		assertUnauthenticated(t, getMe(t, client, tenancytest.HostB, token))
	})
}

// strPtr answers a pointer to s; the users table's email column is
// nullable, so the model field is a pointer.
func strPtr(s string) *string { return &s }
