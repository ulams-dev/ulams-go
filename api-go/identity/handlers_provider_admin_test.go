package identity_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/identity"
	"app/permissions"
	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
)

// This file ports the admin provider handler behaviour of the PHP
// ProviderAdminApiTest (api/packages/identity/tests/Feature/
// ProviderAdminApiTest.php): the provider list, creating an OIDC and a SAML
// provider, showing one, updating one, the secret write-only and encrypted at
// rest, the slug fixed after creation, the validation errors, the
// max-providers limit and the permission denial, plus the two-tenant
// isolation proof. The full 1:1 port of ProviderAdminApiTest happens in task
// 101429; this file covers these routes' main behaviour.
//
// The destroy, the metadata refresh and the SP key rotation handlers (task
// 101413) are covered at the end of this file, together with the refresh and
// rotation two-tenant isolation proof.

// adminProviderBase is the admin provider endpoint the PHP test's BASE
// constant carries.
const adminProviderBase = "/api/admin/identity/providers"

// adminTestSecret is the client secret the admin provider tests create with:
// long enough for the service to carry a hint, the last four characters.
const adminTestSecret = "fake-idp-client-secret-value-1234"

// adminProviderData decodes the compat.OK body around a provider resource.
type adminProviderData struct {
	Success bool           `json:"success"`
	Message string         `json:"message"`
	Data    map[string]any `json:"data"`
}

// adminProviderListData decodes the compat.OK body around the provider list.
type adminProviderListData struct {
	Success bool           `json:"success"`
	Message string         `json:"message"`
	Data    []map[string]any `json:"data"`
}

// setupAdminUser prepares tenant for an admin provider test: it stores a
// fresh Passport key pair on the tenant, creates the personal access client,
// drops the registry's cached entry, creates a user holding the named
// permissions and answers a bearer token issued for it.
func setupAdminUser(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, name, email string, perms ...string) string {
	t.Helper()

	setPassportKeys(t, client, &tenant)
	tenancy.RegistryFrom(client.Context()).Forget(tenant.APIHost)
	createPersonalAccessClient(t, client, tenant)

	user := createTenantUser(t, client, tenant, name, email)

	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		return permissions.GivePermission(ctx, user, perms...)
	}); err != nil {
		t.Fatalf("granting the permissions: %v", err)
	}

	return issueTokenFor(t, client, tenant, user)
}

// adminProviderPayload builds the create payload the PHP test's payload()
// carries: an enabled OIDC provider with a long client secret. The overrides
// replace the top-level keys they name.
func adminProviderPayload(overrides map[string]any) map[string]any {
	payload := map[string]any{
		"slug":          "acme-keycloak",
		"name":          "Acme staff",
		"enabled":       true,
		"email_domains": []string{"Example.com"},
		"trust_email":   false,
		"oidc": map[string]any{
			"issuer":    "https://idp.example.test",
			"client_id": "acme-client",
			"scopes":    []string{"email", "profile", "groups"},
		},
		"client_secret": adminTestSecret,
	}

	for key, value := range overrides {
		payload[key] = value
	}

	return payload
}

// adminProviderCount answers how many identity providers tenant carries.
func adminProviderCount(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant) int {
	t.Helper()

	count := 0
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		var err error
		count, err = model.Query[identity.IdentityProvider]().Count(ctx)
		return err
	}); err != nil {
		t.Fatalf("counting the providers: %v", err)
	}

	return count
}

// adminStoredSecret answers the decrypted client secret of the provider with
// the given id in tenant's database.
func adminStoredSecret(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, id uuid.UUID) *string {
	t.Helper()

	var provider identity.IdentityProvider
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		var err error
		provider, err = model.Find[identity.IdentityProvider](ctx, id)
		return err
	}); err != nil {
		t.Fatalf("reloading the provider: %v", err)
	}

	if provider.OIDCClientSecret == nil {
		return nil
	}

	return &provider.OIDCClientSecret.Value
}

// TestAdminProviderListPortsTheIndexAction ports the provider list half of
// the PHP test's setUp behaviour: the admin sees the tenant's providers
// ordered by name, each in the present() shape — the oidc or the saml section
// of its protocol, the scim section and the write-only secret markers — and
// the client secret never appears.
func TestAdminProviderListPortsTheIndexAction(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	token := setupAdminUser(t, client, a, "Alice", "alice@a.test", identity.PermissionProviderManage)

	createProvider(t, client, a, func(p *identity.IdentityProvider) {
		p.Name = "Zeta SSO"
	})
	createProvider(t, client, a, func(p *identity.IdentityProvider) {
		p.Name = "Alpha SAML"
		p.Protocol = identity.ProtocolSAML
	})

	res := client.Do(apiRequest(http.MethodGet, adminProviderBase, tenancytest.HostA, token, nil))
	res.AssertOK()

	list := res.JSON[adminProviderListData]()
	if !list.Success {
		t.Fatalf("the list answer = %+v, want success", list)
	}
	if len(list.Data) != 2 {
		t.Fatalf("the list carries %d providers, want 2: %+v", len(list.Data), list.Data)
	}

	// Ordered by name: Alpha SAML first, Zeta SSO second.
	if list.Data[0]["name"] != "Alpha SAML" || list.Data[0]["protocol"] != "saml" {
		t.Errorf("the first provider = %+v, want the saml one", list.Data[0])
	}
	if list.Data[1]["name"] != "Zeta SSO" || list.Data[1]["protocol"] != "oidc" {
		t.Errorf("the second provider = %+v, want the oidc one", list.Data[1])
	}

	// The oidc provider carries the oidc section and no saml section.
	oidc := list.Data[1]
	if oidc["oidc"] == nil {
		t.Error("the oidc provider carries no oidc section")
	}
	if oidc["saml"] != nil {
		t.Errorf("the oidc provider carries a saml section: %+v", oidc["saml"])
	}
	if oidc["client_secret_set"] != false {
		t.Errorf("the fixture provider reports client_secret_set = %v, want false", oidc["client_secret_set"])
	}
	if oidc["redirect_uri"] != "http://a.test/api/identity/oidc/"+oidc["slug"].(string)+"/callback" {
		t.Errorf("the redirect_uri = %v, want the oidc callback URL", oidc["redirect_uri"])
	}

	// The saml provider carries the saml section with the service provider
	// URLs and no oidc section.
	saml := list.Data[0]
	if saml["saml"] == nil {
		t.Fatal("the saml provider carries no saml section")
	}
	if saml["oidc"] != nil {
		t.Errorf("the saml provider carries an oidc section: %+v", saml["oidc"])
	}
	samlSection, ok := saml["saml"].(map[string]any)
	if !ok {
		t.Fatalf("the saml section = %+v, want an object", saml["saml"])
	}
	sp, ok := samlSection["sp"].(map[string]any)
	if !ok || sp["entity_id"] == nil || sp["entity_id"] == "" {
		t.Errorf("the saml section carries no sp entity id: %+v", samlSection["sp"])
	}

	// The scim section carries the tenant URL and the empty group mapping.
	scim, ok := oidc["scim"].(map[string]any)
	if !ok || scim["base_url"] != "http://a.test/api/scim/v2" {
		t.Errorf("the scim section = %+v, want the tenant scim URL", oidc["scim"])
	}
	if groupRoles, ok := scim["group_roles"].(map[string]any); !ok || len(groupRoles) != 0 {
		t.Errorf("the scim group_roles = %+v, want an empty object", scim["group_roles"])
	}
	if active, ok := scim["active_tokens"].(float64); !ok || active != 0 {
		t.Errorf("the scim active_tokens = %+v, want 0", scim["active_tokens"])
	}

	// The secret never appears in the list.
	if strings.Contains(res.Body, adminTestSecret) {
		t.Errorf("the list leaks the client secret: %s", res.Body)
	}
}

// TestAdminProviderStoreCreatesAnOidcProvider ports the PHP
// testAnAdminCreatesAProviderAndTheSecretIsWriteOnly: the admin creates an
// OIDC provider and the answer carries the present() shape — the secret is
// write-only, the response says whether one is set and carries its hint, and
// the redirect URI is the callback URL to register at the provider.
func TestAdminProviderStoreCreatesAnOidcProvider(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	token := setupAdminUser(t, client, a, "Alice", "alice@a.test", identity.PermissionProviderManage)

	res := client.Do(apiRequest(http.MethodPost, adminProviderBase, tenancytest.HostA, token, adminProviderPayload(nil)))
	res.AssertCreated()

	created := res.JSON[adminProviderData]()
	if !created.Success || created.Message != "Identity provider created." {
		t.Fatalf("the create answer = %+v, want the created envelope", created)
	}

	data := created.Data
	if data["slug"] != "acme-keycloak" || data["name"] != "Acme staff" || data["protocol"] != "oidc" {
		t.Errorf("the created provider = %+v, want the acme-keycloak oidc provider", data)
	}
	if data["enabled"] != true {
		t.Errorf("enabled = %v, want true", data["enabled"])
	}
	// The service lowercases the domains, the way the PHP test's payload
	// ['Example.com'] answers ['example.com'].
	if domains, ok := data["email_domains"].([]any); !ok || len(domains) != 1 || domains[0] != "example.com" {
		t.Errorf("email_domains = %+v, want [example.com]", data["email_domains"])
	}
	if data["client_secret_set"] != true {
		t.Error("client_secret_set = false, want true")
	}
	if data["client_secret_hint"] != "1234" {
		t.Errorf("client_secret_hint = %v, want the last four characters", data["client_secret_hint"])
	}
	if data["redirect_uri"] != "http://a.test/api/identity/oidc/acme-keycloak/callback" {
		t.Errorf("redirect_uri = %v, want the callback URL", data["redirect_uri"])
	}

	oidc, ok := data["oidc"].(map[string]any)
	if !ok {
		t.Fatalf("the oidc section = %+v, want an object", data["oidc"])
	}
	if oidc["issuer"] != "https://idp.example.test" || oidc["client_id"] != "acme-client" {
		t.Errorf("the oidc section = %+v, want the issuer and client id", oidc)
	}
	if scopes, ok := oidc["scopes"].([]any); !ok || len(scopes) != 3 || scopes[0] != "email" {
		t.Errorf("the oidc scopes = %+v, want the submitted ones", oidc["scopes"])
	}
	if oidc["token_auth"] != "client_secret_basic" {
		t.Errorf("token_auth = %v, want the default", oidc["token_auth"])
	}

	// The secret is write-only: it appears nowhere in the answer.
	if strings.Contains(res.Body, adminTestSecret) {
		t.Errorf("the create answer leaks the client secret: %s", res.Body)
	}
	if _, ok := data["client_secret"]; ok {
		t.Error("the answer carries a client_secret key")
	}

	// The secret is stored and decrypts back to the plain value.
	id, ok := data["id"].(string)
	if !ok {
		t.Fatalf("the created provider carries no id: %+v", data)
	}
	providerID, err := uuid.Parse(id)
	if err != nil {
		t.Fatalf("parsing the provider id: %v", err)
	}
	if secret := adminStoredSecret(t, client, a, providerID); secret == nil || *secret != adminTestSecret {
		t.Errorf("the stored secret = %v, want the plain value", secret)
	}
}

// TestAdminProviderSecretIsEncryptedAtRest ports the PHP
// testTheSecretIsEncryptedAtRestAndNeverComesBackFromAnyEndpoint: the raw
// column carries ciphertext rather than the plain secret, the model decrypts
// it back, and no endpoint returns the secret.
func TestAdminProviderSecretIsEncryptedAtRest(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	token := setupAdminUser(t, client, a, "Alice", "alice@a.test", identity.PermissionProviderManage)

	created := client.Do(apiRequest(http.MethodPost, adminProviderBase, tenancytest.HostA, token, adminProviderPayload(nil)))
	created.AssertCreated()

	id, ok := created.JSON[adminProviderData]().Data["id"].(string)
	if !ok {
		t.Fatal("the created provider carries no id")
	}
	providerID, err := uuid.Parse(id)
	if err != nil {
		t.Fatalf("parsing the provider id: %v", err)
	}

	// The raw column carries ciphertext, not the plain secret.
	type rawSecret struct {
		Secret string `db:"oidc_client_secret"`
	}
	var rows []rawSecret
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		rows, err = db.Select[rawSecret](ctx,
			"select oidc_client_secret from identity_providers where id = ?", providerID)
		return err
	}); err != nil {
		t.Fatalf("reading the raw provider row: %v", err)
	}
	if len(rows) != 1 || rows[0].Secret == "" {
		t.Fatalf("the raw provider row = %+v, want one secret", rows)
	}
	if strings.Contains(rows[0].Secret, adminTestSecret) {
		t.Error("the oidc_client_secret column holds the plain value, want ciphertext")
	}

	// The model decrypts it back to the plain secret.
	if secret := adminStoredSecret(t, client, a, providerID); secret == nil || *secret != adminTestSecret {
		t.Errorf("the decrypted secret = %v, want the plain value", secret)
	}

	// The show endpoint never returns it.
	show := client.Do(apiRequest(http.MethodGet, adminProviderBase+"/"+id, tenancytest.HostA, token, nil))
	show.AssertOK()
	if strings.Contains(show.Body, adminTestSecret) {
		t.Errorf("the show answer leaks the client secret: %s", show.Body)
	}
}

// TestAdminProviderStoreCreatesASamlProvider ports the SAML half of the
// create behaviour: the admin creates a SAML provider with the settings and
// the attribute map by hand, the answer carries the saml section with the
// generated service provider URLs and no oidc section.
func TestAdminProviderStoreCreatesASamlProvider(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	token := setupAdminUser(t, client, a, "Alice", "alice@a.test", identity.PermissionProviderManage)

	res := client.Do(apiRequest(http.MethodPost, adminProviderBase, tenancytest.HostA, token, map[string]any{
		"slug":     "acme-saml",
		"name":     "Acme SAML",
		"protocol": "saml",
		"enabled":  false,
		"saml": map[string]any{
			"entity_id": "https://idp.example.test/entity",
			"sso_url":   "https://idp.example.test/sso",
			"slo_url":   "https://idp.example.test/slo",
			"attribute_map": map[string]any{
				"email":   "email",
				"subject": "nameid",
			},
		},
	}))
	res.AssertCreated()

	created := res.JSON[adminProviderData]()
	data := created.Data
	if data["protocol"] != "saml" || data["slug"] != "acme-saml" {
		t.Fatalf("the created provider = %+v, want the acme-saml saml provider", data)
	}
	if data["oidc"] != nil {
		t.Errorf("the saml provider carries an oidc section: %+v", data["oidc"])
	}
	if data["redirect_uri"] != nil {
		t.Errorf("the saml provider carries a redirect_uri: %v", data["redirect_uri"])
	}
	if data["client_secret_set"] != false {
		t.Error("the saml provider reports client_secret_set = true, want false")
	}

	saml, ok := data["saml"].(map[string]any)
	if !ok {
		t.Fatalf("the saml section = %+v, want an object", data["saml"])
	}
	if saml["entity_id"] != "https://idp.example.test/entity" ||
		saml["sso_url"] != "https://idp.example.test/sso" ||
		saml["slo_url"] != "https://idp.example.test/slo" {
		t.Errorf("the saml section = %+v, want the submitted URLs", saml)
	}
	attributeMap, ok := saml["attribute_map"].(map[string]any)
	if !ok || attributeMap["email"] != "email" || attributeMap["subject"] != "nameid" {
		t.Errorf("the attribute map = %+v, want the submitted one", saml["attribute_map"])
	}

	// The service generated a key pair: the sp section carries the entity id
	// and the certificate fingerprint.
	sp, ok := saml["sp"].(map[string]any)
	if !ok {
		t.Fatalf("the sp section = %+v, want an object", saml["sp"])
	}
	if sp["entity_id"] == nil || sp["entity_id"] == "" {
		t.Errorf("the sp entity id = %v, want the generated one", sp["entity_id"])
	}
	if sp["certificate_fingerprint"] == nil || sp["certificate_fingerprint"] == "" {
		t.Errorf("the sp certificate fingerprint = %v, want the generated one", sp["certificate_fingerprint"])
	}
}

// TestAdminProviderShowPortsTheShowAction ports the show half of the PHP
// test: the admin sees one provider in the present() shape, and an unknown id
// answers the 404 the PHP find() does.
func TestAdminProviderShowPortsTheShowAction(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	token := setupAdminUser(t, client, a, "Alice", "alice@a.test", identity.PermissionProviderManage)

	provider := createProvider(t, client, a, nil)

	res := client.Do(apiRequest(http.MethodGet, adminProviderBase+"/"+provider.ID.String(), tenancytest.HostA, token, nil))
	res.AssertOK()

	shown := res.JSON[adminProviderData]()
	if shown.Data["id"] != provider.ID.String() || shown.Data["slug"] != provider.Slug || shown.Data["name"] != "Acme SSO" {
		t.Errorf("the shown provider = %+v, want the fixture provider", shown.Data)
	}

	missing := client.Do(apiRequest(http.MethodGet, adminProviderBase+"/"+uuid.NewString(), tenancytest.HostA, token, nil))
	missing.AssertNotFound()
}

// TestAdminProviderUpdatePortsTheUpdateActions ports the PHP
// testUpdateKeepsTheSecretWhenNoneIsSentAndReplacesItWhenOneIs,
// testTheSlugIsFixedAfterCreation and testAnOidcSettingChangeKeepsTheOther
// Settings: the update changes what the input carries and leaves the rest —
// the secret stays when none is sent, a new secret replaces the old one and
// the hint follows, and the slug is fixed after creation.
func TestAdminProviderUpdatePortsTheUpdateActions(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	token := setupAdminUser(t, client, a, "Alice", "alice@a.test", identity.PermissionProviderManage)

	created := client.Do(apiRequest(http.MethodPost, adminProviderBase, tenancytest.HostA, token, adminProviderPayload(nil)))
	created.AssertCreated()

	id, ok := created.JSON[adminProviderData]().Data["id"].(string)
	if !ok {
		t.Fatal("the created provider carries no id")
	}
	providerID, err := uuid.Parse(id)
	if err != nil {
		t.Fatalf("parsing the provider id: %v", err)
	}

	// A name change keeps the secret and the other settings.
	renamed := client.Do(apiRequest(http.MethodPut, adminProviderBase+"/"+id, tenancytest.HostA, token, map[string]any{
		"name": "Renamed",
	}))
	renamed.AssertOK()

	updated := renamed.JSON[adminProviderData]()
	if updated.Message != "Identity provider updated." {
		t.Errorf("the update message = %q, want the updated envelope", updated.Message)
	}
	if updated.Data["name"] != "Renamed" {
		t.Errorf("the updated name = %v, want Renamed", updated.Data["name"])
	}
	if updated.Data["client_secret_set"] != true || updated.Data["client_secret_hint"] != "1234" {
		t.Errorf("the secret markers after the rename = %v / %v, want them unchanged",
			updated.Data["client_secret_set"], updated.Data["client_secret_hint"])
	}
	oidc, ok := updated.Data["oidc"].(map[string]any)
	if !ok || oidc["client_id"] != "acme-client" || oidc["issuer"] != "https://idp.example.test" {
		t.Errorf("the oidc section after the rename = %+v, want it unchanged", updated.Data["oidc"])
	}
	if secret := adminStoredSecret(t, client, a, providerID); secret == nil || *secret != adminTestSecret {
		t.Errorf("the stored secret after the rename = %v, want it unchanged", secret)
	}

	// A new secret replaces the old one and the hint follows.
	rotated := client.Do(apiRequest(http.MethodPut, adminProviderBase+"/"+id, tenancytest.HostA, token, map[string]any{
		"client_secret": "a-brand-new-secret-value-0000",
	}))
	rotated.AssertOK()

	rotatedData := rotated.JSON[adminProviderData]().Data
	if rotatedData["client_secret_hint"] != "0000" {
		t.Errorf("the hint after the rotation = %v, want 0000", rotatedData["client_secret_hint"])
	}
	if secret := adminStoredSecret(t, client, a, providerID); secret == nil || *secret != "a-brand-new-secret-value-0000" {
		t.Errorf("the stored secret after the rotation = %v, want the new one", secret)
	}

	// The slug is fixed after creation: the update ignores the key.
	hijacked := client.Do(apiRequest(http.MethodPut, adminProviderBase+"/"+id, tenancytest.HostA, token, map[string]any{
		"slug": "hijacked",
		"name": "X",
	}))
	hijacked.AssertOK()
	hijacked.AssertJSONPath("data.slug", "acme-keycloak")
}

// TestAdminProviderValidationPortsTheValidationTest ports the PHP
// testValidation: every invalid input answers the 422 the validation throws,
// the errors keyed by field, and nothing is stored.
func TestAdminProviderValidationPortsTheValidationTest(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	token := setupAdminUser(t, client, a, "Alice", "alice@a.test", identity.PermissionProviderManage)

	cases := []struct {
		name      string
		overrides map[string]any
		errorKey  string
	}{
		{"slug regex", map[string]any{"slug": "Not Valid"}, "slug"},
		{"slug leading dash", map[string]any{"slug": "-leading"}, ""},
		{"name required", map[string]any{"name": ""}, "name"},
		{"issuer insecure", map[string]any{"oidc": map[string]any{"issuer": "http://idp.example.test", "client_id": "acme-client"}}, "oidc.issuer"},
		{"issuer credentials", map[string]any{"oidc": map[string]any{"issuer": "https://user:pw@idp.example.test", "client_id": "acme-client"}}, ""},
		{"issuer query", map[string]any{"oidc": map[string]any{"issuer": "https://idp.example.test/?x=1", "client_id": "acme-client"}}, ""},
		{"issuer scheme", map[string]any{"oidc": map[string]any{"issuer": "javascript:alert(1)", "client_id": "acme-client"}}, ""},
		{"client id empty", map[string]any{"oidc": map[string]any{"issuer": "https://idp.example.test", "client_id": ""}}, ""},
		{"scopes", map[string]any{"oidc": map[string]any{"issuer": "https://idp.example.test", "client_id": "acme-client", "scopes": []string{"bad scope"}}}, ""},
		{"token auth", map[string]any{"oidc": map[string]any{"issuer": "https://idp.example.test", "client_id": "acme-client", "token_auth": "private_key_jwt"}}, ""},
		{"email domains", map[string]any{"email_domains": []string{"not a domain"}}, ""},
		{"default role", map[string]any{"default_role": "admin"}, "default_role"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := client.Do(apiRequest(http.MethodPost, adminProviderBase, tenancytest.HostA, token, adminProviderPayload(tc.overrides)))
			res.AssertUnprocessable()
			if tc.errorKey != "" {
				// The errors object keys the nested fields by their dot path
				// ("oidc.issuer"), which the dot-path assertions cannot
				// address, so the body decodes by hand.
				var body struct {
					Errors map[string][]string `json:"errors"`
				}
				if err := json.Unmarshal([]byte(res.Body), &body); err != nil {
					t.Fatalf("decoding the validation body: %v", err)
				}
				if len(body.Errors[tc.errorKey]) == 0 {
					t.Errorf("the validation errors carry no %q: %s", tc.errorKey, res.Body)
				}
			}
		})
	}

	// A duplicate slug answers the unique error.
	first := client.Do(apiRequest(http.MethodPost, adminProviderBase, tenancytest.HostA, token, adminProviderPayload(nil)))
	first.AssertCreated()

	duplicate := client.Do(apiRequest(http.MethodPost, adminProviderBase, tenancytest.HostA, token, adminProviderPayload(nil)))
	duplicate.AssertUnprocessable()
	duplicate.AssertJSONPathWhere("errors.slug", func(messages []string) bool {
		return len(messages) > 0
	})

	if count := adminProviderCount(t, client, a); count != 1 {
		t.Errorf("the invalid payloads stored providers, want 1, got %d", count)
	}
}

// TestAdminProviderMaxProvidersPortsTheLimitTest ports the PHP
// testAnAcademyHasAMaximumNumberOfProviders: the academy carries a maximum
// number of providers and the next create answers the 422 on the slug.
func TestAdminProviderMaxProvidersPortsTheLimitTest(t *testing.T) {
	client := tests.New(t, laraveltest.Env(map[string]string{"IDENTITY_MAX_PROVIDERS": "2"}))
	a, _ := tenancytest.TwoTenants(t, client)
	token := setupAdminUser(t, client, a, "Alice", "alice@a.test", identity.PermissionProviderManage)

	for _, slug := range []string{"one", "two"} {
		res := client.Do(apiRequest(http.MethodPost, adminProviderBase, tenancytest.HostA, token,
			adminProviderPayload(map[string]any{"slug": slug})))
		res.AssertCreated()
	}

	third := client.Do(apiRequest(http.MethodPost, adminProviderBase, tenancytest.HostA, token,
		adminProviderPayload(map[string]any{"slug": "three"})))
	third.AssertUnprocessable()
	third.AssertJSONPathWhere("errors.slug", func(messages []string) bool {
		return len(messages) > 0 && strings.Contains(messages[0], "maximum number of identity providers")
	})
}

// TestAdminProviderPermissionDenialPortsTheAuthorizeManageCheck: a user
// without the identity_provider_manage permission is refused with the 403 the
// PHP AccessDeniedHttpException renders.
func TestAdminProviderPermissionDenialPortsTheAuthorizeManageCheck(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	token := setupAdminUser(t, client, a, "Alice", "alice@a.test")

	list := client.Do(apiRequest(http.MethodGet, adminProviderBase, tenancytest.HostA, token, nil))
	list.AssertStatus(http.StatusForbidden)
	list.AssertJSONPath("error", "This action is unauthorized.")

	store := client.Do(apiRequest(http.MethodPost, adminProviderBase, tenancytest.HostA, token, adminProviderPayload(nil)))
	store.AssertStatus(http.StatusForbidden)
	store.AssertJSONPath("error", "This action is unauthorized.")

	if count := adminProviderCount(t, client, a); count != 0 {
		t.Errorf("the denied request stored a provider, want 0, got %d", count)
	}
}

// TestAdminProviderTwoTenantIsolation proves a provider created in tenant a
// is invisible to tenant b, and tenant b's admin token does not work on
// tenant a.
func TestAdminProviderTwoTenantIsolation(t *testing.T) {
	client := tests.New(t)
	a, b := tenancytest.TwoTenants(t, client)
	tokenA := setupAdminUser(t, client, a, "Alice", "alice@a.test", identity.PermissionProviderManage)
	tokenB := setupAdminUser(t, client, b, "Bea", "bea@b.test", identity.PermissionProviderManage)

	created := client.Do(apiRequest(http.MethodPost, adminProviderBase, tenancytest.HostA, tokenA, adminProviderPayload(nil)))
	created.AssertCreated()

	id, ok := created.JSON[adminProviderData]().Data["id"].(string)
	if !ok {
		t.Fatal("the created provider carries no id")
	}

	// The provider list of b is empty.
	listB := client.Do(apiRequest(http.MethodGet, adminProviderBase, tenancytest.HostB, tokenB, nil))
	listB.AssertOK()
	if providers := listB.JSON[adminProviderListData]().Data; len(providers) != 0 {
		t.Fatalf("the provider list of b = %+v, want it empty", providers)
	}

	// A's provider is invisible to b: the show answers the 404.
	showB := client.Do(apiRequest(http.MethodGet, adminProviderBase+"/"+id, tenancytest.HostB, tokenB, nil))
	showB.AssertNotFound()

	// B's token does not work on a: the guard answers the 401.
	crossA := client.Do(apiRequest(http.MethodGet, adminProviderBase, tenancytest.HostA, tokenB, nil))
	crossA.AssertStatus(http.StatusUnauthorized)
}

// --- the destroy, the metadata refresh and the SP key rotation (task 101413) --

// adminRefreshData decodes the compat.OK body around the metadata refresh
// result: the {status, added, removed, reason} shape.
type adminRefreshData struct {
	Success bool   `json:"success"`
	Message string `json:"message"`
	Data    struct {
		Status  string   `json:"status"`
		Added   []string `json:"added"`
		Removed []string `json:"removed"`
		Reason  *string  `json:"reason"`
	} `json:"data"`
}

// adminRotateData decodes the compat.OK body around the SP key rotation
// result: the {fingerprint, step} shape.
type adminRotateData struct {
	Success bool   `json:"success"`
	Message string `json:"message"`
	Data    struct {
		Fingerprint string `json:"fingerprint"`
		Step        string `json:"step"`
	} `json:"data"`
}

// adminRefreshSeq numbers the SAML providers the refresh tests create so the
// unique slug constraint holds when one tenant carries several.
var adminRefreshSeq atomic.Int64

// adminRefreshProvider creates a SAML provider in tenant that trusts the
// given certificates and points at the given metadata URL, and answers it.
func adminRefreshProvider(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, metadataURL string, certPEMs []string) *identity.IdentityProvider {
	t.Helper()

	certs := make([]map[string]any, 0, len(certPEMs))
	for _, pem := range certPEMs {
		body := identity.SamlCertBody(pem)
		certs = append(certs, map[string]any{"pem": body, "fingerprint": identity.SamlFingerprint(body)})
	}

	var provider *identity.IdentityProvider
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		provider = &identity.IdentityProvider{
			Slug:         fmt.Sprintf("acme-saml-%d", adminRefreshSeq.Add(1)),
			Name:         "Acme SAML",
			Protocol:     identity.ProtocolSAML,
			SAML:         &db.JSON[map[string]any]{V: map[string]any{"entity_id": fakeIdpEntityID, "sso_url": fakeIdpSSOURL, "metadata_url": metadataURL}},
			SAMLIDPCerts: &db.JSON[[]map[string]any]{V: certs},
		}

		return model.Create(ctx, provider)
	}); err != nil {
		t.Fatalf("creating the saml provider: %v", err)
	}

	return provider
}

// adminCertFingerprints answers the fingerprints of a provider's stored IdP
// certificates.
func adminCertFingerprints(p identity.IdentityProvider) []string {
	if p.SAMLIDPCerts == nil {
		return nil
	}

	fingerprints := make([]string, 0, len(p.SAMLIDPCerts.V))
	for _, cert := range p.SAMLIDPCerts.V {
		if fingerprint, ok := cert["fingerprint"].(string); ok {
			fingerprints = append(fingerprints, fingerprint)
		}
	}

	return fingerprints
}

// adminReloadProvider re-reads the provider with the given primary key from
// tenant's database. The key is an any: the model's uuid package and the
// github.com/google/uuid one are distinct types.
func adminReloadProvider(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, id any) identity.IdentityProvider {
	t.Helper()

	var provider identity.IdentityProvider
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		var err error
		provider, err = model.Find[identity.IdentityProvider](ctx, id)
		return err
	}); err != nil {
		t.Fatalf("reloading the provider: %v", err)
	}

	return provider
}

// TestAdminProviderDestroyPortsTheDestroyAction ports the PHP destroy
// behaviour: the admin deletes a provider and gets the sendSuccess
// confirmation envelope — the message without a data key — the provider is
// gone, and a second delete answers the 404 the PHP find() does.
func TestAdminProviderDestroyPortsTheDestroyAction(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	token := setupAdminUser(t, client, a, "Alice", "alice@a.test", identity.PermissionProviderManage)

	provider := createProvider(t, client, a, nil)

	res := client.Do(apiRequest(http.MethodDelete, adminProviderBase+"/"+provider.ID.String(), tenancytest.HostA, token, nil))
	res.AssertOK()

	deleted := res.JSON[adminProviderData]()
	if !deleted.Success {
		t.Errorf("the destroy envelope success = %v, want true", deleted.Success)
	}
	if deleted.Message != "Identity provider deleted." {
		t.Errorf("the destroy envelope message = %q, want the PHP sendSuccess message", deleted.Message)
	}
	if deleted.Data != nil {
		t.Errorf("the destroy envelope carries data = %+v, want the data key left out", deleted.Data)
	}

	if count := adminProviderCount(t, client, a); count != 0 {
		t.Errorf("the provider count after the destroy = %d, want 0", count)
	}

	missing := client.Do(apiRequest(http.MethodDelete, adminProviderBase+"/"+provider.ID.String(), tenancytest.HostA, token, nil))
	missing.AssertNotFound()
}

// TestAdminProviderRefreshMetadataPortsTheRefreshAction ports the PHP
// refreshMetadata behaviour over HTTP: the 422 for a provider that is not a
// SAML provider with a metadata URL, and the refresh policy — unchanged when
// the metadata still lists exactly the trusted certificates, updated when a
// new certificate is added or an unpublished one is removed while a trusted
// one stays, and attention with the entity_id_changed reason when the entity
// id changed and no administrator accepted it.
func TestAdminProviderRefreshMetadataPortsTheRefreshAction(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	token := setupAdminUser(t, client, a, "Alice", "alice@a.test", identity.PermissionProviderManage)

	// An OIDC provider cannot be refreshed: the PHP sendError 422.
	oidc := createProvider(t, client, a, nil)
	oidcRes := client.Do(apiRequest(http.MethodPost, adminProviderBase+"/"+oidc.ID.String()+"/metadata/refresh", tenancytest.HostA, token, map[string]any{}))
	oidcRes.AssertStatus(http.StatusUnprocessableEntity)
	oidcRes.AssertJSONPath("success", false)
	oidcRes.AssertJSONPath("message", "Only SAML providers with a metadata URL can be refreshed.")

	// A SAML provider without a metadata URL cannot be refreshed either.
	noURL := adminRefreshProvider(t, client, a, "", nil)
	noMeta := client.Do(apiRequest(http.MethodPost, adminProviderBase+"/"+noURL.ID.String()+"/metadata/refresh", tenancytest.HostA, token, map[string]any{}))
	noMeta.AssertStatus(http.StatusUnprocessableEntity)
	noMeta.AssertJSONPath("message", "Only SAML providers with a metadata URL can be refreshed.")

	// Unchanged: the IdP metadata still lists exactly the trusted certificate.
	idpPair := fakePair(t, "idp", 2048)
	unchangedProvider := adminRefreshProvider(t, client, a, fakeIdpMetadataURL, []string{idpPair.cert})
	mockSamlMetadataFetch(t, fakeIdpMetadataURL, idpMetadataXML(fakeIdpEntityID, fakeIdpSSOURL, []string{idpPair.cert}))

	unchanged := client.Do(apiRequest(http.MethodPost, adminProviderBase+"/"+unchangedProvider.ID.String()+"/metadata/refresh", tenancytest.HostA, token, map[string]any{}))
	unchanged.AssertOK()

	unchangedResult := unchanged.JSON[adminRefreshData]()
	if !unchangedResult.Success || unchangedResult.Message != "Metadata refreshed." {
		t.Errorf("the refresh envelope = %+v, want the PHP success envelope", unchangedResult)
	}
	if unchangedResult.Data.Status != "unchanged" {
		t.Errorf("the refresh status = %q, want unchanged", unchangedResult.Data.Status)
	}
	if len(unchangedResult.Data.Added) != 0 || len(unchangedResult.Data.Removed) != 0 {
		t.Errorf("the refresh added = %v, removed = %v, want both empty", unchangedResult.Data.Added, unchangedResult.Data.Removed)
	}
	if unchangedResult.Data.Reason != nil {
		t.Errorf("the refresh reason = %v, want nil", *unchangedResult.Data.Reason)
	}

	// A new certificate: the refresh adds it by itself and answers updated.
	newPair := fakePair(t, "idp-new", 2048)
	newFingerprint := identity.SamlFingerprint(identity.SamlCertBody(newPair.cert))
	mockSamlMetadataFetch(t, fakeIdpMetadataURL, idpMetadataXML(fakeIdpEntityID, fakeIdpSSOURL, []string{idpPair.cert, newPair.cert}))

	added := client.Do(apiRequest(http.MethodPost, adminProviderBase+"/"+unchangedProvider.ID.String()+"/metadata/refresh", tenancytest.HostA, token, map[string]any{}))
	added.AssertOK()

	addedResult := added.JSON[adminRefreshData]()
	if addedResult.Data.Status != "updated" {
		t.Errorf("the refresh status = %q, want updated", addedResult.Data.Status)
	}
	if len(addedResult.Data.Added) != 1 || addedResult.Data.Added[0] != newFingerprint {
		t.Errorf("the refresh added = %v, want [%s]", addedResult.Data.Added, newFingerprint)
	}
	if len(addedResult.Data.Removed) != 0 {
		t.Errorf("the refresh removed = %v, want empty", addedResult.Data.Removed)
	}

	// An unpublished certificate is removed while a trusted one stays.
	stayingPair := fakePair(t, "idp-stay", 2048)
	leavingPair := fakePair(t, "idp-leave", 2048)
	leavingFingerprint := identity.SamlFingerprint(identity.SamlCertBody(leavingPair.cert))
	removalProvider := adminRefreshProvider(t, client, a, fakeIdpMetadataURL, []string{stayingPair.cert, leavingPair.cert})
	mockSamlMetadataFetch(t, fakeIdpMetadataURL, idpMetadataXML(fakeIdpEntityID, fakeIdpSSOURL, []string{stayingPair.cert}))

	removed := client.Do(apiRequest(http.MethodPost, adminProviderBase+"/"+removalProvider.ID.String()+"/metadata/refresh", tenancytest.HostA, token, map[string]any{}))
	removed.AssertOK()

	removedResult := removed.JSON[adminRefreshData]()
	if removedResult.Data.Status != "updated" {
		t.Errorf("the refresh status = %q, want updated", removedResult.Data.Status)
	}
	if len(removedResult.Data.Removed) != 1 || removedResult.Data.Removed[0] != leavingFingerprint {
		t.Errorf("the refresh removed = %v, want [%s]", removedResult.Data.Removed, leavingFingerprint)
	}
	if len(removedResult.Data.Added) != 0 {
		t.Errorf("the refresh added = %v, want empty", removedResult.Data.Added)
	}
	if got := adminCertFingerprints(adminReloadProvider(t, client, a, removalProvider.ID)); len(got) != 1 ||
		got[0] != identity.SamlFingerprint(identity.SamlCertBody(stayingPair.cert)) {
		t.Errorf("the stored fingerprints = %v, want only the staying one", got)
	}

	// A changed entity id needs an administrator: the refresh answers
	// attention with the reason; with accept_changes the administrator
	// accepts it and the entity id is applied.
	entityPair := fakePair(t, "idp-entity", 2048)
	entityProvider := adminRefreshProvider(t, client, a, fakeIdpMetadataURL, []string{entityPair.cert})
	otherEntityID := "https://idp.example.test/saml/metadata-other"
	mockSamlMetadataFetch(t, fakeIdpMetadataURL, idpMetadataXML(otherEntityID, fakeIdpSSOURL, []string{entityPair.cert}))

	attention := client.Do(apiRequest(http.MethodPost, adminProviderBase+"/"+entityProvider.ID.String()+"/metadata/refresh", tenancytest.HostA, token, map[string]any{}))
	attention.AssertOK()

	attentionResult := attention.JSON[adminRefreshData]()
	if attentionResult.Data.Status != "attention" {
		t.Errorf("the refresh status = %q, want attention", attentionResult.Data.Status)
	}
	if attentionResult.Data.Reason == nil || *attentionResult.Data.Reason != "entity_id_changed" {
		t.Errorf("the refresh reason = %v, want entity_id_changed", attentionResult.Data.Reason)
	}

	accepted := client.Do(apiRequest(http.MethodPost, adminProviderBase+"/"+entityProvider.ID.String()+"/metadata/refresh", tenancytest.HostA, token, map[string]any{"accept_changes": true}))
	accepted.AssertOK()

	acceptedResult := accepted.JSON[adminRefreshData]()
	if acceptedResult.Data.Status != "updated" {
		t.Errorf("the accepted refresh status = %q, want updated", acceptedResult.Data.Status)
	}

	reloaded := adminReloadProvider(t, client, a, entityProvider.ID)
	if reloaded.SAML == nil || reloaded.SAML.V["entity_id"] != otherEntityID {
		t.Errorf("the stored entity id = %v, want the one from the metadata", reloaded.SAML)
	}
}

// TestAdminProviderRotateSpKeysPortsTheRotationAction ports the PHP
// rotateSpKeys behaviour over HTTP: prepare generates the next key pair and
// publishes it beside the current one, promote makes it the current pair and
// clears the next one, a promote without a prepared pair and a rotation of a
// non-SAML provider answer the 422, and a missing step answers the validation
// 422.
func TestAdminProviderRotateSpKeysPortsTheRotationAction(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	token := setupAdminUser(t, client, a, "Alice", "alice@a.test", identity.PermissionProviderManage)

	provider := adminRefreshProvider(t, client, a, fakeIdpMetadataURL, nil)

	// prepare: the next key pair is generated and published beside the
	// current one.
	prepared := client.Do(apiRequest(http.MethodPost, adminProviderBase+"/"+provider.ID.String()+"/sp-keys/rotate", tenancytest.HostA, token, map[string]any{"step": "prepare"}))
	prepared.AssertOK()

	preparedResult := prepared.JSON[adminRotateData]()
	if !preparedResult.Success || preparedResult.Message != "Service provider keys rotated." {
		t.Errorf("the rotation envelope = %+v, want the PHP success envelope", preparedResult)
	}
	if preparedResult.Data.Step != "prepare" {
		t.Errorf("the rotation step = %q, want prepare", preparedResult.Data.Step)
	}
	if preparedResult.Data.Fingerprint == "" {
		t.Error("the rotation answered an empty fingerprint")
	}
	nextFingerprint := preparedResult.Data.Fingerprint

	reloaded := adminReloadProvider(t, client, a, provider.ID)
	if reloaded.SAMLSPNextKey == nil || reloaded.SAMLSPNextKey.Value == "" {
		t.Error("the prepare did not store the next key")
	}
	if reloaded.SAMLSPNextCert == nil || *reloaded.SAMLSPNextCert == "" {
		t.Error("the prepare did not store the next certificate")
	}

	// promote: the next pair becomes the current one and the next is cleared.
	promoted := client.Do(apiRequest(http.MethodPost, adminProviderBase+"/"+provider.ID.String()+"/sp-keys/rotate", tenancytest.HostA, token, map[string]any{"step": "promote"}))
	promoted.AssertOK()

	promotedResult := promoted.JSON[adminRotateData]()
	if promotedResult.Data.Step != "promote" {
		t.Errorf("the rotation step = %q, want promote", promotedResult.Data.Step)
	}
	if promotedResult.Data.Fingerprint != nextFingerprint {
		t.Errorf("the promote fingerprint = %q, want the prepared %q", promotedResult.Data.Fingerprint, nextFingerprint)
	}

	reloaded = adminReloadProvider(t, client, a, provider.ID)
	if reloaded.SAMLSPKey == nil || reloaded.SAMLSPKey.Value == "" {
		t.Error("the promote did not activate the next key")
	}
	if reloaded.SAMLSPNextKey != nil || reloaded.SAMLSPNextCert != nil {
		t.Error("the promote did not clear the next pair")
	}

	// A promote without a prepared pair answers the 422.
	other := adminRefreshProvider(t, client, a, fakeIdpMetadataURL, nil)
	noPrep := client.Do(apiRequest(http.MethodPost, adminProviderBase+"/"+other.ID.String()+"/sp-keys/rotate", tenancytest.HostA, token, map[string]any{"step": "promote"}))
	noPrep.AssertStatus(http.StatusUnprocessableEntity)

	// A non-SAML provider has no service provider keys: the 422.
	oidc := createProvider(t, client, a, nil)
	oidcRes := client.Do(apiRequest(http.MethodPost, adminProviderBase+"/"+oidc.ID.String()+"/sp-keys/rotate", tenancytest.HostA, token, map[string]any{"step": "prepare"}))
	oidcRes.AssertStatus(http.StatusUnprocessableEntity)

	// A missing step answers the validation 422.
	noStep := client.Do(apiRequest(http.MethodPost, adminProviderBase+"/"+provider.ID.String()+"/sp-keys/rotate", tenancytest.HostA, token, map[string]any{}))
	noStep.AssertStatus(http.StatusUnprocessableEntity)
}

// TestAdminProviderRefreshAndRotateTwoTenantIsolation proves the refresh and
// the rotation of a provider in tenant a do not touch tenant b: b's provider
// keeps its own certificates, its own metadata URL answers its own refresh,
// it carries no service provider key pair and no refresh timestamp, and a's
// provider is invisible to b.
func TestAdminProviderRefreshAndRotateTwoTenantIsolation(t *testing.T) {
	client := tests.New(t)
	a, b := tenancytest.TwoTenants(t, client)
	tokenA := setupAdminUser(t, client, a, "Alice", "alice@a.test", identity.PermissionProviderManage)
	tokenB := setupAdminUser(t, client, b, "Bea", "bea@b.test", identity.PermissionProviderManage)

	certA := fakePair(t, "idp-a", 2048)
	certB := fakePair(t, "idp-b", 2048)
	newCert := fakePair(t, "idp-new", 2048)

	providerA := adminRefreshProvider(t, client, a, fakeIdpMetadataURL, []string{certA.cert})
	const metadataURLB = "https://idp.example.test/saml/metadata-b"
	providerB := adminRefreshProvider(t, client, b, metadataURLB, []string{certB.cert})

	// The fake IdPs answer their own metadata: a's lists a new certificate,
	// b's lists exactly what b trusts.
	transport := &fakeTransport{responses: map[string]string{
		fakeIdpMetadataURL: idpMetadataXML(fakeIdpEntityID, fakeIdpSSOURL, []string{certA.cert, newCert.cert}),
		metadataURLB:       idpMetadataXML(fakeIdpEntityID, fakeIdpSSOURL, []string{certB.cert}),
	}}
	identity.SetSamlHttpClientFactory(func(ctx context.Context) *http.Client {
		return &http.Client{Transport: transport}
	})
	t.Cleanup(func() { identity.SetSamlHttpClientFactory(nil) })

	// Refresh and rotate a's provider over HTTP.
	refreshed := client.Do(apiRequest(http.MethodPost, adminProviderBase+"/"+providerA.ID.String()+"/metadata/refresh", tenancytest.HostA, tokenA, map[string]any{}))
	refreshed.AssertOK()
	refreshed.AssertJSONPath("data.status", "updated")

	prepared := client.Do(apiRequest(http.MethodPost, adminProviderBase+"/"+providerA.ID.String()+"/sp-keys/rotate", tenancytest.HostA, tokenA, map[string]any{"step": "prepare"}))
	prepared.AssertOK()

	promoted := client.Do(apiRequest(http.MethodPost, adminProviderBase+"/"+providerA.ID.String()+"/sp-keys/rotate", tenancytest.HostA, tokenA, map[string]any{"step": "promote"}))
	promoted.AssertOK()

	// b's provider is untouched.
	reloadedB := adminReloadProvider(t, client, b, providerB.ID)
	if got := adminCertFingerprints(reloadedB); len(got) != 1 ||
		got[0] != identity.SamlFingerprint(identity.SamlCertBody(certB.cert)) {
		t.Errorf("the b provider's certificates = %v, want only its own", got)
	}
	if reloadedB.SAMLSPKey != nil || reloadedB.SAMLSPNextKey != nil || reloadedB.SAMLSPNextCert != nil {
		t.Error("the b provider carries a service provider key pair, want none")
	}
	if reloadedB.MetadataRefreshedAt != nil {
		t.Error("the b provider was refreshed, want it untouched")
	}

	// a's provider is invisible to b: the refresh answers the 404.
	cross := client.Do(apiRequest(http.MethodPost, adminProviderBase+"/"+providerA.ID.String()+"/metadata/refresh", tenancytest.HostB, tokenB, map[string]any{}))
	cross.AssertNotFound()

	// b's own refresh works on b's own metadata URL and changes nothing.
	refreshB := client.Do(apiRequest(http.MethodPost, adminProviderBase+"/"+providerB.ID.String()+"/metadata/refresh", tenancytest.HostB, tokenB, map[string]any{}))
	refreshB.AssertOK()
	refreshB.AssertJSONPath("data.status", "unchanged")
}