package passport

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/tenancy"
)

// passportClaims are the claims of a Laravel Passport access-token JWT.
// Passport signs RS256 JWTs whose claims are aud (the client id), jti (the
// access token id), sub (the user id), scopes (a JSON array of strings) and
// exp; see laravel/passport's Token::toJwt. RegisteredClaims carries aud,
// jti, sub and exp; scopes is the one private claim.
type passportClaims struct {
	jwt.RegisteredClaims

	Scopes []string `json:"scopes"`
}

// Verify decides whether tokenString, a bearer token issued today by Laravel
// Passport, is acceptable for the tenant ctx carries. It returns the user id
// (the JWT's sub claim, as the users table's integer id) and the token's
// scopes (the JWT's scopes claim).
//
// In order, the token must:
//
//   - belong to a tenant: ctx must carry one (tenancy.From), and the tenant
//     must store a Passport public key;
//   - be an RS256 JWT signed with that tenant's public key, so tokens of one
//     tenant are rejected by every other (the PHP side stores a private and a
//     public key per tenant, TenantProvisioner::passportKeys);
//   - carry an exp claim that is present and in the future;
//   - have a row in the tenant database's oauth_access_tokens table whose id
//     is the token's jti and that is not revoked.
//
// Every failure returns an error; the request guard (task 000060-auth-guardc)
// turns it into a 401.
func Verify(ctx context.Context, tokenString string) (userID int64, scopes []string, err error) {
	tenant, ok := tenancy.From(ctx)
	if !ok {
		return 0, nil, errors.New("passport: the context carries no tenant")
	}
	if tenant.PassportPublicKey == nil {
		return 0, nil, fmt.Errorf("passport: the %s tenant stores no passport public key", tenant.Slug)
	}

	publicKey, err := jwt.ParseRSAPublicKeyFromPEM([]byte(tenant.PassportPublicKey.Value))
	if err != nil {
		return 0, nil, fmt.Errorf("passport: parsing the %s tenant's public key: %w", tenant.Slug, err)
	}

	parser := jwt.NewParser(
		jwt.WithValidMethods([]string{"RS256"}),
		jwt.WithExpirationRequired(),
		jwt.WithTimeFunc(func() time.Time { return date.Now(ctx) }),
	)

	claims := &passportClaims{}
	if _, err := parser.ParseWithClaims(tokenString, claims, func(*jwt.Token) (any, error) {
		return publicKey, nil
	}); err != nil {
		return 0, nil, fmt.Errorf("passport: the token failed verification: %w", err)
	}

	userID, err = strconv.ParseInt(claims.Subject, 10, 64)
	if err != nil {
		return 0, nil, fmt.Errorf("passport: the token's sub claim %q is not a user id: %w", claims.Subject, err)
	}

	row, err := model.Find[AccessToken](ctx, claims.ID)
	if err != nil {
		if db.IsNotFound(err) {
			return 0, nil, fmt.Errorf("passport: the token %q has no access token row", claims.ID)
		}

		return 0, nil, fmt.Errorf("passport: reading the access token row %q: %w", claims.ID, err)
	}
	if row.Revoked {
		return 0, nil, fmt.Errorf("passport: the token %q is revoked", claims.ID)
	}

	return userID, claims.Scopes, nil
}