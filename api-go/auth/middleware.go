package auth

import (
	"encoding/base64"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"go.laravel.com/web"

	"app/models"
)

// This file holds the auth package's HTTP middleware, the Go ports of the
// Ulams\Auth\Http\Middleware classes. The PHP wiring (task 101312's provider
// reproduces it): StripTokenPrefix is prepended to the global middleware and
// runs first on every request; RecordAgentAudit and EnforceTokenScopes are
// attached to every matched route (the PHP UlamsAuthServiceProvider listens
// to RouteMatched and appends them); RegistrationEnabled guards the register
// route; OnboardingCompleted is commented out of the PHP kernel and stays
// unwired here too. The provider attaches the auth guard (passport.Auth)
// before RecordAgentAudit and EnforceTokenScopes, the PHP order: the guard
// authenticates the bearer token and short-circuits an invalid one, and the
// two middleware read the guard's user through TokenContext::resolve (the
// framework's auth.User panics on a context no guard has touched). See
// port/packages/auth/deviations.md.

// ---------------------------------------------------------------------------
// StripTokenPrefix
// ---------------------------------------------------------------------------

// bearerPrefixedRe matches an Authorization header carrying a scoped token,
// "Bearer ulams_pat_<jwt>": the PHP StripTokenPrefix's preg_match, the scheme
// case-insensitive, the prefix quoted.
var bearerPrefixedRe = regexp.MustCompile(`(?i)^Bearer\s+` + regexp.QuoteMeta(Prefix) + `(\S+)$`)

// basicRe matches an HTTP Basic Authorization header, the PHP
// StripTokenPrefix's second preg_match.
var basicRe = regexp.MustCompile(`(?i)^Basic\s+(\S+)$`)

// StripTokenPrefix is the Go port of Ulams\Auth\Http\Middleware\StripTokenPrefix.
//
// Scoped tokens are handed out as `ulams_pat_<jwt>` so secret scanners can
// recognise them. Passport only understands the bare JWT, so the prefix is
// removed from the Authorization header before any guard looks at the request
// (global middleware, runs first).
//
// The OData feed (api/reporting/odata*) is read by Excel and Power BI, which
// can only send a user name and a password (HTTP Basic). There the password
// is the token and the user name is ignored: it becomes the bearer token here.
type StripTokenPrefix struct{}

// Handle strips the ulams_pat_ prefix from a bearer token and converts an
// HTTP Basic password that carries the prefix into a bearer token on the
// OData paths.
func (StripTokenPrefix) Handle(r *web.Request, next web.Next) *web.Response {
	header := r.Header.Get("Authorization")
	if header != "" {
		if m := bearerPrefixedRe.FindStringSubmatch(header); m != nil {
			r.Header.Set("Authorization", "Bearer "+m[1])
		} else if r.Is("api/reporting/odata", "api/reporting/odata/*") {
			// The PHP runs the two checks against the original header; a
			// header matches either the Bearer or the Basic pattern, never
			// both, so the else-if is equivalent.
			if m := basicRe.FindStringSubmatch(header); m != nil {
				if password := basicPassword(m[1]); strings.HasPrefix(password, Prefix) {
					r.Header.Set("Authorization", "Bearer "+strings.TrimPrefix(password, Prefix))
				}
			}
		}
	}

	return next(r)
}

// basicPassword decodes an HTTP Basic credential and returns the password
// part, the part after the first colon; "" when the credential does not
// decode or carries no colon, the PHP StripTokenPrefix's base64_decode +
// strpos/substr.
func basicPassword(credential string) string {
	decoded, err := base64.StdEncoding.DecodeString(credential)
	if err != nil {
		return ""
	}

	_, password, found := strings.Cut(string(decoded), ":")
	if !found {
		return ""
	}

	return password
}

// ---------------------------------------------------------------------------
// RegistrationEnabled
// ---------------------------------------------------------------------------

// RegistrationEnabled is the Go port of
// Ulams\Auth\Http\Middleware\RegistrationEnabled: a guest-only guard for the
// register endpoint. The ulams_auth.registration setting must carry the
// enabled value, else the request is refused with a 403.
//
// The PHP reads Config::get('ulams_auth.registration', DISABLED); the
// package's config.php defines the key with the ENABLED default, so the
// effective default is enabled and the middleware refuses only an explicit
// disabled value. The Go Registration() reader answers the same effective
// default.
type RegistrationEnabled struct{}

// Handle answers a 403 while registration is disabled.
func (RegistrationEnabled) Handle(r *web.Request, next web.Next) *web.Response {
	if Registration(r) != SettingEnabled {
		return web.Abort(http.StatusForbidden)
	}

	return next(r)
}

// ---------------------------------------------------------------------------
// OnboardingCompleted
// ---------------------------------------------------------------------------

// onboardingExcept are the URIs reachable while onboarding is not completed,
// the PHP OnboardingCompleted::EXCEPT.
var onboardingExcept = []string{"api/auth/logout", "api/profile/interests"}

// OnboardingCompleted is the Go port of
// Ulams\Auth\Http\Middleware\OnboardingCompleted: a signed-in user whose
// onboarding is not completed is refused everywhere except the EXCEPT URIs.
//
// The middleware is unwired, the way the PHP kernel carries it commented out
// (api/app/Http/Kernel.php); the provider wiring (task 101312) keeps it
// unwired too. See port/packages/auth/deviations.md.
type OnboardingCompleted struct{}

// Handle refuses a user whose onboarding is not completed. The PHP throws
// OnboardingNotCompleted, which the exception handler renders as
// {"error": "Onboarding not completed"} with a 401; the Go middleware answers
// the same body and status.
func (OnboardingCompleted) Handle(r *web.Request, next web.Next) *web.Response {
	user := r.User[models.User]()
	path := strings.TrimLeft(r.URL.Path, "/")

	if user != nil && !user.OnboardingCompleted && !slices.Contains(onboardingExcept, path) {
		return web.JSON(map[string]any{"error": "Onboarding not completed"}).
			WithStatus(http.StatusUnauthorized)
	}

	return next(r)
}
