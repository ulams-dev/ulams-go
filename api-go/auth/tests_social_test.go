package auth_test

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/db"
	"go.laravel.com/eventtest"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/auth"
	"app/contracts"
	"app/core"
	"app/models"
	"app/passport"
	"app/permissions"
	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
)

// This file ports the auth package's social login API tests 1:1 from
// api/packages/auth/tests/API/SocialAuthApiTest.php (43 methods): the social
// login redirect, the callback with the one-time-code hand-off, the exchange
// and complete flows, the trusted-domain account linking, the pre-user flow
// and the token expiry, all against the Go Socialite-interface fake — the Go
// counterpart of the PHP tests' Mockery mock of the SocialiteManager.
//
// The PHP tests Mockery-mock the SocialiteManager and its Two\User; the Go
// port replaces the package-level auth.Socialite seam with fakeSocialite,
// which answers a fixed provider user (or error) for every callback. The PHP
// travel() clock helper becomes client.Travel. The PHP Event::fake /
// Event::assertDispatched become eventtest. The PHP Config::set calls become
// laraveltest.Env values read at registration, so a test that changes a
// static config value (the trusted domains, the superadmins) builds its own
// client; the administrable socialite_remember_me travels through the fake
// administrable-config package. See port/packages/auth/deviations.md.

const (
	// socialAuthFront and socialAuthReturnURL are the PHP test's FRONT and
	// RETURN_URL constants: the tenant front end's origin and the allow-listed
	// return URL the tests start the login with.
	socialAuthFront     = "https://app.example.test"
	socialAuthReturnURL = "https://app.example.test/auth/callback"
)

// socialAuthClient builds the test client the SocialAuthApiTest ports need:
// the tenant front end the PHP test's setUp configures, plus any extra
// environment the test's Config::set calls map to, plus the
// administrable-config and model-fields fakes the flows read. A nil values
// map answers an empty administrable config, so every admin-editable key
// falls back to its PHP default.
func socialAuthClient(t *testing.T, extraEnv map[string]string, values map[string]any) *laraveltest.Client {
	t.Helper()

	env := map[string]string{"FRONTEND_URL": socialAuthFront}
	for key, value := range extraEnv {
		env[key] = value
	}

	if values == nil {
		values = map[string]any{}
	}

	return tests.New(t,
		laraveltest.Env(env),
		laraveltest.OptionFunc(func(t testing.TB, options *laravel.Options) {
			options.Packages = append(options.Packages,
				fakeAdministrableConfigPackage{values: values},
				fakeModelFieldsPackage{fieldTypes: map[string]contracts.FieldMeta{}},
			)
		}),
	)
}

// socialAuthLoginURLCode starts a login on host, sets the provider user the
// callback answers, calls the callback and answers the one-time code the
// return URL carries — the PHP loginUrlCode helper.
func socialAuthLoginURLCode(t *testing.T, client *laraveltest.Client, host, provider string, providerUser *auth.ProviderUser) string {
	t.Helper()

	auth.Socialite = &fakeSocialite{user: providerUser}

	state := startSocialLoginHTTP(t, client, host, provider, socialAuthReturnURL)
	res := callSocialCallbackHTTP(t, client, host, provider, state)
	res.AssertStatus(http.StatusFound)

	query := socialQuery(t, res.Header.Get("Location"))
	code := query.Get("code")
	if code == "" {
		t.Fatalf("the callback query = %v, want the code", query)
	}

	return code
}

// socialAuthCallbackQuery calls the provider callback and answers the query
// of the redirect target the handler sends the browser back to.
func socialAuthCallbackQuery(t *testing.T, client *laraveltest.Client, host, provider, state string, extra ...string) url.Values {
	t.Helper()

	res := callSocialCallbackHTTP(t, client, host, provider, state, extra...)
	res.AssertStatus(http.StatusFound)

	return socialQuery(t, res.Header.Get("Location"))
}

// socialAuthStateRow answers the tenant's first login-handoff state row.
func socialAuthStateRow(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant) auth.LoginHandoffState {
	t.Helper()

	var row auth.LoginHandoffState
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		var err error
		row, err = model.Query[auth.LoginHandoffState]().First(ctx)

		return err
	}); err != nil {
		t.Fatalf("reading the hand-off state: %v", err)
	}

	return row
}

// countHandoffStates answers how many login-handoff states the tenant holds.
func countHandoffStates(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant) int {
	t.Helper()

	var count int
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		var err error
		count, err = model.Query[auth.LoginHandoffState]().Count(ctx)

		return err
	}); err != nil {
		t.Fatalf("counting the hand-off states: %v", err)
	}

	return count
}

// countHandoffCodes answers how many login-handoff codes the tenant holds.
func countHandoffCodes(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant) int {
	t.Helper()

	var count int
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		var err error
		count, err = model.Query[auth.LoginHandoffCode]().Count(ctx)

		return err
	}); err != nil {
		t.Fatalf("counting the hand-off codes: %v", err)
	}

	return count
}

// countUserTokens answers how many access tokens the user holds.
func countUserTokens(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, userID int64) int {
	t.Helper()

	var count int
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		var err error
		count, err = model.Query[passport.AccessToken]().WhereEq("user_id", userID).Count(ctx)

		return err
	}); err != nil {
		t.Fatalf("counting the tokens: %v", err)
	}

	return count
}

// countUnrevokedUserTokens answers how many unrevoked access tokens the user
// holds — the PHP $user->tokens()->where('revoked', false)->count().
func countUnrevokedUserTokens(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, userID int64) int {
	t.Helper()

	var count int
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		var err error
		count, err = model.Query[passport.AccessToken]().
			WhereEq("user_id", userID).
			WhereEq("revoked", false).
			Count(ctx)

		return err
	}); err != nil {
		t.Fatalf("counting the unrevoked tokens: %v", err)
	}

	return count
}

// socialAuthProfileBody decodes the profile response's envelope.
type socialAuthProfileBody struct {
	Data struct {
		Email string `json:"email"`
	} `json:"data"`
}

// socialAuthGrantRole grants user the named role on the tenant.
func socialAuthGrantRole(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, user *models.User, role string) {
	t.Helper()

	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		return permissions.Assign(ctx, user, role)
	}); err != nil {
		t.Fatalf("granting the %s role: %v", role, err)
	}
}

// socialAuthFindUser answers the tenant's user of an email, or nil.
func socialAuthFindUser(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, email string) *auth.User {
	t.Helper()

	return findUserByEmail(t, client, tenant, email)
}

// ---- start of the login -----------------------------------------------------------------------------

// TestSocialAuthIllegalProviderIsRefused ports
// SocialAuthApiTest::testShouldReturnValidationErrorIllegalProvider: an
// unknown provider answers the 422 validation shape for the provider field.
func TestSocialAuthIllegalProviderIsRefused(t *testing.T) {
	client := socialAuthClient(t, nil, nil)
	_, _ = tenancytest.TwoTenants(t, client)

	res := client.Do(apiRequest(http.MethodGet, "/api/auth/social/test?challenge="+url.QueryEscape(handoffChallengeFor(t)), tenancytest.HostA, "", nil))
	res.AssertStatus(http.StatusUnprocessableEntity)
	if errs := res.JSON[socialValidationBody]().Errors; len(errs["provider"]) == 0 {
		t.Errorf("the unknown provider answered no provider error, got %v", errs)
	}
}

// TestSocialAuthChallengeIsRequired ports
// SocialAuthApiTest::testShouldRequireAChallenge: a missing and a malformed
// challenge each answer the 422 validation shape for the challenge field.
func TestSocialAuthChallengeIsRequired(t *testing.T) {
	client := socialAuthClient(t, nil, nil)
	_, _ = tenancytest.TwoTenants(t, client)

	res := client.Do(apiRequest(http.MethodGet, "/api/auth/social/google", tenancytest.HostA, "", nil))
	res.AssertStatus(http.StatusUnprocessableEntity)
	if errs := res.JSON[socialValidationBody]().Errors; len(errs["challenge"]) == 0 {
		t.Errorf("the missing challenge answered no challenge error, got %v", errs)
	}

	res = client.Do(apiRequest(http.MethodGet, "/api/auth/social/google?challenge=short", tenancytest.HostA, "", nil))
	res.AssertStatus(http.StatusUnprocessableEntity)
	if errs := res.JSON[socialValidationBody]().Errors; len(errs["challenge"]) == 0 {
		t.Errorf("the malformed challenge answered no challenge error, got %v", errs)
	}
}

// TestSocialAuthRedirectCarriesASignedStateAndKeepsTheReturnUrlServerSide
// ports SocialAuthApiTest::
// testShouldRedirectToProviderWithASignedStateAndKeepTheReturnUrlServerSide:
// the redirect answers a signed nonce.exp.signature state, and the state row
// keeps the return URL, the challenge and the provider server-side — only the
// hash of the nonce is stored.
func TestSocialAuthRedirectCarriesASignedStateAndKeepsTheReturnUrlServerSide(t *testing.T) {
	client := socialAuthClient(t, nil, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	auth.Socialite = &fakeSocialite{}

	state := startSocialLoginHTTP(t, client, tenancytest.HostA, "google", socialAuthReturnURL)

	pattern := regexp.MustCompile(`^[A-Za-z0-9_-]{43}\.\d{10}\.[A-Za-z0-9_-]{43}$`)
	if !pattern.MatchString(state) {
		t.Errorf("the state %q is not a nonce.exp.signature triple", state)
	}

	row := socialAuthStateRow(t, client, a)
	if row.ReturnTo != socialAuthReturnURL {
		t.Errorf("the state's return_to = %q, want %q", row.ReturnTo, socialAuthReturnURL)
	}
	if row.Challenge != handoffChallengeFor(t) {
		t.Errorf("the state's challenge = %q, want the test challenge", row.Challenge)
	}
	if row.Provider != "google" {
		t.Errorf("the state's provider = %q, want google", row.Provider)
	}
	if row.ConsumedAt != nil {
		t.Error("the state is consumed, want it open")
	}

	// Only the hash of the nonce is stored, never the nonce itself.
	nonce := strings.Split(state, ".")[0]
	if row.StateHash == nonce {
		t.Error("the state hash equals the nonce, want the hash of the nonce")
	}
}

// TestSocialAuthFallsBackToTheTenantFrontEndWithoutReturnUrl ports
// SocialAuthApiTest::testShouldFallBackToTheTenantFrontEndWithoutReturnUrl: a
// login started without a return URL lands on the tenant front end's landing
// page.
func TestSocialAuthFallsBackToTheTenantFrontEndWithoutReturnUrl(t *testing.T) {
	client := socialAuthClient(t, nil, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	auth.Socialite = &fakeSocialite{}

	startSocialLoginHTTP(t, client, tenancytest.HostA, "google", "")

	row := socialAuthStateRow(t, client, a)
	if row.ReturnTo != socialAuthFront+"/authentication" {
		t.Errorf("the state's return_to = %q, want the front end's landing page", row.ReturnTo)
	}
}

// TestSocialAuthRefusesReturnUrlsOutsideTheAllowList ports
// SocialAuthApiTest::testShouldRefuseReturnUrlsOutsideTheAllowList: every URL
// outside the allow-list answers 422 and starts no state.
func TestSocialAuthRefusesReturnUrlsOutsideTheAllowList(t *testing.T) {
	client := socialAuthClient(t, nil, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	auth.Socialite = &fakeSocialite{}

	for _, returnUrl := range []string{
		"https://evil.example/steal",
		"https://app.example.test.evil.example/x",
		"https://evil.example/https://app.example.test/",
		"https://app.example.test@evil.example/",
		"https://evil.example\\@app.example.test/",
		"https://app.example.test:8443/x",
		"http://app.example.test/x",
		"//evil.example/x",
		"/relative/path",
		"javascript:alert(1)",
		"https://app.example.test/\r\nLocation: https://evil.example",
		"https://app.example.test/ x",
	} {
		res := client.Do(apiRequest(http.MethodGet, "/api/auth/social/google?challenge="+url.QueryEscape(handoffChallengeFor(t))+"&return_url="+url.QueryEscape(returnUrl), tenancytest.HostA, "", nil))
		res.AssertStatus(http.StatusUnprocessableEntity)
	}

	if count := countHandoffStates(t, client, a); count != 0 {
		t.Errorf("the refused redirects started %d states, want 0", count)
	}
}

// TestSocialAuthAcceptsTheTenantFrontAdminAndConfiguredOrigins ports
// SocialAuthApiTest::
// testShouldAcceptTheTenantFrontAdminAndConfiguredOrigins: the front end, the
// admin app and a configured trusted origin each answer the provider redirect.
func TestSocialAuthAcceptsTheTenantFrontAdminAndConfiguredOrigins(t *testing.T) {
	client := socialAuthClient(t, map[string]string{
		"ADMIN_URL":       "https://admin.example.test",
		"TRUSTED_ORIGINS": "https://partner.example.test",
	}, nil)
	_, _ = tenancytest.TwoTenants(t, client)
	auth.Socialite = &fakeSocialite{}

	for _, returnUrl := range []string{
		"https://admin.example.test/login",
		"https://partner.example.test/",
		socialAuthFront + "/a?b=c#/d",
	} {
		startSocialLoginHTTP(t, client, tenancytest.HostA, "google", returnUrl)
	}
}

// TestSocialAuthContentOriginsAreNeverAllowed ports
// SocialAuthApiTest::testContentOriginsAreNeverAllowed: a content origin is
// not on the allow-list and answers 422.
func TestSocialAuthContentOriginsAreNeverAllowed(t *testing.T) {
	client := socialAuthClient(t, nil, nil)
	_, _ = tenancytest.TwoTenants(t, client)
	auth.Socialite = &fakeSocialite{}

	res := client.Do(apiRequest(http.MethodGet, "/api/auth/social/google?challenge="+url.QueryEscape(handoffChallengeFor(t))+"&return_url="+url.QueryEscape("https://acme.content.example.test/"), tenancytest.HostA, "", nil))
	res.AssertStatus(http.StatusUnprocessableEntity)
}

// ---- callback: state ----------------------------------------------------------------------------------

// TestSocialAuthCallbackWithoutStateIsRefused ports
// SocialAuthApiTest::testCallbackWithoutStateIsRefused: a callback with no
// state and one with an empty state each answer 400.
func TestSocialAuthCallbackWithoutStateIsRefused(t *testing.T) {
	client := socialAuthClient(t, nil, nil)
	_, _ = tenancytest.TwoTenants(t, client)
	auth.Socialite = &fakeSocialite{}

	res := client.Do(apiRequest(http.MethodGet, "/api/auth/social/google/callback", tenancytest.HostA, "", nil))
	res.AssertStatus(http.StatusBadRequest)

	res = client.Do(apiRequest(http.MethodGet, "/api/auth/social/google/callback?state=", tenancytest.HostA, "", nil))
	res.AssertStatus(http.StatusBadRequest)
}

// TestSocialAuthLegacyUnsignedStateIsRefused ports
// SocialAuthApiTest::testLegacyUnsignedStateIsRefused: a base64-encoded JSON
// state from before the signature answers 400.
func TestSocialAuthLegacyUnsignedStateIsRefused(t *testing.T) {
	client := socialAuthClient(t, nil, nil)
	_, _ = tenancytest.TwoTenants(t, client)
	auth.Socialite = &fakeSocialite{}

	legacy := base64Local(`{"return_url":"https://evil.example"}`)

	res := client.Do(apiRequest(http.MethodGet, "/api/auth/social/google/callback?state="+url.QueryEscape(legacy), tenancytest.HostA, "", nil))
	res.AssertStatus(http.StatusBadRequest)
}

// TestSocialAuthTamperedStateIsRefused ports
// SocialAuthApiTest::testTamperedStateIsRefused: a reversed signature, a
// changed expiry, a foreign nonce and a missing signature part each answer
// 400.
func TestSocialAuthTamperedStateIsRefused(t *testing.T) {
	client := socialAuthClient(t, nil, nil)
	_, _ = tenancytest.TwoTenants(t, client)
	auth.Socialite = &fakeSocialite{}

	state := startSocialLoginHTTP(t, client, tenancytest.HostA, "google", socialAuthReturnURL)
	parts := strings.Split(state, ".")
	nonce, exp, sig := parts[0], parts[1], parts[2]

	cases := []string{
		nonce + "." + exp + "." + reverseLocal(sig),
		nonce + "." + fmt.Sprintf("%d", expInt(t, exp)+3600) + "." + sig,
		strings.Repeat("r", 43) + "." + exp + "." + sig,
		nonce + "." + exp,
	}
	for _, tampered := range cases {
		res := callSocialCallbackHTTP(t, client, tenancytest.HostA, "google", tampered)
		res.AssertStatus(http.StatusBadRequest)
	}
}

// TestSocialAuthExpiredStateIsRefused ports
// SocialAuthApiTest::testExpiredStateIsRefused: a state older than the ten-
// minute lifetime answers 400 and issues no code.
func TestSocialAuthExpiredStateIsRefused(t *testing.T) {
	client := socialAuthClient(t, nil, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	auth.Socialite = &fakeSocialite{user: &auth.ProviderUser{ID: "1", Email: socialPtr("someone@gmail.com"), Name: "Jane Doe", Verified: true}}

	state := startSocialLoginHTTP(t, client, tenancytest.HostA, "google", socialAuthReturnURL)

	client.Travel(11 * time.Minute)

	res := callSocialCallbackHTTP(t, client, tenancytest.HostA, "google", state)
	res.AssertStatus(http.StatusBadRequest)

	if count := countHandoffCodes(t, client, a); count != 0 {
		t.Errorf("the expired state issued %d codes, want 0", count)
	}
}

// TestSocialAuthStateWorksOnlyOnce ports
// SocialAuthApiTest::testStateWorksOnlyOnce: the first callback answers the
// code, the second is refused, and exactly one code exists.
func TestSocialAuthStateWorksOnlyOnce(t *testing.T) {
	client := socialAuthClient(t, nil, nil)
	a, _ := tenancytest.TwoTenants(t, client)

	user := createSocialUser(t, client, a, "Jane Doe", "first@gmail.com", true)
	createSocialAccountRow(t, client, a, user.ID, "google", "77")
	auth.Socialite = &fakeSocialite{user: &auth.ProviderUser{ID: "77", Name: "Jane Doe"}}

	state := startSocialLoginHTTP(t, client, tenancytest.HostA, "google", socialAuthReturnURL)

	query := socialAuthCallbackQuery(t, client, tenancytest.HostA, "google", state)
	if query.Get("code") == "" {
		t.Errorf("the first callback query = %v, want the code", query)
	}

	res := callSocialCallbackHTTP(t, client, tenancytest.HostA, "google", state)
	res.AssertStatus(http.StatusBadRequest)

	if count := countHandoffCodes(t, client, a); count != 1 {
		t.Errorf("the hand-off codes count = %d, want 1", count)
	}
}

// TestSocialAuthStateStartedForAnotherProviderIsRefused ports
// SocialAuthApiTest::testStateStartedForAnotherProviderIsRefused: a google
// state presented to the facebook callback answers 400 and leaves the state
// unconsumed.
func TestSocialAuthStateStartedForAnotherProviderIsRefused(t *testing.T) {
	client := socialAuthClient(t, nil, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	auth.Socialite = &fakeSocialite{}

	state := startSocialLoginHTTP(t, client, tenancytest.HostA, "google", socialAuthReturnURL)

	res := callSocialCallbackHTTP(t, client, tenancytest.HostA, "facebook", state)
	res.AssertStatus(http.StatusBadRequest)

	row := socialAuthStateRow(t, client, a)
	if row.ConsumedAt != nil {
		t.Error("the state is consumed, want it open")
	}
}

// TestSocialAuthStateOfAnotherTenantHostIsRefused ports
// SocialAuthApiTest::testStateOfAnotherTenantHostIsRefused: a state started on
// one tenant is unknown to another tenant's host, which answers 400 and issues
// no code.
func TestSocialAuthStateOfAnotherTenantHostIsRefused(t *testing.T) {
	client := socialAuthClient(t, nil, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	auth.Socialite = &fakeSocialite{user: &auth.ProviderUser{ID: "1", Email: socialPtr("someone@gmail.com"), Name: "Jane Doe", Verified: true}}

	state := startSocialLoginHTTP(t, client, tenancytest.HostA, "google", socialAuthReturnURL)

	res := callSocialCallbackHTTP(t, client, tenancytest.HostB, "google", state)
	res.AssertStatus(http.StatusBadRequest)

	if count := countHandoffCodes(t, client, a); count != 0 {
		t.Errorf("the refused callback issued %d codes, want 0", count)
	}
}

// TestSocialAuthProviderErrorSendsTheBrowserBackWithAReasonOnly ports
// SocialAuthApiTest::
// testProviderErrorSendsTheBrowserBackWithAReasonOnly: a denied consent sends
// the browser back with the provider_denied reason and nothing else.
func TestSocialAuthProviderErrorSendsTheBrowserBackWithAReasonOnly(t *testing.T) {
	client := socialAuthClient(t, nil, nil)
	_, _ = tenancytest.TwoTenants(t, client)
	auth.Socialite = &fakeSocialite{}

	state := startSocialLoginHTTP(t, client, tenancytest.HostA, "google", socialAuthReturnURL)

	query := socialAuthCallbackQuery(t, client, tenancytest.HostA, "google", state, "error=access_denied")
	if len(query) != 1 || query.Get("error") != "provider_denied" {
		t.Errorf("the denied callback query = %v, want only provider_denied", query)
	}
}

// TestSocialAuthProviderFailureSendsTheBrowserBackWithAReason ports
// SocialAuthApiTest::testProviderFailureSendsTheBrowserBackWithAReason: a
// provider failure sends the browser back with the provider_failed reason.
func TestSocialAuthProviderFailureSendsTheBrowserBackWithAReason(t *testing.T) {
	client := socialAuthClient(t, nil, nil)
	_, _ = tenancytest.TwoTenants(t, client)
	auth.Socialite = &fakeSocialite{err: &auth.SocialiteError{Provider: "google", Reason: "invalid_grant"}}

	state := startSocialLoginHTTP(t, client, tenancytest.HostA, "google", socialAuthReturnURL)

	query := socialAuthCallbackQuery(t, client, tenancytest.HostA, "google", state)
	if len(query) != 1 || query.Get("error") != "provider_failed" {
		t.Errorf("the failed callback query = %v, want only provider_failed", query)
	}
}

// ---- callback: code and exchange ----------------------------------------------------------------------

// TestSocialAuthRedirectCarriesACodeAndNeverAToken ports
// SocialAuthApiTest::testRedirectCarriesACodeAndNeverAToken: the callback
// answers the return URL with the one-time code and complete=true, never a
// token; the response is no-store and the code is stored hashed.
func TestSocialAuthRedirectCarriesACodeAndNeverAToken(t *testing.T) {
	client := socialAuthClient(t, nil, nil)
	a, _ := tenancytest.TwoTenants(t, client)

	user := createSocialUser(t, client, a, "Jane Doe", "someone@gmail.com", true)
	createSocialAccountRow(t, client, a, user.ID, "google", "5")
	auth.Socialite = &fakeSocialite{user: &auth.ProviderUser{ID: "5", Email: socialPtr("someone@gmail.com"), Name: "Jane Doe", Verified: true}}

	state := startSocialLoginHTTP(t, client, tenancytest.HostA, "google", socialAuthReturnURL)
	res := callSocialCallbackHTTP(t, client, tenancytest.HostA, "google", state)
	res.AssertStatus(http.StatusFound)

	location := res.Header.Get("Location")
	query := socialQuery(t, location)

	if len(query) != 2 || query.Get("complete") != "true" {
		t.Fatalf("the callback query = %v, want exactly code and complete=true", query)
	}
	code := query.Get("code")
	if !regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`).MatchString(code) {
		t.Errorf("the code %q is not a 43-character base64url string", code)
	}
	if strings.Contains(location, "token") {
		t.Errorf("the callback location %q carries a token", location)
	}
	if got := res.Header.Get("Cache-Control"); got != "no-store" {
		t.Errorf("the callback's Cache-Control = %q, want no-store", got)
	}
	if count := countUserTokens(t, client, a, user.ID); count != 0 {
		t.Errorf("the user holds %d tokens before the exchange, want 0", count)
	}

	// The code is stored hashed, never in the clear.
	var rawHash int
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		rawHash, err = model.Query[auth.LoginHandoffCode]().WhereEq("code_hash", code).Count(ctx)

		return err
	}); err != nil {
		t.Fatalf("looking for the clear-text code: %v", err)
	}
	if rawHash != 0 {
		t.Errorf("the clear-text code is stored, want the hash")
	}

	var hashed int
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		hashed, err = model.Query[auth.LoginHandoffCode]().
			WhereEq("code_hash", sha256HexLocal(code)).
			WhereEq("user_id", user.ID).
			Count(ctx)

		return err
	}); err != nil {
		t.Fatalf("looking for the hashed code: %v", err)
	}
	if hashed != 1 {
		t.Errorf("the hashed code rows = %d, want 1 for the user", hashed)
	}
}

// TestSocialAuthHashRoutersKeepTheirFragment ports
// SocialAuthApiTest::testHashRoutersKeepTheirFragment: a return URL carrying a
// hash-router fragment keeps it, the code landing in the query before it.
func TestSocialAuthHashRoutersKeepTheirFragment(t *testing.T) {
	client := socialAuthClient(t, nil, nil)
	a, _ := tenancytest.TwoTenants(t, client)

	user := createSocialUser(t, client, a, "Jane Doe", "hash-router@gmail.com", true)
	createSocialAccountRow(t, client, a, user.ID, "google", "6")
	auth.Socialite = &fakeSocialite{user: &auth.ProviderUser{ID: "6", Name: "Jane Doe"}}

	state := startSocialLoginHTTP(t, client, tenancytest.HostA, "google", socialAuthFront+"/#/authentication")
	res := callSocialCallbackHTTP(t, client, tenancytest.HostA, "google", state)
	res.AssertStatus(http.StatusFound)

	location := res.Header.Get("Location")
	pattern := regexp.MustCompile(`^https://app\.example\.test/\?code=[A-Za-z0-9_-]{43}&complete=true#/authentication$`)
	if !pattern.MatchString(location) {
		t.Errorf("the callback location %q does not keep the hash-router fragment", location)
	}
}

// TestSocialAuthExchangeReturnsATokenThatWorks ports
// SocialAuthApiTest::testExchangeReturnsATokenThatWorks: the exchange answers
// the complete login with a token and an expiry, and the token authenticates.
func TestSocialAuthExchangeReturnsATokenThatWorks(t *testing.T) {
	client := socialAuthClient(t, nil, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	setupTokenTenant(t, client, &a)

	user := createSocialUser(t, client, a, "Jane Doe", "someone@gmail.com", true)
	createSocialAccountRow(t, client, a, user.ID, "google", "5")

	// The PHP test builds the user with makeStudent, so the student role's
	// user_read_self permission (the AuthPermissionSeeder grant) lets the
	// UserPolicy@view the profile me request checks pass. The Go test
	// harness does not run the seeder on the tenant, so the test grants the
	// permission directly and creates the categories table the interests
	// eager load reads, the way setupProfileUser does.
	ensureTable(t, client, a, "categories", categoriesDDL)
	grantPolicyPermission(t, client, a, &user, string(auth.PermissionUserReadSelf))

	code := socialAuthLoginURLCode(t, client, tenancytest.HostA, "google", &auth.ProviderUser{
		ID: "5", Email: socialPtr("someone@gmail.com"), Name: "Jane Doe", Verified: true,
	})

	exchange := socialExchangeHTTP(t, client, tenancytest.HostA, code, handoffVerifier)
	exchange.AssertOK()
	body := exchange.JSON[socialExchangeBody]()
	if !body.Data.Complete || body.Data.Token == "" || body.Data.ExpiresAt == nil {
		t.Fatalf("the exchange answered %+v, want the complete token", body.Data)
	}

	profile := client.Do(apiRequest(http.MethodGet, "/api/profile/me", tenancytest.HostA, "Bearer "+body.Data.Token, nil))
	profile.AssertOK()
	if got := profile.JSON[socialAuthProfileBody]().Data.Email; got != "someone@gmail.com" {
		t.Errorf("the profile email = %q, want someone@gmail.com", got)
	}
}

// TestSocialAuthExchangeHonoursRememberMe ports
// SocialAuthApiTest::testExchangeHonoursRememberMe: with the remember-me
// config on, the exchanged token lives a calendar month.
func TestSocialAuthExchangeHonoursRememberMe(t *testing.T) {
	client := socialAuthClient(t, nil, map[string]any{"ulams_auth.socialite_remember_me": true})
	a, _ := tenancytest.TwoTenants(t, client)
	setupTokenTenant(t, client, &a)

	user := createSocialUser(t, client, a, "Jane Doe", "x@gmail.com", true)
	createSocialAccountRow(t, client, a, user.ID, "google", "8")

	code := socialAuthLoginURLCode(t, client, tenancytest.HostA, "google", &auth.ProviderUser{
		ID: "8", Email: socialPtr("x@gmail.com"), Name: "Jane Doe",
	})

	socialExchangeHTTP(t, client, tenancytest.HostA, code, handoffVerifier).AssertOK()

	var token passport.AccessToken
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		tokens, err := model.Query[passport.AccessToken]().WhereEq("user_id", user.ID).Get(ctx)
		if err != nil {
			return err
		}
		if len(tokens) == 0 {
			return fmt.Errorf("the user holds no token")
		}
		token = tokens[0]

		return nil
	}); err != nil {
		t.Fatalf("reading the token: %v", err)
	}
	if token.ExpiresAt == nil {
		t.Fatal("the token carries no expiry")
	}

	want := token.CreatedAt.AddDate(0, 1, 0)
	if token.ExpiresAt.Format("2006-01-02") != want.Format("2006-01-02") {
		t.Errorf("the token expires at %s, want %s", token.ExpiresAt.Format("2006-01-02"), want.Format("2006-01-02"))
	}
}

// TestSocialAuthCodeWorksOnlyOnce ports
// SocialAuthApiTest::testCodeWorksOnlyOnce: the first exchange mints the
// token, the second is refused, and the user holds exactly one token.
func TestSocialAuthCodeWorksOnlyOnce(t *testing.T) {
	client := socialAuthClient(t, nil, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	setupTokenTenant(t, client, &a)

	user := createSocialUser(t, client, a, "Jane Doe", "x@gmail.com", true)
	createSocialAccountRow(t, client, a, user.ID, "google", "9")

	code := socialAuthLoginURLCode(t, client, tenancytest.HostA, "google", &auth.ProviderUser{
		ID: "9", Email: socialPtr("x@gmail.com"), Name: "Jane Doe",
	})

	socialExchangeHTTP(t, client, tenancytest.HostA, code, handoffVerifier).AssertOK()
	socialExchangeHTTP(t, client, tenancytest.HostA, code, handoffVerifier).AssertStatus(http.StatusBadRequest)

	if count := countUserTokens(t, client, a, user.ID); count != 1 {
		t.Errorf("the user holds %d tokens, want 1", count)
	}
}

// TestSocialAuthCodeWithoutOrWithTheWrongVerifierIsUselessAndBurned ports
// SocialAuthApiTest::
// testCodeWithoutOrWithTheWrongVerifierIsUselessAndBurned: a missing verifier
// answers 422, a wrong verifier burns the code, and even the real verifier
// cannot redeem it afterwards.
func TestSocialAuthCodeWithoutOrWithTheWrongVerifierIsUselessAndBurned(t *testing.T) {
	client := socialAuthClient(t, nil, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	setupTokenTenant(t, client, &a)

	user := createSocialUser(t, client, a, "Jane Doe", "x@gmail.com", true)
	createSocialAccountRow(t, client, a, user.ID, "google", "9")

	code := socialAuthLoginURLCode(t, client, tenancytest.HostA, "google", &auth.ProviderUser{
		ID: "9", Email: socialPtr("x@gmail.com"), Name: "Jane Doe",
	})

	// A missing verifier answers the 422 validation shape.
	missing := client.Do(apiRequest(http.MethodPost, "/api/auth/social/exchange", tenancytest.HostA, "", map[string]any{"code": code}))
	missing.AssertStatus(http.StatusUnprocessableEntity)

	// A wrong verifier burns the code.
	socialExchangeHTTP(t, client, tenancytest.HostA, code, strings.Repeat("w", 43)).AssertStatus(http.StatusBadRequest)

	// Even the real verifier cannot redeem the burned code.
	socialExchangeHTTP(t, client, tenancytest.HostA, code, handoffVerifier).AssertStatus(http.StatusBadRequest)

	if count := countUserTokens(t, client, a, user.ID); count != 0 {
		t.Errorf("the user holds %d tokens, want 0", count)
	}
}

// TestSocialAuthCodeExpiresAfterSixtySeconds ports
// SocialAuthApiTest::testCodeExpiresAfterSixtySeconds: a code older than the
// sixty-second lifetime answers 400.
func TestSocialAuthCodeExpiresAfterSixtySeconds(t *testing.T) {
	client := socialAuthClient(t, nil, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	setupTokenTenant(t, client, &a)

	user := createSocialUser(t, client, a, "Jane Doe", "x@gmail.com", true)
	createSocialAccountRow(t, client, a, user.ID, "google", "9")

	code := socialAuthLoginURLCode(t, client, tenancytest.HostA, "google", &auth.ProviderUser{
		ID: "9", Email: socialPtr("x@gmail.com"), Name: "Jane Doe",
	})

	client.Travel(61 * time.Second)

	socialExchangeHTTP(t, client, tenancytest.HostA, code, handoffVerifier).AssertStatus(http.StatusBadRequest)
}

// TestSocialAuthCodeCannotBeRedeemedOnAnotherTenantHost ports
// SocialAuthApiTest::testCodeCannotBeRedeemedOnAnotherTenantHost: a code
// issued on one tenant is unknown to another tenant's host, which answers 400
// and mints no token.
func TestSocialAuthCodeCannotBeRedeemedOnAnotherTenantHost(t *testing.T) {
	client := socialAuthClient(t, nil, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	setupTokenTenant(t, client, &a)

	user := createSocialUser(t, client, a, "Jane Doe", "x@gmail.com", true)
	createSocialAccountRow(t, client, a, user.ID, "google", "9")

	code := socialAuthLoginURLCode(t, client, tenancytest.HostA, "google", &auth.ProviderUser{
		ID: "9", Email: socialPtr("x@gmail.com"), Name: "Jane Doe",
	})

	socialExchangeHTTP(t, client, tenancytest.HostB, code, handoffVerifier).AssertStatus(http.StatusBadRequest)

	if count := countUserTokens(t, client, a, user.ID); count != 0 {
		t.Errorf("the user holds %d tokens, want 0", count)
	}
}

// TestSocialAuthMalformedAndUnknownCodesAreRefused ports
// SocialAuthApiTest::testMalformedAndUnknownCodesAreRefused: a malformed code,
// an unknown code, a malformed verifier and a missing code each answer their
// status.
func TestSocialAuthMalformedAndUnknownCodesAreRefused(t *testing.T) {
	client := socialAuthClient(t, nil, nil)
	_, _ = tenancytest.TwoTenants(t, client)
	auth.Socialite = &fakeSocialite{}

	socialExchangeHTTP(t, client, tenancytest.HostA, "nope", handoffVerifier).AssertStatus(http.StatusBadRequest)
	socialExchangeHTTP(t, client, tenancytest.HostA, strings.Repeat("u", 43), handoffVerifier).AssertStatus(http.StatusBadRequest)

	shortVerifier := client.Do(apiRequest(http.MethodPost, "/api/auth/social/exchange", tenancytest.HostA, "", map[string]any{
		"code":     strings.Repeat("u", 43),
		"verifier": "short",
	}))
	shortVerifier.AssertStatus(http.StatusUnprocessableEntity)

	empty := client.Do(apiRequest(http.MethodPost, "/api/auth/social/exchange", tenancytest.HostA, "", map[string]any{}))
	empty.AssertStatus(http.StatusUnprocessableEntity)
}

// TestSocialAuthUserDeactivatedBetweenCallbackAndExchangeGetsNoToken ports
// SocialAuthApiTest::
// testUserDeactivatedBetweenCallbackAndExchangeGetsNoToken: a user deactivated
// between the callback and the exchange gets no token.
func TestSocialAuthUserDeactivatedBetweenCallbackAndExchangeGetsNoToken(t *testing.T) {
	client := socialAuthClient(t, nil, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	setupTokenTenant(t, client, &a)

	user := createSocialUser(t, client, a, "Jane Doe", "x@gmail.com", true)
	createSocialAccountRow(t, client, a, user.ID, "google", "9")

	code := socialAuthLoginURLCode(t, client, tenancytest.HostA, "google", &auth.ProviderUser{
		ID: "9", Email: socialPtr("x@gmail.com"), Name: "Jane Doe",
	})

	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		_, err := db.Exec(ctx, "update users set is_active = false where id = ?", user.ID)

		return err
	}); err != nil {
		t.Fatalf("deactivating the user: %v", err)
	}

	socialExchangeHTTP(t, client, tenancytest.HostA, code, handoffVerifier).AssertStatus(http.StatusBadRequest)

	if count := countUserTokens(t, client, a, user.ID); count != 0 {
		t.Errorf("the user holds %d tokens, want 0", count)
	}
}

// ---- who may sign in ----------------------------------------------------------------------------------

// TestSocialAuthInactiveOrUnconfirmedLinkedUsersGetAReasonAndNoCode ports
// SocialAuthApiTest::
// testInactiveOrUnconfirmedLinkedUsersGetAReasonAndNoCode: an inactive linked
// user answers account_unavailable and an unconfirmed one email_unverified;
// neither issues a code.
func TestSocialAuthInactiveOrUnconfirmedLinkedUsersGetAReasonAndNoCode(t *testing.T) {
	client := socialAuthClient(t, nil, nil)
	a, _ := tenancytest.TwoTenants(t, client)

	// The inactive linked user.
	inactive := createSocialUser(t, client, a, "Jane Doe", "inactive@gmail.com", true)
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		_, err := db.Exec(ctx, "update users set is_active = false where id = ?", inactive.ID)

		return err
	}); err != nil {
		t.Fatalf("deactivating the user: %v", err)
	}
	createSocialAccountRow(t, client, a, inactive.ID, "google", "31")
	auth.Socialite = &fakeSocialite{user: &auth.ProviderUser{ID: "31", Name: "Jane Doe"}}

	state := startSocialLoginHTTP(t, client, tenancytest.HostA, "google", socialAuthReturnURL)
	query := socialAuthCallbackQuery(t, client, tenancytest.HostA, "google", state)
	if len(query) != 1 || query.Get("error") != "account_unavailable" {
		t.Errorf("the inactive user's callback query = %v, want account_unavailable", query)
	}

	// The unconfirmed linked user.
	unconfirmed := createSocialUser(t, client, a, "Jane Doe", "unconfirmed@gmail.com", false)
	createSocialAccountRow(t, client, a, unconfirmed.ID, "google", "32")
	auth.Socialite = &fakeSocialite{user: &auth.ProviderUser{ID: "32", Name: "Jane Doe"}}

	dispatched := eventtest.New(client, eventtest.Only(auth.AccountRegistered{}))

	state = startSocialLoginHTTP(t, client, tenancytest.HostA, "google", socialAuthReturnURL)
	query = socialAuthCallbackQuery(t, client, tenancytest.HostA, "google", state)
	if len(query) != 1 || query.Get("error") != "email_unverified" {
		t.Errorf("the unconfirmed user's callback query = %v, want email_unverified", query)
	}

	dispatched.AssertDispatched(func(e auth.AccountRegistered) bool {
		return e.User.Email != nil && *e.User.Email == "unconfirmed@gmail.com"
	})

	if count := countHandoffCodes(t, client, a); count != 0 {
		t.Errorf("the hand-off codes count = %d, want 0", count)
	}
}

// ---- linking by e-mail --------------------------------------------------------------------------------

// TestSocialAuthLinksAnExistingAccountWhenGoogleVouchesForATrustedDomain ports
// SocialAuthApiTest::
// testLinksAnExistingAccountWhenGoogleVouchesForATrustedDomain: an existing
// account is linked by e-mail when the provider vouches for a trusted-domain
// address, and the exchange completes.
func TestSocialAuthLinksAnExistingAccountWhenGoogleVouchesForATrustedDomain(t *testing.T) {
	client := socialAuthClient(t, nil, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	setupTokenTenant(t, client, &a)

	user := createSocialUser(t, client, a, "Owner Account", "owner@gmail.com", true)

	code := socialAuthLoginURLCode(t, client, tenancytest.HostA, "google", &auth.ProviderUser{
		ID: "41", Email: socialPtr("Owner@Gmail.com"), Name: "Owner Account", Verified: true,
	})

	account := findSocialAccount(t, client, a, "google", "41")
	if account == nil || account.UserID != user.ID {
		t.Errorf("the social account = %v, want it linked to the owner %d", account, user.ID)
	}

	socialExchangeHTTP(t, client, tenancytest.HostA, code, handoffVerifier).AssertOK()
}

// TestSocialAuthStringTrueFromTheProviderCountsAsVerified ports
// SocialAuthApiTest::testStringTrueFromTheProviderCountsAsVerified: the
// provider's verification of the address counts, and the account is linked.
// The Go ProviderUser carries the verified flag as a bool the Socialite client
// parses, so the string "true" arrives already as true here.
func TestSocialAuthStringTrueFromTheProviderCountsAsVerified(t *testing.T) {
	client := socialAuthClient(t, nil, nil)
	a, _ := tenancytest.TwoTenants(t, client)

	user := createSocialUser(t, client, a, "Owner Account", "owner@gmail.com", true)

	socialAuthLoginURLCode(t, client, tenancytest.HostA, "google", &auth.ProviderUser{
		ID: "41", Email: socialPtr("owner@gmail.com"), Name: "Owner Account", Verified: true,
	})

	account := findSocialAccount(t, client, a, "google", "41")
	if account == nil || account.UserID != user.ID {
		t.Errorf("the social account = %v, want it linked to the owner %d", account, user.ID)
	}
}

// TestSocialAuthDoesNotLinkWhenTheProviderDoesNotVouchForTheAddress ports
// SocialAuthApiTest::
// testDoesNotLinkWhenTheProviderDoesNotVouchForTheAddress: when the provider
// does not vouch for the address, the callback answers link_required and links
// nothing. The PHP data provider's false, "false" and null all mean "not
// vouched"; the Go ProviderUser carries a single bool, so each case is a
// separate identity answering the same refusal.
func TestSocialAuthDoesNotLinkWhenTheProviderDoesNotVouchForTheAddress(t *testing.T) {
	client := socialAuthClient(t, nil, nil)
	a, _ := tenancytest.TwoTenants(t, client)

	user := createSocialUser(t, client, a, "Owner Account", "owner@gmail.com", true)

	for i, providerID := range []string{"40", "41", "42"} {
		auth.Socialite = &fakeSocialite{user: &auth.ProviderUser{
			ID: providerID, Email: socialPtr("owner@gmail.com"), Name: "Owner Account", Verified: false,
		}}

		state := startSocialLoginHTTP(t, client, tenancytest.HostA, "google", socialAuthReturnURL)
		query := socialAuthCallbackQuery(t, client, tenancytest.HostA, "google", state)
		if len(query) != 1 || query.Get("error") != "link_required" {
			t.Errorf("the unvouched callback %d query = %v, want link_required", i, query)
		}
	}

	if account := findSocialAccount(t, client, a, "google", "40"); account != nil {
		t.Errorf("the social account = %v, want none", account)
	}
	if count := countHandoffCodes(t, client, a); count != 0 {
		t.Errorf("the hand-off codes count = %d, want 0", count)
	}
	_ = user
}

// TestSocialAuthDoesNotLinkForDomainsTheProviderIsNotAuthoritativeFor ports
// SocialAuthApiTest::
// testDoesNotLinkForDomainsTheProviderIsNotAuthoritativeFor: an address on a
// domain the provider is not authoritative for answers link_required. The PHP
// test then lists the organisation's own domain through Config::set; the Go
// port reads the trusted domains from the environment at registration, so the
// configured-domain half lives in its own test.
func TestSocialAuthDoesNotLinkForDomainsTheProviderIsNotAuthoritativeFor(t *testing.T) {
	client := socialAuthClient(t, nil, nil)
	a, _ := tenancytest.TwoTenants(t, client)

	user := createSocialUser(t, client, a, "Owner Account", "owner@acme.example", true)

	auth.Socialite = &fakeSocialite{user: &auth.ProviderUser{
		ID: "42", Email: socialPtr("owner@acme.example"), Name: "Owner Account", Verified: true,
	}}

	state := startSocialLoginHTTP(t, client, tenancytest.HostA, "google", socialAuthReturnURL)
	query := socialAuthCallbackQuery(t, client, tenancytest.HostA, "google", state)
	if len(query) != 1 || query.Get("error") != "link_required" {
		t.Errorf("the untrusted-domain callback query = %v, want link_required", query)
	}

	if account := findSocialAccount(t, client, a, "google", "42"); account != nil {
		t.Errorf("the social account = %v, want none", account)
	}
	_ = user
}

// TestSocialAuthLinksForAConfiguredTrustedDomain is the second half of
// SocialAuthApiTest::testDoesNotLinkForDomainsTheProviderIsNotAuthoritativeFor:
// an operator lists the organisation's own Google Workspace domain through the
// trusted-domains environment, and the address links.
//
// The trusted-domains variable is the auth package's static config, which
// loadStaticConfig reads into the package globals at registration. The
// tenancytest.TwoTenants throwaway registration re-registers the package from
// the process environment, so the test sets the variable with t.Setenv (the
// process environment) rather than through the client's laraveltest.Env, and
// both registrations load the same value. See port/packages/auth/deviations.md.
func TestSocialAuthLinksForAConfiguredTrustedDomain(t *testing.T) {
	t.Setenv("AUTH_SOCIAL_GOOGLE_TRUSTED_DOMAINS", "acme.example")
	client := socialAuthClient(t, nil, nil)
	a, _ := tenancytest.TwoTenants(t, client)

	user := createSocialUser(t, client, a, "Owner Account", "owner@acme.example", true)

	auth.Socialite = &fakeSocialite{user: &auth.ProviderUser{
		ID: "42", Email: socialPtr("owner@acme.example"), Name: "Owner Account", Verified: true,
	}}

	state := startSocialLoginHTTP(t, client, tenancytest.HostA, "google", socialAuthReturnURL)
	query := socialAuthCallbackQuery(t, client, tenancytest.HostA, "google", state)
	if query.Get("code") == "" {
		t.Errorf("the configured-domain callback query = %v, want the code", query)
	}

	account := findSocialAccount(t, client, a, "google", "42")
	if account == nil || account.UserID != user.ID {
		t.Errorf("the social account = %v, want it linked to the owner %d", account, user.ID)
	}
}

// TestSocialAuthNeverLinksAdminsTutorsOrSuperadminsByEmail ports
// SocialAuthApiTest::testNeverLinksAdminsTutorsOrSuperadminsByEmail: an admin,
// a tutor and a superadmin are never linked by e-mail; each answers
// link_required.
func TestSocialAuthNeverLinksAdminsTutorsOrSuperadminsByEmail(t *testing.T) {
	// The superadmin variable is the auth package's static config, which
	// loadStaticConfig reads into the package globals at registration. The
	// tenancytest.TwoTenants throwaway registration re-registers the package
	// from the process environment, so the test sets the variable with
	// t.Setenv (the process environment) rather than through the client's
	// laraveltest.Env, and both registrations load the same value. One client
	// provisions the tenants and sends the requests, so the tenant rows stay
	// visible to the requests. See port/packages/auth/deviations.md.
	t.Setenv("AUTH_SUPERADMIN_EMAIL", "boss@gmail.com")
	client := socialAuthClient(t, nil, nil)
	a, _ := tenancytest.TwoTenants(t, client)

	admin := createSocialUser(t, client, a, "Admin Account", "admin@gmail.com", true)
	socialAuthGrantRole(t, client, a, &admin, string(core.UserRoleAdmin))

	tutor := createSocialUser(t, client, a, "Tutor Account", "tutor@gmail.com", true)
	socialAuthGrantRole(t, client, a, &tutor, string(core.UserRoleTutor))

	super := createSocialUser(t, client, a, "Boss Account", "boss@gmail.com", true)

	for _, tc := range []struct {
		user       models.User
		providerID string
	}{
		{admin, "51"},
		{tutor, "52"},
		{super, "53"},
	} {
		auth.Socialite = &fakeSocialite{user: &auth.ProviderUser{
			ID: tc.providerID, Email: socialPtr(*tc.user.Email), Name: tc.user.Name, Verified: true,
		}}

		state := startSocialLoginHTTP(t, client, tenancytest.HostA, "google", socialAuthReturnURL)
		query := socialAuthCallbackQuery(t, client, tenancytest.HostA, "google", state)
		if len(query) != 1 || query.Get("error") != "link_required" {
			t.Errorf("the %s callback query = %v, want link_required", *tc.user.Email, query)
		}
		if account := findSocialAccount(t, client, a, "google", tc.providerID); account != nil {
			t.Errorf("the %s social account = %v, want none", *tc.user.Email, account)
		}
	}
}

// TestSocialAuthFacebookNeverLinksByEmail ports
// SocialAuthApiTest::testFacebookNeverLinksByEmail: facebook trusts no domain,
// so even a verified gmail address is never linked by e-mail.
func TestSocialAuthFacebookNeverLinksByEmail(t *testing.T) {
	client := socialAuthClient(t, nil, nil)
	a, _ := tenancytest.TwoTenants(t, client)

	user := createSocialUser(t, client, a, "Owner Account", "owner@gmail.com", true)

	auth.Socialite = &fakeSocialite{user: &auth.ProviderUser{
		ID: "61", Email: socialPtr("owner@gmail.com"), Name: "Owner Account", Verified: true,
	}}

	state := startSocialLoginHTTP(t, client, tenancytest.HostA, "facebook", socialAuthReturnURL)
	query := socialAuthCallbackQuery(t, client, tenancytest.HostA, "facebook", state)
	if len(query) != 1 || query.Get("error") != "link_required" {
		t.Errorf("the facebook callback query = %v, want link_required", query)
	}

	if account := findSocialAccount(t, client, a, "facebook", "61"); account != nil {
		t.Errorf("the facebook social account = %v, want none", account)
	}
	_ = user
}

// TestSocialAuthClaimingAnUnconfirmedAccountDropsTheSquattersPasswordAndTokens
// ports SocialAuthApiTest::
// testClaimingAnUnconfirmedAccountDropsTheSquattersPasswordAndTokens: when the
// provider vouches for an unconfirmed account's address, the squatter's
// password stops working, the squatter is signed out, and the real owner takes
// over.
func TestSocialAuthClaimingAnUnconfirmedAccountDropsTheSquattersPasswordAndTokens(t *testing.T) {
	client := socialAuthClient(t, nil, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	setupTokenTenant(t, client, &a)

	// The squatted account: unconfirmed, with a password of its own and a
	// token the squatter holds.
	squatted := createServiceUser(t, client, a, "Victim Account", "victim@gmail.com", "secret", false, true)
	createAccessTokenRows(t, client, a, squatted.ID)

	code := socialAuthLoginURLCode(t, client, tenancytest.HostA, "google", &auth.ProviderUser{
		ID: "71", Email: socialPtr("victim@gmail.com"), Name: "Victim Account", Verified: true,
	})

	// The claim verified the address.
	refreshed := socialAuthFindUser(t, client, a, "victim@gmail.com")
	if refreshed == nil || !refreshed.EmailVerified() {
		t.Fatalf("the claimed user = %v, want a verified email", refreshed)
	}

	// The squatter's password no longer works.
	login := client.Do(apiRequest(http.MethodPost, "/api/auth/login", tenancytest.HostA, "", map[string]any{
		"email":    "victim@gmail.com",
		"password": "secret",
	}))
	login.AssertStatus(http.StatusUnprocessableEntity)

	// The squatter is signed out.
	if count := countUnrevokedUserTokens(t, client, a, squatted.ID); count != 0 {
		t.Errorf("the squatter holds %d unrevoked tokens, want 0", count)
	}

	// The real owner completes the login.
	socialExchangeHTTP(t, client, tenancytest.HostA, code, handoffVerifier).AssertOK()
}

// TestSocialAuthLinkingNeverMarksAnUnverifiedAddressVerified ports
// SocialAuthApiTest::testLinkingNeverMarksAnUnverifiedAddressVerified: when
// the provider does not vouch for the address, linking never marks it verified.
func TestSocialAuthLinkingNeverMarksAnUnverifiedAddressVerified(t *testing.T) {
	client := socialAuthClient(t, nil, nil)
	a, _ := tenancytest.TwoTenants(t, client)

	createSocialUser(t, client, a, "Victim Account", "victim@gmail.com", false)

	auth.Socialite = &fakeSocialite{user: &auth.ProviderUser{
		ID: "72", Email: socialPtr("victim@gmail.com"), Name: "Victim Account", Verified: false,
	}}

	state := startSocialLoginHTTP(t, client, tenancytest.HostA, "google", socialAuthReturnURL)
	socialAuthCallbackQuery(t, client, tenancytest.HostA, "google", state)

	refreshed := socialAuthFindUser(t, client, a, "victim@gmail.com")
	if refreshed == nil {
		t.Fatal("the user vanished")
	}
	if refreshed.EmailVerified() {
		t.Error("the unvouched address is marked verified, want it unconfirmed")
	}
}

// ---- new accounts ------------------------------------------------------------------------------------

// TestSocialAuthCreatesAnAccountWithoutAPasswordWhenGoogleVouchesForTheAddress
// ports SocialAuthApiTest::
// testCreatesAnAccountWithoutAPasswordWhenGoogleVouchesForTheAddress: a new
// account is created verified, with the provider's name and no working
// password, and the exchange completes.
func TestSocialAuthCreatesAnAccountWithoutAPasswordWhenGoogleVouchesForTheAddress(t *testing.T) {
	client := socialAuthClient(t, nil, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	setupTokenTenant(t, client, &a)

	const email = "jane.doe@example.test"

	code := socialAuthLoginURLCode(t, client, tenancytest.HostA, "google", &auth.ProviderUser{
		ID: "81", Email: socialPtr(email), Name: "Jane Doe", Verified: true,
	})

	user := socialAuthFindUser(t, client, a, email)
	if user == nil {
		t.Fatal("the callback created no user")
	}
	if !user.EmailVerified() {
		t.Error("the created user is unverified, want verified")
	}
	if user.FirstName != "Jane" || user.LastName != "Doe" {
		t.Errorf("the created user's name = %q %q, want Jane Doe", user.FirstName, user.LastName)
	}
	if account := findSocialAccount(t, client, a, "google", "81"); account == nil || account.UserID != user.ID {
		t.Errorf("the social account = %v, want it linked to the created user", account)
	}

	// The social account carries no working password.
	for _, password := range []string{"1", "secret", ""} {
		login := client.Do(apiRequest(http.MethodPost, "/api/auth/login", tenancytest.HostA, "", map[string]any{
			"email":    email,
			"password": password,
		}))
		login.AssertStatus(http.StatusUnprocessableEntity)
	}

	socialExchangeHTTP(t, client, tenancytest.HostA, code, handoffVerifier).AssertOK()
}

// TestSocialAuthCreatesAnUnconfirmedAccountAndMailsAConfirmationWhenTheProviderDoesNotVouch
// ports SocialAuthApiTest::
// testCreatesAnUnconfirmedAccountAndMailsAConfirmationWhenTheProviderDoesNotVouch:
// a new account the provider does not vouch for is created unconfirmed, the
// AccountRegistered event fires, and no code is issued.
func TestSocialAuthCreatesAnUnconfirmedAccountAndMailsAConfirmationWhenTheProviderDoesNotVouch(t *testing.T) {
	client := socialAuthClient(t, nil, nil)
	a, _ := tenancytest.TwoTenants(t, client)

	const email = "newuser@example.test"

	auth.Socialite = &fakeSocialite{user: &auth.ProviderUser{
		ID: "82", Email: socialPtr(email), Name: "New User",
	}}

	dispatched := eventtest.New(client, eventtest.Only(auth.AccountRegistered{}))

	state := startSocialLoginHTTP(t, client, tenancytest.HostA, "google", socialAuthReturnURL)
	query := socialAuthCallbackQuery(t, client, tenancytest.HostA, "google", state)
	if len(query) != 1 || query.Get("error") != "email_unverified" {
		t.Errorf("the unvouched callback query = %v, want email_unverified", query)
	}

	user := socialAuthFindUser(t, client, a, email)
	if user == nil {
		t.Fatal("the callback created no user")
	}
	if user.EmailVerified() {
		t.Error("the created user is verified, want unconfirmed")
	}

	dispatched.AssertDispatched(func(e auth.AccountRegistered) bool {
		return e.User.Email != nil && *e.User.Email == email
	})

	if count := countHandoffCodes(t, client, a); count != 0 {
		t.Errorf("the hand-off codes count = %d, want 0", count)
	}
}

// TestSocialAuthPreUserFlowUsesTheSameCodeExchange ports
// SocialAuthApiTest::testPreUserFlowUsesTheSameCodeExchange: an identity
// without an e-mail stores a pre-user and answers the code with
// complete=false; the exchange answers the pre-user token, not a Passport
// token.
func TestSocialAuthPreUserFlowUsesTheSameCodeExchange(t *testing.T) {
	client := socialAuthClient(t, nil, nil)
	a, _ := tenancytest.TwoTenants(t, client)

	auth.Socialite = &fakeSocialite{user: &auth.ProviderUser{ID: "83", Name: "Pre User"}}

	state := startSocialLoginHTTP(t, client, tenancytest.HostA, "google", socialAuthReturnURL)
	query := socialAuthCallbackQuery(t, client, tenancytest.HostA, "google", state)

	if query.Get("complete") != "false" {
		t.Errorf("the callback complete = %q, want false", query.Get("complete"))
	}
	if query.Get("token") != "" {
		t.Errorf("the callback query carries a token %q, want none", query.Get("token"))
	}

	var preUser auth.PreUser
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		preUser, err = model.Query[auth.PreUser]().First(ctx)

		return err
	}); err != nil {
		t.Fatalf("reading the pre-user: %v", err)
	}
	if strings.Contains(query.Encode(), preUser.Token) {
		t.Errorf("the callback query %q leaks the pre-user token", query.Encode())
	}

	exchange := socialExchangeHTTP(t, client, tenancytest.HostA, query.Get("code"), handoffVerifier)
	exchange.AssertOK()
	body := exchange.JSON[socialExchangeBody]()
	if body.Data.Complete {
		t.Error("the exchange answered complete, want the pre-user flow")
	}
	if body.Data.PreUserToken != preUser.Token {
		t.Errorf("the exchange's pre_user_token = %q, want the pre-user's %q", body.Data.PreUserToken, preUser.Token)
	}
	if body.Data.Token != "" {
		t.Errorf("the exchange answered a token %q, want none", body.Data.Token)
	}
}

// TestSocialAuthCreatesUserFromPreUserAsUnconfirmed ports
// SocialAuthApiTest::testShouldCreateUserFromPreUserAsUnconfirmed: completing
// a pre-user's data creates the account unconfirmed, carrying the pre-user's
// name, and fires AccountRegistered.
func TestSocialAuthCreatesUserFromPreUserAsUnconfirmed(t *testing.T) {
	client := socialAuthClient(t, nil, nil)
	a, _ := tenancytest.TwoTenants(t, client)

	preUser := createPreUserRow(t, client, a, "pre-token-create", "google", "g-create")

	dispatched := eventtest.New(client, eventtest.Only(auth.AccountRegistered{}))

	res := client.Do(apiRequest(http.MethodPost, "/api/auth/social/complete/"+preUser.Token, tenancytest.HostA, "", map[string]any{
		"email": "completed@example.test",
	}))
	res.AssertOK()

	user := socialAuthFindUser(t, client, a, "completed@example.test")
	if user == nil {
		t.Fatal("the completion created no user")
	}
	if user.FirstName != "Pre" || user.LastName != "User" {
		t.Errorf("the created user's name = %q %q, want the pre-user's", user.FirstName, user.LastName)
	}
	if user.EmailVerified() {
		t.Error("the created user is verified, want unconfirmed")
	}

	dispatched.AssertDispatched(func(e auth.AccountRegistered) bool {
		return e.User.Email != nil && *e.User.Email == "completed@example.test"
	})
}

// TestSocialAuthCompleteRefusesAReturnUrlOutsideTheAllowList ports
// SocialAuthApiTest::testCompleteRefusesAReturnUrlOutsideTheAllowList: the
// completion refuses a return URL outside the allow-list and accepts one on
// the tenant front end.
func TestSocialAuthCompleteRefusesAReturnUrlOutsideTheAllowList(t *testing.T) {
	client := socialAuthClient(t, nil, nil)
	a, _ := tenancytest.TwoTenants(t, client)

	preUser := createPreUserRow(t, client, a, "pre-token-return", "google", "g-return")

	refused := client.Do(apiRequest(http.MethodPost, "/api/auth/social/complete/"+preUser.Token, tenancytest.HostA, "", map[string]any{
		"email":      "a@b.example",
		"return_url": "https://evil.example/",
	}))
	refused.AssertStatus(http.StatusUnprocessableEntity)
	if errs := refused.JSON[socialValidationBody]().Errors; len(errs["return_url"]) == 0 {
		t.Errorf("the refused return URL answered no return_url error, got %v", errs)
	}

	accepted := client.Do(apiRequest(http.MethodPost, "/api/auth/social/complete/"+preUser.Token, tenancytest.HostA, "", map[string]any{
		"email":      "a@b.example",
		"return_url": socialAuthFront + "/verify",
	}))
	accepted.AssertOK()
}

// TestSocialAuthDoesNotCreateUserFromPreUserWhenTokenExpired ports
// SocialAuthApiTest::testShouldNotCreateUserFromPreUserWhenTokenExpired: a
// pre-user older than the token lifetime answers 400 and creates no account.
func TestSocialAuthDoesNotCreateUserFromPreUserWhenTokenExpired(t *testing.T) {
	client := socialAuthClient(t, nil, nil)
	a, _ := tenancytest.TwoTenants(t, client)

	preUser := createPreUserRow(t, client, a, "pre-token-expired", "google", "g-expired-api")

	dispatched := eventtest.New(client, eventtest.Only(auth.AccountRegistered{}))

	client.Travel(12 * time.Minute)

	res := client.Do(apiRequest(http.MethodPost, "/api/auth/social/complete/"+preUser.Token, tenancytest.HostA, "", map[string]any{
		"email": "expired-api@example.test",
	}))
	res.AssertStatus(http.StatusBadRequest)

	dispatched.AssertNotDispatched[auth.AccountRegistered]()

	if socialAuthFindUser(t, client, a, "expired-api@example.test") != nil {
		t.Error("the expired token created a user, want none")
	}
}

// ---- data integrity ----------------------------------------------------------------------------------

// TestSocialAuthAProviderIdentityCanBeLinkedToOneAccountOnly ports
// SocialAuthApiTest::testAProviderIdentityCanBeLinkedToOneAccountOnly: the
// unique (provider, provider_id) index lets one provider identity link to one
// account only.
func TestSocialAuthAProviderIdentityCanBeLinkedToOneAccountOnly(t *testing.T) {
	client := socialAuthClient(t, nil, nil)
	a, _ := tenancytest.TwoTenants(t, client)

	user := createSocialUser(t, client, a, "Jane Doe", "unique@gmail.com", true)
	createSocialAccountRow(t, client, a, user.ID, "google", "99")

	err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		account := auth.SocialAccount{UserID: user.ID, Provider: "google", ProviderID: "99"}

		return model.Create(ctx, &account)
	})
	if !db.IsUniqueViolation(err) {
		t.Errorf("the duplicate identity error = %v (%T), want a unique violation", err, err)
	}
}

// TestSocialAuthPruneRemovesOldHandoffRows ports
// SocialAuthApiTest::testPruneRemovesOldHandoffRows: the prune command removes
// the hand-off rows that expired more than a day ago.
func TestSocialAuthPruneRemovesOldHandoffRows(t *testing.T) {
	client := socialAuthClient(t, nil, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	auth.Socialite = &fakeSocialite{}

	startSocialLoginHTTP(t, client, tenancytest.HostA, "google", socialAuthReturnURL)

	client.Travel(2 * 24 * time.Hour)

	runAuthCommand(t, client, a, &auth.PruneLoginHandoffCommand{}, "")

	if count := countHandoffStates(t, client, a); count != 0 {
		t.Errorf("the hand-off states count = %d after the prune, want 0", count)
	}
}

// ---- local helpers ------------------------------------------------------------------------------------

// base64Local answers the standard base64 of s, the PHP base64_encode of the
// legacy unsigned state.
func base64Local(s string) string {
	return base64.StdEncoding.EncodeToString([]byte(s))
}

// reverseLocal answers s reversed, the PHP strrev.
func reverseLocal(s string) string {
	runes := []rune(s)
	for i, j := 0, len(runes)-1; i < j; i, j = i+1, j-1 {
		runes[i], runes[j] = runes[j], runes[i]
	}

	return string(runes)
}

// expInt answers the state's expiry part as an integer.
func expInt(t *testing.T, exp string) int {
	t.Helper()

	var value int
	if _, err := fmt.Sscanf(exp, "%d", &value); err != nil {
		t.Fatalf("parsing the state expiry %q: %v", exp, err)
	}

	return value
}