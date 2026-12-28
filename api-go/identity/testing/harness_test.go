package identitytest_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"go.laravel.com/model"

	"app/identity"
	"app/permissions"
	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
	identitytest "app/identity/testing"
)

// This file exercises the identity test harness the feature tests of tasks
// 101423-101429 build on: it boots a tenant, proves the harness seeds the
// auth and identity permissions and the admin, student and tutor roles, and
// proves the two fake identity providers answer a discovery and a metadata
// request through the HTTP seam the harness installs.

// TestHarnessBootsATenantAndSeeds proves identitytest.New prepares a tenant:
// the auth and identity permissions and the three roles exist afterwards.
func TestHarnessBootsATenantAndSeeds(t *testing.T) {
	client := tests.New(t, identitytest.ClientOptions()...)
	a, _ := tenancytest.TwoTenants(t, client)

	h := identitytest.New(t, client, a)
	if h == nil {
		t.Fatal("the harness is nil")
	}

	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		// The three roles the PHP TestCase's Role::findOrCreate calls create.
		for _, role := range []string{"admin", "tutor", "student"} {
			count, err := model.Query[permissions.Role]().WhereEq("name", role).Count(ctx)
			if err != nil {
				return err
			}
			if count != 1 {
				t.Errorf("the %s role: %d rows, want 1", role, count)
			}
		}

		// The identity permissions the IdentityPermissionSeeder creates.
		for _, name := range identity.AdminPermissions() {
			count, err := model.Query[permissions.Permission]().WhereEq("name", name).Count(ctx)
			if err != nil {
				return err
			}
			if count != 1 {
				t.Errorf("the %s permission: %d rows, want 1", name, count)
			}
		}

		return nil
	}); err != nil {
		t.Fatalf("checking the seeded tenant: %v", err)
	}
}

// TestHarnessFakesAnswerDiscoveryAndMetadata proves the two fake identity
// providers answer through the HTTP seam the harness installs: the OIDC fake
// answers a discovery request, the SAML fake answers a metadata request.
func TestHarnessFakesAnswerDiscoveryAndMetadata(t *testing.T) {
	client := tests.New(t, identitytest.ClientOptions()...)
	a, _ := tenancytest.TwoTenants(t, client)

	h := identitytest.New(t, client, a)

	httpClient := &http.Client{Transport: h.Transport()}

	// The OIDC fake answers the discovery document.
	discovery, err := httpClient.Get(identitytest.Issuer + "/.well-known/openid-configuration")
	if err != nil {
		t.Fatalf("the discovery request failed: %v", err)
	}
	defer discovery.Body.Close()

	if discovery.StatusCode != http.StatusOK {
		t.Errorf("the discovery status = %d, want 200", discovery.StatusCode)
	}

	var doc map[string]any
	body, _ := io.ReadAll(discovery.Body)
	if err := json.Unmarshal(body, &doc); err != nil {
		t.Fatalf("decoding the discovery document: %v", err)
	}
	if doc["issuer"] != identitytest.Issuer {
		t.Errorf("the discovery issuer = %v, want %s", doc["issuer"], identitytest.Issuer)
	}
	if h.IdP.DiscoveryFetches != 1 {
		t.Errorf("the discovery fetches = %d, want 1", h.IdP.DiscoveryFetches)
	}

	// The SAML fake answers the metadata document.
	metadata, err := httpClient.Get(identitytest.SamlMetadataURL)
	if err != nil {
		t.Fatalf("the metadata request failed: %v", err)
	}
	defer metadata.Body.Close()

	if metadata.StatusCode != http.StatusOK {
		t.Errorf("the metadata status = %d, want 200", metadata.StatusCode)
	}

	metadataBody, _ := io.ReadAll(metadata.Body)
	if !strings.Contains(string(metadataBody), identitytest.SamlEntityID) {
		t.Error("the metadata document does not carry the entity id")
	}
	if len(h.SamlIdP.Requests) != 1 {
		t.Errorf("the recorded metadata requests = %d, want 1", len(h.SamlIdP.Requests))
	}
}

// TestHarnessOIDCSignInRidesTheFake walks the whole OIDC sign-in over the
// harness: the start redirects to the fake's authorization endpoint, the
// callback answers as the provider would and hands the browser a one-time
// code, and the exchange redeems it for a Passport token. It proves the OIDC
// runner is wired to the fake and the tenant.
func TestHarnessOIDCSignInRidesTheFake(t *testing.T) {
	client := tests.New(t, identitytest.ClientOptions()...)
	a, _ := tenancytest.TwoTenants(t, client)

	h := identitytest.New(t, client, a)
	h.Provider(t, nil)

	host := a.APIHost
	result := h.OIDC.SignIn(nil, identitytest.SignInOptions{
		Slug:      "acme",
		StartHost: &host,
		Host:      &host,
	})
	result.Response.AssertStatus(http.StatusFound)

	returned := h.OIDC.Returned(result.Response)
	code := returned["code"]
	if code == "" {
		t.Fatal("the callback did not hand out a one-time code")
	}

	exchange := h.OIDC.Exchange(code, nil, &host)
	exchange.AssertOK()

	var body struct {
		Data struct {
			Token string `json:"token"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(exchange.Body), &body); err != nil {
		t.Fatalf("decoding the exchange body: %v", err)
	}
	if body.Data.Token == "" {
		t.Error("the exchange answered an empty token")
	}
}

// TestHarnessSamlSignInRidesTheFake walks the whole SAML sign-in over the
// harness: the start redirects to the fake's single sign-on URL with an
// AuthnRequest, the runner answers a signed assertion and posts it to the ACS,
// which hands the browser a one-time code. It proves the SAML runner and the
// fake's XML signing are wired to the tenant.
func TestHarnessSamlSignInRidesTheFake(t *testing.T) {
	client := tests.New(t, identitytest.ClientOptions()...)
	a, _ := tenancytest.TwoTenants(t, client)

	h := identitytest.New(t, client, a)
	h.SamlProvider(t, nil)

	host := a.APIHost
	result := h.SAML.SamlSignIn(identitytest.ResponseOptions{}, identitytest.SamlSignInOptions{
		Slug: "acme-saml",
		Host: &host,
	})
	result.Response.AssertStatus(http.StatusFound)

	if result.Authn.ID == "" {
		t.Fatal("the start did not carry an AuthnRequest id")
	}

	returned := h.OIDC.Returned(result.Response)
	if returned["code"] == "" {
		t.Fatal("the ACS did not hand out a one-time code")
	}
}