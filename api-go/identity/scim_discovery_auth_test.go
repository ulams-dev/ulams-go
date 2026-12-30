package identity_test

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/auth"
	"app/identity"
	"app/models"
	"app/permissions"
	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
	identitytest "app/identity/testing"
)

// This file is the 1:1 port of the PHP ScimDiscoveryAndAuthTest
// (api/packages/identity/tests/Feature/ScimDiscoveryAndAuthTest.php, 16
// methods). It drives the SCIM server through the identity test harness the
// way the PHP test drives it through the RunsScim trait: the discovery
// documents, the SCIM error format, the 401 with the Bearer challenge, the
// token-kind enforcement, the cross-tenant tokens, the revoked token and the
// deleted provider, the per-token rate limit, the administrator's token
// create/list/revoke, the service user, the at-most-two-active rotation, the
// 365-day cap, the permissions and the per-provider isolation.
//
// The harness (identitytest.New) is the Go counterpart of the PHP TestCase:
// it seeds the permissions and the roles, stores a fresh Passport key pair and
// creates the personal access client, so the SCIM token service and the admin
// token endpoints issue tokens the way the PHP application does.

// scimAuthTenant boots a tenant with the identity harness. It is the Go
// counterpart of the PHP TestCase's setUp for the SCIM tests.
func scimAuthTenant(t *testing.T) (*identitytest.Harness, tenancy.Tenant) {
	t.Helper()

	// The model-fields package is not ported yet, but the admin user list
	// reads the users' additional fields through contracts.ModelFields, so
	// the test supplies the empty fake the auth tests supply
	// (port/CONTRACTS.md).
	options := append(identitytest.ClientOptions(), laraveltest.OptionFunc(func(_ testing.TB, opts *laravel.Options) {
		opts.Packages = append(opts.Packages, scimModelFieldsPackage{fields: &scimModelFields{}})
	}))

	client := tests.New(t, options...)
	a, _ := tenancytest.TwoTenants(t, client)
	h := identitytest.New(t, client, a)

	// The harness stores the passport keys on h.Tenant, not on the tenant
	// TwoTenants answered, so the tests issue their tokens through h.Tenant.
	return h, h.Tenant
}

// scimExternalIdCount answers how many external-id rows the tenant carries.
func scimExternalIdCount(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant) int {
	t.Helper()

	count := 0
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		var err error
		count, err = model.Query[identity.ExternalId]().Count(ctx)
		return err
	}); err != nil {
		t.Fatalf("counting the external ids: %v", err)
	}

	return count
}

// TestScimServiceProviderConfigDescribesWhatIsImplemented ports
// testServiceProviderConfigDescribesWhatIsImplemented: the ServiceProviderConfig
// document describes what the server implements (RFC 7644 4).
func TestScimServiceProviderConfigDescribesWhatIsImplemented(t *testing.T) {
	h, _ := scimAuthTenant(t)
	provider := h.SCIM.ScimProvider(t)
	h.SCIM.ScimToken(provider, "")

	res := h.SCIM.Scim(http.MethodGet, "/ServiceProviderConfig", nil, nil, nil)
	res.AssertOK()
	assertScimContentType(t, res)
	res.AssertJSONPath("schemas.0", identity.ScimServiceProviderConfigSchema)
	res.AssertJSONPath("patch.supported", true)
	res.AssertJSONPath("bulk.supported", false)
	res.AssertJSONPath("filter.supported", true)
	res.AssertJSONPath("filter.maxResults", identity.ScimMaxCount)
	res.AssertJSONPath("changePassword.supported", false)
	res.AssertJSONPath("sort.supported", false)
	res.AssertJSONPath("etag.supported", true)
	res.AssertJSONPath("authenticationSchemes.0.type", "oauthbearertoken")
	res.AssertJSONPath("authenticationSchemes.0.primary", true)
	res.AssertJSONPath("meta.location", "http://"+h.Tenant.APIHost+"/api/scim/v2/ServiceProviderConfig")
}

// TestScimResourceTypesAndSchemasAreListedAndFetchableById ports
// testResourceTypesAndSchemasAreListedAndFetchableById: the ResourceTypes and
// Schemas lists render, one resource type and one schema are fetchable by id,
// an unknown id answers the 404 in the SCIM error format, and the userName
// attribute of the User schema is required and server-unique.
func TestScimResourceTypesAndSchemasAreListedAndFetchableById(t *testing.T) {
	h, _ := scimAuthTenant(t)
	provider := h.SCIM.ScimProvider(t)
	h.SCIM.ScimToken(provider, "")

	types := h.SCIM.Scim(http.MethodGet, "/ResourceTypes", nil, nil, nil)
	types.AssertOK()
	types.AssertJSONPath("totalResults", 2)
	types.AssertJSONPath("Resources.0.id", "User")
	types.AssertJSONPath("Resources.1.id", "Group")
	types.AssertJSONPath("Resources.0.schemaExtensions.0.schema", identity.ScimEnterpriseUserSchema)
	types.AssertJSONPath("Resources.0.schemaExtensions.0.required", false)

	group := h.SCIM.Scim(http.MethodGet, "/ResourceTypes/Group", nil, nil, nil)
	group.AssertOK()
	group.AssertJSONPath("endpoint", "/Groups")

	nope := h.SCIM.Scim(http.MethodGet, "/ResourceTypes/Nope", nil, nil, nil)
	assertScimError(t, nope, http.StatusNotFound, "ResourceType Nope not found.")

	schemas := h.SCIM.Scim(http.MethodGet, "/Schemas", nil, nil, nil)
	schemas.AssertOK()
	schemas.AssertJSONPath("Resources.0.id", identity.ScimUserSchema)
	schemas.AssertJSONPath("Resources.1.id", identity.ScimEnterpriseUserSchema)
	schemas.AssertJSONPath("Resources.2.id", identity.ScimGroupSchema)

	enterprise := h.SCIM.Scim(http.MethodGet, "/Schemas/"+identity.ScimEnterpriseUserSchema, nil, nil, nil)
	enterprise.AssertOK()
	enterprise.AssertJSONPath("name", "EnterpriseUser")

	unknown := h.SCIM.Scim(http.MethodGet, "/Schemas/urn:nope", nil, nil, nil)
	unknown.AssertStatus(http.StatusNotFound)

	// The userName attribute of the User schema is required and server-unique.
	userSchema := schemas.JSON[map[string]any]()
	resources, _ := userSchema["Resources"].([]any)
	var userName map[string]any
	for _, raw := range resources {
		resource, _ := raw.(map[string]any)
		if resource["id"] != identity.ScimUserSchema {
			continue
		}
		attributes, _ := resource["attributes"].([]any)
		for _, attr := range attributes {
			attribute, _ := attr.(map[string]any)
			if attribute["name"] == "userName" {
				userName = attribute
			}
		}
	}
	if userName == nil {
		t.Fatal("the User schema carries no userName attribute")
	}
	if userName["required"] != true {
		t.Errorf("the userName attribute's required = %v, want true", userName["required"])
	}
	if userName["uniqueness"] != "server" {
		t.Errorf("the userName attribute's uniqueness = %v, want server", userName["uniqueness"])
	}
}

// TestScimErrorsUseTheScimErrorFormat ports testErrorsUseTheScimErrorFormat:
// an error answers the SCIM error document with the string status and the
// detail.
func TestScimErrorsUseTheScimErrorFormat(t *testing.T) {
	h, _ := scimAuthTenant(t)
	provider := h.SCIM.ScimProvider(t)
	h.SCIM.ScimToken(provider, "")

	res := h.SCIM.Scim(http.MethodGet, "/Users/99999", nil, nil, nil)
	res.AssertStatus(http.StatusNotFound)
	assertScimContentType(t, res)
	res.AssertJSONPath("schemas.0", identity.ScimErrorSchema)
	res.AssertJSONPath("status", "404")
	res.AssertJSONPath("detail", "User 99999 not found.")
}

// TestScimNoTokenIsA401InTheScimFormatWithAChallenge ports
// testNoTokenIsA401InTheScimFormatWithAChallenge: a request without a token
// and a request with a token that is not a token answer the 401 in the SCIM
// error format with the Bearer challenge.
func TestScimNoTokenIsA401InTheScimFormatWithAChallenge(t *testing.T) {
	h, _ := scimAuthTenant(t)
	h.SCIM.ScimProvider(t)

	res := h.SCIM.Scim(http.MethodGet, "/Users", nil, nil, nil)
	res.AssertStatus(http.StatusUnauthorized)
	if challenge := res.Header.Get("WWW-Authenticate"); challenge != `Bearer realm="scim"` {
		t.Errorf("the WWW-Authenticate header = %q, want the Bearer challenge", challenge)
	}
	res.AssertJSONPath("status", "401")

	garbage := "ulams_pat_not-a-token"
	notAToken := h.SCIM.Scim(http.MethodGet, "/Users", nil, nil, &garbage)
	notAToken.AssertStatus(http.StatusUnauthorized)
}

// TestScimOnlyATokenOfKindScimWorksOnScimRoutes ports
// testOnlyATokenOfKindScimWorksOnScimRoutes: a personal access token of another
// kind and a login token are refused with the 403 in the SCIM error format on
// the SCIM routes.
func TestScimOnlyATokenOfKindScimWorksOnScimRoutes(t *testing.T) {
	h, a := scimAuthTenant(t)
	provider := h.SCIM.ScimProvider(t)
	h.SCIM.ScimToken(provider, "")

	admin, adminToken := h.Admin(t, "Alice", "alice@a.test")
	cliToken := issueKindToken(t, h.Client, a, &admin, auth.ApiTokenKindCli)

	// A personal access token of another kind.
	refused := h.SCIM.Scim(http.MethodGet, "/Users", nil, nil, &cliToken)
	assertScimError(t, refused, http.StatusForbidden, "This token cannot be used for SCIM. Create a SCIM token for the identity provider.")

	// A login token: no api_token_meta row, so no token context at all.
	refused = h.SCIM.Scim(http.MethodGet, "/ServiceProviderConfig", nil, nil, &adminToken)
	assertScimError(t, refused, http.StatusForbidden, "This token cannot be used for SCIM. Create a SCIM token for the identity provider.")

	refused = h.SCIM.Scim(http.MethodGet, "/Users", nil, nil, &cliToken)
	refused.AssertJSONPath("status", "403")

	if count := scimExternalIdCount(t, h.Client, a); count != 0 {
		t.Errorf("the external id count = %d, want 0", count)
	}
}

// TestScimAScimTokenWorksNowhereElse ports testAScimTokenWorksNowhereElse: a
// SCIM token is for the identity provider's provisioning client and nothing
// else, so it never reaches the public, admin or learner API.
func TestScimAScimTokenWorksNowhereElse(t *testing.T) {
	h, _ := scimAuthTenant(t)
	provider := h.SCIM.ScimProvider(t)
	secret := h.SCIM.ScimToken(provider, "")

	routes := []struct {
		method string
		uri    string
	}{
		{http.MethodGet, "/api/profile/me"},
		{http.MethodGet, "/api/admin/identity/providers"},
		{http.MethodGet, "/api/identity/providers"},
		{http.MethodPost, "/api/auth/logout"},
		{http.MethodGet, "/api/admin/users"},
	}

	for _, route := range routes {
		res := h.Client.Do(apiRequest(route.method, route.uri, tenancytest.HostA, secret, nil))
		if res.Status != http.StatusForbidden {
			t.Errorf("%s %s = %d, want 403", route.method, route.uri, res.Status)
			continue
		}
		if got := res.JSON[map[string]any]()["error"]; got != "scope_forbidden" {
			t.Errorf("%s %s error = %v, want scope_forbidden", route.method, route.uri, got)
		}
	}
}

// TestScimATokenSignedByAnotherTenantsKeysIsNotAToken ports
// testATokenSignedByAnotherTenantsKeysIsNotAToken: a token signed with a key
// this tenant does not know is not a token here; the signature does not verify.
func TestScimATokenSignedByAnotherTenantsKeysIsNotAToken(t *testing.T) {
	client := tests.New(t, identitytest.ClientOptions()...)
	a, b := tenancytest.TwoTenants(t, client)
	h := identitytest.New(t, client, a)
	provider := h.SCIM.ScimProvider(t)
	h.SCIM.ScimToken(provider, "")

	// A token signed with tenant b's key: tenant a does not know it.
	setupScimTenant(t, client, &b)
	bUser := createTenantUser(t, client, b, "Bob", "bob@b.test")
	foreignToken := issueTokenFor(t, client, b, bUser)

	prefixed := "ulams_pat_" + foreignToken
	res := h.SCIM.Scim(http.MethodGet, "/Users", nil, nil, &prefixed)
	res.AssertStatus(http.StatusUnauthorized)

	res = h.SCIM.Scim(http.MethodGet, "/Users", nil, nil, &foreignToken)
	res.AssertStatus(http.StatusUnauthorized)
}

// TestScimARevokedTokenAndADeletedProviderStopWorking ports
// testARevokedTokenAndADeletedProviderStopWorking: deleting the provider
// revokes its tokens and the token stops working; the deletion is audited with
// the number of revoked tokens.
func TestScimARevokedTokenAndADeletedProviderStopWorking(t *testing.T) {
	h, a := scimAuthTenant(t)
	provider := h.SCIM.ScimProvider(t)
	secret := h.SCIM.ScimToken(provider, "")

	h.SCIM.Scim(http.MethodGet, "/Users", nil, nil, &secret).AssertOK()

	// Delete the provider through the admin endpoint.
	admin, adminToken := h.Admin(t, "Alice", "alice@a.test")
	_ = admin
	deleted := h.Client.Do(apiRequest(http.MethodDelete, adminProviderBase+"/"+provider.ID.String(), tenancytest.HostA, adminToken, nil))
	deleted.AssertOK()

	res := h.SCIM.Scim(http.MethodGet, "/Users", nil, nil, &secret)
	res.AssertStatus(http.StatusUnauthorized)

	// The deletion is audited and carries the number of revoked tokens.
	var audit identity.IdentityAudit
	if err := tenancy.Run(h.Client.Context(), a, func(ctx context.Context) error {
		found, err := model.Query[identity.IdentityAudit]().WhereEq("action", "provider.deleted").First(ctx)
		if err != nil {
			return err
		}
		audit = found
		return nil
	}); err != nil {
		t.Fatalf("reading the audit row: %v", err)
	}
	if audit.Data == nil {
		t.Fatal("the provider.deleted audit row carries no data")
	}
	if revoked, _ := audit.Data.V["scim_tokens_revoked"].(float64); revoked != 1 {
		t.Errorf("the audit's scim_tokens_revoked = %v, want 1", audit.Data.V["scim_tokens_revoked"])
	}
}

// TestScimTheRateLimitIsPerTokenAndAnswersInTheScimFormat ports
// testTheRateLimitIsPerTokenAndAnswersInTheScimFormat: the rate limit is per
// token; a throttled request answers the 429 in the SCIM format with the
// Retry-After header, and another token is not throttled.
func TestScimTheRateLimitIsPerTokenAndAnswersInTheScimFormat(t *testing.T) {
	t.Setenv("IDENTITY_SCIM_RATE", "3")

	client := tests.New(t, identitytest.ClientOptions()...)
	a, _ := tenancytest.TwoTenants(t, client)
	h := identitytest.New(t, client, a)
	client.Freeze()

	provider := h.SCIM.ScimProvider(t)
	first := h.SCIM.ScimToken(provider, "one")
	second := h.SCIM.ScimToken(provider, "two")

	for range 3 {
		h.SCIM.Scim(http.MethodGet, "/ServiceProviderConfig", nil, nil, &first).AssertOK()
	}

	limited := h.SCIM.Scim(http.MethodGet, "/ServiceProviderConfig", nil, nil, &first)
	limited.AssertStatus(http.StatusTooManyRequests)
	limited.AssertJSONPath("status", "429")
	limited.AssertHeaderPresent("Retry-After")

	// The second token has its own bucket and is not throttled.
	h.SCIM.Scim(http.MethodGet, "/ServiceProviderConfig", nil, nil, &second).AssertOK()
}

// TestScimAnAdministratorCreatesAScimTokenShownOnceAndBoundToTheProvider ports
// testAnAdministratorCreatesAScimTokenShownOnceAndBoundToTheProvider: the
// administrator creates a SCIM token (the secret is shown once), the token
// works on the SCIM routes, the list carries it without the secret, and the
// creation is audited.
func TestScimAnAdministratorCreatesAScimTokenShownOnceAndBoundToTheProvider(t *testing.T) {
	h, a := scimAuthTenant(t)
	provider := h.SCIM.ScimProvider(t)
	admin, adminToken := h.Admin(t, "Alice", "alice@a.test")

	base := scimTokenBase(provider.ID.String())
	created := h.Client.Do(apiRequest(http.MethodPost, base, tenancytest.HostA, adminToken, map[string]any{
		"name":            "Entra ID",
		"expires_in_days": 200,
	}))
	created.AssertCreated()

	createdData := created.JSON[scimEnvelope]().Data
	secret, _ := createdData["token"].(string)
	if !strings.HasPrefix(secret, "ulams_pat_") {
		t.Errorf("the created token's secret = %q, want the ulams_pat_ prefix", secret)
	}
	if createdData["kind"] != "scim" {
		t.Errorf("the created token's kind = %v, want scim", createdData["kind"])
	}
	scopes, _ := createdData["scopes"].([]any)
	if len(scopes) != 1 || scopes[0] != "scim:write" {
		t.Errorf("the created token's scopes = %v, want [scim:write]", createdData["scopes"])
	}

	// The secret works on the SCIM routes.
	h.SCIM.Scim(http.MethodGet, "/Users", nil, nil, &secret).AssertOK()

	// The list carries the token without the secret.
	list := h.Client.Do(apiRequest(http.MethodGet, base, tenancytest.HostA, adminToken, nil))
	list.AssertOK()
	listData := list.JSON[scimListEnvelope]().Data
	if len(listData) != 1 {
		t.Fatalf("the list carries %d tokens, want 1", len(listData))
	}
	if _, hasSecret := listData[0]["token"]; hasSecret {
		t.Errorf("the listed token carries a secret: %v", listData[0]["token"])
	}

	// The provider show carries the active token count.
	show := h.Client.Do(apiRequest(http.MethodGet, adminProviderBase+"/"+provider.ID.String(), tenancytest.HostA, adminToken, nil))
	show.AssertOK()
	showData := show.JSON[adminProviderData]().Data
	scimSection, _ := showData["scim"].(map[string]any)
	if scimSection == nil || scimSection["active_tokens"] != float64(1) {
		t.Errorf("the provider's scim.active_tokens = %v, want 1", showData["scim"])
	}

	// The creation is audited.
	var audit identity.IdentityAudit
	if err := tenancy.Run(h.Client.Context(), a, func(ctx context.Context) error {
		found, err := model.Query[identity.IdentityAudit]().WhereEq("action", "scim.token_created").First(ctx)
		if err != nil {
			return err
		}
		audit = found
		return nil
	}); err != nil {
		t.Fatalf("reading the audit row: %v", err)
	}
	if audit.ActorID == nil || *audit.ActorID != admin.ID {
		t.Errorf("the audit actor = %v, want the admin %d", audit.ActorID, admin.ID)
	}
}

// TestScimTheServiceUserCannotSignInAndOwnsOnlyTheToken ports
// testTheServiceUserCannotSignInAndOwnsOnlyTheToken: the service user has the
// scim+<slug>@identity.invalid address, no password, is inactive, is unverified
// and holds no role, and it cannot sign in.
func TestScimTheServiceUserCannotSignInAndOwnsOnlyTheToken(t *testing.T) {
	h, a := scimAuthTenant(t)
	provider := h.SCIM.ScimProvider(t)
	h.SCIM.ScimToken(provider, "")

	if provider.ScimUserID == nil {
		t.Fatal("the provider carries no service user")
	}

	var service *auth.User
	if err := tenancy.Run(h.Client.Context(), a, func(ctx context.Context) error {
		found, err := identity.FindUser(ctx, *provider.ScimUserID)
		service = found
		return err
	}); err != nil {
		t.Fatalf("reading the service user: %v", err)
	}
	if service == nil {
		t.Fatal("the service user is not found")
	}

	if service.Email == nil || *service.Email != "scim+acme@identity.invalid" {
		t.Errorf("the service user's email = %v, want scim+acme@identity.invalid", service.Email)
	}
	if service.Password != "" {
		t.Errorf("the service user's password = %q, want empty", service.Password)
	}
	if service.IsActive {
		t.Error("the service user is active, want inactive")
	}
	if service.EmailVerifiedAt != nil {
		t.Errorf("the service user's email_verified_at = %v, want null", service.EmailVerifiedAt)
	}

	// The service user holds no role.
	for _, role := range []string{"admin", "tutor", "student"} {
		var has bool
		if err := tenancy.Run(h.Client.Context(), a, func(ctx context.Context) error {
			found, err := identity.FindUser(ctx, *provider.ScimUserID)
			if err != nil {
				return err
			}
			has, err = permissions.HasRole(ctx, &found.User, role)
			return err
		}); err != nil {
			t.Fatalf("reading the service user's roles: %v", err)
		}
		if has {
			t.Errorf("the service user holds the %s role, want none", role)
		}
	}

	// The service user cannot sign in.
	login := h.Client.Do(apiRequest(http.MethodPost, "/api/auth/login", tenancytest.HostA, "", map[string]any{
		"email":    "scim+acme@identity.invalid",
		"password": "",
	}))
	login.AssertStatus(http.StatusUnprocessableEntity)
	body := login.JSON[map[string]any]()
	if body["token"] != nil {
		t.Errorf("the login response carries a token: %v", body["token"])
	}
}

// TestScimAtMostTwoActiveTokensSoASecretCanBeRotated ports
// testAtMostTwoActiveTokensSoASecretCanBeRotated: at most two SCIM tokens are
// active; a third is refused, revoking one makes room, and the audit trail
// records the create/revoke/create sequence.
func TestScimAtMostTwoActiveTokensSoASecretCanBeRotated(t *testing.T) {
	h, a := scimAuthTenant(t)
	provider := h.SCIM.ScimProvider(t)
	_, adminToken := h.Admin(t, "Alice", "alice@a.test")

	base := scimTokenBase(provider.ID.String())
	first := h.Client.Do(apiRequest(http.MethodPost, base, tenancytest.HostA, adminToken, map[string]any{"name": "a"}))
	first.AssertCreated()
	second := h.Client.Do(apiRequest(http.MethodPost, base, tenancytest.HostA, adminToken, map[string]any{"name": "b"}))
	second.AssertCreated()

	third := h.Client.Do(apiRequest(http.MethodPost, base, tenancytest.HostA, adminToken, map[string]any{"name": "c"}))
	third.AssertStatus(http.StatusUnprocessableEntity)

	firstData := first.JSON[scimEnvelope]().Data
	firstID := firstData["id"]
	firstSecret, _ := firstData["token"].(string)
	secondSecret := second.JSON[scimEnvelope]().Data["token"].(string)

	revoked := h.Client.Do(apiRequest(http.MethodDelete, base+"/"+fmt.Sprint(firstID), tenancytest.HostA, adminToken, nil))
	revoked.AssertOK()

	h.SCIM.Scim(http.MethodGet, "/Users", nil, nil, &firstSecret).AssertStatus(http.StatusUnauthorized)
	h.SCIM.Scim(http.MethodGet, "/Users", nil, nil, &secondSecret).AssertOK()

	rotated := h.Client.Do(apiRequest(http.MethodPost, base, tenancytest.HostA, adminToken, map[string]any{"name": "c"}))
	rotated.AssertCreated()

	// The audit trail records the create/revoke/create sequence.
	var actions []string
	if err := tenancy.Run(h.Client.Context(), a, func(ctx context.Context) error {
		rows, err := model.Query[identity.IdentityAudit]().WhereIn("action", []string{"scim.token_created", "scim.token_revoked"}).OrderBy("id").Get(ctx)
		if err != nil {
			return err
		}
		for _, row := range rows {
			actions = append(actions, row.Action)
		}
		return nil
	}); err != nil {
		t.Fatalf("reading the audit rows: %v", err)
	}

	want := []string{"scim.token_created", "scim.token_created", "scim.token_revoked", "scim.token_created"}
	if len(actions) != len(want) {
		t.Fatalf("the audit actions = %v, want %v", actions, want)
	}
	for i := range want {
		if actions[i] != want[i] {
			t.Errorf("the audit action %d = %q, want %q", i, actions[i], want[i])
		}
	}
}

// TestScimATokenLivesAtMost365Days ports testATokenLivesAtMost365Days: the
// expires_in_days input is capped at 365 days; a value outside 1..365 and a
// missing name answer the 422 the PHP validation does.
func TestScimATokenLivesAtMost365Days(t *testing.T) {
	h, _ := scimAuthTenant(t)
	provider := h.SCIM.ScimProvider(t)
	_, adminToken := h.Admin(t, "Alice", "alice@a.test")

	base := scimTokenBase(provider.ID.String())

	tooLong := h.Client.Do(apiRequest(http.MethodPost, base, tenancytest.HostA, adminToken, map[string]any{
		"name": "x", "expires_in_days": 366,
	}))
	tooLong.AssertStatus(http.StatusUnprocessableEntity)

	tooShort := h.Client.Do(apiRequest(http.MethodPost, base, tenancytest.HostA, adminToken, map[string]any{
		"name": "x", "expires_in_days": 0,
	}))
	tooShort.AssertStatus(http.StatusUnprocessableEntity)

	noName := h.Client.Do(apiRequest(http.MethodPost, base, tenancytest.HostA, adminToken, map[string]any{}))
	noName.AssertStatus(http.StatusUnprocessableEntity)
}

// TestScimAScimTokenCannotBeMadeThroughTheGeneralTokenApi ports
// testAScimTokenCannotBeMadeThroughTheGeneralTokenApi: the general token API
// refuses the scim kind; a general token carrying the scim scope is not a SCIM
// token, so it is no use on the SCIM routes.
func TestScimAScimTokenCannotBeMadeThroughTheGeneralTokenApi(t *testing.T) {
	h, a := scimAuthTenant(t)
	_, adminToken := h.Admin(t, "Alice", "alice@a.test")

	// The scim kind is refused by the general token API.
	refused := h.Client.Do(apiRequest(http.MethodPost, "/api/auth/tokens", tenancytest.HostA, adminToken, map[string]any{
		"name":   "x",
		"scopes": []string{"scim:write"},
		"kind":   "scim",
	}))
	refused.AssertStatus(http.StatusUnprocessableEntity)

	// A general token with the scope is not a SCIM token.
	issued := h.Client.Do(apiRequest(http.MethodPost, "/api/auth/tokens", tenancytest.HostA, adminToken, map[string]any{
		"name":   "x",
		"scopes": []string{"scim:write"},
	}))
	if issued.Status == http.StatusCreated {
		h.SCIM.ScimProvider(t)

		generalToken := issued.JSON[scimEnvelope]().Data["token"].(string)
		h.SCIM.Scim(http.MethodGet, "/Users", nil, nil, &generalToken).AssertStatus(http.StatusForbidden)
	}

	// No api_token_meta row carries the scim kind.
	var count int
	if err := tenancy.Run(h.Client.Context(), a, func(ctx context.Context) error {
		var err error
		count, err = model.Query[auth.ApiTokenMeta]().WhereEq("kind", auth.ApiTokenKindScim).Count(ctx)
		return err
	}); err != nil {
		t.Fatalf("counting the scim token meta rows: %v", err)
	}
	if count != 0 {
		t.Errorf("the scim token meta count = %d, want 0", count)
	}
}

// TestScimTheTokenEndpointsNeedThePermissionAndAnotherTenantsProviderIdIsUnknown
// ports testTheTokenEndpointsNeedThePermissionAndAnotherTenantsProviderIdIsUnknown:
// the token endpoints need the identity_scim_manage permission, an anonymous
// request is refused with the 401, another tenant's provider id is unknown, and
// the permission is separate from managing providers.
func TestScimTheTokenEndpointsNeedThePermissionAndAnotherTenantsProviderIdIsUnknown(t *testing.T) {
	h, a := scimAuthTenant(t)
	provider := h.SCIM.ScimProvider(t)
	_, adminToken := h.Admin(t, "Alice", "alice@a.test")

	base := scimTokenBase(provider.ID.String())
	created := h.Client.Do(apiRequest(http.MethodPost, base, tenancytest.HostA, adminToken, map[string]any{"name": "a"}))
	created.AssertCreated()
	tokenID := created.JSON[scimEnvelope]().Data["id"]

	// A student and a tutor without the permission are refused with the 403.
	student, studentToken := h.Student(t, "Stu", "stu@a.test")
	tutor, tutorToken := h.Tutor(t, "Tut", "tut@a.test")
	_ = student
	_ = tutor

	for _, token := range []string{studentToken, tutorToken} {
		h.Client.Do(apiRequest(http.MethodGet, base, tenancytest.HostA, token, nil)).AssertStatus(http.StatusForbidden)
		h.Client.Do(apiRequest(http.MethodPost, base, tenancytest.HostA, token, map[string]any{"name": "x"})).AssertStatus(http.StatusForbidden)
		h.Client.Do(apiRequest(http.MethodDelete, base+"/"+fmt.Sprint(tokenID), tenancytest.HostA, token, nil)).AssertStatus(http.StatusForbidden)
	}

	// An anonymous request is refused with the 401.
	h.Client.Do(apiRequest(http.MethodGet, base, tenancytest.HostA, "", nil)).AssertStatus(http.StatusUnauthorized)
	h.Client.Do(apiRequest(http.MethodPost, base, tenancytest.HostA, "", map[string]any{"name": "x"})).AssertStatus(http.StatusUnauthorized)
	h.Client.Do(apiRequest(http.MethodDelete, base+"/"+fmt.Sprint(tokenID), tenancytest.HostA, "", nil)).AssertStatus(http.StatusUnauthorized)

	// Another tenant's provider id is unknown.
	other := "2f1c9e1e-3b7a-4c8e-9d3f-5a6b7c8d9e0f"
	h.Client.Do(apiRequest(http.MethodGet, scimTokenBase(other), tenancytest.HostA, adminToken, nil)).AssertStatus(http.StatusNotFound)
	h.Client.Do(apiRequest(http.MethodPost, scimTokenBase(other), tenancytest.HostA, adminToken, map[string]any{"name": "x"})).AssertStatus(http.StatusNotFound)
	h.Client.Do(apiRequest(http.MethodDelete, base+"/not-a-token", tenancytest.HostA, adminToken, nil)).AssertStatus(http.StatusNotFound)
	h.Client.Do(apiRequest(http.MethodGet, scimTokenBase("nope"), tenancytest.HostA, adminToken, nil)).AssertStatus(http.StatusNotFound)

	// The identity_scim_manage permission is separate from managing providers:
	// a student holding identity_provider_manage is refused, a student holding
	// identity_scim_manage is allowed.
	manager, managerToken := h.Student(t, "Man", "man@a.test")
	givePermission(t, h, a, &manager, identity.PermissionProviderManage)
	h.Client.Do(apiRequest(http.MethodPost, base, tenancytest.HostA, managerToken, map[string]any{"name": "x"})).AssertStatus(http.StatusForbidden)

	scimManager, scimManagerToken := h.Student(t, "Scm", "scm@a.test")
	givePermission(t, h, a, &scimManager, identity.PermissionScimManage)
	h.Client.Do(apiRequest(http.MethodGet, base, tenancytest.HostA, scimManagerToken, nil)).AssertOK()
}

// givePermission grants permission to user in the tenant's database.
func givePermission(t *testing.T, h *identitytest.Harness, tenant tenancy.Tenant, user *models.User, permission string) {
	t.Helper()

	if err := tenancy.Run(h.Client.Context(), tenant, func(ctx context.Context) error {
		return permissions.GivePermission(ctx, user, permission)
	}); err != nil {
		t.Fatalf("granting the %s permission: %v", permission, err)
	}
}

// TestScimATokenOfOneProviderIsNotATokenOfAnother ports
// testATokenOfOneProviderIsNotATokenOfAnother: a token of one provider reaches
// only that provider's resources; another provider's token cannot read, delete
// or patch them.
func TestScimATokenOfOneProviderIsNotATokenOfAnother(t *testing.T) {
	h, _ := scimAuthTenant(t)
	providerA := h.SCIM.ScimProvider(t)
	providerB := h.ProviderWith(t, "other", func(p *identity.IdentityProvider) {
		p.Name = "Other"
	})

	tokenA := h.SCIM.ScimToken(providerA, "a")
	tokenB := h.SCIM.ScimToken(providerB, "b")

	created := h.SCIM.Scim(http.MethodPost, "/Users", h.SCIM.UserBody("", nil), nil, &tokenA)
	created.AssertStatus(http.StatusCreated)
	userID := created.JSON[map[string]any]()["id"]
	userPath := "/Users/" + fmt.Sprint(userID)

	h.SCIM.Scim(http.MethodGet, userPath, nil, nil, &tokenA).AssertOK()
	h.SCIM.Scim(http.MethodGet, userPath, nil, nil, &tokenB).AssertStatus(http.StatusNotFound)

	listB := h.SCIM.Scim(http.MethodGet, "/Users", nil, nil, &tokenB)
	listB.AssertOK()
	listB.AssertJSONPath("totalResults", 0)

	h.SCIM.Scim(http.MethodDelete, userPath, nil, nil, &tokenB).AssertStatus(http.StatusNotFound)
	h.SCIM.Scim(http.MethodPatch, userPath, h.SCIM.PatchBody([]any{
		map[string]any{"op": "replace", "path": "active", "value": false},
	}), nil, &tokenB).AssertStatus(http.StatusNotFound)
}