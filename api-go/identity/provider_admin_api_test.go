package identity_test

// This file ports the PHP ProviderAdminApiTest
// (api/packages/identity/tests/Feature/ProviderAdminApiTest.php, 14 methods)
// 1:1: the admin provider CRUD over HTTP — the secret write-only and
// encrypted at rest, the slug fixed after creation, the validation errors,
// the max-providers limit, the http issuer guard, the enable checks, the
// audit of every change, the audit list, filter and verify, and the proof
// that no secret reaches the logs. The handlers_provider_admin_test.go file
// covers the same routes' main behaviour from the handler side; this file is
// the PHP test's own shape.
//
// The deliberate differences from the PHP assertions are recorded in
// port/packages/identity/deviations.md: the redirect URI names the Go
// tenancy host (a.test) instead of localhost, and the log capture rides the
// framework's slog logger instead of the PHP single log channel.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
	laravel "go.laravel.com"
	"go.laravel.com/cache"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/webtest"

	"app/identity"
	identitytest "app/identity/testing"
	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
)

// providerAdminTenant boots a tenant with the identity harness and an admin
// user holding the provider manage and audit read permissions.
func providerAdminTenant(t *testing.T) (*laraveltest.Client, tenancy.Tenant, *identitytest.Harness, string) {
	t.Helper()

	client := tests.New(t, append(identitytest.ClientOptions(),
		laraveltest.OptionFunc(func(_ testing.TB, options *laravel.Options) {
			options.Packages = append(options.Packages, scimModelFieldsPackage{fields: emptyModelFields()})
		}),
	)...)
	a, _ := tenancytest.TwoTenants(t, client)
	h := identitytest.New(t, client, a)
	// The admin's address must not collide with the fake IdP's default ID
	// token e-mail (ada@example.com): the PHP test's admin() carries the
	// User factory's faker->unique()->safeEmail, a random address that
	// never collides, so a sign-in always takes the JIT path and creates
	// its own account and link. With a colliding address the resolver
	// finds the admin, takes the e-mail-link path and the harness
	// provider's trust_email false refuses the link.
	_, token := h.Admin(t, "Ada", "root@a.test")

	return client, a, h, token
}

// providerAdminCreatePayload builds the create payload the PHP test's
// payload() carries: an enabled OIDC provider with a long client secret. The
// overrides replace the top-level keys they name.
func providerAdminCreatePayload(overrides map[string]any) map[string]any {
	payload := map[string]any{
		"slug":          "acme-keycloak",
		"name":          "Acme staff",
		"enabled":       true,
		"email_domains": []string{"Example.com"},
		"trust_email":   false,
		"oidc": map[string]any{
			"issuer":    identitytest.Issuer,
			"client_id": identitytest.ClientID,
			"scopes":    []string{"email", "profile", "groups"},
		},
		"client_secret": identitytest.ClientSecret,
	}

	for key, value := range overrides {
		payload[key] = value
	}

	return payload
}

// providerAdminCreate POSTs the create payload with the overrides merged in
// and answers the response, the PHP ProviderAdminApiTest::create.
func providerAdminCreate(t *testing.T, client *laraveltest.Client, host, token string, overrides map[string]any) *webtest.Response {
	t.Helper()

	return client.Do(apiRequest(http.MethodPost, adminProviderBase, host, token, providerAdminCreatePayload(overrides)))
}

// providerAdminCreatedID creates a provider and answers its id.
func providerAdminCreatedID(t *testing.T, client *laraveltest.Client, host, token string, overrides map[string]any) string {
	t.Helper()

	res := providerAdminCreate(t, client, host, token, overrides)
	res.AssertCreated()

	id, ok := res.JSON[adminProviderData]().Data["id"].(string)
	if !ok {
		t.Fatal("the created provider carries no id")
	}

	return id
}

// providerAdminAuditRows answers the tenant's audit rows in id order.
func providerAdminAuditRows(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant) []identity.IdentityAudit {
	t.Helper()

	var rows []identity.IdentityAudit
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		var err error
		rows, err = model.Query[identity.IdentityAudit]().OrderBy("id").Get(ctx)
		return err
	}); err != nil {
		t.Fatalf("reading the audit rows: %v", err)
	}

	return rows
}

// providerAdminLinkCount answers the tenant's identity link count.
func providerAdminLinkCount(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant) int {
	t.Helper()

	count := 0
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		var err error
		count, err = model.Query[identity.IdentityLink]().Count(ctx)
		return err
	}); err != nil {
		t.Fatalf("counting the links: %v", err)
	}

	return count
}

// TestProviderAdminApiAnAdminCreatesAProviderAndTheSecretIsWriteOnly ports
// testAnAdminCreatesAProviderAndTheSecretIsWriteOnly: the admin creates an
// OIDC provider and the answer carries the present() shape — the secret is
// write-only, the response says whether one is set and carries its hint, and
// the redirect URI is the callback URL to register at the provider.
func TestProviderAdminApiAnAdminCreatesAProviderAndTheSecretIsWriteOnly(t *testing.T) {
	client, _, _, token := providerAdminTenant(t)

	res := providerAdminCreate(t, client, tenancytest.HostA, token, nil)
	res.AssertCreated()

	data := res.JSON[adminProviderData]().Data
	if data["slug"] != "acme-keycloak" || data["name"] != "Acme staff" || data["protocol"] != "oidc" {
		t.Errorf("the created provider = %+v, want the acme-keycloak oidc provider", data)
	}
	if data["enabled"] != true {
		t.Errorf("enabled = %v, want true", data["enabled"])
	}
	if domains, ok := data["email_domains"].([]any); !ok || len(domains) != 1 || domains[0] != "example.com" {
		t.Errorf("email_domains = %+v, want [example.com]", data["email_domains"])
	}
	if data["client_secret_set"] != true {
		t.Error("client_secret_set = false, want true")
	}
	// The PHP test asserts substr(FakeIdp::CLIENT_SECRET, -4): the last
	// four characters of the fake IdP's secret.
	if want := identitytest.ClientSecret[len(identitytest.ClientSecret)-4:]; data["client_secret_hint"] != want {
		t.Errorf("client_secret_hint = %v, want the last four characters %q", data["client_secret_hint"], want)
	}
	// The PHP test asserts the localhost host; the Go port names the
	// tenancy host the request rode on (deviations.md).
	if data["redirect_uri"] != "http://"+tenancytest.HostA+"/api/identity/oidc/acme-keycloak/callback" {
		t.Errorf("redirect_uri = %v, want the callback URL", data["redirect_uri"])
	}

	oidc, ok := data["oidc"].(map[string]any)
	if !ok {
		t.Fatalf("the oidc section = %+v, want an object", data["oidc"])
	}
	if scopes, ok := oidc["scopes"].([]any); !ok || len(scopes) != 3 || scopes[0] != "email" {
		t.Errorf("the oidc scopes = %+v, want the submitted ones", oidc["scopes"])
	}
	if oidc["token_auth"] != "client_secret_basic" {
		t.Errorf("token_auth = %v, want the default", oidc["token_auth"])
	}

	if strings.Contains(res.Body, identitytest.ClientSecret) {
		t.Errorf("the create answer leaks the client secret: %s", res.Body)
	}
	if _, ok := data["client_secret"]; ok {
		t.Error("the answer carries a client_secret key")
	}
	if _, ok := data["oidc_client_secret"]; ok {
		t.Error("the answer carries an oidc_client_secret key")
	}
}

// TestProviderAdminApiTheSecretIsEncryptedAtRestAndNeverComesBack ports
// testTheSecretIsEncryptedAtRestAndNeverComesBackFromAnyEndpoint: the raw
// column carries ciphertext rather than the plain secret, the model decrypts
// it back, no endpoint returns it, and the audit trail never carries it.
func TestProviderAdminApiTheSecretIsEncryptedAtRestAndNeverComesBack(t *testing.T) {
	client, a, _, token := providerAdminTenant(t)

	id := providerAdminCreatedID(t, client, tenancytest.HostA, token, nil)

	// The raw column carries ciphertext, not the plain secret.
	type rawSecret struct {
		Secret string `db:"oidc_client_secret"`
	}
	var rows []rawSecret
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		rows, err = db.Select[rawSecret](ctx,
			"select oidc_client_secret from identity_providers where id = ?", id)
		return err
	}); err != nil {
		t.Fatalf("reading the raw provider row: %v", err)
	}
	if len(rows) != 1 || rows[0].Secret == "" {
		t.Fatalf("the raw provider row = %+v, want one secret", rows)
	}
	if strings.Contains(rows[0].Secret, identitytest.ClientSecret) {
		t.Error("the oidc_client_secret column holds the plain value, want ciphertext")
	}

	// The model decrypts it back to the plain secret, and the serialised
	// model never carries it.
	if secret := adminStoredSecret(t, client, a, mustParseUUID(t, id)); secret == nil || *secret != identitytest.ClientSecret {
		t.Errorf("the decrypted secret = %v, want the plain value", secret)
	}

	provider := samlAdminProviderBySlug(t, client, a, "acme-keycloak")
	serialised, err := json.Marshal(provider)
	if err != nil {
		t.Fatalf("serialising the provider: %v", err)
	}
	if strings.Contains(string(serialised), identitytest.ClientSecret) {
		t.Error("the serialised provider leaks the client secret")
	}

	// No endpoint returns the secret.
	for _, uri := range []string{
		adminProviderBase,
		adminProviderBase + "/" + id,
		"/api/admin/identity/audit",
		"/api/identity/providers",
	} {
		listed := client.Do(apiRequest(http.MethodGet, uri, tenancytest.HostA, token, nil))
		listed.AssertOK()
		if strings.Contains(listed.Body, identitytest.ClientSecret) {
			t.Errorf("the %s answer leaks the client secret: %s", uri, listed.Body)
		}
	}

	// The audit trail never carries the secret.
	auditRows := providerAdminAuditRows(t, client, a)
	for _, row := range auditRows {
		if row.Data != nil {
			if encoded, err := json.Marshal(row.Data.V); err == nil && strings.Contains(string(encoded), identitytest.ClientSecret) {
				t.Errorf("the audit row %d leaks the client secret", row.ID)
			}
		}
	}
}

// TestProviderAdminApiAShortSecretHasNoHint ports testAShortSecretHasNoHint:
// a secret too short for a hint stores without one.
func TestProviderAdminApiAShortSecretHasNoHint(t *testing.T) {
	client, _, _, token := providerAdminTenant(t)

	res := providerAdminCreate(t, client, tenancytest.HostA, token, map[string]any{
		"client_secret": "short",
	})
	res.AssertCreated()

	data := res.JSON[adminProviderData]().Data
	if data["client_secret_set"] != true {
		t.Error("client_secret_set = false, want true")
	}
	if data["client_secret_hint"] != nil {
		t.Errorf("client_secret_hint = %v, want null", data["client_secret_hint"])
	}
}

// TestProviderAdminApiUpdateKeepsTheSecretWhenNoneIsSent ports
// testUpdateKeepsTheSecretWhenNoneIsSentAndReplacesItWhenOneIs: the update
// keeps the stored secret when the input carries none, replaces it when it
// carries one, and the audit records the change without the secret.
func TestProviderAdminApiUpdateKeepsTheSecretWhenNoneIsSent(t *testing.T) {
	client, a, _, token := providerAdminTenant(t)

	id := providerAdminCreatedID(t, client, tenancytest.HostA, token, nil)

	renamed := client.Do(apiRequest(http.MethodPut, adminProviderBase+"/"+id, tenancytest.HostA, token, map[string]any{
		"name": "Renamed",
	}))
	renamed.AssertOK()
	renamed.AssertJSONPath("data.name", "Renamed")

	if secret := adminStoredSecret(t, client, a, mustParseUUID(t, id)); secret == nil || *secret != identitytest.ClientSecret {
		t.Errorf("the stored secret after the rename = %v, want it unchanged", secret)
	}

	rotated := client.Do(apiRequest(http.MethodPut, adminProviderBase+"/"+id, tenancytest.HostA, token, map[string]any{
		"client_secret": "a-brand-new-secret-value-0000",
	}))
	rotated.AssertOK()
	rotated.AssertJSONPath("data.client_secret_hint", "0000")

	if secret := adminStoredSecret(t, client, a, mustParseUUID(t, id)); secret == nil || *secret != "a-brand-new-secret-value-0000" {
		t.Errorf("the stored secret after the rotation = %v, want the new one", secret)
	}

	// The audit records the secret change without the secret itself.
	var row identity.IdentityAudit
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		row, err = model.Query[identity.IdentityAudit]().
			WhereEq("action", "provider.updated").
			OrderByDesc("id").
			First(ctx)
		return err
	}); err != nil {
		t.Fatalf("reading the provider.updated audit row: %v", err)
	}
	if row.Data == nil || row.Data.V["secret_changed"] != true {
		t.Errorf("the audit row data = %+v, want secret_changed true", row.Data)
	}
	if encoded, err := json.Marshal(row.Data.V); err == nil && strings.Contains(string(encoded), "brand-new") {
		t.Error("the audit row data leaks the new secret")
	}
}

// TestProviderAdminApiTheSlugIsFixedAfterCreation ports
// testTheSlugIsFixedAfterCreation: the update ignores the slug key.
func TestProviderAdminApiTheSlugIsFixedAfterCreation(t *testing.T) {
	client, _, _, token := providerAdminTenant(t)

	id := providerAdminCreatedID(t, client, tenancytest.HostA, token, nil)

	hijacked := client.Do(apiRequest(http.MethodPut, adminProviderBase+"/"+id, tenancytest.HostA, token, map[string]any{
		"slug": "hijacked",
		"name": "X",
	}))
	hijacked.AssertOK()
	hijacked.AssertJSONPath("data.slug", "acme-keycloak")
}

// TestProviderAdminApiAnOidcSettingChangeKeepsTheOtherSettings ports
// testAnOidcSettingChangeKeepsTheOtherSettings: the update changes the oidc
// keys the input carries and leaves the rest.
func TestProviderAdminApiAnOidcSettingChangeKeepsTheOtherSettings(t *testing.T) {
	client, _, _, token := providerAdminTenant(t)

	id := providerAdminCreatedID(t, client, tenancytest.HostA, token, nil)

	changed := client.Do(apiRequest(http.MethodPut, adminProviderBase+"/"+id, tenancytest.HostA, token, map[string]any{
		"oidc": map[string]any{"client_id": "new-client"},
	}))
	changed.AssertOK()
	changed.AssertJSONPath("data.oidc.client_id", "new-client")
	changed.AssertJSONPath("data.oidc.issuer", identitytest.Issuer)
	changed.AssertJSONPath("data.oidc.scopes.0", "email")
	changed.AssertJSONPath("data.oidc.scopes.1", "profile")
	changed.AssertJSONPath("data.oidc.scopes.2", "groups")
}

// TestProviderAdminApiDeletingAProviderRemovesItsLinksButNotTheAccounts
// ports testDeletingAProviderRemovesItsLinksButNotTheAccounts: a sign-in
// created a link; deleting the provider removes the link and keeps the
// account, audits the removal and takes the provider's endpoints down.
func TestProviderAdminApiDeletingAProviderRemovesItsLinksButNotTheAccounts(t *testing.T) {
	client, a, h, token := providerAdminTenant(t)
	h.Provider(t, nil)
	host := a.APIHost

	h.OIDC.NewVerifier()
	h.OIDC.SignIn(nil, identitytest.SignInOptions{Slug: "acme", StartHost: &host, Host: &host})

	if count := providerAdminLinkCount(t, client, a); count != 1 {
		t.Fatalf("the links after the sign-in = %d, want 1", count)
	}

	provider := findProviderBySlug(t, client, a, "acme")
	deleted := client.Do(apiRequest(http.MethodDelete, adminProviderBase+"/"+provider.ID.String(), tenancytest.HostA, token, nil))
	deleted.AssertOK()

	if count := providerAdminLinkCount(t, client, a); count != 0 {
		t.Errorf("the links after the delete = %d, want 0", count)
	}
	if user := findUserByEmail(t, client, a, "ada@example.com"); user == nil {
		t.Error("the account is gone, want it to stay")
	}

	var row identity.IdentityAudit
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		row, err = model.Query[identity.IdentityAudit]().
			WhereEq("action", "provider.deleted").
			First(ctx)
		return err
	}); err != nil {
		t.Fatalf("reading the provider.deleted audit row: %v", err)
	}
	if row.Data == nil || row.Data.V["links_removed"] != float64(1) {
		t.Errorf("the audit row data = %+v, want links_removed 1", row.Data)
	}

	// The provider's sign-in endpoint is gone with it.
	h.OIDC.Start("acme", nil, &host).AssertStatus(http.StatusNotFound)
}

// TestProviderAdminApiValidation ports testValidation: every invalid input
// answers the 422 the validation throws, the errors keyed by field, and
// nothing is stored; the duplicate slug answers the unique error.
func TestProviderAdminApiValidation(t *testing.T) {
	client, a, _, token := providerAdminTenant(t)

	cases := []struct {
		name      string
		overrides map[string]any
		errorKey  string
	}{
		{"slug regex", map[string]any{"slug": "Not Valid"}, "slug"},
		{"slug leading dash", map[string]any{"slug": "-leading"}, ""},
		{"name required", map[string]any{"name": ""}, "name"},
		{"issuer insecure", map[string]any{"oidc": map[string]any{"issuer": "http://idp.example.test"}}, "oidc.issuer"},
		{"issuer credentials", map[string]any{"oidc": map[string]any{"issuer": "https://user:pw@idp.example.test"}}, ""},
		{"issuer query", map[string]any{"oidc": map[string]any{"issuer": "https://idp.example.test/?x=1"}}, ""},
		{"issuer scheme", map[string]any{"oidc": map[string]any{"issuer": "javascript:alert(1)"}}, ""},
		{"client id empty", map[string]any{"oidc": map[string]any{"client_id": ""}}, ""},
		{"scopes", map[string]any{"oidc": map[string]any{"scopes": []string{"bad scope"}}}, ""},
		{"token auth", map[string]any{"oidc": map[string]any{"token_auth": "private_key_jwt"}}, ""},
		{"email domains", map[string]any{"email_domains": []string{"not a domain"}}, ""},
		{"default role", map[string]any{"default_role": "admin"}, "default_role"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := providerAdminCreate(t, client, tenancytest.HostA, token, tc.overrides)
			res.AssertUnprocessable()
			if tc.errorKey != "" {
				samlAdminAssertValidationError(t, res, tc.errorKey)
			}
		})
	}

	if count := adminProviderCount(t, client, a); count != 0 {
		t.Errorf("the invalid payloads stored providers, want 0, got %d", count)
	}

	providerAdminCreate(t, client, tenancytest.HostA, token, nil).AssertCreated()

	duplicate := providerAdminCreate(t, client, tenancytest.HostA, token, nil)
	duplicate.AssertUnprocessable()
	samlAdminAssertValidationError(t, duplicate, "slug")
}

// TestProviderAdminApiAnHttpIssuerIsAllowedOnlyWhenInsecureUrlsAreSwitchedOn
// ports testAnHttpIssuerIsAllowedOnlyWhenInsecureUrlsAreSwitchedOn: the http
// issuer passes the guard only when the deployment allows insecure URLs.
func TestProviderAdminApiAnHttpIssuerIsAllowedOnlyWhenInsecureUrlsAreSwitchedOn(t *testing.T) {
	client := tests.New(t, laraveltest.Env(map[string]string{"IDENTITY_ALLOW_INSECURE_URLS": "true"}))
	a, _ := tenancytest.TwoTenants(t, client)
	token := setupAdminUser(t, client, a, "Ada", "ada@example.com", identity.PermissionProviderManage)

	providerAdminCreate(t, client, tenancytest.HostA, token, map[string]any{
		"oidc": map[string]any{"issuer": "http://keycloak:8080/realms/ulams", "client_id": identitytest.ClientID},
	}).AssertCreated()
}

// TestProviderAdminApiEnablingNeedsEverythingALoginNeeds ports
// testEnablingNeedsEverythingALoginNeeds: an enabled provider needs the
// issuer, the client id and the client secret; the create and the update
// refuse the incomplete one and accept the complete one.
func TestProviderAdminApiEnablingNeedsEverythingALoginNeeds(t *testing.T) {
	client, _, _, token := providerAdminTenant(t)

	// An enabled provider without a secret: the 422 on the enabled field.
	withoutSecret := providerAdminCreate(t, client, tenancytest.HostA, token, map[string]any{
		"client_secret": nil,
	})
	withoutSecret.AssertUnprocessable()
	samlAdminAssertValidationError(t, withoutSecret, "enabled")

	// The same provider disabled: created.
	disabled := providerAdminCreate(t, client, tenancytest.HostA, token, map[string]any{
		"client_secret": nil,
		"enabled":       false,
	})
	disabled.AssertCreated()
	id := disabled.JSON[adminProviderData]().Data["id"].(string)

	// Enabling it without a secret: the 422.
	enable := client.Do(apiRequest(http.MethodPut, adminProviderBase+"/"+id, tenancytest.HostA, token, map[string]any{
		"enabled": true,
	}))
	enable.AssertUnprocessable()

	// Enabling it with the secret: accepted.
	enabled := client.Do(apiRequest(http.MethodPut, adminProviderBase+"/"+id, tenancytest.HostA, token, map[string]any{
		"enabled":       true,
		"client_secret": identitytest.ClientSecret,
	}))
	enabled.AssertOK()
	enabled.AssertJSONPath("data.enabled", true)
}

// TestProviderAdminApiAnAcademyHasAMaximumNumberOfProviders ports
// testAnAcademyHasAMaximumNumberOfProviders: the academy carries a maximum
// number of providers and the next create answers the 422 on the slug.
func TestProviderAdminApiAnAcademyHasAMaximumNumberOfProviders(t *testing.T) {
	client := tests.New(t, laraveltest.Env(map[string]string{"IDENTITY_MAX_PROVIDERS": "2"}))
	a, _ := tenancytest.TwoTenants(t, client)
	token := setupAdminUser(t, client, a, "Ada", "ada@example.com", identity.PermissionProviderManage)

	providerAdminCreate(t, client, tenancytest.HostA, token, map[string]any{"slug": "one"}).AssertCreated()
	providerAdminCreate(t, client, tenancytest.HostA, token, map[string]any{"slug": "two"}).AssertCreated()

	third := providerAdminCreate(t, client, tenancytest.HostA, token, map[string]any{"slug": "three"})
	third.AssertUnprocessable()
	samlAdminAssertValidationError(t, third, "slug")
}

// TestProviderAdminApiEveryChangeIsAudited ports testEveryChangeIsAudited:
// the create, the update and the delete each leave one audit row, the actor
// is the user, and the update row carries the changed field names.
func TestProviderAdminApiEveryChangeIsAudited(t *testing.T) {
	client, a, _, token := providerAdminTenant(t)

	id := providerAdminCreatedID(t, client, tenancytest.HostA, token, nil)

	updated := client.Do(apiRequest(http.MethodPut, adminProviderBase+"/"+id, tenancytest.HostA, token, map[string]any{
		"name":        "Renamed",
		"trust_email": true,
	}))
	updated.AssertOK()

	deleted := client.Do(apiRequest(http.MethodDelete, adminProviderBase+"/"+id, tenancytest.HostA, token, nil))
	deleted.AssertOK()

	rows := providerAdminAuditRows(t, client, a)
	actions := make([]string, 0, len(rows))
	actors := make([]string, 0, len(rows))
	for _, row := range rows {
		actions = append(actions, row.Action)
		actors = append(actors, row.Actor)
	}

	if strings.Join(actions, ",") != "provider.created,provider.updated,provider.deleted" {
		t.Errorf("the audit actions = %v, want the three provider actions in order", actions)
	}
	for _, actor := range actors {
		if actor != identity.ActorUser {
			t.Errorf("the audit actor = %q, want %q", actor, identity.ActorUser)
		}
	}

	if len(rows) >= 1 && (rows[0].ProviderID == nil || rows[0].ProviderID.String() != id) {
		t.Errorf("the create row provider_id = %v, want %s", rows[0].ProviderID, id)
	}

	if len(rows) >= 2 && rows[1].Data != nil {
		fields, _ := rows[1].Data.V["fields"].([]any)
		set := map[string]bool{}
		for _, field := range fields {
			if name, ok := field.(string); ok {
				set[name] = true
			}
		}
		if !set["name"] || !set["trust_email"] || len(set) != 2 {
			t.Errorf("the update row fields = %v, want name and trust_email", fields)
		}
	}
}

// TestProviderAdminApiTheAuditTrailCanBeListedFilteredAndVerified ports
// testTheAuditTrailCanBeListedFilteredAndVerified: the audit list answers the
// rows newest first, the action filter narrows them, the cursor pages them,
// an unknown action answers the 422, and the verify endpoint checks the chain.
func TestProviderAdminApiTheAuditTrailCanBeListedFilteredAndVerified(t *testing.T) {
	client, _, _, token := providerAdminTenant(t)

	id := providerAdminCreatedID(t, client, tenancytest.HostA, token, nil)

	updated := client.Do(apiRequest(http.MethodPut, adminProviderBase+"/"+id, tenancytest.HostA, token, map[string]any{
		"name": "Renamed",
	}))
	updated.AssertOK()

	list := client.Do(apiRequest(http.MethodGet, "/api/admin/identity/audit", tenancytest.HostA, token, nil))
	list.AssertOK()

	// The data array decodes by hand; the dot-path assertions cannot
	// address it.
	var body struct {
		Data []map[string]any `json:"data"`
	}
	if err := json.Unmarshal([]byte(list.Body), &body); err != nil {
		t.Fatalf("decoding the audit list: %v", err)
	}
	if len(body.Data) != 2 {
		t.Fatalf("the audit list carries %d rows, want 2", len(body.Data))
	}
	if body.Data[0]["action"] != "provider.updated" || body.Data[1]["action"] != "provider.created" {
		t.Errorf("the audit actions = %v / %v, want them newest first", body.Data[0]["action"], body.Data[1]["action"])
	}

	// The action filter narrows the list.
	filtered := client.Do(apiRequest(http.MethodGet, "/api/admin/identity/audit?action=provider.created", tenancytest.HostA, token, nil))
	filtered.AssertOK()

	var filteredBody struct {
		Data []map[string]any `json:"data"`
	}
	if err := json.Unmarshal([]byte(filtered.Body), &filteredBody); err != nil {
		t.Fatalf("decoding the filtered audit list: %v", err)
	}
	if len(filteredBody.Data) != 1 || filteredBody.Data[0]["action"] != "provider.created" {
		t.Errorf("the filtered audit list = %+v, want the one provider.created row", filteredBody.Data)
	}

	// The cursor pages the list.
	firstID := body.Data[0]["id"]
	paged := client.Do(apiRequest(http.MethodGet, "/api/admin/identity/audit?limit=1&before_id="+fmt.Sprint(firstID), tenancytest.HostA, token, nil))
	paged.AssertOK()

	var pagedBody struct {
		Data []map[string]any `json:"data"`
	}
	if err := json.Unmarshal([]byte(paged.Body), &pagedBody); err != nil {
		t.Fatalf("decoding the paged audit list: %v", err)
	}
	if len(pagedBody.Data) != 1 {
		t.Errorf("the paged audit list carries %d rows, want 1", len(pagedBody.Data))
	}

	// An unknown action answers the 422.
	unknown := client.Do(apiRequest(http.MethodGet, "/api/admin/identity/audit?action=nope", tenancytest.HostA, token, nil))
	unknown.AssertUnprocessable()

	// The verify endpoint checks the chain.
	verified := client.Do(apiRequest(http.MethodGet, "/api/admin/identity/audit/verify", tenancytest.HostA, token, nil))
	verified.AssertOK()
	verified.AssertJSONPath("data.ok", true)
	verified.AssertJSONPath("data.checked", 2)
}

// TestProviderAdminApiNoSecretReachesTheLogs ports
// testNoSecretReachesTheLogs: a sign-in whose token response carries the
// access token and the ID token, a failed start and a provider create leave
// no secret, no access token and no JWT in the logs — only the fixed
// "OpenID Connect step failed" message.
func TestProviderAdminApiNoSecretReachesTheLogs(t *testing.T) {
	var logs bytes.Buffer

	client := tests.New(t, append(identitytest.ClientOptions(),
		laraveltest.OptionFunc(func(_ testing.TB, options *laravel.Options) {
			options.Logger = slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
		}),
		laraveltest.OptionFunc(func(_ testing.TB, options *laravel.Options) {
			options.Packages = append(options.Packages, scimModelFieldsPackage{fields: emptyModelFields()})
		}),
	)...)
	a, _ := tenancytest.TwoTenants(t, client)
	h := identitytest.New(t, client, a)
	h.Provider(t, nil)
	host := a.APIHost

	// A sign-in whose ID token carries the wrong audience: the token
	// response still passes through the system.
	h.OIDC.SignIn(map[string]any{"aud": "x"}, identitytest.SignInOptions{Slug: "acme", StartHost: &host, Host: &host})

	// The provider's discovery now lies: the next start fails with the 502.
	h.IdP.Discovery = map[string]any{"issuer": "https://evil.example/"}
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		return cache.From(ctx).Flush(ctx)
	}); err != nil {
		t.Fatalf("flushing the cache: %v", err)
	}
	h.OIDC.NewVerifier()
	h.OIDC.Start("acme", nil, &host).AssertStatus(http.StatusBadGateway)

	// An admin creates another provider.
	_, token := h.Admin(t, "Alice", "alice@a.test")
	providerAdminCreate(t, client, tenancytest.HostA, token, map[string]any{"slug": "logged"}).AssertCreated()

	log := logs.String()
	if strings.Contains(log, identitytest.ClientSecret) {
		t.Error("the logs carry the client secret")
	}
	if strings.Contains(log, "access-token-1") {
		t.Error("the logs carry the access token")
	}
	if strings.Contains(log, "eyJ") {
		t.Error("the logs carry a JWT")
	}
	if !strings.Contains(log, "OpenID Connect step failed") {
		t.Error("the logs do not carry the OIDC failure message")
	}
}

// mustParseUUID parses a provider id and fails the test on an error.
func mustParseUUID(t *testing.T, id string) uuid.UUID {
	t.Helper()

	parsed, err := uuid.Parse(id)
	if err != nil {
		t.Fatalf("parsing the provider id %q: %v", id, err)
	}

	return parsed
}