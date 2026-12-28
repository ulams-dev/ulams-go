package identity_test

import (
	"net/http"
	"strings"
	"testing"

	"app/identity"
	"app/tenancy/tenancytest"
	"app/tests"
)

// This file ports the SCIM token admin handler behaviour of the PHP
// ScimDiscoveryAndAuthTest (api/packages/identity/tests/Feature/
// ScimDiscoveryAndAuthTest.php): creating, listing and revoking a SCIM token,
// the at-most-two-active rotation limit and the 365-day lifetime cap, plus the
// permission denial and the two-tenant isolation proof. The full 1:1 port of
// ScimDiscoveryAndAuthTest happens in task 101427; this file covers these
// routes' main behaviour.

// scimTokenBase builds the SCIM token endpoint for a provider.
func scimTokenBase(providerID string) string {
	return adminProviderBase + "/" + providerID + "/scim-tokens"
}

// scimEnvelope decodes the compat envelope around a single map.
type scimEnvelope struct {
	Success bool           `json:"success"`
	Message string         `json:"message"`
	Data    map[string]any `json:"data"`
}

// scimListEnvelope decodes the compat envelope around a list of maps.
type scimListEnvelope struct {
	Success bool           `json:"success"`
	Message string         `json:"message"`
	Data    []map[string]any `json:"data"`
}

// TestScimTokenAdminCreateListRevoke walks the SCIM token endpoints over HTTP:
// an administrator holding identity_scim_manage creates a token (the secret is
// shown once), lists it (the secret is never listed), revokes it and sees the
// revoked flag flip.
func TestScimTokenAdminCreateListRevoke(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	token := setupAdminUser(t, client, a, "Alice", "alice@a.test", identity.PermissionScimManage)
	provider := createProvider(t, client, a, nil)

	base := scimTokenBase(provider.ID.String())

	// The create answers the 201 and the ApiTokenCreatedResource shape: the
	// token list item plus the secret, shown once.
	created := client.Do(apiRequest(http.MethodPost, base, tenancytest.HostA, token, map[string]any{
		"name": "scim-client",
	}))
	created.AssertCreated()
	created.AssertJSONPath("success", true)
	created.AssertJSONPath("message", "SCIM token created. Copy it now: it is shown only once.")

	createdData := created.JSON[scimEnvelope]().Data
	secret, _ := createdData["token"].(string)
	if !strings.HasPrefix(secret, "ulams_pat_") {
		t.Errorf("the created token's secret = %q, want the ulams_pat_ prefix", secret)
	}
	if createdData["kind"] != "scim" {
		t.Errorf("the created token's kind = %v, want scim", createdData["kind"])
	}
	if createdData["name"] != "scim-client" {
		t.Errorf("the created token's name = %v, want scim-client", createdData["name"])
	}
	if createdData["revoked"] != false {
		t.Errorf("the created token's revoked = %v, want false", createdData["revoked"])
	}
	tokenID, _ := createdData["id"].(string)
	if tokenID == "" {
		t.Fatal("the created token carries no id")
	}

	// The list carries the token without the secret.
	list := client.Do(apiRequest(http.MethodGet, base, tenancytest.HostA, token, nil))
	list.AssertOK()
	list.AssertJSONPath("message", "SCIM tokens")

	listData := list.JSON[scimListEnvelope]().Data
	if len(listData) != 1 {
		t.Fatalf("the list carries %d tokens, want 1", len(listData))
	}
	if _, hasSecret := listData[0]["token"]; hasSecret {
		t.Errorf("the listed token carries a secret: %v", listData[0]["token"])
	}
	if listData[0]["id"] != tokenID {
		t.Errorf("the listed token's id = %v, want %v", listData[0]["id"], tokenID)
	}
	if listData[0]["revoked"] != false {
		t.Errorf("the listed token's revoked = %v, want false", listData[0]["revoked"])
	}

	// The revoke answers the sendSuccess confirmation envelope: the message
	// without a data key.
	revoked := client.Do(apiRequest(http.MethodDelete, base+"/"+tokenID, tenancytest.HostA, token, nil))
	revoked.AssertOK()
	revoked.AssertJSONPath("success", true)
	revoked.AssertJSONPath("message", "SCIM token revoked.")

	// The revoked token is still listed, with the revoked flag flipped.
	afterList := client.Do(apiRequest(http.MethodGet, base, tenancytest.HostA, token, nil))
	afterList.AssertOK()
	afterData := afterList.JSON[scimListEnvelope]().Data
	if len(afterData) != 1 {
		t.Fatalf("the list after the revoke carries %d tokens, want 1", len(afterData))
	}
	if afterData[0]["revoked"] != true {
		t.Errorf("the revoked token's revoked = %v, want true", afterData[0]["revoked"])
	}
}

// TestScimTokenAdminMaxTwoActivePortsTheRotationLimit: at most two SCIM tokens
// are active at a time; a third is refused with the 422 the PHP
// InvalidArgumentException renders, and revoking one makes room for the
// rotation.
func TestScimTokenAdminMaxTwoActivePortsTheRotationLimit(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	token := setupAdminUser(t, client, a, "Alice", "alice@a.test", identity.PermissionScimManage)
	provider := createProvider(t, client, a, nil)

	base := scimTokenBase(provider.ID.String())

	first := client.Do(apiRequest(http.MethodPost, base, tenancytest.HostA, token, map[string]any{"name": "first"}))
	first.AssertCreated()
	second := client.Do(apiRequest(http.MethodPost, base, tenancytest.HostA, token, map[string]any{"name": "second"}))
	second.AssertCreated()

	// The third is refused: at most two are active.
	third := client.Do(apiRequest(http.MethodPost, base, tenancytest.HostA, token, map[string]any{"name": "third"}))
	third.AssertUnprocessable()
	third.AssertJSONPath("success", false)
	if msg := third.JSON[scimEnvelope]().Message; !strings.Contains(msg, "At most 2 SCIM tokens") {
		t.Errorf("the third issue's message = %q, want the rotation limit", msg)
	}

	// Revoke the first, then create again: the rotation works.
	firstID := first.JSON[scimEnvelope]().Data["id"].(string)
	revoked := client.Do(apiRequest(http.MethodDelete, base+"/"+firstID, tenancytest.HostA, token, nil))
	revoked.AssertOK()

	rotated := client.Do(apiRequest(http.MethodPost, base, tenancytest.HostA, token, map[string]any{"name": "third"}))
	rotated.AssertCreated()
}

// TestScimTokenAdminLifetimeCap: the expires_in_days input is capped at 365
// days; a value outside 1..365 answers the 422 the PHP validation does.
func TestScimTokenAdminLifetimeCap(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	token := setupAdminUser(t, client, a, "Alice", "alice@a.test", identity.PermissionScimManage)
	provider := createProvider(t, client, a, nil)

	base := scimTokenBase(provider.ID.String())

	// 366 days: above the cap.
	tooLong := client.Do(apiRequest(http.MethodPost, base, tenancytest.HostA, token, map[string]any{
		"name":            "long",
		"expires_in_days": 366,
	}))
	tooLong.AssertUnprocessable()
	tooLong.AssertJSONPath("errors.expires_in_days.0", "The expires in days field must not be greater than 365.")

	// 0 days: below the cap.
	tooShort := client.Do(apiRequest(http.MethodPost, base, tenancytest.HostA, token, map[string]any{
		"name":            "short",
		"expires_in_days": 0,
	}))
	tooShort.AssertUnprocessable()
	tooShort.AssertJSONPath("errors.expires_in_days.0", "The expires in days field must be at least 1.")

	// The name is required.
	noName := client.Do(apiRequest(http.MethodPost, base, tenancytest.HostA, token, map[string]any{}))
	noName.AssertUnprocessable()
	noName.AssertJSONPath("errors.name.0", "The name field is required.")
}

// TestScimTokenAdminPermissionDenial: a user without the identity_scim_manage
// permission is refused with the 403 the PHP AccessDeniedHttpException renders.
func TestScimTokenAdminPermissionDenial(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	token := setupAdminUser(t, client, a, "Alice", "alice@a.test", identity.PermissionProviderManage)
	provider := createProvider(t, client, a, nil)

	base := scimTokenBase(provider.ID.String())

	list := client.Do(apiRequest(http.MethodGet, base, tenancytest.HostA, token, nil))
	list.AssertStatus(http.StatusForbidden)
	list.AssertJSONPath("error", "This action is unauthorized.")

	store := client.Do(apiRequest(http.MethodPost, base, tenancytest.HostA, token, map[string]any{"name": "x"}))
	store.AssertStatus(http.StatusForbidden)
}

// TestScimTokenAdminTwoTenantIsolation proves a SCIM token created in tenant a
// is invisible to tenant b, and the audit rows the token's creation and
// revocation write are invisible to tenant b too.
func TestScimTokenAdminTwoTenantIsolation(t *testing.T) {
	client := tests.New(t)
	a, b := tenancytest.TwoTenants(t, client)
	tokenA := setupAdminUser(t, client, a, "Alice", "alice@a.test", identity.PermissionScimManage)
	tokenB := setupAdminUser(t, client, b, "Bea", "bea@b.test", identity.PermissionScimManage)

	providerA := createProvider(t, client, a, nil)
	providerB := createProvider(t, client, b, nil)

	// Create a token in tenant a.
	created := client.Do(apiRequest(http.MethodPost, scimTokenBase(providerA.ID.String()), tenancytest.HostA, tokenA, map[string]any{"name": "a-token"}))
	created.AssertCreated()
	tokenID := created.JSON[scimEnvelope]().Data["id"].(string)

	// Tenant b's token list for its own provider is empty.
	listB := client.Do(apiRequest(http.MethodGet, scimTokenBase(providerB.ID.String()), tenancytest.HostB, tokenB, nil))
	listB.AssertOK()
	if tokens := listB.JSON[scimListEnvelope]().Data; len(tokens) != 0 {
		t.Fatalf("tenant b's token list = %+v, want it empty", tokens)
	}

	// Tenant a's token is invisible to b: revoking it under b's provider
	// answers the 404.
	revokedB := client.Do(apiRequest(http.MethodDelete, scimTokenBase(providerB.ID.String())+"/"+tokenID, tenancytest.HostB, tokenB, nil))
	revokedB.AssertNotFound()

	// The audit rows of tenant a are invisible to tenant b.
	if count := auditRowCount(t, client, a); count == 0 {
		t.Error("tenant a carries no audit rows, want the token's creation row")
	}
	if count := auditRowCount(t, client, b); count != 0 {
		t.Errorf("tenant b carries %d audit rows, want 0", count)
	}
}

// TestScimTokenAdminUnknownProviderAnswers404: a provider that does not exist
// answers the 404 the PHP find() does, on every SCIM token endpoint.
func TestScimTokenAdminUnknownProviderAnswers404(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	token := setupAdminUser(t, client, a, "Alice", "alice@a.test", identity.PermissionScimManage)

	missing := "019b7d3e-0000-7000-8000-000000000000"
	base := scimTokenBase(missing)

	list := client.Do(apiRequest(http.MethodGet, base, tenancytest.HostA, token, nil))
	list.AssertNotFound()

	store := client.Do(apiRequest(http.MethodPost, base, tenancytest.HostA, token, map[string]any{"name": "x"}))
	store.AssertNotFound()

	// A non-uuid provider also answers the 404.
	notUuid := client.Do(apiRequest(http.MethodGet, scimTokenBase("not-a-uuid"), tenancytest.HostA, token, nil))
	notUuid.AssertNotFound()
}

// TestScimTokenAdminUnknownTokenAnswers404: revoking a token id that no
// provider token carries answers the 404 the PHP abort_if does.
func TestScimTokenAdminUnknownTokenAnswers404(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	token := setupAdminUser(t, client, a, "Alice", "alice@a.test", identity.PermissionScimManage)
	provider := createProvider(t, client, a, nil)

	// Create a token so the provider has a service user.
	created := client.Do(apiRequest(http.MethodPost, scimTokenBase(provider.ID.String()), tenancytest.HostA, token, map[string]any{"name": "x"}))
	created.AssertCreated()

	// A token id this provider does not carry answers the 404.
	missing := client.Do(apiRequest(http.MethodDelete, scimTokenBase(provider.ID.String())+"/does-not-exist", tenancytest.HostA, token, nil))
	missing.AssertNotFound()
}

// TestScimTokenAdminListsRevokedAndActiveTogether proves the list carries both
// the active and the revoked tokens, the PHP list($user, true).
func TestScimTokenAdminListsRevokedAndActiveTogether(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	token := setupAdminUser(t, client, a, "Alice", "alice@a.test", identity.PermissionScimManage)
	provider := createProvider(t, client, a, nil)

	base := scimTokenBase(provider.ID.String())

	first := client.Do(apiRequest(http.MethodPost, base, tenancytest.HostA, token, map[string]any{"name": "first"}))
	first.AssertCreated()
	second := client.Do(apiRequest(http.MethodPost, base, tenancytest.HostA, token, map[string]any{"name": "second"}))
	second.AssertCreated()

	firstID := first.JSON[scimEnvelope]().Data["id"].(string)
	revoked := client.Do(apiRequest(http.MethodDelete, base+"/"+firstID, tenancytest.HostA, token, nil))
	revoked.AssertOK()

	list := client.Do(apiRequest(http.MethodGet, base, tenancytest.HostA, token, nil))
	list.AssertOK()
	listData := list.JSON[scimListEnvelope]().Data
	if len(listData) != 2 {
		t.Fatalf("the list carries %d tokens, want 2 (active and revoked)", len(listData))
	}

	var activeCount, revokedCount int
	for _, item := range listData {
		if revoked, _ := item["revoked"].(bool); revoked {
			revokedCount++
		} else {
			activeCount++
		}
	}
	if activeCount != 1 || revokedCount != 1 {
		t.Errorf("the list carries %d active and %d revoked, want 1 and 1", activeCount, revokedCount)
	}
}

