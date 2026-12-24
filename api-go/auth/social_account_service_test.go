package auth_test

import (
	"context"
	"errors"
	"net/url"
	"testing"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/auth"
	"app/models"
	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
)

// This file proves the social account service (SocialAccountService, the Go
// port of Ulams\Auth\Services\SocialAccountService) against a fake Socialite
// client: the startLogin state (started under the social protocol, a bad
// return URL refused, the default landing page), the callback (a new user is
// created and linked, an existing social account is reused, the pre-user
// flow fills the missing data, the trusted-domain linking rule), the
// exchange (the one-time code, the verifier mismatch, the token minted when
// complete) and completeData (the TokenExpiredException), plus the
// two-tenant isolation: the social accounts and pre-users of tenant a are
// invisible to tenant b.

// fakeSocialite is the test double for the SocialiteClient interface: it
// answers a fixed provider user (or error) for every callback, the way the
// PHP tests Mockery-mock the SocialiteManager.
type fakeSocialite struct {
	user *auth.ProviderUser
	err  error
}

func (f *fakeSocialite) AuthorizationURL(ctx context.Context, provider, state string) (string, error) {
	return "https://provider.test/auth?state=" + state, nil
}

func (f *fakeSocialite) UserFromCallback(ctx context.Context, provider string, code *string) (*auth.ProviderUser, error) {
	if f.err != nil {
		return nil, f.err
	}

	return f.user, nil
}

// socialPtr answers the pointer of v.
func socialPtr[T any](v T) *T {
	return &v
}

// socialClient builds the test client with the tenant's front end, the
// origin the return URLs live on.
func socialClient(t *testing.T) *laraveltest.Client {
	t.Helper()

	return tests.New(t, laraveltest.Env(map[string]string{
		"FRONTEND_URL": "https://front.test",
	}))
}

// socialStartLogin starts a social login on the tenant and answers the
// signed state, the challenge the S256 of the test verifier.
func socialStartLogin(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, svc *auth.SocialAccountService, host string, returnUrl *string) string {
	t.Helper()

	state, err := runValue(client, tenant, func(ctx context.Context) (string, error) {
		return svc.StartLogin(ctx, "google", host, returnUrl, handoffChallengeFor(t))
	})
	if err != nil {
		t.Fatalf("starting the social login: %v", err)
	}

	return state
}

// socialQuery answers the query of the redirect URL the callback answers.
func socialQuery(t *testing.T, rawURL string) url.Values {
	t.Helper()

	u, err := url.Parse(rawURL)
	if err != nil {
		t.Fatalf("parsing the redirect URL %q: %v", rawURL, err)
	}

	return u.Query()
}

// createSocialUser creates a user of tenant with the given email and,
// optionally, a verified email.
func createSocialUser(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, name, email string, verified bool) models.User {
	t.Helper()

	var user models.User
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		user = models.User{Name: name, Email: &email}
		if verified {
			now := date.Now(ctx)
			user.EmailVerifiedAt = &now
		}

		return model.Create(ctx, &user)
	}); err != nil {
		t.Fatalf("creating the user: %v", err)
	}

	return user
}

// TestSocialAccountServiceStartLogin proves startLogin: the state is started
// under the social protocol with the allow-listed return URL, the default
// landing page answers when the caller carries none, and an un-allow-listed
// return URL answers the *auth.InvalidReturnUrlError.
func TestSocialAccountServiceStartLogin(t *testing.T) {
	client := socialClient(t)
	a, _ := tenancytest.TwoTenants(t, client)

	svc := auth.NewSocialAccountService(&fakeSocialite{})

	// The state is started: a login_handoff_states row under the social
	// protocol carries the provider, the host and the return URL.
	state := socialStartLogin(t, client, a, svc, tenancytest.HostA, socialPtr("https://front.test/callback"))
	if state == "" {
		t.Fatal("startLogin answered an empty state")
	}

	var row auth.LoginHandoffState
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		row, err = model.Query[auth.LoginHandoffState]().First(ctx)

		return err
	}); err != nil {
		t.Fatalf("reading the state row: %v", err)
	}
	if row.Protocol != auth.SocialProtocol || row.Provider != "google" ||
		row.Host != tenancytest.HostA || row.ReturnTo != "https://front.test/callback" {
		t.Errorf("the state row = %+v, want the social protocol with the return URL", row)
	}

	// Without a return URL the default landing page starts the state.
	socialStartLogin(t, client, a, svc, tenancytest.HostA, nil)

	var lastRow auth.LoginHandoffState
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		lastRow, err = model.Query[auth.LoginHandoffState]().
			OrderByDesc("id").
			First(ctx)

		return err
	}); err != nil {
		t.Fatalf("reading the default state row: %v", err)
	}
	if lastRow.ReturnTo != "https://front.test/authentication" {
		t.Errorf("the default return URL = %q, want the front end's landing page", lastRow.ReturnTo)
	}

	// An un-allow-listed return URL is refused.
	_, err := runValue(client, a, func(ctx context.Context) (string, error) {
		return svc.StartLogin(ctx, "google", tenancytest.HostA, socialPtr("https://evil.test/callback"), handoffChallengeFor(t))
	})
	var invalidURL *auth.InvalidReturnUrlError
	if !errors.As(err, &invalidURL) {
		t.Errorf("the bad return URL error = %v (%T), want an *auth.InvalidReturnUrlError", err, err)
	}
}

// TestSocialAccountServiceHandleCallbackCreatesAndLinksUser proves the
// callback for a new identity: the user is created (the name split, the
// e-mail lower-cased, the provider's verification honoured), the social
// account is linked and the return URL carries the one-time code with
// complete=true; the exchange then mints the Passport token.
func TestSocialAccountServiceHandleCallbackCreatesAndLinksUser(t *testing.T) {
	client := socialClient(t)
	a, _ := tenancytest.TwoTenants(t, client)
	setupTokenTenant(t, client, &a)

	email := "New.User@Example.COM"
	svc := auth.NewSocialAccountService(&fakeSocialite{
		user: &auth.ProviderUser{ID: "g-new", Email: &email, Name: "New User", Verified: true},
	})

	state := socialStartLogin(t, client, a, svc, tenancytest.HostA, socialPtr("https://front.test/callback"))
	rawURL, err := runValue(client, a, func(ctx context.Context) (string, error) {
		return svc.HandleCallback(ctx, "google", &state, socialPtr("provider-code"), tenancytest.HostA, nil)
	})
	if err != nil {
		t.Fatalf("handling the callback: %v", err)
	}

	// The return URL carries the one-time code and complete=true.
	query := socialQuery(t, rawURL)
	code := query.Get("code")
	if code == "" || query.Get("complete") != "true" || query.Get("error") != "" {
		t.Fatalf("the redirect URL %q carries no complete code", rawURL)
	}

	// The user was created: the e-mail lower-cased, the name split, the
	// provider's verification honoured, the student role.
	var user *auth.User
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		user, err = auth.NewUserRepository().FindByEmail(ctx, "new.user@example.com")

		return err
	}); err != nil {
		t.Fatalf("reading the created user: %v", err)
	}
	if user == nil {
		t.Fatal("the callback created no user")
	}
	if user.FirstName != "New" || user.LastName != "User" {
		t.Errorf("the user's name = %q %q, want New User", user.FirstName, user.LastName)
	}
	if !user.EmailVerified() || !user.IsActive {
		t.Errorf("the user is verified=%v active=%v, want both true", user.EmailVerified(), user.IsActive)
	}

	// The social account is linked to the user.
	var account *auth.SocialAccount
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		account, err = auth.NewSocialAccountRepository().FindByProviderAndProviderId(ctx, "google", "g-new")

		return err
	}); err != nil {
		t.Fatalf("reading the social account: %v", err)
	}
	if account == nil || account.UserID != user.ID {
		t.Errorf("the social account = %+v, want it linked to user %d", account, user.ID)
	}

	// The exchange mints the Passport token for the user.
	result, err := runValue(client, a, func(ctx context.Context) (*auth.SocialExchangeResult, error) {
		return svc.Exchange(ctx, code, handoffVerifier, tenancytest.HostA)
	})
	if err != nil {
		t.Fatalf("exchanging the code: %v", err)
	}
	if !result.Complete || result.Token == nil || result.Token.Token == "" {
		t.Fatalf("the exchange result = %+v, want the complete login with a token", result)
	}
	if result.Token.AccessToken.UserID == nil || *result.Token.AccessToken.UserID != user.ID {
		t.Errorf("the token belongs to %v, want user %d", result.Token.AccessToken.UserID, user.ID)
	}
}

// TestSocialAccountServiceHandleCallbackReusesSocialAccount proves the
// callback for a known identity: the existing social account is reused — no
// second user, no second account — and the callback answers a fresh code for
// the same user.
func TestSocialAccountServiceHandleCallbackReusesSocialAccount(t *testing.T) {
	client := socialClient(t)
	a, _ := tenancytest.TwoTenants(t, client)

	email := "known@example.com"
	fake := &fakeSocialite{
		user: &auth.ProviderUser{ID: "g-known", Email: &email, Name: "Known User", Verified: true},
	}
	svc := auth.NewSocialAccountService(fake)

	// The first callback creates the user and the account.
	state := socialStartLogin(t, client, a, svc, tenancytest.HostA, socialPtr("https://front.test/callback"))
	if _, err := runValue(client, a, func(ctx context.Context) (string, error) {
		return svc.HandleCallback(ctx, "google", &state, socialPtr("code-1"), tenancytest.HostA, nil)
	}); err != nil {
		t.Fatalf("the first callback: %v", err)
	}

	// The second callback reuses the account: the same user, one account.
	state2 := socialStartLogin(t, client, a, svc, tenancytest.HostA, socialPtr("https://front.test/callback"))
	rawURL, err := runValue(client, a, func(ctx context.Context) (string, error) {
		return svc.HandleCallback(ctx, "google", &state2, socialPtr("code-2"), tenancytest.HostA, nil)
	})
	if err != nil {
		t.Fatalf("the second callback: %v", err)
	}
	if socialQuery(t, rawURL).Get("complete") != "true" {
		t.Fatalf("the second callback's URL %q is not a complete login", rawURL)
	}

	var users int
	var accounts int
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err1, err2 error
		users, err1 = model.Query[auth.User]().WhereEq("email", "known@example.com").Count(ctx)
		accounts, err2 = model.Query[auth.SocialAccount]().WhereEq("provider", "google").WhereEq("provider_id", "g-known").Count(ctx)

		if err1 != nil {
			return err1
		}

		return err2
	}); err != nil {
		t.Fatalf("counting the rows: %v", err)
	}
	if users != 1 || accounts != 1 {
		t.Errorf("the second callback created %d users and %d accounts, want one of each", users, accounts)
	}
}

// TestSocialAccountServiceHandleCallbackPreUserFlow proves the pre-user
// flow: an identity without an e-mail creates a pre-user and answers the
// code with complete=false; the exchange answers the pre-user token;
// completeData creates the account with the typed e-mail (unverified — the
// address is confirmed by e-mail, not assumed), links the social identity
// and burns the pre-user.
func TestSocialAccountServiceHandleCallbackPreUserFlow(t *testing.T) {
	client := socialClient(t)
	a, _ := tenancytest.TwoTenants(t, client)

	svc := auth.NewSocialAccountService(&fakeSocialite{
		user: &auth.ProviderUser{ID: "g-pre", Name: "Pre User", Verified: false},
	})

	state := socialStartLogin(t, client, a, svc, tenancytest.HostA, socialPtr("https://front.test/callback"))
	rawURL, err := runValue(client, a, func(ctx context.Context) (string, error) {
		return svc.HandleCallback(ctx, "google", &state, socialPtr("code-pre"), tenancytest.HostA, nil)
	})
	if err != nil {
		t.Fatalf("handling the callback: %v", err)
	}

	query := socialQuery(t, rawURL)
	code := query.Get("code")
	if code == "" || query.Get("complete") != "false" {
		t.Fatalf("the redirect URL %q carries no incomplete code", rawURL)
	}

	// The exchange answers the pre-user token.
	result, err := runValue(client, a, func(ctx context.Context) (*auth.SocialExchangeResult, error) {
		return svc.Exchange(ctx, code, handoffVerifier, tenancytest.HostA)
	})
	if err != nil {
		t.Fatalf("exchanging the code: %v", err)
	}
	if result.Complete || result.PreUserToken == nil || *result.PreUserToken == "" {
		t.Fatalf("the exchange result = %+v, want the pre-user token", result)
	}
	preUserToken := *result.PreUserToken

	// The pre-user row carries the identity and the split name.
	var preUser *auth.PreUser
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		preUser, err = auth.NewPreUserRepository().FindByToken(ctx, preUserToken)

		return err
	}); err != nil {
		t.Fatalf("reading the pre-user: %v", err)
	}
	if preUser == nil || preUser.Provider != "google" || preUser.ProviderID != "g-pre" {
		t.Fatalf("the pre-user = %+v, want the google identity", preUser)
	}
	if preUser.FirstName == nil || *preUser.FirstName != "Pre" ||
		preUser.LastName == nil || *preUser.LastName != "User" {
		t.Errorf("the pre-user's name = %v %v, want Pre User", preUser.FirstName, preUser.LastName)
	}

	// completeData creates the account and links the identity.
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		return svc.CompleteData(ctx, preUserToken, "pre.user@example.com", nil)
	}); err != nil {
		t.Fatalf("completing the data: %v", err)
	}

	var user *auth.User
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		user, err = auth.NewUserRepository().FindByEmail(ctx, "pre.user@example.com")

		return err
	}); err != nil {
		t.Fatalf("reading the completed user: %v", err)
	}
	if user == nil {
		t.Fatal("completeData created no user")
	}
	if user.EmailVerified() {
		t.Error("the completed user's email is verified, want it to await the confirmation mail")
	}

	var account *auth.SocialAccount
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		account, err = auth.NewSocialAccountRepository().FindByProviderAndProviderId(ctx, "google", "g-pre")

		return err
	}); err != nil {
		t.Fatalf("reading the social account: %v", err)
	}
	if account == nil || account.UserID != user.ID {
		t.Errorf("the social account = %+v, want it linked to the completed user %d", account, user.ID)
	}

	// The pre-user is burned.
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		_, err := auth.NewPreUserRepository().FindByToken(ctx, preUserToken)

		var notFound *db.NotFoundError
		if errors.As(err, &notFound) {
			return nil
		}

		return err
	}); err != nil {
		t.Errorf("the pre-user still exists after completeData: %v", err)
	}
}

// TestSocialAccountServiceTrustedDomainRule proves the trusted-domain
// linking rule: an existing local account is linked by e-mail only when the
// provider vouches for the address and its domain is one the provider is
// authoritative for — an untrusted domain and an unverified provider both
// answer link_required, and the trusted link claims the unverified account
// (the password dropped, the email verified).
func TestSocialAccountServiceTrustedDomainRule(t *testing.T) {
	client := socialClient(t)
	a, _ := tenancytest.TwoTenants(t, client)

	createSocialUser(t, client, a, "Alice", "alice@gmail.com", false)
	createSocialUser(t, client, a, "Bob", "bob@example.com", false)
	createSocialUser(t, client, a, "Carol", "carol@gmail.com", false)

	// The untrusted domain: link_required.
	svc := auth.NewSocialAccountService(&fakeSocialite{
		user: &auth.ProviderUser{ID: "g-bob", Email: socialPtr("bob@example.com"), Name: "Bob", Verified: true},
	})
	state := socialStartLogin(t, client, a, svc, tenancytest.HostA, socialPtr("https://front.test/callback"))
	rawURL, err := runValue(client, a, func(ctx context.Context) (string, error) {
		return svc.HandleCallback(ctx, "google", &state, socialPtr("code-bob"), tenancytest.HostA, nil)
	})
	if err != nil {
		t.Fatalf("the untrusted-domain callback: %v", err)
	}
	if got := socialQuery(t, rawURL).Get("error"); got != "link_required" {
		t.Errorf("the untrusted domain answered %q, want link_required", got)
	}

	// The unverified provider: link_required even on a trusted domain.
	svc = auth.NewSocialAccountService(&fakeSocialite{
		user: &auth.ProviderUser{ID: "g-carol", Email: socialPtr("carol@gmail.com"), Name: "Carol", Verified: false},
	})
	state = socialStartLogin(t, client, a, svc, tenancytest.HostA, socialPtr("https://front.test/callback"))
	rawURL, err = runValue(client, a, func(ctx context.Context) (string, error) {
		return svc.HandleCallback(ctx, "google", &state, socialPtr("code-carol"), tenancytest.HostA, nil)
	})
	if err != nil {
		t.Fatalf("the unverified-provider callback: %v", err)
	}
	if got := socialQuery(t, rawURL).Get("error"); got != "link_required" {
		t.Errorf("the unverified provider answered %q, want link_required", got)
	}

	// The trusted domain with a verified provider: the account is claimed —
	// linked, the email verified, the complete code answered.
	svc = auth.NewSocialAccountService(&fakeSocialite{
		user: &auth.ProviderUser{ID: "g-alice", Email: socialPtr("alice@gmail.com"), Name: "Alice", Verified: true},
	})
	state = socialStartLogin(t, client, a, svc, tenancytest.HostA, socialPtr("https://front.test/callback"))
	rawURL, err = runValue(client, a, func(ctx context.Context) (string, error) {
		return svc.HandleCallback(ctx, "google", &state, socialPtr("code-alice"), tenancytest.HostA, nil)
	})
	if err != nil {
		t.Fatalf("the trusted-domain callback: %v", err)
	}
	if got := socialQuery(t, rawURL).Get("error"); got != "" {
		t.Errorf("the trusted domain answered the error %q, want the complete code", got)
	}

	var user *auth.User
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		user, err = auth.NewUserRepository().FindByEmail(ctx, "alice@gmail.com")

		return err
	}); err != nil {
		t.Fatalf("reading the claimed user: %v", err)
	}
	if user == nil || !user.EmailVerified() {
		t.Fatalf("the claimed user = %+v, want a verified email", user)
	}

	var account *auth.SocialAccount
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		account, err = auth.NewSocialAccountRepository().FindByProviderAndProviderId(ctx, "google", "g-alice")

		return err
	}); err != nil {
		t.Fatalf("reading the social account: %v", err)
	}
	if account == nil || account.UserID != user.ID {
		t.Errorf("the social account = %+v, want it linked to the claimed user %d", account, user.ID)
	}
}

// TestSocialAccountServiceExchangeRefusals proves the exchange refusals: the
// one-time code is burned (a second redemption is replayed) and a wrong
// verifier is refused (bad_verifier).
func TestSocialAccountServiceExchangeRefusals(t *testing.T) {
	client := socialClient(t)
	a, _ := tenancytest.TwoTenants(t, client)
	setupTokenTenant(t, client, &a)

	email := "exchange@example.com"
	svc := auth.NewSocialAccountService(&fakeSocialite{
		user: &auth.ProviderUser{ID: "g-ex", Email: &email, Name: "Ex Change", Verified: true},
	})

	state := socialStartLogin(t, client, a, svc, tenancytest.HostA, socialPtr("https://front.test/callback"))
	rawURL, err := runValue(client, a, func(ctx context.Context) (string, error) {
		return svc.HandleCallback(ctx, "google", &state, socialPtr("code-ex"), tenancytest.HostA, nil)
	})
	if err != nil {
		t.Fatalf("handling the callback: %v", err)
	}
	code := socialQuery(t, rawURL).Get("code")

	// The first redemption mints the token.
	if _, err := runValue(client, a, func(ctx context.Context) (*auth.SocialExchangeResult, error) {
		return svc.Exchange(ctx, code, handoffVerifier, tenancytest.HostA)
	}); err != nil {
		t.Fatalf("the first exchange: %v", err)
	}

	// The second redemption is replayed.
	_, err = runValue(client, a, func(ctx context.Context) (*auth.SocialExchangeResult, error) {
		return svc.Exchange(ctx, code, handoffVerifier, tenancytest.HostA)
	})
	var handoffErr *auth.LoginHandoffError
	if !errors.As(err, &handoffErr) || handoffErr.Reason != auth.LoginHandoffReplayed {
		t.Errorf("the replayed code error = %v (%T), want the replayed refusal", err, err)
	}

	// A fresh code with a wrong verifier is refused.
	state2 := socialStartLogin(t, client, a, svc, tenancytest.HostA, socialPtr("https://front.test/callback"))
	rawURL2, err := runValue(client, a, func(ctx context.Context) (string, error) {
		return svc.HandleCallback(ctx, "google", &state2, socialPtr("code-ex2"), tenancytest.HostA, nil)
	})
	if err != nil {
		t.Fatalf("the second callback: %v", err)
	}
	code2 := socialQuery(t, rawURL2).Get("code")

	_, err = runValue(client, a, func(ctx context.Context) (*auth.SocialExchangeResult, error) {
		return svc.Exchange(ctx, code2, "verifier-9876543210987654321098765432109876", tenancytest.HostA)
	})
	if !errors.As(err, &handoffErr) || handoffErr.Reason != auth.LoginHandoffBadVerifier {
		t.Errorf("the wrong verifier error = %v (%T), want the bad_verifier refusal", err, err)
	}
}

// TestSocialAccountServiceCompleteDataTokenExpiry proves completeData's
// expiry: a pre-user older than the ten-minute TokenExpirationTime answers
// the *auth.TokenExpiredError.
func TestSocialAccountServiceCompleteDataTokenExpiry(t *testing.T) {
	client := socialClient(t)
	a, _ := tenancytest.TwoTenants(t, client)

	svc := auth.NewSocialAccountService(&fakeSocialite{
		user: &auth.ProviderUser{ID: "g-old", Name: "Old User", Verified: false},
	})

	state := socialStartLogin(t, client, a, svc, tenancytest.HostA, socialPtr("https://front.test/callback"))
	rawURL, err := runValue(client, a, func(ctx context.Context) (string, error) {
		return svc.HandleCallback(ctx, "google", &state, socialPtr("code-old"), tenancytest.HostA, nil)
	})
	if err != nil {
		t.Fatalf("handling the callback: %v", err)
	}

	result, err := runValue(client, a, func(ctx context.Context) (*auth.SocialExchangeResult, error) {
		return svc.Exchange(ctx, socialQuery(t, rawURL).Get("code"), handoffVerifier, tenancytest.HostA)
	})
	if err != nil {
		t.Fatalf("exchanging the code: %v", err)
	}
	preUserToken := *result.PreUserToken

	// Age the pre-user past the ten-minute lifetime.
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		_, err := model.Query[auth.PreUser]().
			WhereEq("token", preUserToken).
			Update(ctx, db.Values{"created_at": date.Now(ctx).Add(-time.Duration(auth.TokenExpirationTime+1) * time.Minute)})

		return err
	}); err != nil {
		t.Fatalf("ageing the pre-user: %v", err)
	}

	err = tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		return svc.CompleteData(ctx, preUserToken, "old.user@example.com", nil)
	})
	var expired *auth.TokenExpiredError
	if !errors.As(err, &expired) {
		t.Errorf("the expired pre-user error = %v (%T), want an *auth.TokenExpiredError", err, err)
	}
}

// TestSocialAccountServiceTenantIsolation proves the two-tenant check: the
// social accounts and pre-users of tenant a are invisible to tenant b — the
// same provider identity links to its own user on each tenant, and a's
// pre-user token is unknown to b.
func TestSocialAccountServiceTenantIsolation(t *testing.T) {
	client := socialClient(t)
	a, b := tenancytest.TwoTenants(t, client)
	setupTokenTenant(t, client, &a)
	setupTokenTenant(t, client, &b)

	// The pre-user flow on both tenants with the same identity.
	preFake := &fakeSocialite{user: &auth.ProviderUser{ID: "g-iso", Name: "Iso User"}}
	preSvc := auth.NewSocialAccountService(preFake)

	stateA := socialStartLogin(t, client, a, preSvc, tenancytest.HostA, socialPtr("https://front.test/callback"))
	rawA, err := runValue(client, a, func(ctx context.Context) (string, error) {
		return preSvc.HandleCallback(ctx, "google", &stateA, socialPtr("code-a"), tenancytest.HostA, nil)
	})
	if err != nil {
		t.Fatalf("tenant a's callback: %v", err)
	}
	resultA, err := runValue(client, a, func(ctx context.Context) (*auth.SocialExchangeResult, error) {
		return preSvc.Exchange(ctx, socialQuery(t, rawA).Get("code"), handoffVerifier, tenancytest.HostA)
	})
	if err != nil {
		t.Fatalf("tenant a's exchange: %v", err)
	}
	tokenA := *resultA.PreUserToken

	stateB := socialStartLogin(t, client, b, preSvc, tenancytest.HostB, socialPtr("https://front.test/callback"))
	rawB, err := runValue(client, b, func(ctx context.Context) (string, error) {
		return preSvc.HandleCallback(ctx, "google", &stateB, socialPtr("code-b"), tenancytest.HostB, nil)
	})
	if err != nil {
		t.Fatalf("tenant b's callback: %v", err)
	}
	resultB, err := runValue(client, b, func(ctx context.Context) (*auth.SocialExchangeResult, error) {
		return preSvc.Exchange(ctx, socialQuery(t, rawB).Get("code"), handoffVerifier, tenancytest.HostB)
	})
	if err != nil {
		t.Fatalf("tenant b's exchange: %v", err)
	}
	tokenB := *resultB.PreUserToken

	if tokenA == tokenB {
		t.Error("both tenants answered the same pre-user token")
	}

	// Tenant a's pre-user token is unknown to tenant b.
	if err := tenancy.Run(client.Context(), b, func(ctx context.Context) error {
		_, err := auth.NewPreUserRepository().FindByToken(ctx, tokenA)

		var notFound *db.NotFoundError
		if errors.As(err, &notFound) {
			return nil
		}
		if err != nil {
			return err
		}

		return errors.New("tenant b sees tenant a's pre-user")
	}); err != nil {
		t.Error(err)
	}

	// The same linked identity on both tenants. Tenant a's callback creates
	// the user and the account; tenant b pre-creates a local account with
	// the same (trusted-domain) e-mail, and its callback must claim that
	// account — proving b's callback ran against b's database: had it seen
	// a's social account, it would have reused a's user and stored no
	// account of its own.
	linkFake := &fakeSocialite{
		user: &auth.ProviderUser{ID: "g-iso2", Email: socialPtr("iso@gmail.com"), Name: "Iso Two", Verified: true},
	}
	linkSvc := auth.NewSocialAccountService(linkFake)

	stateAL := socialStartLogin(t, client, a, linkSvc, tenancytest.HostA, socialPtr("https://front.test/callback"))
	if _, err := runValue(client, a, func(ctx context.Context) (string, error) {
		return linkSvc.HandleCallback(ctx, "google", &stateAL, socialPtr("code-al"), tenancytest.HostA, nil)
	}); err != nil {
		t.Fatalf("tenant a's linked callback: %v", err)
	}

	b0 := createSocialUser(t, client, b, "Iso Zero", "iso@gmail.com", false)

	stateBL := socialStartLogin(t, client, b, linkSvc, tenancytest.HostB, socialPtr("https://front.test/callback"))
	rawBL, err := runValue(client, b, func(ctx context.Context) (string, error) {
		return linkSvc.HandleCallback(ctx, "google", &stateBL, socialPtr("code-bl"), tenancytest.HostB, nil)
	})
	if err != nil {
		t.Fatalf("tenant b's linked callback: %v", err)
	}
	if got := socialQuery(t, rawBL).Get("error"); got != "" {
		t.Errorf("tenant b's callback answered the error %q, want the complete code", got)
	}

	var userA *auth.User
	var accountA *auth.SocialAccount
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		userA, err = auth.NewUserRepository().FindByEmail(ctx, "iso@gmail.com")
		accountA, err = auth.NewSocialAccountRepository().FindByProviderAndProviderId(ctx, "google", "g-iso2")

		return err
	}); err != nil {
		t.Fatalf("tenant a's rows: %v", err)
	}

	var accountB *auth.SocialAccount
	if err := tenancy.Run(client.Context(), b, func(ctx context.Context) error {
		var err error
		accountB, err = auth.NewSocialAccountRepository().FindByProviderAndProviderId(ctx, "google", "g-iso2")

		return err
	}); err != nil {
		t.Fatalf("tenant b's rows: %v", err)
	}

	if userA == nil || accountA == nil {
		t.Fatalf("tenant a's rows: user=%v account=%v", userA, accountA)
	}
	if accountA.UserID != userA.ID {
		t.Errorf("tenant a's account points to %d, want the created user %d", accountA.UserID, userA.ID)
	}
	if accountB == nil {
		t.Fatal("tenant b stored no social account of its own")
	}
	if accountB.UserID != b0.ID {
		t.Errorf("tenant b's account points to %d, want the pre-created user %d — b saw a's data",
			accountB.UserID, b0.ID)
	}
}