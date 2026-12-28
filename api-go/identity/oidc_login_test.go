package identity_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/webtest"

	"app/auth"
	"app/identity"
	identitytest "app/identity/testing"
	"app/permissions"
	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
)

// This file ports the PHP OidcLoginTest
// (api/packages/identity/tests/Feature/OidcLoginTest.php): the OpenID
// Connect sign-in over the harness — the start (PKCE, state, nonce), the
// callback, the one-time code, the code exchange, the JIT account, the token
// request auth styles, the userinfo merge, the role defaults and the error
// handling. The IdP HTTP is faked in memory by the harness, so no test needs
// an external service.
//
// The deliberate differences from the PHP assertions are recorded in
// port/packages/identity/deviations.md: the Cache-Control header is
// "no-store" (the PHP test asserts "no-store, private"), the JIT user's
// password is the empty string (the PHP test asserts null), the tenant host
// is the Go tenancy host "a.test" (the PHP uses "localhost"), and the tests
// ride the harness's SafeHttp fake instead of the PHP identity.http_handler
// container binding.

// oidcTenant boots a tenant with the identity harness and one enabled "acme"
// provider pointed at the fake IdP, the setUp of the PHP OIDC feature tests.
// It registers the contracts.ModelFields fake the way the provisioner tests
// do: the model-fields package is not ported yet and the profile endpoint
// reads the contract through the user resource (deviations.md).
func oidcTenant(t *testing.T) (*laraveltest.Client, tenancy.Tenant, *identitytest.Harness) {
	t.Helper()

	client := tests.New(t, append(identitytest.ClientOptions(),
		laraveltest.OptionFunc(func(_ testing.TB, options *laravel.Options) {
			options.Packages = append(options.Packages, scimModelFieldsPackage{fields: emptyModelFields()})
		}),
	)...)
	a, _ := tenancytest.TwoTenants(t, client)
	h := identitytest.New(t, client, a)
	h.Provider(t, nil)

	return client, a, h
}

// findUserByEmail answers the tenant's user with the e-mail, or nil when none
// matches.
func findUserByEmail(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, email string) *auth.User {
	t.Helper()

	var user *auth.User
	err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		found, err := model.Query[auth.User]().WhereRaw("LOWER(email) = ?", email).First(ctx)
		if err != nil {
			return err
		}
		user = &found
		return nil
	})
	if err != nil {
		var notFound *db.NotFoundError
		if errors.As(err, &notFound) {
			return nil
		}
		t.Fatalf("reading the user %s: %v", email, err)
	}

	return user
}

// findProviderBySlug answers the tenant's provider with the slug.
func findProviderBySlug(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, slug string) *identity.IdentityProvider {
	t.Helper()

	var provider *identity.IdentityProvider
	err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		found, err := model.Query[identity.IdentityProvider]().WhereEq("slug", slug).First(ctx)
		if err != nil {
			return err
		}
		provider = &found
		return nil
	})
	if err != nil {
		var notFound *db.NotFoundError
		if errors.As(err, &notFound) {
			return nil
		}
		t.Fatalf("reading the provider %s: %v", slug, err)
	}

	return provider
}

// hasRole answers whether the user holds the role.
func hasRole(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, user *auth.User, role string) bool {
	t.Helper()

	var has bool
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		var err error
		has, err = permissions.HasRole(ctx, &user.User, role)
		return err
	}); err != nil {
		t.Fatalf("checking the role %s: %v", role, err)
	}

	return has
}

// countGroups answers the number of groups the user belongs to.
func countGroups(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, userID int64) int {
	t.Helper()

	var count int
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		var err error
		count, err = db.Table("group_user").WhereEq("user_id", userID).Count(ctx)
		return err
	}); err != nil {
		t.Fatalf("counting the groups: %v", err)
	}

	return count
}

// countLoginStates answers the number of login_handoff_states rows.
func countLoginStates(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant) int {
	t.Helper()

	var count int
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		var err error
		count, err = model.Query[auth.LoginHandoffState]().Count(ctx)
		return err
	}); err != nil {
		t.Fatalf("counting the login states: %v", err)
	}

	return count
}

// countIdentityLinks answers the number of identity_links rows.
func countIdentityLinks(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant) int {
	t.Helper()

	var count int
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		var err error
		count, err = model.Query[identity.IdentityLink]().Count(ctx)
		return err
	}); err != nil {
		t.Fatalf("counting the links: %v", err)
	}

	return count
}

// latestAuditReason answers the reason of the latest sso.login_failed audit
// row, or the empty string when there is none.
func latestAuditReason(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant) string {
	t.Helper()

	var audit identity.IdentityAudit
	err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		var err error
		audit, err = model.Query[identity.IdentityAudit]().
			WhereEq("action", "sso.login_failed").
			OrderByDesc("id").
			First(ctx)
		return err
	})
	if err != nil {
		var notFound *db.NotFoundError
		if errors.As(err, &notFound) {
			return ""
		}
		t.Fatalf("reading the audit row: %v", err)
	}

	if audit.Data == nil {
		return ""
	}

	reason, _ := audit.Data.V["reason"].(string)

	return reason
}

// countAuditRows answers the number of sso.login_failed audit rows.
func countAuditRows(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, action string) int {
	t.Helper()

	var count int
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		var err error
		count, err = model.Query[identity.IdentityAudit]().WhereEq("action", action).Count(ctx)
		return err
	}); err != nil {
		t.Fatalf("counting the audit rows: %v", err)
	}

	return count
}

// assertOidcRefused is the Go port of the PHP IdTokenValidationTest's
// assertRefused: the return URL query is exactly {error: provider_failed}, the
// latest sso.login_failed audit row carries the reason, and no account or
// link was created.
func assertOidcRefused(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, res *webtest.Response, reason string) {
	t.Helper()

	res.AssertStatus(http.StatusFound)

	query := identitytest.QueryOf(res.Header.Get("Location"))
	if len(query) != 1 || query["error"] != "provider_failed" {
		t.Fatalf("the return URL query = %v, want {error: provider_failed}", query)
	}

	if got := latestAuditReason(t, client, tenant); got != reason {
		t.Errorf("the audit reason = %q, want %q", got, reason)
	}

	if userCount(t, client, tenant, "ada@example.com") != 0 {
		t.Error("the refused sign-in created an account")
	}

	if count := countIdentityLinks(t, client, tenant); count != 0 {
		t.Errorf("the refused sign-in created %d links, want 0", count)
	}
}

// TestOidcStartRedirectsToTheProviderWithPkceStateAndNonce ports
// testStartRedirectsToTheProviderWithPkceStateAndNonce.
func TestOidcStartRedirectsToTheProviderWithPkceStateAndNonce(t *testing.T) {
	client, a, h := oidcTenant(t)
	host := a.APIHost

	res := h.OIDC.Start("acme", nil, &host)
	res.AssertStatus(http.StatusFound)

	// The Go port answers "no-store"; the PHP test asserts "no-store, private"
	// (deviations.md).
	if got := res.Header.Get("Cache-Control"); got != "no-store" {
		t.Errorf("the Cache-Control header = %q, want no-store", got)
	}

	location := res.Header.Get("Location")
	if !strings.HasPrefix(location, identitytest.Issuer+"/protocol/openid-connect/auth?") {
		t.Fatalf("the location = %q, want the fake's authorization endpoint", location)
	}

	q := identitytest.QueryOf(location)
	if q["response_type"] != "code" {
		t.Errorf("the response_type = %q, want code", q["response_type"])
	}
	if q["client_id"] != identitytest.ClientID {
		t.Errorf("the client_id = %q, want %q", q["client_id"], identitytest.ClientID)
	}
	if q["scope"] != "openid email profile" {
		t.Errorf("the scope = %q, want %q", q["scope"], "openid email profile")
	}
	if want := "http://" + host + "/api/identity/oidc/acme/callback"; q["redirect_uri"] != want {
		t.Errorf("the redirect_uri = %q, want %q", q["redirect_uri"], want)
	}
	if q["code_challenge_method"] != "S256" {
		t.Errorf("the code_challenge_method = %q, want S256", q["code_challenge_method"])
	}
	if !verifierPattern.MatchString(q["code_challenge"]) {
		t.Errorf("the code_challenge = %q, want 43 characters of [A-Za-z0-9_-]", q["code_challenge"])
	}
	if !verifierPattern.MatchString(q["nonce"]) {
		t.Errorf("the nonce = %q, want 43 characters of [A-Za-z0-9_-]", q["nonce"])
	}
	if q["state"] == "" {
		t.Error("the authorization URL carries no state")
	}

	// The secret and the front end's challenge never travel to the provider.
	if strings.Contains(location, identitytest.ClientSecret) {
		t.Error("the location leaks the client secret")
	}
	if strings.Contains(location, h.OIDC.Challenge()) {
		t.Error("the location carries the front end's challenge")
	}

	if count := countLoginStates(t, client, a); count != 1 {
		t.Errorf("the login states = %d, want 1", count)
	}
}

// TestOidcTheCodeChallengeBelongsToAVerifierOnlyTheServerKnows ports
// testTheCodeChallengeBelongsToAVerifierOnlyTheServerKnows.
func TestOidcTheCodeChallengeBelongsToAVerifierOnlyTheServerKnows(t *testing.T) {
	client, a, h := oidcTenant(t)
	host := a.APIHost

	res := h.OIDC.Start("acme", nil, &host)
	res.AssertStatus(http.StatusFound)
	authQuery := identitytest.QueryOf(res.Header.Get("Location"))

	var state auth.LoginHandoffState
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		state, err = model.Query[auth.LoginHandoffState]().OrderByDesc("id").First(ctx)
		return err
	}); err != nil {
		t.Fatalf("reading the login state: %v", err)
	}

	if state.Data == nil {
		t.Fatal("the login state carries no data")
	}

	verifier, _ := state.Data.Value["code_verifier"].(string)
	if auth.ChallengeFor(verifier) != authQuery["code_challenge"] {
		t.Errorf("the code challenge does not belong to the stored verifier")
	}

	nonce, _ := state.Data.Value["nonce"].(string)
	if nonce != authQuery["nonce"] {
		t.Errorf("the stored nonce = %q, want %q", nonce, authQuery["nonce"])
	}
}

// TestOidcStartRefusesWhatItCannotTrust ports testStartRefusesWhatItCannotTrust.
func TestOidcStartRefusesWhatItCannotTrust(t *testing.T) {
	client, a, h := oidcTenant(t)
	host := a.APIHost

	h.OIDC.Start("acme", map[string]string{"return_to": "https://evil.example/steal"}, &host).
		AssertStatus(http.StatusUnprocessableEntity)
	h.OIDC.Start("acme", map[string]string{"return_to": "https://app.example.test.evil.example/"}, &host).
		AssertStatus(http.StatusUnprocessableEntity)
	h.OIDC.Start("acme", map[string]string{"challenge": "short"}, &host).
		AssertStatus(http.StatusUnprocessableEntity)

	// A missing challenge: the runner always carries one, so the request is
	// built by hand.
	client.Do(apiRequest(http.MethodGet,
		"/api/identity/sso/acme/start?return_to="+url.QueryEscape(identitytest.ReturnTo),
		host, "", nil)).AssertStatus(http.StatusUnprocessableEntity)

	h.OIDC.Start("nope", nil, &host).AssertStatus(http.StatusNotFound)

	if count := countLoginStates(t, client, a); count != 0 {
		t.Errorf("the login states = %d, want 0", count)
	}
}

// TestOidcADisabledProviderCannotBeUsed ports testADisabledProviderCannotBeUsed.
func TestOidcADisabledProviderCannotBeUsed(t *testing.T) {
	_, a, h := oidcTenant(t)
	host := a.APIHost

	h.ProviderWith(t, "off", func(p *identity.IdentityProvider) {
		p.Enabled = false
	})

	h.OIDC.Start("off", nil, &host).AssertStatus(http.StatusNotFound)
}

// TestOidcAProviderThatIsDownFailsTheStartBeforeAnyStateExists ports
// testAProviderThatIsDownFailsTheStartBeforeAnyStateExists.
func TestOidcAProviderThatIsDownFailsTheStartBeforeAnyStateExists(t *testing.T) {
	client, a, h := oidcTenant(t)
	host := a.APIHost

	h.IdP.Discovery = map[string]any{"issuer": "https://evil.example/realms/acme"}

	h.OIDC.Start("acme", nil, &host).AssertStatus(http.StatusBadGateway)

	if count := countLoginStates(t, client, a); count != 0 {
		t.Errorf("the login states = %d, want 0", count)
	}
}

// TestOidcFirstSignInCreatesAStudentAndTheBrowserGetsAOneTimeCodeNotAToken
// ports testFirstSignInCreatesAStudentAndTheBrowserGetsAOneTimeCodeNotAToken.
func TestOidcFirstSignInCreatesAStudentAndTheBrowserGetsAOneTimeCodeNotAToken(t *testing.T) {
	client, a, h := oidcTenant(t)
	host := a.APIHost

	h.OIDC.NewVerifier()
	result := h.OIDC.SignIn(nil, identitytest.SignInOptions{Slug: "acme", StartHost: &host, Host: &host})

	returned := h.OIDC.Returned(result.Response)
	if returned["complete"] != "true" {
		t.Errorf("the complete flag = %q, want true", returned["complete"])
	}
	if !verifierPattern.MatchString(returned["code"]) {
		t.Errorf("the code = %q, want 43 characters of [A-Za-z0-9_-]", returned["code"])
	}
	if len(returned) != 2 {
		t.Errorf("the return URL query = %v, want exactly the code and complete", returned)
	}
	if got := result.Response.Header.Get("Referrer-Policy"); got != "no-referrer" {
		t.Errorf("the Referrer-Policy header = %q, want no-referrer", got)
	}

	user := findUserByEmail(t, client, a, "ada@example.com")
	if user == nil {
		t.Fatal("the first sign-in created no account")
	}

	if !hasRole(t, client, a, user, "student") {
		t.Error("the JIT user does not hold the student role")
	}
	if hasRole(t, client, a, user, "admin") {
		t.Error("the JIT user holds the admin role")
	}
	if hasRole(t, client, a, user, "tutor") {
		t.Error("the JIT user holds the tutor role")
	}
	if !user.EmailVerified() {
		t.Error("the JIT user is not verified")
	}
	if !user.IsActive {
		t.Error("the JIT user is not active")
	}
	if user.FirstName != "Ada" || user.LastName != "Lovelace" {
		t.Errorf("the JIT names = %q %q, want Ada Lovelace", user.FirstName, user.LastName)
	}
	// The Go port stores an empty password; the PHP test asserts null
	// (deviations.md).
	if user.Password != "" {
		t.Errorf("the JIT password = %q, want the empty string", user.Password)
	}

	var link identity.IdentityLink
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		link, err = model.Query[identity.IdentityLink]().OrderByDesc("id").First(ctx)
		return err
	}); err != nil {
		t.Fatalf("reading the link: %v", err)
	}
	if link.Subject != "subject-1" || link.LinkedVia != identity.LinkedViaJIT {
		t.Errorf("the link = %q via %q, want subject-1 via jit", link.Subject, link.LinkedVia)
	}

	ex := h.OIDC.Exchange(returned["code"], nil, &host)
	ex.AssertOK()
	login := ex.JSON[ssoLogin]()
	if !login.Success {
		t.Errorf("the exchange success = %v, want true", login.Success)
	}
	if login.Data.Token == "" {
		t.Error("the exchange answered no token")
	}
	if login.Data.ExpiresAt == nil || *login.Data.ExpiresAt == "" {
		t.Error("the exchange answered no expiry")
	}

	var exists bool
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		exists, err = model.Query[identity.IdentityAudit]().
			WhereEq("action", "sso.login").
			WhereEq("subject_id", strconv.FormatInt(user.ID, 10)).
			Exists(ctx)
		return err
	}); err != nil {
		t.Fatalf("reading the audit row: %v", err)
	}
	if !exists {
		t.Error("the sign-in recorded no sso.login audit row")
	}
}

// TestOidcTheAccessTokenWorks ports testTheAccessTokenWorks.
func TestOidcTheAccessTokenWorks(t *testing.T) {
	client, a, h := oidcTenant(t)
	host := a.APIHost

	// The profile endpoint eager-loads the interests relation, which reads the
	// categories table the categories package has not ported yet.
	ensureScimCategories(t, client, a)

	h.OIDC.NewVerifier()
	result := h.OIDC.SignIn(nil, identitytest.SignInOptions{Slug: "acme", StartHost: &host, Host: &host})
	code := h.OIDC.Returned(result.Response)["code"]

	ex := h.OIDC.Exchange(code, nil, &host)
	ex.AssertOK()
	token := ex.JSON[ssoLogin]().Data.Token

	me := client.Do(apiRequest(http.MethodGet, "/api/profile/me", host, token, nil))
	me.AssertOK()

	var body struct {
		Data struct {
			Email string `json:"email"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(me.Body), &body); err != nil {
		t.Fatalf("decoding the profile response: %v", err)
	}
	if body.Data.Email != "ada@example.com" {
		t.Errorf("the profile e-mail = %q, want ada@example.com", body.Data.Email)
	}
}

// TestOidcTheTokenRequestCarriesTheVerifierTheRedirectUriAndTheSecretInTheHeader
// ports testTheTokenRequestCarriesTheVerifierTheRedirectUriAndTheSecretInTheHeader.
func TestOidcTheTokenRequestCarriesTheVerifierTheRedirectUriAndTheSecretInTheHeader(t *testing.T) {
	_, a, h := oidcTenant(t)
	host := a.APIHost

	h.OIDC.NewVerifier()
	result := h.OIDC.SignIn(nil, identitytest.SignInOptions{Slug: "acme", StartHost: &host, Host: &host})

	tokens := h.IdP.RequestsTo("/token")
	if len(tokens) == 0 {
		t.Fatal("the token endpoint was not called")
	}
	token := tokens[0]

	if token.Form["grant_type"] != "authorization_code" {
		t.Errorf("the grant_type = %q, want authorization_code", token.Form["grant_type"])
	}
	if token.Form["code"] != "auth-code" {
		t.Errorf("the code = %q, want auth-code", token.Form["code"])
	}
	if want := "http://" + host + "/api/identity/oidc/acme/callback"; token.Form["redirect_uri"] != want {
		t.Errorf("the redirect_uri = %q, want %q", token.Form["redirect_uri"], want)
	}
	if auth.ChallengeFor(token.Form["code_verifier"]) != result.Auth["code_challenge"] {
		t.Error("the token request's verifier does not match the stored challenge")
	}

	want := "Basic " + base64.StdEncoding.EncodeToString([]byte(identitytest.ClientID+":"+identitytest.ClientSecret))
	if token.Headers["Authorization"] != want {
		t.Errorf("the Authorization header = %q, want %q", token.Headers["Authorization"], want)
	}

	if _, ok := token.Form["client_secret"]; ok {
		t.Error("the token request carries the client secret in the form")
	}
}

// TestOidcClientSecretPostSendsTheSecretInTheBodyInstead ports
// testClientSecretPostSendsTheSecretInTheBodyInstead.
func TestOidcClientSecretPostSendsTheSecretInTheBodyInstead(t *testing.T) {
	_, a, h := oidcTenant(t)
	host := a.APIHost

	h.ProviderWith(t, "post", func(p *identity.IdentityProvider) {
		p.OIDC.V["token_auth"] = "client_secret_post"
	})

	h.OIDC.SignIn(nil, identitytest.SignInOptions{Slug: "post", StartHost: &host, Host: &host})

	tokens := h.IdP.RequestsTo("/token")
	if len(tokens) == 0 {
		t.Fatal("the token endpoint was not called")
	}
	token := tokens[0]

	if token.Form["client_secret"] != identitytest.ClientSecret {
		t.Errorf("the form client_secret = %q, want the client secret", token.Form["client_secret"])
	}
	if token.Form["client_id"] != identitytest.ClientID {
		t.Errorf("the form client_id = %q, want %q", token.Form["client_id"], identitytest.ClientID)
	}
	if _, ok := token.Headers["Authorization"]; ok {
		t.Error("the token request carries an Authorization header")
	}
}

// TestOidcASecondSignInUsesTheLinkEvenWhenTheEmailChanged ports
// testASecondSignInUsesTheLinkEvenWhenTheEmailChanged.
func TestOidcASecondSignInUsesTheLinkEvenWhenTheEmailChanged(t *testing.T) {
	client, a, h := oidcTenant(t)
	host := a.APIHost

	h.OIDC.NewVerifier()
	h.OIDC.SignIn(nil, identitytest.SignInOptions{Slug: "acme", StartHost: &host, Host: &host})
	user := findUserByEmail(t, client, a, "ada@example.com")
	if user == nil {
		t.Fatal("the first sign-in created no account")
	}

	h.OIDC.NewVerifier()
	result := h.OIDC.SignIn(map[string]any{"email": "someone.else@example.com"},
		identitytest.SignInOptions{Slug: "acme", StartHost: &host, Host: &host})
	returned := h.OIDC.Returned(result.Response)

	if returned["code"] == "" {
		t.Error("the second sign-in handed out no code")
	}

	var exampleUsers int
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		exampleUsers, err = model.Query[auth.User]().WhereLike("email", "%@example.com", false).Count(ctx)
		return err
	}); err != nil {
		t.Fatalf("counting the users: %v", err)
	}
	if exampleUsers != 1 {
		t.Errorf("the %%@example.com users = %d, want 1", exampleUsers)
	}

	if count := countIdentityLinks(t, client, a); count != 1 {
		t.Errorf("the links = %d, want 1", count)
	}

	var link identity.IdentityLink
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		link, err = model.Query[identity.IdentityLink]().First(ctx)
		return err
	}); err != nil {
		t.Fatalf("reading the link: %v", err)
	}
	if link.UserID != user.ID {
		t.Errorf("the link's user = %d, want %d", link.UserID, user.ID)
	}

	if userCount(t, client, a, "someone.else@example.com") != 0 {
		t.Error("the changed e-mail created a second account")
	}
}

// TestOidcTheProviderCannotGrantRolesOrGroupsInThisMilestone ports
// testTheProviderCannotGrantRolesOrGroupsInThisMilestone.
func TestOidcTheProviderCannotGrantRolesOrGroupsInThisMilestone(t *testing.T) {
	client, a, h := oidcTenant(t)
	host := a.APIHost

	h.OIDC.NewVerifier()
	h.OIDC.SignIn(map[string]any{
		"roles":  []any{"admin"},
		"groups": []any{"/admins"},
		"role":   "admin",
	}, identitytest.SignInOptions{Slug: "acme", StartHost: &host, Host: &host})

	user := findUserByEmail(t, client, a, "ada@example.com")
	if user == nil {
		t.Fatal("the sign-in created no account")
	}

	if !hasRole(t, client, a, user, "student") {
		t.Error("the user does not hold the student role")
	}
	if hasRole(t, client, a, user, "admin") {
		t.Error("the provider granted the admin role")
	}
	if count := countGroups(t, client, a, user.ID); count != 0 {
		t.Errorf("the user holds %d groups, want 0", count)
	}
}

// TestOidcTheDefaultRoleIsAppliedAndAdminIsNeverOffered ports
// testTheDefaultRoleIsAppliedAndAdminIsNeverOffered.
func TestOidcTheDefaultRoleIsAppliedAndAdminIsNeverOffered(t *testing.T) {
	client, a, h := oidcTenant(t)
	host := a.APIHost

	h.ProviderWith(t, "staff", func(p *identity.IdentityProvider) {
		p.DefaultRole = "admin"
	})

	h.OIDC.SignIn(map[string]any{"email": "boss@example.com", "sub": "boss"},
		identitytest.SignInOptions{Slug: "staff", StartHost: &host, Host: &host})

	user := findUserByEmail(t, client, a, "boss@example.com")
	if user == nil {
		t.Fatal("the sign-in created no account")
	}

	if !hasRole(t, client, a, user, "student") {
		t.Error("the user does not hold the student role")
	}
	if hasRole(t, client, a, user, "admin") {
		t.Error("the admin default role was offered")
	}
}

// TestOidcUserinfoClaimsFillGapsAndItsSubjectMustMatch ports
// testUserinfoClaimsFillGapsAndItsSubjectMustMatch.
func TestOidcUserinfoClaimsFillGapsAndItsSubjectMustMatch(t *testing.T) {
	client, a, h := oidcTenant(t)
	host := a.APIHost

	h.ProviderWith(t, "ui", func(p *identity.IdentityProvider) {
		p.OIDC.V["userinfo"] = true
	})
	h.IdP.Userinfo = map[string]any{"sub": "subject-1", "given_name": "Wrong", "family_name": "Name", "phone": "1"}

	h.OIDC.SignIn(map[string]any{"given_name": nil, "family_name": nil, "name": nil},
		identitytest.SignInOptions{Slug: "ui", StartHost: &host, Host: &host})

	user := findUserByEmail(t, client, a, "ada@example.com")
	if user == nil {
		t.Fatal("the sign-in created no account")
	}
	if user.FirstName != "Wrong" || user.LastName != "Name" {
		t.Errorf("the names = %q %q, want Wrong Name from the userinfo", user.FirstName, user.LastName)
	}

	userinfo := h.IdP.RequestsTo("/userinfo")
	if len(userinfo) == 0 {
		t.Fatal("the userinfo endpoint was not called")
	}
	if userinfo[0].Headers["Authorization"] != "Bearer access-token-1" {
		t.Errorf("the userinfo Authorization = %q, want Bearer access-token-1", userinfo[0].Headers["Authorization"])
	}

	// The userinfo subject must match the ID token's. The PHP test asserts the
	// return URL query, the audit reason and that no bob account was created —
	// it does not re-check ada or the links, which the first sign-in already
	// made.
	h.IdP.Userinfo = map[string]any{"sub": "someone-else"}
	h.OIDC.NewVerifier()
	result := h.OIDC.SignIn(map[string]any{"sub": "subject-2", "email": "bob@example.com"},
		identitytest.SignInOptions{Slug: "ui", StartHost: &host, Host: &host})

	result.Response.AssertStatus(http.StatusFound)
	query := identitytest.QueryOf(result.Response.Header.Get("Location"))
	if len(query) != 1 || query["error"] != "provider_failed" {
		t.Fatalf("the return URL query = %v, want {error: provider_failed}", query)
	}

	if got := latestAuditReason(t, client, a); got != identity.OidcSubjectMismatch {
		t.Errorf("the audit reason = %q, want %q", got, identity.OidcSubjectMismatch)
	}

	if userCount(t, client, a, "bob@example.com") != 0 {
		t.Error("the mismatched sign-in created an account")
	}
}

// TestOidcTheProviderDenyingTheLoginSendsTheBrowserBackWithOurOwnReason ports
// testTheProviderDenyingTheLoginSendsTheBrowserBackWithOurOwnReason.
func TestOidcTheProviderDenyingTheLoginSendsTheBrowserBackWithOurOwnReason(t *testing.T) {
	client, a, h := oidcTenant(t)
	host := a.APIHost

	started := h.OIDC.Start("acme", nil, &host)
	started.AssertStatus(http.StatusFound)
	state := identitytest.QueryOf(started.Header.Get("Location"))["state"]

	denied := "access_denied<script>"
	noCode := ""
	res := h.OIDC.AnswerCallback("acme", state, identitytest.SignInOptions{
		Error: &denied,
		Code:  &noCode,
		Host:  &host,
	})

	res.AssertStatus(http.StatusFound)
	location := res.Header.Get("Location")
	if !strings.HasPrefix(location, identitytest.ReturnTo) {
		t.Errorf("the location = %q, want it to start with the return URL", location)
	}

	q := identitytest.QueryOf(location)
	if len(q) != 1 || q["error"] != "provider_denied" {
		t.Errorf("the return URL query = %v, want {error: provider_denied}", q)
	}

	if userCount(t, client, a, "ada@example.com") != 0 {
		t.Error("the denied sign-in created an account")
	}
}

// TestOidcASuccessClearsTheLastErrorOfTheProvider ports
// testASuccessClearsTheLastErrorOfTheProvider.
func TestOidcASuccessClearsTheLastErrorOfTheProvider(t *testing.T) {
	client, a, h := oidcTenant(t)
	host := a.APIHost

	h.OIDC.SignIn(map[string]any{"aud": "someone-else"},
		identitytest.SignInOptions{Slug: "acme", StartHost: &host, Host: &host})

	provider := findProviderBySlug(t, client, a, "acme")
	if provider == nil || provider.LastError == nil || *provider.LastError != identity.OidcWrongAudience {
		t.Errorf("the last_error = %v, want %q", provider.LastError, identity.OidcWrongAudience)
	}

	h.OIDC.NewVerifier()
	h.OIDC.SignIn(nil, identitytest.SignInOptions{Slug: "acme", StartHost: &host, Host: &host})

	provider = findProviderBySlug(t, client, a, "acme")
	if provider.LastError != nil {
		t.Errorf("the last_error = %v, want nil after a success", *provider.LastError)
	}
	if provider.LastLoginAt == nil {
		t.Error("the last_login_at is nil after a success")
	}
}

// TestOidcTheExchangeNeedsTheVerifierOfTheBrowserThatStartedTheLogin ports
// testTheExchangeNeedsTheVerifierOfTheBrowserThatStartedTheLogin.
func TestOidcTheExchangeNeedsTheVerifierOfTheBrowserThatStartedTheLogin(t *testing.T) {
	_, a, h := oidcTenant(t)
	host := a.APIHost

	h.OIDC.NewVerifier()
	result := h.OIDC.SignIn(nil, identitytest.SignInOptions{Slug: "acme", StartHost: &host, Host: &host})
	code := h.OIDC.Returned(result.Response)["code"]

	wrong := strings.Repeat("x", 64)
	h.OIDC.Exchange(code, &wrong, &host).AssertStatus(http.StatusBadRequest)

	// The code is burned by the failed try: a guessed verifier cannot be
	// retried against it.
	h.OIDC.Exchange(code, nil, &host).AssertStatus(http.StatusBadRequest)
}

// TestOidcACodeWorksOnce ports testACodeWorksOnce.
func TestOidcACodeWorksOnce(t *testing.T) {
	_, a, h := oidcTenant(t)
	host := a.APIHost

	h.OIDC.NewVerifier()
	result := h.OIDC.SignIn(nil, identitytest.SignInOptions{Slug: "acme", StartHost: &host, Host: &host})
	code := h.OIDC.Returned(result.Response)["code"]

	h.OIDC.Exchange(code, nil, &host).AssertOK()
	h.OIDC.Exchange(code, nil, &host).AssertStatus(http.StatusBadRequest)
}

// TestOidcACodeExpiresAfterSixtySeconds ports testACodeExpiresAfterSixtySeconds.
func TestOidcACodeExpiresAfterSixtySeconds(t *testing.T) {
	client, a, h := oidcTenant(t)
	host := a.APIHost

	h.OIDC.NewVerifier()
	result := h.OIDC.SignIn(nil, identitytest.SignInOptions{Slug: "acme", StartHost: &host, Host: &host})
	code := h.OIDC.Returned(result.Response)["code"]

	client.Travel(61 * time.Second)

	h.OIDC.Exchange(code, nil, &host).AssertStatus(http.StatusBadRequest)
}

// TestOidcDeactivatingTheUserBetweenCallbackAndExchangeStopsTheLogin ports
// testDeactivatingTheUserBetweenCallbackAndExchangeStopsTheLogin.
func TestOidcDeactivatingTheUserBetweenCallbackAndExchangeStopsTheLogin(t *testing.T) {
	client, a, h := oidcTenant(t)
	host := a.APIHost

	h.OIDC.NewVerifier()
	result := h.OIDC.SignIn(nil, identitytest.SignInOptions{Slug: "acme", StartHost: &host, Host: &host})
	code := h.OIDC.Returned(result.Response)["code"]

	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		_, err := model.Query[auth.User]().
			WhereRaw("LOWER(email) = ?", "ada@example.com").
			Update(ctx, db.Values{"is_active": false})
		return err
	}); err != nil {
		t.Fatalf("deactivating the user: %v", err)
	}

	h.OIDC.Exchange(code, nil, &host).AssertStatus(http.StatusBadRequest)
}

// TestOidcNoTokenAppearsInAnyUrlOrAuditRow ports testNoTokenAppearsInAnyUrlOrAuditRow.
func TestOidcNoTokenAppearsInAnyUrlOrAuditRow(t *testing.T) {
	client, a, h := oidcTenant(t)
	host := a.APIHost

	h.OIDC.NewVerifier()
	result := h.OIDC.SignIn(nil, identitytest.SignInOptions{Slug: "acme", StartHost: &host, Host: &host})
	location := result.Response.Header.Get("Location")

	if strings.Contains(location, "access-token-1") {
		t.Error("the location carries the access token")
	}
	if strings.Contains(location, "eyJ") {
		t.Error("the location carries a JWT")
	}

	var rows []identity.IdentityAudit
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		rows, err = model.Query[identity.IdentityAudit]().Get(ctx)
		return err
	}); err != nil {
		t.Fatalf("reading the audit rows: %v", err)
	}

	encoded, err := json.Marshal(rows)
	if err != nil {
		t.Fatalf("encoding the audit rows: %v", err)
	}

	for _, leaked := range []string{"access-token-1", identitytest.ClientSecret, "eyJ"} {
		if strings.Contains(string(encoded), leaked) {
			t.Errorf("the audit rows leak %q", leaked)
		}
	}
}