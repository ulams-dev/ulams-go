package identity_test

import (
	"bytes"
	"compress/flate"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"math/big"
	"strings"
	"testing"
	"time"

	"app/identity"
	"app/tests"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
)

// This file ports tests/Unit/SamlSettingsTest.php: the settings the library is
// configured with, the URLs, and the checks that run before it. The PHP reads
// the settings from a nested array; the Go port reads a typed struct.

// The fake identity provider's well-known URLs, the PHP FakeSamlIdp constants.
const (
	fakeIdpEntityID    = "https://idp.example.test/saml/metadata"
	fakeIdpSSOURL      = "https://idp.example.test/saml/sso"
	fakeIdpSLOURL      = "https://idp.example.test/saml/slo"
	fakeIdpMetadataURL = "https://idp.example.test/saml/metadata"
)

// fakeKeyPair is a generated RSA key pair and self-signed certificate, the Go
// counterpart of the PHP FakeSamlIdp::pair return array.
type fakeKeyPair struct {
	key  string
	cert string
}

// fakePair generates an RSA key pair and a self-signed certificate valid for
// ten years, the Go counterpart of FakeSamlIdp::pair.
func fakePair(t *testing.T, name string, bits int) fakeKeyPair {
	t.Helper()

	privateKey, err := rsa.GenerateKey(rand.Reader, bits)
	if err != nil {
		t.Fatalf("could not generate the RSA key: %v", err)
	}

	template := x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: name + ".example.test"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().AddDate(10, 0, 0),
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment | x509.KeyUsageCertSign,
		IsCA:         true,
	}
	der, err := x509.CreateCertificate(rand.Reader, &template, &template, &privateKey.PublicKey, privateKey)
	if err != nil {
		t.Fatalf("could not create the certificate: %v", err)
	}

	return fakeKeyPair{
		key: string(pem.EncodeToMemory(&pem.Block{
			Type:  "RSA PRIVATE KEY",
			Bytes: x509.MarshalPKCS1PrivateKey(privateKey),
		})),
		cert: string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})),
	}
}

// samlProvider builds an enabled SAML provider that trusts the fake identity
// provider's certificate, the Go counterpart of the TestCase::samlProvider
// helper.
func samlProvider(t *testing.T) *identity.IdentityProvider {
	t.Helper()

	spPair := fakePair(t, "sp-0", 2048)
	idpPair := fakePair(t, "idp", 2048)
	certBody := identity.SamlCertBody(idpPair.cert)

	return &identity.IdentityProvider{
		Slug:         "acme-saml",
		Name:         "Acme SAML",
		Protocol:     identity.ProtocolSAML,
		Enabled:      true,
		EmailDomains: &db.JSON[[]string]{V: []string{"example.com"}},
		TrustEmail:   true,
		JitEnabled:   true,
		DefaultRole:  "student",
		SAML: &db.JSON[map[string]any]{V: map[string]any{
			"entity_id":                 fakeIdpEntityID,
			"sso_url":                   fakeIdpSSOURL,
			"slo_url":                   fakeIdpSLOURL,
			"metadata_url":              fakeIdpMetadataURL,
			"name_id_format":            nil,
			"want_encrypted_assertions": false,
			"allow_sha1":                false,
		}},
		SAMLIDPCerts: &db.JSON[[]map[string]any]{V: []map[string]any{{
			"pem":         certBody,
			"fingerprint": identity.SamlFingerprint(certBody),
		}}},
		SAMLSPKey:  &crypt.Encrypted[string]{Value: spPair.key},
		SAMLSPCert: &spPair.cert,
	}
}

// gzdeflate compresses s with raw deflate, the PHP gzdeflate.
func gzdeflate(t *testing.T, s string) string {
	t.Helper()

	var buf bytes.Buffer
	writer, err := flate.NewWriter(&buf, flate.DefaultCompression)
	if err != nil {
		t.Fatalf("deflate writer: %v", err)
	}
	if _, err := writer.Write([]byte(s)); err != nil {
		t.Fatalf("deflate: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("deflate close: %v", err)
	}

	return buf.String()
}

// chunkSplit splits s into lines of chunkLen characters, the PHP chunk_split.
func chunkSplit(s string, chunkLen int) string {
	var builder strings.Builder
	for i := 0; i < len(s); i += chunkLen {
		end := min(i+chunkLen, len(s))
		builder.WriteString(s[i:end])
		builder.WriteString("\n")
	}

	return builder.String()
}

// samlReason answers the reason of a SamlException, or the empty string when
// err is nil.
func samlReason(err error) string {
	var samlErr *identity.SamlException
	if errors.As(err, &samlErr) {
		return samlErr.Reason
	}
	if err == nil {
		return ""
	}

	return "unexpected: " + err.Error()
}

// TestSamlSettingsTheSecurityPostureIsStrict ports
// SamlSettingsTest::testTheSecurityPostureIsStrict.
func TestSamlSettingsTheSecurityPostureIsStrict(t *testing.T) {
	provider := samlProvider(t)
	settings := identity.SettingsArray(provider, identity.NewSamlContext("https", "api.academy.test", 443), false, false)

	if !settings.Strict {
		t.Error("strict = false, want true")
	}
	security := settings.Security
	if !security.WantAssertionsSigned {
		t.Error("wantAssertionsSigned = false, want true")
	}
	if !security.WantXMLValidation {
		t.Error("wantXMLValidation = false, want true")
	}
	if !security.RejectUnsolicitedResponsesWithInResponseTo {
		t.Error("rejectUnsolicitedResponsesWithInResponseTo = false, want true")
	}
	if !security.DestinationStrictlyMatches {
		t.Error("destinationStrictlyMatches = false, want true")
	}
	if security.RelaxDestinationValidation {
		t.Error("relaxDestinationValidation = true, want false")
	}
	if security.AllowRepeatAttributeName {
		t.Error("allowRepeatAttributeName = true, want false")
	}
	if !security.AuthnRequestsSigned {
		t.Error("authnRequestsSigned = false, want true")
	}
	if !security.LogoutRequestSigned {
		t.Error("logoutRequestSigned = false, want true")
	}
	if !security.LogoutResponseSigned {
		t.Error("logoutResponseSigned = false, want true")
	}
	if security.WantAssertionsEncrypted {
		t.Error("wantAssertionsEncrypted = true, want false")
	}
	if security.SignatureAlgorithm != "http://www.w3.org/2001/04/xmldsig-more#rsa-sha256" {
		t.Errorf("signatureAlgorithm = %q, want the RSA-SHA256 URI", security.SignatureAlgorithm)
	}
	if security.DigestAlgorithm != "http://www.w3.org/2001/04/xmlenc#sha256" {
		t.Errorf("digestAlgorithm = %q, want the SHA-256 URI", security.DigestAlgorithm)
	}
}

// TestSamlSettingsTheUrlsDeriveFromTheTenantHostAndPort ports
// SamlSettingsTest::testTheUrlsDeriveFromTheTenantHostAndPort.
func TestSamlSettingsTheUrlsDeriveFromTheTenantHostAndPort(t *testing.T) {
	provider := samlProvider(t)

	https := identity.SettingsArray(provider, identity.NewSamlContext("https", "api.academy.test", 443), false, false)
	dev := identity.SettingsArray(provider, identity.NewSamlContext("http", "ulams.test", 18000), false, false)

	if want := "https://api.academy.test/api/identity/saml/acme-saml/metadata"; https.SP.EntityID != want {
		t.Errorf("entityId = %q, want %q", https.SP.EntityID, want)
	}
	if want := "https://api.academy.test/api/identity/saml/acme-saml/acs"; https.SP.AssertionConsumerService.URL != want {
		t.Errorf("ACS URL = %q, want %q", https.SP.AssertionConsumerService.URL, want)
	}
	if want := "http://ulams.test:18000/api/identity/saml/acme-saml/slo"; dev.SP.SingleLogoutService.URL != want {
		t.Errorf("SLO URL = %q, want %q", dev.SP.SingleLogoutService.URL, want)
	}
}

// TestSamlSettingsOnlyThisProvidersCertificatesAreTrustedAndTheEncryptionFlagFollowsTheProvider
// ports SamlSettingsTest::
// testOnlyThisProvidersCertificatesAreTrustedAndTheEncryptionFlagFollowsTheProvider.
func TestSamlSettingsOnlyThisProvidersCertificatesAreTrustedAndTheEncryptionFlagFollowsTheProvider(t *testing.T) {
	provider := samlProvider(t)
	provider.SAML.V["want_encrypted_assertions"] = true

	settings := identity.SettingsArray(provider, identity.NewSamlContext("https", "a.test", 443), false, false)

	expectedCert := provider.SAMLIDPCerts.V[0]["pem"].(string)
	if len(settings.IdP.X509CertMulti.Signing) != 1 || settings.IdP.X509CertMulti.Signing[0] != expectedCert {
		t.Errorf("signing certificates = %v, want [%s]", settings.IdP.X509CertMulti.Signing, expectedCert)
	}
	if settings.IdP.EntityID != fakeIdpEntityID {
		t.Errorf("IdP entityId = %q, want %q", settings.IdP.EntityID, fakeIdpEntityID)
	}
	if !settings.Security.WantAssertionsEncrypted {
		t.Error("wantAssertionsEncrypted = false, want true")
	}
	if settings.SP.X509CertNew != nil {
		t.Errorf("x509certNew = %q, want it absent", *settings.SP.X509CertNew)
	}
}

// TestSamlSettingsASettingsFailureIsAFixedReasonNotALibraryMessage ports
// SamlSettingsTest::testASettingsFailureIsAFixedReasonNotALibraryMessage.
func TestSamlSettingsASettingsFailureIsAFixedReasonNotALibraryMessage(t *testing.T) {
	provider := samlProvider(t)
	provider.SAMLIDPCerts = &db.JSON[[]map[string]any]{V: []map[string]any{}}

	_, err := identity.Settings(context.Background(), provider, identity.NewSamlContext("https", "a.test", 443), false, false)
	if got := samlReason(err); got != identity.SamlMisconfigured {
		t.Errorf("settings() reason = %q, want misconfigured", got)
	}
}

// TestSamlSettingsTheLibraryStateIsSetForOneCallAndRestored ports
// SamlSettingsTest::testTheLibraryStateIsSetForOneCallAndRestored. The PHP
// swaps and restores $_SERVER and the library statics; the Go port carries the
// current URL on the context, so the caller's context is unchanged afterwards.
func TestSamlSettingsTheLibraryStateIsSetForOneCallAndRestored(t *testing.T) {
	outer := context.Background()
	ctx := identity.NewSamlContext("https", "api.academy.test", 8443)

	var insideURL string
	err := ctx.Run(outer, "/api/identity/saml/x/acs", func(inner context.Context) error {
		insideURL = identity.CurrentURL(inner)

		return nil
	})
	if err != nil {
		t.Fatalf("run: %v", err)
	}

	if want := "https://api.academy.test:8443/api/identity/saml/x/acs"; insideURL != want {
		t.Errorf("inside CurrentURL = %q, want %q", insideURL, want)
	}
	if got := identity.CurrentURL(outer); got != "" {
		t.Errorf("after run CurrentURL = %q, want it restored to empty", got)
	}
}

// TestSamlSettingsTheContextRestoresTheStateWhenTheCallThrows ports
// SamlSettingsTest::testTheContextRestoresTheStateWhenTheCallThrows.
func TestSamlSettingsTheContextRestoresTheStateWhenTheCallThrows(t *testing.T) {
	outer := context.Background()
	ctx := identity.NewSamlContext("https", "a.test", 443)

	err := ctx.Run(outer, "/inside", func(inner context.Context) error {
		return errors.New("boom")
	})
	if err == nil {
		t.Fatal("expected the call's error to propagate")
	}
	if got := identity.CurrentURL(outer); got != "" {
		t.Errorf("after run CurrentURL = %q, want it restored to empty", got)
	}
}

// TestSamlSettingsDecodeEnforcesSizeEncodingAndNoDoctype ports
// SamlSettingsTest::testDecodeEnforcesSizeEncodingAndNoDoctype.
func TestSamlSettingsDecodeEnforcesSizeEncodingAndNoDoctype(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	reason := func(input *string, inflate bool) string {
		_, err := identity.SamlDecode(ctx, input, inflate)

		return samlReason(err)
	}

	valid := base64.StdEncoding.EncodeToString([]byte("<a/>"))
	if got := reason(&valid, false); got != "" {
		t.Errorf("decode(base64(<a/>)) = %q, want nil", got)
	}
	if got := reason(nil, false); got != identity.SamlBadEncoding {
		t.Errorf("decode(nil) = %q, want bad_encoding", got)
	}
	empty := ""
	if got := reason(&empty, false); got != identity.SamlBadEncoding {
		t.Errorf("decode('') = %q, want bad_encoding", got)
	}
	stars := "***"
	if got := reason(&stars, false); got != identity.SamlBadEncoding {
		t.Errorf("decode('***') = %q, want bad_encoding", got)
	}
	large := strings.Repeat("A", 262145)
	if got := reason(&large, false); got != identity.SamlTooLarge {
		t.Errorf("decode(262145 A) = %q, want too_large", got)
	}
	doctype := base64.StdEncoding.EncodeToString([]byte("<!DOCTYPE a><a/>"))
	if got := reason(&doctype, false); got != identity.SamlDoctype {
		t.Errorf("decode(base64(<!DOCTYPE a><a/>)) = %q, want doctype", got)
	}
	lowerDoctype := base64.StdEncoding.EncodeToString([]byte("<a><!doctype x></a>"))
	if got := reason(&lowerDoctype, false); got != identity.SamlDoctype {
		t.Errorf("decode(base64(<a><!doctype x></a>)) = %q, want doctype", got)
	}
	entity := base64.StdEncoding.EncodeToString([]byte("<!ENTITY x \"y\"><a/>"))
	if got := reason(&entity, false); got != identity.SamlDoctype {
		t.Errorf("decode(base64(<!ENTITY x \"y\"><a/>)) = %q, want doctype", got)
	}
	deflated := base64.StdEncoding.EncodeToString([]byte(gzdeflate(t, "<a/>")))
	if got := reason(&deflated, true); got != "" {
		t.Errorf("decode(base64(gzdeflate(<a/>)), true) = %q, want nil", got)
	}
	deflatedDoctype := base64.StdEncoding.EncodeToString([]byte(gzdeflate(t, "<!DOCTYPE a><a/>")))
	if got := reason(&deflatedDoctype, true); got != identity.SamlDoctype {
		t.Errorf("decode(base64(gzdeflate(<!DOCTYPE a><a/>)), true) = %q, want doctype", got)
	}
}

// TestSamlSettingsADeflateBombIsCutOff ports
// SamlSettingsTest::testADeflateBombIsCutOff.
func TestSamlSettingsADeflateBombIsCutOff(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	bomb := base64.StdEncoding.EncodeToString([]byte(gzdeflate(t, strings.Repeat("A", 5*1024*1024))))
	if len(bomb) >= 262144 {
		t.Fatalf("the bomb is %d characters, want under 262144", len(bomb))
	}

	_, err := identity.SamlDecode(ctx, &bomb, true)
	if got := samlReason(err); got != identity.SamlBadEncoding {
		t.Errorf("decode(bomb, true) = %q, want bad_encoding", got)
	}
}

// TestSamlSettingsCertificateParsingGivesFingerprintAndRefusesWeakOrBroken
// ports SamlSettingsTest::
// testCertificateParsingGivesFingerprintAndRefusesWeakOrBrokenCertificates.
func TestSamlSettingsCertificateParsingGivesFingerprintAndRefusesWeakOrBroken(t *testing.T) {
	pair := fakePair(t, "idp", 2048)
	cert, err := identity.IdpCertificate(pair.cert)
	if err != nil {
		t.Fatalf("IdpCertificate: %v", err)
	}

	certBody := identity.SamlCertBody(pair.cert)
	der, err := base64.StdEncoding.DecodeString(certBody)
	if err != nil {
		t.Fatalf("base64 decode: %v", err)
	}
	sum := sha256.Sum256(der)
	wantFingerprint := hex.EncodeToString(sum[:])
	if cert.Fingerprint != wantFingerprint {
		t.Errorf("fingerprint = %q, want %q", cert.Fingerprint, wantFingerprint)
	}

	pemForm := "-----BEGIN CERTIFICATE-----\n" + chunkSplit(certBody, 64) + "-----END CERTIFICATE-----"
	if fp := identity.SamlFingerprint(pemForm); fp != cert.Fingerprint {
		t.Errorf("SamlFingerprint(PEM form) = %q, want %q", fp, cert.Fingerprint)
	}
	if cert.NotAfter == nil {
		t.Error("NotAfter = nil, want a value")
	}

	for _, bad := range []string{"", "garbage", "AAAA"} {
		_, err := identity.IdpCertificate(bad)
		if got := samlReason(err); got != identity.SamlCertificateInvalid {
			t.Errorf("IdpCertificate(%q) = %q, want certificate_invalid", bad, got)
		}
	}

	weakPair := fakePair(t, "weak", 1024)
	_, err = identity.IdpCertificate(weakPair.cert)
	if got := samlReason(err); got != identity.SamlCertificateWeak {
		t.Errorf("IdpCertificate(1024-bit) = %q, want certificate_weak", got)
	}
}