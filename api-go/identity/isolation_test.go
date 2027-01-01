package identity_test

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"

	laravel "go.laravel.com"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/auth"
	"app/identity"
	identitytest "app/identity/testing"
	"app/permissions"
	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
)

// This file ports the PHP IsolationTest
// (api/packages/identity/tests/Feature/IsolationTest.php): access control and
// tenant isolation for every identity endpoint. A tenant is one database
// chosen by host, so a provider, state or code of tenant a is simply unknown
// at tenant b; the host-bound checks below prove the state and code are tied
// to the host as well.
//
// The PHP runs against one database with two hosts; the Go port runs against
// two real tenant databases (tenancytest.TwoTenants), so a cross-tenant
// lookup fails because the row does not exist in the other database. The
// deliberate differences are recorded in port/packages/identity/deviations.md.

// isolationTenant boots a client with the identity harness on tenant a and
// answers it together with both tenants. It is the setUp of the isolation
// tests that ride the harness: the permissions are seeded, the roles exist and
// the fake identity providers are installed.
func isolationTenant(t *testing.T) (*laraveltest.Client, tenancy.Tenant, tenancy.Tenant, *identitytest.Harness) {
	t.Helper()

	client := tests.New(t, append(identitytest.ClientOptions(),
		laraveltest.OptionFunc(func(_ testing.TB, options *laravel.Options) {
			options.Packages = append(options.Packages, scimModelFieldsPackage{fields: emptyModelFields()})
		}),
	)...)
	a, b := tenancytest.TwoTenants(t, client)
	h := identitytest.New(t, client, a)

	return client, a, b, h
}

// auditActionCount answers the number of identity audit rows of tenant with
// the given action.
func auditActionCount(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, action string) int {
	t.Helper()

	count := 0
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		var err error
		count, err = model.Query[identity.IdentityAudit]().WhereEq("action", action).Count(ctx)
		return err
	}); err != nil {
		t.Fatalf("counting the audit rows: %v", err)
	}

	return count
}

// TestIsolationGuestsGet401AndStudentsAndTutorsGet403OnEveryAdminEndpoint
// ports testGuestsGet401AndStudentsAndTutorsGet403OnEveryAdminEndpoint: every
// admin endpoint refuses a guest with the 401 and a student or tutor with the
// 403, and the refused calls change nothing.
func TestIsolationGuestsGet401AndStudentsAndTutorsGet403OnEveryAdminEndpoint(t *testing.T) {
	client, a, _, h := isolationTenant(t)
	provider := h.Provider(t, nil)
	_, studentToken := h.Student(t, "Stu", "stu@a.test")
	_, tutorToken := h.Tutor(t, "Tut", "tut@a.test")

	id := provider.ID.String()
	base := "/api/admin/identity"
	endpoints := []struct{ method, path string }{
		{http.MethodGet, base + "/providers"},
		{http.MethodPost, base + "/providers"},
		{http.MethodGet, base + "/providers/" + id},
		{http.MethodPut, base + "/providers/" + id},
		{http.MethodDelete, base + "/providers/" + id},
		{http.MethodPost, base + "/providers/" + id + "/metadata/refresh"},
		{http.MethodPost, base + "/providers/" + id + "/sp-keys/rotate"},
		{http.MethodGet, base + "/audit"},
		{http.MethodGet, base + "/audit/verify"},
	}

	for _, ep := range endpoints {
		client.Do(apiRequest(ep.method, ep.path, tenancytest.HostA, studentToken, nil)).
			AssertStatus(http.StatusForbidden)
		client.Do(apiRequest(ep.method, ep.path, tenancytest.HostA, tutorToken, nil)).
			AssertStatus(http.StatusForbidden)
	}
	for _, ep := range endpoints {
		client.Do(apiRequest(ep.method, ep.path, tenancytest.HostA, "", nil)).
			AssertStatus(http.StatusUnauthorized)
	}

	// The refused calls changed nothing: the provider survives and the audit
	// trail is still empty.
	if findProviderBySlug(t, client, a, "acme") == nil {
		t.Error("the provider is gone after the refused admin calls")
	}
	if count := auditRowCount(t, client, a); count != 0 {
		t.Errorf("tenant a carries %d identity audit rows, want 0", count)
	}
}

// TestIsolationTheTwoPermissionsAreSeparate ports
// testTheTwoPermissionsAreSeparate: the audit-read permission does not open
// the provider endpoints and the provider-manage permission does not open the
// audit endpoints.
func TestIsolationTheTwoPermissionsAreSeparate(t *testing.T) {
	client, a, _, h := isolationTenant(t)
	provider := h.Provider(t, nil)

	auditor, auditorToken := h.Student(t, "Aud", "aud@a.test")
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		return permissions.GivePermission(ctx, &auditor, identity.PermissionAuditRead)
	}); err != nil {
		t.Fatalf("granting the audit permission: %v", err)
	}

	manager, managerToken := h.Student(t, "Man", "man@a.test")
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		return permissions.GivePermission(ctx, &manager, identity.PermissionProviderManage)
	}); err != nil {
		t.Fatalf("granting the manage permission: %v", err)
	}

	client.Do(apiRequest(http.MethodGet, "/api/admin/identity/audit", tenancytest.HostA, auditorToken, nil)).
		AssertStatus(http.StatusOK)
	client.Do(apiRequest(http.MethodGet, "/api/admin/identity/providers", tenancytest.HostA, auditorToken, nil)).
		AssertStatus(http.StatusForbidden)
	client.Do(apiRequest(http.MethodGet, "/api/admin/identity/providers/"+provider.ID.String(), tenancytest.HostA, managerToken, nil)).
		AssertStatus(http.StatusOK)
	client.Do(apiRequest(http.MethodGet, "/api/admin/identity/audit", tenancytest.HostA, managerToken, nil)).
		AssertStatus(http.StatusForbidden)
}

// TestIsolationAnIdFromAnotherTenantIsAnUnknownId ports
// testAnIdFromAnotherTenantIsAnUnknownId: an id that names a row of another
// tenant, a random id and a garbage id all answer the 404.
func TestIsolationAnIdFromAnotherTenantIsAnUnknownId(t *testing.T) {
	client, _, b, h := isolationTenant(t)
	_, adminToken := h.Admin(t, "Ada", "ada@a.test")

	// A provider that lives in tenant b's database: tenant a never saw it.
	otherTenant := createProvider(t, client, b, nil)

	ids := []string{
		otherTenant.ID.String(),
		uuid.NewString(),
		"nope",
	}

	for _, id := range ids {
		client.Do(apiRequest(http.MethodGet, "/api/admin/identity/providers/"+id, tenancytest.HostA, adminToken, nil)).
			AssertStatus(http.StatusNotFound)
		client.Do(apiRequest(http.MethodPut, "/api/admin/identity/providers/"+id, tenancytest.HostA, adminToken, map[string]any{"name": "x"})).
			AssertStatus(http.StatusNotFound)
		client.Do(apiRequest(http.MethodDelete, "/api/admin/identity/providers/"+id, tenancytest.HostA, adminToken, nil)).
			AssertStatus(http.StatusNotFound)
	}
}

// TestIsolationPublicEndpointsOnlyShowWhatIsEnabledForThisTenant ports
// testPublicEndpointsOnlyShowWhatIsEnabledForThisTenant: the public provider
// list carries the enabled providers only, and the start of a disabled or
// unknown provider answers the 404.
func TestIsolationPublicEndpointsOnlyShowWhatIsEnabledForThisTenant(t *testing.T) {
	client, _, _, h := isolationTenant(t)
	host := h.Tenant.APIHost

	h.ProviderWith(t, "on", func(p *identity.IdentityProvider) { p.Name = "On" })
	h.ProviderWith(t, "off", func(p *identity.IdentityProvider) {
		p.Name = "Off"
		p.Enabled = false
	})

	res := client.Do(apiRequest(http.MethodGet, "/api/identity/providers", tenancytest.HostA, "", nil))
	res.AssertOK()

	list := res.JSON[ssoProviderList]()
	if len(list.Data) != 1 {
		t.Fatalf("the provider list holds %d entries, want 1: %+v", len(list.Data), list.Data)
	}
	if list.Data[0].Slug != "on" || list.Data[0].Name != "On" || list.Data[0].Protocol != "oidc" {
		t.Errorf("the provider = %+v, want the on provider", list.Data[0])
	}

	h.OIDC.Start("off", nil, &host).AssertStatus(http.StatusNotFound)
	h.OIDC.Start("unknown-in-this-tenant", nil, &host).AssertStatus(http.StatusNotFound)
}

// TestIsolationASignInStartedOnOneHostCannotFinishOnAnother ports
// testASignInStartedOnOneHostCannotFinishOnAnother: the authorization URL
// names the host the start rode on, and the callback on the other host
// answers the 400 because the state lives in the first tenant's database. The
// token endpoint is never reached.
func TestIsolationASignInStartedOnOneHostCannotFinishOnAnother(t *testing.T) {
	_, a, _, h := isolationTenant(t)
	h.Provider(t, nil)
	hostA := a.APIHost
	hostB := tenancytest.HostB

	started := h.OIDC.Start("acme", nil, &hostA)
	started.AssertStatus(http.StatusFound)
	authQuery := identitytest.QueryOf(started.Header.Get("Location"))

	if want := "http://" + hostA + "/api/identity/oidc/acme/callback"; authQuery["redirect_uri"] != want {
		t.Errorf("the redirect_uri = %q, want %q", authQuery["redirect_uri"], want)
	}

	h.OIDC.AnswerCallback("acme", authQuery["state"], identitytest.SignInOptions{Host: &hostB}).
		AssertStatus(http.StatusBadRequest)

	if tokens := h.IdP.RequestsTo("/token"); len(tokens) != 0 {
		t.Errorf("the IdP answered %d token requests, want 0", len(tokens))
	}
}

// TestIsolationACodeIssuedOnOneHostCannotBeRedeemedOnAnother ports
// testACodeIssuedOnOneHostCannotBeRedeemedOnAnother: the exchange on the
// other host answers the 400 because the code lives in the first tenant's
// database.
//
// The PHP burns the code with the failed attempt, so it is useless at its own
// tenant as well; the Go port's failed attempt runs on the other tenant's
// database and never sees the code, so the code survives and the exchange at
// its own host succeeds (deviations.md).
func TestIsolationACodeIssuedOnOneHostCannotBeRedeemedOnAnother(t *testing.T) {
	_, a, _, h := isolationTenant(t)
	h.Provider(t, nil)
	hostA := a.APIHost
	hostB := tenancytest.HostB

	verifier := h.OIDC.NewVerifier()
	result := h.OIDC.SignIn(nil, identitytest.SignInOptions{StartHost: &hostA, Host: &hostA})
	result.Response.AssertStatus(http.StatusFound)
	code := h.OIDC.Returned(result.Response)["code"]

	h.OIDC.Exchange(code, &verifier, &hostB).AssertStatus(http.StatusBadRequest)

	// The code survived the refused exchange at the other tenant, so the
	// exchange at its own host succeeds.
	h.OIDC.Exchange(code, &verifier, &hostA).AssertStatus(http.StatusOK)
}

// TestIsolationASuccessfulSignInAtOneHostWorksAtItsOwnHost ports
// testASuccessfulSignInAtOneHostWorksAtItsOwnHost: the full sign-in and the
// exchange at the host the sign-in started on.
func TestIsolationASuccessfulSignInAtOneHostWorksAtItsOwnHost(t *testing.T) {
	_, a, _, h := isolationTenant(t)
	h.Provider(t, nil)
	hostA := a.APIHost

	verifier := h.OIDC.NewVerifier()
	result := h.OIDC.SignIn(nil, identitytest.SignInOptions{StartHost: &hostA, Host: &hostA})
	code := h.OIDC.Returned(result.Response)["code"]

	h.OIDC.Exchange(code, &verifier, &hostA).AssertStatus(http.StatusOK)
}

// TestIsolationSamlEndpointsOfAnotherTenantsProviderDoNotExist ports
// testSamlEndpointsOfAnotherTenantsProviderDoNotExist: a provider that lives
// in one tenant's database is unknown at the other tenant — its metadata and
// single logout answer the 404, its assertion consumer service the 400 (the
// state is unknown) and its start the 404.
func TestIsolationSamlEndpointsOfAnotherTenantsProviderDoNotExist(t *testing.T) {
	client := tests.New(t, laraveltest.Env(map[string]string{"FRONTEND_URL": ssoFront}))
	a, _ := tenancytest.TwoTenants(t, client)
	setupSamlTenant(t, client, &a)

	idp := newSamlIdpKeys(t)
	createSamlProvider(t, client, a, "only-here", idp)

	metadata := client.Do(apiRequest(http.MethodGet, "/api/identity/saml/only-here/metadata", tenancytest.HostB, "", nil))
	metadata.AssertStatus(http.StatusNotFound)

	slo := client.Do(apiRequest(http.MethodGet, "/api/identity/saml/only-here/slo?SAMLRequest=x", tenancytest.HostB, "", nil))
	slo.AssertStatus(http.StatusNotFound)

	acs := client.Do(formRequest(http.MethodPost, "/api/identity/saml/only-here/acs", tenancytest.HostB, "", url.Values{
		"SAMLResponse": {"x"},
		"RelayState":   {"x"},
	}))
	acs.AssertStatus(http.StatusBadRequest)

	verifier := newHandoffVerifier(t)
	start := client.Do(apiRequest(http.MethodGet, ssoStartURL("only-here", auth.ChallengeFor(verifier)), tenancytest.HostB, "", nil))
	start.AssertStatus(http.StatusNotFound)
}

// TestIsolationASamlSignInStartedOnOneHostCannotFinishOnAnother ports
// testASamlSignInStartedOnOneHostCannotFinishOnAnother: the AuthnRequest names
// the host the start rode on, and the assertion consumer service on the other
// host answers the 400 because the state is bound to the host it was started
// on. The refused sign-in creates no account and writes no audit row.
func TestIsolationASamlSignInStartedOnOneHostCannotFinishOnAnother(t *testing.T) {
	client := tests.New(t, laraveltest.Env(map[string]string{"FRONTEND_URL": ssoFront}))
	a, _ := tenancytest.TwoTenants(t, client)
	setupSamlTenant(t, client, &a)

	idp := newSamlIdpKeys(t)
	createSamlProvider(t, client, a, "acme-saml", idp)

	start := samlStart(t, client, tenancytest.HostA, "acme-saml")
	relayState := start.Get("RelayState")

	// The AuthnRequest names the host the start rode on.
	raw, err := decodeSamlMessage(start.Get("SAMLRequest"))
	if err != nil {
		t.Fatalf("decoding the AuthnRequest: %v", err)
	}
	_, acsA, _ := spUrls(tenancytest.HostA, "acme-saml")
	if !strings.Contains(string(raw), acsA) {
		t.Errorf("the AuthnRequest does not name %q:\n%s", acsA, string(raw))
	}

	requestID := authnRequestID(t, start.Get("SAMLRequest"))
	responseXML := samlResponseXml(t, idp, tenancytest.HostA, "acme-saml", requestID, "ada@example.com", "user-1")

	// The state is bound to the host it was started on: the assertion consumer
	// service on the other host answers the 400.
	acs := client.Do(formRequest(http.MethodPost, "/api/identity/saml/acme-saml/acs", tenancytest.HostB, "", url.Values{
		"SAMLResponse": {base64.StdEncoding.EncodeToString([]byte(responseXML))},
		"RelayState":   {relayState},
	}))
	acs.AssertStatus(http.StatusBadRequest)

	if count := userCount(t, client, a, "ada@example.com"); count != 0 {
		t.Errorf("the refused sign-in created %d users, want 0", count)
	}
	if count := auditActionCount(t, client, a, "sso.login"); count != 0 {
		t.Errorf("tenant a carries %d sso.login audit rows, want 0", count)
	}
}

// TestIsolationAResponseMadeForOneTenantsServiceProviderFailsAtAnother ports
// testAResponseMadeForOneTenantsServiceProviderFailsAtAnother: tenant b's own
// sign-in, answered with an assertion the IdP made for tenant a (audience,
// destination and recipient of a), fails at b with the provider_failed reason.
func TestIsolationAResponseMadeForOneTenantsServiceProviderFailsAtAnother(t *testing.T) {
	client := tests.New(t, laraveltest.Env(map[string]string{"FRONTEND_URL": ssoFront}))
	a, b := tenancytest.TwoTenants(t, client)
	setupSamlTenant(t, client, &a)
	setupSamlTenant(t, client, &b)

	idp := newSamlIdpKeys(t)
	createSamlProvider(t, client, a, "acme-saml", idp)
	createSamlProvider(t, client, b, "acme-saml", idp)

	// Tenant b's own sign-in, answered with an assertion the IdP made for
	// tenant a.
	startB := samlStart(t, client, tenancytest.HostB, "acme-saml")
	requestIDB := authnRequestID(t, startB.Get("SAMLRequest"))
	forA := samlResponseXml(t, idp, tenancytest.HostA, "acme-saml", requestIDB, "ada@example.com", "user-1")

	res := client.Do(formRequest(http.MethodPost, "/api/identity/saml/acme-saml/acs", tenancytest.HostB, "", url.Values{
		"SAMLResponse": {base64.StdEncoding.EncodeToString([]byte(forA))},
		"RelayState":   {startB.Get("RelayState")},
	}))
	res.AssertStatus(http.StatusFound)

	parsed, err := url.Parse(res.Header.Get("Location"))
	if err != nil {
		t.Fatalf("parsing the return URL %q: %v", res.Header.Get("Location"), err)
	}
	params := parsed.Query()
	if params.Get("error") != "provider_failed" {
		t.Errorf("the error = %q, want provider_failed (params %v)", params.Get("error"), params)
	}
	if params.Get("code") != "" {
		t.Errorf("the return URL carries a code: %v", params)
	}

	lastFailure := providerLastError(t, client, b, "acme-saml")
	if lastFailure != identity.SamlAudience && lastFailure != identity.SamlDestination {
		t.Errorf("the last failure = %q, want audience_mismatch or destination_mismatch", lastFailure)
	}
}

// TestIsolationASamlMetadataDocumentNamesTheHostItWasFetchedFrom ports
// testASamlMetadataDocumentNamesTheHostItWasFetchedFrom: the metadata document
// names the host it was fetched from and never the other host.
func TestIsolationASamlMetadataDocumentNamesTheHostItWasFetchedFrom(t *testing.T) {
	client := tests.New(t, laraveltest.Env(map[string]string{"FRONTEND_URL": ssoFront}))
	a, b := tenancytest.TwoTenants(t, client)
	setupSamlTenant(t, client, &a)
	setupSamlTenant(t, client, &b)

	idp := newSamlIdpKeys(t)
	createSamlProvider(t, client, a, "acme-saml", idp)
	createSamlProvider(t, client, b, "acme-saml", idp)

	entityIDA, _, _ := spUrls(tenancytest.HostA, "acme-saml")
	entityIDB, _, _ := spUrls(tenancytest.HostB, "acme-saml")

	resA := client.Do(apiRequest(http.MethodGet, "/api/identity/saml/acme-saml/metadata", tenancytest.HostA, "", nil))
	resA.AssertStatus(http.StatusOK)
	bodyA := string(resA.Body)
	if !strings.Contains(bodyA, `entityID="`+entityIDA+`"`) {
		t.Errorf("the metadata of a does not name %q:\n%s", entityIDA, bodyA)
	}
	if strings.Contains(bodyA, "b.test") {
		t.Errorf("the metadata of a names the other host:\n%s", bodyA)
	}

	resB := client.Do(apiRequest(http.MethodGet, "/api/identity/saml/acme-saml/metadata", tenancytest.HostB, "", nil))
	resB.AssertStatus(http.StatusOK)
	bodyB := string(resB.Body)
	if !strings.Contains(bodyB, `entityID="`+entityIDB+`"`) {
		t.Errorf("the metadata of b does not name %q:\n%s", entityIDB, bodyB)
	}
}

// TestIsolationASamlLogoutRequestForAnotherHostIsRefused ports
// testASamlLogoutRequestForAnotherHostIsRefused: a logout message made for
// the service provider on one host is refused at the other host with the 400
// and accepted at its own host with the redirect.
func TestIsolationASamlLogoutRequestForAnotherHostIsRefused(t *testing.T) {
	client := tests.New(t, laraveltest.Env(map[string]string{"FRONTEND_URL": ssoFront}))
	a, b := tenancytest.TwoTenants(t, client)
	setupSamlTenant(t, client, &a)
	setupSamlTenant(t, client, &b)

	idp := newSamlIdpKeys(t)
	createSamlProvider(t, client, a, "acme-saml", idp)
	createSamlProvider(t, client, b, "acme-saml", idp)

	// A logout message made for the service provider on host a.
	query := signedLogoutRequest(t, idp, tenancytest.HostA, "acme-saml")

	// The other host refuses it: the destination is not its single logout.
	client.Do(apiRequest(http.MethodGet, "/api/identity/saml/acme-saml/slo?"+query, tenancytest.HostB, "", nil)).
		AssertStatus(http.StatusBadRequest)

	// Its own host accepts it and sends the browser to the identity provider.
	client.Do(apiRequest(http.MethodGet, "/api/identity/saml/acme-saml/slo?"+query, tenancytest.HostA, "", nil)).
		AssertStatus(http.StatusFound)
}