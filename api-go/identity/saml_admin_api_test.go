package identity_test

// This file ports the PHP SamlAdminApiTest
// (api/packages/identity/tests/Feature/SamlAdminApiTest.php): the admin API
// for SAML providers — creating one from a metadata URL, an upload or by hand,
// the encrypted service provider keys that never leave the API, the metadata
// validation and the SSRF guard, the SHA-1 opt-in audit, the update rules, the
// two-step key rotation and the metadata refresh through the API, and the
// permission the refresh and the rotation need. The IdP HTTP is faked in
// memory by the harness, so no test needs an external service.

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
	laravel "go.laravel.com"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/webtest"

	"app/core"
	"app/identity"
	identitytest "app/identity/testing"
	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
)

// samlAdminTenant boots a tenant with the identity harness for the SAML admin
// API tests. It is refreshTenant without the pre-created provider: each test
// creates the providers it needs through the admin API under test.
func samlAdminTenant(t *testing.T) (*laraveltest.Client, tenancy.Tenant, *identitytest.Harness) {
	t.Helper()

	client := tests.New(t, append(identitytest.ClientOptions(),
		laraveltest.OptionFunc(func(_ testing.TB, options *laravel.Options) {
			options.Packages = append(options.Packages, scimModelFieldsPackage{fields: emptyModelFields()})
		}),
	)...)
	a, _ := tenancytest.TwoTenants(t, client)
	h := identitytest.New(t, client, a)

	return client, a, h
}

// samlAdminMerge deep-merges overrides into base, the PHP
// array_replace_recursive the create() helper uses.
func samlAdminMerge(base, overrides map[string]any) map[string]any {
	out := make(map[string]any, len(base))
	for key, value := range base {
		out[key] = value
	}

	for key, value := range overrides {
		if baseMap, ok := out[key].(map[string]any); ok {
			if overrideMap, ok := value.(map[string]any); ok {
				out[key] = samlAdminMerge(baseMap, overrideMap)
				continue
			}
		}
		out[key] = value
	}

	return out
}

// samlAdminCreatePayload builds the create payload the PHP test's create()
// carries — an enabled SAML provider imported from the fake IdP's metadata URL
// — and deep-merges the overrides into it.
func samlAdminCreatePayload(overrides map[string]any) map[string]any {
	payload := map[string]any{
		"protocol":      "saml",
		"slug":          "acme-saml",
		"name":          "Acme SAML",
		"enabled":       true,
		"email_domains": []string{"example.com"},
		"trust_email":   true,
		"saml": map[string]any{
			"metadata_url": identitytest.SamlMetadataURL,
		},
	}

	return samlAdminMerge(payload, overrides)
}

// samlAdminCreate POSTs the SAML create payload with the overrides merged in
// and answers the response, the PHP SamlAdminApiTest::create.
func samlAdminCreate(t *testing.T, client *laraveltest.Client, host, token string, overrides map[string]any) *webtest.Response {
	t.Helper()

	return client.Do(apiRequest(http.MethodPost, adminProviderBase, host, token, samlAdminCreatePayload(overrides)))
}

// samlAdminAssertValidationError proves the 422 body carries an error for the
// named field, the PHP assertJsonValidationErrors.
func samlAdminAssertValidationError(t *testing.T, res *webtest.Response, field string) {
	t.Helper()

	var body struct {
		Errors map[string][]string `json:"errors"`
	}
	if err := json.Unmarshal([]byte(res.Body), &body); err != nil {
		t.Fatalf("decoding the validation body: %v", err)
	}
	if len(body.Errors[field]) == 0 {
		t.Errorf("the validation errors carry no %q: %s", field, res.Body)
	}
}

// samlAdminAuditActions answers every audit action of the tenant in id order,
// the PHP IdentityAudit::query()->orderBy('id')->pluck('action')->all().
func samlAdminAuditActions(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant) []string {
	t.Helper()

	var rows []identity.IdentityAudit
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		var err error
		rows, err = model.Query[identity.IdentityAudit]().OrderBy("id").Get(ctx)
		return err
	}); err != nil {
		t.Fatalf("reading the audit rows: %v", err)
	}

	actions := make([]string, 0, len(rows))
	for _, row := range rows {
		actions = append(actions, row.Action)
	}

	return actions
}

// samlAdminProviderBySlug re-reads the provider with the given slug from the
// tenant's database.
func samlAdminProviderBySlug(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, slug string) identity.IdentityProvider {
	t.Helper()

	var provider identity.IdentityProvider
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		var err error
		provider, err = model.Query[identity.IdentityProvider]().WhereEq("slug", slug).First(ctx)
		return err
	}); err != nil {
		t.Fatalf("reloading the %s provider: %v", slug, err)
	}

	return provider
}

// --- creating a provider -------------------------------------------------------

// TestSamlAdminApiCreatingFromAMetadataUrlReadsEntityEndpointsAndCertificate
// ports SamlAdminApiTest::testCreatingFromAMetadataUrlReadsEntityEndpointsAndCertificate.
func TestSamlAdminApiCreatingFromAMetadataUrlReadsEntityEndpointsAndCertificate(t *testing.T) {
	client, a, h := samlAdminTenant(t)
	_, token := h.Admin(t, "Ada", "ada@example.com")

	res := samlAdminCreate(t, client, tenancytest.HostA, token, nil)
	res.AssertCreated()

	data := res.JSON[adminProviderData]().Data
	if data["protocol"] != "saml" {
		t.Errorf("the protocol = %v, want saml", data["protocol"])
	}
	if data["oidc"] != nil {
		t.Errorf("the oidc section = %v, want null", data["oidc"])
	}

	saml, _ := data["saml"].(map[string]any)
	if saml == nil {
		t.Fatalf("the saml section = %v, want an object", data["saml"])
	}
	if saml["entity_id"] != identitytest.SamlEntityID {
		t.Errorf("the entity_id = %v, want %q", saml["entity_id"], identitytest.SamlEntityID)
	}
	if saml["sso_url"] != identitytest.SamlSSOURL {
		t.Errorf("the sso_url = %v, want %q", saml["sso_url"], identitytest.SamlSSOURL)
	}
	if saml["slo_url"] != identitytest.SamlSLOURL {
		t.Errorf("the slo_url = %v, want %q", saml["slo_url"], identitytest.SamlSLOURL)
	}
	if saml["metadata_url"] != identitytest.SamlMetadataURL {
		t.Errorf("the metadata_url = %v, want %q", saml["metadata_url"], identitytest.SamlMetadataURL)
	}
	if saml["name_id_format"] != "urn:oasis:names:tc:SAML:2.0:nameid-format:persistent" {
		t.Errorf("the name_id_format = %v, want the persistent format", saml["name_id_format"])
	}

	certs, _ := saml["idp_certificates"].([]any)
	if len(certs) != 1 {
		t.Fatalf("the idp_certificates = %v, want one", saml["idp_certificates"])
	}
	cert, _ := certs[0].(map[string]any)
	wantFingerprint := identity.SamlFingerprint(identitytest.CertBody(h.SamlIdP.Signing.Cert))
	if cert["fingerprint"] != wantFingerprint {
		t.Errorf("the certificate fingerprint = %v, want %q", cert["fingerprint"], wantFingerprint)
	}
	if cert["source"] != "metadata" {
		t.Errorf("the certificate source = %v, want metadata", cert["source"])
	}

	if data["metadata_refreshed_at"] == nil {
		t.Error("the metadata_refreshed_at is null, want it set")
	}

	sp, _ := saml["sp"].(map[string]any)
	if sp == nil {
		t.Fatalf("the sp section = %v, want an object", saml["sp"])
	}
	base := "http://" + tenancytest.HostA + "/api/identity/saml/acme-saml"
	if sp["entity_id"] != base+"/metadata" {
		t.Errorf("the sp entity_id = %v, want %q", sp["entity_id"], base+"/metadata")
	}
	if sp["acs_url"] != base+"/acs" {
		t.Errorf("the sp acs_url = %v, want %q", sp["acs_url"], base+"/acs")
	}
	if sp["slo_url"] != base+"/slo" {
		t.Errorf("the sp slo_url = %v, want %q", sp["slo_url"], base+"/slo")
	}
	if sp["certificate_fingerprint"] == nil || sp["certificate_fingerprint"] == "" {
		t.Errorf("the sp certificate_fingerprint = %v, want the generated one", sp["certificate_fingerprint"])
	}
	if sp["next_certificate_fingerprint"] != nil {
		t.Errorf("the sp next_certificate_fingerprint = %v, want null", sp["next_certificate_fingerprint"])
	}

	if data["redirect_uri"] != nil {
		t.Errorf("the redirect_uri = %v, want null", data["redirect_uri"])
	}

	actions := samlAdminAuditActions(t, client, a)
	want := []string{"provider.created", "saml.certs_changed"}
	if len(actions) != len(want) || actions[0] != want[0] || actions[1] != want[1] {
		t.Errorf("the audit actions = %v, want %v", actions, want)
	}
}

// TestSamlAdminApiCreatingFromUploadedMetadata ports
// SamlAdminApiTest::testCreatingFromUploadedMetadata.
func TestSamlAdminApiCreatingFromUploadedMetadata(t *testing.T) {
	client, _, h := samlAdminTenant(t)
	_, token := h.Admin(t, "Ada", "ada@example.com")

	res := samlAdminCreate(t, client, tenancytest.HostA, token, map[string]any{
		"saml": map[string]any{
			"metadata_url": nil,
			"metadata_xml": h.SamlIdP.Metadata(nil, "", true),
		},
	})
	res.AssertCreated()

	data := res.JSON[adminProviderData]().Data
	saml, _ := data["saml"].(map[string]any)
	if saml == nil {
		t.Fatalf("the saml section = %v, want an object", data["saml"])
	}
	if saml["entity_id"] != identitytest.SamlEntityID {
		t.Errorf("the entity_id = %v, want %q", saml["entity_id"], identitytest.SamlEntityID)
	}
	if saml["metadata_url"] != nil {
		t.Errorf("the metadata_url = %v, want null", saml["metadata_url"])
	}
}

// TestSamlAdminApiCreatingByHandWithCertificates ports
// SamlAdminApiTest::testCreatingByHandWithCertificates.
func TestSamlAdminApiCreatingByHandWithCertificates(t *testing.T) {
	client, _, h := samlAdminTenant(t)
	_, token := h.Admin(t, "Ada", "ada@example.com")

	res := samlAdminCreate(t, client, tenancytest.HostA, token, map[string]any{
		"saml": map[string]any{
			"metadata_url":     nil,
			"entity_id":        "https://manual.example.test/idp",
			"sso_url":          "https://manual.example.test/sso",
			"idp_certificates": []string{h.SamlIdP.Signing.Cert},
		},
	})
	res.AssertCreated()

	data := res.JSON[adminProviderData]().Data
	saml, _ := data["saml"].(map[string]any)
	if saml == nil {
		t.Fatalf("the saml section = %v, want an object", data["saml"])
	}
	if saml["entity_id"] != "https://manual.example.test/idp" {
		t.Errorf("the entity_id = %v, want the manual one", saml["entity_id"])
	}

	certs, _ := saml["idp_certificates"].([]any)
	if len(certs) != 1 {
		t.Fatalf("the idp_certificates = %v, want one", saml["idp_certificates"])
	}
	cert, _ := certs[0].(map[string]any)
	if cert["source"] != "admin" {
		t.Errorf("the certificate source = %v, want admin", cert["source"])
	}
}

// TestSamlAdminApiThePrivateKeysNeverLeaveTheApiAndAreEncryptedAtRest ports
// SamlAdminApiTest::testThePrivateKeysNeverLeaveTheApiAndAreEncryptedAtRest.
func TestSamlAdminApiThePrivateKeysNeverLeaveTheApiAndAreEncryptedAtRest(t *testing.T) {
	client, a, h := samlAdminTenant(t)
	_, token := h.Admin(t, "Ada", "ada@example.com")

	res := samlAdminCreate(t, client, tenancytest.HostA, token, nil)
	res.AssertCreated()
	id, _ := res.JSON[adminProviderData]().Data["id"].(string)
	providerID, err := uuid.Parse(id)
	if err != nil {
		t.Fatalf("parsing the provider id: %v", err)
	}

	// The prune command runs over the provider without touching its keys.
	client.Command("identity:prune").AssertSuccessful()

	provider := adminReloadProvider(t, client, a, providerID)
	key := provider.SAMLSPKey.Value
	if !strings.Contains(key, "PRIVATE KEY") {
		t.Errorf("the decrypted saml_sp_key carries no PRIVATE KEY armour: %q", key)
	}

	// The raw column carries ciphertext, not the plain key.
	type rawKey struct {
		Key string `db:"saml_sp_key"`
	}
	var rows []rawKey
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		rows, err = db.Select[rawKey](ctx, "select saml_sp_key from identity_providers where id = ?", providerID)
		return err
	}); err != nil {
		t.Fatalf("reading the raw provider row: %v", err)
	}
	if len(rows) != 1 || strings.Contains(rows[0].Key, "PRIVATE KEY") {
		t.Errorf("the saml_sp_key column holds the plain value, want ciphertext: %+v", rows)
	}

	// The base64 body of the key, armour and newlines stripped, the PHP $body.
	body := strings.TrimSpace(strings.NewReplacer(
		"\n", "",
		"-----BEGIN PRIVATE KEY-----", "",
		"-----END PRIVATE KEY-----", "",
		"-----BEGIN RSA PRIVATE KEY-----", "",
		"-----END RSA PRIVATE KEY-----", "",
	).Replace(key))
	sample := body[40:100]

	for _, uri := range []string{
		adminProviderBase,
		adminProviderBase + "/" + id,
		"/api/admin/identity/audit",
		"/api/identity/providers",
		"/api/identity/saml/acme-saml/metadata",
	} {
		content := client.Do(apiRequest(http.MethodGet, uri, tenancytest.HostA, token, nil)).Body
		if strings.Contains(content, "PRIVATE KEY") {
			t.Errorf("the %s answer leaks the PRIVATE KEY armour", uri)
		}
		if strings.Contains(content, sample) {
			t.Errorf("the %s answer leaks the private key body", uri)
		}
	}

	// The model serialisation and the audit rows never carry the key either.
	modelJSON, err := json.Marshal(provider)
	if err != nil {
		t.Fatalf("marshalling the provider: %v", err)
	}
	if strings.Contains(string(modelJSON), "PRIVATE KEY") {
		t.Error("the provider serialisation leaks the private key")
	}

	var auditRows []identity.IdentityAudit
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		auditRows, err = model.Query[identity.IdentityAudit]().Get(ctx)
		return err
	}); err != nil {
		t.Fatalf("reading the audit rows: %v", err)
	}
	auditJSON, err := json.Marshal(auditRows)
	if err != nil {
		t.Fatalf("marshalling the audit rows: %v", err)
	}
	if strings.Contains(string(auditJSON), "PRIVATE KEY") {
		t.Error("the audit rows leak the private key")
	}
}

// TestSamlAdminApiEachProviderGetsItsOwnKeyPair ports
// SamlAdminApiTest::testEachProviderGetsItsOwnKeyPair.
func TestSamlAdminApiEachProviderGetsItsOwnKeyPair(t *testing.T) {
	client, a, h := samlAdminTenant(t)
	_, token := h.Admin(t, "Ada", "ada@example.com")

	first := samlAdminCreate(t, client, tenancytest.HostA, token, nil)
	first.AssertCreated()

	second := samlAdminCreate(t, client, tenancytest.HostA, token, map[string]any{"slug": "second"})
	second.AssertCreated()

	secondData := second.JSON[adminProviderData]().Data
	secondSaml, _ := secondData["saml"].(map[string]any)
	secondSP, _ := secondSaml["sp"].(map[string]any)
	if secondSP["certificate_fingerprint"] == nil || secondSP["certificate_fingerprint"] == "" {
		t.Errorf("the second provider's sp certificate_fingerprint = %v, want the generated one", secondSP["certificate_fingerprint"])
	}

	count := 0
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		count, err = model.Query[identity.IdentityProvider]().WhereNotNull("saml_sp_key").Count(ctx)
		return err
	}); err != nil {
		t.Fatalf("counting the providers with a key: %v", err)
	}
	if count != 2 {
		t.Errorf("the providers with a service provider key = %d, want 2", count)
	}
}

// --- the metadata validation ---------------------------------------------------

// TestSamlAdminApiInvalidMetadataIsRefusedWithAReadableMessage ports
// SamlAdminApiTest::testInvalidMetadataIsRefusedWithAReadableMessage.
func TestSamlAdminApiInvalidMetadataIsRefusedWithAReadableMessage(t *testing.T) {
	client, a, h := samlAdminTenant(t)
	_, token := h.Admin(t, "Ada", "ada@example.com")

	body := "<html>not metadata</html>"
	h.SamlIdP.MetadataBody = &body

	res := samlAdminCreate(t, client, tenancytest.HostA, token, nil)
	res.AssertUnprocessable()
	samlAdminAssertValidationError(t, res, "saml.metadata_url")

	xmlRes := samlAdminCreate(t, client, tenancytest.HostA, token, map[string]any{
		"saml": map[string]any{
			"metadata_url": nil,
			"metadata_xml": `<?xml version="1.0"?><nope/>`,
		},
	})
	xmlRes.AssertUnprocessable()
	samlAdminAssertValidationError(t, xmlRes, "saml.metadata_xml")

	if count := adminProviderCount(t, client, a); count != 0 {
		t.Errorf("the invalid payloads stored providers, want 0, got %d", count)
	}
}

// TestSamlAdminApiAMetadataUrlThatIsNotPublicHttpsIsRefused ports
// SamlAdminApiTest::testAMetadataUrlThatIsNotPublicHttpsIsRefused.
func TestSamlAdminApiAMetadataUrlThatIsNotPublicHttpsIsRefused(t *testing.T) {
	client, _, h := samlAdminTenant(t)
	_, token := h.Admin(t, "Ada", "ada@example.com")

	for _, metadataURL := range []string{
		"http://idp.example.test/metadata",
		"https://user:pass@idp.example.test/metadata",
		"file:///etc/passwd",
	} {
		res := samlAdminCreate(t, client, tenancytest.HostA, token, map[string]any{
			"saml": map[string]any{"metadata_url": metadataURL},
		})
		res.AssertUnprocessable()
		samlAdminAssertValidationError(t, res, "saml.metadata_url")
	}
}

// --- the SSRF guard ------------------------------------------------------------

// TestSamlAdminApiAMetadataUrlOnAPrivateAddressIsRefusedBySsrfGuard ports
// SamlAdminApiTest::testAMetadataUrlOnAPrivateAddressIsRefusedBySsrfGuard. The
// PHP drops the identity.http_handler binding so the real SafeHttp guard runs;
// the Go counterpart restores the default guarded client and pins the resolver
// to a private address.
func TestSamlAdminApiAMetadataUrlOnAPrivateAddressIsRefusedBySsrfGuard(t *testing.T) {
	client, _, h := samlAdminTenant(t)
	_, token := h.Admin(t, "Ada", "ada@example.com")

	// Pin the resolver to a private address and restore the default guarded
	// client, the PHP useResolver + forgetInstance pair.
	core.UseResolver(func(host string) []string { return []string{"10.0.0.5"} })
	identity.SetSamlHttpClientFactory(nil)

	res := samlAdminCreate(t, client, tenancytest.HostA, token, map[string]any{
		"saml": map[string]any{"metadata_url": "https://internal.example.test/metadata"},
	})
	res.AssertUnprocessable()
	samlAdminAssertValidationError(t, res, "saml.metadata_url")
}

// --- the certificate validation -------------------------------------------------

// TestSamlAdminApiAWeakCertificateIsRefused ports
// SamlAdminApiTest::testAWeakCertificateIsRefused.
func TestSamlAdminApiAWeakCertificateIsRefused(t *testing.T) {
	client, _, h := samlAdminTenant(t)
	_, token := h.Admin(t, "Ada", "ada@example.com")

	weak := fakePair(t, "weak", 1024)

	res := samlAdminCreate(t, client, tenancytest.HostA, token, map[string]any{
		"saml": map[string]any{
			"metadata_url":     nil,
			"entity_id":        "https://x.example.test/idp",
			"sso_url":          "https://x.example.test/sso",
			"idp_certificates": []string{weak.cert},
		},
	})
	res.AssertUnprocessable()
	samlAdminAssertValidationError(t, res, "saml.idp_certificates")

	broken := samlAdminCreate(t, client, tenancytest.HostA, token, map[string]any{
		"saml": map[string]any{
			"metadata_url":     nil,
			"entity_id":        "https://x.example.test/idp",
			"sso_url":          "https://x.example.test/sso",
			"idp_certificates": []string{"not a certificate"},
		},
	})
	broken.AssertUnprocessable()
	samlAdminAssertValidationError(t, broken, "saml.idp_certificates")
}

// TestSamlAdminApiAProviderCannotBeEnabledWithoutMetadataOrCertificates ports
// SamlAdminApiTest::testAProviderCannotBeEnabledWithoutMetadataOrCertificates.
func TestSamlAdminApiAProviderCannotBeEnabledWithoutMetadataOrCertificates(t *testing.T) {
	client, _, h := samlAdminTenant(t)
	_, token := h.Admin(t, "Ada", "ada@example.com")

	res := samlAdminCreate(t, client, tenancytest.HostA, token, map[string]any{
		"saml": map[string]any{"metadata_url": nil},
	})
	res.AssertUnprocessable()
	samlAdminAssertValidationError(t, res, "enabled")

	disabled := samlAdminCreate(t, client, tenancytest.HostA, token, map[string]any{
		"saml":    map[string]any{"metadata_url": nil},
		"enabled": false,
	})
	disabled.AssertCreated()
}

// --- the SHA-1 opt-in -----------------------------------------------------------

// TestSamlAdminApiTheSha1OptInIsAuditedWithAWarning ports
// SamlAdminApiTest::testTheSha1OptInIsAuditedWithAWarning.
func TestSamlAdminApiTheSha1OptInIsAuditedWithAWarning(t *testing.T) {
	client, a, h := samlAdminTenant(t)
	_, token := h.Admin(t, "Ada", "ada@example.com")

	created := samlAdminCreate(t, client, tenancytest.HostA, token, map[string]any{
		"saml": map[string]any{"allow_sha1": true},
	})
	created.AssertCreated()

	createdData := created.JSON[adminProviderData]().Data
	createdSaml, _ := createdData["saml"].(map[string]any)
	if createdSaml["allow_sha1"] != true {
		t.Errorf("the allow_sha1 = %v, want true", createdSaml["allow_sha1"])
	}

	row := logoutFirstAudit(t, client, a, "saml.sha1_changed")
	if row.Data == nil {
		t.Fatal("the saml.sha1_changed audit row carries no data")
	}
	if allowed, _ := row.Data.V["allowed"].(bool); !allowed {
		t.Error("the audit allowed is not true")
	}
	if warning, _ := row.Data.V["warning"].(string); !strings.Contains(warning, "SHA-1") {
		t.Errorf("the audit warning = %q, want it to mention SHA-1", warning)
	}

	id, _ := createdData["id"].(string)
	update := client.Do(apiRequest(http.MethodPut, adminProviderBase+"/"+id, tenancytest.HostA, token, map[string]any{
		"saml": map[string]any{"allow_sha1": false},
	}))
	update.AssertOK()

	if count := len(logoutAuditRows(t, client, a, "saml.sha1_changed")); count != 2 {
		t.Errorf("the saml.sha1_changed audit rows = %d, want 2", count)
	}

	provider := samlAdminProviderBySlug(t, client, a, "acme-saml")
	if provider.SAML != nil && provider.SAML.V["allow_sha1"] != false {
		t.Errorf("the stored allow_sha1 = %v, want false", provider.SAML.V["allow_sha1"])
	}
}

// --- the update rules -----------------------------------------------------------

// TestSamlAdminApiUpdatingKeepsWhatIsNotSentAndReplacesCertificatesWhenSent
// ports SamlAdminApiTest::
// testUpdatingKeepsWhatIsNotSentAndReplacesCertificatesWhenSent.
func TestSamlAdminApiUpdatingKeepsWhatIsNotSentAndReplacesCertificatesWhenSent(t *testing.T) {
	client, a, h := samlAdminTenant(t)
	_, token := h.Admin(t, "Ada", "ada@example.com")

	created := samlAdminCreate(t, client, tenancytest.HostA, token, nil)
	created.AssertCreated()
	id, _ := created.JSON[adminProviderData]().Data["id"].(string)

	next := identitytest.SamlPair("idp-next")
	update := client.Do(apiRequest(http.MethodPut, adminProviderBase+"/"+id, tenancytest.HostA, token, map[string]any{
		"name": "Renamed",
		"saml": map[string]any{
			"idp_certificates": []string{next.Cert},
			"attribute_map":    map[string]any{"email": "urn:mail"},
		},
	}))
	update.AssertOK()

	data := update.JSON[adminProviderData]().Data
	if data["name"] != "Renamed" {
		t.Errorf("the name = %v, want Renamed", data["name"])
	}

	saml, _ := data["saml"].(map[string]any)
	if saml == nil {
		t.Fatalf("the saml section = %v, want an object", data["saml"])
	}
	if saml["entity_id"] != identitytest.SamlEntityID {
		t.Errorf("the entity_id = %v, want the imported one (kept)", saml["entity_id"])
	}
	if saml["sso_url"] != identitytest.SamlSSOURL {
		t.Errorf("the sso_url = %v, want the imported one (kept)", saml["sso_url"])
	}

	certs, _ := saml["idp_certificates"].([]any)
	if len(certs) != 1 {
		t.Fatalf("the idp_certificates = %v, want one (the replacement)", saml["idp_certificates"])
	}
	cert, _ := certs[0].(map[string]any)
	wantFingerprint := identity.SamlFingerprint(identitytest.CertBody(next.Cert))
	if cert["fingerprint"] != wantFingerprint {
		t.Errorf("the certificate fingerprint = %v, want %q", cert["fingerprint"], wantFingerprint)
	}

	attributeMap, _ := saml["attribute_map"].(map[string]any)
	if attributeMap["email"] != "urn:mail" {
		t.Errorf("the attribute_map = %v, want the submitted one", saml["attribute_map"])
	}

	// the import at creation and the replacement
	if count := len(logoutAuditRows(t, client, a, "saml.certs_changed")); count != 2 {
		t.Errorf("the saml.certs_changed audit rows = %d, want 2", count)
	}
}

// TestSamlAdminApiTheProtocolIsFixedAfterCreation ports
// SamlAdminApiTest::testTheProtocolIsFixedAfterCreation.
func TestSamlAdminApiTheProtocolIsFixedAfterCreation(t *testing.T) {
	client, _, h := samlAdminTenant(t)
	_, token := h.Admin(t, "Ada", "ada@example.com")

	created := samlAdminCreate(t, client, tenancytest.HostA, token, nil)
	created.AssertCreated()
	id, _ := created.JSON[adminProviderData]().Data["id"].(string)

	update := client.Do(apiRequest(http.MethodPut, adminProviderBase+"/"+id, tenancytest.HostA, token, map[string]any{
		"protocol": "oidc",
		"name":     "x",
	}))
	update.AssertOK()

	data := update.JSON[adminProviderData]().Data
	if data["protocol"] != "saml" {
		t.Errorf("the protocol = %v, want saml (fixed after creation)", data["protocol"])
	}
}

// --- the key rotation -----------------------------------------------------------

// TestSamlAdminApiTheNextServiceProviderKeyIsPreparedPublishedAndThenPromoted
// ports SamlAdminApiTest::
// testTheNextServiceProviderKeyIsPreparedPublishedAndThenPromoted.
func TestSamlAdminApiTheNextServiceProviderKeyIsPreparedPublishedAndThenPromoted(t *testing.T) {
	client, a, h := samlAdminTenant(t)
	_, token := h.Admin(t, "Ada", "ada@example.com")

	created := samlAdminCreate(t, client, tenancytest.HostA, token, nil)
	created.AssertCreated()
	createdData := created.JSON[adminProviderData]().Data
	id, _ := createdData["id"].(string)
	createdSaml, _ := createdData["saml"].(map[string]any)
	createdSP, _ := createdSaml["sp"].(map[string]any)
	current := createdSP["certificate_fingerprint"]

	prepared := client.Do(apiRequest(http.MethodPost, adminProviderBase+"/"+id+"/sp-keys/rotate", tenancytest.HostA, token, map[string]any{"step": "prepare"}))
	prepared.AssertOK()
	preparedData := prepared.JSON[adminProviderData]().Data
	if preparedData["step"] != "prepare" {
		t.Errorf("the rotate step = %v, want prepare", preparedData["step"])
	}
	preparedFingerprint := preparedData["fingerprint"]

	shown := client.Do(apiRequest(http.MethodGet, adminProviderBase+"/"+id, tenancytest.HostA, token, nil))
	shown.AssertOK()
	shownSaml, _ := shown.JSON[adminProviderData]().Data["saml"].(map[string]any)
	shownSP, _ := shownSaml["sp"].(map[string]any)
	if shownSP["certificate_fingerprint"] != current {
		t.Errorf("the current fingerprint = %v, want it unchanged (%v)", shownSP["certificate_fingerprint"], current)
	}
	if shownSP["next_certificate_fingerprint"] != preparedFingerprint {
		t.Errorf("the next fingerprint = %v, want the prepared one (%v)", shownSP["next_certificate_fingerprint"], preparedFingerprint)
	}
	if current == preparedFingerprint {
		t.Error("the prepared fingerprint equals the current one, want a different key")
	}

	// The prepared certificate is published in the SP metadata next to the
	// current one.
	provider := samlAdminProviderBySlug(t, client, a, "acme-saml")
	if provider.SAMLSPNextCert == nil {
		t.Fatal("the provider carries no next certificate")
	}
	nextCertBody := identitytest.CertBody(*provider.SAMLSPNextCert)
	metadata := client.Do(apiRequest(http.MethodGet, "/api/identity/saml/acme-saml/metadata", tenancytest.HostA, "", nil))
	metadata.AssertOK()
	if !strings.Contains(metadata.Body, nextCertBody) {
		t.Error("the SP metadata does not carry the next certificate")
	}

	promoted := client.Do(apiRequest(http.MethodPost, adminProviderBase+"/"+id+"/sp-keys/rotate", tenancytest.HostA, token, map[string]any{"step": "promote"}))
	promoted.AssertOK()

	after := client.Do(apiRequest(http.MethodGet, adminProviderBase+"/"+id, tenancytest.HostA, token, nil))
	after.AssertOK()
	afterSaml, _ := after.JSON[adminProviderData]().Data["saml"].(map[string]any)
	afterSP, _ := afterSaml["sp"].(map[string]any)
	if afterSP["certificate_fingerprint"] != preparedFingerprint {
		t.Errorf("the current fingerprint = %v, want the promoted one (%v)", afterSP["certificate_fingerprint"], preparedFingerprint)
	}
	if afterSP["next_certificate_fingerprint"] != nil {
		t.Errorf("the next fingerprint = %v, want null after the promotion", afterSP["next_certificate_fingerprint"])
	}

	if count := len(logoutAuditRows(t, client, a, "saml.sp_keys_rotated")); count != 2 {
		t.Errorf("the saml.sp_keys_rotated audit rows = %d, want 2", count)
	}

	// A second promote, an unknown step and a missing step all answer 422.
	secondPromote := client.Do(apiRequest(http.MethodPost, adminProviderBase+"/"+id+"/sp-keys/rotate", tenancytest.HostA, token, map[string]any{"step": "promote"}))
	secondPromote.AssertUnprocessable()

	otherStep := client.Do(apiRequest(http.MethodPost, adminProviderBase+"/"+id+"/sp-keys/rotate", tenancytest.HostA, token, map[string]any{"step": "other"}))
	otherStep.AssertUnprocessable()

	noStep := client.Do(apiRequest(http.MethodPost, adminProviderBase+"/"+id+"/sp-keys/rotate", tenancytest.HostA, token, map[string]any{}))
	noStep.AssertUnprocessable()
}

// TestSamlAdminApiOnlySamlProvidersHaveServiceProviderKeys ports
// SamlAdminApiTest::testOnlySamlProvidersHaveServiceProviderKeys.
func TestSamlAdminApiOnlySamlProvidersHaveServiceProviderKeys(t *testing.T) {
	client, _, h := samlAdminTenant(t)
	_, token := h.Admin(t, "Ada", "ada@example.com")

	oidc := h.Provider(t, nil)

	res := client.Do(apiRequest(http.MethodPost, adminProviderBase+"/"+oidc.ID.String()+"/sp-keys/rotate", tenancytest.HostA, token, map[string]any{"step": "prepare"}))
	res.AssertUnprocessable()
}

// --- the metadata refresh through the API ---------------------------------------

// TestSamlAdminApiRefreshingTheMetadataThroughTheApi ports
// SamlAdminApiTest::testRefreshingTheMetadataThroughTheApi.
func TestSamlAdminApiRefreshingTheMetadataThroughTheApi(t *testing.T) {
	client, _, h := samlAdminTenant(t)
	_, token := h.Admin(t, "Ada", "ada@example.com")

	created := samlAdminCreate(t, client, tenancytest.HostA, token, nil)
	created.AssertCreated()
	id, _ := created.JSON[adminProviderData]().Data["id"].(string)

	// The IdP adds a second certificate.
	twoCerts := h.SamlIdP.Metadata([]string{h.SamlIdP.Signing.Cert, identitytest.SamlPair("idp-next").Cert}, "", true)
	h.SamlIdP.MetadataBody = &twoCerts

	refresh := client.Do(apiRequest(http.MethodPost, adminProviderBase+"/"+id+"/metadata/refresh", tenancytest.HostA, token, nil))
	refresh.AssertOK()
	refreshData := refresh.JSON[adminProviderData]().Data
	if refreshData["status"] != "updated" {
		t.Errorf("the refresh status = %v, want updated", refreshData["status"])
	}
	if added, _ := refreshData["added"].([]any); len(added) != 1 {
		t.Errorf("the refresh added = %v, want one certificate", refreshData["added"])
	}

	shown := client.Do(apiRequest(http.MethodGet, adminProviderBase+"/"+id, tenancytest.HostA, token, nil))
	shown.AssertOK()
	shownSaml, _ := shown.JSON[adminProviderData]().Data["saml"].(map[string]any)
	if certs, _ := shownSaml["idp_certificates"].([]any); len(certs) != 2 {
		t.Errorf("the stored idp_certificates = %v, want two", shownSaml["idp_certificates"])
	}

	// A new entity id needs the administrator's explicit say.
	newEntity := h.SamlIdP.Metadata(nil, "https://new.example.test/idp", true)
	h.SamlIdP.MetadataBody = &newEntity

	blocked := client.Do(apiRequest(http.MethodPost, adminProviderBase+"/"+id+"/metadata/refresh", tenancytest.HostA, token, nil))
	blocked.AssertOK()
	blockedData := blocked.JSON[adminProviderData]().Data
	if blockedData["status"] != "attention" {
		t.Errorf("the refresh status = %v, want attention", blockedData["status"])
	}
	if blockedData["reason"] != "entity_id_changed" {
		t.Errorf("the refresh reason = %v, want entity_id_changed", blockedData["reason"])
	}

	accepted := client.Do(apiRequest(http.MethodPost, adminProviderBase+"/"+id+"/metadata/refresh", tenancytest.HostA, token, map[string]any{"accept_changes": true}))
	accepted.AssertOK()
	acceptedData := accepted.JSON[adminProviderData]().Data
	if acceptedData["status"] != "updated" {
		t.Errorf("the refresh status = %v, want updated", acceptedData["status"])
	}

	final := client.Do(apiRequest(http.MethodGet, adminProviderBase+"/"+id, tenancytest.HostA, token, nil))
	final.AssertOK()
	finalSaml, _ := final.JSON[adminProviderData]().Data["saml"].(map[string]any)
	if finalSaml["entity_id"] != "https://new.example.test/idp" {
		t.Errorf("the entity_id = %v, want the new one", finalSaml["entity_id"])
	}
}

// TestSamlAdminApiRefreshNeedsASamlProviderWithAMetadataUrl ports
// SamlAdminApiTest::testRefreshNeedsASamlProviderWithAMetadataUrl.
func TestSamlAdminApiRefreshNeedsASamlProviderWithAMetadataUrl(t *testing.T) {
	client, _, h := samlAdminTenant(t)
	_, token := h.Admin(t, "Ada", "ada@example.com")

	oidc := h.Provider(t, nil)
	manual := samlAdminCreate(t, client, tenancytest.HostA, token, map[string]any{
		"slug": "manual",
		"saml": map[string]any{
			"metadata_url": nil,
			"metadata_xml": h.SamlIdP.Metadata(nil, "", true),
		},
	})
	manual.AssertCreated()
	manualID, _ := manual.JSON[adminProviderData]().Data["id"].(string)

	oidcRes := client.Do(apiRequest(http.MethodPost, adminProviderBase+"/"+oidc.ID.String()+"/metadata/refresh", tenancytest.HostA, token, nil))
	oidcRes.AssertUnprocessable()

	manualRes := client.Do(apiRequest(http.MethodPost, adminProviderBase+"/"+manualID+"/metadata/refresh", tenancytest.HostA, token, nil))
	manualRes.AssertUnprocessable()
}

// TestSamlAdminApiMetadataRefreshAndKeyRotationNeedThePermission ports
// SamlAdminApiTest::testMetadataRefreshAndKeyRotationNeedThePermission.
func TestSamlAdminApiMetadataRefreshAndKeyRotationNeedThePermission(t *testing.T) {
	client, a, h := samlAdminTenant(t)
	_, adminToken := h.Admin(t, "Ada", "ada@example.com")
	_, studentToken := h.Student(t, "Sam", "sam@a.test")

	created := samlAdminCreate(t, client, tenancytest.HostA, adminToken, nil)
	created.AssertCreated()
	id, _ := created.JSON[adminProviderData]().Data["id"].(string)

	refresh := client.Do(apiRequest(http.MethodPost, adminProviderBase+"/"+id+"/metadata/refresh", tenancytest.HostA, studentToken, nil))
	refresh.AssertForbidden()

	rotate := client.Do(apiRequest(http.MethodPost, adminProviderBase+"/"+id+"/sp-keys/rotate", tenancytest.HostA, studentToken, map[string]any{"step": "prepare"}))
	rotate.AssertForbidden()

	provider := samlAdminProviderBySlug(t, client, a, "acme-saml")
	if provider.SAMLSPNextKey != nil {
		t.Error("the denied rotation stored a next key, want none")
	}
}