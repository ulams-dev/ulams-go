package identity

import (
	"context"
	"errors"
	"math"
	"net/http"
	"strconv"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/rate"
	"go.laravel.com/web"

	"app/auth"
	"app/models"
	"app/passport"
)

// This file ports Ulams\Identity\Http\Middleware\ScimAuthenticate
// (api/packages/identity/src/Http/Middleware/ScimAuthenticate.php): the
// authentication of the SCIM routes, answering in the SCIM error format. Only
// a token of kind `scim` is accepted, and it is bound to exactly one identity
// provider (the one whose service user holds it); an unscoped login token, a
// personal access token of any other kind, a token of another tenant (signed
// with another tenant's key, so not even a token) or a token whose provider
// was deleted is refused. The rate limit is per token.
//
// The PHP middleware reads the authenticated user off the api guard
// (Auth::guard('api')->user()), which authenticates the bearer token lazily
// whether or not the route attached the guard. The Go port resolves the user
// the same way: the request guard's user when the route attached it
// (passport.User), and passport.Verify plus the users lookup otherwise — the
// lazy resolution the auth package's TokenContext::build carries.
//
// The PHP request attribute 'ulams.scim.provider' has no counterpart in the
// framework, which has no attribute bag: the middleware stores the provider
// in the request context under a private key and the SCIM controllers read it
// back with ScimProvider (port/packages/identity/deviations.md).

// ScimProviderAttribute is the PHP request attribute name the middleware sets
// (ScimAuthenticate::PROVIDER). The framework has no attribute bag; the name
// documents the context value WithScimProvider stores.
const ScimProviderAttribute = "ulams.scim.provider"

// scimProviderKey is the private context key the resolved provider travels
// under, the counterpart of the PHP request attribute.
type scimProviderKey struct{}

// WithScimProvider returns ctx carrying provider as the SCIM provider the
// ScimAuthenticate middleware resolved, the PHP
// $request->attributes->set(ScimAuthenticate::PROVIDER, $provider).
func WithScimProvider(ctx context.Context, provider *IdentityProvider) context.Context {
	return context.WithValue(ctx, scimProviderKey{}, provider)
}

// ScimProviderFrom answers the SCIM provider the middleware resolved for the
// request, or nil when the request did not run behind it.
func ScimProviderFrom(ctx context.Context) *IdentityProvider {
	provider, _ := ctx.Value(scimProviderKey{}).(*IdentityProvider)

	return provider
}

// ScimAuthenticate is the Go port of
// Ulams\Identity\Http\Middleware\ScimAuthenticate. It refuses everything but
// a SCIM token of one provider's service user, in the SCIM error format, and
// rate-limits each token.
type ScimAuthenticate struct{}

// Handle authenticates the SCIM request. A failure answers the SCIM error
// document with the application/scim+json content type; a success stores the
// provider in the request context and runs the next middleware.
func (ScimAuthenticate) Handle(r *web.Request, next web.Next) *web.Response {
	cfg := ConfigFrom(r)
	if !cfg.Enabled {
		return scimRefuse(r, &ScimError{
			Status: http.StatusNotFound,
			Detail: "SCIM is switched off on this deployment.",
		})
	}

	// The PHP $request->bearerToken() ? Auth::guard('api')->user() : null: a
	// request without a bearer token has no user and answers the 401 with the
	// Bearer challenge.
	bearer := r.BearerToken()
	if bearer == "" {
		return scimUnauthorized(r)
	}

	// The guard's user, resolved lazily the way the PHP api guard does: the
	// request guard's user when the route attached it, and the token's
	// verification plus the users lookup otherwise. A token that does not
	// verify — another tenant's key, an expired or a revoked token — is not a
	// token here and answers the same 401.
	user := passport.User(r)
	if user == nil {
		userID, _, err := passport.Verify(r, bearer)
		if err != nil {
			return scimUnauthorized(r)
		}

		found, err := model.Find[models.User](r, userID)
		if err != nil {
			return scimUnauthorized(r)
		}

		user = &found
	}

	// The token must be a scoped token of kind scim: a login token (no
	// api_token_meta row) or a personal access token of any other kind is
	// refused. The auth package's TokenContext resolves it, the PHP
	// TokenContext::resolve.
	tokenContext, err := auth.Resolve(r)
	if err != nil {
		return web.Fail(err)
	}
	if tokenContext == nil || tokenContext.Meta.Kind != auth.ApiTokenKindScim {
		return scimRefuse(r, ScimForbidden("This token cannot be used for SCIM. Create a SCIM token for the identity provider."))
	}

	// The provider the token's service user belongs to. A token whose
	// provider was deleted answers the 403.
	provider, err := model.Query[IdentityProvider]().
		WhereEq("scim_user_id", user.ID).
		First(r)
	if err != nil {
		var notFound *db.NotFoundError
		if !errors.As(err, &notFound) {
			return web.Fail(err)
		}

		return scimRefuse(r, ScimForbidden("The identity provider of this token no longer exists."))
	}

	// The rate limit is per token, the PHP RateLimiter::tooManyAttempts/hit on
	// 'scim:<token id>' with the ulams_identity.scim.rate_limit limit. The
	// framework's rate limiter records the attempt and checks the limit in one
	// step; a throttled request answers the 429 in the SCIM format with the
	// Retry-After header, and the usage counters count it as rate_limited the
	// way the PHP 'ulams.rate_limited' attribute does.
	key := "scim:" + tokenContext.TokenID
	limit := cfg.SCIM.RateLimit
	if _, err := rate.Attempt(r, key, rate.PerMinute(limit)); err != nil {
		var tooMany *rate.TooManyAttemptsError
		if !errors.As(err, &tooMany) {
			return web.Fail(err)
		}

		auth.MarkRateLimited(r)

		return scimRefuse(r, &ScimError{
			Status: http.StatusTooManyRequests,
			Detail: "Too many requests: the limit is " + strconv.Itoa(limit) + " per minute and token.",
			Headers: map[string]string{
				"Retry-After": strconv.Itoa(max(int(math.Ceil(tooMany.RetryAfter.Seconds())), 1)),
			},
		})
	}

	// The router parses the body before the route handler, and a malformed
	// body would then fail with the framework's generic error document
	// before the SCIM handler is reached. Parse it here instead, so a
	// malformed body answers the SCIM invalidSyntax error the PHP ScimBody
	// answers. ParseInput caches its result, so the router's later call is a
	// no-op and the handler still reads the buffered body through ScimBody.
	if err := r.ParseInput(); err != nil {
		return scimRefuse(r, ScimInvalidSyntax("The body must be a JSON object."))
	}

	return next(r.WithContext(WithScimProvider(r.Context(), &provider)))
}

// scimRefuse answers the SCIM error document: the error renders itself as the
// application/scim+json body with its status and extra headers, the PHP
// ScimAuthenticate::respond.
func scimRefuse(r *web.Request, err *ScimError) *web.Response {
	return err.Respond(r)
}

// scimUnauthorized answers the 401 the PHP middleware answers a missing or
// unusable bearer token with: the SCIM error document and the Bearer challenge.
func scimUnauthorized(r *web.Request) *web.Response {
	return scimRefuse(r, &ScimError{
		Status: http.StatusUnauthorized,
		Detail: "A valid SCIM bearer token is required.",
		Headers: map[string]string{
			"WWW-Authenticate": `Bearer realm="scim"`,
		},
	})
}