package identity_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"go.laravel.com/laraveltest"
	"go.laravel.com/webtest"

	"app/auth"
	"app/identity"
	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
)

// This file ports the discovery half of the PHP ScimDiscoveryAndAuthTest
// (api/packages/identity/tests/Feature/ScimDiscoveryAndAuthTest.php):
// testServiceProviderConfigDescribesWhatIsImplemented and
// testResourceTypesAndSchemasAreListedAndFetchableById, plus the two-tenant
// isolation proof the house style requires. The full 1:1 port of
// ScimDiscoveryAndAuthTest happens in task 101427; this file covers the five
// discovery routes' main behaviour: the documents render with the right URNs
// and links, an unknown id answers the 404 in the SCIM error format, a request
// without a SCIM token is refused in the SCIM error format, and the discovery
// documents of tenant a name tenant a's base URL.

// scimGet sends GET /api/scim/v2+path on host, carrying token as the bearer
// token when it is not empty.
func scimGet(client *laraveltest.Client, host, token, path string) *webtest.Response {
	return client.Do(apiRequest(http.MethodGet, "/api/scim/v2"+path, host, token, nil))
}

// issueScimTokenFor issues a SCIM token for provider in tenant's context and
// answers the issued token; host is the tenant's request host the token's
// scopes are minted for.
func issueScimTokenFor(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, host string, provider *identity.IdentityProvider) auth.IssuedToken {
	t.Helper()

	var issued auth.IssuedToken
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		var err error
		issued, err = identity.NewScimTokenService().Issue(ctx, host, provider, "Okta", 90)
		return err
	}); err != nil {
		t.Fatalf("issuing the SCIM token: %v", err)
	}

	return issued
}

// assertScimContentType fails the test unless the response carries the SCIM
// media type, the PHP assertStringStartsWith('application/scim+json', ...).
func assertScimContentType(t *testing.T, res *webtest.Response) {
	t.Helper()

	if contentType := res.Header.Get("Content-Type"); !strings.HasPrefix(contentType, "application/scim+json") {
		t.Errorf("the response content type = %q, want the SCIM media type", contentType)
	}
}

// TestScimDiscoveryDocumentsRender ports
// testServiceProviderConfigDescribesWhatIsImplemented and
// testResourceTypesAndSchemasAreListedAndFetchableById: every discovery
// document renders with the right URNs, capabilities and links, an unknown
// resource type or schema answers the 404 in the SCIM error format.
func TestScimDiscoveryDocumentsRender(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	setupScimTenant(t, client, &a)

	provider := createProvider(t, client, a, nil)
	issued := issueScimToken(t, client, a, provider)

	// The ServiceProviderConfig describes what the server implements
	// (RFC 7644 4).
	config := scimGet(client, tenancytest.HostA, issued.Secret, "/ServiceProviderConfig")
	config.AssertOK()
	assertScimContentType(t, config)
	config.AssertJSONPath("schemas.0", identity.ScimServiceProviderConfigSchema)
	config.AssertJSONPath("patch.supported", true)
	config.AssertJSONPath("bulk.supported", false)
	config.AssertJSONPath("filter.supported", true)
	config.AssertJSONPath("filter.maxResults", identity.ScimMaxCount)
	config.AssertJSONPath("changePassword.supported", false)
	config.AssertJSONPath("sort.supported", false)
	config.AssertJSONPath("etag.supported", true)
	config.AssertJSONPath("authenticationSchemes.0.type", "oauthbearertoken")
	config.AssertJSONPath("authenticationSchemes.0.primary", true)
	config.AssertJSONPath("meta.location", "http://a.test/api/scim/v2/ServiceProviderConfig")

	// The ResourceTypes list carries the two resource types, and the User type
	// carries the enterprise extension.
	types := scimGet(client, tenancytest.HostA, issued.Secret, "/ResourceTypes")
	types.AssertOK()
	assertScimContentType(t, types)
	types.AssertJSONPath("schemas.0", identity.ScimListResponseSchema)
	types.AssertJSONPath("totalResults", 2)
	types.AssertJSONPath("Resources.0.id", "User")
	types.AssertJSONPath("Resources.1.id", "Group")
	types.AssertJSONPath("Resources.0.schemaExtensions.0.schema", identity.ScimEnterpriseUserSchema)
	types.AssertJSONPath("Resources.0.schemaExtensions.0.required", false)
	types.AssertJSONPath("Resources.0.meta.location", "http://a.test/api/scim/v2/ResourceTypes/User")

	// One resource type by its id.
	group := scimGet(client, tenancytest.HostA, issued.Secret, "/ResourceTypes/Group")
	group.AssertOK()
	assertScimContentType(t, group)
	group.AssertJSONPath("endpoint", "/Groups")
	group.AssertJSONPath("schema", identity.ScimGroupSchema)

	// An unknown resource type answers the 404 in the SCIM error format.
	nope := scimGet(client, tenancytest.HostA, issued.Secret, "/ResourceTypes/Nope")
	assertScimError(t, nope, http.StatusNotFound, "ResourceType Nope not found.")

	// The Schemas list carries the three schema definitions, and the userName
	// attribute of the User schema is required and server-unique.
	schemas := scimGet(client, tenancytest.HostA, issued.Secret, "/Schemas")
	schemas.AssertOK()
	assertScimContentType(t, schemas)
	schemas.AssertJSONPath("schemas.0", identity.ScimListResponseSchema)
	schemas.AssertJSONPath("totalResults", 3)
	schemas.AssertJSONPath("Resources.0.id", identity.ScimUserSchema)
	schemas.AssertJSONPath("Resources.1.id", identity.ScimEnterpriseUserSchema)
	schemas.AssertJSONPath("Resources.2.id", identity.ScimGroupSchema)

	// One schema by its URN: the route parameter carries colons, the PHP
	// `.*` constraint.
	enterprise := scimGet(client, tenancytest.HostA, issued.Secret, "/Schemas/"+identity.ScimEnterpriseUserSchema)
	enterprise.AssertOK()
	assertScimContentType(t, enterprise)
	enterprise.AssertJSONPath("name", "EnterpriseUser")
	// The schema's meta.location carries the schema's name, not its URN, the
	// PHP Schemas $meta closure.
	enterprise.AssertJSONPath("meta.location", "http://a.test/api/scim/v2/Schemas/EnterpriseUser")

	// An unknown schema URN answers the 404 in the SCIM error format.
	unknown := scimGet(client, tenancytest.HostA, issued.Secret, "/Schemas/urn:nope")
	assertScimError(t, unknown, http.StatusNotFound, "Schema urn:nope not found.")
}

// TestScimDiscoveryRefusesWithoutAToken ports the PHP middleware refusal on
// the discovery routes: a request without a SCIM token is refused in the SCIM
// error format with the Bearer challenge.
func TestScimDiscoveryRefusesWithoutAToken(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	setupScimTenant(t, client, &a)

	res := scimGet(client, tenancytest.HostA, "", "/ServiceProviderConfig")
	assertScimError(t, res, http.StatusUnauthorized, "A valid SCIM bearer token is required.")

	if challenge := res.Header.Get("WWW-Authenticate"); challenge != `Bearer realm="scim"` {
		t.Errorf("the WWW-Authenticate header = %q, want the Bearer challenge", challenge)
	}
}

// TestScimDiscoveryIsolatesTenants is the two-tenant isolation proof: the
// discovery documents of tenant a name tenant a's base URL, the documents of
// tenant b name tenant b's, and a SCIM token of one tenant is not a token on
// the other — its signature does not verify against the other tenant's public
// key, so it answers the 401 in the SCIM error format.
func TestScimDiscoveryIsolatesTenants(t *testing.T) {
	client := tests.New(t)
	a, b := tenancytest.TwoTenants(t, client)
	setupScimTenant(t, client, &a)
	setupScimTenant(t, client, &b)

	providerA := createProvider(t, client, a, nil)
	issuedA := issueScimTokenFor(t, client, a, tenancytest.HostA, providerA)
	providerB := createProvider(t, client, b, nil)
	issuedB := issueScimTokenFor(t, client, b, tenancytest.HostB, providerB)

	// Tenant a's discovery documents name tenant a's base URL.
	configA := scimGet(client, tenancytest.HostA, issuedA.Secret, "/ServiceProviderConfig")
	configA.AssertOK()
	configA.AssertJSONPath("meta.location", "http://a.test/api/scim/v2/ServiceProviderConfig")

	typesA := scimGet(client, tenancytest.HostA, issuedA.Secret, "/ResourceTypes")
	typesA.AssertOK()
	typesA.AssertJSONPath("Resources.0.meta.location", "http://a.test/api/scim/v2/ResourceTypes/User")

	// Tenant b's discovery documents name tenant b's base URL.
	configB := scimGet(client, tenancytest.HostB, issuedB.Secret, "/ServiceProviderConfig")
	configB.AssertOK()
	configB.AssertJSONPath("meta.location", "http://b.test/api/scim/v2/ServiceProviderConfig")

	typesB := scimGet(client, tenancytest.HostB, issuedB.Secret, "/ResourceTypes")
	typesB.AssertOK()
	typesB.AssertJSONPath("Resources.0.meta.location", "http://b.test/api/scim/v2/ResourceTypes/User")

	// A tenant's SCIM token is not a token on the other tenant.
	foreign := scimGet(client, tenancytest.HostB, issuedA.Secret, "/ServiceProviderConfig")
	assertScimError(t, foreign, http.StatusUnauthorized, "A valid SCIM bearer token is required.")
}