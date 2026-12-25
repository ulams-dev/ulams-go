package auth_test

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/httpclienttest"
	"go.laravel.com/laraveltest"

	"app/auth"
	"app/settings"
	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
)

// This file proves the outbound Socialite client (socialite_client.go, the
// Go counterpart of the laravel/socialite driver calls): the authorization
// URL for google and facebook carries the right client_id, redirect and
// state; the code exchange posts the right form and returns the token; the
// user fetch parses the Google and Facebook responses into the
// ProviderUser; the provider errors surface as the error the service turns
// into the provider_failed redirect. The two-tenant check proves the
// socialite config and the hand-off states of tenant a are invisible to
// tenant b.
//
// The HTTP is faked with httpclienttest (the client sends through the
// context's HTTP client, never a global one); the credentials come from
// the fake settings config (the single-tenant tests) or the real settings
// service (the two-tenant test).

// googleSocialiteValues carries the google credentials the fake settings
// config answers.
var googleSocialiteValues = map[string]any{
	"services.google.client_id":     "google-client",
	"services.google.client_secret": "google-secret",
	"services.google.redirect":      "https://lms.test/auth/social/google/callback",
}

// fakeSocialiteConfigPackage builds the test client with the fake settings
// config carrying values: the credentials the client reads without a
// tenant's own config table.
func fakeSocialiteConfigPackage(t *testing.T, values map[string]any) *laraveltest.Client {
	t.Helper()

	return tests.New(t,
		laraveltest.OptionFunc(func(t testing.TB, options *laravel.Options) {
			options.Packages = append(options.Packages, fakeAdministrableConfigPackage{values: values})
		}),
	)
}

// --- the authorization URL --------------------------------------------------

// TestSocialiteClientAuthorizationURL proves the authorization URL: the
// google and facebook URLs carry the client id, the redirect URI, the
// response type, the provider's scopes and the hand-off state, and an
// unknown provider answers the error the PHP SocialiteManager answers for
// an unsupported driver.
func TestSocialiteClientAuthorizationURL(t *testing.T) {
	client := fakeSocialiteConfigPackage(t, map[string]any{
		"services.google.client_id":     "google-client",
		"services.google.client_secret": "google-secret",
		"services.google.redirect":      "https://lms.test/auth/social/google/callback",
		"services.facebook.client_id":     "facebook-client",
		"services.facebook.client_secret": "facebook-secret",
		"services.facebook.redirect":      "https://lms.test/auth/social/facebook/callback",
	})

	socialite := auth.NewSocialiteClient()

	rawURL, err := socialite.AuthorizationURL(client.Context(), "google", "state-123")
	if err != nil {
		t.Fatalf("google authorization URL: %v", err)
	}

	u, err := url.Parse(rawURL)
	if err != nil {
		t.Fatalf("parsing %q: %v", rawURL, err)
	}
	if u.Host != "accounts.google.com" || u.Path != "/o/oauth2/v2/auth" {
		t.Errorf("google URL = %q, want the google authorize endpoint", rawURL)
	}
	q := u.Query()
	if q.Get("client_id") != "google-client" {
		t.Errorf("google client_id = %q", q.Get("client_id"))
	}
	if q.Get("redirect_uri") != "https://lms.test/auth/social/google/callback" {
		t.Errorf("google redirect_uri = %q", q.Get("redirect_uri"))
	}
	if q.Get("response_type") != "code" {
		t.Errorf("google response_type = %q", q.Get("response_type"))
	}
	if q.Get("scope") != "openid profile email" {
		t.Errorf("google scope = %q", q.Get("scope"))
	}
	if q.Get("state") != "state-123" {
		t.Errorf("google state = %q", q.Get("state"))
	}

	rawURL, err = socialite.AuthorizationURL(client.Context(), "facebook", "state-456")
	if err != nil {
		t.Fatalf("facebook authorization URL: %v", err)
	}

	u, err = url.Parse(rawURL)
	if err != nil {
		t.Fatalf("parsing %q: %v", rawURL, err)
	}
	if u.Host != "www.facebook.com" {
		t.Errorf("facebook URL = %q, want the facebook dialog endpoint", rawURL)
	}
	q = u.Query()
	if q.Get("client_id") != "facebook-client" {
		t.Errorf("facebook client_id = %q", q.Get("client_id"))
	}
	if q.Get("redirect_uri") != "https://lms.test/auth/social/facebook/callback" {
		t.Errorf("facebook redirect_uri = %q", q.Get("redirect_uri"))
	}
	if q.Get("response_type") != "code" {
		t.Errorf("facebook response_type = %q", q.Get("response_type"))
	}
	if q.Get("scope") != "email,public_profile" {
		t.Errorf("facebook scope = %q", q.Get("scope"))
	}
	if q.Get("state") != "state-456" {
		t.Errorf("facebook state = %q", q.Get("state"))
	}

	// An unknown provider answers the error the PHP SocialiteManager
	// answers for an unsupported driver.
	if _, err := socialite.AuthorizationURL(client.Context(), "github", "state"); err == nil {
		t.Error("the github authorization URL answered no error")
	} else {
		var socialiteErr *auth.SocialiteError
		if !errors.As(err, &socialiteErr) {
			t.Errorf("the github error = %v, want *auth.SocialiteError", err)
		}
	}
}

// TestSocialiteClientMissingCredentials proves a provider without a client
// id or secret answers the error naming the config keys: the tenant's
// admin-editable value and the environment default both empty. The
// environment is cleared through the test env so the assertion does not
// depend on the process environment.
func TestSocialiteClientMissingCredentials(t *testing.T) {
	client := tests.New(t,
		laraveltest.Env(map[string]string{
			"GOOGLE_CLIENT_ID":     "",
			"GOOGLE_CLIENT_SECRET": "",
		}),
		laraveltest.OptionFunc(func(t testing.TB, options *laravel.Options) {
			options.Packages = append(options.Packages, fakeAdministrableConfigPackage{
				values: map[string]any{"services.google.client_id": "google-client"},
			})
		}),
	)

	// No tenant: the fake settings config answers for every context and
	// the environment overlay is read before any registration re-run
	// (port/packages/auth/deviations.md, the static-config note).
	_, err := auth.NewSocialiteClient().AuthorizationURL(client.Context(), "google", "state")

	var socialiteErr *auth.SocialiteError
	if !errors.As(err, &socialiteErr) {
		t.Fatalf("error = %v, want *auth.SocialiteError", err)
	}
	if !strings.Contains(socialiteErr.Reason, "services.google.client_secret") {
		t.Errorf("reason = %q, want it to name the config keys", socialiteErr.Reason)
	}
}

// --- the code exchange and the user fetch -----------------------------------

// TestSocialiteClientUserFromCallback proves the callback: the code
// exchange posts the authorization-code form and returns the access token,
// and the user fetch parses the provider's answer into the ProviderUser
// the service consumes — the verified e-mail, the provider id, the name.
func TestSocialiteClientUserFromCallback(t *testing.T) {
	client := fakeSocialiteConfigPackage(t, map[string]any{
		"services.google.client_id":     "google-client",
		"services.google.client_secret": "google-secret",
		"services.google.redirect":      "https://lms.test/auth/social/google/callback",
		"services.facebook.client_id":     "facebook-client",
		"services.facebook.client_secret": "facebook-secret",
		"services.facebook.redirect":      "https://lms.test/auth/social/facebook/callback",
	})
	fake := httpclienttest.New(client).
		Respond("oauth2.googleapis.com/token", httpclienttest.JSON(map[string]any{
			"access_token": "google-token",
			"token_type":   "Bearer",
			"expires_in":   3599,
		})).
		Respond("openidconnect.googleapis.com/v1/userinfo", httpclienttest.JSON(map[string]any{
			"sub":            "1083189234567890",
			"name":           "Ada Lovelace",
			"email":          "ada@gmail.com",
			"email_verified": true,
			"picture":        "https://lh3.googleusercontent.com/a/x",
		})).
		Respond("graph.facebook.com/v19.0/oauth/access_token", httpclienttest.JSON(map[string]any{
			"access_token": "facebook-token",
			"token_type":   "bearer",
			"expires_in":   5183636,
		})).
		// The trailing * : the fake's patterns anchor at the end of the
		// URL, and the graph API call carries a query string.
		Respond("graph.facebook.com/v19.0/me*", httpclienttest.JSON(map[string]any{
			"id":    "10227945678",
			"name":  "Ada Lovelace",
			"email": "ada@facebook.test",
		}))

	socialite := auth.NewSocialiteClient()

	// Google: the exchange posts the authorization-code form and the user
	// fetch parses the OIDC userinfo answer — the sub is the provider id,
	// the email_verified flag vouches for the address.
	user, err := socialite.UserFromCallback(client.Context(), "google", socialPtr("code-123"))
	if err != nil {
		t.Fatalf("the google callback: %v", err)
	}
	if user.ID != "1083189234567890" {
		t.Errorf("google ID = %q", user.ID)
	}
	if user.Email == nil || *user.Email != "ada@gmail.com" {
		t.Errorf("google Email = %v", user.Email)
	}
	if user.Name != "Ada Lovelace" {
		t.Errorf("google Name = %q", user.Name)
	}
	if !user.Verified {
		t.Error("google Verified = false, want true")
	}

	fake.AssertSent(func(req *httpclienttest.Request) bool {
		data := req.Data()

		return req.Method == http.MethodPost &&
			strings.Contains(req.URL, "oauth2.googleapis.com/token") &&
			data["client_id"] == "google-client" &&
			data["client_secret"] == "google-secret" &&
			data["redirect_uri"] == "https://lms.test/auth/social/google/callback" &&
			data["code"] == "code-123" &&
			data["grant_type"] == "authorization_code"
	})
	fake.AssertSent(func(req *httpclienttest.Request) bool {
		return strings.Contains(req.URL, "openidconnect.googleapis.com/v1/userinfo") &&
			req.HasHeader("Authorization", "Bearer google-token")
	})

	// Facebook: the exchange posts the same form to the graph API and the
	// user fetch parses the graph answer. Facebook reports no verification
	// flag, so Verified stays false — the PHP config's comment says the
	// same.
	user, err = socialite.UserFromCallback(client.Context(), "facebook", socialPtr("code-456"))
	if err != nil {
		t.Fatalf("the facebook callback: %v", err)
	}
	if user.ID != "10227945678" {
		t.Errorf("facebook ID = %q", user.ID)
	}
	if user.Email == nil || *user.Email != "ada@facebook.test" {
		t.Errorf("facebook Email = %v", user.Email)
	}
	if user.Name != "Ada Lovelace" {
		t.Errorf("facebook Name = %q", user.Name)
	}
	if user.Verified {
		t.Error("facebook Verified = true, want false")
	}

	fake.AssertSent(func(req *httpclienttest.Request) bool {
		data := req.Data()

		return req.Method == http.MethodPost &&
			strings.Contains(req.URL, "graph.facebook.com/v19.0/oauth/access_token") &&
			data["client_id"] == "facebook-client" &&
			data["client_secret"] == "facebook-secret" &&
			data["redirect_uri"] == "https://lms.test/auth/social/facebook/callback" &&
			data["code"] == "code-456" &&
			data["grant_type"] == "authorization_code"
	})
	fake.AssertSent(func(req *httpclienttest.Request) bool {
		return strings.Contains(req.URL, "graph.facebook.com/v19.0/me") &&
			strings.Contains(req.URL, "fields=id") &&
			req.HasHeader("Authorization", "Bearer facebook-token")
	})
}

// TestSocialiteClientVerifiedFlag proves the verification flag mapping,
// the PHP providerVerifiesEmail: the raw email_verified, then
// verified_email, flag with filter_var FILTER_VALIDATE_BOOLEAN. A false
// flag or no flag does not vouch for the address; the string forms
// filter_var accepts ("true", "1") do.
func TestSocialiteClientVerifiedFlag(t *testing.T) {
	client := fakeSocialiteConfigPackage(t, googleSocialiteValues)
	httpclienttest.New(client).
		Respond("oauth2.googleapis.com/token", httpclienttest.JSON(map[string]any{
			"access_token": "google-token",
		})).
		Respond("openidconnect.googleapis.com/v1/userinfo", httpclienttest.NewSequence(
			// email_verified false: no vouch.
			httpclienttest.JSON(map[string]any{
				"sub": "1", "name": "Ada", "email": "ada@example.com", "email_verified": false,
			}),
			// email_verified the string "true": filter_var accepts it.
			httpclienttest.JSON(map[string]any{
				"sub": "2", "name": "Bob", "email": "bob@example.com", "email_verified": "true",
			}),
			// verified_email the string "1": the fallback flag.
			httpclienttest.JSON(map[string]any{
				"sub": "3", "name": "Carol", "email": "carol@example.com", "verified_email": "1",
			}),
			// No flag at all: no vouch.
			httpclienttest.JSON(map[string]any{
				"sub": "4", "name": "Dave", "email": "dave@example.com",
			}),
		))

	socialite := auth.NewSocialiteClient()
	wantVerified := []bool{false, true, true, false}

	for i, want := range wantVerified {
		user, err := socialite.UserFromCallback(client.Context(), "google", socialPtr("code"))
		if err != nil {
			t.Fatalf("the callback %d: %v", i, err)
		}
		if user.Verified != want {
			t.Errorf("callback %d: Verified = %v, want %v", i, user.Verified, want)
		}
		if user.Email == nil {
			t.Errorf("callback %d: Email = nil", i)
		}
	}
}

// --- the provider errors ----------------------------------------------------

// TestSocialiteClientProviderErrors proves the provider failures surface as
// the error the service turns into the provider_failed redirect: a refused
// code exchange, a failed user fetch, an unreachable provider and a
// missing code.
func TestSocialiteClientProviderErrors(t *testing.T) {
	client := fakeSocialiteConfigPackage(t, googleSocialiteValues)
	fake := httpclienttest.New(client).
		Respond("oauth2.googleapis.com/token", httpclienttest.AnswerFunc(
			func(req *httpclienttest.Request) httpclienttest.Answer {
				if req.Data()["code"] == "bad-code" {
					return httpclienttest.JSON(map[string]any{"error": "invalid_grant"}).WithStatus(400)
				}

				return httpclienttest.JSON(map[string]any{"access_token": "google-token"})
			})).
		Respond("openidconnect.googleapis.com/v1/userinfo", httpclienttest.Status(500))

	socialite := auth.NewSocialiteClient()

	// A refused code exchange answers the error naming the status.
	_, err := socialite.UserFromCallback(client.Context(), "google", socialPtr("bad-code"))
	var socialiteErr *auth.SocialiteError
	if !errors.As(err, &socialiteErr) {
		t.Fatalf("the token exchange error = %v, want *auth.SocialiteError", err)
	}
	if !strings.Contains(socialiteErr.Reason, "400") {
		t.Errorf("reason = %q, want it to name the status", socialiteErr.Reason)
	}

	// A failed user fetch answers the error naming the status.
	_, err = socialite.UserFromCallback(client.Context(), "google", socialPtr("good-code"))
	if !errors.As(err, &socialiteErr) {
		t.Fatalf("the user fetch error = %v, want *auth.SocialiteError", err)
	}
	if !strings.Contains(socialiteErr.Reason, "500") {
		t.Errorf("reason = %q, want it to name the status", socialiteErr.Reason)
	}

	// A missing code answers the error the PHP Socialite answers.
	_, err = socialite.UserFromCallback(client.Context(), "google", nil)
	if !errors.As(err, &socialiteErr) {
		t.Fatalf("the missing-code error = %v, want *auth.SocialiteError", err)
	}
	if !strings.Contains(socialiteErr.Reason, "code") {
		t.Errorf("reason = %q, want it to name the code parameter", socialiteErr.Reason)
	}

	// The exchange was attempted twice and the userinfo once: the missing
	// code never reaches the network.
	fake.AssertSentCount(3)
}

// TestSocialiteClientUnreachableProvider proves an unreachable provider
// answers the error wrapping the connection failure.
func TestSocialiteClientUnreachableProvider(t *testing.T) {
	client := fakeSocialiteConfigPackage(t, googleSocialiteValues)
	httpclienttest.New(client).
		Respond("oauth2.googleapis.com/*", httpclienttest.FailedConnection())

	_, err := auth.NewSocialiteClient().UserFromCallback(client.Context(), "google", socialPtr("code"))

	var socialiteErr *auth.SocialiteError
	if !errors.As(err, &socialiteErr) {
		t.Fatalf("error = %v, want *auth.SocialiteError", err)
	}
	if socialiteErr.Err == nil {
		t.Error("the error carries no underlying failure")
	}
}

// TestSocialiteServiceProviderFailureRedirects proves the service flow: a
// provider error answers the provider_failed redirect, the PHP
// handleCallback's catch around the Socialite call.
func TestSocialiteServiceProviderFailureRedirects(t *testing.T) {
	client := socialClient(t)
	a, _ := tenancytest.TwoTenants(t, client)

	// The tenant's google credentials through the real settings service.
	tenancyRun(t, client, a, func(ctx context.Context) error {
		service := laravel.ServicesOf[*settings.AdministrableConfigService](ctx)
		service.Set(ctx, "services.google.client_id", "google-client")
		service.Set(ctx, "services.google.client_secret", "google-secret")
		service.Set(ctx, "services.google.redirect", "https://front.test/auth/social/google/callback")

		return nil
	})

	httpclienttest.New(client).
		Respond("oauth2.googleapis.com/token", httpclienttest.JSON(map[string]any{
			"error": "invalid_grant",
		}).WithStatus(400))

	svc := auth.NewSocialAccountService(auth.NewSocialiteClient())
	state := socialStartLogin(t, client, a, svc, tenancytest.HostA, socialPtr("https://front.test/callback"))

	raw, err := runValue(client, a, func(ctx context.Context) (string, error) {
		return svc.HandleCallback(ctx, "google", &state, socialPtr("code-123"), tenancytest.HostA, nil)
	})
	if err != nil {
		t.Fatalf("the callback: %v", err)
	}
	if got := socialQuery(t, raw).Get("error"); got != "provider_failed" {
		t.Errorf("the callback error = %q, want provider_failed", got)
	}
}

// --- the two-tenant check ---------------------------------------------------

// TestSocialiteClientTwoTenants proves the two-tenant check: the socialite
// config of tenant a is invisible to tenant b — each tenant's
// authorization URL carries its own credentials — and the hand-off states
// stay apart: a's state is unknown to b.
func TestSocialiteClientTwoTenants(t *testing.T) {
	client := socialClient(t)
	a, b := tenancytest.TwoTenants(t, client)

	seed := func(tenant tenancy.Tenant, clientID, secret, redirect string) {
		tenancyRun(t, client, tenant, func(ctx context.Context) error {
			service := laravel.ServicesOf[*settings.AdministrableConfigService](ctx)
			service.Set(ctx, "services.google.client_id", clientID)
			service.Set(ctx, "services.google.client_secret", secret)
			service.Set(ctx, "services.google.redirect", redirect)

			return nil
		})
	}
	seed(a, "tenant-a-client", "tenant-a-secret", "https://a.test/auth/social/google/callback")
	seed(b, "tenant-b-client", "tenant-b-secret", "https://b.test/auth/social/google/callback")

	socialite := auth.NewSocialiteClient()

	// Tenant a's URL carries a's credentials and not b's.
	tenancyRun(t, client, a, func(ctx context.Context) error {
		rawURL, err := socialite.AuthorizationURL(ctx, "google", "state-a")
		if err != nil {
			t.Fatalf("tenant a URL: %v", err)
		}
		q, _ := url.ParseQuery(strings.SplitN(rawURL, "?", 2)[1])
		if q.Get("client_id") != "tenant-a-client" {
			t.Errorf("tenant a client_id = %q", q.Get("client_id"))
		}
		if q.Get("redirect_uri") != "https://a.test/auth/social/google/callback" {
			t.Errorf("tenant a redirect_uri = %q", q.Get("redirect_uri"))
		}
		if strings.Contains(rawURL, "tenant-b") {
			t.Error("tenant a's URL carries tenant b's config")
		}

		return nil
	})

	// Tenant b's URL carries b's credentials and not a's.
	tenancyRun(t, client, b, func(ctx context.Context) error {
		rawURL, err := socialite.AuthorizationURL(ctx, "google", "state-b")
		if err != nil {
			t.Fatalf("tenant b URL: %v", err)
		}
		q, _ := url.ParseQuery(strings.SplitN(rawURL, "?", 2)[1])
		if q.Get("client_id") != "tenant-b-client" {
			t.Errorf("tenant b client_id = %q", q.Get("client_id"))
		}
		if q.Get("redirect_uri") != "https://b.test/auth/social/google/callback" {
			t.Errorf("tenant b redirect_uri = %q", q.Get("redirect_uri"))
		}
		if strings.Contains(rawURL, "tenant-a") {
			t.Error("tenant b's URL carries tenant a's config")
		}

		return nil
	})

	// The hand-off states stay apart: a's state is unknown to b.
	svc := auth.NewSocialAccountService(socialite)
	stateA := socialStartLogin(t, client, a, svc, tenancytest.HostA, socialPtr("https://front.test/callback"))

	var callbackErr error
	if err := tenancy.Run(client.Context(), b, func(ctx context.Context) error {
		_, callbackErr = svc.HandleCallback(ctx, "google", &stateA, socialPtr("code-b"), tenancytest.HostB, nil)

		return nil
	}); err != nil {
		t.Fatalf("the tenant b run: %v", err)
	}

	var handoffErr *auth.LoginHandoffError
	if !errors.As(callbackErr, &handoffErr) {
		t.Errorf("tenant b consuming a's state = %v, want *auth.LoginHandoffError", callbackErr)
	}
}