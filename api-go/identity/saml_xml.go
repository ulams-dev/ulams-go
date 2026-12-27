package identity

import (
	"bytes"
	"compress/flate"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"io"
	"regexp"
	"slices"
	"strings"

	"github.com/beevik/etree"
)

// This file ports Ulams\Identity\Services\Saml\SamlXml: the checks on raw SAML
// XML that run before and next to the library's own validation — size,
// encoding, DOCTYPE, the allow-lists of signature, digest, transform and
// encryption algorithms (plan 4.3), and comments inside values.
//
// The PHP side parses into a DOMDocument and queries it with DOMXPath; the Go
// port parses into an etree document (the library crewjam/saml's XML tree) and
// walks it, matching elements by namespace URI and local name rather than by
// the XPath the PHP queries use.

// The SAML and XML namespace URIs the checks match on, the Go port of
// SamlXml::NS.
const (
	samlpNS = "urn:oasis:names:tc:SAML:2.0:protocol"
	samlNS  = "urn:oasis:names:tc:SAML:2.0:assertion"
	dsNS    = "http://www.w3.org/2000/09/xmldsig#"
	xencNS  = "http://www.w3.org/2001/04/xmlenc#"
	mdNS    = "urn:oasis:names:tc:SAML:2.0:metadata"
)

// The signature, digest, canonicalisation, transform and encryption algorithm
// allow-lists, the Go port of the SamlXml constants. The URIs are the
// xmlseclibs ones the PHP side lists.
var (
	// signatureAlgorithms allows RSA-SHA256, -384 and -512 (SamlXml::SIGNATURE_ALGORITHMS).
	signatureAlgorithms = []string{
		"http://www.w3.org/2001/04/xmldsig-more#rsa-sha256",
		"http://www.w3.org/2001/04/xmldsig-more#rsa-sha384",
		"http://www.w3.org/2001/04/xmldsig-more#rsa-sha512",
	}
	// sha1Signature is SamlXml::SHA1_SIGNATURE.
	sha1Signature = "http://www.w3.org/2000/09/xmldsig#rsa-sha1"
	// digestAlgorithms allows SHA-256, -384 and -512 (SamlXml::DIGEST_ALGORITHMS).
	digestAlgorithms = []string{
		"http://www.w3.org/2001/04/xmlenc#sha256",
		"http://www.w3.org/2001/04/xmldsig-more#sha384",
		"http://www.w3.org/2001/04/xmlenc#sha512",
	}
	// sha1Digest is SamlXml::SHA1_DIGEST.
	sha1Digest = "http://www.w3.org/2000/09/xmldsig#sha1"
	// transforms allows the enveloped signature plus the two exclusive
	// canonicalisations and the inclusive one some IdPs use (SamlXml::TRANSFORMS).
	transforms = []string{
		"http://www.w3.org/2000/09/xmldsig#enveloped-signature",
		"http://www.w3.org/2001/10/xml-exc-c14n#",
		"http://www.w3.org/TR/2001/REC-xml-c14n-20010315",
	}
	// canonicalizations allows the two exclusive canonicalisations
	// (SamlXml::CANONICALIZATIONS).
	canonicalizations = []string{
		"http://www.w3.org/2001/10/xml-exc-c14n#",
		"http://www.w3.org/TR/2001/REC-xml-c14n-20010315",
	}
	// keyTransport allows the two RSA-OAEP key transports; RSA 1.5 key
	// transport is Bleichenbacher-prone (SamlXml::KEY_TRANSPORT).
	keyTransport = []string{
		"http://www.w3.org/2001/04/xmlenc#rsa-oaep-mgf1p",
		"http://www.w3.org/2001/04/xmlenc#rsa-oaep",
	}
	// dataEncryption allows the AES-CBC and AES-GCM block ciphers; 3DES is weak
	// (SamlXml::DATA_ENCRYPTION).
	dataEncryption = []string{
		"http://www.w3.org/2001/04/xmlenc#aes128-cbc",
		"http://www.w3.org/2001/04/xmlenc#aes192-cbc",
		"http://www.w3.org/2001/04/xmlenc#aes256-cbc",
		"http://www.w3.org/2009/xmlenc11#aes128-gcm",
		"http://www.w3.org/2009/xmlenc11#aes192-gcm",
		"http://www.w3.org/2009/xmlenc11#aes256-gcm",
		"http://www.w3.org/2009/xmldsig11#aes128-gcm",
		"http://www.w3.org/2009/xmldsig11#aes192-gcm",
		"http://www.w3.org/2009/xmldsig11#aes256-gcm",
	}
)

// SamlDecode is the Go port of SamlXml::decode: it decodes a base64 message
// (optionally deflated, as in the redirect binding) with a size limit and
// without a DOCTYPE or entity declaration. A nil or empty input, invalid
// base64, an oversized body or a DOCTYPE is refused.
func SamlDecode(ctx context.Context, encoded *string, inflate bool) (string, error) {
	limit := ConfigFrom(ctx).SAML.MaxBodyBytes
	if encoded == nil || *encoded == "" {
		return "", NewSamlException(SamlBadEncoding)
	}
	if len(*encoded) > limit {
		return "", NewSamlException(SamlTooLarge)
	}

	xml, err := base64.StdEncoding.DecodeString(*encoded)
	if err != nil || len(xml) == 0 {
		return "", NewSamlException(SamlBadEncoding)
	}

	if inflate {
		// the redirect binding deflates; the output is capped, so a deflate
		// bomb comes back as not-ok
		if inflated, ok := inflateRaw(xml, limit*4); ok {
			xml = inflated
		} else if !strings.HasPrefix(strings.TrimLeft(string(xml), " \t\n\r\x00\x0B"), "<") {
			return "", NewSamlException(SamlBadEncoding)
		}
	}

	if len(xml) > limit*4 {
		return "", NewSamlException(SamlTooLarge)
	}
	if err := SamlAssertNoDoctype(string(xml)); err != nil {
		return "", err
	}

	return string(xml), nil
}

// inflateRaw decompresses raw deflate data (the PHP gzinflate) and reports
// whether it succeeded within the cap. A payload that decompresses past the cap
// (a deflate bomb) or that is not valid deflate reports false.
func inflateRaw(data []byte, cap int) ([]byte, bool) {
	reader := flate.NewReader(bytes.NewReader(data))
	defer func() { _ = reader.Close() }()

	out, err := io.ReadAll(io.LimitReader(reader, int64(cap)+1))
	if err != nil && err != io.EOF {
		return nil, false
	}
	if len(out) > cap {
		return nil, false
	}

	return out, true
}

// SamlAssertNoDoctype is the Go port of SamlXml::assertNoDoctype: a DOCTYPE or
// an entity declaration is refused. UTF-16 text would hide the marker from a
// byte search: the parser rejects those after parsing.
func SamlAssertNoDoctype(xml string) error {
	lower := strings.ToLower(xml)
	if strings.Contains(lower, "<!doctype") || strings.Contains(lower, "<!entity") {
		return NewSamlException(SamlDoctype)
	}

	return nil
}

// SamlLoad is the Go port of SamlXml::load: it parses XML into an etree
// document, refusing a DOCTYPE and a document without a root element.
func SamlLoad(xml string) (*etree.Document, error) {
	if err := SamlAssertNoDoctype(xml); err != nil {
		return nil, err
	}

	doc := etree.NewDocument()
	if err := doc.ReadFromBytes([]byte(xml)); err != nil {
		return nil, NewSamlException(SamlInvalidXML)
	}
	if doc.Root() == nil {
		return nil, NewSamlException(SamlInvalidXML)
	}

	return doc, nil
}

// SamlAssertAlgorithms is the Go port of SamlXml::assertAlgorithms: every
// signature, digest, canonicalisation and transform algorithm named anywhere in
// the document must be on the allow-list; SHA-1 only when the provider opted
// in. It reports whether SHA-1 is in use.
func SamlAssertAlgorithms(doc *etree.Document, allowSha1 bool) (bool, error) {
	root := doc.Root()
	sha1 := false

	for _, el := range findByNamespace(root, dsNS, "SignatureMethod") {
		alg := strings.TrimSpace(el.SelectAttrValue("Algorithm", ""))
		if alg == sha1Signature {
			sha1 = true

			continue
		}
		if !slices.Contains(signatureAlgorithms, alg) {
			return false, NewSamlException(SamlAlgorithmNotAllowed)
		}
	}
	for _, el := range findByNamespace(root, dsNS, "DigestMethod") {
		alg := strings.TrimSpace(el.SelectAttrValue("Algorithm", ""))
		if alg == sha1Digest {
			sha1 = true

			continue
		}
		if !slices.Contains(digestAlgorithms, alg) {
			return false, NewSamlException(SamlAlgorithmNotAllowed)
		}
	}
	for _, el := range findByNamespace(root, dsNS, "CanonicalizationMethod") {
		alg := strings.TrimSpace(el.SelectAttrValue("Algorithm", ""))
		if !slices.Contains(canonicalizations, alg) {
			return false, NewSamlException(SamlAlgorithmNotAllowed)
		}
	}
	for _, el := range findByNamespace(root, dsNS, "Transform") {
		alg := strings.TrimSpace(el.SelectAttrValue("Algorithm", ""))
		if !slices.Contains(transforms, alg) {
			return false, NewSamlException(SamlAlgorithmNotAllowed)
		}
	}

	if sha1 && !allowSha1 {
		return false, NewSamlException(SamlSha1NotAllowed)
	}

	return sha1, nil
}

// SamlAssertEncryptionAlgorithms is the Go port of
// SamlXml::assertEncryptionAlgorithms: the algorithms that wrap and encrypt an
// assertion, checked on the document as received.
func SamlAssertEncryptionAlgorithms(doc *etree.Document) error {
	root := doc.Root()

	for _, el := range findByNamespace(root, xencNS, "EncryptedKey") {
		if em := directChild(el, xencNS, "EncryptionMethod"); em != nil {
			if alg := strings.TrimSpace(em.SelectAttrValue("Algorithm", "")); !slices.Contains(keyTransport, alg) {
				return NewSamlException(SamlAlgorithmNotAllowed)
			}
		}
	}
	for _, el := range findByNamespace(root, xencNS, "EncryptedData") {
		if em := directChild(el, xencNS, "EncryptionMethod"); em != nil {
			if alg := strings.TrimSpace(em.SelectAttrValue("Algorithm", "")); !slices.Contains(dataEncryption, alg) {
				return NewSamlException(SamlAlgorithmNotAllowed)
			}
		}
	}

	return nil
}

// SamlAssertNoCommentsInValues is the Go port of
// SamlXml::assertNoCommentsInValues: a comment inside a NameID, AttributeValue,
// Issuer or Audience is the "comment injection" trick — a parser that keeps the
// text before the comment reads another identity than the one that was signed.
// Such documents are refused outright.
func SamlAssertNoCommentsInValues(doc *etree.Document) error {
	root := doc.Root()
	for _, name := range []string{"NameID", "AttributeValue", "Issuer", "Audience"} {
		for _, el := range findByNamespace(root, samlNS, name) {
			if hasCommentDescendant(el) {
				return NewSamlException(SamlCommentInValue)
			}
		}
	}

	return nil
}

// SamlFingerprint is the Go port of SamlXml::fingerprint: the lower-case
// SHA-256 of the certificate's DER bytes, from a PEM or a bare base64 body. A
// body that is not valid base64 fingerprints as the empty string, the PHP
// (string) base64_decode(..., true) cast.
func SamlFingerprint(pemOrBody string) string {
	der, err := base64.StdEncoding.DecodeString(SamlCertBody(pemOrBody))
	if err != nil {
		der = nil
	}
	sum := sha256.Sum256(der)

	return hex.EncodeToString(sum[:])
}

// certHeaderFooter matches the PEM certificate header and footer lines.
var certHeaderFooter = regexp.MustCompile(`-----(?:BEGIN|END) CERTIFICATE-----`)

// whitespace matches any run of whitespace.
var whitespace = regexp.MustCompile(`\s+`)

// SamlCertBody is the Go port of SamlXml::certBody: the base64 body of a
// certificate without header, footer and whitespace.
func SamlCertBody(pem string) string {
	pem = certHeaderFooter.ReplaceAllString(pem, "")

	return whitespace.ReplaceAllString(pem, "")
}

// findByNamespace returns every element in the tree whose namespace URI and
// local name match, in document order. It is the Go counterpart of the XPath
// queries the PHP checks use, matching by namespace URI rather than by prefix.
func findByNamespace(root *etree.Element, nsURI, localName string) []*etree.Element {
	var found []*etree.Element

	var walk func(el *etree.Element)
	walk = func(el *etree.Element) {
		if el.NamespaceURI() == nsURI && el.Tag == localName {
			found = append(found, el)
		}
		for _, child := range el.ChildElements() {
			walk(child)
		}
	}

	if root != nil {
		walk(root)
	}

	return found
}

// directChild returns the first child element of el whose namespace URI and
// local name match, or nil.
func directChild(el *etree.Element, nsURI, localName string) *etree.Element {
	for _, child := range el.ChildElements() {
		if child.NamespaceURI() == nsURI && child.Tag == localName {
			return child
		}
	}

	return nil
}

// hasCommentDescendant reports whether the element holds an XML comment at any
// depth below it.
func hasCommentDescendant(el *etree.Element) bool {
	for _, child := range el.Child {
		switch c := child.(type) {
		case *etree.Comment:
			return true
		case *etree.Element:
			if hasCommentDescendant(c) {
				return true
			}
		}
	}

	return false
}