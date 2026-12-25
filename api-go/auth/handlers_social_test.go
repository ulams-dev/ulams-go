package auth_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/webtest"

	"app/auth"
	"app/tenancy"
	"app/tenancy/tenancytest"
)

// This file ports the auth package's social login handler tests for the four
// handlers (task 101316): AuthApiController@socialRedirect, @socialCallback,
// @socialExchange and @completeSocialData. It covers the main behaviour the
// PHP SocialAuthApiTest asserts for these routes — the provider redirect and
// its validation, the callback (a new user, an existing social account, the
// pre-user flow, the trusted-domain linking rule, the provider error, the
// refused state), the exchange (the one-time code, the verifier mismatch, the
// token when complete) and the pre-user completion (the data, the expired
// token) — plus the two-tenant isolation test every new endpoint gets: the
// social accounts, pre users and hand-off states of tenant a are invisible to
// tenant b. The full 1:1 port of tests/API/SocialAuthApiTest.php and
// tests/API/ReturnUrlValidationTest.php lands in task 101338.
//
// The Socialite outbound HTTP is faked through the auth.Socialite seam the
// handlers build their service over, the Go counterpart of the PHP tests'
// Mockery mock of the SocialiteManager.

// socialReturnURL is the allow-listed return URL the tests start the login
// with: the tenant front end's origin (the FRONTEND_URL socialClient sets).
const socialReturnURL = "https://front.test/callback"

// socialExchangeBody decodes the exchange response's envelope. The complete
// branch carries data.token and data.expires_at; the incomplete branch
// carries data.pre_user_token.
type socialExchangeBody struct {
	Success bool   `json:"success"`
	Message string `json:"message"`
	Data    struct {
		Complete     bool       `json:"complete"`
		Token        string     `json:"token"`
		ExpiresAt    *time.Time `json:"expires_at"`
		PreUserToken string     `json:"pre_user_token"`
	} `json:"data"`
}

// socialErrorBody decodes the compat.Error envelope the handlers answer for
// an expected failure: {"success": false, "message": ...}.
type socialErrorBody struct {
	Success bool   `json:"success"`
	Message string `json:"message"`
}

// socialValidationBody decodes the Laravel 422 validation shape the handlers
// answer for a failed FormRequest: {"message": ..., "errors": {field: [...]}}.
type socialValidationBody struct {
	Message string              `json:"message"`
	Errors  map[string][]string `json:"errors"`
}

// startSocialLoginHTTP starts a social login over HTTP and answers the signed
// state from the provider redirect the handler answers.
func startSocialLoginHTTP(t *testing.T, client *laraveltest.Client, host, provider, returnUrl string) string {
	t.Helper()

	path := "/api/auth/social/" + provider + "?challenge=" + url.QueryEscape(handoffChallengeFor(t))
	if returnUrl != "" {
		path += "&return_url=" + url.QueryEscape(returnUrl)
	}

	res := client.Do(apiRequest(http.MethodGet, path, host, "", nil))
	res.AssertStatus(http.StatusFound)

	location := res.Header.Get("Location")
	parsed, err := url.Parse(location)
	if err != nil {
		t.Fatalf("parsing the redirect location %q: %v", location, err)
	}

	return parsed.Query().Get("state")
}

// callSocialCallbackHTTP calls the provider callback over HTTP and answers
// the response, so the caller asserts its status and reads its Location.
func callSocialCallbackHTTP(t *testing.T, client *laraveltest.Client, host, provider, state string, extra ...string) *webtest.Response {
	t.Helper()

	path := "/api/auth/social/" + provider + "/callback?state=" + url.QueryEscape(state)
	for _, kv := range extra {
		path += "&" + kv
	}

	return client.Do(apiRequest(http.MethodGet, path, host, "", nil))
}

// socialExchangeHTTP redeems a one-time code over HTTP.
func socialExchangeHTTP(t *testing.T, client *laraveltest.Client, host, code, verifier string) *webtest.Response {
	t.Helper()

	return client.Do(apiRequest(http.MethodPost, "/api/auth/social/exchange", host, "", map[string]any{
		"code":     code,
		"verifier": verifier,
	}))
}

// createPreUserRow stores a pre-user of tenant and answers it.
func createPreUserRow(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, token, provider, providerID string) auth.PreUser {
	t.Helper()

	firstName, lastName := "Pre", "User"
	var preUser auth.PreUser
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		preUser = auth.PreUser{
			FirstName:  &firstName,
			LastName:   &lastName,
			Token:      token,
			Provider:   provider,
			ProviderID: providerID,
		}

		return model.Create(ctx, &preUser)
	}); err != nil {
		t.Fatalf("creating the pre-user: %v", err)
	}

	return preUser
}

// createSocialAccountRow links a social identity to a user of tenant.
func createSocialAccountRow(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, userID int64, provider, providerID string) {
	t.Helper()

	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		account := auth.SocialAccount{UserID: userID, Provider: provider, ProviderID: providerID}

		return model.Create(ctx, &account)
	}); err != nil {
		t.Fatalf("creating the social account: %v", err)
	}
}

// findSocialAccount answers the tenant's social account of a provider
// identity, or nil.
func findSocialAccount(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, provider, providerID string) *auth.SocialAccount {
	t.Helper()

	var account *auth.SocialAccount
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		var err error
		account, err = auth.NewSocialAccountRepository().FindByProviderAndProviderId(ctx, provider, providerID)

		return err
	}); err != nil {
		t.Fatalf("finding the social account: %v", err)
	}

	return account
}

// findUserByEmail answers the tenant's user of an e-mail, or nil.
func findUserByEmail(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, email string) *auth.User {
	t.Helper()

	var user *auth.User
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		var err error
		user, err = auth.NewUserRepository().FindByEmail(ctx, email)

		return err
	}); err != nil {
		t.Fatalf("finding the user: %v", err)
	}

	return user
}

// TestSocialRedirectSendsTheBrowserToTheProvider ports
// AuthApiController@socialRedirect for a valid provider: the handler starts
// the login hand-off state and redirects to the provider's authorization URL
// carrying the signed state, keeping the return URL server-side.
func TestSocialRedirectSendsTheBrowserToTheProvider(t *testing.T) {
	client := socialClient(t)
	a, _ := tenancytest.TwoTenants(t, client)
	auth.Socialite = &fakeSocialite{}

	state := startSocialLoginHTTP(t, client, tenancytest.HostA, "google", socialReturnURL)
	if state == "" {
		t.Fatal("the redirect carried an empty state")
	}

	// The state row keeps the provider, the host, the return URL and the
	// challenge server-side; only its hash is stored.
	var row auth.LoginHandoffState
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		row, err = model.Query[auth.LoginHandoffState]().First(ctx)

		return err
	}); err != nil {
		t.Fatalf("reading the hand-off state: %v", err)
	}

	if row.Provider != "google" {
		t.Errorf("the state's provider = %q, want google", row.Provider)
	}
	if row.ReturnTo != socialReturnURL {
		t.Errorf("the state's return_to = %q, want %q", row.ReturnTo, socialReturnURL)
	}
	if row.Challenge != handoffChallengeFor(t) {
		t.Errorf("the state's challenge = %q, want the test challenge", row.Challenge)
	}
	if row.ConsumedAt != nil {
		t.Error("the state is consumed, want it open")
	}
}

// TestSocialRedirectRefusesBadInput ports the SocialAuthRequest validation:
// an unknown provider, a missing or malformed challenge and an un-allow-listed
// return URL each answer the 422 validation shape, and no state is started.
func TestSocialRedirectRefusesBadInput(t *testing.T) {
	client := socialClient(t)
	a, _ := tenancytest.TwoTenants(t, client)
	auth.Socialite = &fakeSocialite{}

	// An unknown provider.
	res := client.Do(apiRequest(http.MethodGet, "/api/auth/social/test?challenge="+url.QueryEscape(handoffChallengeFor(t)), tenancytest.HostA, "", nil))
	res.AssertStatus(http.StatusUnprocessableEntity)
	if errs := res.JSON[socialValidationBody]().Errors; len(errs["provider"]) == 0 {
		t.Errorf("the unknown provider answered no provider error, got %v", errs)
	}

	// A missing challenge.
	res = client.Do(apiRequest(http.MethodGet, "/api/auth/social/google", tenancytest.HostA, "", nil))
	res.AssertStatus(http.StatusUnprocessableEntity)
	if errs := res.JSON[socialValidationBody]().Errors; len(errs["challenge"]) == 0 {
		t.Errorf("the missing challenge answered no challenge error, got %v", errs)
	}

	// A malformed challenge.
	res = client.Do(apiRequest(http.MethodGet, "/api/auth/social/google?challenge=short", tenancytest.HostA, "", nil))
	res.AssertStatus(http.StatusUnprocessableEntity)
	if errs := res.JSON[socialValidationBody]().Errors; len(errs["challenge"]) == 0 {
		t.Errorf("the malformed challenge answered no challenge error, got %v", errs)
	}

	// An un-allow-listed return URL.
	res = client.Do(apiRequest(http.MethodGet, "/api/auth/social/google?challenge="+url.QueryEscape(handoffChallengeFor(t))+"&return_url="+url.QueryEscape("https://evil.example/steal"), tenancytest.HostA, "", nil))
	res.AssertStatus(http.StatusUnprocessableEntity)
	if errs := res.JSON[socialValidationBody]().Errors; len(errs["return_url"]) == 0 {
		t.Errorf("the un-allow-listed return URL answered no return_url error, got %v", errs)
	}

	// No state was started for any of them.
	var count int
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		count, err = model.Query[auth.LoginHandoffState]().Count(ctx)

		return err
	}); err != nil {
		t.Fatalf("counting the hand-off states: %v", err)
	}
	if count != 0 {
		t.Errorf("the refused redirects started %d states, want 0", count)
	}
}

// TestSocialCallbackNewUserExchangeMintsToken ports the callback and the
// exchange for a new user the provider vouches for: the callback creates the
// account, links the identity and answers the return URL with the one-time
// code; the exchange redeems it for the Passport token behind the login
// resource; and the code works only once.
func TestSocialCallbackNewUserExchangeMintsToken(t *testing.T) {
	client := socialClient(t)
	a, _ := tenancytest.TwoTenants(t, client)
	setupTokenTenant(t, client, &a)
	auth.Socialite = &fakeSocialite{user: &auth.ProviderUser{
		ID: "g-new", Email: socialPtr("newuser@gmail.com"), Name: "New User", Verified: true,
	}}

	state := startSocialLoginHTTP(t, client, tenancytest.HostA, "google", socialReturnURL)
	res := callSocialCallbackHTTP(t, client, tenancytest.HostA, "google", state, "code=code-new")
	res.AssertStatus(http.StatusFound)
	if got := res.Header.Get("Cache-Control"); got != "no-store" {
		t.Errorf("the callback's Cache-Control = %q, want no-store", got)
	}

	query := socialQuery(t, res.Header.Get("Location"))
	code := query.Get("code")
	if code == "" || query.Get("complete") != "true" {
		t.Fatalf("the callback query = %v, want the complete code", query)
	}

	// The exchange mints the token.
	exchange := socialExchangeHTTP(t, client, tenancytest.HostA, code, handoffVerifier)
	exchange.AssertOK()
	body := exchange.JSON[socialExchangeBody]()
	if !body.Data.Complete || body.Data.Token == "" || body.Data.ExpiresAt == nil {
		t.Errorf("the exchange answered %+v, want the complete token", body.Data)
	}

	// The callback created the user and linked the identity.
	user := findUserByEmail(t, client, a, "newuser@gmail.com")
	if user == nil || !user.EmailVerified() {
		t.Fatalf("the callback created no verified user, got %v", user)
	}
	if account := findSocialAccount(t, client, a, "google", "g-new"); account == nil || account.UserID != user.ID {
		t.Errorf("the social account = %v, want it linked to the created user", account)
	}

	// The code works only once.
	socialExchangeHTTP(t, client, tenancytest.HostA, code, handoffVerifier).AssertStatus(http.StatusBadRequest)
}

// TestSocialCallbackReusesAnExistingSocialAccount ports the callback for an
// identity already linked: the handler reuses the account's user and answers
// the code without creating a second user.
func TestSocialCallbackReusesAnExistingSocialAccount(t *testing.T) {
	client := socialClient(t)
	a, _ := tenancytest.TwoTenants(t, client)
	user := createSocialUser(t, client, a, "Jane Doe", "someone@gmail.com", true)
	createSocialAccountRow(t, client, a, user.ID, "google", "g-existing")
	auth.Socialite = &fakeSocialite{user: &auth.ProviderUser{
		ID: "g-existing", Email: socialPtr("someone@gmail.com"), Name: "Jane Doe", Verified: true,
	}}

	state := startSocialLoginHTTP(t, client, tenancytest.HostA, "google", socialReturnURL)
	res := callSocialCallbackHTTP(t, client, tenancytest.HostA, "google", state, "code=code-existing")
	res.AssertStatus(http.StatusFound)

	query := socialQuery(t, res.Header.Get("Location"))
	if query.Get("code") == "" || query.Get("complete") != "true" {
		t.Fatalf("the callback query = %v, want the complete code", query)
	}

	// No second user was created.
	if got := countUsers(t, client, a, "someone@gmail.com"); got != 1 {
		t.Errorf("the callback created %d users with the e-mail, want 1", got)
	}
}

// TestSocialCallbackPreUserFlow ports the callback for an identity the
// provider vouches no e-mail of: the handler stores a pre-user and answers
// the return URL with the code and complete=false; the exchange answers the
// pre-user token, not a Passport token.
func TestSocialCallbackPreUserFlow(t *testing.T) {
	client := socialClient(t)
	a, _ := tenancytest.TwoTenants(t, client)
	setupTokenTenant(t, client, &a)
	auth.Socialite = &fakeSocialite{user: &auth.ProviderUser{ID: "g-pre", Name: "Pre User"}}

	state := startSocialLoginHTTP(t, client, tenancytest.HostA, "google", socialReturnURL)
	res := callSocialCallbackHTTP(t, client, tenancytest.HostA, "google", state, "code=code-pre")
	res.AssertStatus(http.StatusFound)

	query := socialQuery(t, res.Header.Get("Location"))
	code := query.Get("code")
	if code == "" || query.Get("complete") != "false" {
		t.Fatalf("the callback query = %v, want the incomplete code", query)
	}

	// The pre-user was stored.
	var preUser auth.PreUser
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		preUser, err = model.Query[auth.PreUser]().First(ctx)

		return err
	}); err != nil {
		t.Fatalf("reading the pre-user: %v", err)
	}

	// The exchange answers the pre-user token, not a Passport token.
	exchange := socialExchangeHTTP(t, client, tenancytest.HostA, code, handoffVerifier)
	exchange.AssertOK()
	body := exchange.JSON[socialExchangeBody]()
	if body.Data.Complete {
		t.Errorf("the exchange answered complete, want the pre-user flow")
	}
	if body.Data.PreUserToken == "" || body.Data.PreUserToken != preUser.Token {
		t.Errorf("the exchange's pre_user_token = %q, want the pre-user's %q", body.Data.PreUserToken, preUser.Token)
	}
	if body.Data.Token != "" {
		t.Errorf("the exchange answered a token %q, want none", body.Data.Token)
	}
}

// TestSocialCallbackLinksByTrustedDomainOnly ports the trusted-domain linking
// rule: an existing account is linked by e-mail only when the provider
// vouches for the address and its domain is one the provider is authoritative
// for; an untrusted domain answers the link_required reason.
func TestSocialCallbackLinksByTrustedDomainOnly(t *testing.T) {
	client := socialClient(t)
	a, _ := tenancytest.TwoTenants(t, client)

	// The trusted domain: google vouches for a gmail.com address the owner
	// already holds — the account is linked and the code answered.
	owner := createSocialUser(t, client, a, "Owner Account", "owner@gmail.com", true)
	auth.Socialite = &fakeSocialite{user: &auth.ProviderUser{
		ID: "g-trusted", Email: socialPtr("Owner@Gmail.com"), Name: "Owner Account", Verified: true,
	}}

	state := startSocialLoginHTTP(t, client, tenancytest.HostA, "google", socialReturnURL)
	res := callSocialCallbackHTTP(t, client, tenancytest.HostA, "google", state, "code=code-trusted")
	res.AssertStatus(http.StatusFound)
	if query := socialQuery(t, res.Header.Get("Location")); query.Get("code") == "" {
		t.Errorf("the trusted-domain callback query = %v, want the code", query)
	}
	if account := findSocialAccount(t, client, a, "google", "g-trusted"); account == nil || account.UserID != owner.ID {
		t.Errorf("the trusted-domain account = %v, want it linked to the owner", account)
	}

	// The untrusted domain: the provider vouches for an address on a domain
	// it is not authoritative for — the link_required reason, no account.
	other := createSocialUser(t, client, a, "Other Account", "owner@acme.example", true)
	auth.Socialite = &fakeSocialite{user: &auth.ProviderUser{
		ID: "g-untrusted", Email: socialPtr("owner@acme.example"), Name: "Other Account", Verified: true,
	}}

	state = startSocialLoginHTTP(t, client, tenancytest.HostA, "google", socialReturnURL)
	res = callSocialCallbackHTTP(t, client, tenancytest.HostA, "google", state, "code=code-untrusted")
	res.AssertStatus(http.StatusFound)
	if query := socialQuery(t, res.Header.Get("Location")); query.Get("error") != "link_required" {
		t.Errorf("the untrusted-domain callback query = %v, want link_required", query)
	}
	if account := findSocialAccount(t, client, a, "google", "g-untrusted"); account != nil {
		t.Errorf("the untrusted-domain account = %v, want none", account)
	}
	_ = other
}

// TestSocialCallbackProviderErrorAndBadState ports the callback's failure
// paths: a denied consent answers the provider_denied reason, a provider
// failure answers provider_failed, and a state the service refuses answers
// the 400 the PHP controller maps the LoginHandoffException to.
func TestSocialCallbackProviderErrorAndBadState(t *testing.T) {
	client := socialClient(t)
	_, _ = tenancytest.TwoTenants(t, client)

	// A denied consent: the callback carries the provider's error parameter.
	auth.Socialite = &fakeSocialite{user: &auth.ProviderUser{ID: "g-denied", Name: "Denied"}}
	state := startSocialLoginHTTP(t, client, tenancytest.HostA, "google", socialReturnURL)
	res := callSocialCallbackHTTP(t, client, tenancytest.HostA, "google", state, "error=access_denied")
	res.AssertStatus(http.StatusFound)
	if query := socialQuery(t, res.Header.Get("Location")); query.Get("error") != "provider_denied" {
		t.Errorf("the denied callback query = %v, want provider_denied", query)
	}

	// A provider failure: the Socialite client errors.
	auth.Socialite = &fakeSocialite{err: &auth.SocialiteError{Provider: "google", Reason: "boom"}}
	state = startSocialLoginHTTP(t, client, tenancytest.HostA, "google", socialReturnURL)
	res = callSocialCallbackHTTP(t, client, tenancytest.HostA, "google", state, "code=code-failed")
	res.AssertStatus(http.StatusFound)
	if query := socialQuery(t, res.Header.Get("Location")); query.Get("error") != "provider_failed" {
		t.Errorf("the failed callback query = %v, want provider_failed", query)
	}

	// A state the service refuses: no state at all.
	res = callSocialCallbackHTTP(t, client, tenancytest.HostA, "google", "")
	res.AssertStatus(http.StatusBadRequest)
	errBody := res.JSON[socialErrorBody]()
	if errBody.Success {
		t.Errorf("the refused state answered success, want the error envelope")
	}
	if errBody.Message != "The login attempt is invalid or has expired. Start again." {
		t.Errorf("the refused state's message = %q", errBody.Message)
	}
}

// TestSocialExchangeRefusesAWrongVerifier ports the exchange's verifier check:
// a wrong verifier answers the 400 and burns the code, so even the real
// verifier cannot redeem it afterwards.
func TestSocialExchangeRefusesAWrongVerifier(t *testing.T) {
	client := socialClient(t)
	a, _ := tenancytest.TwoTenants(t, client)
	setupTokenTenant(t, client, &a)
	user := createSocialUser(t, client, a, "Jane Doe", "x@gmail.com", true)
	createSocialAccountRow(t, client, a, user.ID, "google", "g-verifier")
	auth.Socialite = &fakeSocialite{user: &auth.ProviderUser{
		ID: "g-verifier", Email: socialPtr("x@gmail.com"), Name: "Jane Doe", Verified: true,
	}}

	state := startSocialLoginHTTP(t, client, tenancytest.HostA, "google", socialReturnURL)
	res := callSocialCallbackHTTP(t, client, tenancytest.HostA, "google", state, "code=code-verifier")
	res.AssertStatus(http.StatusFound)
	code := socialQuery(t, res.Header.Get("Location")).Get("code")

	// The wrong verifier: the 400, and the code is burned.
	wrong := "verifier-0123456789012345678901234567890124"
	socialExchangeHTTP(t, client, tenancytest.HostA, code, wrong).AssertStatus(http.StatusBadRequest)
	socialExchangeHTTP(t, client, tenancytest.HostA, code, handoffVerifier).AssertStatus(http.StatusBadRequest)
}

// TestSocialExchangeValidation ports the SocialExchangeRequest validation: a
// missing code or a malformed verifier answers the 422 validation shape.
func TestSocialExchangeValidation(t *testing.T) {
	client := socialClient(t)
	_, _ = tenancytest.TwoTenants(t, client)
	auth.Socialite = &fakeSocialite{}

	res := client.Do(apiRequest(http.MethodPost, "/api/auth/social/exchange", tenancytest.HostA, "", map[string]any{
		"verifier": handoffVerifier,
	}))
	res.AssertStatus(http.StatusUnprocessableEntity)
	if errs := res.JSON[socialValidationBody]().Errors; len(errs["code"]) == 0 {
		t.Errorf("the missing code answered no code error, got %v", errs)
	}

	res = client.Do(apiRequest(http.MethodPost, "/api/auth/social/exchange", tenancytest.HostA, "", map[string]any{
		"code":     strings.Repeat("a", 43),
		"verifier": "short",
	}))
	res.AssertStatus(http.StatusUnprocessableEntity)
	if errs := res.JSON[socialValidationBody]().Errors; len(errs["verifier"]) == 0 {
		t.Errorf("the malformed verifier answered no verifier error, got %v", errs)
	}
}

// TestCompleteSocialDataCreatesTheUser ports AuthApiController@completeSocialData:
// the pre-user's missing data is completed and the account created, unconfirmed,
// carrying the pre-user's name.
func TestCompleteSocialDataCreatesTheUser(t *testing.T) {
	client := socialClient(t)
	a, _ := tenancytest.TwoTenants(t, client)
	preUser := createPreUserRow(t, client, a, "pre-token-abc", "google", "g-complete")

	res := client.Do(apiRequest(http.MethodPost, "/api/auth/social/complete/"+preUser.Token, tenancytest.HostA, "", map[string]any{
		"email": "complete@example.test",
	}))
	res.AssertOK()
	body := res.JSON[socialErrorBody]()
	if !body.Success || body.Message != "The data has been completed. Verification email has been sent." {
		t.Errorf("the completion answered %+v, want the success envelope", body)
	}

	// The account was created from the pre-user, unconfirmed.
	user := findUserByEmail(t, client, a, "complete@example.test")
	if user == nil {
		t.Fatal("the completion created no user")
	}
	if user.FirstName != "Pre" || user.LastName != "User" {
		t.Errorf("the created user's name = %q %q, want the pre-user's", user.FirstName, user.LastName)
	}
	if user.EmailVerified() {
		t.Error("the created user is verified, want unconfirmed")
	}

	// The pre-user was burned.
	var count int
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		count, err = model.Query[auth.PreUser]().Count(ctx)

		return err
	}); err != nil {
		t.Fatalf("counting the pre-users: %v", err)
	}
	if count != 0 {
		t.Errorf("the pre-users count = %d, want 0", count)
	}
}

// TestCompleteSocialDataRefusesAnExpiredToken ports the TokenExpiredException:
// a pre-user older than the token lifetime answers the 400 the PHP controller
// maps the AuthException to, and no account is created.
func TestCompleteSocialDataRefusesAnExpiredToken(t *testing.T) {
	client := socialClient(t)
	a, _ := tenancytest.TwoTenants(t, client)
	preUser := createPreUserRow(t, client, a, "pre-token-old", "google", "g-expired")

	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		_, err := db.Exec(ctx, "update pre_users set created_at = ? where id = ?",
			date.Now(ctx).Add(-12*time.Minute), preUser.ID)

		return err
	}); err != nil {
		t.Fatalf("backdating the pre-user: %v", err)
	}

	res := client.Do(apiRequest(http.MethodPost, "/api/auth/social/complete/pre-token-old", tenancytest.HostA, "", map[string]any{
		"email": "expired@example.test",
	}))
	res.AssertStatus(http.StatusBadRequest)
	body := res.JSON[socialErrorBody]()
	if body.Success {
		t.Errorf("the expired token answered success, want the error envelope")
	}
	if findUserByEmail(t, client, a, "expired@example.test") != nil {
		t.Error("the expired token created a user, want none")
	}
}

// TestCompleteSocialDataValidation ports the CompleteSocialDataRequest
// validation: an unknown token, an e-mail a user already holds and an
// un-allow-listed return URL each answer the 422 validation shape.
func TestCompleteSocialDataValidation(t *testing.T) {
	client := socialClient(t)
	a, _ := tenancytest.TwoTenants(t, client)
	preUser := createPreUserRow(t, client, a, "pre-token-val", "google", "g-val")
	createSocialUser(t, client, a, "Taken User", "taken@example.test", true)

	// An unknown token.
	res := client.Do(apiRequest(http.MethodPost, "/api/auth/social/complete/unknown-token", tenancytest.HostA, "", map[string]any{
		"email": "fresh@example.test",
	}))
	res.AssertStatus(http.StatusUnprocessableEntity)
	if errs := res.JSON[socialValidationBody]().Errors; len(errs["token"]) == 0 {
		t.Errorf("the unknown token answered no token error, got %v", errs)
	}

	// An e-mail a user already holds.
	res = client.Do(apiRequest(http.MethodPost, "/api/auth/social/complete/"+preUser.Token, tenancytest.HostA, "", map[string]any{
		"email": "taken@example.test",
	}))
	res.AssertStatus(http.StatusUnprocessableEntity)
	if errs := res.JSON[socialValidationBody]().Errors; len(errs["email"]) == 0 {
		t.Errorf("the taken e-mail answered no email error, got %v", errs)
	}

	// An un-allow-listed return URL.
	res = client.Do(apiRequest(http.MethodPost, "/api/auth/social/complete/"+preUser.Token, tenancytest.HostA, "", map[string]any{
		"email":      "fresh@example.test",
		"return_url": "https://evil.example/",
	}))
	res.AssertStatus(http.StatusUnprocessableEntity)
	if errs := res.JSON[socialValidationBody]().Errors; len(errs["return_url"]) == 0 {
		t.Errorf("the un-allow-listed return URL answered no return_url error, got %v", errs)
	}
}

// TestSocialHandlersTenantIsolation proves the two-tenant check: the social
// accounts, pre users and hand-off states of tenant a are invisible to tenant
// b — a's pre-user token is unknown to b, a's hand-off state is refused on
// b's host, and the same provider identity links to its own user on each
// tenant.
func TestSocialHandlersTenantIsolation(t *testing.T) {
	client := socialClient(t)
	a, b := tenancytest.TwoTenants(t, client)
	setupTokenTenant(t, client, &a)
	setupTokenTenant(t, client, &b)

	// Tenant a: the pre-user flow with an identity the provider vouches no
	// e-mail of.
	auth.Socialite = &fakeSocialite{user: &auth.ProviderUser{ID: "iso-pre", Name: "Iso Pre"}}
	stateA := startSocialLoginHTTP(t, client, tenancytest.HostA, "google", socialReturnURL)
	resA := callSocialCallbackHTTP(t, client, tenancytest.HostA, "google", stateA, "code=iso-a")
	resA.AssertStatus(http.StatusFound)
	codeA := socialQuery(t, resA.Header.Get("Location")).Get("code")

	exchangeA := socialExchangeHTTP(t, client, tenancytest.HostA, codeA, handoffVerifier)
	exchangeA.AssertOK()
	preTokenA := exchangeA.JSON[socialExchangeBody]().Data.PreUserToken
	if preTokenA == "" {
		t.Fatal("tenant a's exchange answered no pre-user token")
	}

	// Tenant b does not know a's pre-user token: the exists rule fails.
	client.Do(apiRequest(http.MethodPost, "/api/auth/social/complete/"+preTokenA, tenancytest.HostB, "", map[string]any{
		"email": "iso@b.test",
	})).AssertStatus(http.StatusUnprocessableEntity)

	// Tenant b does not know a's hand-off state: the state row lives in a's
	// database, so the callback on b's host refuses it.
	callSocialCallbackHTTP(t, client, tenancytest.HostB, "google", stateA, "code=iso-b").
		AssertStatus(http.StatusBadRequest)

	// The same provider identity on both tenants: each links to its own
	// user. Tenant a creates the user and the account; tenant b pre-creates
	// a local account with the same trusted-domain e-mail, and its callback
	// must claim that account — proving b's callback ran against b's
	// database. Had it seen a's social account, it would have reused a's
	// user and stored no account of its own.
	auth.Socialite = &fakeSocialite{user: &auth.ProviderUser{
		ID: "iso-2", Email: socialPtr("iso2@gmail.com"), Name: "Iso Two", Verified: true,
	}}

	stateA2 := startSocialLoginHTTP(t, client, tenancytest.HostA, "google", socialReturnURL)
	resA2 := callSocialCallbackHTTP(t, client, tenancytest.HostA, "google", stateA2, "code=iso-a2")
	resA2.AssertStatus(http.StatusFound)
	if socialQuery(t, resA2.Header.Get("Location")).Get("error") != "" {
		t.Errorf("tenant a's callback answered an error, want the code")
	}

	bUser := createSocialUser(t, client, b, "Iso Two", "iso2@gmail.com", true)

	stateB := startSocialLoginHTTP(t, client, tenancytest.HostB, "google", socialReturnURL)
	resB := callSocialCallbackHTTP(t, client, tenancytest.HostB, "google", stateB, "code=iso-b2")
	resB.AssertStatus(http.StatusFound)
	if got := socialQuery(t, resB.Header.Get("Location")).Get("error"); got != "" {
		t.Errorf("tenant b's callback answered the error %q, want the code", got)
	}

	accountB := findSocialAccount(t, client, b, "google", "iso-2")
	if accountB == nil {
		t.Fatal("tenant b stored no social account of its own")
	}
	if accountB.UserID != bUser.ID {
		t.Errorf("tenant b's account points to %d, want the pre-created user %d — b saw a's data",
			accountB.UserID, bUser.ID)
	}

	// Tenant a's account points at a's own user, not b's.
	accountA := findSocialAccount(t, client, a, "google", "iso-2")
	if accountA == nil {
		t.Fatal("tenant a stored no social account")
	}
	aUser := findUserByEmail(t, client, a, "iso2@gmail.com")
	if aUser == nil || accountA.UserID != aUser.ID {
		t.Errorf("tenant a's account points to %d, want a's own user %v", accountA.UserID, aUser)
	}
}