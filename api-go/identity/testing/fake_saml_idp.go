package identitytest

import (
	"bytes"
	"compress/flate"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/pem"
	"fmt"
	"math/big"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/beevik/etree"
	"github.com/crewjam/saml/xmlenc"
	dsig "github.com/russellhaering/goxmldsig"

	"app/identity"
)

// This file ports tests/Support/FakeSamlIdp.php
// (api/packages/identity/tests/Support): a SAML identity provider in memory —
// metadata, signed responses (assertion, response or both, any algorithm),
// encrypted assertions, logout messages in both bindings, and the well-known
// attacks as mutations of a signed document. Locally generated RSA keys and
// certificates; nothing leaves the process.
//
// The PHP signs with the xmlseclibs library; the Go port signs with the same
// XML-DSig stack the service provider verifies with (goxmldsig over the
// exclusive canonicalisation) and encrypts with crewjam/saml's xmlenc. The
// differences are recorded in port/packages/identity/deviations.md.

// The fake identity provider's well-known URLs, the PHP FakeSamlIdp constants.
const (
	SamlEntityID    = "https://idp.example.test/saml/metadata"
	SamlSSOURL      = "https://idp.example.test/saml/sso"
	SamlSLOURL      = "https://idp.example.test/saml/slo"
	SamlMetadataURL = "https://idp.example.test/saml/metadata"
)

// The signature algorithm URIs the PHP XMLSecurityKey constants name.
const (
	sigAlgRSASHA1   = "http://www.w3.org/2000/09/xmldsig#rsa-sha1"
	sigAlgRSASHA256 = "http://www.w3.org/2001/04/xmldsig-more#rsa-sha256"
	sigAlgRSASHA384 = "http://www.w3.org/2001/04/xmldsig-more#rsa-sha384"
	sigAlgRSASHA512 = "http://www.w3.org/2001/04/xmldsig-more#rsa-sha512"
)

// The RSA key transport algorithm URIs the PHP XMLSecurityKey constants name.
// RSA 1.5 is the Bleichenbacher-prone transport the service provider refuses;
// the two OAEP variants are on the allow-list.
const (
	keyTransportRSA15      = "http://www.w3.org/2001/04/xmlenc#rsa-1_5"
	keyTransportRSAOAEPMGF = "http://www.w3.org/2001/04/xmlenc#rsa-oaep-mgf1p"
)

// KeyPair is a generated RSA key pair and its self-signed certificate, the Go
// counterpart of the PHP FakeSamlIdp::pair return array.
type KeyPair struct {
	// Key is the PEM private key.
	Key string
	// Cert is the PEM self-signed certificate.
	Cert string
}

// The pair cache: a key pair per name and process, the PHP self::$pairs.
var samlPairCache = struct {
	sync.Mutex
	pairs map[string]KeyPair
}{pairs: map[string]KeyPair{}}

// SamlPair answers a key pair and self-signed certificate, generated once per
// name and process, the PHP FakeSamlIdp::pair.
func SamlPair(name string) KeyPair {
	samlPairCache.Lock()
	defer samlPairCache.Unlock()

	cacheKey := name + ":2048"
	if pair, ok := samlPairCache.pairs[cacheKey]; ok {
		return pair
	}

	privateKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		panic(fmt.Sprintf("fake saml idp: generating the RSA key: %v", err))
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
		panic(fmt.Sprintf("fake saml idp: creating the certificate: %v", err))
	}

	pair := KeyPair{
		Key: string(pem.EncodeToMemory(&pem.Block{
			Type:  "RSA PRIVATE KEY",
			Bytes: x509.MarshalPKCS1PrivateKey(privateKey),
		})),
		Cert: string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})),
	}

	samlPairCache.pairs[cacheKey] = pair

	return pair
}

// CertBody strips the PEM armour and the whitespace, the PHP
// FakeSamlIdp::certBody.
func CertBody(pem string) string {
	return identity.SamlCertBody(pem)
}

// FakeSamlIdp is a SAML identity provider in memory. The zero value is not
// usable; call NewFakeSamlIdp.
type FakeSamlIdp struct {
	mu sync.Mutex

	// Requests records every request the application made, in order.
	Requests []RecordedRequest
	// MetadataBody overrides the metadata document; nil serves Metadata().
	MetadataBody *string
	// MetadataStatus is the status the metadata endpoint answers.
	MetadataStatus int
	// Signing is the key pair the fake signs with and publishes.
	Signing KeyPair
}

// NewFakeSamlIdp returns a fake identity provider signing with a fresh key
// pair, the PHP constructor.
func NewFakeSamlIdp() *FakeSamlIdp {
	return &FakeSamlIdp{
		MetadataStatus: 200,
		Signing:        SamlPair("idp"),
	}
}

// ServeHTTP serves the metadata URL and records the request, the Go
// counterpart of the PHP handler(). Anything else answers a 404.
func (f *FakeSamlIdp) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.Requests = append(f.Requests, RecordedRequest{
		Method:  r.Method,
		URL:     r.URL.String(),
		Headers: flattenHeaders(r.Header),
	})
	f.mu.Unlock()

	f.mu.Lock()
	body, status := f.MetadataBody, f.MetadataStatus
	f.mu.Unlock()

	if r.URL.String() != SamlMetadataURL {
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte("not found"))

		return
	}

	w.Header().Set("Content-Type", "application/samlmetadata+xml")
	w.WriteHeader(status)
	if body != nil {
		_, _ = w.Write([]byte(*body))

		return
	}

	_, _ = w.Write([]byte(f.Metadata(nil, SamlEntityID, true)))
}

// Metadata answers the identity provider's metadata document. certs names the
// PEM certificates to publish (default: the signing certificate); entityId
// and withSlo carry the PHP defaults.
func (f *FakeSamlIdp) Metadata(certs []string, entityId string, withSlo bool) string {
	if entityId == "" {
		entityId = SamlEntityID
	}

	pems := certs
	if len(pems) == 0 {
		pems = []string{f.Signing.Cert}
	}

	var keys strings.Builder
	for _, pem := range pems {
		keys.WriteString(`<md:KeyDescriptor use="signing"><ds:KeyInfo><ds:X509Data><ds:X509Certificate>` +
			CertBody(pem) +
			`</ds:X509Certificate></ds:X509Data></ds:KeyInfo></md:KeyDescriptor>`)
	}

	slo := ""
	if withSlo {
		slo = `<md:SingleLogoutService Binding="urn:oasis:names:tc:SAML:2.0:bindings:HTTP-Redirect" Location="` + SamlSLOURL + `"/>`
	}

	return `<?xml version="1.0"?><md:EntityDescriptor xmlns:md="urn:oasis:names:tc:SAML:2.0:metadata" xmlns:ds="http://www.w3.org/2000/09/xmldsig#" entityID="` + entityId + `">` +
		`<md:IDPSSODescriptor WantAuthnRequestsSigned="true" protocolSupportEnumeration="urn:oasis:names:tc:SAML:2.0:protocol">` +
		keys.String() + slo +
		`<md:NameIDFormat>urn:oasis:names:tc:SAML:2.0:nameid-format:persistent</md:NameIDFormat>` +
		`<md:SingleSignOnService Binding="urn:oasis:names:tc:SAML:2.0:bindings:HTTP-Redirect" Location="` + SamlSSOURL + `"/>` +
		`</md:IDPSSODescriptor></md:EntityDescriptor>`
}

// ResponseOptions carries the options of the PHP FakeSamlIdp::response. The
// pointer fields default the way the PHP array_key_exists checks do: nil
// takes the default, and a pointer to the zero value removes the attribute.
type ResponseOptions struct {
	// ACS, SP and RequestID are required: the assertion consumer service URL,
	// the service provider entity id and the AuthnRequest the response answers.
	ACS       string
	SP        string
	RequestID string

	// NameID and NameIDFormat default "user-1" and the persistent format.
	NameID       *string
	NameIDFormat *string
	// NameIDComment, when set, appends a comment and a second value after the
	// NameID — the comment-injection attack.
	NameIDComment *string

	// Attributes maps the attribute names to their values (a string or a
	// []string); the default carries email, givenName and sn.
	Attributes map[string]any

	// SessionIndex defaults "_session-1"; a pointer to the empty string
	// removes the attribute.
	SessionIndex *string
	// AssertionID and the response id default to random values.
	AssertionID string
	// Issuer defaults to the fake's entity id.
	Issuer string
	// Destination and Recipient default to ACS; a pointer to the empty string
	// removes the attribute.
	Destination *string
	Recipient   *string
	// Audiences lists the AudienceRestrictions, each a list of audiences; nil
	// takes the default of one restriction carrying SP, and a non-nil empty
	// slice writes no AudienceRestriction at all (the PHP `audience => []`).
	Audiences [][]string
	// Issued, NotBefore, NotOnOrAfter and ScdNotOnOrAfter are unix seconds;
	// they default to now, now-5, now+300 and now+300. A pointer to zero
	// removes the attribute.
	Issued          *int64
	NotBefore       *int64
	NotOnOrAfter    *int64
	ScdNotOnOrAfter *int64
	// Status defaults to the SAML success status.
	Status string
	// Sign is "assertion" (the default), "response", "both" or "none".
	Sign string
	// Key signs the message; the default is the fake's signing pair.
	Key *KeyPair
	// SigAlg is the signature algorithm URI; the default is RSA-SHA256.
	SigAlg string
	// DigestAlg rewrites the declared DigestMethod algorithm after signing;
	// empty leaves the digest the signature algorithm implies. The Go signing
	// stack derives the digest from the signature hash, so a document whose
	// declared digest differs from its signature hash can only be produced
	// this way (deviations.md).
	DigestAlg string
	// EncryptFor is the SP certificate PEM the assertion is encrypted for;
	// empty leaves the assertion in the clear.
	EncryptFor string
	// KeyTransport is the RSA key transport algorithm URI the session key is
	// wrapped with; empty takes the default RSA-OAEP-MGF1P. The RSA 1.5 URI
	// produces the Bleichenbacher-prone transport the allow-list refuses.
	KeyTransport string
	// InResponseTo and ResponseInResponseTo default to RequestID; a pointer to
	// the empty string removes the attribute.
	InResponseTo         *string
	ResponseInResponseTo *string
	// Mutate rewrites the document after it is built and signed, the PHP
	// mutation hook the attack tests use.
	Mutate func(doc *etree.Document)
	// Raw rewrites the serialized document, the PHP raw hook.
	Raw func(xml string) string
}

// Response answers a SAML response, base64 encoded, the PHP
// FakeSamlIdp::response.
func (f *FakeSamlIdp) Response(o ResponseOptions) string {
	return base64.StdEncoding.EncodeToString([]byte(f.ResponseXml(o)))
}

// ResponseXml builds the SAML response document, the PHP
// FakeSamlIdp::responseXml.
func (f *FakeSamlIdp) ResponseXml(o ResponseOptions) string {
	now := time.Now()
	iso := func(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05Z") }

	issued := now
	if o.Issued != nil && *o.Issued != 0 {
		issued = time.Unix(*o.Issued, 0)
	}

	nameID := "user-1"
	if o.NameID != nil {
		nameID = *o.NameID
	}

	format := "urn:oasis:names:tc:SAML:2.0:nameid-format:persistent"
	if o.NameIDFormat != nil {
		format = *o.NameIDFormat
	}

	issuer := SamlEntityID
	if o.Issuer != "" {
		issuer = o.Issuer
	}

	audiences := o.Audiences
	if audiences == nil {
		audiences = [][]string{{o.SP}}
	}

	assertionID := o.AssertionID
	if assertionID == "" {
		assertionID = "_a" + randHex(8)
	}
	responseID := "_r" + randHex(8)

	destination := o.ACS
	if o.Destination != nil {
		destination = *o.Destination
	}
	recipient := o.ACS
	if o.Recipient != nil {
		recipient = *o.Recipient
	}
	inResponseTo := o.RequestID
	if o.InResponseTo != nil {
		inResponseTo = *o.InResponseTo
	}
	responseIn := o.RequestID
	if o.ResponseInResponseTo != nil {
		responseIn = *o.ResponseInResponseTo
	}

	attributes := o.Attributes
	if attributes == nil {
		attributes = map[string]any{
			"email":     []string{"ada@example.com"},
			"givenName": []string{"Ada"},
			"sn":        []string{"Lovelace"},
		}
	}

	sessionIndex := "_session-1"
	if o.SessionIndex != nil {
		sessionIndex = *o.SessionIndex
	}

	scdNotOnOrAfter := now.Add(300 * time.Second)
	if o.ScdNotOnOrAfter != nil && *o.ScdNotOnOrAfter != 0 {
		scdNotOnOrAfter = time.Unix(*o.ScdNotOnOrAfter, 0)
	}
	notBefore := now.Add(-5 * time.Second)
	if o.NotBefore != nil && *o.NotBefore != 0 {
		notBefore = time.Unix(*o.NotBefore, 0)
	}
	notOnOrAfter := now.Add(300 * time.Second)
	if o.NotOnOrAfter != nil && *o.NotOnOrAfter != 0 {
		notOnOrAfter = time.Unix(*o.NotOnOrAfter, 0)
	}

	status := "urn:oasis:names:tc:SAML:2.0:status:Success"
	if o.Status != "" {
		status = o.Status
	}

	var attrXML strings.Builder
	for name, values := range attributes {
		attrXML.WriteString(`<saml:Attribute Name="` + xmlEscape(name) + `">`)
		for _, value := range toStringSlice(values) {
			attrXML.WriteString(`<saml:AttributeValue xsi:type="xs:string">` + xmlEscape(value) + `</saml:AttributeValue>`)
		}
		attrXML.WriteString(`</saml:Attribute>`)
	}

	nameIDText := xmlEscape(nameID)
	if o.NameIDComment != nil {
		nameIDText = xmlEscape(nameID) + "<!--" + *o.NameIDComment + "-->" + xmlEscape(".attacker.test")
	}

	var audienceXML strings.Builder
	for _, restriction := range audiences {
		audienceXML.WriteString(`<saml:AudienceRestriction>`)
		for _, audience := range restriction {
			audienceXML.WriteString(`<saml:Audience>` + xmlEscape(audience) + `</saml:Audience>`)
		}
		audienceXML.WriteString(`</saml:AudienceRestriction>`)
	}

	var conditionsAttrs strings.Builder
	if o.NotBefore == nil || *o.NotBefore != 0 {
		conditionsAttrs.WriteString(` NotBefore="` + iso(notBefore) + `"`)
	}
	if o.NotOnOrAfter == nil || *o.NotOnOrAfter != 0 {
		conditionsAttrs.WriteString(` NotOnOrAfter="` + iso(notOnOrAfter) + `"`)
	}

	var scdAttrs strings.Builder
	if o.ScdNotOnOrAfter == nil || *o.ScdNotOnOrAfter != 0 {
		scdAttrs.WriteString(` NotOnOrAfter="` + iso(scdNotOnOrAfter) + `"`)
	}
	if recipient != "" {
		scdAttrs.WriteString(` Recipient="` + xmlEscape(recipient) + `"`)
	}
	if inResponseTo != "" {
		scdAttrs.WriteString(` InResponseTo="` + xmlEscape(inResponseTo) + `"`)
	}

	var destinationAttr, responseInAttr string
	if destination != "" {
		destinationAttr = ` Destination="` + xmlEscape(destination) + `"`
	}
	if responseIn != "" {
		responseInAttr = ` InResponseTo="` + xmlEscape(responseIn) + `"`
	}

	sessionIndexAttr := ""
	if sessionIndex != "" {
		sessionIndexAttr = ` SessionIndex="` + xmlEscape(sessionIndex) + `"`
	}

	xml := `<samlp:Response xmlns:samlp="urn:oasis:names:tc:SAML:2.0:protocol" xmlns:saml="urn:oasis:names:tc:SAML:2.0:assertion" ID="` + responseID +
		`" Version="2.0" IssueInstant="` + iso(issued) + `"` + destinationAttr + responseInAttr + `>` +
		`<saml:Issuer>` + xmlEscape(issuer) + `</saml:Issuer>` +
		`<samlp:Status><samlp:StatusCode Value="` + status + `"/></samlp:Status>` +
		`<saml:Assertion xmlns:saml="urn:oasis:names:tc:SAML:2.0:assertion" xmlns:samlp="urn:oasis:names:tc:SAML:2.0:protocol" xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance" xmlns:xs="http://www.w3.org/2001/XMLSchema" ID="` + assertionID +
		`" Version="2.0" IssueInstant="` + iso(issued) + `">` +
		`<saml:Issuer>` + xmlEscape(issuer) + `</saml:Issuer>` +
		`<saml:Subject><saml:NameID Format="` + xmlEscape(format) + `">` + nameIDText + `</saml:NameID>` +
		`<saml:SubjectConfirmation Method="urn:oasis:names:tc:SAML:2.0:cm:bearer"><saml:SubjectConfirmationData` + scdAttrs.String() + `/>` +
		`</saml:SubjectConfirmation></saml:Subject>` +
		`<saml:Conditions` + conditionsAttrs.String() + `>` + audienceXML.String() + `</saml:Conditions>` +
		`<saml:AuthnStatement AuthnInstant="` + iso(issued) + `"` + sessionIndexAttr + `><saml:AuthnContext><saml:AuthnContextClassRef>urn:oasis:names:tc:SAML:2.0:ac:classes:PasswordProtectedTransport</saml:AuthnContextClassRef></saml:AuthnContext></saml:AuthnStatement>` +
		`<saml:AttributeStatement>` + attrXML.String() + `</saml:AttributeStatement>` +
		`</saml:Assertion></samlp:Response>`

	doc := etree.NewDocument()
	if err := doc.ReadFromString(xml); err != nil {
		panic(fmt.Sprintf("fake saml idp: parsing the response: %v", err))
	}

	root := doc.Root()
	assertion := findChild(root, "Assertion")
	if assertion == nil {
		panic("fake saml idp: the response carries no assertion")
	}

	key := f.Signing
	if o.Key != nil {
		key = *o.Key
	}
	sigAlg := o.SigAlg
	if sigAlg == "" {
		sigAlg = sigAlgRSASHA256
	}
	sign := o.Sign
	if sign == "" {
		sign = "assertion"
	}

	if sign == "assertion" || sign == "both" {
		replaceChild(root, assertion, f.signElement(assertion, key, sigAlg))
	}
	if sign == "response" || sign == "both" {
		signed := f.signElement(root, key, sigAlg)
		doc.SetRoot(signed)
		root = doc.Root()
	}

	// The Go signing stack derives the digest algorithm from the signature
	// hash, so a declared digest that differs from it can only be written
	// after the fact (deviations.md).
	if o.DigestAlg != "" {
		for _, el := range findAllByLocalName(root, "DigestMethod") {
			el.CreateAttr("Algorithm", o.DigestAlg)
		}
	}

	if o.EncryptFor != "" {
		f.encryptAssertion(doc, o.EncryptFor, o.KeyTransport)
	}

	if o.Mutate != nil {
		o.Mutate(doc)
	}

	out, err := doc.WriteToString()
	if err != nil {
		panic(fmt.Sprintf("fake saml idp: serializing the response: %v", err))
	}
	if o.Raw != nil {
		out = o.Raw(out)
	}

	return out
}

// signElement signs el enveloped and answers the signed copy, the goxmldsig
// counterpart of the PHP FakeSamlIdp::sign. The PHP inserts the signature
// after the Issuer; the Go stack appends it, which the service provider's
// verification accepts (deviations.md).
func (f *FakeSamlIdp) signElement(el *etree.Element, key KeyPair, sigAlg string) *etree.Element {
	ctx := signingContextFor(key, sigAlg)

	signed, err := ctx.SignEnveloped(el)
	if err != nil {
		panic(fmt.Sprintf("fake saml idp: signing the SAML element: %v", err))
	}

	return signed
}

// signingContextFor builds the XML signature context for the key pair and the
// signature algorithm: the exclusive canonicalisation the service provider
// verifies with. The PHP separates the signature and the digest algorithms;
// the Go stack derives both from one hash (deviations.md).
func signingContextFor(key KeyPair, sigAlg string) *dsig.SigningContext {
	privateKey, err := parsePrivateKeyPEM(key.Key)
	if err != nil {
		panic(fmt.Sprintf("fake saml idp: parsing the signing key: %v", err))
	}

	certBlock, _ := pem.Decode([]byte(key.Cert))
	if certBlock == nil {
		panic("fake saml idp: the signing certificate is not a PEM block")
	}
	cert, err := x509.ParseCertificate(certBlock.Bytes)
	if err != nil {
		panic(fmt.Sprintf("fake saml idp: parsing the signing certificate: %v", err))
	}

	ctx, err := dsig.NewSigningContext(requireRSA(privateKey, "saml idp"), [][]byte{cert.Raw})
	if err != nil {
		panic(fmt.Sprintf("fake saml idp: building the signing context: %v", err))
	}

	ctx.Hash = hashForSigAlg(sigAlg)
	// Inclusive canonicalisation: the exclusive canonicaliser rewrites the
	// signed element in place (it strips comments and re-declares namespaces
	// on the very tree it digests), so a comment smuggled into a value would
	// be gone before SignEnveloped copies the element and the service could
	// never see it. The inclusive canonicaliser works on a copy, leaving the
	// original tree — comments included — intact, and its algorithm is on the
	// service's allow-list (deviations.md).
	ctx.Canonicalizer = dsig.MakeC14N10RecCanonicalizer()

	return ctx
}

// hashForSigAlg maps the signature algorithm URI to the hash the Go stack
// signs and digests with.
func hashForSigAlg(sigAlg string) crypto.Hash {
	switch sigAlg {
	case sigAlgRSASHA1:
		return crypto.SHA1
	case sigAlgRSASHA384:
		return crypto.SHA384
	case sigAlgRSASHA512:
		return crypto.SHA512
	default:
		return crypto.SHA256
	}
}

// encryptAssertion replaces the assertion by its EncryptedData inside an
// EncryptedAssertion, encrypted for the SP certificate with AES-128-CBC and
// the RSA key transport keyTransport names (the default RSA-OAEP-MGF1P; the
// RSA 1.5 URI produces the transport the allow-list refuses), the PHP
// FakeSamlIdp::encryptAssertion.
func (f *FakeSamlIdp) encryptAssertion(doc *etree.Document, spCertPEM string, keyTransport string) {
	root := doc.Root()
	assertion := findChild(root, "Assertion")
	if assertion == nil {
		panic("fake saml idp: the response carries no assertion to encrypt")
	}

	wrapper := etree.NewDocument()
	wrapper.SetRoot(assertion.Copy())
	plain, err := wrapper.WriteToString()
	if err != nil {
		panic(fmt.Sprintf("fake saml idp: serializing the assertion: %v", err))
	}

	certBlock, _ := pem.Decode([]byte(spCertPEM))
	if certBlock == nil {
		panic("fake saml idp: the SP certificate is not a PEM block")
	}
	spCert, err := x509.ParseCertificate(certBlock.Bytes)
	if err != nil {
		panic(fmt.Sprintf("fake saml idp: parsing the SP certificate: %v", err))
	}

	var encrypter xmlenc.Encrypter
	if keyTransport == keyTransportRSA15 {
		rsa15 := xmlenc.PKCS1v15()
		rsa15.BlockCipher = xmlenc.AES128CBC
		encrypter = rsa15
	} else {
		oaep := xmlenc.OAEP()
		oaep.DigestMethod = xmlenc.SHA256
		oaep.BlockCipher = xmlenc.AES128CBC
		encrypter = oaep
	}

	encryptedData, err := encrypter.Encrypt(spCert, []byte(plain), nil)
	if err != nil {
		panic(fmt.Sprintf("fake saml idp: encrypting the assertion: %v", err))
	}

	encryptedAssertion := etree.NewElement("saml:EncryptedAssertion")
	encryptedAssertion.CreateAttr("xmlns:saml", "urn:oasis:names:tc:SAML:2.0:assertion")
	encryptedAssertion.AddChild(encryptedData)

	replaceChild(root, assertion, encryptedAssertion)
}

// LogoutOptions carries the options of the PHP FakeSamlIdp::logoutMessage.
type LogoutOptions struct {
	// Type is "request" (the default) or "response".
	Type string
	// Destination, when set, carries the Destination attribute.
	Destination *string
	// Issuer defaults to the fake's entity id.
	Issuer string
	// NameID defaults "user-1".
	NameID *string
	// SessionIndex, when set, carries the SessionIndex element.
	SessionIndex *string
	// InResponseTo defaults "_none" (response only).
	InResponseTo string
	// Issued defaults to now; NotOnOrAfter (request only) to now+300. A
	// pointer to zero removes the attribute.
	Issued          *int64
	NotOnOrAfter    *int64
	// Status defaults to the SAML success status (response only).
	Status string
	// ID defaults to a random value.
	ID string
	// Key signs the message; the default is the fake's signing pair.
	Key *KeyPair
	// SigAlg is the signature algorithm URI; the default is RSA-SHA256.
	SigAlg string
	// Binding is "redirect" (the default) or "post".
	Binding string
	// Sign defaults to true.
	Sign *bool
	// RelayState, when set, rides along.
	RelayState *string
	// Mutate rewrites the document after it is built (POST binding only).
	Mutate func(doc *etree.Document)
}

// LogoutDelivery is how a logout message travels: Query is the raw query
// string of the redirect binding, Form the POST fields of the POST binding.
type LogoutDelivery struct {
	Query string
	Form  map[string]string
}

// LogoutMessage answers a LogoutRequest or LogoutResponse and how to deliver
// it, the PHP FakeSamlIdp::logoutMessage.
func (f *FakeSamlIdp) LogoutMessage(o LogoutOptions) LogoutDelivery {
	msgType := o.Type
	if msgType == "" {
		msgType = "request"
	}

	now := time.Now()
	iso := func(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05Z") }

	id := o.ID
	if id == "" {
		id = "_l" + randHex(8)
	}

	issuer := SamlEntityID
	if o.Issuer != "" {
		issuer = o.Issuer
	}

	issued := now
	if o.Issued != nil && *o.Issued != 0 {
		issued = time.Unix(*o.Issued, 0)
	}

	destination := ""
	if o.Destination != nil {
		destination = *o.Destination
	}

	attrs := `ID="` + id + `" Version="2.0" IssueInstant="` + iso(issued) + `"`
	if destination != "" {
		attrs += ` Destination="` + destination + `"`
	}

	var xml, param string
	if msgType == "request" {
		notOnOrAfter := now.Add(300 * time.Second)
		notOnOrAfterAttr := ""
		if o.NotOnOrAfter == nil || *o.NotOnOrAfter != 0 {
			if o.NotOnOrAfter != nil {
				notOnOrAfter = time.Unix(*o.NotOnOrAfter, 0)
			}
			notOnOrAfterAttr = ` NotOnOrAfter="` + iso(notOnOrAfter) + `"`
		}

		sessionIndex := ""
		if o.SessionIndex != nil {
			sessionIndex = `<samlp:SessionIndex>` + *o.SessionIndex + `</samlp:SessionIndex>`
		}

		nameID := "user-1"
		if o.NameID != nil {
			nameID = *o.NameID
		}

		xml = `<samlp:LogoutRequest xmlns:samlp="urn:oasis:names:tc:SAML:2.0:protocol" xmlns:saml="urn:oasis:names:tc:SAML:2.0:assertion" ` + attrs + notOnOrAfterAttr + `>` +
			`<saml:Issuer>` + issuer + `</saml:Issuer><saml:NameID>` + nameID + `</saml:NameID>` +
			sessionIndex +
			`</samlp:LogoutRequest>`
		param = "SAMLRequest"
	} else {
		inResponseTo := o.InResponseTo
		if inResponseTo == "" {
			inResponseTo = "_none"
		}
		status := "urn:oasis:names:tc:SAML:2.0:status:Success"
		if o.Status != "" {
			status = o.Status
		}

		xml = `<samlp:LogoutResponse xmlns:samlp="urn:oasis:names:tc:SAML:2.0:protocol" xmlns:saml="urn:oasis:names:tc:SAML:2.0:assertion" ` + attrs +
			` InResponseTo="` + inResponseTo + `">` +
			`<saml:Issuer>` + issuer + `</saml:Issuer><samlp:Status><samlp:StatusCode Value="` + status + `"/></samlp:Status></samlp:LogoutResponse>`
		param = "SAMLResponse"
	}

	key := f.Signing
	if o.Key != nil {
		key = *o.Key
	}
	sigAlg := o.SigAlg
	if sigAlg == "" {
		sigAlg = sigAlgRSASHA256
	}
	sign := o.Sign == nil || *o.Sign

	if o.Binding == "post" {
		doc := etree.NewDocument()
		if err := doc.ReadFromString(xml); err != nil {
			panic(fmt.Sprintf("fake saml idp: parsing the logout message: %v", err))
		}
		if sign {
			doc.SetRoot(f.signElement(doc.Root(), key, sigAlg))
		}
		if o.Mutate != nil {
			o.Mutate(doc)
		}

		out, err := doc.WriteToString()
		if err != nil {
			panic(fmt.Sprintf("fake saml idp: serializing the logout message: %v", err))
		}

		form := map[string]string{param: base64.StdEncoding.EncodeToString([]byte(out))}
		if o.RelayState != nil {
			form["RelayState"] = *o.RelayState
		}

		return LogoutDelivery{Form: form}
	}

	encoded := base64.StdEncoding.EncodeToString(deflate([]byte(xml)))
	query := param + "=" + url.QueryEscape(encoded)
	if o.RelayState != nil {
		query += "&RelayState=" + url.QueryEscape(*o.RelayState)
	}
	if sign {
		query += "&SigAlg=" + url.QueryEscape(sigAlg)
		privateKey, err := parsePrivateKeyPEM(key.Key)
		if err != nil {
			panic(fmt.Sprintf("fake saml idp: parsing the signing key: %v", err))
		}

		hash := hashForSigAlg(sigAlg)
		hashed := hash.New()
		hashed.Write([]byte(query))
		signature, err := rsa.SignPKCS1v15(rand.Reader, requireRSA(privateKey, "saml idp"), hash, hashed.Sum(nil))
		if err != nil {
			panic(fmt.Sprintf("fake saml idp: signing the logout query: %v", err))
		}
		query += "&Signature=" + url.QueryEscape(base64.StdEncoding.EncodeToString(signature))
	}

	return LogoutDelivery{Query: query}
}

// findChild answers the direct child of root with the given tag.
func findChild(root *etree.Element, tag string) *etree.Element {
	for _, child := range root.ChildElements() {
		if child.Tag == tag {
			return child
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

// replaceChild swaps old by replacement inside root, keeping the position.
func replaceChild(root *etree.Element, old, replacement *etree.Element) {
	for i, child := range root.Child {
		if element, ok := child.(*etree.Element); ok && element == old {
			root.Child[i] = replacement

			return
		}
	}
}

// randHex answers n random bytes as hex, the PHP bin2hex(random_bytes(n)).
func randHex(n int) string {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		panic(fmt.Sprintf("fake saml idp: generating the random id: %v", err))
	}

	return fmt.Sprintf("%x", buf)
}

// xmlEscape escapes a value for an XML text node or attribute, the PHP
// htmlspecialchars with ENT_QUOTES | ENT_XML1.
func xmlEscape(value string) string {
	replacer := strings.NewReplacer(
		"&", "&amp;",
		"<", "&lt;",
		">", "&gt;",
		`"`, "&quot;",
		"'", "&apos;",
	)

	return replacer.Replace(value)
}

// toStringSlice answers the values of an attribute as a list, the PHP
// (array) cast on a string or a list.
func toStringSlice(value any) []string {
	switch typed := value.(type) {
	case string:
		return []string{typed}
	case []string:
		return typed
	default:
		return nil
	}
}

// deflate compresses s with the raw DEFLATE the redirect binding uses, the
// PHP gzdeflate.
func deflate(s []byte) []byte {
	var buf bytes.Buffer

	writer, err := flate.NewWriter(&buf, flate.DefaultCompression)
	if err != nil {
		panic(fmt.Sprintf("fake saml idp: deflate writer: %v", err))
	}
	if _, err := writer.Write(s); err != nil {
		panic(fmt.Sprintf("fake saml idp: deflate: %v", err))
	}
	if err := writer.Close(); err != nil {
		panic(fmt.Sprintf("fake saml idp: deflate close: %v", err))
	}

	return buf.Bytes()
}

