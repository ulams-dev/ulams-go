package identity_test

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/golang-jwt/jwt/v5"

	"app/identity"
	"app/tests"

	"go.laravel.com/db"
	"uuid"
)

// fakeTransport is an http.RoundTripper that answers canned responses for
// specific URLs. It counts the requests it serves so tests can prove the
// discovery cache works.
type fakeTransport struct {
	responses map[string]string
	requests  int
}

func (t *fakeTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	t.requests++

	body, ok := t.responses[req.URL.String()]
	if !ok {
		return &http.Response{
			StatusCode: http.StatusNotFound,
			Body:       io.NopCloser(strings.NewReader(`{}`)),
		}, nil
	}

	return &http.Response{
		StatusCode: http.StatusOK,
		Body:       io.NopCloser(strings.NewReader(body)),
		Header:     http.Header{"Content-Type": []string{"application/json"}},
	}, nil
}

// setupOidcTest prepares a test context with a fake HTTP client and returns
// the context, the provider and the fake transport. The provider carries the
// given issuer and client id.
func setupOidcTest(t *testing.T, issuer, clientId string, responses map[string]string) (context.Context, *identity.IdentityProvider, *fakeTransport) {
	t.Helper()

	client := tests.New(t)
	ctx := client.Context()

	transport := &fakeTransport{responses: responses}
	identity.SetHttpClientFactory(func(ctx context.Context) *http.Client {
		return &http.Client{Transport: transport}
	})
	t.Cleanup(func() { identity.SetHttpClientFactory(nil) })

	provider := &identity.IdentityProvider{
		OIDC: &db.JSON[map[string]any]{V: map[string]any{
			"issuer":    issuer,
			"client_id": clientId,
		}},
	}
	// Set a non-zero ID so cache keys are distinct per test.
	provider.ID = mustUUID(t)

	return ctx, provider, transport
}

// mustUUID generates a random UUID for testing.
func mustUUID(t *testing.T) uuid.UUID {
	t.Helper()

	return uuid.New()
}

// discoveryDocument builds a minimal discovery document JSON.
func discoveryDocument(issuer, authEndpoint, tokenEndpoint, jwksUri string) string {
	doc := map[string]any{
		"issuer":                 issuer,
		"authorization_endpoint": authEndpoint,
		"token_endpoint":         tokenEndpoint,
		"jwks_uri":               jwksUri,
	}
	encoded, _ := json.Marshal(doc)

	return string(encoded)
}

// jwksDocument builds a minimal JWKS document with one RSA key.
func jwksDocument(kid string, n, e string) string {
	doc := map[string]any{
		"keys": []map[string]any{
			{
				"kty": "RSA",
				"alg": "RS256",
				"use": "sig",
				"kid": kid,
				"n":   n,
				"e":   e,
			},
		},
	}
	encoded, _ := json.Marshal(doc)

	return string(encoded)
}

// TestDiscoverCachesTheDocument proves the discovery document is cached: the
// first call fetches it, the second call reads it from the cache.
func TestDiscoverCachesTheDocument(t *testing.T) {
	issuer := "https://cached.example.com"
	responses := map[string]string{
		issuer + "/.well-known/openid-configuration": discoveryDocument(
			issuer,
			"https://cached.example.com/auth",
			"https://cached.example.com/token",
			"https://cached.example.com/jwks",
		),
	}

	ctx, provider, transport := setupOidcTest(t, issuer, "test-client", responses)

	// First call: fetches the document.
	doc, err := identity.Discover(ctx, provider, false)
	if err != nil {
		t.Fatalf("first discover: %v", err)
	}
	if doc.Issuer != issuer {
		t.Errorf("issuer = %q, want %q", doc.Issuer, issuer)
	}
	if transport.requests != 1 {
		t.Errorf("first discover made %d requests, want 1", transport.requests)
	}

	// Second call: reads from the cache.
	doc2, err := identity.Discover(ctx, provider, false)
	if err != nil {
		t.Fatalf("second discover: %v", err)
	}
	if doc2.Issuer != issuer {
		t.Errorf("issuer = %q, want %q", doc2.Issuer, issuer)
	}
	if transport.requests != 1 {
		t.Errorf("second discover made %d total requests, want 1 (cached)", transport.requests)
	}

	// Refresh: fetches again.
	_, err = identity.Discover(ctx, provider, true)
	if err != nil {
		t.Fatalf("refresh discover: %v", err)
	}
	if transport.requests != 2 {
		t.Errorf("refresh discover made %d total requests, want 2", transport.requests)
	}
}

// TestValidateIdTokenRejectsNoneAlgorithm proves the algorithm allow-list
// refuses the none algorithm.
func TestValidateIdTokenRejectsNoneAlgorithm(t *testing.T) {
	issuer := "https://none.example.com"
	responses := map[string]string{
		issuer + "/.well-known/openid-configuration": discoveryDocument(
			issuer,
			"https://none.example.com/auth",
			"https://none.example.com/token",
			"https://none.example.com/jwks",
		),
		issuer + "/jwks": jwksDocument("key1", "", ""),
	}

	ctx, provider, _ := setupOidcTest(t, issuer, "test-client", responses)

	// Build a token with alg=none (empty signature).
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"none","typ":"JWT"}`))
	claims := base64.RawURLEncoding.EncodeToString([]byte(`{"sub":"user1","iss":"` + issuer + `","aud":"test-client","exp":9999999999,"nonce":"abc"}`))
	token := header + "." + claims + "."

	_, err := identity.ValidateIdToken(ctx, provider, token, "abc")
	if err == nil {
		t.Fatal("expected an error for alg=none, got nil")
	}

	var oidcErr *identity.OidcException
	if !errors.As(err, &oidcErr) {
		t.Fatalf("expected OidcException, got %T: %v", err, err)
	}
	if oidcErr.Reason != identity.OidcBadAlgorithm {
		t.Errorf("reason = %q, want %q", oidcErr.Reason, identity.OidcBadAlgorithm)
	}
}

// TestValidateIdTokenRejectsHMACAlgorithm proves the algorithm allow-list
// refuses HMAC algorithms (a public key must never become a shared secret).
func TestValidateIdTokenRejectsHMACAlgorithm(t *testing.T) {
	issuer := "https://hmac.example.com"
	responses := map[string]string{
		issuer + "/.well-known/openid-configuration": discoveryDocument(
			issuer,
			"https://hmac.example.com/auth",
			"https://hmac.example.com/token",
			"https://hmac.example.com/jwks",
		),
		issuer + "/jwks": jwksDocument("key1", "", ""),
	}

	ctx, provider, _ := setupOidcTest(t, issuer, "test-client", responses)

	// Build a token with alg=HS256.
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"HS256","typ":"JWT"}`))
	claims := base64.RawURLEncoding.EncodeToString([]byte(`{"sub":"user1","iss":"` + issuer + `","aud":"test-client","exp":9999999999,"nonce":"abc"}`))
	token := header + "." + claims + "." + base64.RawURLEncoding.EncodeToString([]byte("fakesig"))

	_, err := identity.ValidateIdToken(ctx, provider, token, "abc")
	if err == nil {
		t.Fatal("expected an error for alg=HS256, got nil")
	}

	var oidcErr *identity.OidcException
	if !errors.As(err, &oidcErr) {
		t.Fatalf("expected OidcException, got %T: %v", err, err)
	}
	if oidcErr.Reason != identity.OidcBadAlgorithm {
		t.Errorf("reason = %q, want %q", oidcErr.Reason, identity.OidcBadAlgorithm)
	}
}

// TestValidateIdTokenChecksIssuer proves the iss claim must equal the issuer
// exactly.
func TestValidateIdTokenChecksIssuer(t *testing.T) {
	issuer := "https://iss.example.com"

	// Generate an RSA key pair for signing.
	privateKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generating RSA key: %v", err)
	}

	n := base64.RawURLEncoding.EncodeToString(privateKey.N.Bytes())
	e := base64.RawURLEncoding.EncodeToString([]byte{1, 0, 1}) // 65537

	responses := map[string]string{
		issuer + "/.well-known/openid-configuration": discoveryDocument(
			issuer,
			"https://iss.example.com/auth",
			"https://iss.example.com/token",
			issuer+"/jwks",
		),
		issuer + "/jwks": jwksDocument("key1", n, e),
	}

	ctx, provider, _ := setupOidcTest(t, issuer, "test-client", responses)

	// Build a token with the wrong issuer.
	token := signToken(t, privateKey, "key1", map[string]any{
		"sub":   "user1",
		"iss":   "https://wrong.example.com",
		"aud":   "test-client",
		"exp":   9999999999,
		"nonce": "abc",
	})

	_, err = identity.ValidateIdToken(ctx, provider, token, "abc")
	if err == nil {
		t.Fatal("expected an error for wrong iss, got nil")
	}

	var oidcErr *identity.OidcException
	if !errors.As(err, &oidcErr) {
		t.Fatalf("expected OidcException, got %T: %v", err, err)
	}
	if oidcErr.Reason != identity.OidcWrongIssuer {
		t.Errorf("reason = %q, want %q", oidcErr.Reason, identity.OidcWrongIssuer)
	}
}

// TestValidateIdTokenChecksAudience proves the aud claim must contain the
// client id.
func TestValidateIdTokenChecksAudience(t *testing.T) {
	issuer := "https://aud.example.com"

	privateKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generating RSA key: %v", err)
	}

	n := base64.RawURLEncoding.EncodeToString(privateKey.N.Bytes())
	e := base64.RawURLEncoding.EncodeToString([]byte{1, 0, 1})

	responses := map[string]string{
		issuer + "/.well-known/openid-configuration": discoveryDocument(
			issuer,
			"https://aud.example.com/auth",
			"https://aud.example.com/token",
			issuer+"/jwks",
		),
		issuer + "/jwks": jwksDocument("key1", n, e),
	}

	ctx, provider, _ := setupOidcTest(t, issuer, "test-client", responses)

	// Build a token with the wrong audience.
	token := signToken(t, privateKey, "key1", map[string]any{
		"sub":   "user1",
		"iss":   issuer,
		"aud":   "other-client",
		"exp":   9999999999,
		"nonce": "abc",
	})

	_, err = identity.ValidateIdToken(ctx, provider, token, "abc")
	if err == nil {
		t.Fatal("expected an error for wrong aud, got nil")
	}

	var oidcErr *identity.OidcException
	if !errors.As(err, &oidcErr) {
		t.Fatalf("expected OidcException, got %T: %v", err, err)
	}
	if oidcErr.Reason != identity.OidcWrongAudience {
		t.Errorf("reason = %q, want %q", oidcErr.Reason, identity.OidcWrongAudience)
	}
}

// TestValidateIdTokenChecksNonce proves the nonce claim must match the
// expected nonce.
func TestValidateIdTokenChecksNonce(t *testing.T) {
	issuer := "https://nonce.example.com"

	privateKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generating RSA key: %v", err)
	}

	n := base64.RawURLEncoding.EncodeToString(privateKey.N.Bytes())
	e := base64.RawURLEncoding.EncodeToString([]byte{1, 0, 1})

	responses := map[string]string{
		issuer + "/.well-known/openid-configuration": discoveryDocument(
			issuer,
			"https://nonce.example.com/auth",
			"https://nonce.example.com/token",
			issuer+"/jwks",
		),
		issuer + "/jwks": jwksDocument("key1", n, e),
	}

	ctx, provider, _ := setupOidcTest(t, issuer, "test-client", responses)

	// Build a token with nonce "abc" but expect "xyz".
	token := signToken(t, privateKey, "key1", map[string]any{
		"sub":   "user1",
		"iss":   issuer,
		"aud":   "test-client",
		"exp":   9999999999,
		"nonce": "abc",
	})

	_, err = identity.ValidateIdToken(ctx, provider, token, "xyz")
	if err == nil {
		t.Fatal("expected an error for wrong nonce, got nil")
	}

	var oidcErr *identity.OidcException
	if !errors.As(err, &oidcErr) {
		t.Fatalf("expected OidcException, got %T: %v", err, err)
	}
	if oidcErr.Reason != identity.OidcNonceMismatch {
		t.Errorf("reason = %q, want %q", oidcErr.Reason, identity.OidcNonceMismatch)
	}
}

// signToken creates an RS256 JWT signed with the given private key.
func signToken(t *testing.T, privateKey *rsa.PrivateKey, kid string, claims map[string]any) string {
	t.Helper()

	token := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims(claims))
	token.Header["kid"] = kid

	signed, err := token.SignedString(privateKey)
	if err != nil {
		t.Fatalf("signing token: %v", err)
	}

	return signed
}

