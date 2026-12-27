package identity_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/identity"
	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
)

// This file ports the provider-service unit-level behaviour the task can prove
// without the full stack: the metadata refresh policy (unchanged, a new
// certificate added, an unpublished certificate removed while a trusted one
// stays) and the service provider key rotation prepare/promote. The feature
// tests (SamlLogoutTest, SamlMetadataRefreshTest, SamlAdminApiTest) are ported
// in task 101426.

// idpMetadataXML builds a SAML identity provider metadata document that trusts
// the given certificates and answers the SSO URL, the Go counterpart of the
// PHP test metadata fixtures.
func idpMetadataXML(entityID, ssoURL string, certPEMs []string) string {
	var keyDescriptors strings.Builder
	for _, pem := range certPEMs {
		body := identity.SamlCertBody(pem)
		keyDescriptors.WriteString(`<KeyDescriptor use="signing"><KeyInfo xmlns="http://www.w3.org/2000/09/xmldsig#"><X509Data><X509Certificate>` +
			body +
			`</X509Certificate></X509Data></KeyInfo></KeyDescriptor>`)
	}

	return `<?xml version="1.0" encoding="UTF-8"?><EntityDescriptor xmlns="urn:oasis:names:tc:SAML:2.0:metadata" entityID="` +
		entityID +
		`"><IDPSSODescriptor protocolSupportEnumeration="urn:oasis:names:tc:SAML:2.0:protocol">` +
		keyDescriptors.String() +
		`<SingleSignOnService Binding="urn:oasis:names:tc:SAML:2.0:bindings:HTTP-Redirect" Location="` +
		ssoURL +
		`"/></IDPSSODescriptor></EntityDescriptor>`
}

// mockSamlMetadataFetch makes FetchIdPMetadata answer the url with the xml.
func mockSamlMetadataFetch(t *testing.T, url, xml string) {
	t.Helper()

	transport := &fakeTransport{responses: map[string]string{url: xml}}
	identity.SetSamlHttpClientFactory(func(ctx context.Context) *http.Client {
		return &http.Client{Transport: transport}
	})
	t.Cleanup(func() { identity.SetSamlHttpClientFactory(nil) })
}

// refreshProvider creates a SAML provider that trusts the given certificates
// and points at the fake IdP metadata URL.
func refreshProvider(ctx context.Context, t *testing.T, certPEMs []string) *identity.IdentityProvider {
	t.Helper()

	certs := make([]map[string]any, 0, len(certPEMs))
	for _, pem := range certPEMs {
		body := identity.SamlCertBody(pem)
		certs = append(certs, map[string]any{"pem": body, "fingerprint": identity.SamlFingerprint(body)})
	}

	provider := &identity.IdentityProvider{
		Slug:         "acme-saml",
		Name:         "Acme SAML",
		Protocol:     identity.ProtocolSAML,
		SAML: &db.JSON[map[string]any]{V: map[string]any{
			"entity_id":    fakeIdpEntityID,
			"sso_url":      fakeIdpSSOURL,
			"metadata_url": fakeIdpMetadataURL,
		}},
		SAMLIDPCerts: &db.JSON[[]map[string]any]{V: certs},
	}
	if err := model.Create(ctx, provider); err != nil {
		t.Fatalf("creating the provider: %v", err)
	}

	return provider
}

// storedFingerprints answers the fingerprints of the provider's stored IdP
// certificates, re-read from the database.
func storedFingerprints(ctx context.Context, t *testing.T, provider *identity.IdentityProvider) []string {
	t.Helper()

	got, err := model.Find[identity.IdentityProvider](ctx, provider.ID)
	if err != nil {
		t.Fatalf("re-reading the provider: %v", err)
	}
	if got.SAMLIDPCerts == nil {
		return nil
	}

	fingerprints := make([]string, 0, len(got.SAMLIDPCerts.V))
	for _, cert := range got.SAMLIDPCerts.V {
		if fingerprint, ok := cert["fingerprint"].(string); ok {
			fingerprints = append(fingerprints, fingerprint)
		}
	}

	return fingerprints
}

// TestProviderServiceMetadataRefreshUnchanged proves the metadata refresh
// policy when the IdP metadata still lists exactly the trusted certificates:
// the refresh changes nothing and answers unchanged.
func TestProviderServiceMetadataRefreshUnchanged(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	idpPair := fakePair(t, "idp", 2048)
	fingerprint := identity.SamlFingerprint(identity.SamlCertBody(idpPair.cert))

	err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		provider := refreshProvider(ctx, t, []string{idpPair.cert})
		mockSamlMetadataFetch(t, fakeIdpMetadataURL, idpMetadataXML(fakeIdpEntityID, fakeIdpSSOURL, []string{idpPair.cert}))

		result, err := identity.RefreshMetadata(ctx, provider, false, "system")
		if err != nil {
			return err
		}

		if result.Status != "unchanged" {
			t.Errorf("RefreshMetadata status = %q, want unchanged", result.Status)
		}
		if len(result.Added) != 0 || len(result.Removed) != 0 {
			t.Errorf("RefreshMetadata added = %v, removed = %v, want both empty", result.Added, result.Removed)
		}
		if got := storedFingerprints(ctx, t, provider); len(got) != 1 || got[0] != fingerprint {
			t.Errorf("stored fingerprints = %v, want [%s]", got, fingerprint)
		}

		return nil
	})
	if err != nil {
		t.Fatalf("metadata refresh unchanged: %v", err)
	}
}

// TestProviderServiceMetadataRefreshAddsNewCertificate proves the metadata
// refresh policy when the IdP metadata lists a certificate the provider does
// not trust yet: the refresh adds it by itself and answers updated.
func TestProviderServiceMetadataRefreshAddsNewCertificate(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	idpPair := fakePair(t, "idp", 2048)
	newPair := fakePair(t, "idp-new", 2048)
	storedFingerprint := identity.SamlFingerprint(identity.SamlCertBody(idpPair.cert))
	newFingerprint := identity.SamlFingerprint(identity.SamlCertBody(newPair.cert))

	err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		provider := refreshProvider(ctx, t, []string{idpPair.cert})
		mockSamlMetadataFetch(t, fakeIdpMetadataURL, idpMetadataXML(fakeIdpEntityID, fakeIdpSSOURL, []string{idpPair.cert, newPair.cert}))

		result, err := identity.RefreshMetadata(ctx, provider, false, "system")
		if err != nil {
			return err
		}

		if result.Status != "updated" {
			t.Errorf("RefreshMetadata status = %q, want updated", result.Status)
		}
		if len(result.Added) != 1 || result.Added[0] != newFingerprint {
			t.Errorf("RefreshMetadata added = %v, want [%s]", result.Added, newFingerprint)
		}
		if len(result.Removed) != 0 {
			t.Errorf("RefreshMetadata removed = %v, want empty", result.Removed)
		}
		got := storedFingerprints(ctx, t, provider)
		if len(got) != 2 {
			t.Fatalf("stored fingerprints = %v, want two", got)
		}
		if !contains(got, storedFingerprint) || !contains(got, newFingerprint) {
			t.Errorf("stored fingerprints = %v, want [%s %s]", got, storedFingerprint, newFingerprint)
		}

		return nil
	})
	if err != nil {
		t.Fatalf("metadata refresh adds: %v", err)
	}
}

// TestProviderServiceMetadataRefreshRemovesUnpublishedCertificate proves the
// metadata refresh policy when the IdP metadata no longer lists one trusted
// certificate while another stays: the refresh removes the unpublished one and
// keeps the trusted one, answering updated.
func TestProviderServiceMetadataRefreshRemovesUnpublishedCertificate(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	stayingPair := fakePair(t, "idp-stay", 2048)
	leavingPair := fakePair(t, "idp-leave", 2048)
	stayingFingerprint := identity.SamlFingerprint(identity.SamlCertBody(stayingPair.cert))
	leavingFingerprint := identity.SamlFingerprint(identity.SamlCertBody(leavingPair.cert))

	err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		provider := refreshProvider(ctx, t, []string{stayingPair.cert, leavingPair.cert})
		// the new metadata lists only the staying certificate
		mockSamlMetadataFetch(t, fakeIdpMetadataURL, idpMetadataXML(fakeIdpEntityID, fakeIdpSSOURL, []string{stayingPair.cert}))

		result, err := identity.RefreshMetadata(ctx, provider, false, "system")
		if err != nil {
			return err
		}

		if result.Status != "updated" {
			t.Errorf("RefreshMetadata status = %q, want updated", result.Status)
		}
		if len(result.Removed) != 1 || result.Removed[0] != leavingFingerprint {
			t.Errorf("RefreshMetadata removed = %v, want [%s]", result.Removed, leavingFingerprint)
		}
		if len(result.Added) != 0 {
			t.Errorf("RefreshMetadata added = %v, want empty", result.Added)
		}
		got := storedFingerprints(ctx, t, provider)
		if len(got) != 1 || got[0] != stayingFingerprint {
			t.Errorf("stored fingerprints = %v, want [%s]", got, stayingFingerprint)
		}

		return nil
	})
	if err != nil {
		t.Fatalf("metadata refresh removes: %v", err)
	}
}

// TestProviderServiceRotateSpKeysPrepareAndPromote proves the service provider
// key rotation: prepare generates a next key pair and publishes it beside the
// current one, promote makes it the current pair and clears the next one.
func TestProviderServiceRotateSpKeysPrepareAndPromote(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		provider := &identity.IdentityProvider{
			Slug:     "acme-saml",
			Name:     "Acme SAML",
			Protocol: identity.ProtocolSAML,
			SAML:     &db.JSON[map[string]any]{V: map[string]any{"entity_id": fakeIdpEntityID}},
		}
		if err := model.Create(ctx, provider); err != nil {
			return err
		}

		// prepare: a next key pair is generated and published beside the current one
		prepared, err := identity.RotateSpKeys(ctx, provider, "prepare")
		if err != nil {
			return err
		}
		if prepared.Step != "prepare" {
			t.Errorf("RotateSpKeys prepare step = %q, want prepare", prepared.Step)
		}
		if prepared.Fingerprint == "" {
			t.Error("RotateSpKeys prepare answered an empty fingerprint")
		}
		if provider.SAMLSPNextKey == nil || provider.SAMLSPNextKey.Value == "" {
			t.Error("RotateSpKeys prepare did not store the next key")
		}
		if provider.SAMLSPNextCert == nil || *provider.SAMLSPNextCert == "" {
			t.Error("RotateSpKeys prepare did not store the next certificate")
		}
		nextCert := *provider.SAMLSPNextCert
		nextKey := provider.SAMLSPNextKey.Value
		nextFingerprint := prepared.Fingerprint

		// promote: the next pair becomes the current one and the next is cleared
		promoted, err := identity.RotateSpKeys(ctx, provider, "promote")
		if err != nil {
			return err
		}
		if promoted.Step != "promote" {
			t.Errorf("RotateSpKeys promote step = %q, want promote", promoted.Step)
		}
		if promoted.Fingerprint != nextFingerprint {
			t.Errorf("RotateSpKeys promote fingerprint = %q, want %q", promoted.Fingerprint, nextFingerprint)
		}
		if provider.SAMLSPKey == nil || provider.SAMLSPKey.Value != nextKey {
			t.Error("RotateSpKeys promote did not activate the next key")
		}
		if provider.SAMLSPCert == nil || *provider.SAMLSPCert != nextCert {
			t.Error("RotateSpKeys promote did not activate the next certificate")
		}
		if provider.SAMLSPNextKey != nil {
			t.Error("RotateSpKeys promote did not clear the next key")
		}
		if provider.SAMLSPNextCert != nil {
			t.Error("RotateSpKeys promote did not clear the next certificate")
		}

		return nil
	})
	if err != nil {
		t.Fatalf("SP key rotation: %v", err)
	}
}

// contains answers whether a list holds a value.
func contains(values []string, value string) bool {
	for _, v := range values {
		if v == value {
			return true
		}
	}

	return false
}