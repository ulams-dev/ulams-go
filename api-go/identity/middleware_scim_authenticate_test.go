package identity_test

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/routing"
	"go.laravel.com/web"
	"go.laravel.com/webtest"

	"app/auth"
	"app/identity"
	"app/models"
	"app/passport"
	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
)

// This file ports the ScimAuthenticate middleware behaviour of the PHP
// ScimDiscoveryAndAuthTest (api/packages/identity/tests/Feature/
// ScimDiscoveryAndAuthTest.php): the SCIM token of one provider's service
// user passes and carries the provider, every other credential is refused in
// the SCIM error format, and the 401 carries the Bearer challenge. The full
// 1:1 port of ScimDiscoveryAndAuthTest happens in task 101427; this file
// covers the middleware itself.
//
// The PHP test drives the SCIM server through its real routes; the Go port
// registers a probe route behind the middleware (withScimTestRoutes) the way
// the auth package's middleware tests register their fixtures, and the probe
// answers the provider the middleware resolved.

// withScimTestRoutes registers the probe route the middleware tests need: a
// GET under /api/scim/v2 behind ScimAuthenticate that answers the slug of the
// provider the middleware resolved. The path sits in the token-scopes map's
// api/scim/* entry, so a SCIM token reaches the middleware instead of being
// denied by EnforceTokenScopes first.
func withScimTestRoutes() laraveltest.Option {
	return laraveltest.OptionFunc(func(t testing.TB, options *laravel.Options) {
		api := options.Routes.API
		options.Routes.API = func(route *routing.Router, cfg *config.Config) {
			api(route, cfg)

			route.Get("/scim/v2/probe", func(r *web.Request) *web.Response {
				return web.JSON(map[string]any{"slug": identity.ScimProvider(r).Slug})
			}).Middleware(identity.ScimAuthenticate{})
		}
	})
}

// setupScimTenant prepares tenant for a SCIM middleware test: it stores a
// fresh Passport key pair on the tenant, creates the personal access client
// and drops the registry's cached entry so requests resolve the tenant with
// its new keys.
func setupScimTenant(t *testing.T, client *laraveltest.Client, tenant *tenancy.Tenant) {
	t.Helper()

	setPassportKeys(t, client, tenant)
	tenancy.RegistryFrom(client.Context()).Forget(tenant.APIHost)
	createPersonalAccessClient(t, client, *tenant)
}

// issueScimToken issues a SCIM token for provider in tenant's context and
// answers the issued token; its Secret is the bearer credential the client
// sends.
func issueScimToken(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, provider *identity.IdentityProvider) auth.IssuedToken {
	t.Helper()

	var issued auth.IssuedToken
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		var err error
		issued, err = identity.NewScimTokenService().Issue(ctx, tenancytest.HostA, provider, "Okta", 90)
		return err
	}); err != nil {
		t.Fatalf("issuing the SCIM token: %v", err)
	}

	return issued
}

// issueKindToken issues a scoped personal access token of the given kind for
// user in tenant's database — a token whose api_token_meta row carries a kind
// other than scim — and answers its secret.
func issueKindToken(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, user *models.User, kind string) string {
	t.Helper()

	var issued passport.IssuedToken
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		var err error
		issued, err = passport.Issue(ctx, user, "test", []string{"*"})
		if err != nil {
			return err
		}

		meta := auth.ApiTokenMeta{
			TokenID:    issued.AccessToken.ID,
			Kind:       kind,
			CreatedVia: "cli",
		}

		return model.Create(ctx, &meta)
	}); err != nil {
		t.Fatalf("issuing the %s token: %v", kind, err)
	}

	return issued.Token
}

// scimProbe sends GET /api/scim/v2/probe on host, carrying token as the
// bearer token when it is not empty.
func scimProbe(client *laraveltest.Client, host, token string) *webtest.Response {
	return client.Do(apiRequest(http.MethodGet, "/api/scim/v2/probe", host, token, nil))
}

// assertScimError asserts the response is the SCIM error document: the
// application/scim+json content type, the error schema, the string status and
// the detail.
func assertScimError(t *testing.T, res *webtest.Response, status int, detail string) {
	t.Helper()

	if contentType := res.Header.Get("Content-Type"); !strings.HasPrefix(contentType, "application/scim+json") {
		t.Errorf("the response content type = %q, want the SCIM media type", contentType)
	}

	res.AssertStatus(status)
	res.AssertJSONPath("schemas.0", identity.ScimErrorSchema)
	res.AssertJSONPath("status", strconv.Itoa(status))
	res.AssertJSONPath("detail", detail)
}

// TestScimAuthenticateAcceptsAProviderToken proves the happy path: a SCIM
// token of the right kind and provider passes the middleware, and the probe
// answers the provider the middleware resolved — the PHP
// 'ulams.scim.provider' request attribute.
func TestScimAuthenticateAcceptsAProviderToken(t *testing.T) {
	client := tests.New(t, withScimTestRoutes())
	a, _ := tenancytest.TwoTenants(t, client)
	setupScimTenant(t, client, &a)

	provider := createProvider(t, client, a, nil)
	issued := issueScimToken(t, client, a, provider)

	res := scimProbe(client, tenancytest.HostA, issued.Secret)
	res.AssertOK()
	res.AssertJSONPath("slug", provider.Slug)

	if contentType := res.Header.Get("Content-Type"); !strings.Contains(contentType, "application/json") {
		t.Errorf("the probe's content type = %q, want a JSON content type", contentType)
	}
}

// TestScimAuthenticateRefusesOtherTokenKinds ports the PHP
// testOnlyATokenOfKindScimWorksOnScimRoutes: a personal access token of any
// other kind and a login token (no api_token_meta row) are refused with the
// 403 in the SCIM error format.
func TestScimAuthenticateRefusesOtherTokenKinds(t *testing.T) {
	client := tests.New(t, withScimTestRoutes())
	a, _ := tenancytest.TwoTenants(t, client)
	setupScimTenant(t, client, &a)

	provider := createProvider(t, client, a, nil)
	issueScimToken(t, client, a, provider)

	user := createTenantUser(t, client, a, "Alice", "alice@a.test")

	// A personal access token of another kind.
	cliToken := issueKindToken(t, client, a, user, auth.ApiTokenKindCli)
	res := scimProbe(client, tenancytest.HostA, cliToken)
	assertScimError(t, res, http.StatusForbidden, "This token cannot be used for SCIM. Create a SCIM token for the identity provider.")

	// A login token: no api_token_meta row, so no token context at all.
	loginToken := issueTokenFor(t, client, a, user)
	res = scimProbe(client, tenancytest.HostA, loginToken)
	assertScimError(t, res, http.StatusForbidden, "This token cannot be used for SCIM. Create a SCIM token for the identity provider.")
}

// TestScimAuthenticateRefusesARevokedToken ports the revoked half of the PHP
// testARevokedTokenAndADeletedProviderStopWorking: a revoked SCIM token is no
// longer a valid credential and answers the 401 with the challenge.
func TestScimAuthenticateRefusesARevokedToken(t *testing.T) {
	client := tests.New(t, withScimTestRoutes())
	a, _ := tenancytest.TwoTenants(t, client)
	setupScimTenant(t, client, &a)

	provider := createProvider(t, client, a, nil)
	issued := issueScimToken(t, client, a, provider)

	// The token works before the revocation.
	scimProbe(client, tenancytest.HostA, issued.Secret).AssertOK()

	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		return identity.NewScimTokenService().Revoke(ctx, provider, &issued.Meta)
	}); err != nil {
		t.Fatalf("revoking the token: %v", err)
	}

	res := scimProbe(client, tenancytest.HostA, issued.Secret)
	assertScimError(t, res, http.StatusUnauthorized, "A valid SCIM bearer token is required.")

	if challenge := res.Header.Get("WWW-Authenticate"); challenge != `Bearer realm="scim"` {
		t.Errorf("the WWW-Authenticate header = %q, want the Bearer challenge", challenge)
	}
}

// TestScimAuthenticateRefusesATokenWhoseProviderIsGone ports the deleted
// provider half of the PHP testARevokedTokenAndADeletedProviderStopWorking:
// the provider row is gone while the token still verifies, so the middleware
// answers the 403 that names the missing provider.
func TestScimAuthenticateRefusesATokenWhoseProviderIsGone(t *testing.T) {
	client := tests.New(t, withScimTestRoutes())
	a, _ := tenancytest.TwoTenants(t, client)
	setupScimTenant(t, client, &a)

	provider := createProvider(t, client, a, nil)
	issued := issueScimToken(t, client, a, provider)

	// Delete the provider row without revoking the token: the token still
	// verifies, but no provider holds its service user any more.
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		return model.Delete(ctx, provider)
	}); err != nil {
		t.Fatalf("deleting the provider: %v", err)
	}

	res := scimProbe(client, tenancytest.HostA, issued.Secret)
	assertScimError(t, res, http.StatusForbidden, "The identity provider of this token no longer exists.")
}

// TestScimAuthenticateRefusesAMissingCredential ports the PHP
// testNoTokenIsA401InTheScimFormatWithAChallenge and
// testATokenSignedByAnotherTenantsKeysIsNotAToken: a request without a bearer
// token, one with a token that is not a token at all and one signed with
// another tenant's key all answer the 401 in the SCIM error format with the
// Bearer challenge.
func TestScimAuthenticateRefusesAMissingCredential(t *testing.T) {
	client := tests.New(t, withScimTestRoutes())
	a, b := tenancytest.TwoTenants(t, client)
	setupScimTenant(t, client, &a)

	createProvider(t, client, a, nil)

	// No credential at all.
	res := scimProbe(client, tenancytest.HostA, "")
	assertScimError(t, res, http.StatusUnauthorized, "A valid SCIM bearer token is required.")

	if challenge := res.Header.Get("WWW-Authenticate"); challenge != `Bearer realm="scim"` {
		t.Errorf("the WWW-Authenticate header = %q, want the Bearer challenge", challenge)
	}

	// A token that is not a token: signed with no key this tenant knows.
	res = scimProbe(client, tenancytest.HostA, "ulams_pat_not-a-token")
	assertScimError(t, res, http.StatusUnauthorized, "A valid SCIM bearer token is required.")

	// A token signed with another tenant's key is not a token here either:
	// the signature does not verify against this tenant's public key.
	setupScimTenant(t, client, &b)
	bUser := createTenantUser(t, client, b, "Bob", "bob@b.test")
	foreignToken := issueTokenFor(t, client, b, bUser)
	res = scimProbe(client, tenancytest.HostA, foreignToken)
	assertScimError(t, res, http.StatusUnauthorized, "A valid SCIM bearer token is required.")
}