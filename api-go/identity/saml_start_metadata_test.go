package identity_test

import (
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"testing"

	"github.com/beevik/etree"

	laravel "go.laravel.com"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/auth"
	"app/identity"
	identitytest "app/identity/testing"
	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
)

// This file ports tests/Feature/SamlStartAndMetadataTest.php: the SAML start
// redirect (the signed AuthnRequest and the login state), the start refusals,
// the provider list that offers both protocols, and the service provider
// metadata document. The IdP HTTP is faked in memory by the harness, so no
// test needs an external service.

// findByLocalName answers the first element in the tree whose tag (the local
// name, the namespace prefix stripped by the parser) equals name, or nil. The
// SAML metadata carries default namespaces and the AuthnRequest carries the
// saml/samlp prefixes; etree stores the local name in Tag either way, so
// matching on it reaches both, the Go counterpart of the PHP DOMXPath queries.
func findByLocalName(root *etree.Element, name string) *etree.Element {
	if root.Tag == name {
		return root
	}
	for _, child := range root.ChildElements() {
		if found := findByLocalName(child, name); found != nil {
			return found
		}
	}

	return nil
}

// findAllByLocalName answers every element in the tree whose tag equals name,
// in document order.
func findAllByLocalName(root *etree.Element, name string) []*etree.Element {
	var found []*etree.Element
	if root.Tag == name {
		found = append(found, root)
	}
	for _, child := range root.ChildElements() {
		found = append(found, findAllByLocalName(child, name)...)
	}

	return found
}

// equalUnsorted answers whether a and b hold the same values regardless of
// order, the PHP assertEqualsCanonicalizing for lists.
func equalUnsorted(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}

	ac := append([]string{}, a...)
	bc := append([]string{}, b...)
	sort.Strings(ac)
	sort.Strings(bc)
	for i := range ac {
		if ac[i] != bc[i] {
			return false
		}
	}

	return true
}

// pemBody strips the PEM armour of any PEM block and joins the base64 body,
// the PHP FakeSamlIdp::certBody for any PEM type.
func pemBody(pemStr string) string {
	var b strings.Builder
	for _, line := range strings.Split(pemStr, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "-----") {
			continue
		}
		b.WriteString(line)
	}

	return b.String()
}

// samlProviderSpec carries the column overrides of the SAML provider a test
// creates. The zero value is the harness's SamlProvider default: slug
// "acme-saml", name "Acme SAML", enabled, trusting the fake IdP's certificate.
type samlProviderSpec struct {
	slug     string
	name     string
	disabled bool
	noCerts  bool
	nextCert string
	nextKey  string
}

// newSamlProvider creates an SAML provider in tenant that trusts the fake SAML
// identity provider's certificate, the Go counterpart of the PHP
// TestCase::samlProvider with column overrides. The spec's zero value is the
// harness default.
func newSamlProvider(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, h *identitytest.Harness, spec samlProviderSpec) *identity.IdentityProvider {
	t.Helper()

	slug := spec.slug
	if slug == "" {
		slug = "acme-saml"
	}
	name := spec.name
	if name == "" {
		name = "Acme SAML"
	}

	spPair := identitytest.SamlPair("sp-0")
	saml := map[string]any{
		"entity_id":                 identitytest.SamlEntityID,
		"sso_url":                   identitytest.SamlSSOURL,
		"slo_url":                   identitytest.SamlSLOURL,
		"metadata_url":              identitytest.SamlMetadataURL,
		"name_id_format":            nil,
		"want_encrypted_assertions": false,
		"allow_sha1":                false,
	}

	certs := []map[string]any{}
	if !spec.noCerts {
		certBody := identitytest.CertBody(h.SamlIdP.Signing.Cert)
		certs = append(certs, map[string]any{
			"pem":         certBody,
			"fingerprint": identity.SamlFingerprint(certBody),
			"source":      "metadata",
		})
	}

	provider := &identity.IdentityProvider{
		Slug:         slug,
		Name:         name,
		Protocol:     identity.ProtocolSAML,
		Enabled:      !spec.disabled,
		EmailDomains: &db.JSON[[]string]{V: []string{"example.com"}},
		TrustEmail:   true,
		JitEnabled:   true,
		DefaultRole:  "student",
		SAML:         &db.JSON[map[string]any]{V: saml},
		SAMLIDPCerts: &db.JSON[[]map[string]any]{V: certs},
		SAMLSPKey:    &crypt.Encrypted[string]{Value: spPair.Key},
		SAMLSPCert:   &spPair.Cert,
	}
	if spec.nextCert != "" {
		provider.SAMLSPNextCert = &spec.nextCert
	}
	if spec.nextKey != "" {
		provider.SAMLSPNextKey = &crypt.Encrypted[string]{Value: spec.nextKey}
	}

	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		return model.Create(ctx, provider)
	}); err != nil {
		t.Fatalf("creating the SAML provider: %v", err)
	}

	return provider
}

// samlMetaTenant boots a tenant with the identity harness and no providers,
// the setUp of the PHP SAML start and metadata tests. Each test creates the
// providers it needs through newSamlProvider or the harness's ProviderWith.
func samlMetaTenant(t *testing.T) (*laraveltest.Client, tenancy.Tenant, *identitytest.Harness) {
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

// verifyAuthnSignature verifies the redirect binding signature of the start
// redirect with the provider's SP certificate, the PHP test's
// XMLSecurityKey::verifySignature. The signed string is the query without the
// Signature parameter — the exact bytes the service provider signed — and the
// algorithm the SigAlg names is RSA-SHA256.
func verifyAuthnSignature(t *testing.T, location string, provider *identity.IdentityProvider) bool {
	t.Helper()

	u, err := url.Parse(location)
	if err != nil {
		t.Fatalf("parsing the start redirect %q: %v", location, err)
	}

	// The signed string is the query without the Signature parameter: the
	// exact percent-encoded bytes the service provider signed.
	var signed []string
	for _, part := range strings.Split(u.RawQuery, "&") {
		if part == "" {
			continue
		}
		key, _, _ := strings.Cut(part, "=")
		if key == "Signature" {
			continue
		}
		signed = append(signed, part)
	}
	if len(signed) == 0 {
		return false
	}

	// The Signature value is percent-encoded in the query; decode it before
	// the base64 decode.
	sigParam := u.Query().Get("Signature")
	if sigParam == "" {
		return false
	}
	sig, err := base64.StdEncoding.DecodeString(sigParam)
	if err != nil {
		return false
	}

	block, _ := pem.Decode([]byte(*provider.SAMLSPCert))
	if block == nil {
		return false
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return false
	}
	rsaKey, ok := cert.PublicKey.(*rsa.PublicKey)
	if !ok {
		return false
	}

	digest := sha256.Sum256([]byte(strings.Join(signed, "&")))

	return rsa.VerifyPKCS1v15(rsaKey, crypto.SHA256, digest[:], sig) == nil
}

// TestSamlStartMetadataTheStartRedirectCarriesASignedAuthnRequestAndTheLoginState
// ports SamlStartAndMetadataTest::testTheStartRedirectCarriesASignedAuthnRequestAndTheLoginState.
func TestSamlStartMetadataTheStartRedirectCarriesASignedAuthnRequestAndTheLoginState(t *testing.T) {
	client, a, h := samlTenant(t)
	host := a.APIHost
	provider := findProviderBySlug(t, client, a, "acme-saml")

	h.OIDC.NewVerifier()
	started := h.OIDC.Start("acme-saml", nil, &host)
	started.AssertStatus(http.StatusFound)

	if cc := started.Header.Get("Cache-Control"); !strings.Contains(cc, "no-store") {
		t.Errorf("the Cache-Control = %q, want it to carry no-store", cc)
	}

	authn := h.SAML.AuthnRequestOf(started)

	doc := etree.NewDocument()
	if err := doc.ReadFromString(authn.XML); err != nil {
		t.Fatalf("parsing the AuthnRequest: %v", err)
	}
	request := findByLocalName(doc.Root(), "AuthnRequest")
	if request == nil {
		t.Fatal("the AuthnRequest carries no AuthnRequest element")
	}
	if got := request.SelectAttrValue("Destination", ""); got != identitytest.SamlSSOURL {
		t.Errorf("the Destination = %q, want %q", got, identitytest.SamlSSOURL)
	}
	if want := h.SAML.AcsUrl("acme-saml", &host); request.SelectAttrValue("AssertionConsumerServiceURL", "") != want {
		t.Errorf("the AssertionConsumerServiceURL = %q, want %q", request.SelectAttrValue("AssertionConsumerServiceURL", ""), want)
	}
	if got := request.SelectAttrValue("ProtocolBinding", ""); got != "urn:oasis:names:tc:SAML:2.0:bindings:HTTP-POST" {
		t.Errorf("the ProtocolBinding = %q, want the HTTP-POST binding", got)
	}
	issuer := findByLocalName(request, "Issuer")
	if issuer == nil {
		t.Fatal("the AuthnRequest carries no Issuer")
	}
	if want := h.SAML.SpEntityId("acme-saml", &host); issuer.Text() != want {
		t.Errorf("the Issuer = %q, want %q", issuer.Text(), want)
	}
	if findByLocalName(request, "RequestedAuthnContext") != nil {
		t.Error("an authentication context is demanded of the IdP")
	}

	// The request is signed with the provider's SP key: the IdP can verify it
	// with the certificate in the metadata.
	params := authn.Params
	if got := params["SigAlg"]; got != "http://www.w3.org/2001/04/xmldsig-more#rsa-sha256" {
		t.Errorf("the SigAlg = %q, want the RSA-SHA256 URI", got)
	}
	if !verifyAuthnSignature(t, started.Header.Get("Location"), provider) {
		t.Error("the AuthnRequest signature does not verify with the SP certificate")
	}

	// The RelayState is the signed single-use state, holding the request id for
	// the ACS.
	var state auth.LoginHandoffState
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		state, err = model.Query[auth.LoginHandoffState]().First(ctx)
		return err
	}); err != nil {
		t.Fatalf("reading the login state: %v", err)
	}
	if state.Protocol != "saml" {
		t.Errorf("the state protocol = %q, want saml", state.Protocol)
	}
	if state.Provider != "acme-saml" {
		t.Errorf("the state provider = %q, want acme-saml", state.Provider)
	}
	if state.Data == nil {
		t.Fatal("the state carries no data")
	}
	if requestID, _ := state.Data.Value["request_id"].(string); requestID != authn.ID {
		t.Errorf("the state request_id = %q, want %q", requestID, authn.ID)
	}
	if state.ReturnTo != identitytest.ReturnTo {
		t.Errorf("the state return_to = %q, want %q", state.ReturnTo, identitytest.ReturnTo)
	}
}

// TestSamlStartMetadataTheStartRefusesWhatTheOidcStartRefuses ports
// SamlStartAndMetadataTest::testTheStartRefusesWhatTheOidcStartRefuses.
func TestSamlStartMetadataTheStartRefusesWhatTheOidcStartRefuses(t *testing.T) {
	client, a, h := samlTenant(t)
	host := a.APIHost

	h.OIDC.Start("acme-saml", map[string]string{"return_to": "https://evil.example.test/steal"}, &host).
		AssertStatus(http.StatusUnprocessableEntity)
	h.OIDC.Start("acme-saml", map[string]string{"challenge": "short"}, &host).
		AssertStatus(http.StatusUnprocessableEntity)

	// A missing challenge: the runner always carries one, so the request is
	// built by hand.
	client.Do(apiRequest(http.MethodGet,
		"/api/identity/sso/acme-saml/start?return_to="+url.QueryEscape(identitytest.ReturnTo),
		host, "", nil)).AssertStatus(http.StatusUnprocessableEntity)

	h.OIDC.Start("unknown", nil, &host).AssertStatus(http.StatusNotFound)

	if count := countLoginStates(t, client, a); count != 0 {
		t.Errorf("the login states = %d, want 0", count)
	}
}

// TestSamlStartMetadataADisabledProviderCannotStartASignIn ports
// SamlStartAndMetadataTest::testADisabledProviderCannotStartASignIn.
func TestSamlStartMetadataADisabledProviderCannotStartASignIn(t *testing.T) {
	client, a, h := samlMetaTenant(t)
	newSamlProvider(t, client, a, h, samlProviderSpec{disabled: true})
	host := a.APIHost

	h.OIDC.Start("acme-saml", nil, &host).AssertStatus(http.StatusNotFound)
}

// TestSamlStartMetadataAProviderWithoutCertificatesIsNotAvailableAndLeavesNoState
// ports SamlStartAndMetadataTest::
// testAProviderWithoutCertificatesIsNotAvailableAndLeavesNoState.
func TestSamlStartMetadataAProviderWithoutCertificatesIsNotAvailableAndLeavesNoState(t *testing.T) {
	client, a, h := samlMetaTenant(t)
	newSamlProvider(t, client, a, h, samlProviderSpec{noCerts: true})
	host := a.APIHost

	h.OIDC.Start("acme-saml", nil, &host).AssertStatus(http.StatusBadGateway)

	if count := countLoginStates(t, client, a); count != 0 {
		t.Errorf("the login states = %d, want 0", count)
	}
}

// TestSamlStartMetadataBothProtocolsAreOfferedOnTheLoginPage ports
// SamlStartAndMetadataTest::testBothProtocolsAreOfferedOnTheLoginPage.
func TestSamlStartMetadataBothProtocolsAreOfferedOnTheLoginPage(t *testing.T) {
	client, a, h := samlMetaTenant(t)

	h.ProviderWith(t, "oidc-one", func(p *identity.IdentityProvider) {
		p.Name = "A OIDC"
	})
	newSamlProvider(t, client, a, h, samlProviderSpec{name: "B SAML"})
	newSamlProvider(t, client, a, h, samlProviderSpec{slug: "off", name: "Off", disabled: true})

	res := client.Do(apiRequest(http.MethodGet, "/api/identity/providers", a.APIHost, "", nil))
	res.AssertOK()

	list := res.JSON[ssoProviderList]()
	if len(list.Data) != 2 {
		t.Fatalf("the provider list holds %d entries, want 2: %+v", len(list.Data), list.Data)
	}
	if list.Data[0].Slug != "oidc-one" || list.Data[0].Name != "A OIDC" || list.Data[0].Protocol != "oidc" {
		t.Errorf("the first provider = %+v, want the oidc-one provider", list.Data[0])
	}
	if list.Data[1].Slug != "acme-saml" || list.Data[1].Name != "B SAML" || list.Data[1].Protocol != "saml" {
		t.Errorf("the second provider = %+v, want the acme-saml provider", list.Data[1])
	}
}

// TestSamlStartMetadataTheMetadataDescribesTheServiceProvider ports
// SamlStartAndMetadataTest::testTheMetadataDescribesTheServiceProvider.
func TestSamlStartMetadataTheMetadataDescribesTheServiceProvider(t *testing.T) {
	client, a, h := samlTenant(t)
	provider := findProviderBySlug(t, client, a, "acme-saml")
	host := a.APIHost

	res := client.Do(apiRequest(http.MethodGet, "/api/identity/saml/acme-saml/metadata", host, "", nil))
	res.AssertOK()

	if ct := res.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/samlmetadata+xml") {
		t.Errorf("the Content-Type = %q, want it to start with application/samlmetadata+xml", ct)
	}

	doc := etree.NewDocument()
	if err := doc.ReadFromString(string(res.Body)); err != nil {
		t.Fatalf("parsing the metadata: %v", err)
	}
	ed := findByLocalName(doc.Root(), "EntityDescriptor")
	if ed == nil {
		t.Fatal("the metadata carries no EntityDescriptor")
	}
	if want := h.SAML.SpEntityId("acme-saml", &host); ed.SelectAttrValue("entityID", "") != want {
		t.Errorf("the entityID = %q, want %q (the metadata URL)", ed.SelectAttrValue("entityID", ""), want)
	}

	sp := findByLocalName(ed, "SPSSODescriptor")
	if sp == nil {
		t.Fatal("the metadata carries no SPSSODescriptor")
	}
	if got := sp.SelectAttrValue("AuthnRequestsSigned", ""); got != "true" {
		t.Errorf("AuthnRequestsSigned = %q, want true", got)
	}
	if got := sp.SelectAttrValue("WantAssertionsSigned", ""); got != "true" {
		t.Errorf("WantAssertionsSigned = %q, want true", got)
	}

	acs := findByLocalName(sp, "AssertionConsumerService")
	if acs == nil {
		t.Fatal("the SPSSODescriptor carries no AssertionConsumerService")
	}
	if want := h.SAML.AcsUrl("acme-saml", &host); acs.SelectAttrValue("Location", "") != want {
		t.Errorf("the ACS Location = %q, want %q", acs.SelectAttrValue("Location", ""), want)
	}
	if got := acs.SelectAttrValue("Binding", ""); got != "urn:oasis:names:tc:SAML:2.0:bindings:HTTP-POST" {
		t.Errorf("the ACS Binding = %q, want the HTTP-POST binding", got)
	}

	slo := findByLocalName(sp, "SingleLogoutService")
	if slo == nil {
		t.Fatal("the SPSSODescriptor carries no SingleLogoutService")
	}
	if want := h.SAML.SamlBase(&host) + "/api/identity/saml/acme-saml/slo"; slo.SelectAttrValue("Location", "") != want {
		t.Errorf("the SLO Location = %q, want %q", slo.SelectAttrValue("Location", ""), want)
	}

	// The SP certificate is published among the KeyDescriptors.
	var certs []string
	for _, kd := range findAllByLocalName(sp, "KeyDescriptor") {
		for _, cert := range findAllByLocalName(kd, "X509Certificate") {
			certs = append(certs, cert.Text())
		}
	}
	spCertBody := identitytest.CertBody(*provider.SAMLSPCert)
	published := false
	for _, c := range certs {
		if c == spCertBody {
			published = true
		}
	}
	if !published {
		t.Errorf("the metadata does not publish the SP certificate; it carries %d certificates", len(certs))
	}

	body := string(res.Body)
	if strings.Contains(body, "PRIVATE KEY") {
		t.Error("the metadata leaks the private key header")
	}
	if strings.Contains(body, pemBody(provider.SAMLSPKey.Value)) {
		t.Error("the metadata leaks the private key body")
	}
}

// TestSamlStartMetadataThePreparedNextCertificateIsPublishedNextToTheCurrentOne
// ports SamlStartAndMetadataTest::
// testThePreparedNextCertificateIsPublishedNextToTheCurrentOne.
func TestSamlStartMetadataThePreparedNextCertificateIsPublishedNextToTheCurrentOne(t *testing.T) {
	client, a, h := samlMetaTenant(t)
	next := identitytest.SamlPair("sp-1")
	newSamlProvider(t, client, a, h, samlProviderSpec{nextCert: next.Cert, nextKey: next.Key})
	host := a.APIHost

	res := client.Do(apiRequest(http.MethodGet, "/api/identity/saml/acme-saml/metadata", host, "", nil))
	res.AssertOK()

	body := string(res.Body)
	if !strings.Contains(body, identitytest.CertBody(next.Cert)) {
		t.Error("the metadata does not publish the next certificate")
	}
	if !strings.Contains(body, identitytest.CertBody(identitytest.SamlPair("sp-0").Cert)) {
		t.Error("the metadata does not publish the current certificate")
	}
	if strings.Contains(body, "PRIVATE KEY") {
		t.Error("the metadata leaks the private key header")
	}
}

// TestSamlStartMetadataTheCertificateIsOfferedForEncryptionOnlyWhenTheProviderWantsEncryptedAssertions
// ports SamlStartAndMetadataTest::
// testTheCertificateIsOfferedForEncryptionOnlyWhenTheProviderWantsEncryptedAssertions.
func TestSamlStartMetadataTheCertificateIsOfferedForEncryptionOnlyWhenTheProviderWantsEncryptedAssertions(t *testing.T) {
	client, a, _ := samlTenant(t)
	host := a.APIHost

	uses := func() []string {
		res := client.Do(apiRequest(http.MethodGet, "/api/identity/saml/acme-saml/metadata", host, "", nil))
		res.AssertOK()

		doc := etree.NewDocument()
		if err := doc.ReadFromString(string(res.Body)); err != nil {
			t.Fatalf("parsing the metadata: %v", err)
		}
		var out []string
		for _, kd := range findAllByLocalName(doc.Root(), "KeyDescriptor") {
			out = append(out, kd.SelectAttrValue("use", ""))
		}

		return out
	}

	// An IdP must not start encrypting by itself (its default may be a key
	// transport this stack cannot open).
	if got := uses(); !equalUnsorted(got, []string{"signing"}) {
		t.Errorf("the KeyDescriptor uses = %v, want [signing]", got)
	}

	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		provider, err := model.Query[identity.IdentityProvider]().WhereEq("slug", "acme-saml").First(ctx)
		if err != nil {
			return err
		}
		provider.SAML.V["want_encrypted_assertions"] = true

		return model.Save(ctx, &provider)
	}); err != nil {
		t.Fatalf("turning on want_encrypted_assertions: %v", err)
	}

	if got := uses(); !equalUnsorted(got, []string{"signing", "encryption"}) {
		t.Errorf("the KeyDescriptor uses = %v, want [signing encryption]", got)
	}
}

// TestSamlStartMetadataTheMetadataIsServedBeforeTheProviderIsEnabledSoTheIdpCanBeRegistered
// ports SamlStartAndMetadataTest::
// testTheMetadataIsServedBeforeTheProviderIsEnabledSoTheIdpCanBeRegistered.
func TestSamlStartMetadataTheMetadataIsServedBeforeTheProviderIsEnabledSoTheIdpCanBeRegistered(t *testing.T) {
	client, a, h := samlMetaTenant(t)
	newSamlProvider(t, client, a, h, samlProviderSpec{disabled: true})

	client.Do(apiRequest(http.MethodGet, "/api/identity/saml/acme-saml/metadata", a.APIHost, "", nil)).
		AssertOK()
}

// TestSamlStartMetadataTheEntityIdFollowsTheHostOfTheTenant ports
// SamlStartAndMetadataTest::testTheEntityIdFollowsTheHostOfTheTenant. The PHP
// rides tenant-b.example.test; the Go port rides the second tenant's host.
func TestSamlStartMetadataTheEntityIdFollowsTheHostOfTheTenant(t *testing.T) {
	client := tests.New(t, append(identitytest.ClientOptions(),
		laraveltest.OptionFunc(func(_ testing.TB, options *laravel.Options) {
			options.Packages = append(options.Packages, scimModelFieldsPackage{fields: emptyModelFields()})
		}),
	)...)
	_, b := tenancytest.TwoTenants(t, client)
	h := identitytest.New(t, client, b)
	newSamlProvider(t, client, b, h, samlProviderSpec{})

	res := client.Do(apiRequest(http.MethodGet, "/api/identity/saml/acme-saml/metadata", tenancytest.HostB, "", nil))
	res.AssertOK()

	body := string(res.Body)
	if want := `entityID="http://` + tenancytest.HostB + `/api/identity/saml/acme-saml/metadata"`; !strings.Contains(body, want) {
		t.Errorf("the metadata does not carry %q:\n%s", want, body)
	}
	if strings.Contains(body, tenancytest.HostA) {
		t.Errorf("the metadata leaks the other tenant's host:\n%s", body)
	}
}

// TestSamlStartMetadataMetadataOfAnUnknownOrNonSamlProviderIs404 ports
// SamlStartAndMetadataTest::testMetadataOfAnUnknownOrNonSamlProviderIs404.
func TestSamlStartMetadataMetadataOfAnUnknownOrNonSamlProviderIs404(t *testing.T) {
	client, a, h := samlMetaTenant(t)
	h.Provider(t, nil)

	client.Do(apiRequest(http.MethodGet, "/api/identity/saml/acme/metadata", a.APIHost, "", nil)).
		AssertStatus(http.StatusNotFound)
	client.Do(apiRequest(http.MethodGet, "/api/identity/saml/nope/metadata", a.APIHost, "", nil)).
		AssertStatus(http.StatusNotFound)
}

// TestSamlStartMetadataAnOidcProviderHasNoSamlStartThroughTheAcs ports
// SamlStartAndMetadataTest::testAnOidcProviderHasNoSamlStartThroughTheAcs.
func TestSamlStartMetadataAnOidcProviderHasNoSamlStartThroughTheAcs(t *testing.T) {
	client, a, h := samlMetaTenant(t)
	h.Provider(t, nil)
	host := a.APIHost

	samlResponse := h.SAML.ResponseFor(identitytest.AuthnRequest{ID: "_x"}, identitytest.ResponseOptions{}, "acme", &host)
	relay := "a.b.c"

	// An OIDC provider's slug at the SAML ACS: no state of protocol saml
	// exists for it.
	h.SAML.PostAcs(&samlResponse, &relay, "acme", &host).AssertStatus(http.StatusBadRequest)

	var samlCount int
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		samlCount, err = model.Query[identity.IdentityProvider]().WhereEq("protocol", "saml").Count(ctx)
		return err
	}); err != nil {
		t.Fatalf("counting the SAML providers: %v", err)
	}
	if samlCount != 0 {
		t.Errorf("the SAML providers = %d, want 0", samlCount)
	}
}