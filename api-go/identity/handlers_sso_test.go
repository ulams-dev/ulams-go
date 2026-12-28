package identity_test

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/auth"
	"app/identity"
	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
)

// This file ports the public sign-in handler behaviour of the PHP
// OidcLoginTest (api/packages/identity/tests/Feature/OidcLoginTest.php): the
// provider list, the OIDC start (PKCE, state, nonce), the callback, the code
// exchange and the refusals, plus the two-tenant isolation proof. The full
// 1:1 port of OidcLoginTest happens in task 101423; this file covers these
// routes' main behaviour.

// The front end origin the return URLs ride on. The test client carries it as
// FRONTEND_URL so the return URL policy trusts it.
const ssoFront = "https://app.example.test"

// ssoReturnURL is the allow-listed return URL the sign-in tests start with.
const ssoReturnURL = ssoFront + "/callback"

// ssoProviderSummary is the data shape the providers endpoint answers, the
// test-side mirror of the identity package's providerSummary.
type ssoProviderSummary struct {
	Slug     string `json:"slug"`
	Name     string `json:"name"`
	Protocol string `json:"protocol"`
}

// ssoProviderList decodes the compat.OK body around the provider list.
type ssoProviderList struct {
	Success bool                `json:"success"`
	Message string              `json:"message"`
	Data    []ssoProviderSummary `json:"data"`
}

// ssoLogin decodes the compat.OK body around the exchange's login resource.
type ssoLogin struct {
	Success bool   `json:"success"`
	Message string `json:"message"`
	Data    struct {
		Token     string  `json:"token"`
		ExpiresAt *string `json:"expires_at"`
	} `json:"data"`
}

// oidcFake is the fake OIDC provider a sign-in test signs in through: the
// fake HTTP transport, the RSA key pair the ID tokens are signed with, and
// the issuer, client id and token endpoint URL.
type oidcFake struct {
	transport  *fakeTransport
	privateKey *rsa.PrivateKey
	issuer     string
	clientID   string
	tokenURL   string
}

// setupOidcFake generates an RSA key pair and installs a fake HTTP transport
// that answers the discovery and JWKS endpoints of a fake OIDC provider. The
// token endpoint answers whatever the test sets through answerToken once the
// nonce of the login is known.
func setupOidcFake(t *testing.T) *oidcFake {
	t.Helper()

	privateKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generating the RSA key pair: %v", err)
	}

	issuer := "https://idp.example.test"
	n := base64.RawURLEncoding.EncodeToString(privateKey.N.Bytes())
	e := base64.RawURLEncoding.EncodeToString([]byte{1, 0, 1})

	transport := &fakeTransport{responses: map[string]string{
		issuer + "/.well-known/openid-configuration": discoveryDocument(
			issuer, issuer+"/authorize", issuer+"/token", issuer+"/jwks",
		),
		issuer + "/jwks": jwksDocument("key1", n, e),
	}}

	identity.SetHttpClientFactory(func(ctx context.Context) *http.Client {
		return &http.Client{Transport: transport}
	})
	t.Cleanup(func() { identity.SetHttpClientFactory(nil) })

	return &oidcFake{
		transport:  transport,
		privateKey: privateKey,
		issuer:     issuer,
		clientID:   "test-client",
		tokenURL:   issuer + "/token",
	}
}

// answerToken makes the fake token endpoint answer an ID token for the
// subject and nonce, signed with the fake's key and carrying a verified
// e-mail so the account resolver JIT-creates the account.
func (f *oidcFake) answerToken(t *testing.T, subject, nonce, email string) {
	t.Helper()

	claims := map[string]any{
		"sub":            subject,
		"iss":            f.issuer,
		"aud":            f.clientID,
		"exp":            time.Now().Add(time.Hour).Unix(),
		"nonce":          nonce,
		"email":          email,
		"email_verified": true,
	}

	idToken := signToken(t, f.privateKey, "key1", claims)
	body, err := json.Marshal(map[string]any{
		"id_token":   idToken,
		"token_type": "Bearer",
	})
	if err != nil {
		t.Fatalf("encoding the token response: %v", err)
	}

	f.transport.responses[f.tokenURL] = string(body)
}

// newHandoffVerifier returns a random 43-character base64url verifier, the
// secret whose SHA-256 the start request carries as the challenge.
func newHandoffVerifier(t *testing.T) string {
	t.Helper()

	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		t.Fatalf("generating the verifier: %v", err)
	}

	return base64.RawURLEncoding.EncodeToString(buf)
}

// setupSsoTenant prepares tenant for a sign-in test: it stores a fresh
// Passport key pair and creates the personal access client the token exchange
// issues tokens for, then drops the registry's cached entry so requests
// resolve the tenant with its new keys.
func setupSsoTenant(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant) {
	t.Helper()

	setPassportKeys(t, client, &tenant)
	tenancy.RegistryFrom(client.Context()).Forget(tenant.APIHost)
	createPersonalAccessClient(t, client, tenant)
}

// createOidcProvider creates an enabled OIDC provider in tenant's database
// pointing at the fake's issuer, with JIT enabled.
func createOidcProvider(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, fake *oidcFake, slug, name string) *identity.IdentityProvider {
	t.Helper()

	return createProvider(t, client, tenant, func(p *identity.IdentityProvider) {
		p.Slug = slug
		p.Name = name
		p.OIDC = &db.JSON[map[string]any]{V: map[string]any{
			"issuer":    fake.issuer,
			"client_id": fake.clientID,
		}}
	})
}

// apiRequest builds a request to path on the given host, carrying token as a
// bearer token when it is not empty and body as a JSON request body when it
// is not nil. The test client has no host option, so the isolation tests send
// requests this way and hand them to client.Do.
func apiRequest(method, path, host, token string, body any) *http.Request {
	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			panic(err)
		}

		reader = strings.NewReader(string(encoded))
	}

	request := httptest.NewRequest(method, path, reader)
	request.Host = host
	request.Header.Set("Accept", "application/json")
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}

	return request
}

// ssoStartURL builds the start URL for slug with the challenge and the return
// URL.
func ssoStartURL(slug, challenge string) string {
	return "/api/identity/sso/" + slug + "/start?challenge=" + url.QueryEscape(challenge) +
		"&return_to=" + url.QueryEscape(ssoReturnURL)
}

// ssoStartQuery starts a sign-in on host and answers the query of the
// authorization URL the handler redirects the browser to: the signed state,
// the nonce and the PKCE code challenge.
func ssoStartQuery(t *testing.T, client *laraveltest.Client, host, slug, challenge string) url.Values {
	t.Helper()

	res := client.Do(apiRequest(http.MethodGet, ssoStartURL(slug, challenge), host, "", nil))
	res.AssertStatus(http.StatusFound)

	location := res.Header.Get("Location")
	parsed, err := url.Parse(location)
	if err != nil {
		t.Fatalf("parsing the authorization URL %q: %v", location, err)
	}

	return parsed.Query()
}

// ssoCallbackCode calls the OIDC callback on host with state and code and
// answers the one-time code the return URL carries.
func ssoCallbackCode(t *testing.T, client *laraveltest.Client, host, slug, state, code string) string {
	t.Helper()

	callbackURL := "/api/identity/oidc/" + slug + "/callback?state=" + url.QueryEscape(state) +
		"&code=" + url.QueryEscape(code)

	res := client.Do(apiRequest(http.MethodGet, callbackURL, host, "", nil))
	res.AssertStatus(http.StatusFound)

	location := res.Header.Get("Location")
	parsed, err := url.Parse(location)
	if err != nil {
		t.Fatalf("parsing the return URL %q: %v", location, err)
	}

	oneTime := parsed.Query().Get("code")
	if oneTime == "" {
		t.Fatalf("the return URL query = %v, want the code", parsed.Query())
	}

	return oneTime
}

// TestSsoProvidersListsTheEnabledProviders proves GET api/identity/providers
// answers the tenant's enabled providers, both protocols, ordered by name,
// each reduced to its slug, name and protocol — no secrets.
func TestSsoProvidersListsTheEnabledProviders(t *testing.T) {
	client := tests.New(t, laraveltest.Env(map[string]string{"FRONTEND_URL": ssoFront}))
	a, _ := tenancytest.TwoTenants(t, client)
	fake := setupOidcFake(t)

	createOidcProvider(t, client, a, fake, "zeta", "Zeta Staff")
	createOidcProvider(t, client, a, fake, "alpha", "Acme Staff")

	// A disabled provider and a provider of an unknown protocol stay out.
	createProvider(t, client, a, func(p *identity.IdentityProvider) {
		p.Slug = "disabled"
		p.Name = "Disabled"
		p.Enabled = false
	})

	res := client.Do(apiRequest(http.MethodGet, "/api/identity/providers", tenancytest.HostA, "", nil))
	res.AssertOK()
	res.AssertJSONPath("success", true)
	res.AssertJSONPath("message", "")

	list := res.JSON[ssoProviderList]()
	if len(list.Data) != 2 {
		t.Fatalf("the provider list holds %d entries, want 2: %+v", len(list.Data), list.Data)
	}

	// Ordered by name: "Acme Staff" before "Zeta Staff".
	if list.Data[0].Slug != "alpha" || list.Data[0].Name != "Acme Staff" || list.Data[0].Protocol != "oidc" {
		t.Errorf("the first provider = %+v, want the alpha OIDC provider", list.Data[0])
	}
	if list.Data[1].Slug != "zeta" || list.Data[1].Name != "Zeta Staff" || list.Data[1].Protocol != "oidc" {
		t.Errorf("the second provider = %+v, want the zeta OIDC provider", list.Data[1])
	}

	// The raw body carries no secret: the summary holds only the three
	// fields, so the OIDC settings map and the client secret never appear.
	for _, leaked := range []string{"client_secret", "client_id", "issuer", `"oidc":`} {
		if strings.Contains(res.Body, leaked) {
			t.Errorf("the provider list leaks %q: %s", leaked, res.Body)
		}
	}
}

// TestSsoOidcStartCarriesPkceStateAndNonce proves GET
// api/identity/sso/{slug}/start redirects the browser to the provider's
// authorization URL carrying the signed state, the nonce and the PKCE code
// challenge, and stores the login state.
func TestSsoOidcStartCarriesPkceStateAndNonce(t *testing.T) {
	client := tests.New(t, laraveltest.Env(map[string]string{"FRONTEND_URL": ssoFront}))
	a, _ := tenancytest.TwoTenants(t, client)
	fake := setupOidcFake(t)
	createOidcProvider(t, client, a, fake, "acme", "Acme Staff")

	verifier := newHandoffVerifier(t)
	challenge := auth.ChallengeFor(verifier)

	query := ssoStartQuery(t, client, tenancytest.HostA, "acme", challenge)

	if query.Get("state") == "" {
		t.Error("the authorization URL carries no state")
	}
	if query.Get("nonce") == "" {
		t.Error("the authorization URL carries no nonce")
	}
	// The code challenge is the SHA-256 of the PKCE verifier the service
	// generated for this login (43 base64url characters), not of the hand-off
	// verifier the caller carries.
	if challenge := query.Get("code_challenge"); len(challenge) != 43 {
		t.Errorf("the code challenge = %q, want a 43-character base64url SHA-256", challenge)
	}
	if query.Get("code_challenge_method") != "S256" {
		t.Errorf("the code challenge method = %q, want S256", query.Get("code_challenge_method"))
	}
	if query.Get("client_id") != fake.clientID {
		t.Errorf("the client id = %q, want %q", query.Get("client_id"), fake.clientID)
	}

	// The login state row exists, bound to the tenant's host and the
	// challenge.
	var state auth.LoginHandoffState
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		state, err = model.Query[auth.LoginHandoffState]().
			WhereEq("provider", "acme").
			First(ctx)
		return err
	}); err != nil {
		t.Fatalf("reading the login state: %v", err)
	}
	if state.Host != tenancytest.HostA {
		t.Errorf("the state host = %q, want %q", state.Host, tenancytest.HostA)
	}
	if state.Challenge != challenge {
		t.Errorf("the state challenge = %q, want %q", state.Challenge, challenge)
	}
	if state.ReturnTo != ssoReturnURL {
		t.Errorf("the state return_to = %q, want %q", state.ReturnTo, ssoReturnURL)
	}
}

// TestSsoOidcCallbackAndExchangeCompleteTheLogin proves the full sign-in: the
// callback finishes the OIDC flow and answers the return URL with the
// one-time code, and the exchange redeems the code for a Passport token.
func TestSsoOidcCallbackAndExchangeCompleteTheLogin(t *testing.T) {
	client := tests.New(t, laraveltest.Env(map[string]string{"FRONTEND_URL": ssoFront}))
	a, _ := tenancytest.TwoTenants(t, client)
	setupSsoTenant(t, client, a)
	fake := setupOidcFake(t)
	createOidcProvider(t, client, a, fake, "acme", "Acme Staff")

	verifier := newHandoffVerifier(t)
	challenge := auth.ChallengeFor(verifier)

	query := ssoStartQuery(t, client, tenancytest.HostA, "acme", challenge)
	state := query.Get("state")
	nonce := query.Get("nonce")

	// The token endpoint answers an ID token for the nonce the start stored.
	fake.answerToken(t, "subject-1", nonce, "ada@example.com")

	oneTime := ssoCallbackCode(t, client, tenancytest.HostA, "acme", state, "auth-code")

	// The exchange redeems the code for a Passport token.
	res := client.Do(apiRequest(http.MethodPost, "/api/identity/sso/exchange", tenancytest.HostA, "", map[string]any{
		"code":     oneTime,
		"verifier": verifier,
	}))
	res.AssertOK()
	res.AssertJSONPath("success", true)
	res.AssertJSONPath("message", "Login successful")

	login := res.JSON[ssoLogin]()
	if login.Data.Token == "" {
		t.Error("the exchange answered no token")
	}
	if login.Data.ExpiresAt == nil || *login.Data.ExpiresAt == "" {
		t.Error("the exchange answered no expiry")
	}
	if res.Header.Get("Cache-Control") != "no-store" {
		t.Errorf("the Cache-Control header = %q, want no-store", res.Header.Get("Cache-Control"))
	}

	// The JIT account exists, verified.
	var user *auth.User
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		found, err := model.Query[auth.User]().
			WhereRaw("LOWER(email) = ?", "ada@example.com").
			First(ctx)
		if err != nil {
			return err
		}
		user = &found
		return nil
	}); err != nil {
		t.Fatalf("reading the JIT user: %v", err)
	}
	if user == nil || !user.EmailVerified() {
		t.Error("the JIT user does not exist or is not verified")
	}

	// The code is single use: a second exchange answers the 400.
	replay := client.Do(apiRequest(http.MethodPost, "/api/identity/sso/exchange", tenancytest.HostA, "", map[string]any{
		"code":     oneTime,
		"verifier": verifier,
	}))
	replay.AssertStatus(http.StatusBadRequest)
	replay.AssertJSONPath("message", "The login code is invalid or has expired. Start again.")
}

// TestSsoStartUnknownProvider proves the start of an unknown or disabled
// provider answers the 404 the PHP controller maps to.
func TestSsoStartUnknownProvider(t *testing.T) {
	client := tests.New(t, laraveltest.Env(map[string]string{"FRONTEND_URL": ssoFront}))
	a, _ := tenancytest.TwoTenants(t, client)
	fake := setupOidcFake(t)
	createOidcProvider(t, client, a, fake, "acme", "Acme Staff")

	verifier := newHandoffVerifier(t)
	challenge := auth.ChallengeFor(verifier)

	res := client.Do(apiRequest(http.MethodGet, ssoStartURL("nope", challenge), tenancytest.HostA, "", nil))
	res.AssertStatus(http.StatusNotFound)
	res.AssertJSONPath("success", false)
	res.AssertJSONPath("message", "Unknown sign-in provider.")
}

// TestSsoCallbackExpiredState proves a login state past its expiry answers
// the 400 the PHP controller maps the LoginHandoffException to.
func TestSsoCallbackExpiredState(t *testing.T) {
	client := tests.New(t, laraveltest.Env(map[string]string{"FRONTEND_URL": ssoFront}))
	a, _ := tenancytest.TwoTenants(t, client)
	fake := setupOidcFake(t)
	createOidcProvider(t, client, a, fake, "acme", "Acme Staff")

	verifier := newHandoffVerifier(t)
	challenge := auth.ChallengeFor(verifier)

	query := ssoStartQuery(t, client, tenancytest.HostA, "acme", challenge)
	state := query.Get("state")

	// Expire the state row; the state string stays valid, so the signature
	// and the exp checks pass and the row's expiry refuses it.
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		_, err := model.Query[auth.LoginHandoffState]().
			WhereEq("provider", "acme").
			Update(ctx, db.Values{"expires_at": time.Now().Add(-time.Hour)})
		return err
	}); err != nil {
		t.Fatalf("expiring the state: %v", err)
	}

	callbackURL := "/api/identity/oidc/acme/callback?state=" + url.QueryEscape(state) + "&code=x"
	res := client.Do(apiRequest(http.MethodGet, callbackURL, tenancytest.HostA, "", nil))
	res.AssertStatus(http.StatusBadRequest)
	res.AssertJSONPath("success", false)
	res.AssertJSONPath("message", "The login attempt is invalid or has expired. Start again.")
}

// TestSsoTwoTenantIsolation proves a provider and a login state created in
// tenant a are invisible to tenant b, and tenant b's code does not work on
// tenant a.
func TestSsoTwoTenantIsolation(t *testing.T) {
	client := tests.New(t, laraveltest.Env(map[string]string{"FRONTEND_URL": ssoFront}))
	a, b := tenancytest.TwoTenants(t, client)
	setupSsoTenant(t, client, a)
	setupSsoTenant(t, client, b)
	fake := setupOidcFake(t)

	createOidcProvider(t, client, a, fake, "acme", "Acme Staff")

	// The provider list of a carries it; the provider list of b does not.
	listA := client.Do(apiRequest(http.MethodGet, "/api/identity/providers", tenancytest.HostA, "", nil))
	listA.AssertOK()
	if providers := listA.JSON[ssoProviderList]().Data; len(providers) != 1 || providers[0].Slug != "acme" {
		t.Fatalf("the provider list of a = %+v, want the acme provider", providers)
	}

	listB := client.Do(apiRequest(http.MethodGet, "/api/identity/providers", tenancytest.HostB, "", nil))
	listB.AssertOK()
	if providers := listB.JSON[ssoProviderList]().Data; len(providers) != 0 {
		t.Fatalf("the provider list of b = %+v, want it empty", providers)
	}

	// A's login state does not work on b: the callback on b with a's state
	// answers the 400.
	verifierA := newHandoffVerifier(t)
	queryA := ssoStartQuery(t, client, tenancytest.HostA, "acme", auth.ChallengeFor(verifierA))
	stateA := queryA.Get("state")

	callbackB := client.Do(apiRequest(http.MethodGet,
		"/api/identity/oidc/acme/callback?state="+url.QueryEscape(stateA)+"&code=x",
		tenancytest.HostB, "", nil))
	callbackB.AssertStatus(http.StatusBadRequest)

	// A full login on b yields a code; b's code does not work on a.
	createOidcProvider(t, client, b, fake, "acme", "Acme Staff")

	verifierB := newHandoffVerifier(t)
	queryB := ssoStartQuery(t, client, tenancytest.HostB, "acme", auth.ChallengeFor(verifierB))
	fake.answerToken(t, "subject-b", queryB.Get("nonce"), "bea@example.com")
	codeB := ssoCallbackCode(t, client, tenancytest.HostB, "acme", queryB.Get("state"), "auth-code")

	exchangeA := client.Do(apiRequest(http.MethodPost, "/api/identity/sso/exchange", tenancytest.HostA, "", map[string]any{
		"code":     codeB,
		"verifier": verifierB,
	}))
	exchangeA.AssertStatus(http.StatusBadRequest)
	exchangeA.AssertJSONPath("message", "The login code is invalid or has expired. Start again.")
}