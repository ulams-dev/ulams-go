package passport

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/hash"
	"go.laravel.com/model"

	"app/models"
	"app/tenancy"
)

// PersonalAccessTokensExpireIn is the lifetime Issue gives personal access
// tokens, the Go counterpart of Passport::$personalAccessTokensExpireIn.
// The ulams PHP application sets that static before every issuance:
// AuthService::createTokenForUser sets it to five minutes (one month for a
// remember-me login) and PersonalAccessTokenService::issue sets it to the
// requested number of days, so Go callers set this variable the same way
// before calling Issue. The default is Laravel Passport's own default, one
// year (DateInterval('P1Y')).
var PersonalAccessTokensExpireIn = 365 * 24 * time.Hour

// IssuedToken is the Go counterpart of Laravel Passport's
// PersonalAccessTokenResult: the signed JWT, the bearer credential handed to
// the client, and the oauth_access_tokens row it names. The row's ID is the
// JWT's jti claim — the value Revoke takes and the api_token_meta table keys
// a scoped token on.
type IssuedToken struct {
	// Token is the RS256 JWT Issue signs with the tenant's Passport private
	// key; send it as "Authorization: Bearer <token>".
	Token string

	// AccessToken is the oauth_access_tokens row Issue inserted.
	AccessToken AccessToken
}

// Issue issues a personal access token for user, the Go counterpart of
// $user->createToken($name, $scopes), which the PHP application calls from
// AuthService::createTokenForUser (login) and PersonalAccessTokenService::issue
// (scoped tokens).
//
// It inserts a row into the tenant database's oauth_access_tokens — the id is
// 40 random bytes in hex, exactly as league/oauth2-server's
// AbstractGrant::generateUniqueIdentifier produces it, the client_id is the
// tenant's personal access client, the scopes are stored as a JSON array and
// the expires_at is now plus PersonalAccessTokensExpireIn — and returns the
// row together with the RS256 JWT laravel/passport would return for it: the
// same header ({"typ":"JWT","alg":"RS256"}) and the same claims (aud, jti,
// iat, nbf, exp, sub, scopes), signed with the tenant's Passport private key,
// so the PHP API accepts the token.
func Issue(ctx context.Context, user *models.User, name string, scopes []string) (IssuedToken, error) {
	tenant, ok := tenancy.From(ctx)
	if !ok {
		return IssuedToken{}, errors.New("passport: the context carries no tenant")
	}
	if tenant.PassportPrivateKey == nil {
		return IssuedToken{}, fmt.Errorf("passport: the %s tenant stores no passport private key", tenant.Slug)
	}

	client, err := personalAccessClient(ctx)
	if err != nil {
		return IssuedToken{}, err
	}

	now := date.Now(ctx)
	expiresAt := now.Add(PersonalAccessTokensExpireIn)

	tokenID, err := newTokenID()
	if err != nil {
		return IssuedToken{}, err
	}

	if scopes == nil {
		scopes = []string{}
	}

	storedScopes, err := json.Marshal(scopes)
	if err != nil {
		return IssuedToken{}, fmt.Errorf("passport: encoding the scopes: %w", err)
	}
	storedScopesString := string(storedScopes)

	userID := user.ID
	row := AccessToken{
		ID:        tokenID,
		UserID:    &userID,
		ClientID:  client.ID,
		Name:      &name,
		Scopes:    &storedScopesString,
		Revoked:   false,
		ExpiresAt: &expiresAt,
	}
	if err := model.Create(ctx, &row); err != nil {
		return IssuedToken{}, fmt.Errorf("passport: creating the access token row: %w", err)
	}

	token, err := signAccessToken(tenant, issuedClaims{
		Aud:    client.ID.String(),
		Jti:    row.ID,
		Iat:    toSeconds(now),
		Nbf:    toSeconds(now),
		Exp:    toSeconds(expiresAt),
		Sub:    strconv.FormatInt(userID, 10),
		Scopes: scopes,
	})
	if err != nil {
		return IssuedToken{}, err
	}

	return IssuedToken{Token: token, AccessToken: row}, nil
}

// Revoke revokes the access token whose id — the JWT's jti claim — is jti.
// It is the Go counterpart of
// Laravel\Passport\Bridge\AccessTokenRepository::revokeAccessToken, which
// sets revoked to true and dispatches an AccessTokenRevoked event; the Go
// port dispatches no event. Revoking an unknown id is not an error: the PHP
// update simply affects zero rows.
func Revoke(ctx context.Context, jti string) error {
	if _, err := model.Query[AccessToken]().
		WhereEq("id", jti).
		Update(ctx, db.Values{"revoked": true}); err != nil {
		return fmt.Errorf("passport: revoking the access token %q: %w", jti, err)
	}

	return nil
}

// RevokeAll revokes every access token of the user with the given id, the
// way $user->tokens()->update(['revoked' => true]) does. It dispatches no
// AccessTokenRevoked events.
func RevokeAll(ctx context.Context, userID int64) error {
	if _, err := model.Query[AccessToken]().
		WhereEq("user_id", userID).
		Update(ctx, db.Values{"revoked": true}); err != nil {
		return fmt.Errorf("passport: revoking the access tokens of user %d: %w", userID, err)
	}

	return nil
}

// CheckPassword reports whether password matches the Laravel bcrypt hash
// hashed. Laravel stores user passwords with Hash::make, a bcrypt hash with
// the $2y$ prefix; $2y$ and $2a$ are the same bcrypt algorithm, so the
// framework's hash package verifies $2y$ hashes by treating them as $2a$
// (and accepts $2a$ and $2b$ too). The ulams application configures the
// bcrypt driver (config/hashing.php), so no other hash driver is supported.
func CheckPassword(password, hashed string) bool {
	return hash.Check(password, hashed)
}

// apiProvider is the user provider the api guard uses,
// config('auth.guards.api.provider') in the PHP application. Personal access
// clients are bound to it, and Passport's client lookup also accepts clients
// whose provider column is NULL.
const apiProvider = "users"

// personalAccessClient returns the tenant's personal access client: the
// newest, non-revoked client whose provider is the api guard's provider or
// NULL and whose grant types include personal_access. It mirrors the query
// Laravel\Passport\ClientRepository::personalAccessClient runs.
func personalAccessClient(ctx context.Context) (Client, error) {
	clients, err := model.Query[Client]().
		WhereEq("revoked", false).
		WhereGroup(func(q *model.Builder[Client]) *model.Builder[Client] {
			return q.WhereEq("provider", apiProvider).
				OrWhereRaw("provider is null")
		}).
		OrderByDesc("created_at").
		Get(ctx)
	if err != nil {
		return Client{}, fmt.Errorf("passport: reading the oauth clients: %w", err)
	}

	for _, client := range clients {
		if hasGrantType(client, "personal_access") {
			return client, nil
		}
	}

	return Client{}, fmt.Errorf("passport: personal access client not found for %q user provider", apiProvider)
}

// hasGrantType reports whether the client's grant_types JSON array carries
// grant, Laravel\Passport\Client::hasGrantType.
func hasGrantType(client Client, grant string) bool {
	var types []string
	if err := json.Unmarshal([]byte(client.GrantTypes), &types); err != nil {
		return false
	}

	return slices.Contains(types, grant)
}

// newTokenID returns the id of a new access token: 40 random bytes in hex,
// an 80-character string, exactly what
// league/oauth2-server's AbstractGrant::generateUniqueIdentifier produces
// with its default length (bin2hex(random_bytes(40))).
func newTokenID() (string, error) {
	buf := make([]byte, 40)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("passport: generating the token id: %w", err)
	}

	return hex.EncodeToString(buf), nil
}

// issuedClaims is the payload of a Passport access-token JWT. The field
// order is the order laravel/passport writes the claims in
// (AccessTokenTrait::convertToJWT: aud, jti, iat, nbf, exp, sub, scopes),
// and encoding/json marshals struct fields in declaration order, so the
// payload matches the one PHP produces.
type issuedClaims struct {
	Aud    string   `json:"aud"`
	Jti    string   `json:"jti"`
	Iat    float64  `json:"iat"`
	Nbf    float64  `json:"nbf"`
	Exp    float64  `json:"exp"`
	Sub    string   `json:"sub"`
	Scopes []string `json:"scopes"`
}

// signAccessToken signs claims with the tenant's Passport private key and
// returns the JWT. The header is the one lcobucci/jwt writes
// ({"typ":"JWT","alg":"RS256"}, typ first) and the signature is RS256 —
// RSA PKCS#1 v1.5 with SHA-256 — the algorithm
// league/oauth2-server's AccessTokenTrait signs with, so the PHP API
// verifies the token with the tenant's public key.
func signAccessToken(tenant tenancy.Tenant, claims issuedClaims) (string, error) {
	key, err := jwt.ParseRSAPrivateKeyFromPEM([]byte(tenant.PassportPrivateKey.Value))
	if err != nil {
		return "", fmt.Errorf("passport: parsing the %s tenant's private key: %w", tenant.Slug, err)
	}

	header := base64.RawURLEncoding.EncodeToString([]byte(`{"typ":"JWT","alg":"RS256"}`))

	payload, err := json.Marshal(claims)
	if err != nil {
		return "", fmt.Errorf("passport: encoding the token claims: %w", err)
	}

	signingInput := header + "." + base64.RawURLEncoding.EncodeToString(payload)

	signature, err := jwt.SigningMethodRS256.Sign(signingInput, key)
	if err != nil {
		return "", fmt.Errorf("passport: signing the token: %w", err)
	}

	return signingInput + "." + base64.RawURLEncoding.EncodeToString(signature), nil
}

// toSeconds returns t as seconds since the epoch with microsecond
// precision, the value lcobucci/jwt's MicrosecondBasedDateConversion writes
// into the iat, nbf and exp claims.
func toSeconds(t time.Time) float64 {
	return float64(t.UnixMicro()) / 1e6
}