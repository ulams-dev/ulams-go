package identity_test

// This file ports the PHP SamlMetadataRefreshTest
// (api/packages/identity/tests/Feature/SamlMetadataRefreshTest.php): the IdP
// metadata refresh policy (plan 4.3, question 5). New signing certificates are
// added by themselves; removing the last trusted certificate, a new entity id
// or a certificate set unrelated to the trusted one need an administrator. The
// refresh runs through the provider service directly, the IdP HTTP is faked in
// memory by the harness, and the two console commands are run through the test
// client.

import (
	"context"
	"sort"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/eventtest"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/identity"
	identitytest "app/identity/testing"
	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
)

// refreshFingerprint answers the SHA-256 fingerprint of a named key pair's
// certificate, the PHP SamlMetadataRefreshTest::fingerprint.
func refreshFingerprint(name string) string {
	return identity.SamlFingerprint(identity.SamlCertBody(identitytest.SamlPair(name).Cert))
}

// refreshSorted answers the sorted fingerprints of the named key pairs, the
// PHP SamlMetadataRefreshTest::sorted.
func refreshSorted(names ...string) []string {
	fingerprints := make([]string, 0, len(names))
	for _, name := range names {
		fingerprints = append(fingerprints, refreshFingerprint(name))
	}
	sort.Strings(fingerprints)

	return fingerprints
}

// refreshFingerprintsOf reloads provider and answers its stored certificate
// fingerprints sorted, the PHP SamlMetadataRefreshTest::fingerprints.
func refreshFingerprintsOf(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, provider *identity.IdentityProvider) []string {
	t.Helper()

	fingerprints := adminCertFingerprints(adminReloadProvider(t, client, tenant, provider.ID))
	sort.Strings(fingerprints)

	return fingerprints
}

// refreshServe makes the fake identity provider serve the metadata document
// carrying the named key pairs' certificates, the PHP
// SamlMetadataRefreshTest::serve.
func refreshServe(h *identitytest.Harness, names []string, entity string, withSlo bool) {
	certificates := make([]string, 0, len(names))
	for _, name := range names {
		certificates = append(certificates, identitytest.SamlPair(name).Cert)
	}

	body := h.SamlIdP.Metadata(certificates, entity, withSlo)
	h.SamlIdP.MetadataBody = &body
}

// refreshCall reloads provider and runs the metadata refresh, the PHP
// SamlMetadataRefreshTest::refresh.
func refreshCall(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, provider *identity.IdentityProvider, accept bool, actor string) *identity.MetadataRefreshResult {
	t.Helper()

	var result *identity.MetadataRefreshResult
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		fresh, err := model.Find[identity.IdentityProvider](ctx, provider.ID)
		if err != nil {
			return err
		}

		result, err = identity.RefreshMetadata(ctx, &fresh, accept, actor)

		return err
	}); err != nil {
		t.Fatalf("refreshing the metadata: %v", err)
	}

	return result
}

// refreshAuditStringSlice answers a string list stored in an audit row's data.
func refreshAuditStringSlice(data map[string]any, key string) []string {
	out := []string{}
	if list, ok := data[key].([]any); ok {
		for _, item := range list {
			if text, ok := item.(string); ok {
				out = append(out, text)
			}
		}
	}

	return out
}

// refreshAuditBool answers a boolean stored in an audit row's data.
func refreshAuditBool(data map[string]any, key string) bool {
	value, _ := data[key].(bool)

	return value
}

// refreshSamlProvider creates a SAML provider in the tenant that trusts the
// fake identity provider's certificate, the PHP samlProvider() helper for the
// slug and enabled values the harness helper does not carry.
func refreshSamlProvider(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, h *identitytest.Harness, slug string, enabled bool) *identity.IdentityProvider {
	t.Helper()

	spPair := identitytest.SamlPair("sp-0")
	certBody := identitytest.CertBody(h.SamlIdP.Signing.Cert)
	provider := &identity.IdentityProvider{
		Slug:         slug,
		Name:         "SAML " + slug,
		Protocol:     identity.ProtocolSAML,
		Enabled:      enabled,
		EmailDomains: &db.JSON[[]string]{V: []string{"example.com"}},
		TrustEmail:   true,
		JitEnabled:   true,
		DefaultRole:  "student",
		SAML: &db.JSON[map[string]any]{V: map[string]any{
			"entity_id":                 identitytest.SamlEntityID,
			"sso_url":                   identitytest.SamlSSOURL,
			"slo_url":                   identitytest.SamlSLOURL,
			"metadata_url":              identitytest.SamlMetadataURL,
			"name_id_format":            nil,
			"want_encrypted_assertions": false,
			"allow_sha1":                false,
		}},
		SAMLIDPCerts: &db.JSON[[]map[string]any]{V: []map[string]any{{
			"pem":         certBody,
			"fingerprint": identity.SamlFingerprint(certBody),
			"source":      "metadata",
		}}},
		SAMLSPKey:  &crypt.Encrypted[string]{Value: spPair.Key},
		SAMLSPCert: &spPair.Cert,
	}

	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		return model.Create(ctx, provider)
	}); err != nil {
		t.Fatalf("creating the %s provider: %v", slug, err)
	}

	return provider
}

// refreshTenant prepares a tenant for the metadata refresh tests. It is
// samlTenant without the pre-created acme-saml provider, so each test creates
// the provider it needs with the configuration under test.
func refreshTenant(t *testing.T) (*laraveltest.Client, tenancy.Tenant, *identitytest.Harness) {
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

// --- the refresh policy ---------------------------------------------------------

// TestSamlMetadataRefreshNothingChangesWhenTheMetadataIsTheSame ports
// SamlMetadataRefreshTest::testNothingChangesWhenTheMetadataIsTheSame.
func TestSamlMetadataRefreshNothingChangesWhenTheMetadataIsTheSame(t *testing.T) {
	client, a, h := refreshTenant(t)
	provider := h.SamlProvider(t, nil)
	refreshServe(h, []string{"idp"}, identitytest.SamlEntityID, true)

	result := refreshCall(t, client, a, provider, false, "system")

	if result.Status != "unchanged" {
		t.Errorf("the refresh status = %q, want unchanged", result.Status)
	}
	if count := len(logoutAuditRows(t, client, a, "saml.metadata_refreshed")); count != 0 {
		t.Errorf("the saml.metadata_refreshed audit rows = %d, want 0", count)
	}
	if adminReloadProvider(t, client, a, provider.ID).MetadataRefreshedAt == nil {
		t.Error("the provider's metadata_refreshed_at is null, want it set")
	}
}

// TestSamlMetadataRefreshANewCertificateIsAddedNextToTheOldOne ports
// SamlMetadataRefreshTest::testANewCertificateIsAddedNextToTheOldOne.
func TestSamlMetadataRefreshANewCertificateIsAddedNextToTheOldOne(t *testing.T) {
	client, a, h := refreshTenant(t)
	provider := h.SamlProvider(t, nil)
	refreshServe(h, []string{"idp", "idp-next"}, identitytest.SamlEntityID, true)

	result := refreshCall(t, client, a, provider, false, "system")

	if result.Status != "updated" {
		t.Errorf("the refresh status = %q, want updated", result.Status)
	}
	if len(result.Added) != 1 || result.Added[0] != refreshFingerprint("idp-next") {
		t.Errorf("the refresh added = %v, want [%s]", result.Added, refreshFingerprint("idp-next"))
	}
	want := refreshSorted("idp", "idp-next")
	if got := refreshFingerprintsOf(t, client, a, provider); len(got) != 2 ||
		got[0] != want[0] || got[1] != want[1] {
		t.Errorf("the stored fingerprints = %v, want the sorted idp and idp-next", got)
	}

	row := logoutFirstAudit(t, client, a, "saml.metadata_refreshed")
	if row.Data == nil {
		t.Fatal("the saml.metadata_refreshed audit row carries no data")
	}
	if via, _ := row.Data.V["via"].(string); via != "daily_refresh" {
		t.Errorf("the audit via = %q, want daily_refresh", via)
	}
	if added := refreshAuditStringSlice(row.Data.V, "added"); len(added) != 1 || added[0] != refreshFingerprint("idp-next") {
		t.Errorf("the audit added = %v, want [%s]", added, refreshFingerprint("idp-next"))
	}
}

// TestSamlMetadataRefreshAResponseSignedWithTheNewCertificateWorksAfterTheRefresh
// ports SamlMetadataRefreshTest::testAResponseSignedWithTheNewCertificateWorksAfterTheRefresh.
func TestSamlMetadataRefreshAResponseSignedWithTheNewCertificateWorksAfterTheRefresh(t *testing.T) {
	client, a, h := refreshTenant(t)
	provider := h.SamlProvider(t, nil)
	refreshServe(h, []string{"idp", "idp-next"}, identitytest.SamlEntityID, true)

	refreshCall(t, client, a, provider, false, "system")

	found := false
	for _, fingerprint := range refreshFingerprintsOf(t, client, a, provider) {
		if fingerprint == refreshFingerprint("idp-next") {
			found = true

			break
		}
	}
	if !found {
		t.Errorf("the new certificate is not trusted after the refresh: %v", refreshFingerprintsOf(t, client, a, provider))
	}
}

// TestSamlMetadataRefreshACertificateTheIdpStoppedPublishingIsRemovedWhileAnotherTrustedOneStays
// ports SamlMetadataRefreshTest::testACertificateTheIdpStoppedPublishingIsRemovedWhileAnotherTrustedOneStays.
func TestSamlMetadataRefreshACertificateTheIdpStoppedPublishingIsRemovedWhileAnotherTrustedOneStays(t *testing.T) {
	client, a, h := refreshTenant(t)
	provider := h.SamlProvider(t, nil)
	refreshServe(h, []string{"idp", "idp-next"}, identitytest.SamlEntityID, true)
	refreshCall(t, client, a, provider, false, "system")

	// rotation done at the IdP: only the new one is published, the old one is
	// still trusted until now
	refreshServe(h, []string{"idp-next"}, identitytest.SamlEntityID, true)
	result := refreshCall(t, client, a, provider, false, "system")

	if result.Status != "updated" {
		t.Errorf("the refresh status = %q, want updated", result.Status)
	}
	if len(result.Removed) != 1 || result.Removed[0] != refreshFingerprint("idp") {
		t.Errorf("the refresh removed = %v, want [%s]", result.Removed, refreshFingerprint("idp"))
	}
	if got := refreshFingerprintsOf(t, client, a, provider); len(got) != 1 || got[0] != refreshFingerprint("idp-next") {
		t.Errorf("the stored fingerprints = %v, want only the new one", got)
	}
}

// TestSamlMetadataRefreshCertificatesUnrelatedToTheTrustedOnesAreAddedButNothingIsDroppedAndAnAdminIsToldToLook
// ports SamlMetadataRefreshTest::testCertificatesUnrelatedToTheTrustedOnesAreAddedButNothingIsDroppedAndAnAdminIsToldToLook.
func TestSamlMetadataRefreshCertificatesUnrelatedToTheTrustedOnesAreAddedButNothingIsDroppedAndAnAdminIsToldToLook(t *testing.T) {
	client, a, h := refreshTenant(t)
	dispatched := eventtest.New(client, eventtest.Only(identity.SamlMetadataNeedsAttention{}))

	provider := h.SamlProvider(t, nil)
	refreshServe(h, []string{"attacker"}, identitytest.SamlEntityID, true)

	result := refreshCall(t, client, a, provider, false, "system")

	if result.Status != "attention" {
		t.Errorf("the refresh status = %q, want attention", result.Status)
	}
	if result.Reason == nil || *result.Reason != "metadata_certificates_unrelated" {
		t.Errorf("the refresh reason = %v, want metadata_certificates_unrelated", result.Reason)
	}
	want := refreshSorted("attacker", "idp")
	if got := refreshFingerprintsOf(t, client, a, provider); len(got) != 2 ||
		got[0] != want[0] || got[1] != want[1] {
		t.Errorf("the stored fingerprints = %v, want the trusted certificate to stay next to the attacker's", got)
	}
	if reloaded := adminReloadProvider(t, client, a, provider.ID); reloaded.LastError == nil || *reloaded.LastError != "metadata_certificates_unrelated" {
		t.Errorf("the provider's last_error = %v, want metadata_certificates_unrelated", reloaded.LastError)
	}

	row := logoutFirstAudit(t, client, a, "saml.metadata_refreshed")
	if row.Data == nil {
		t.Fatal("the saml.metadata_refreshed audit row carries no data")
	}
	if !refreshAuditBool(row.Data.V, "no_overlap") {
		t.Error("the audit no_overlap is not true")
	}

	dispatched.AssertDispatched(func(e identity.SamlMetadataNeedsAttention) bool {
		return e.Slug == "acme-saml"
	})
}

// TestSamlMetadataRefreshAChangedEntityIdIsNotAppliedWithoutAnAdministrator
// ports SamlMetadataRefreshTest::testAChangedEntityIdIsNotAppliedWithoutAnAdministrator.
func TestSamlMetadataRefreshAChangedEntityIdIsNotAppliedWithoutAnAdministrator(t *testing.T) {
	client, a, h := refreshTenant(t)
	dispatched := eventtest.New(client, eventtest.Only(identity.SamlMetadataNeedsAttention{}))

	provider := h.SamlProvider(t, nil)
	refreshServe(h, []string{"idp", "idp-next"}, "https://evil.example.test/idp", true)

	result := refreshCall(t, client, a, provider, false, "system")

	if result.Status != "attention" {
		t.Errorf("the refresh status = %q, want attention", result.Status)
	}
	if result.Reason == nil || *result.Reason != "entity_id_changed" {
		t.Errorf("the refresh reason = %v, want entity_id_changed", result.Reason)
	}

	reloaded := adminReloadProvider(t, client, a, provider.ID)
	if reloaded.SAML == nil || reloaded.SAML.V["entity_id"] != identitytest.SamlEntityID {
		t.Errorf("the entity_id = %v, want the stored one (nothing of the new document is taken over)", reloaded.SAML.V["entity_id"])
	}
	if got := refreshFingerprintsOf(t, client, a, provider); len(got) != 1 || got[0] != refreshFingerprint("idp") {
		t.Errorf("the stored fingerprints = %v, want only the trusted one", got)
	}
	if reloaded.LastError == nil || *reloaded.LastError != "metadata_entity_id_changed" {
		t.Errorf("the provider's last_error = %v, want metadata_entity_id_changed", reloaded.LastError)
	}

	if count := len(logoutAuditRows(t, client, a, "saml.metadata_attention")); count != 1 {
		t.Errorf("the saml.metadata_attention audit rows = %d, want 1", count)
	}

	dispatched.AssertDispatched[identity.SamlMetadataNeedsAttention]()
}

// TestSamlMetadataRefreshAnAdministratorCanAcceptANewEntityIdAndANewCertificateSet
// ports SamlMetadataRefreshTest::testAnAdministratorCanAcceptANewEntityIdAndANewCertificateSet.
func TestSamlMetadataRefreshAnAdministratorCanAcceptANewEntityIdAndANewCertificateSet(t *testing.T) {
	client, a, h := refreshTenant(t)
	provider := h.SamlProvider(t, nil)
	refreshServe(h, []string{"idp-next"}, "https://new.example.test/idp", true)

	result := refreshCall(t, client, a, provider, true, "user")

	if result.Status != "updated" {
		t.Errorf("the refresh status = %q, want updated", result.Status)
	}

	reloaded := adminReloadProvider(t, client, a, provider.ID)
	if reloaded.SAML == nil || reloaded.SAML.V["entity_id"] != "https://new.example.test/idp" {
		t.Errorf("the entity_id = %v, want the new one", reloaded.SAML.V["entity_id"])
	}
	if got := refreshFingerprintsOf(t, client, a, provider); len(got) != 1 || got[0] != refreshFingerprint("idp-next") {
		t.Errorf("the stored fingerprints = %v, want only the new certificate", got)
	}

	row := logoutFirstAudit(t, client, a, "saml.metadata_refreshed")
	if row.Data == nil {
		t.Fatal("the saml.metadata_refreshed audit row carries no data")
	}
	if via, _ := row.Data.V["via"].(string); via != "admin" {
		t.Errorf("the audit via = %q, want admin", via)
	}
	if !refreshAuditBool(row.Data.V, "entity_changed") {
		t.Error("the audit entity_changed is not true")
	}
}

// TestSamlMetadataRefreshTheLastTrustedCertificateIsNeverRemovedByInvalidMetadata
// ports SamlMetadataRefreshTest::testTheLastTrustedCertificateIsNeverRemovedByInvalidMetadata.
func TestSamlMetadataRefreshTheLastTrustedCertificateIsNeverRemovedByInvalidMetadata(t *testing.T) {
	client, a, h := refreshTenant(t)
	provider := h.SamlProvider(t, nil)

	// metadata without any signing certificate
	h.SamlIdP.MetadataBody = strPtrLogout(`<?xml version="1.0"?><md:EntityDescriptor xmlns:md="urn:oasis:names:tc:SAML:2.0:metadata" entityID="` +
		identitytest.SamlEntityID + `"><md:IDPSSODescriptor protocolSupportEnumeration="urn:oasis:names:tc:SAML:2.0:protocol">` +
		`<md:SingleSignOnService Binding="urn:oasis:names:tc:SAML:2.0:bindings:HTTP-Redirect" Location="` + identitytest.SamlSSOURL + `"/>` +
		`</md:IDPSSODescriptor></md:EntityDescriptor>`)

	result := refreshCall(t, client, a, provider, false, "system")

	if result.Status != "failed" {
		t.Errorf("the refresh status = %q, want failed", result.Status)
	}
	if got := refreshFingerprintsOf(t, client, a, provider); len(got) != 1 || got[0] != refreshFingerprint("idp") {
		t.Errorf("the stored fingerprints = %v, want the trusted certificate to stay", got)
	}
	if reloaded := adminReloadProvider(t, client, a, provider.ID); reloaded.LastError == nil || *reloaded.LastError != "metadata_metadata_invalid" {
		t.Errorf("the provider's last_error = %v, want metadata_metadata_invalid", reloaded.LastError)
	}
}

// TestSamlMetadataRefreshAnUnreachableMetadataUrlChangesNothingAndIsRecorded
// ports SamlMetadataRefreshTest::testAnUnreachableMetadataUrlChangesNothingAndIsRecorded.
func TestSamlMetadataRefreshAnUnreachableMetadataUrlChangesNothingAndIsRecorded(t *testing.T) {
	client, a, h := refreshTenant(t)
	provider := h.SamlProvider(t, nil)
	h.SamlIdP.MetadataStatus = 500

	result := refreshCall(t, client, a, provider, false, "system")

	if result.Status != "failed" {
		t.Errorf("the refresh status = %q, want failed", result.Status)
	}
	if result.Reason == nil || *result.Reason != "metadata_unreachable" {
		t.Errorf("the refresh reason = %v, want metadata_unreachable", result.Reason)
	}
	if got := refreshFingerprintsOf(t, client, a, provider); len(got) != 1 || got[0] != refreshFingerprint("idp") {
		t.Errorf("the stored fingerprints = %v, want the trusted certificate to stay", got)
	}
	if count := len(logoutAuditRows(t, client, a, "saml.metadata_failed")); count != 1 {
		t.Errorf("the saml.metadata_failed audit rows = %d, want 1", count)
	}
}

// TestSamlMetadataRefreshMetadataWithADoctypeIsNotParsed ports
// SamlMetadataRefreshTest::testMetadataWithADoctypeIsNotParsed.
func TestSamlMetadataRefreshMetadataWithADoctypeIsNotParsed(t *testing.T) {
	client, a, h := refreshTenant(t)
	provider := h.SamlProvider(t, nil)
	h.SamlIdP.MetadataBody = strPtrLogout(`<?xml version="1.0"?><!DOCTYPE x [<!ENTITY e SYSTEM "file:///etc/passwd">]>` +
		h.SamlIdP.Metadata(nil, identitytest.SamlEntityID, true))

	result := refreshCall(t, client, a, provider, false, "system")

	if result.Status != "failed" {
		t.Errorf("the refresh status = %q, want failed", result.Status)
	}
}

// TestSamlMetadataRefreshAChangedSignOnUrlIsFollowed ports
// SamlMetadataRefreshTest::testAChangedSignOnUrlIsFollowed.
func TestSamlMetadataRefreshAChangedSignOnUrlIsFollowed(t *testing.T) {
	client, a, h := refreshTenant(t)
	provider := h.SamlProvider(t, map[string]any{"sso_url": "https://old.example.test/sso"})
	refreshServe(h, []string{"idp"}, identitytest.SamlEntityID, true)

	result := refreshCall(t, client, a, provider, false, "system")

	if result.Status != "updated" {
		t.Errorf("the refresh status = %q, want updated", result.Status)
	}
	reloaded := adminReloadProvider(t, client, a, provider.ID)
	if reloaded.SAML == nil || reloaded.SAML.V["sso_url"] != identitytest.SamlSSOURL {
		t.Errorf("the sso_url = %v, want %q", reloaded.SAML.V["sso_url"], identitytest.SamlSSOURL)
	}
}

// --- the console commands --------------------------------------------------------

// TestSamlMetadataRefreshTheCommandRefreshesEnabledSamlProvidersOnly ports
// SamlMetadataRefreshTest::testTheCommandRefreshesEnabledSamlProvidersOnly.
func TestSamlMetadataRefreshTheCommandRefreshesEnabledSamlProvidersOnly(t *testing.T) {
	client, a, h := refreshTenant(t)

	h.SamlProvider(t, nil)
	refreshSamlProvider(t, client, a, h, "off", false)
	h.ProviderWith(t, "oidc-one", nil)
	refreshServe(h, []string{"idp", "idp-next"}, identitytest.SamlEntityID, true)

	client.Command("identity:refresh-metadata").
		AssertSuccessful().
		AssertOutputContains("acme-saml: updated")

	if count := len(logoutAuditRows(t, client, a, "saml.metadata_refreshed")); count != 1 {
		t.Errorf("the saml.metadata_refreshed audit rows = %d, want 1 (only the enabled SAML provider)", count)
	}
}

// TestSamlMetadataRefreshTheCommandFailsWhenAProviderNeedsAttention ports
// SamlMetadataRefreshTest::testTheCommandFailsWhenAProviderNeedsAttention.
func TestSamlMetadataRefreshTheCommandFailsWhenAProviderNeedsAttention(t *testing.T) {
	client, _, h := refreshTenant(t)

	h.SamlProvider(t, nil)
	refreshServe(h, []string{"idp"}, "https://evil.example.test/idp", true)

	client.Command("identity:refresh-metadata").
		AssertFailed().
		AssertOutputContains("entity_id_changed")
}

// TestSamlMetadataRefreshThePruneCommandDropsOldReplayRecordsAndSessions ports
// SamlMetadataRefreshTest::testThePruneCommandDropsOldReplayRecordsAndSessions.
func TestSamlMetadataRefreshThePruneCommandDropsOldReplayRecordsAndSessions(t *testing.T) {
	client, a, h := refreshTenant(t)
	provider := h.SamlProvider(t, nil)

	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		expired := identity.SamlReplay{
			ProviderID: provider.ID,
			IDHash:     logoutSha256Hex("old"),
			ExpiresAt:  time.Now().Add(-24 * time.Hour),
		}
		if err := model.Create(ctx, &expired); err != nil {
			return err
		}

		fresh := identity.SamlReplay{
			ProviderID: provider.ID,
			IDHash:     logoutSha256Hex("new"),
			ExpiresAt:  time.Now().Add(5 * time.Minute),
		}

		return model.Create(ctx, &fresh)
	}); err != nil {
		t.Fatalf("creating the replay records: %v", err)
	}

	client.Command("identity:prune").AssertSuccessful()

	var hashes []string
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		replays, err := model.Query[identity.SamlReplay]().Get(ctx)
		if err != nil {
			return err
		}
		for _, replay := range replays {
			hashes = append(hashes, replay.IDHash)
		}

		return nil
	}); err != nil {
		t.Fatalf("reading the replay records: %v", err)
	}

	if len(hashes) != 1 || hashes[0] != logoutSha256Hex("new") {
		t.Errorf("the remaining replay records = %v, want only the fresh one", hashes)
	}
}