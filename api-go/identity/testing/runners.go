package identitytest

import (
	"bytes"
	"compress/flate"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/webtest"

	"app/auth"
	"app/identity"
	"app/tenancy"
)

// This file ports the three runner traits the PHP identity feature tests use
// (tests/Support/RunsOidcLogin.php, RunsSamlLogin.php and RunsScim.php): the
// shared login and SCIM request flows. The PHP traits ride the TestCase's
// request helpers; the Go runners carry the test client and the fake identity
// providers and build their own requests.

// ReturnTo is the allow-listed front end return URL the sign-in runners start
// with, the PHP RunsOidcLogin::RETURN_TO constant.
const ReturnTo = "https://app.example.test/auth/sso/callback"

// ScimBase is the SCIM endpoint prefix, the PHP RunsScim::SCIM constant.
const ScimBase = "/api/scim/v2"

// QueryOf answers the query parameters of a URL as a map, the PHP
// RunsOidcLogin::queryOf.
func QueryOf(rawURL string) map[string]string {
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return map[string]string{}
	}

	out := map[string]string{}
	for key, values := range parsed.Query() {
		if len(values) > 0 {
			out[key] = values[0]
		}
	}

	return out
}

// randomString answers n random alphanumeric characters, the PHP
// Str::random.
func randomString(n int) string {
	const letters = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"

	out := make([]byte, n)
	for i := range out {
		out[i] = letters[rand.Intn(len(letters))]
	}

	return string(out)
}

// --- OIDC login ----------------------------------------------------------------

// OidcLogin drives the browser side of an OpenID Connect sign-in against the
// fake provider, the PHP RunsOidcLogin trait.
type OidcLogin struct {
	client   *laraveltest.Client
	idp      *FakeIdp
	verifier string
}

// SignInOptions carries the options of the PHP RunsOidcLogin::signIn.
type SignInOptions struct {
	// Alg, Kid and Secret sign the ID token; they default to RS256, "rsa1"
	// and the fake's key.
	Alg    string
	Kid    string
	Secret *string
	// IDToken replaces the whole ID token when set.
	IDToken *string
	// State overrides the state the callback answers; the default is the one
	// the authorization URL carries.
	State *string
	// Code is the provider code the callback carries; the default "auth-code".
	Code *string
	// Error is the provider error the callback carries.
	Error *string
	// Host is the tenant host the callback rides on.
	Host *string
	// Slug is the provider; the default "acme".
	Slug string
	// StartHost is the tenant host the start request rides on.
	StartHost *string
}

// SignInResult is what the PHP RunsOidcLogin::signIn answers: the callback
// response, the authorization URL's query and the state.
type SignInResult struct {
	Response *webtest.Response
	Auth     map[string]string
	State    string
}

// NewVerifier generates a fresh verifier and answers it, the PHP
// RunsOidcLogin::newVerifier.
func (o *OidcLogin) NewVerifier() string {
	o.verifier = randomString(64)

	return o.verifier
}

// Challenge answers the challenge of the current verifier, the PHP
// RunsOidcLogin::challenge.
func (o *OidcLogin) Challenge() string {
	if o.verifier == "" {
		o.NewVerifier()
	}

	return auth.ChallengeFor(o.verifier)
}

// Start starts a sign-in of slug and answers the redirect to the provider,
// the PHP RunsOidcLogin::start. The query entries the caller carries replace
// the defaults they name.
func (o *OidcLogin) Start(slug string, query map[string]string, host *string) *webtest.Response {
	if slug == "" {
		slug = "acme"
	}

	params := url.Values{}
	params.Set("challenge", o.Challenge())
	params.Set("return_to", ReturnTo)
	for key, value := range query {
		if value != "" {
			params.Set(key, value)
		}
	}

	path := "/api/identity/sso/" + slug + "/start?" + params.Encode()

	return o.client.Do(o.request(http.MethodGet, path, host, nil, ""))
}

// SignIn starts a login and answers the callback as the provider would, the
// PHP RunsOidcLogin::signIn. The claims override the ID token claims; a nil
// claim value removes one.
func (o *OidcLogin) SignIn(claims map[string]any, opts SignInOptions) SignInResult {
	slug := opts.Slug
	if slug == "" {
		slug = "acme"
	}

	started := o.Start(slug, nil, opts.StartHost)
	started.AssertStatus(http.StatusFound)

	authQuery := QueryOf(started.Header.Get("Location"))
	state := authQuery["state"]
	if opts.State != nil {
		state = *opts.State
	}

	idToken := o.idp.IdToken(authQuery["nonce"], claims, opts.Alg, opts.Kid, opts.Secret)
	if opts.IDToken != nil {
		idToken = *opts.IDToken
	}

	o.idp.TokenBody = map[string]any{
		"token_type":   "Bearer",
		"access_token": "access-token-1",
		"id_token":     idToken,
	}

	return SignInResult{
		Response: o.AnswerCallback(slug, state, opts),
		Auth:     authQuery,
		State:    state,
	}
}

// AnswerCallback answers the callback as the provider would and answers the
// response, the PHP RunsOidcLogin::answerCallback.
func (o *OidcLogin) AnswerCallback(slug string, state string, opts SignInOptions) *webtest.Response {
	params := url.Values{}
	if state != "" {
		params.Set("state", state)
	}

	code := "auth-code"
	if opts.Code != nil {
		code = *opts.Code
	}
	if code != "" {
		params.Set("code", code)
	}
	if opts.Error != nil {
		params.Set("error", *opts.Error)
	}

	path := "/api/identity/oidc/" + slug + "/callback?" + params.Encode()

	return o.client.Do(o.request(http.MethodGet, path, opts.Host, nil, ""))
}

// Returned answers the query of the redirect back to the front end, the PHP
// RunsOidcLogin::returned.
func (o *OidcLogin) Returned(res *webtest.Response) map[string]string {
	res.AssertStatus(http.StatusFound)
	res.AssertRedirectContains(ReturnTo)

	return QueryOf(res.Header.Get("Location"))
}

// Exchange redeems a one-time code for a Passport token, the PHP
// RunsOidcLogin::exchange. The verifier defaults to the current one.
func (o *OidcLogin) Exchange(code string, verifier *string, host *string) *webtest.Response {
	useVerifier := o.verifier
	if verifier != nil {
		useVerifier = *verifier
	}

	body := map[string]any{"code": code, "verifier": useVerifier}

	return o.client.Do(o.request(http.MethodPost, "/api/identity/sso/exchange", host, jsonBody(body), "application/json"))
}

// request builds a request to path on the given host.
func (o *OidcLogin) request(method, path string, host *string, body io.Reader, contentType string) *http.Request {
	request := httptest.NewRequest(method, path, body)
	if host != nil {
		request.Host = *host
	}
	request.Header.Set("Accept", "application/json")
	if contentType != "" {
		request.Header.Set("Content-Type", contentType)
	}

	return request
}

// --- SAML login ----------------------------------------------------------------

// AuthnRequest is the AuthnRequest in a redirect to the IdP, the PHP
// RunsSamlLogin::authnRequestOf return array.
type AuthnRequest struct {
	ID     string
	XML    string
	Relay  string
	URL    string
	Params map[string]string
}

// SamlLogin drives the browser side of a SAML sign-in against the fake SAML
// provider, the PHP RunsSamlLogin trait. It needs the OIDC runner's start
// helper, the way the PHP trait needs the OIDC trait's.
type SamlLogin struct {
	client *laraveltest.Client
	idp    *FakeSamlIdp
	oidc   *OidcLogin
	tenant tenancy.Tenant
}

// SamlBase answers the base URL on a host, the PHP RunsSamlLogin::samlBase.
func (s *SamlLogin) SamlBase(host *string) string {
	useHost := "localhost"
	if host != nil {
		useHost = *host
	}

	return "http://" + useHost
}

// AcsUrl answers the assertion consumer service URL of a provider, the PHP
// RunsSamlLogin::acsUrl.
func (s *SamlLogin) AcsUrl(slug string, host *string) string {
	if slug == "" {
		slug = "acme-saml"
	}

	return s.SamlBase(host) + "/api/identity/saml/" + slug + "/acs"
}

// SpEntityId answers the service provider entity id of a provider, the PHP
// RunsSamlLogin::spEntityId.
func (s *SamlLogin) SpEntityId(slug string, host *string) string {
	if slug == "" {
		slug = "acme-saml"
	}

	return s.SamlBase(host) + "/api/identity/saml/" + slug + "/metadata"
}

// AuthnRequestOf answers the AuthnRequest in a redirect to the IdP, the PHP
// RunsSamlLogin::authnRequestOf.
func (s *SamlLogin) AuthnRequestOf(started *webtest.Response) AuthnRequest {
	started.AssertStatus(http.StatusFound)

	location := started.Header.Get("Location")
	params := QueryOf(location)

	xml := ""
	if encoded, ok := params["SAMLRequest"]; ok {
		if raw, err := decodeSamlMessage(encoded); err == nil {
			xml = string(raw)
		}
	}

	id := ""
	if match := regexp.MustCompile(`\bID="([^"]+)"`).FindStringSubmatch(xml); len(match) > 1 {
		id = match[1]
	}

	return AuthnRequest{
		ID:     id,
		XML:    xml,
		Relay:  params["RelayState"],
		URL:    location,
		Params: params,
	}
}

// ResponseFor answers a SAML response addressed to the service provider the
// AuthnRequest started, the PHP RunsSamlLogin::responseFor. The overrides the
// caller carries win over the computed ones.
func (s *SamlLogin) ResponseFor(authn AuthnRequest, overrides ResponseOptions, slug string, host *string) string {
	if overrides.ACS == "" {
		overrides.ACS = s.AcsUrl(slug, host)
	}
	if overrides.SP == "" {
		overrides.SP = s.SpEntityId(slug, host)
	}
	if overrides.RequestID == "" {
		overrides.RequestID = authn.ID
	}

	return s.idp.Response(overrides)
}

// PostAcs posts a SAML response to the assertion consumer service, the PHP
// RunsSamlLogin::postAcs.
func (s *SamlLogin) PostAcs(samlResponse *string, relay *string, slug string, host *string) *webtest.Response {
	if slug == "" {
		slug = "acme-saml"
	}

	form := url.Values{}
	if samlResponse != nil {
		form.Set("SAMLResponse", *samlResponse)
	}
	if relay != nil {
		form.Set("RelayState", *relay)
	}

	path := "/api/identity/saml/" + slug + "/acs"

	return s.client.Do(s.formRequest(http.MethodPost, path, host, form))
}

// SamlSignInOptions carries the options of the PHP RunsSamlLogin::samlSignIn.
type SamlSignInOptions struct {
	Slug    string
	Host    *string
	Relay   *string
	Response *string
}

// SamlSignInResult is what the PHP RunsSamlLogin::samlSignIn answers.
type SamlSignInResult struct {
	Response *webtest.Response
	Authn    AuthnRequest
	Saml     string
}

// SamlSignIn starts a login, answers it as the IdP would and posts the
// response to the ACS, the PHP RunsSamlLogin::samlSignIn.
func (s *SamlLogin) SamlSignIn(overrides ResponseOptions, opts SamlSignInOptions) SamlSignInResult {
	slug := opts.Slug
	if slug == "" {
		slug = "acme-saml"
	}

	started := s.oidc.Start(slug, nil, opts.Host)
	authn := s.AuthnRequestOf(started)

	saml := ""
	if opts.Response != nil {
		saml = *opts.Response
	} else {
		saml = s.ResponseFor(authn, overrides, slug, opts.Host)
	}

	relay := authn.Relay
	if opts.Relay != nil {
		relay = *opts.Relay
	}

	return SamlSignInResult{
		Response: s.PostAcs(&saml, &relay, slug, opts.Host),
		Authn:    authn,
		Saml:     saml,
	}
}

// LastFailure answers the reason the last SAML failure was recorded with, the
// PHP RunsSamlLogin::lastFailure.
func (s *SamlLogin) LastFailure() *string {
	var reason *string

	_ = tenancy.Run(s.client.Context(), s.tenant, func(ctx context.Context) error {
		row, err := model.Query[identity.IdentityAudit]().
			WhereEq("action", "sso.login_failed").
			OrderByDesc("id").
			First(ctx)
		if err != nil {
			return err
		}
		if row.Data != nil {
			if value, ok := row.Data.V["reason"]; ok {
				if text, ok := value.(string); ok {
					reason = &text
				}
			}
		}

		return nil
	})

	return reason
}

// formRequest builds a form-encoded POST to path on the given host.
func (s *SamlLogin) formRequest(method, path string, host *string, form url.Values) *http.Request {
	request := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
	if host != nil {
		request.Host = *host
	}
	request.Header.Set("Accept", "application/json")
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	return request
}

// decodeSamlMessage base64 decodes and inflates a redirect binding message.
func decodeSamlMessage(encoded string) ([]byte, error) {
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		raw, err = base64.RawStdEncoding.DecodeString(encoded)
		if err != nil {
			return nil, err
		}
	}

	body, err := io.ReadAll(flate.NewReader(bytes.NewReader(raw)))
	if err != nil {
		return nil, err
	}

	return body, nil
}

// --- SCIM ------------------------------------------------------------------------

// Scim drives the SCIM server the way an identity provider's provisioning
// client does, the PHP RunsScim trait.
type Scim struct {
	client  *laraveltest.Client
	tenant  tenancy.Tenant
	harness *Harness
	secret  *string
}

// ScimProvider creates an enabled OIDC provider pointed at the fake IdP for
// the SCIM tests, the PHP RunsScim::scimProvider.
func (s *Scim) ScimProvider(t testing.TB) *identity.IdentityProvider {
	return s.harness.Provider(t, nil)
}

// ScimToken issues a SCIM token for the provider and makes it the current
// one, the PHP RunsScim::scimToken.
func (s *Scim) ScimToken(provider *identity.IdentityProvider, name string) string {
	if name == "" {
		name = "Okta"
	}

	var issued auth.IssuedToken
	if err := tenancy.Run(s.client.Context(), s.tenant, func(ctx context.Context) error {
		var err error
		issued, err = identity.NewScimTokenService().Issue(ctx, s.tenant.APIHost, provider, name, 90)

		return err
	}); err != nil {
		panic("issuing the SCIM token: " + err.Error())
	}

	s.secret = &issued.Secret

	return issued.Secret
}

// Scim sends a SCIM request and answers the response, the PHP
// RunsScim::scim. The token defaults to the current one.
func (s *Scim) Scim(method, path string, body any, headers map[string]string, token *string) *webtest.Response {
	useToken := s.secret
	if token != nil {
		useToken = token
	}

	request := httptest.NewRequest(method, ScimBase+path, jsonBody(body))
	request.Host = s.tenant.APIHost
	request.Header.Set("Accept", "application/scim+json")
	if body != nil {
		request.Header.Set("Content-Type", "application/scim+json")
	}
	if useToken != nil {
		request.Header.Set("Authorization", "Bearer "+*useToken)
	}
	for name, value := range headers {
		request.Header.Set(name, value)
	}

	return s.client.Do(request)
}

// UserBody answers a SCIM User document, the PHP RunsScim::userBody. The
// extra entries replace the top-level keys they name.
func (s *Scim) UserBody(userName string, extra map[string]any) map[string]any {
	if userName == "" {
		userName = "ada@example.com"
	}

	body := map[string]any{
		"schemas":    []string{identity.ScimUserSchema},
		"userName":   userName,
		"externalId": "ext-" + userName,
		"name":       map[string]any{"givenName": "Ada", "familyName": "Lovelace"},
		"emails":     []any{map[string]any{"value": userName, "type": "work", "primary": true}},
		"active":     true,
	}
	for key, value := range extra {
		body[key] = value
	}

	return body
}

// CreateScimUser creates a user through POST /Users and answers the created
// document, the PHP RunsScim::createScimUser.
func (s *Scim) CreateScimUser(userName string, extra map[string]any) map[string]any {
	res := s.Scim(http.MethodPost, "/Users", s.UserBody(userName, extra), nil, nil)
	res.AssertStatus(http.StatusCreated)

	return res.JSON[map[string]any]()
}

// GroupBody answers a SCIM Group document, the PHP RunsScim::groupBody.
func (s *Scim) GroupBody(name string, members []string, extra map[string]any) map[string]any {
	if name == "" {
		name = "Nurses"
	}

	memberValues := make([]any, 0, len(members))
	for _, member := range members {
		memberValues = append(memberValues, map[string]any{"value": member})
	}

	body := map[string]any{
		"schemas":     []string{identity.ScimGroupSchema},
		"displayName": name,
		"externalId":  "g-" + name,
		"members":     memberValues,
	}
	for key, value := range extra {
		body[key] = value
	}

	return body
}

// CreateScimGroup creates a group through POST /Groups and answers the
// created document, the PHP RunsScim::createScimGroup.
func (s *Scim) CreateScimGroup(name string, members []string) map[string]any {
	res := s.Scim(http.MethodPost, "/Groups", s.GroupBody(name, members, nil), nil, nil)
	res.AssertStatus(http.StatusCreated)

	return res.JSON[map[string]any]()
}

// PatchBody answers a SCIM PatchOp document, the PHP RunsScim::patchBody.
func (s *Scim) PatchBody(operations []any) map[string]any {
	return map[string]any{
		"schemas":    []string{"urn:ietf:params:scim:api:messages:2.0:PatchOp"},
		"Operations": operations,
	}
}

// jsonBody encodes a value as a JSON request body.
func jsonBody(body any) io.Reader {
	if body == nil {
		return nil
	}

	encoded, err := json.Marshal(body)
	if err != nil {
		panic("encoding the request body: " + err.Error())
	}

	return strings.NewReader(string(encoded))
}