package identity

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/auth"
	"app/compat"
	"app/passport"
)

// This file ports the identity package's SAML service provider endpoints
// (api/packages/identity/src/Http/Controllers/SamlController.php): the SP
// metadata an administrator hands the identity provider, the assertion
// consumer service the browser posts the IdP's response to, single logout
// (an IdP-initiated LogoutRequest or the LogoutResponse to ours) and the call
// that starts a logout from this side.
//
// The SAML core is task 101404 (saml_service.go), SamlLogout is task 101405
// (saml_logout.go) and the SSO login service is task 101406
// (sso_login_service.go); this file only wires them to the HTTP layer, with
// the PHP messages, status codes and headers. The provider rows live in the
// tenant's own database, so every lookup here runs on the request's context
// and another tenant's providers never appear. See
// port/packages/identity/deviations.md.

// acsInput is the form body the IdP's browser POST carries to the assertion
// consumer service: the base64 SAML response and the signed login state this
// service gave the IdP in the AuthnRequest redirect. The PHP controller reads
// both from $request->request; the json tags name the SAML field names.
type acsInput struct {
	SAMLResponse *string `json:"SAMLResponse"`
	RelayState   *string `json:"RelayState"`
}

// logoutInput is the body of the sign-out call: where the browser lands after
// the identity provider logged it out. It is optional — the return URL policy
// defaults it.
type logoutInput struct {
	ReturnTo *string `json:"return_to"`
}

// samlProvider is the Go port of SamlController::provider: the SAML provider
// of a slug, an enabled one only when enabledOnly, or nil when none matches.
// The PHP query filters protocol and, for the endpoints that need it, the
// enabled flag; an OIDC provider under the same slug is not a SAML provider.
func samlProvider(ctx context.Context, slug string, enabledOnly bool) (*IdentityProvider, error) {
	provider, err := model.Query[IdentityProvider]().
		WhereEq("slug", slug).
		WhereEq("protocol", ProtocolSAML).
		WhereEqIf(enabledOnly, "enabled", true).
		First(ctx)
	if err != nil {
		if db.IsNotFound(err) {
			return nil, nil
		}

		return nil, err
	}

	return &provider, nil
}

// tooLarge is the Go port of SamlController::tooLarge: the PHP controller
// refuses a body larger than twice ulams_identity.saml.max_body_bytes before
// it reads it, so an oversized SAML response never reaches the XML parser.
func tooLarge(r *web.Request) bool {
	// A request that does not say its length carries -1; the PHP
	// (int) header read answers 0 for it and neither is over the limit.
	return int(r.ContentLength) > 2*ConfigFrom(r).SAML.MaxBodyBytes
}

// Metadata answers GET api/identity/saml/{slug}/metadata, the Go port of
// SamlController@metadata: the SP metadata document an administrator gives
// the identity provider — the entity id, the assertion consumer service, the
// single logout service and the certificates to import.
//
// The answer is the XML document itself, not a compat envelope, with the
// Content-Type and the no-cache header the PHP response carries. An unknown
// provider, a provider that is not SAML and a provider whose settings cannot
// be built all answer the PHP sendError envelope with the 404 the controller
// maps them to; the second one reports the exception the way report($e) does.
func Metadata(r *web.Request) *web.Response {
	provider, err := samlProvider(r, r.PathValue("slug"), false)
	if err != nil {
		return web.Fail(err)
	}
	if provider == nil {
		return compat.Error(http.StatusNotFound,
			compat.T(r.Context(), "Unknown sign-in provider.", nil), nil)
	}

	xml, err := MetadataXml(r, provider, SamlContextFromRequest(r))
	if err != nil {
		var samlErr *SamlException
		if !errors.As(err, &samlErr) {
			return web.Fail(err)
		}

		// report($e): the misconfiguration is logged, the browser is told the
		// provider is not available.
		slog.ErrorContext(r, "The SAML service provider metadata could not be built.",
			"provider", provider.Slug, "reason", samlErr.Reason, "error", err)

		return compat.Error(http.StatusNotFound,
			compat.T(r.Context(), "The sign-in provider is not available. Try again later.", nil), nil)
	}

	return web.Text(xml).
		WithHeader("Content-Type", "application/samlmetadata+xml; charset=UTF-8").
		WithHeader("Cache-Control", "no-cache")
}

// Acs answers POST api/identity/saml/{slug}/acs, the Go port of
// SamlController@acs: the identity provider's browser POST carries the SAML
// response and the RelayState of the login this service started. The SSO
// login service validates the message, provisions or links the account and
// answers the return URL with the one-time code (or the error reason); the
// browser is redirected there.
//
// An oversized body answers the 413 the PHP controller maps to tooLarge. A
// state that is invalid, expired or already used answers the sendError
// envelope with the 400: without a valid state there is no trusted place to
// send the browser to.
func Acs(r *web.Request) *web.Response {
	if tooLarge(r) {
		return compat.Error(http.StatusRequestEntityTooLarge,
			compat.T(r.Context(), "The request is too large.", nil), nil)
	}

	form, err := r.Bind[acsInput]()
	if err != nil {
		return web.Fail(err)
	}

	redirectURL, err := HandleSamlAcs(r, r.PathValue("slug"), SamlContextFromRequest(r), form.RelayState, form.SAMLResponse)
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

// Slo answers GET and POST api/identity/saml/{slug}/slo, the Go port of
// SamlController@slo: the single logout service of the redirect and the POST
// bindings. An IdP-initiated LogoutRequest ends the local sessions and
// redirects the browser to the IdP with our LogoutResponse; the LogoutResponse
// to a request we sent ends the IdP session and sends the browser to the
// return URL the session recorded.
//
// An unknown provider or a non-SAML one answers the 404; an oversized body the
// 413. A message that is not valid answers the 400, and the failure is audited
// unless it is garbage anybody can send (a bad encoding, an oversized body, a
// doctype, malformed XML or a message that parsed and failed nothing in
// particular) — the PHP controller spares those rows the same way.
func Slo(r *web.Request) *web.Response {
	provider, err := samlProvider(r, r.PathValue("slug"), true)
	if err != nil {
		return web.Fail(err)
	}
	if provider == nil {
		return compat.Error(http.StatusNotFound,
			compat.T(r.Context(), "Unknown sign-in provider.", nil), nil)
	}
	if tooLarge(r) {
		return compat.Error(http.StatusRequestEntityTooLarge,
			compat.T(r.Context(), "The request is too large.", nil), nil)
	}

	result, err := HandleLogout(r, provider, SamlContextFromRequest(r), r)
	if err != nil {
		var samlErr *SamlException
		if !errors.As(err, &samlErr) {
			return web.Fail(err)
		}

		switch samlErr.Reason {
		case SamlBadEncoding, SamlTooLarge, SamlDoctype, SamlInvalidXML, SamlInvalid:
			// garbage anybody can send is not worth a row
		default:
			if _, auditErr := Record(r, "saml.logout_failed", AuditContext{
				Actor:      ptr(ActorIdp),
				ProviderID: &provider.ID,
				Data:       map[string]any{"reason": samlErr.Reason},
			}); auditErr != nil {
				slog.ErrorContext(r, "The SAML logout audit row could not be written.", "error", auditErr)
			}
		}

		return compat.Error(http.StatusBadRequest,
			compat.T(r.Context(), "The logout message is not valid.", nil), nil)
	}

	if _, auditErr := Record(r, "saml.logout", AuditContext{
		Actor:      ptr(ActorIdp),
		ProviderID: &provider.ID,
		Data:       map[string]any{"kind": result.Kind, "revoked": result.Revoked},
	}); auditErr != nil {
		slog.ErrorContext(r, "The SAML logout audit row could not be written.", "error", auditErr)
	}

	if result.Redirect == nil {
		// The IdP has no logout response endpoint: nothing to send the browser
		// to, the PHP sendSuccess body.
		return compat.OK(nil, compat.T(r.Context(), "Logged out.", nil))
	}

	return web.Redirect(*result.Redirect).
		WithHeader("Cache-Control", "no-store").
		WithHeader("Referrer-Policy", "no-referrer")
}

// logoutResource is the data shape of the PHP logout()'s sendResponse: the
// signed LogoutRequest URL to send the browser to, or null when this login did
// not come from the provider or it has no single logout.
type logoutResource struct {
	RedirectURL *string `json:"redirect_url"`
}

// Logout answers POST api/identity/saml/{slug}/logout, the Go port of
// SamlController@logout: it starts the SP-initiated single logout. The return
// URL is defaulted and allow-listed; the current token's session ends and the
// token itself is revoked whatever the identity provider does, so a failed
// LogoutRequest still signs the user out here. The answer carries the
// redirect_url the browser follows, or null.
//
// An unknown provider or a non-SAML one answers the 404; a return URL this
// academy does not allow answers the 422 the InvalidReturnUrlException maps
// to.
func Logout(r *web.Request) *web.Response {
	provider, err := samlProvider(r, r.PathValue("slug"), true)
	if err != nil {
		return web.Fail(err)
	}
	if provider == nil {
		return compat.Error(http.StatusNotFound,
			compat.T(r.Context(), "Unknown sign-in provider.", nil), nil)
	}

	form, err := r.Bind[logoutInput]()
	if err != nil {
		return web.Fail(err)
	}

	returnTo := ""
	if form.ReturnTo != nil && *form.ReturnTo != "" {
		returnTo = *form.ReturnTo
	}

	policy := auth.NewReturnUrlPolicy(r)
	if returnTo == "" {
		returnTo = policy.Default(r)
	}
	if !policy.IsAllowed(returnTo) {
		return compat.Error(http.StatusUnprocessableEntity,
			auth.NewInvalidReturnUrlError().Error(), nil)
	}

	var redirectURL *string
	if jti := bearerTokenID(r); jti != "" {
		built, err := InitiateLogout(r, provider, SamlContextFromRequest(r), jti, returnTo)
		if err != nil {
			var samlErr *SamlException
			if !errors.As(err, &samlErr) {
				return web.Fail(err)
			}

			// report($e): the logout request could not be built; the token is
			// revoked below and the browser is told the user is logged out.
			slog.ErrorContext(r, "The SAML logout request could not be built.",
				"provider", provider.Slug, "reason", samlErr.Reason, "error", err)
		} else {
			redirectURL = built
		}

		// $token->revoke(): the PHP revokes the token whatever the outcome.
		if err := passport.Revoke(r, jti); err != nil {
			return web.Fail(err)
		}
	}

	return compat.OK(logoutResource{RedirectURL: redirectURL},
		compat.T(r.Context(), "Logged out.", nil)).
		WithHeader("Cache-Control", "no-store")
}

// bearerTokenID reads the jti claim of the request's bearer token, the id of
// the oauth_access_tokens row the PHP $request->user()->token() names. The
// auth package carries the same helper unexported (auth.jwtClaim), so this
// reads the claim the same way: the token is base64url-encoded JSON in three
// dot-separated parts and the signature is already verified by the guard.
func bearerTokenID(r *web.Request) string {
	parts := strings.Split(r.BearerToken(), ".")
	if len(parts) != 3 {
		return ""
	}

	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return ""
	}

	var claims struct {
		Jti string `json:"jti"`
	}
	if err := json.Unmarshal(payload, &claims); err != nil {
		return ""
	}

	return claims.Jti
}