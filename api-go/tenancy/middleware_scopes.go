package tenancy

import (
	"context"
	"net/http"

	"go.laravel.com/web"
)

// The scoped-token gate of the platform API (ADR 0074). The PHP application
// enforces token scopes with the auth package's EnforceTokenScopes middleware,
// driven by the token-scopes map entry ['api/platform*', 'platform']: GET and
// HEAD need platform:read, every other verb needs platform:write, and "*"
// passes. The auth package is not ported yet, so the platform route group
// carries this middleware instead: it verifies the request's bearer token and
// answers the 403 the PHP middleware answers when the token lacks the scope.
//
// The tenancy package cannot import the passport package (passport reaches
// tenancy through models), so the verification function is a package-level
// variable the permissions package installs during its init, the way it
// installs passport.Auth into PlatformAuth.

// PlatformScopeVerify verifies the request's bearer token and answers its
// scopes. The permissions package installs passport.Verify into it; while it
// is nil the PlatformScopes middleware lets every request through.
var PlatformScopeVerify func(ctx context.Context, token string) ([]string, error)

// PlatformScopes enforces the platform token scopes: GET and HEAD need
// platform:read, every other verb needs platform:write, and "*" passes both
// (TokenScopes::allows). A request without a bearer token passes — the
// authentication middleware answers the 401 — and so does a token that fails
// verification, which the authentication middleware answers the same way.
//
// A token without scopes passes too: the PHP EnforceTokenScopes only touches
// tokens with an api_token_meta row (login, LTI and demo tokens behave as
// before), and the Go port has no api_token_meta table, so the empty scope
// list is the login-token signal (deviations.md).
type PlatformScopes struct{}

// scopeMissing is the PlatformScopes 403 body, the PHP EnforceTokenScopes
// deny payload in its key order (success, message, error, required); a Go map
// would marshal the keys alphabetically instead.
type scopeMissing struct {
	Success  bool     `json:"success"`
	Message  string   `json:"message"`
	Error    string   `json:"error"`
	Required []string `json:"required"`
}

// Handle answers the 403 unless the token carries the scope the request's
// method needs; otherwise it continues.
func (PlatformScopes) Handle(r *web.Request, next web.Next) *web.Response {
	if PlatformScopeVerify == nil {
		return next(r)
	}

	token := r.BearerToken()
	if token == "" {
		return next(r)
	}

	scopes, err := PlatformScopeVerify(r, token)
	if err != nil {
		// The token failed verification; the authentication middleware
		// answers the 401.
		return next(r)
	}

	if len(scopes) == 0 {
		// A login token: the PHP middleware does not touch it.
		return next(r)
	}

	write := r.Method != http.MethodGet && r.Method != http.MethodHead
	needed := "platform:read"
	if write {
		needed = "platform:write"
	}

	// TokenScopes::allows: "*" or platform:write passes both levels,
	// platform:read passes the read level only.
	for _, scope := range scopes {
		if scope == "*" || scope == "platform:write" || (!write && scope == "platform:read") {
			return next(r)
		}
	}

	return web.JSON(scopeMissing{
		Success:  false,
		Message:  "This token lacks the " + needed + " scope.",
		Error:    "scope_missing",
		Required: []string{needed},
	}).WithStatus(http.StatusForbidden)
}