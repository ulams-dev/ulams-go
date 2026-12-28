package identity_test

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"go.laravel.com/cache"

	"app/core"
	"app/identity"
	identitytest "app/identity/testing"
	"app/tenancy"
)

// This file ports the PHP DiscoveryTest
// (api/packages/identity/tests/Feature/DiscoveryTest.php): what the client
// accepts from the provider's discovery document and where it is willing to
// connect. The issuer must match, plain http endpoints are refused, an insecure
// userinfo endpoint is dropped, S256 must be offered (or not advertised at
// all), a provider that answers with an error is not followed, an issuer on a
// private address is never contacted (the SSRF guard), the guard can be lifted
// for development, the discovery document is cached per provider and issuer,
// and a provider that is down during the callback sends the browser back with
// a generic reason.
//
// The PHP rides the SafeHttp client over the identity.http_handler binding;
// the Go port wraps the harness's fake transport with the core SSRF guard
// (core.NewGuardTransport) for the private-address tests and replaces the
// identity HTTP factory for the error test (deviations.md).

// errorTransport answers every request with a 500, the PHP test's
// identity.http_handler that answers new Response(500, [], 'boom').
type errorTransport struct{}

func (errorTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return &http.Response{
		StatusCode: http.StatusInternalServerError,
		Body:       io.NopCloser(strings.NewReader("boom")),
		Header:     http.Header{},
		Request:    req,
	}, nil
}

// guardedIdpClient installs an identity HTTP client that runs the core SSRF
// guard over the harness's fake transport, the PHP SafeHttp client over the
// identity.http_handler binding. The guard resolves the provider hosts through
// the core resolver hook the harness pins.
func guardedIdpClient(h *identitytest.Harness, allowInsecure bool) {
	identity.SetHttpClientFactory(func(ctx context.Context) *http.Client {
		return &http.Client{Transport: core.NewGuardTransport(h.Transport(), core.SafeHTTPOptions{
			AllowInsecure: allowInsecure,
			Label:         "identity provider URLs",
			Exception: func(message string) error {
				return identity.NewOidcException(identity.OidcInsecureEndpoint, nil)
			},
		})}
	})
}

// flushOidcCache flushes the tenant's cache, the PHP Cache::flush.
func flushOidcCache(t *testing.T, h *identitytest.Harness) {
	t.Helper()

	if err := tenancy.Run(h.Client.Context(), h.Tenant, func(ctx context.Context) error {
		return cache.From(ctx).Flush(ctx)
	}); err != nil {
		t.Fatalf("flushing the cache: %v", err)
	}
}

// TestDiscoveryTheIssuerOfTheDocumentMustBeTheConfiguredOne ports
// testTheIssuerOfTheDocumentMustBeTheConfiguredOne.
func TestDiscoveryTheIssuerOfTheDocumentMustBeTheConfiguredOne(t *testing.T) {
	_, a, h := oidcTenant(t)
	host := a.APIHost

	h.IdP.Discovery = map[string]any{"issuer": identitytest.Issuer + "/"}

	h.OIDC.Start("acme", nil, &host).AssertStatus(http.StatusBadGateway)
}

// TestDiscoveryPlainHttpEndpointsAreRefused ports testPlainHttpEndpointsAreRefused.
func TestDiscoveryPlainHttpEndpointsAreRefused(t *testing.T) {
	_, a, h := oidcTenant(t)
	host := a.APIHost

	for _, key := range []string{"authorization_endpoint", "token_endpoint", "jwks_uri"} {
		h.IdP.Discovery = map[string]any{key: "http://idp.example.test/x"}
		flushOidcCache(t, h)

		h.OIDC.Start("acme", nil, &host).AssertStatus(http.StatusBadGateway)
	}
}

// TestDiscoveryAnInsecureUserinfoEndpointIsDroppedNotFollowed ports
// testAnInsecureUserinfoEndpointIsDroppedNotFollowed.
func TestDiscoveryAnInsecureUserinfoEndpointIsDroppedNotFollowed(t *testing.T) {
	client, a, h := oidcTenant(t)
	host := a.APIHost

	h.IdP.Discovery = map[string]any{"userinfo_endpoint": "http://idp.example.test/userinfo"}
	h.ProviderWith(t, "ui", func(p *identity.IdentityProvider) {
		p.OIDC.V["userinfo"] = true
	})

	h.OIDC.SignIn(nil, identitytest.SignInOptions{Slug: "ui", StartHost: &host, Host: &host})

	if count := len(h.IdP.RequestsTo("/userinfo")); count != 0 {
		t.Errorf("the userinfo requests = %d, want 0", count)
	}
	if userCount(t, client, a, "ada@example.com") != 1 {
		t.Error("the sign-in created no account")
	}
}

// TestDiscoveryAProviderThatDoesNotOfferS256IsRefused ports
// testAProviderThatDoesNotOfferS256IsRefused.
func TestDiscoveryAProviderThatDoesNotOfferS256IsRefused(t *testing.T) {
	_, a, h := oidcTenant(t)
	host := a.APIHost

	h.IdP.Discovery = map[string]any{"code_challenge_methods_supported": []string{"plain"}}

	h.OIDC.Start("acme", nil, &host).AssertStatus(http.StatusBadGateway)
}

// TestDiscoveryAProviderThatDoesNotAdvertiseMethodsIsAccepted ports
// testAProviderThatDoesNotAdvertiseMethodsIsAccepted.
func TestDiscoveryAProviderThatDoesNotAdvertiseMethodsIsAccepted(t *testing.T) {
	_, a, h := oidcTenant(t)
	host := a.APIHost

	h.IdP.Discovery = map[string]any{"code_challenge_methods_supported": nil}

	h.OIDC.Start("acme", nil, &host).AssertStatus(http.StatusFound)
}

// TestDiscoveryAProviderThatAnswersWithAnErrorIsNotFollowed ports
// testAProviderThatAnswersWithAnErrorIsNotFollowed.
func TestDiscoveryAProviderThatAnswersWithAnErrorIsNotFollowed(t *testing.T) {
	_, a, h := oidcTenant(t)
	host := a.APIHost

	identity.SetHttpClientFactory(func(ctx context.Context) *http.Client {
		return &http.Client{Transport: errorTransport{}}
	})

	h.OIDC.Start("acme", nil, &host).AssertStatus(http.StatusBadGateway)
}

// TestDiscoveryAnIssuerOnAPrivateAddressIsNeverContacted ports
// testAnIssuerOnAPrivateAddressIsNeverContacted.
func TestDiscoveryAnIssuerOnAPrivateAddressIsNeverContacted(t *testing.T) {
	_, a, h := oidcTenant(t)
	host := a.APIHost

	core.UseResolver(func(host string) []string { return []string{"10.0.0.5"} })
	guardedIdpClient(h, false)

	h.OIDC.Start("acme", nil, &host).AssertStatus(http.StatusBadGateway)

	if count := len(h.IdP.Requests); count != 0 {
		t.Errorf("the IdP requests = %d, want 0", count)
	}
}

// TestDiscoveryThePrivateAddressGuardCanBeLiftedForDevelopmentOnly ports
// testThePrivateAddressGuardCanBeLiftedForDevelopmentOnly.
func TestDiscoveryThePrivateAddressGuardCanBeLiftedForDevelopmentOnly(t *testing.T) {
	_, a, h := oidcTenant(t)
	host := a.APIHost

	core.UseResolver(func(host string) []string { return []string{"10.0.0.5"} })
	guardedIdpClient(h, true)

	h.OIDC.Start("acme", nil, &host).AssertStatus(http.StatusFound)
}

// TestDiscoveryADiscoveryDocumentIsCachedPerProviderAndIssuer ports
// testADiscoveryDocumentIsCachedPerProviderAndIssuer.
func TestDiscoveryADiscoveryDocumentIsCachedPerProviderAndIssuer(t *testing.T) {
	_, a, h := oidcTenant(t)
	host := a.APIHost

	h.OIDC.Start("acme", nil, &host)
	h.OIDC.Start("acme", nil, &host)

	if h.IdP.DiscoveryFetches != 1 {
		t.Errorf("the discovery fetches = %d, want 1", h.IdP.DiscoveryFetches)
	}
}

// TestDiscoveryAProviderThatIsDownDuringTheCallbackSendsTheBrowserBackWithAGenericReason
// ports testAProviderThatIsDownDuringTheCallbackSendsTheBrowserBackWithAGenericReason.
func TestDiscoveryAProviderThatIsDownDuringTheCallbackSendsTheBrowserBackWithAGenericReason(t *testing.T) {
	client, a, h := oidcTenant(t)
	host := a.APIHost

	started := h.OIDC.Start("acme", nil, &host)
	started.AssertStatus(http.StatusFound)
	state := identitytest.QueryOf(started.Header.Get("Location"))["state"]

	// The token endpoint answers 400.
	h.IdP.TokenBody = nil

	res := h.OIDC.AnswerCallback("acme", state, identitytest.SignInOptions{Host: &host})

	res.AssertStatus(http.StatusFound)
	query := identitytest.QueryOf(res.Header.Get("Location"))
	if len(query) != 1 || query["error"] != "provider_failed" {
		t.Fatalf("the return URL query = %v, want {error: provider_failed}", query)
	}

	if got := latestAuditReason(t, client, a); got != identity.OidcTokenRequestFailed {
		t.Errorf("the audit reason = %q, want %q", got, identity.OidcTokenRequestFailed)
	}
}