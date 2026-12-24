package auth

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/models"
	"app/passport"
)

// TokenContext is the scoped token behind a request, if any, the Go port of
// Ulams\Auth\Support\TokenContext (api/packages/auth/src/Support/TokenContext.php).
// A request without a bearer token, with a login, LTI or demo token (no
// api_token_meta row) or with a transient cookie token has no context and is
// handled exactly as before scoped tokens existed.
type TokenContext struct {
	// TokenID is the oauth_access_tokens id of the bearer token, the
	// JWT's jti claim; the api_token_meta row keys on it.
	TokenID string

	// Scopes are the scopes the token carries, the oauth_access_tokens
	// row's scopes column.
	Scopes []string

	// Meta is the api_token_meta row that marks the token as scoped.
	Meta ApiTokenMeta

	// User is the user the token authenticated.
	User *models.User
}

// tokenContextKey is the context key the resolved TokenContext is cached
// under, the counterpart of the PHP request attribute 'ulams.token_context'.
type tokenContextKey struct{}

// Resolve returns the scoped token behind r, or nil when the request carries
// no bearer token, the token has no api_token_meta row, or the request is not
// authenticated. It is the Go counterpart of TokenContext::resolve().
//
// The PHP version caches the resolved context (including "none") in the
// request's attribute bag, so a request resolves its token once. The
// framework has no request-attribute bag; the cache is a context value the
// EnforceTokenScopes middleware installs with WithTokenContext on the request
// it passes downstream (port/packages/auth/deviations.md). A Resolve call on
// a context without the cached value resolves again — the same answer, one
// query more.
func Resolve(r *web.Request) (*TokenContext, error) {
	if raw := r.Value(tokenContextKey{}); raw != nil {
		// A cached answer, including a cached "no scoped token" (the
		// PHP attribute's false): a typed nil pointer is a non-nil
		// interface value.
		cached, _ := raw.(*TokenContext)

		return cached, nil
	}

	return build(r)
}

// WithTokenContext returns ctx carrying tc as the resolved token context,
// the cached answer a later Resolve on the same request reads back. A nil tc
// caches "this request has no scoped token", the PHP attribute's false.
func WithTokenContext(ctx context.Context, tc *TokenContext) context.Context {
	return context.WithValue(ctx, tokenContextKey{}, tc)
}

// build resolves the scoped token behind r, the PHP TokenContext::build():
// the bearer token's user (the request guard's, or the api guard the PHP
// request authenticates lazily), the token's scopes and its api_token_meta
// row. Every "no" answer is a nil context, never an error: only a database
// failure fails the request.
func build(r *web.Request) (*TokenContext, error) {
	bearer := r.BearerToken()
	if bearer == "" {
		return nil, nil
	}

	// The PHP $request->user('api') authenticates the bearer token
	// through the api guard whether or not the route attached it; the Go
	// request guard (passport.Auth) does it per route, so a request the
	// guard did not authenticate is verified here.
	user := passport.User(r)
	if user == nil {
		userID, _, err := passport.Verify(r, bearer)
		if err != nil {
			return nil, nil
		}

		found, err := model.Find[models.User](r, userID)
		if err != nil {
			return nil, nil
		}

		user = &found
	}

	// The token id is the JWT's jti claim, the oauth_access_tokens id
	// the api_token_meta row keys on. The signature is already verified
	// (the request guard, or the Verify above), so the claim reads
	// without verifying again.
	tokenID := jwtClaim(bearer, "jti")
	if tokenID == "" {
		return nil, nil
	}

	// The scopes are the token row's, the PHP $token->oauth_scopes.
	row, err := model.Find[passport.AccessToken](r, tokenID)
	if err != nil {
		return nil, nil
	}

	scopes := []string{}
	if row.Scopes != nil {
		_ = json.Unmarshal([]byte(*row.Scopes), &scopes)
	}

	meta, err := model.Query[ApiTokenMeta]().
		WhereEq("token_id", tokenID).
		First(r)
	if err != nil {
		if db.IsNotFound(err) {
			// A token without an api_token_meta row is unscoped: a
			// login, LTI or demo token.
			return nil, nil
		}

		return nil, err
	}

	return &TokenContext{TokenID: tokenID, Scopes: scopes, Meta: meta, User: user}, nil
}

// jwtClaim reads the named claim from a JWT's payload without verifying its
// signature: the token is base64url-encoded JSON in three dot-separated
// parts, and the payload is the second. An unreadable token answers the
// empty string.
func jwtClaim(token, claim string) string {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return ""
	}

	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return ""
	}

	var claims map[string]any
	if err := json.Unmarshal(payload, &claims); err != nil {
		return ""
	}

	value, _ := claims[claim].(string)

	return value
}