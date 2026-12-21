package passport_test

import (
	"context"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"math"
	"slices"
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
	"app/tests"
	"app/tenancy"
	"app/tenancy/tenancytest"
)

// setPassportKeys stores key on the tenant: the private key PEM signs the
// tokens passport.Issue issues and the public key PEM is what passport.Verify
// checks them against. passport:keys writes the private key as PKCS#1
// ("BEGIN RSA PRIVATE KEY"), the format phpseclib produces, so the test
// stores that format. Both the tenant row and the struct tenancy.Run binds
// are updated, the row first: model.Update drops a column whose field
// already holds the value.
func setPassportKeys(t *testing.T, client *laraveltest.Client, tenant *tenancy.Tenant, key testKey) {
	t.Helper()

	privatePEM := string(pem.EncodeToMemory(&pem.Block{
		Type:  "RSA PRIVATE KEY",
		Bytes: x509.MarshalPKCS1PrivateKey(key.private),
	}))

	if err := model.Update(client.Context(), tenant, db.Values{
		"passport_private_key": privatePEM,
		"passport_public_key":  key.publicPEM,
	}); err != nil {
		t.Fatalf("persisting the %s tenant's passport keys: %v", tenant.Slug, err)
	}

	tenant.PassportPrivateKey = &crypt.Encrypted[string]{Value: privatePEM}
	tenant.PassportPublicKey = &crypt.Encrypted[string]{Value: key.publicPEM}
}

// createPersonalAccessClient writes the oauth_clients row
// `php artisan passport:client --personal` creates for the tenant: a
// confidential client bound to the users provider whose grant types carry
// personal_access, the client passport.Issue issues tokens for.
func createPersonalAccessClient(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant) passport.Client {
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

	return row
}

// issueIn runs passport.Issue in tenant's context and fails the test on an
// error.
func issueIn(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, user *models.User, name string, scopes []string) passport.IssuedToken {
	t.Helper()

	var issued passport.IssuedToken
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		var issueErr error
		issued, issueErr = passport.Issue(ctx, user, name, scopes)
		return issueErr
	}); err != nil {
		t.Fatalf("Issue: %v", err)
	}

	return issued
}

// findTokenRow reads the oauth_access_tokens row jti names from tenant's
// database.
func findTokenRow(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, jti string) passport.AccessToken {
	t.Helper()

	var row passport.AccessToken
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		var err error
		row, err = model.Find[passport.AccessToken](ctx, jti)
		return err
	}); err != nil {
		t.Fatalf("reading the token row %q back: %v", jti, err)
	}

	return row
}

// decodeJWT splits token into its three segments and decodes the header and
// the claims.
func decodeJWT(t *testing.T, token string) (header string, claims map[string]any, payload string) {
	t.Helper()

	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		t.Fatalf("the token has %d segments, want 3", len(parts))
	}

	headerBytes, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		t.Fatalf("decoding the token header: %v", err)
	}

	payloadBytes, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		t.Fatalf("decoding the token payload: %v", err)
	}

	if err := json.Unmarshal(payloadBytes, &claims); err != nil {
		t.Fatalf("decoding the token claims: %v", err)
	}

	return string(headerBytes), claims, string(payloadBytes)
}

// TestIssueVerifyRoundTrip proves Issue inserts the oauth_access_tokens row
// laravel/passport would insert and returns the JWT Passport would return:
// the row carries an 80-character hex id, the personal access client's id,
// the name, the scopes as a JSON array and an expiry PersonalAccessTokensExpireIn
// from now; the JWT carries the Passport header and the aud, jti, iat, nbf,
// exp, sub and scopes claims in Passport's order; and Verify accepts the
// token and returns the user id and the scopes.
func TestIssueVerifyRoundTrip(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	key := generateKey(t)
	setPassportKeys(t, client, &a, key)
	pac := createPersonalAccessClient(t, client, a)

	// The PHP application sets the lifetime before issuing, the way
	// Passport::personalAccessTokensExpireIn does for a login token.
	previous := passport.PersonalAccessTokensExpireIn
	t.Cleanup(func() { passport.PersonalAccessTokensExpireIn = previous })
	passport.PersonalAccessTokensExpireIn = 5 * time.Minute

	user := &models.User{ID: 42}
	scopes := []string{"courses:read", "users:read"}
	issued := issueIn(t, client, a, user, "Personal Access Token", scopes)

	// The stored row.
	row := findTokenRow(t, client, a, issued.AccessToken.ID)
	if len(row.ID) != 80 {
		t.Errorf("the token id %q has %d characters, want 80", row.ID, len(row.ID))
	}
	if _, err := hex.DecodeString(row.ID); err != nil {
		t.Errorf("the token id %q is not hex: %v", row.ID, err)
	}
	if row.ClientID != pac.ID {
		t.Errorf("the token client_id = %s, want the personal access client %s", row.ClientID, pac.ID)
	}
	if row.UserID == nil || *row.UserID != user.ID {
		t.Errorf("the token user_id = %v, want %d", row.UserID, user.ID)
	}
	if row.Name == nil || *row.Name != "Personal Access Token" {
		t.Errorf("the token name = %v, want %q", row.Name, "Personal Access Token")
	}
	if row.Scopes == nil || *row.Scopes != `["courses:read","users:read"]` {
		t.Errorf("the token scopes = %v, want %q", row.Scopes, `["courses:read","users:read"]`)
	}
	if row.Revoked {
		t.Error("the token revoked = true, want false")
	}
	if row.ExpiresAt == nil {
		t.Fatal("the token expires_at is NULL, want a timestamp")
	}
	if delta := time.Until(*row.ExpiresAt); delta < 4*time.Minute || delta > 6*time.Minute {
		t.Errorf("the token expires in %v, want about 5 minutes", delta)
	}
	if row.CreatedAt.IsZero() || row.UpdatedAt.IsZero() {
		t.Errorf("the token timestamps = %s / %s, want both set", row.CreatedAt, row.UpdatedAt)
	}

	// The JWT: the Passport header and claims.
	header, claims, payload := decodeJWT(t, issued.Token)
	if header != `{"typ":"JWT","alg":"RS256"}` {
		t.Errorf("the token header = %s, want %s", header, `{"typ":"JWT","alg":"RS256"}`)
	}
	if claims["aud"] != pac.ID.String() {
		t.Errorf("the aud claim = %v, want the client id %s", claims["aud"], pac.ID)
	}
	if claims["jti"] != row.ID {
		t.Errorf("the jti claim = %v, want the token id %s", claims["jti"], row.ID)
	}
	if claims["sub"] != "42" {
		t.Errorf("the sub claim = %v, want %q", claims["sub"], "42")
	}
	claimScopes, ok := claims["scopes"].([]any)
	if !ok || len(claimScopes) != 2 || claimScopes[0] != "courses:read" || claimScopes[1] != "users:read" {
		t.Errorf("the scopes claim = %v, want [\"courses:read\",\"users:read\"]", claims["scopes"])
	}
	for _, name := range []string{"iat", "nbf", "exp"} {
		if _, ok := claims[name].(float64); !ok {
			t.Errorf("the %s claim = %v, want a number", name, claims[name])
		}
	}
	if claims["iat"] != claims["nbf"] {
		t.Errorf("the iat claim %v and the nbf claim %v differ, want equal", claims["iat"], claims["nbf"])
	}
	if exp, ok := claims["exp"].(float64); !ok || math.Abs(exp-float64(row.ExpiresAt.UnixMicro())/1e6) > 1 {
		t.Errorf("the exp claim = %v, want the row expiry %s", claims["exp"], row.ExpiresAt)
	}

	// The claims appear in the order laravel/passport writes them.
	last := -1
	for _, key := range []string{`"aud":`, `"jti":`, `"iat":`, `"nbf":`, `"exp":`, `"sub":`, `"scopes":`} {
		i := strings.Index(payload, key)
		if i <= last {
			t.Errorf("the claim %s is out of order in the payload %s", key, payload)
		}
		last = i
	}

	// Verify accepts the token and returns the user id and the scopes.
	gotUserID, gotScopes := verifyIn(t, client, a, issued.Token)
	if gotUserID != user.ID {
		t.Errorf("user id = %d, want %d", gotUserID, user.ID)
	}
	if !slices.Equal(gotScopes, scopes) {
		t.Errorf("scopes = %v, want %v", gotScopes, scopes)
	}

	// A login token carries no scopes: the row stores an empty JSON array
	// and the JWT an empty scopes claim.
	unscoped := issueIn(t, client, a, user, "Personal Access Token", nil)
	unscopedRow := findTokenRow(t, client, a, unscoped.AccessToken.ID)
	if unscopedRow.Scopes == nil || *unscopedRow.Scopes != "[]" {
		t.Errorf("the unscoped token scopes = %v, want %q", unscopedRow.Scopes, "[]")
	}
	_, unscopedClaims, _ := decodeJWT(t, unscoped.Token)
	if empty, ok := unscopedClaims["scopes"].([]any); !ok || len(empty) != 0 {
		t.Errorf("the unscoped token scopes claim = %v, want an empty array", unscopedClaims["scopes"])
	}
	_, unscopedScopes := verifyIn(t, client, a, unscoped.Token)
	if len(unscopedScopes) != 0 {
		t.Errorf("the unscoped token scopes = %v, want none", unscopedScopes)
	}
}

// TestRevokeRejectsTheToken proves Revoke marks the row revoked so Verify
// rejects the token, that revoking an unknown id is not an error, and that
// RevokeAll revokes every token of the user.
func TestRevokeRejectsTheToken(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	key := generateKey(t)
	setPassportKeys(t, client, &a, key)
	createPersonalAccessClient(t, client, a)

	user := &models.User{ID: 42}
	issued := issueIn(t, client, a, user, "Personal Access Token", []string{"*"})

	verifyIn(t, client, a, issued.Token)

	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		return passport.Revoke(ctx, issued.AccessToken.ID)
	}); err != nil {
		t.Fatalf("Revoke: %v", err)
	}

	if row := findTokenRow(t, client, a, issued.AccessToken.ID); !row.Revoked {
		t.Error("the token row revoked = false, want true")
	}

	assertRejected(t, client, a, issued.Token)

	// Revoking a token that does not exist is not an error, as in PHP.
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		return passport.Revoke(ctx, "0000000000000000000000000000000000000000000000000000000000000000")
	}); err != nil {
		t.Errorf("Revoke of an unknown id: %v, want no error", err)
	}

	second := issueIn(t, client, a, user, "Another token", []string{"courses:read"})

	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		return passport.RevokeAll(ctx, user.ID)
	}); err != nil {
		t.Fatalf("RevokeAll: %v", err)
	}

	assertRejected(t, client, a, second.Token)
	if row := findTokenRow(t, client, a, second.AccessToken.ID); !row.Revoked {
		t.Error("the second token row revoked = false, want true")
	}
}

// TestCheckPasswordLaravelHashes proves passport.CheckPassword verifies the
// bcrypt hash Laravel's Hash::make produces. The hash is the one
// UserFactory.php stores for the password "secret" (Hash::make("secret"),
// bcrypt at the ten-round cost config/hashing.php configures); the port
// environment has no PHP runtime, so it was generated with the same bcrypt
// algorithm at the same cost and carries the $2y$ prefix PHP writes.
func TestCheckPasswordLaravelHashes(t *testing.T) {
	const hash = "$2y$10$X5bwAvDeR86ywiU4CiLuOe5v.c9urZgkWjFfStqNdbyJ/VN5sCG2C"

	if !passport.CheckPassword("secret", hash) {
		t.Error(`CheckPassword("secret", hash) = false, want true`)
	}
	if passport.CheckPassword("wrong", hash) {
		t.Error(`CheckPassword("wrong", hash) = true, want false`)
	}
	if passport.CheckPassword("secret", "not-a-hash") {
		t.Error("CheckPassword with a malformed hash = true, want false")
	}
}

// TestTokenOfTenantAFailsOnTenantB proves the issued token works only on the
// tenant that issued it: tenant b verifies with its own public key and holds
// no row for the token's jti, so it rejects the token.
func TestTokenOfTenantAFailsOnTenantB(t *testing.T) {
	client := tests.New(t)
	a, b := tenancytest.TwoTenants(t, client)

	setPassportKeys(t, client, &a, generateKey(t))
	setPassportKeys(t, client, &b, generateKey(t))
	createPersonalAccessClient(t, client, a)
	createPersonalAccessClient(t, client, b)

	user := &models.User{ID: 42}
	issued := issueIn(t, client, a, user, "Personal Access Token", []string{"*"})

	verifyIn(t, client, a, issued.Token)
	assertRejected(t, client, b, issued.Token)
}

// TestIssueRequiresAClientAndAKey proves Issue fails when the tenant has no
// personal access client and when it stores no Passport private key.
func TestIssueRequiresAClientAndAKey(t *testing.T) {
	client := tests.New(t)
	a, b := tenancytest.TwoTenants(t, client)

	// Tenant a has keys but no personal access client.
	setPassportKeys(t, client, &a, generateKey(t))

	var issueErr error
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		_, issueErr = passport.Issue(ctx, &models.User{ID: 42}, "Personal Access Token", nil)
		return nil
	}); err != nil {
		t.Fatalf("tenant a: %v", err)
	}
	if issueErr == nil || !strings.Contains(issueErr.Error(), "personal access client") {
		t.Errorf("Issue without a client: %v, want a personal access client error", issueErr)
	}

	// Tenant b has a client but no private key.
	setPassportKey(t, client, &b, generateKey(t).publicPEM)
	createPersonalAccessClient(t, client, b)

	issueErr = nil
	if err := tenancy.Run(client.Context(), b, func(ctx context.Context) error {
		_, issueErr = passport.Issue(ctx, &models.User{ID: 42}, "Personal Access Token", nil)
		return nil
	}); err != nil {
		t.Fatalf("tenant b: %v", err)
	}
	if issueErr == nil || !strings.Contains(issueErr.Error(), "private key") {
		t.Errorf("Issue without a private key: %v, want a private key error", issueErr)
	}
}