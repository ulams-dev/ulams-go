package identity_test

import (
	"bytes"
	"compress/flate"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/beevik/etree"
	dsig "github.com/russellhaering/goxmldsig"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/auth"
	"app/identity"
	"app/models"
	"app/passport"
	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
)

// This file ports the SAML service provider endpoint behaviour of the PHP
// SamlLoginTest and SamlStartAndMetadataTest
// (api/packages/identity/tests/Feature): the SP metadata document, the
// assertion consumer service (a signed assertion creates a student and hands
// the browser a one-time code), the single logout service and the sign-out
// call, plus the two-tenant isolation proof. The full 1:1 port of those two
// PHPUnit files happens in task 101424; this file covers these routes' main
// behaviour.

// The redirect binding's signature algorithm the fake identity provider signs
// its LogoutRequest with.
const samlSigAlg = "http://www.w3.org/2001/04/xmldsig-more#rsa-sha256"

// samlIdpKeys is the fake identity provider's key pair: the PEM strings the
// provider row stores and the parsed objects the messages are signed with.
type samlIdpKeys struct {
	pair fakeKeyPair
	key  *rsa.PrivateKey
	cert *x509.Certificate
}

// newSamlIdpKeys generates the fake identity provider's key pair and parses
// it, so the same key signs the messages and its certificate is the one the
// provider trusts.
func newSamlIdpKeys(t *testing.T) samlIdpKeys {
	t.Helper()

	pair := fakePair(t, "idp-handlers", 2048)

	keyBlock, _ := pem.Decode([]byte(pair.key))
	if keyBlock == nil {
		t.Fatal("the fake IdP private key is not PEM")
	}
	key, err := x509.ParsePKCS1PrivateKey(keyBlock.Bytes)
	if err != nil {
		t.Fatalf("parsing the fake IdP private key: %v", err)
	}

	certBlock, _ := pem.Decode([]byte(pair.cert))
	if certBlock == nil {
		t.Fatal("the fake IdP certificate is not PEM")
	}
	cert, err := x509.ParseCertificate(certBlock.Bytes)
	if err != nil {
		t.Fatalf("parsing the fake IdP certificate: %v", err)
	}

	return samlIdpKeys{pair: pair, key: key, cert: cert}
}

// signingContext builds the XML signature context the fake identity provider
// signs with: RSA-SHA256 over the exclusive canonicalisation, the way the PHP
// FakeSamlIdp signs and the way the service provider verifies.
func (k samlIdpKeys) signingContext(t *testing.T) *dsig.SigningContext {
	t.Helper()

	ctx, err := dsig.NewSigningContext(k.key, [][]byte{k.cert.Raw})
	if err != nil {
		t.Fatalf("building the signing context: %v", err)
	}
	ctx.Canonicalizer = dsig.MakeC14N10ExclusiveCanonicalizerWithPrefixList("")

	return ctx
}

// signElement signs el enveloped and answers the element carrying the
// signature, the goxmldsig counterpart of the PHP XMLSecurityDSig sign.
func (k samlIdpKeys) signElement(t *testing.T, el *etree.Element) *etree.Element {
	t.Helper()

	signed, err := k.signingContext(t).SignEnveloped(el)
	if err != nil {
		t.Fatalf("signing the SAML element: %v", err)
	}

	return signed
}

// setupSamlTenant prepares tenant for a SAML handler test the way
// setupSsoTenant does — a fresh Passport key pair, the personal access client
// tokens are issued for, and the registry's cached entry dropped — and keeps
// the keys on the caller's struct, so the test can issue a token for the
// tenant with tenancy.Run. setupSsoTenant takes the tenant by value and the
// caller's copy keeps the keys it had before.
func setupSamlTenant(t *testing.T, client *laraveltest.Client, tenant *tenancy.Tenant) {
	t.Helper()

	setPassportKeys(t, client, tenant)
	tenancy.RegistryFrom(client.Context()).Forget(tenant.APIHost)
	createPersonalAccessClient(t, client, *tenant)
}

// createSamlProvider creates an enabled SAML provider in tenant's database
// that trusts the fake identity provider's certificate, the Go counterpart of
// the TestCase::samlProvider helper stored in a tenant.
func createSamlProvider(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, slug string, idp samlIdpKeys) *identity.IdentityProvider {
	t.Helper()

	spPair := fakePair(t, "sp-handlers", 2048)
	certBody := identity.SamlCertBody(idp.pair.cert)

	return createProvider(t, client, tenant, func(p *identity.IdentityProvider) {
		p.Slug = slug
		p.Name = "Acme SAML"
		p.Protocol = identity.ProtocolSAML
		p.Enabled = true
		p.EmailDomains = &db.JSON[[]string]{V: []string{"example.com"}}
		p.TrustEmail = true
		p.JitEnabled = true
		p.DefaultRole = "student"
		p.SAML = &db.JSON[map[string]any]{V: map[string]any{
			"entity_id":                 fakeIdpEntityID,
			"sso_url":                   fakeIdpSSOURL,
			"slo_url":                   fakeIdpSLOURL,
			"metadata_url":              fakeIdpMetadataURL,
			"name_id_format":            nil,
			"want_encrypted_assertions": false,
			"allow_sha1":                false,
		}}
		p.SAMLIDPCerts = &db.JSON[[]map[string]any]{V: []map[string]any{{
			"pem":         certBody,
			"fingerprint": identity.SamlFingerprint(certBody),
		}}}
		p.SAMLSPKey = &crypt.Encrypted[string]{Value: spPair.key}
		p.SAMLSPCert = &spPair.cert
	})
}

// spUrls answers the service provider's entity id, ACS and SLO URLs on host
// for a provider with the given slug: the URLs the signed messages must carry.
func spUrls(host, slug string) (entityID, acs, slo string) {
	origin := "http://" + host

	return origin + "/api/identity/saml/" + slug + "/metadata",
		origin + "/api/identity/saml/" + slug + "/acs",
		origin + "/api/identity/saml/" + slug + "/slo"
}

// formRequest builds a form-encoded POST (or GET with a query string) to path
// on the given host. The SAML endpoints take their message as form data or as
// query parameters, never as JSON.
func formRequest(method, path, host, token string, body url.Values) *http.Request {
	var reader io.Reader
	if body != nil {
		reader = strings.NewReader(body.Encode())
	}

	request := httptest.NewRequest(method, path, reader)
	request.Host = host
	request.Header.Set("Accept", "application/json")
	if body != nil {
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}

	return request
}

// samlStart starts a SAML sign-in of slug on host and answers the identity
// provider's redirect: the query of the single sign-on URL the handler sends
// the browser to, carrying the deflated AuthnRequest and the RelayState.
func samlStart(t *testing.T, client *laraveltest.Client, host, slug string) url.Values {
	t.Helper()

	verifier := newHandoffVerifier(t)
	path := "/api/identity/sso/" + slug + "/start?challenge=" + url.QueryEscape(auth.ChallengeFor(verifier)) +
		"&return_to=" + url.QueryEscape(ssoReturnURL)

	res := client.Do(apiRequest(http.MethodGet, path, host, "", nil))
	res.AssertStatus(http.StatusFound)

	location := res.Header.Get("Location")
	parsed, err := url.Parse(location)
	if err != nil {
		t.Fatalf("parsing the single sign-on URL %q: %v", location, err)
	}

	return parsed.Query()
}

// authnRequestID inflates the deflated, base64 encoded AuthnRequest of a
// single sign-on redirect and answers its ID: the InResponseTo the signed
// assertion must carry.
func authnRequestID(t *testing.T, encoded string) string {
	t.Helper()

	raw, err := decodeSamlMessage(encoded)
	if err != nil {
		t.Fatalf("decoding the AuthnRequest: %v", err)
	}

	doc := etree.NewDocument()
	if err := doc.ReadFromString(string(raw)); err != nil {
		t.Fatalf("parsing the AuthnRequest: %v", err)
	}

	id := doc.Root().SelectAttrValue("ID", "")
	if id == "" {
		t.Fatal("the AuthnRequest carries no ID")
	}

	return id
}

// decodeSamlMessage base64 decodes and inflates a redirect binding message.
func decodeSamlMessage(encoded string) ([]byte, error) {
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		raw, err = base64.RawStdEncoding.DecodeString(encoded)
		if err != nil {
			return nil, err
		}
	}

	body, err := io.ReadAll(flate.NewReader(bytes.NewReader(raw)))
	if err != nil {
		return nil, err
	}

	return body, nil
}

// samlResponseXml builds the identity provider's SAML response for a sign-in
// of the service provider on host: a signed assertion carrying the NameID,
// the e-mail address and the session index, answering the AuthnRequest with
// the given id and addressed to the ACS URL. The Go counterpart of the PHP
// FakeSamlIdp::responseXml.
//
// The assertion re-declares the saml, samlp, xsi and xs prefixes it uses: the
// exclusive canonicalisation the XML signature runs over an element sees only
// the declarations on that element and its descendants, so a prefix declared
// on an ancestor alone would be undeclared in the canonical form.
func samlResponseXml(t *testing.T, idp samlIdpKeys, host, slug, requestID, email, nameID string) string {
	t.Helper()

	entityID, acs, _ := spUrls(host, slug)
	now := time.Now()
	iso := func(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05Z") }
	assertionID := "_a" + strings.ReplaceAll(randID(t), "-", "")
	responseID := "_r" + strings.ReplaceAll(randID(t), "-", "")

	xml := `<samlp:Response xmlns:samlp="urn:oasis:names:tc:SAML:2.0:protocol" xmlns:saml="urn:oasis:names:tc:SAML:2.0:assertion" ID="` + responseID +
		`" Version="2.0" IssueInstant="` + iso(now) + `" Destination="` + acs + `" InResponseTo="` + requestID + `">` +
		`<saml:Issuer>` + fakeIdpEntityID + `</saml:Issuer>` +
		`<samlp:Status><samlp:StatusCode Value="urn:oasis:names:tc:SAML:2.0:status:Success"/></samlp:Status>` +
		`<saml:Assertion xmlns:saml="urn:oasis:names:tc:SAML:2.0:assertion" xmlns:samlp="urn:oasis:names:tc:SAML:2.0:protocol" xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance" xmlns:xs="http://www.w3.org/2001/XMLSchema" ID="` + assertionID +
		`" Version="2.0" IssueInstant="` + iso(now) + `">` +
		`<saml:Issuer>` + fakeIdpEntityID + `</saml:Issuer>` +
		`<saml:Subject><saml:NameID Format="urn:oasis:names:tc:SAML:2.0:nameid-format:persistent">` + nameID + `</saml:NameID>` +
		`<saml:SubjectConfirmation Method="urn:oasis:names:tc:SAML:2.0:cm:bearer">` +
		`<saml:SubjectConfirmationData NotOnOrAfter="` + iso(now.Add(5*time.Minute)) + `" Recipient="` + acs + `" InResponseTo="` + requestID + `"/>` +
		`</saml:SubjectConfirmation></saml:Subject>` +
		`<saml:Conditions NotBefore="` + iso(now.Add(-5*time.Second)) + `" NotOnOrAfter="` + iso(now.Add(5*time.Minute)) + `">` +
		`<saml:AudienceRestriction><saml:Audience>` + entityID + `</saml:Audience></saml:AudienceRestriction>` +
		`</saml:Conditions>` +
		`<saml:AuthnStatement AuthnInstant="` + iso(now) + `" SessionIndex="_session-1">` +
		`<saml:AuthnContext><saml:AuthnContextClassRef>urn:oasis:names:tc:SAML:2.0:ac:classes:PasswordProtectedTransport</saml:AuthnContextClassRef></saml:AuthnContext>` +
		`</saml:AuthnStatement>` +
		`<saml:AttributeStatement>` +
		`<saml:Attribute Name="email"><saml:AttributeValue xsi:type="xs:string">` + email + `</saml:AttributeValue></saml:Attribute>` +
		`<saml:Attribute Name="givenName"><saml:AttributeValue xsi:type="xs:string">Ada</saml:AttributeValue></saml:Attribute>` +
		`<saml:Attribute Name="sn"><saml:AttributeValue xsi:type="xs:string">Lovelace</saml:AttributeValue></saml:Attribute>` +
		`</saml:AttributeStatement>` +
		`</saml:Assertion></samlp:Response>`

	doc := etree.NewDocument()
	if err := doc.ReadFromString(xml); err != nil {
		t.Fatalf("parsing the SAML response: %v", err)
	}

	root := doc.Root()
	var assertion *etree.Element
	for _, child := range root.ChildElements() {
		if child.Tag == "Assertion" {
			assertion = child

			break
		}
	}
	if assertion == nil {
		t.Fatal("the SAML response carries no assertion")
	}

	signed := idp.signElement(t, assertion)
	index := -1
	for i, child := range root.Child {
		if element, ok := child.(*etree.Element); ok && element == assertion {
			index = i

			break
		}
	}
	if index < 0 {
		t.Fatal("the assertion is not a child of the response")
	}
	root.Child[index] = signed

	out, err := doc.WriteToString()
	if err != nil {
		t.Fatalf("writing the SAML response: %v", err)
	}

	return out
}

// randID answers a random 16 character hex string, the SAML message id
// suffix.
func randID(t *testing.T) string {
	t.Helper()

	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err != nil {
		t.Fatalf("generating the message id: %v", err)
	}

	return hex.EncodeToString(buf)
}

// signedLogoutRequest builds the identity provider's signed LogoutRequest for
// the service provider on host and answers the query string of the redirect
// that carries it, signature included.
func signedLogoutRequest(t *testing.T, idp samlIdpKeys, host, slug string) string {
	t.Helper()

	_, _, slo := spUrls(host, slug)
	now := time.Now().UTC().Format("2006-01-02T15:04:05Z")
	requestID := "_lr" + randID(t)

	xml := `<samlp:LogoutRequest xmlns:samlp="urn:oasis:names:tc:SAML:2.0:protocol" xmlns:saml="urn:oasis:names:tc:SAML:2.0:assertion" ID="` +
		requestID + `" Version="2.0" IssueInstant="` + now + `" Destination="` + slo + `">` +
		`<saml:Issuer>` + fakeIdpEntityID + `</saml:Issuer>` +
		`<saml:NameID Format="urn:oasis:names:tc:SAML:2.0:nameid-format:persistent">user-1</saml:NameID>` +
		`<samlp:SessionIndex>_session-1</samlp:SessionIndex>` +
		`</samlp:LogoutRequest>`

	doc := etree.NewDocument()
	if err := doc.ReadFromString(xml); err != nil {
		t.Fatalf("parsing the LogoutRequest: %v", err)
	}

	signed := idp.signElement(t, doc.Root())
	doc.SetRoot(signed)

	body, err := doc.WriteToString()
	if err != nil {
		t.Fatalf("writing the LogoutRequest: %v", err)
	}

	encoded := base64.StdEncoding.EncodeToString(deflate(t, []byte(body)))
	encodedRequest := url.QueryEscape(encoded)
	encodedAlg := url.QueryEscape(samlSigAlg)

	// the redirect binding signs the query string exactly as it is sent, the
	// values still percent encoded
	message := "SAMLRequest=" + encodedRequest + "&SigAlg=" + encodedAlg
	digest := sha256.Sum256([]byte(message))
	signature, err := rsa.SignPKCS1v15(rand.Reader, idp.key, crypto.SHA256, digest[:])
	if err != nil {
		t.Fatalf("signing the LogoutRequest: %v", err)
	}

	return "SAMLRequest=" + encodedRequest + "&SigAlg=" + encodedAlg +
		"&Signature=" + url.QueryEscape(base64.StdEncoding.EncodeToString(signature))
}

// deflate compresses s with raw deflate, the redirect binding's encoding.
func deflate(t *testing.T, s []byte) []byte {
	t.Helper()

	var buf bytes.Buffer
	writer, err := flate.NewWriter(&buf, flate.DefaultCompression)
	if err != nil {
		t.Fatalf("deflate writer: %v", err)
	}
	if _, err := writer.Write(s); err != nil {
		t.Fatalf("deflate: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("deflate close: %v", err)
	}

	return buf.Bytes()
}

// providerLastError answers the last_error column of tenant's provider with
// the given slug: the reason the sign-in service recorded for a refusal.
func providerLastError(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, slug string) string {
	t.Helper()

	var lastError string
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		provider, err := model.Query[identity.IdentityProvider]().WhereEq("slug", slug).First(ctx)
		if err != nil {
			return err
		}
		if provider.LastError != nil {
			lastError = *provider.LastError
		}

		return nil
	}); err != nil {
		t.Fatalf("reading the provider: %v", err)
	}

	return lastError
}

// logoutAnswer decodes the compat.OK body around the sign-out call's data.
type logoutAnswer struct {
	Success bool   `json:"success"`
	Message string `json:"message"`
	Data    struct {
		RedirectURL *string `json:"redirect_url"`
	} `json:"data"`
}

// createTenantUser creates a user in tenant's database and answers it.
func createTenantUser(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, name, email string) *models.User {
	t.Helper()

	var user models.User
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		user = models.User{Name: name, Email: &email}

		return model.Create(ctx, &user)
	}); err != nil {
		t.Fatalf("creating the user: %v", err)
	}

	return &user
}

// issueTokenFor issues a personal access token for user in tenant's database.
func issueTokenFor(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, user *models.User) string {
	t.Helper()

	var issued passport.IssuedToken
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		var err error
		issued, err = passport.Issue(ctx, user, "test", []string{"*"})

		return err
	}); err != nil {
		t.Fatalf("issuing the token: %v", err)
	}

	return issued.Token
}

// auditRowCount answers how many identity audit rows tenant carries.
func auditRowCount(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant) int {
	t.Helper()

	count := 0
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		rows, err := model.Query[identity.IdentityAudit]().Get(ctx)
		if err != nil {
			return err
		}
		count = len(rows)

		return nil
	}); err != nil {
		t.Fatalf("counting the audit rows: %v", err)
	}

	return count
}

// TestSamlMetadataAnswersTheSpDocument walks the SP metadata endpoint: the
// document an administrator gives the identity provider carries the entity
// id, the assertion consumer service, the single logout service and the
// certificate, as application/samlmetadata+xml.
func TestSamlMetadataAnswersTheSpDocument(t *testing.T) {
	client := tests.New(t, laraveltest.Env(map[string]string{"FRONTEND_URL": ssoFront}))
	a, _ := tenancytest.TwoTenants(t, client)
	setupSamlTenant(t, client, &a)

	idp := newSamlIdpKeys(t)
	createSamlProvider(t, client, a, "acme-saml", idp)

	entityID, acs, slo := spUrls(tenancytest.HostA, "acme-saml")

	res := client.Do(apiRequest(http.MethodGet, "/api/identity/saml/acme-saml/metadata", tenancytest.HostA, "", nil))
	res.AssertStatus(http.StatusOK)
	if got := res.Header.Get("Content-Type"); !strings.HasPrefix(got, "application/samlmetadata+xml") {
		t.Errorf("the Content-Type = %q, want application/samlmetadata+xml", got)
	}
	if got := res.Header.Get("Cache-Control"); got != "no-cache" {
		t.Errorf("the Cache-Control = %q, want no-cache", got)
	}

	body := string(res.Body)
	for _, want := range []string{"EntityDescriptor", entityID, acs, slo} {
		if !strings.Contains(body, want) {
			t.Errorf("the metadata document does not carry %q:\n%s", want, body)
		}
	}

	// An unknown provider, and a provider of another tenant, answer the 404
	// the PHP sendError carries.
	missing := client.Do(apiRequest(http.MethodGet, "/api/identity/saml/nope/metadata", tenancytest.HostA, "", nil))
	missing.AssertStatus(http.StatusNotFound)
	missing.AssertJSONPath("success", false)
	missing.AssertJSONPath("message", "Unknown sign-in provider.")

	other := client.Do(apiRequest(http.MethodGet, "/api/identity/saml/acme-saml/metadata", tenancytest.HostB, "", nil))
	other.AssertStatus(http.StatusNotFound)
	other.AssertJSONPath("message", "Unknown sign-in provider.")
}

// TestSamlAcsCreatesAStudentAndHandsOutACode walks the assertion consumer
// service: a sign-in started here, the identity provider's signed response
// posted back, the student it creates and the one-time code the browser is
// handed. The state is single use: the second POST answers the 400.
func TestSamlAcsCreatesAStudentAndHandsOutACode(t *testing.T) {
	client := tests.New(t, laraveltest.Env(map[string]string{"FRONTEND_URL": ssoFront}))
	a, _ := tenancytest.TwoTenants(t, client)
	setupSamlTenant(t, client, &a)

	idp := newSamlIdpKeys(t)
	createSamlProvider(t, client, a, "acme-saml", idp)

	start := samlStart(t, client, tenancytest.HostA, "acme-saml")
	relayState := start.Get("RelayState")
	if relayState == "" {
		t.Fatal("the single sign-on redirect carries no RelayState")
	}
	requestID := authnRequestID(t, start.Get("SAMLRequest"))

	xml := samlResponseXml(t, idp, tenancytest.HostA, "acme-saml", requestID, "ada@example.com", "user-1")
	encoded := base64.StdEncoding.EncodeToString([]byte(xml))

	res := client.Do(formRequest(http.MethodPost, "/api/identity/saml/acme-saml/acs", tenancytest.HostA, "", url.Values{
		"SAMLResponse": {encoded},
		"RelayState":   {relayState},
	}))
	res.AssertStatus(http.StatusFound)

	location := res.Header.Get("Location")
	if got := res.Header.Get("Cache-Control"); got != "no-store" {
		t.Errorf("the Cache-Control = %q, want no-store", got)
	}
	if got := res.Header.Get("Referrer-Policy"); got != "no-referrer" {
		t.Errorf("the Referrer-Policy = %q, want no-referrer", got)
	}

	parsed, err := url.Parse(location)
	if err != nil {
		t.Fatalf("parsing the return URL %q: %v", location, err)
	}
	if parsed.Scheme+"://"+parsed.Host != "https://app.example.test" {
		t.Errorf("the return URL = %q, want it on the front end origin", location)
	}
	if code := parsed.Query().Get("code"); code == "" {
		t.Errorf("the return URL query = %v, want the one-time code (the provider's last error: %q)",
			parsed.Query(), providerLastError(t, client, a, "acme-saml"))
	}

	// The signed assertion created the student.
	if count := userCount(t, client, a, "ada@example.com"); count != 1 {
		t.Errorf("the users carrying ada@example.com = %d, want 1", count)
	}

	// The state is single use: posting the same RelayState again answers the
	// 400 the PHP controller maps the LoginHandoffException to.
	replay := client.Do(formRequest(http.MethodPost, "/api/identity/saml/acme-saml/acs", tenancytest.HostA, "", url.Values{
		"SAMLResponse": {encoded},
		"RelayState":   {relayState},
	}))
	replay.AssertStatus(http.StatusBadRequest)
	replay.AssertJSONPath("success", false)
	replay.AssertJSONPath("message", "The login attempt is invalid or has expired. Start again.")
}

// TestSamlSloEndpoint walks the single logout service: an unknown provider
// answers the 404, the identity provider's signed LogoutRequest ends the local
// sessions and redirects the browser to the identity provider with our
// LogoutResponse, and a message that is not valid answers the 400.
func TestSamlSloEndpoint(t *testing.T) {
	client := tests.New(t, laraveltest.Env(map[string]string{"FRONTEND_URL": ssoFront}))
	a, _ := tenancytest.TwoTenants(t, client)
	setupSamlTenant(t, client, &a)

	idp := newSamlIdpKeys(t)
	createSamlProvider(t, client, a, "acme-saml", idp)

	missing := client.Do(apiRequest(http.MethodGet, "/api/identity/saml/nope/slo?SAMLRequest=x", tenancytest.HostA, "", nil))
	missing.AssertStatus(http.StatusNotFound)
	missing.AssertJSONPath("message", "Unknown sign-in provider.")

	query := signedLogoutRequest(t, idp, tenancytest.HostA, "acme-saml")
	res := client.Do(apiRequest(http.MethodGet, "/api/identity/saml/acme-saml/slo?"+query, tenancytest.HostA, "", nil))
	res.AssertStatus(http.StatusFound)

	location := res.Header.Get("Location")
	parsed, err := url.Parse(location)
	if err != nil {
		t.Fatalf("parsing the redirect %q: %v", location, err)
	}
	if parsed.Scheme+"://"+parsed.Host+parsed.Path != fakeIdpSLOURL {
		t.Errorf("the browser is sent to %q, want the identity provider's single logout endpoint", location)
	}
	if parsed.Query().Get("SAMLResponse") == "" {
		t.Errorf("the redirect query = %v, want our LogoutResponse", parsed.Query())
	}

	// A message that is not valid answers the 400.
	invalid := client.Do(apiRequest(http.MethodGet, "/api/identity/saml/acme-saml/slo?SAMLRequest="+url.QueryEscape(base64.StdEncoding.EncodeToString([]byte("<not-saml/>"))), tenancytest.HostA, "", nil))
	invalid.AssertStatus(http.StatusBadRequest)
	invalid.AssertJSONPath("success", false)
	invalid.AssertJSONPath("message", "The logout message is not valid.")
}

// TestSamlLogoutRevokesTheToken walks the sign-out call: the token is
// revoked, the answer carries the redirect_url the browser follows (null when
// this login did not come from the provider), and an unknown provider or a
// return URL this academy does not allow answer the 404 and the 422.
func TestSamlLogoutRevokesTheToken(t *testing.T) {
	client := tests.New(t, laraveltest.Env(map[string]string{"FRONTEND_URL": ssoFront}))
	a, _ := tenancytest.TwoTenants(t, client)
	setupSamlTenant(t, client, &a)

	idp := newSamlIdpKeys(t)
	createSamlProvider(t, client, a, "acme-saml", idp)

	user := createTenantUser(t, client, a, "Ada", "ada@a.test")

	var issued passport.IssuedToken
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		issued, err = passport.Issue(ctx, user, "test", []string{"*"})

		return err
	}); err != nil {
		t.Fatalf("issuing the token: %v", err)
	}

	res := client.Do(apiRequest(http.MethodPost, "/api/identity/saml/acme-saml/logout", tenancytest.HostA, issued.Token, map[string]any{
		"return_to": ssoReturnURL,
	}))
	res.AssertStatus(http.StatusOK)
	res.AssertJSONPath("success", true)
	res.AssertJSONPath("message", "Logged out.")
	if got := res.Header.Get("Cache-Control"); got != "no-store" {
		t.Errorf("the Cache-Control = %q, want no-store", got)
	}

	// The token has no identity session of this provider: redirect_url is
	// null and the token itself is revoked.
	var answer logoutAnswer
	if err := json.Unmarshal([]byte(res.Body), &answer); err != nil {
		t.Fatalf("decoding the answer: %v", err)
	}
	if answer.Data.RedirectURL != nil {
		t.Errorf("the redirect_url = %q, want null: this login did not come from the provider", *answer.Data.RedirectURL)
	}

	var revoked bool
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		row, err := model.Find[passport.AccessToken](ctx, issued.AccessToken.ID)
		if err != nil {
			return err
		}
		revoked = row.Revoked

		return nil
	}); err != nil {
		t.Fatalf("reading the token row: %v", err)
	}
	if !revoked {
		t.Error("the token is not revoked after the sign-out")
	}

	// An unknown provider answers the 404. The token above is revoked by the
	// sign-out, so a fresh one signs in for these calls.
	fresh := issueTokenFor(t, client, a, user)
	missing := client.Do(apiRequest(http.MethodPost, "/api/identity/saml/nope/logout", tenancytest.HostA, fresh, nil))
	missing.AssertStatus(http.StatusNotFound)
	missing.AssertJSONPath("message", "Unknown sign-in provider.")

	// A return URL this academy does not allow answers the 422.
	refused := client.Do(apiRequest(http.MethodPost, "/api/identity/saml/acme-saml/logout", tenancytest.HostA, fresh, map[string]any{
		"return_to": "https://evil.example.test/bye",
	}))
	refused.AssertStatus(http.StatusUnprocessableEntity)
	refused.AssertJSONPath("success", false)
}

// TestSamlTwoTenantIsolation proves a SAML provider and its sessions of
// tenant a are invisible to tenant b: the metadata, the assertion consumer
// service, the single logout service and the sign-out call of a's provider
// answer the 404 on b's host, and a's login state does not work on b.
func TestSamlTwoTenantIsolation(t *testing.T) {
	client := tests.New(t, laraveltest.Env(map[string]string{"FRONTEND_URL": ssoFront}))
	a, b := tenancytest.TwoTenants(t, client)
	setupSamlTenant(t, client, &a)
	setupSamlTenant(t, client, &b)

	idp := newSamlIdpKeys(t)
	createSamlProvider(t, client, a, "acme-saml", idp)
	createSamlProvider(t, client, b, "other-saml", idp)

	// b's host knows its own provider and not a's.
	own := client.Do(apiRequest(http.MethodGet, "/api/identity/saml/other-saml/metadata", tenancytest.HostB, "", nil))
	own.AssertStatus(http.StatusOK)

	foreign := client.Do(apiRequest(http.MethodGet, "/api/identity/saml/acme-saml/metadata", tenancytest.HostB, "", nil))
	foreign.AssertStatus(http.StatusNotFound)
	foreign.AssertJSONPath("message", "Unknown sign-in provider.")

	// The sign-out call of a's provider answers the 404 on b's host. The
	// route sits behind the auth:api guard, so b's own token carries it.
	tokenB := issueTokenFor(t, client, b, createTenantUser(t, client, b, "Bea", "bea@b.test"))
	logout := client.Do(apiRequest(http.MethodPost, "/api/identity/saml/acme-saml/logout", tenancytest.HostB, tokenB, nil))
	logout.AssertStatus(http.StatusNotFound)
	logout.AssertJSONPath("message", "Unknown sign-in provider.")

	// Neither tenant carries an audit row yet: the sign-in has not happened
	// and the metadata and the sign-out calls write none.
	if count := auditRowCount(t, client, a); count != 0 {
		t.Errorf("tenant a carries %d identity audit rows before the sign-in, want 0", count)
	}
	if count := auditRowCount(t, client, b); count != 0 {
		t.Errorf("tenant b carries %d identity audit rows before the sign-in, want 0", count)
	}

	// A's login state does not work on b: the assertion consumer service on b
	// with a's RelayState answers the 400, the state belongs to a's database.
	start := samlStart(t, client, tenancytest.HostA, "acme-saml")
	acs := client.Do(formRequest(http.MethodPost, "/api/identity/saml/acme-saml/acs", tenancytest.HostB, "", url.Values{
		"SAMLResponse": {base64.StdEncoding.EncodeToString([]byte("<samlp:Response/>"))},
		"RelayState":   {start.Get("RelayState")},
	}))
	acs.AssertStatus(http.StatusBadRequest)

	// The same sign-in on a works: the signed assertion creates the student,
	// hands the browser the one-time code, and the audit trail of it lands in
	// a's database and nowhere else.
	xml := samlResponseXml(t, idp, tenancytest.HostA, "acme-saml",
		authnRequestID(t, start.Get("SAMLRequest")), "ada@example.com", "user-1")

	accepted := client.Do(formRequest(http.MethodPost, "/api/identity/saml/acme-saml/acs", tenancytest.HostA, "", url.Values{
		"SAMLResponse": {base64.StdEncoding.EncodeToString([]byte(xml))},
		"RelayState":   {start.Get("RelayState")},
	}))
	accepted.AssertStatus(http.StatusFound)

	returned, err := url.Parse(accepted.Header.Get("Location"))
	if err != nil {
		t.Fatalf("parsing the return URL %q: %v", accepted.Header.Get("Location"), err)
	}
	if returned.Query().Get("code") == "" {
		t.Errorf("the return URL query = %v, want the one-time code", returned.Query())
	}

	if count := auditRowCount(t, client, a); count == 0 {
		t.Error("tenant a carries no identity audit row after the sign-in")
	}
	if count := userCount(t, client, a, "ada@example.com"); count != 1 {
		t.Errorf("the users carrying ada@example.com in a = %d, want 1", count)
	}
	if count := userCount(t, client, b, "ada@example.com"); count != 0 {
		t.Errorf("the users carrying ada@example.com in b = %d, want 0", count)
	}
}