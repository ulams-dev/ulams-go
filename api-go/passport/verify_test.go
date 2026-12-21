package passport_test

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/passport"
	"app/tests"
	"app/tenancy"
	"app/tenancy/tenancytest"
)

// testKey is an RSA key pair: the private key signs tokens, and the PEM
// public key is what the tenant stores and Verify checks the signature
// against.
type testKey struct {
	private   *rsa.PrivateKey
	publicPEM string
}

// generateKey makes a 2048-bit RSA key pair and returns its public key as the
// PEM (SPKI, "BEGIN PUBLIC KEY") that passport:keys writes and Verify parses.
func generateKey(t *testing.T) testKey {
	t.Helper()

	private, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generating the RSA key pair: %v", err)
	}

	der, err := x509.MarshalPKIXPublicKey(&private.PublicKey)
	if err != nil {
		t.Fatalf("marshalling the public key: %v", err)
	}

	return testKey{
		private:   private,
		publicPEM: string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})),
	}
}

// setPassportKey stores publicPEM as the tenant's Passport public key, both on
// the struct tenancy.Run binds and on the tenant row, so HTTP-driven requests
// resolve the same key. The row is updated before the struct field is set:
// model.Update drops a column whose field already holds the value, so setting
// the field first would keep the key out of the UPDATE.
func setPassportKey(t *testing.T, client *laraveltest.Client, tenant *tenancy.Tenant, publicPEM string) {
	t.Helper()

	if err := model.Update(client.Context(), tenant, db.Values{"passport_public_key": publicPEM}); err != nil {
		t.Fatalf("persisting the %s tenant's public key: %v", tenant.Slug, err)
	}

	tenant.PassportPublicKey = &crypt.Encrypted[string]{Value: publicPEM}
}

// createTokenRow writes an oauth_access_tokens row to tenant's database, the
// row a token whose jti is jti is verified against.
func createTokenRow(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, clientID uuid.UUID, jti string, userID int64, scopes []string, revoked bool) {
	t.Helper()

	encoded, err := json.Marshal(scopes)
	if err != nil {
		t.Fatalf("encoding the scopes: %v", err)
	}
	scopesJSON := string(encoded)

	row := passport.AccessToken{
		ID:       jti,
		UserID:   &userID,
		ClientID: clientID,
		Scopes:   &scopesJSON,
		Revoked:  revoked,
	}

	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		return model.Create(ctx, &row)
	}); err != nil {
		t.Fatalf("creating the %s access token row: %v", jti, err)
	}
}

// signToken signs a Passport-style RS256 JWT: sub is the user id, jti the
// access token id, aud the client id, scopes the scope list and exp the
// expiry, exactly the claims laravel/passport puts in a token.
func signToken(t *testing.T, key testKey, userID int64, jti, aud string, scopes []string, expiresAt time.Time) string {
	t.Helper()

	token, err := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{
		"sub":    strconv.FormatInt(userID, 10),
		"jti":    jti,
		"aud":    aud,
		"scopes": scopes,
		"exp":    expiresAt.Unix(),
	}).SignedString(key.private)
	if err != nil {
		t.Fatalf("signing the token: %v", err)
	}

	return token
}

// verifyIn runs passport.Verify in tenant's context. It fails the test when
// Verify rejects the token, and returns the user id and scopes otherwise.
func verifyIn(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, token string) (int64, []string) {
	t.Helper()

	var (
		gotUserID int64
		gotScopes []string
	)

	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		var verifyErr error
		gotUserID, gotScopes, verifyErr = passport.Verify(ctx, token)
		return verifyErr
	}); err != nil {
		t.Fatalf("Verify: %v", err)
	}

	return gotUserID, gotScopes
}

// assertRejected runs passport.Verify in tenant's context and fails the test
// when Verify accepts the token.
func assertRejected(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, token string) {
	t.Helper()

	var verifyErr error
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		_, _, verifyErr = passport.Verify(ctx, token)
		return nil
	}); err != nil {
		t.Fatalf("tenancy.Run: %v", err)
	}
	if verifyErr == nil {
		t.Fatal("Verify accepted the token, want a rejection")
	}
}

// TestVerify proves the bearer-token verification. A token signed with the
// tenant's key, unexpired, and backed by an unrevoked oauth_access_tokens row
// is accepted and returns the user id and scopes. An expired token, a revoked
// row, a token signed with another key, a token of another tenant and a token
// whose jti has no row are all rejected.
func TestVerify(t *testing.T) {
	client := tests.New(t)
	a, b := tenancytest.TwoTenants(t, client)

	keyA := generateKey(t)
	keyB := generateKey(t)

	setPassportKey(t, client, &a, keyA.publicPEM)
	setPassportKey(t, client, &b, keyB.publicPEM)

	clientID, err := uuid.NewV7()
	if err != nil {
		t.Fatalf("generating the client id: %v", err)
	}
	clientAud := clientID.String()

	const userID = int64(42)
	scopes := []string{"*"}

	const (
		validJTI   = "valid-token-id"
		revokedJTI = "revoked-token-id"
		missingJTI = "missing-token-id"
	)
	createTokenRow(t, client, a, clientID, validJTI, userID, scopes, false)
	createTokenRow(t, client, a, clientID, revokedJTI, userID, scopes, true)

	t.Run("accepts a valid token", func(t *testing.T) {
		token := signToken(t, keyA, userID, validJTI, clientAud, scopes, time.Now().Add(time.Hour))

		gotUserID, gotScopes := verifyIn(t, client, a, token)
		if gotUserID != userID {
			t.Errorf("user id = %d, want %d", gotUserID, userID)
		}
		if !slices.Equal(gotScopes, scopes) {
			t.Errorf("scopes = %v, want %v", gotScopes, scopes)
		}
	})

	t.Run("rejects an expired token", func(t *testing.T) {
		token := signToken(t, keyA, userID, validJTI, clientAud, scopes, time.Now().Add(-time.Hour))
		assertRejected(t, client, a, token)
	})

	t.Run("rejects a revoked token", func(t *testing.T) {
		token := signToken(t, keyA, userID, revokedJTI, clientAud, scopes, time.Now().Add(time.Hour))
		assertRejected(t, client, a, token)
	})

	t.Run("rejects a token signed with another key", func(t *testing.T) {
		token := signToken(t, keyB, userID, validJTI, clientAud, scopes, time.Now().Add(time.Hour))
		assertRejected(t, client, a, token)
	})

	t.Run("rejects a token of another tenant", func(t *testing.T) {
		token := signToken(t, keyA, userID, validJTI, clientAud, scopes, time.Now().Add(time.Hour))
		assertRejected(t, client, b, token)
	})

	t.Run("rejects a token whose jti has no row", func(t *testing.T) {
		token := signToken(t, keyA, userID, missingJTI, clientAud, scopes, time.Now().Add(time.Hour))
		assertRejected(t, client, a, token)
	})
}