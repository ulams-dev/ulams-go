package identity

import (
	"errors"
	"net/http"
	"time"

	"go.laravel.com/model"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/auth"
	"app/compat"
)

// This file ports the identity package's public sign-in handlers
// (api/packages/identity/src/Http/Controllers/SsoController.php): the
// provider list, the sign-in start, the OIDC callback and the one-time code
// exchange. Each handler is a func(r *web.Request) *web.Response the routes
// register (routes.go); the responses go through the compat envelopes with
// the PHP messages and status codes. The SSO login service is task 101406
// (sso_login_service.go); this file only wires it to the HTTP layer. See
// port/packages/identity/deviations.md.

// providerSummary is the data shape the PHP providers() maps each enabled
// provider to: the slug, the name and the protocol, nothing else — the
// client secrets and the settings never reach the login page.
type providerSummary struct {
	Slug     string `json:"slug"`
	Name     string `json:"name"`
	Protocol string `json:"protocol"`
}

// loginResource is the data shape of the PHP exchange()'s LoginResource: the
// access token and its expiry. It mirrors the auth package's loginResource
// (api-go/auth/resources.go), which is unexported there; the two carry the
// same JSON.
type loginResource struct {
	Token     string     `json:"token"`
	ExpiresAt *time.Time `json:"expires_at"`
}

// Providers answers GET api/identity/providers, the Go port of
// SsoController@providers: the enabled providers of the tenant, both
// protocols, ordered by name, each reduced to its slug, name and protocol.
// The provider rows live in the tenant's own database, so another tenant's
// providers never appear here.
func Providers(r *web.Request) *web.Response {
	rows, err := model.Query[IdentityProvider]().
		WhereEq("enabled", true).
		WhereIn("protocol", []string{ProtocolOIDC, ProtocolSAML}).
		OrderBy("name").
		Get(r)
	if err != nil {
		return web.Fail(err)
	}

	summaries := make([]providerSummary, 0, len(rows))
	for _, row := range rows {
		summaries = append(summaries, providerSummary{
			Slug:     row.Slug,
			Name:     row.Name,
			Protocol: row.Protocol,
		})
	}

	// The PHP sendResponse carries the empty default message.
	return compat.OK(summaries, "")
}

// Start answers GET api/identity/sso/{slug}/start, the Go port of
// SsoController@start: it starts the OIDC or SAML sign-in through the SSO
// login service and redirects the browser to the provider's authorization
// endpoint (OIDC) or single sign-on URL (SAML). An unknown or disabled
// provider answers the PHP sendError envelope with the 404 it maps to; a
// refused return URL or a missing challenge answers the 422 the PHP
// controller maps the InvalidReturnUrlException and the
// InvalidArgumentException to; an unreachable or misconfigured provider
// answers the 502 the PHP controller maps the OidcException and the
// SamlException to.
func Start(r *web.Request) *web.Response {
	slug := r.PathValue("slug")

	provider, err := EnabledProviderBySlug(r, slug)
	if err != nil {
		return web.Fail(err)
	}
	if provider == nil {
		return compat.Error(http.StatusNotFound,
			compat.T(r.Context(), "Unknown sign-in provider.", nil), nil)
	}

	query := r.URL.Query()
	var returnTo, challenge *string
	if v, ok := query["return_to"]; ok && len(v) > 0 {
		returnTo = &v[0]
	}
	if v, ok := query["challenge"]; ok && len(v) > 0 {
		challenge = &v[0]
	}

	var redirectURL string
	if provider.Protocol == ProtocolSAML {
		redirectURL, err = StartSamlLogin(r, provider, SamlContextFromRequest(r), returnTo, challenge)
	} else {
		// The PHP controller builds the callback URL from the request's
		// scheme and host: getSchemeAndHttpHost() . '/api/identity/oidc/' .
		// slug . '/callback'. The host the state binds to is the request
		// host without its port, getHost().
		scheme := "http"
		if r.IsSecure() {
			scheme = "https"
		}
		callback := scheme + "://" + r.Host + "/api/identity/oidc/" + provider.Slug + "/callback"
		redirectURL, err = StartOidcLogin(r, provider, r.Hostname(), callback, returnTo, challenge)
	}
	if err != nil {
		var invalidReturn *auth.InvalidReturnUrlError
		var oidcErr *OidcException
		var samlErr *SamlException
		switch {
		case errors.As(err, &invalidReturn):
			return compat.Error(invalidReturn.Status, invalidReturn.Message, nil)
		case errors.As(err, &oidcErr):
			// The PHP controller reports the exception before answering
			// the 502 (SsoController@start), which logs its message.
			r.Report(oidcErr)
			return compat.Error(http.StatusBadGateway,
				compat.T(r.Context(), "The sign-in provider is not available. Try again later.", nil), nil)
		case errors.As(err, &samlErr):
			r.Report(samlErr)
			return compat.Error(http.StatusBadGateway,
				compat.T(r.Context(), "The sign-in provider is not available. Try again later.", nil), nil)
		default:
			// The PHP controller catches the InvalidArgumentException the
			// service throws for a missing or malformed challenge and answers
			// its message with the 422.
			return compat.Error(http.StatusUnprocessableEntity, err.Error(), nil)
		}
	}

	return web.Redirect(redirectURL).
		WithHeader("Cache-Control", "no-store").
		WithHeader("Referrer-Policy", "no-referrer")
}

// Callback answers GET api/identity/oidc/{slug}/callback, the Go port of
// SsoController@callback: it hands the signed state, the provider's code and
// the provider error to the SSO login service, which finishes the sign-in
// and answers the allow-listed return URL with the one-time code (or the
// error reason). A state that cannot be consumed answers the PHP controller's
// sendError envelope with the 400 it maps the LoginHandoffException to;
// without a valid state there is no trusted place to send the browser to.
func Callback(r *web.Request) *web.Response {
	slug := r.PathValue("slug")
	query := r.URL.Query()

	var state, code, providerError *string
	if v, ok := query["state"]; ok && len(v) > 0 {
		state = &v[0]
	}
	if v, ok := query["code"]; ok && len(v) > 0 {
		code = &v[0]
	}
	if v, ok := query["error"]; ok && len(v) > 0 {
		providerError = &v[0]
	}

	redirectURL, err := HandleOidcCallback(r, slug, state, code, providerError, r.Hostname())
	if err != nil {
		var handoffErr *auth.LoginHandoffError
		if errors.As(err, &handoffErr) {
			return compat.Error(http.StatusBadRequest,
				compat.T(r.Context(), "The login attempt is invalid or has expired. Start again.", nil), nil)
		}

		return web.Fail(err)
	}

	return web.Redirect(redirectURL).
		WithHeader("Cache-Control", "no-store").
		WithHeader("Referrer-Policy", "no-referrer")
}

// ExchangeInput is the input the PHP exchange() validates into: the
// redemption of the one-time code together with the verifier of the browser
// that started the login.
type ExchangeInput struct {
	Code     string `json:"code"`
	Verifier string `json:"verifier"`
}

// Rules validates the input the way the PHP request->validate does: the code
// a required string of at most 128 characters, the verifier a required string
// of at most 256 characters.
func (f *ExchangeInput) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Code, rule.Required, rule.String, rule.Max(128)),
		rule.Field(&f.Verifier, rule.Required, rule.String, rule.Max(256)),
	)
}

// Exchange answers POST api/identity/sso/exchange, the Go port of
// SsoController@exchange: it redeems the one-time code for a Passport token
// through the SSO login service. A code the service refuses answers the PHP
// controller's sendError envelope with the 400 it maps the
// LoginHandoffException to. A successful login answers the Passport token
// behind the login resource, with the no-store cache header the PHP response
// carries.
func Exchange(r *web.Request) *web.Response {
	form, err := r.Validate[ExchangeInput]()
	if err != nil {
		return web.Fail(err)
	}

	issued, err := ExchangeLoginCode(r, form.Code, form.Verifier, r.Hostname())
	if err != nil {
		var handoffErr *auth.LoginHandoffError
		if errors.As(err, &handoffErr) {
			return compat.Error(http.StatusBadRequest,
				compat.T(r.Context(), "The login code is invalid or has expired. Start again.", nil), nil)
		}

		return web.Fail(err)
	}

	return compat.OK(loginResource{
		Token:     issued.Token,
		ExpiresAt: issued.AccessToken.ExpiresAt,
	}, compat.T(r.Context(), "Login successful", nil)).
		WithHeader("Cache-Control", "no-store")
}