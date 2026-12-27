package identity

import (
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/beevik/etree"
	"github.com/crewjam/saml"
	"github.com/crewjam/saml/xmlenc"
	dsig "github.com/russellhaering/goxmldsig"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/passport"
)

// This file ports Ulams\Identity\Services\Saml\SamlLogout
// (api/packages/identity/src/Services/Saml/SamlLogout.php): single logout
// (plan 4.6), the two directions.
//
//   - SP-initiated: InitiateLogout ends the local session behind a token and
//     builds the signed LogoutRequest the browser takes to the IdP; the IdP's
//     LogoutResponse comes back to the SLO endpoint and HandleLogout sends the
//     browser to the allow-listed return URL.
//   - IdP-initiated: a LogoutRequest at the SLO endpoint ends every token of
//     the NameID (and SessionIndexes) and is answered with a signed
//     LogoutResponse.
//
// Every message from the IdP must be signed by one of the provider's
// certificates (redirect binding signature or an enveloped XML signature),
// name the IdP as issuer, be addressed to our SLO URL and be fresh; a
// LogoutRequest is accepted once (the saml_replays table).
//
// The PHP side parses into a DOMDocument and verifies with onelogin's Utils
// and xmlseclibs; the Go port parses into an etree document and verifies with
// crewjam/saml's XML-DSig stack (goxmldsig) and a hand-rolled redirect-binding
// signature check, matching the same reason codes.

// The kinds of a handled logout message, the SamlLogout::handle return array's
// kind values.
const (
	// LogoutKindRequest is an IdP-initiated LogoutRequest the SLO endpoint
	// handled: the tokens of the NameID were ended and a LogoutResponse was
	// built (Redirect) or the IdP offers no SLO response URL.
	LogoutKindRequest = "request"
	// LogoutKindResponse is the IdP's LogoutResponse to a LogoutRequest we
	// sent: the SP-initiated logout finished and Redirect is the return URL.
	LogoutKindResponse = "response"
)

// LogoutResult is the Go port of the SamlLogout::handle return array
// (kind:string,redirect:?string,revoked:int). The HTTP handler maps it to a
// redirect or a JSON answer.
type LogoutResult struct {
	// Kind is LogoutKindRequest or LogoutKindResponse.
	Kind string
	// Redirect is the URL the browser is sent to, or nil when there is none.
	Redirect *string
	// Revoked is how many tokens the LogoutRequest ended (IdP-initiated only).
	Revoked int
}

// InitiateLogout is the Go port of SamlLogout::initiate: it ends the IdP
// session's local side behind a token and answers the URL of the LogoutRequest
// for the IdP, or nil when the token did not come from this provider or the IdP
// offers no single logout.
func InitiateLogout(ctx context.Context, provider *IdentityProvider, samlCtx *SamlContext, tokenID string, returnTo string) (*string, error) {
	session, err := model.Query[IdentitySession]().
		WhereEq("provider_id", provider.ID).
		WhereEq("token_id", tokenID).
		WhereNull("ended_at").
		First(ctx)
	if err != nil {
		if db.IsNotFound(err) {
			return nil, nil
		}

		return nil, err
	}

	if samlString(providerSaml(provider), "slo_url") == "" {
		// The IdP offers no single logout: end the local session only.
		if err := model.Update(ctx, &session, db.Values{"ended_at": time.Now()}); err != nil {
			return nil, err
		}

		return nil, nil
	}

	sp, err := Settings(ctx, provider, samlCtx, false, false)
	if err != nil {
		return nil, err
	}

	options := []saml.LogoutRequestOption{}
	if session.SessionIndex != nil && *session.SessionIndex != "" {
		options = append(options, saml.WithSessionIndex(*session.SessionIndex))
	}
	if session.NameIDFormat != nil && *session.NameIDFormat != "" {
		options = append(options, withLogoutNameIDFormat(*session.NameIDFormat))
	}

	request, err := sp.MakeLogoutRequest(samlString(providerSaml(provider), "slo_url"), session.NameID, options...)
	if err != nil {
		return nil, NewSamlException(SamlMisconfigured)
	}

	target, err := sp.RedirectLogoutRequestURL(request, "")
	if err != nil {
		return nil, NewSamlException(SamlMisconfigured)
	}

	// The request waits for the IdP's answer in the database: another process
	// handles that request, so the session records the request's hash and the
	// return URL and ends.
	hash := sha256Hex(request.ID)
	if err := model.Update(ctx, &session, db.Values{
		"ended_at":            time.Now(),
		"logout_request_hash": &hash,
		"logout_return_to":    &returnTo,
	}); err != nil {
		return nil, err
	}

	redirect := target.String()

	return &redirect, nil
}

// HandleLogout is the Go port of SamlLogout::handle: it handles a message at
// the SLO endpoint. A SAMLRequest is an IdP-initiated LogoutRequest (it ends
// every token of the NameID and SessionIndexes and is answered with a signed
// LogoutResponse); a SAMLResponse is the IdP's answer to a LogoutRequest we
// sent (the browser is sent to the return URL). Exactly one of the two must be
// present. It refuses with a fixed reason code.
func HandleLogout(ctx context.Context, provider *IdentityProvider, samlCtx *SamlContext, r *web.Request) (LogoutResult, error) {
	post := r.Method == http.MethodPost
	if post {
		// The IdP posts the message as form data; parse it once so the values
		// below read the body the way $request->request does.
		_ = r.ParseForm()
	}

	var raw map[string]string
	if !post {
		raw = rawQuery(r.URL.RawQuery)
	}

	// value reads one message parameter: the form value on a POST, the
	// percent-decoded query value on a GET, nil when absent.
	value := func(key string) *string {
		if post {
			if values, ok := r.PostForm[key]; ok && len(values) > 0 {
				v := values[0]

				return &v
			}

			return nil
		}
		if v, ok := raw[key]; ok {
			decoded, err := url.QueryUnescape(v)
			if err != nil {
				decoded = v
			}

			return &decoded
		}

		return nil
	}

	samlRequest := value("SAMLRequest")
	samlResponse := value("SAMLResponse")
	hasRequest := samlRequest != nil
	hasResponse := samlResponse != nil
	if hasRequest == hasResponse {
		return LogoutResult{}, NewSamlException(SamlInvalid)
	}

	if err := AssertConfigured(provider); err != nil {
		return LogoutResult{}, err
	}

	if hasRequest {
		return handleRequest(ctx, provider, samlCtx, samlRequest, value("RelayState"), post, raw)
	}

	return handleResponse(ctx, provider, samlCtx, samlResponse, post, raw)
}

// handleRequest is the Go port of SamlLogout::handleRequest: an IdP-initiated
// LogoutRequest. It verifies the signature, issuer, destination and freshness,
// accepts the request once, ends every token of the NameID (and the named
// SessionIndexes) and answers with a signed LogoutResponse when the IdP offers
// a single logout endpoint.
func handleRequest(ctx context.Context, provider *IdentityProvider, samlCtx *SamlContext, encoded *string, relayState *string, post bool, raw map[string]string) (LogoutResult, error) {
	doc, err := loadSamlMessage(ctx, encoded, post)
	if err != nil {
		return LogoutResult{}, err
	}
	root := doc.Root()
	if root.Tag != "LogoutRequest" || root.NamespaceURI() != samlpNS {
		return LogoutResult{}, NewSamlException(SamlInvalid)
	}

	certs := idpSigningCerts(provider)
	allowSha1 := samlBool(providerSaml(provider), "allow_sha1")
	if err := assertSigned(doc, "SAMLRequest", post, raw, certs, allowSha1); err != nil {
		return LogoutResult{}, err
	}
	if err := assertEnvelope(ctx, provider, samlCtx, doc, true); err != nil {
		return LogoutResult{}, err
	}

	id := strings.TrimSpace(root.SelectAttrValue("ID", ""))
	issued, err := parseSAML2Time(root.SelectAttrValue("IssueInstant", ""))
	if err != nil {
		return LogoutResult{}, NewSamlException(SamlInvalid)
	}
	cfg := ConfigFrom(ctx).SAML
	// the request is accepted until its IssueInstant plus the maximum age and
	// the clock skew, the SamlLogout::expiry
	expires := issued.Add(cfg.MaxAge + cfg.ClockSkew).Unix()
	if err := Remember(ctx, provider, "logout:"+id, expires); err != nil {
		return LogoutResult{}, err
	}

	nameID, indexes, err := logoutPrincipal(root, provider)
	if err != nil {
		return LogoutResult{}, err
	}
	if nameID == "" {
		return LogoutResult{}, NewSamlException(SamlNoNameID)
	}

	revoked, err := revokeSessions(ctx, provider, nameID, indexes)
	if err != nil {
		return LogoutResult{}, err
	}

	saml := providerSaml(provider)
	target := samlString(saml, "slo_response_url")
	if target == "" {
		target = samlString(saml, "slo_url")
	}

	var redirect *string
	if target != "" {
		sp, err := Settings(ctx, provider, samlCtx, false, false)
		if err != nil {
			return LogoutResult{}, err
		}
		response, err := sp.MakeLogoutResponse(target, id)
		if err != nil {
			return LogoutResult{}, NewSamlException(SamlMisconfigured)
		}
		relay := ""
		if relayState != nil && len(*relayState) <= 512 {
			relay = *relayState
		}
		targetURL, err := sp.RedirectLogoutResponseURL(response, relay)
		if err != nil {
			return LogoutResult{}, NewSamlException(SamlMisconfigured)
		}
		s := targetURL.String()
		redirect = &s
	}

	return LogoutResult{Kind: LogoutKindRequest, Redirect: redirect, Revoked: revoked}, nil
}

// handleResponse is the Go port of SamlLogout::handleResponse: the IdP's
// LogoutResponse to a LogoutRequest we sent. It verifies the signature, issuer,
// destination, freshness and the Success status, then claims the waiting
// session by its request hash — only the request that clears the hash wins —
// and answers the return URL it stored.
func handleResponse(ctx context.Context, provider *IdentityProvider, samlCtx *SamlContext, encoded *string, post bool, raw map[string]string) (LogoutResult, error) {
	doc, err := loadSamlMessage(ctx, encoded, post)
	if err != nil {
		return LogoutResult{}, err
	}
	root := doc.Root()
	if root.Tag != "LogoutResponse" || root.NamespaceURI() != samlpNS {
		return LogoutResult{}, NewSamlException(SamlInvalid)
	}

	certs := idpSigningCerts(provider)
	allowSha1 := samlBool(providerSaml(provider), "allow_sha1")
	if err := assertSigned(doc, "SAMLResponse", post, raw, certs, allowSha1); err != nil {
		return LogoutResult{}, err
	}
	if err := assertEnvelope(ctx, provider, samlCtx, doc, false); err != nil {
		return LogoutResult{}, err
	}

	inResponseTo := strings.TrimSpace(root.SelectAttrValue("InResponseTo", ""))
	hash := sha256Hex(inResponseTo)

	var session *IdentitySession
	if inResponseTo != "" {
		// the waiting session: the one whose LogoutRequest hash matches and
		// that ended within the single logout window
		cutoff := time.Now().Add(-ConfigFrom(ctx).SAML.SLOTTl)
		found, err := model.Query[IdentitySession]().
			WhereEq("provider_id", provider.ID).
			WhereEq("logout_request_hash", hash).
			WhereGe("ended_at", cutoff).
			First(ctx)
		if err != nil && !db.IsNotFound(err) {
			return LogoutResult{}, err
		}
		if err == nil {
			session = &found
		}
	}

	// an answer counts once: only the request that clears the hash wins
	won := 0
	if session != nil {
		count, err := model.Query[IdentitySession]().
			WhereEq("id", session.ID).
			WhereEq("logout_request_hash", hash).
			Update(ctx, db.Values{"logout_request_hash": nil})
		if err != nil {
			return LogoutResult{}, err
		}
		won = int(count)
	}

	if won != 1 || session.LogoutReturnTo == nil || *session.LogoutReturnTo == "" {
		return LogoutResult{}, NewSamlException(SamlInResponseTo)
	}

	redirect := *session.LogoutReturnTo

	return LogoutResult{Kind: LogoutKindResponse, Redirect: &redirect, Revoked: 0}, nil
}

// loadSamlMessage is the shared first step of both directions: it decodes the
// base64 message (deflated on the redirect binding) and parses it, refusing a
// message that is too large, badly encoded or not XML.
func loadSamlMessage(ctx context.Context, encoded *string, post bool) (*etree.Document, error) {
	xml, err := SamlDecode(ctx, encoded, !post)
	if err != nil {
		return nil, err
	}

	return SamlLoad(xml)
}

// assertSigned is the Go port of SamlLogout::assertSigned: the signature of a
// message from the IdP — a redirect binding signature over the raw query (GET)
// or an enveloped XML signature (POST) — made with one of the provider's
// certificates and an allowed algorithm.
func assertSigned(doc *etree.Document, msgType string, post bool, raw map[string]string, certs []*x509.Certificate, allowSha1 bool) error {
	if post {
		return assertEnvelopeSignature(doc, certs, allowSha1)
	}

	return assertRedirectSignature(raw, msgType, certs, allowSha1)
}

// assertRedirectSignature is the Go port of the redirect binding branch of
// SamlLogout::assertSigned: the signature is over the query string exactly as
// it was sent (the values still percent-encoded), with one of the provider's
// certificates and an allowed algorithm.
func assertRedirectSignature(raw map[string]string, msgType string, certs []*x509.Certificate, allowSha1 bool) error {
	encodedAlg, hasAlg := raw["SigAlg"]
	encodedSignature, hasSig := raw["Signature"]
	if !hasAlg || !hasSig {
		return NewSamlException(SamlUnsigned)
	}

	alg, err := url.QueryUnescape(encodedAlg)
	if err != nil {
		return NewSamlException(SamlSignatureInvalid)
	}
	if alg == sha1Signature {
		if !allowSha1 {
			return NewSamlException(SamlSha1NotAllowed)
		}
	} else if !slices.Contains(signatureAlgorithms, alg) {
		return NewSamlException(SamlAlgorithmNotAllowed)
	}

	decodedSignature, err := url.QueryUnescape(encodedSignature)
	if err != nil {
		return NewSamlException(SamlSignatureInvalid)
	}
	signature, err := base64.StdEncoding.DecodeString(decodedSignature)
	if err != nil {
		return NewSamlException(SamlSignatureInvalid)
	}

	rawMessage, hasMessage := raw[msgType]
	if !hasMessage {
		return NewSamlException(SamlSignatureInvalid)
	}

	// the signed string is made of the values exactly as they were sent (still
	// percent-encoded)
	message := msgType + "=" + rawMessage
	if relay, ok := raw["RelayState"]; ok {
		message += "&RelayState=" + relay
	}
	message += "&SigAlg=" + encodedAlg

	if verifyQueryStringSignature(alg, message, signature, certs) {
		return nil
	}

	return NewSamlException(SamlSignatureInvalid)
}

// assertEnvelopeSignature is the Go port of SamlLogout::assertEnvelopeSignature:
// the POST binding's enveloped XML signature. Every algorithm must be on the
// allow-list, every ID in the document must be unique, there must be exactly
// one signature that is a direct child of the root and references the root, and
// the signature must verify against one of the provider's certificates.
func assertEnvelopeSignature(doc *etree.Document, certs []*x509.Certificate, allowSha1 bool) error {
	if _, err := SamlAssertAlgorithms(doc, allowSha1); err != nil {
		return err
	}
	root := doc.Root()

	// an element anywhere that reuses the id of the signed one is how a
	// signature gets pointed at the wrong element
	ids := []string{}
	collectIDAttributes(root, &ids)
	seen := map[string]bool{}
	unique := 0
	for _, id := range ids {
		if !seen[id] {
			seen[id] = true
			unique++
		}
	}
	if len(ids) != unique {
		return NewSamlException(SamlSignatureStructure)
	}

	signatures := findByNamespace(root, dsNS, "Signature")
	if len(signatures) == 0 {
		return NewSamlException(SamlUnsigned)
	}
	direct := []*etree.Element{}
	for _, child := range root.ChildElements() {
		if child.NamespaceURI() == dsNS && child.Tag == "Signature" {
			direct = append(direct, child)
		}
	}
	if len(signatures) != 1 || len(direct) != 1 {
		return NewSamlException(SamlSignatureStructure)
	}

	references := []*etree.Element{}
	for _, child := range direct[0].ChildElements() {
		if child.NamespaceURI() != dsNS || child.Tag != "SignedInfo" {
			continue
		}
		for _, ref := range child.ChildElements() {
			if ref.NamespaceURI() == dsNS && ref.Tag == "Reference" {
				references = append(references, ref)
			}
		}
	}
	rootID := root.SelectAttrValue("ID", "")
	if len(references) != 1 {
		return NewSamlException(SamlSignatureStructure)
	}
	if uri := references[0].SelectAttrValue("URI", ""); uri != "" && uri != "#"+rootID {
		return NewSamlException(SamlSignatureStructure)
	}

	store := dsig.MemoryX509CertificateStore{Roots: certs}
	validation := dsig.NewDefaultValidationContext(&store)
	validation.IdAttribute = "ID"
	if _, err := validation.Validate(root); err != nil {
		return NewSamlException(SamlSignatureInvalid)
	}

	return nil
}

// assertEnvelope is the Go port of SamlLogout::assertEnvelope: the issuer,
// destination and freshness of a LogoutRequest or LogoutResponse. The issuer
// must be the IdP, the destination our SLO URL, the message fresh, and a
// LogoutResponse must carry the Success status.
func assertEnvelope(ctx context.Context, provider *IdentityProvider, samlCtx *SamlContext, doc *etree.Document, isRequest bool) error {
	cfg := ConfigFrom(ctx).SAML
	skew := cfg.ClockSkew
	maxAge := cfg.MaxAge
	now := time.Now()

	if err := SamlAssertNoCommentsInValues(doc); err != nil {
		return err
	}
	root := doc.Root()

	issuers := findByNamespace(root, samlNS, "Issuer")
	if len(issuers) != 1 || strings.TrimSpace(issuers[0].Text()) != samlString(providerSaml(provider), "entity_id") {
		return NewSamlException(SamlIssuer)
	}
	if strings.TrimSpace(root.SelectAttrValue("Destination", "")) != samlCtx.SLOURL(provider.Slug) {
		return NewSamlException(SamlDestination)
	}
	if strings.TrimSpace(root.SelectAttrValue("ID", "")) == "" {
		return NewSamlException(SamlInvalid)
	}

	issued, err := parseSAML2Time(root.SelectAttrValue("IssueInstant", ""))
	if err != nil {
		return NewSamlException(SamlInvalid)
	}
	if isRequest {
		if attribute := root.SelectAttr("NotOnOrAfter"); attribute != nil {
			notOnOrAfter, err := parseSAML2Time(attribute.Value)
			if err != nil {
				return NewSamlException(SamlInvalid)
			}
			if !notOnOrAfter.Add(skew).After(now) {
				return NewSamlException(SamlExpired)
			}
		}
	}
	if issued.After(now.Add(skew)) {
		return NewSamlException(SamlNotYetValid)
	}
	if issued.Add(maxAge + skew).Before(now) {
		return NewSamlException(SamlTooOld)
	}

	if !isRequest {
		statusCode := (*etree.Element)(nil)
		for _, status := range findByNamespace(root, samlpNS, "Status") {
			if code := directChild(status, samlpNS, "StatusCode"); code != nil {
				statusCode = code

				break
			}
		}
		if statusCode == nil || statusCode.SelectAttrValue("Value", "") != saml.StatusSuccess {
			return NewSamlException(SamlNotSuccess)
		}
	}

	return nil
}

// revokeSessions is the Go port of SamlLogout::revoke: it revokes the tokens of
// the open sessions of a NameID (all of them, or those of the named
// SessionIndexes) and ends them, answering how many sessions it ended.
func revokeSessions(ctx context.Context, provider *IdentityProvider, nameID string, sessionIndexes []string) (int, error) {
	query := model.Query[IdentitySession]().
		WhereEq("provider_id", provider.ID).
		WhereEq("name_id", nameID).
		WhereNull("ended_at")
	if len(sessionIndexes) > 0 {
		query = query.WhereIn("session_index", sessionIndexes)
	}

	sessions, err := query.Get(ctx)
	if err != nil {
		return 0, err
	}
	if len(sessions) == 0 {
		return 0, nil
	}

	tokenIDs := make([]string, 0, len(sessions))
	sessionIDs := make([]int64, 0, len(sessions))
	for _, session := range sessions {
		tokenIDs = append(tokenIDs, session.TokenID)
		sessionIDs = append(sessionIDs, session.ID)
	}

	// the provider's tokens stop working with the session
	if _, err := model.Query[passport.AccessToken]().
		WhereIn("id", tokenIDs).
		Update(ctx, db.Values{"revoked": true}); err != nil {
		return 0, err
	}
	if _, err := model.Query[IdentitySession]().
		WhereIn("id", sessionIDs).
		Update(ctx, db.Values{"ended_at": time.Now()}); err != nil {
		return 0, err
	}

	return len(sessions), nil
}

// logoutPrincipal is the Go port of the LogoutRequest::getNameId and
// ::getSessionIndexes extraction: it reads the NameID (decrypting an
// EncryptedID with the service provider key) and the SessionIndexes of a
// LogoutRequest. A principal it cannot read is the no-name-id refusal.
func logoutPrincipal(root *etree.Element, provider *IdentityProvider) (string, []string, error) {
	nameID := ""
	if nameIDElement := directChild(root, samlNS, "NameID"); nameIDElement != nil {
		nameID = strings.TrimSpace(nameIDElement.Text())
	} else if encryptedID := directChild(root, samlNS, "EncryptedID"); encryptedID != nil {
		decrypted, err := decryptLogoutNameID(encryptedID, provider)
		if err != nil {
			return "", nil, NewSamlException(SamlNoNameID)
		}
		nameID = decrypted
	}

	indexes := []string{}
	for _, element := range findByNamespace(root, samlpNS, "SessionIndex") {
		if value := strings.TrimSpace(element.Text()); value != "" {
			indexes = append(indexes, value)
		}
	}

	return nameID, indexes, nil
}

// decryptLogoutNameID decrypts the saml:EncryptedID of a LogoutRequest with the
// service provider's private key and answers the NameID it holds. The PHP side
// does this with onelogin's LogoutRequest::getNameId; the Go port uses the
// crewjam/saml XML encryption stack.
func decryptLogoutNameID(encryptedID *etree.Element, provider *IdentityProvider) (string, error) {
	if provider.SAMLSPKey == nil || provider.SAMLSPKey.Value == "" {
		return "", errors.New("the provider has no service provider key")
	}
	spKey, err := parsePrivateKeyPEM(provider.SAMLSPKey.Value)
	if err != nil {
		return "", err
	}

	encryptedData := directChild(encryptedID, xencNS, "EncryptedData")
	if encryptedData == nil {
		return "", errors.New("the EncryptedID holds no EncryptedData")
	}

	// the EncryptedKey candidates: those beside the EncryptedData and those in
	// its KeyInfo
	keyElements := encryptedID.FindElements("./EncryptedKey")
	keyElements = append(keyElements, encryptedData.FindElements("./KeyInfo/EncryptedKey")...)

	var plaintext []byte
	if len(keyElements) == 0 {
		// no EncryptedKey: the service provider key decrypts the data directly
		plaintext, err = xmlenc.Decrypt(spKey, encryptedData)
	} else {
		// the EncryptedKey wraps the content key: unwrap it, then decrypt
		contentKey, err := xmlenc.Decrypt(spKey, keyElements[0])
		if err != nil {
			return "", err
		}
		plaintext, err = xmlenc.Decrypt(contentKey, encryptedData)
	}
	if err != nil {
		return "", err
	}

	doc := etree.NewDocument()
	if err := doc.ReadFromBytes(plaintext); err != nil {
		return "", err
	}
	plainRoot := doc.Root()
	if plainRoot == nil || plainRoot.NamespaceURI() != samlNS || plainRoot.Tag != "NameID" {
		return "", errors.New("the EncryptedID holds no NameID")
	}

	return strings.TrimSpace(plainRoot.Text()), nil
}

// idpSigningCerts answers the provider's trusted IdP certificates as parsed
// X.509 certificates, the Go counterpart of the PHP array_map over
// saml_idp_certs. A certificate that does not parse is skipped, the PHP
// try/catch around the key load.
func idpSigningCerts(provider *IdentityProvider) []*x509.Certificate {
	certs := []*x509.Certificate{}
	if provider.SAMLIDPCerts == nil {
		return certs
	}
	for _, entry := range provider.SAMLIDPCerts.V {
		pem, _ := entry["pem"].(string)
		cert, err := parseCertificatePEM(pem)
		if err != nil {
			continue
		}
		certs = append(certs, cert)
	}

	return certs
}

// verifyQueryStringSignature verifies a redirect binding signature: the RSA
// signature over the message string with the algorithm the SigAlg names, made
// with one of the certificates.
func verifyQueryStringSignature(alg string, message string, signature []byte, certs []*x509.Certificate) bool {
	var hashFunc crypto.Hash
	switch alg {
	case sha1Signature:
		hashFunc = crypto.SHA1
	case "http://www.w3.org/2001/04/xmldsig-more#rsa-sha384":
		hashFunc = crypto.SHA384
	case "http://www.w3.org/2001/04/xmldsig-more#rsa-sha512":
		hashFunc = crypto.SHA512
	default:
		hashFunc = crypto.SHA256
	}

	hashed := hashFunc.New()
	hashed.Write([]byte(message))
	digest := hashed.Sum(nil)

	for _, cert := range certs {
		rsaKey, ok := cert.PublicKey.(*rsa.PublicKey)
		if !ok {
			continue
		}
		if err := rsa.VerifyPKCS1v15(rsaKey, hashFunc, digest, signature); err == nil {
			return true
		}
	}

	return false
}

// rawQuery is the Go port of SamlLogout::rawQuery: the query string as it was
// sent — keys decoded, values left percent-encoded, because the redirect
// binding's signature is over those exact bytes. The first occurrence of a key
// wins.
func rawQuery(rawQuery string) map[string]string {
	out := map[string]string{}
	for _, pair := range strings.Split(rawQuery, "&") {
		if pair == "" {
			continue
		}
		key, value, _ := strings.Cut(pair, "=")
		decoded, err := url.QueryUnescape(key)
		if err != nil {
			decoded = key
		}
		if _, exists := out[decoded]; !exists {
			out[decoded] = value
		}
	}

	return out
}

// parseSAML2Time parses a SAML2 timestamp (xs:dateTime) the way the PHP
// Utils::parseSAML2Time does, with the crewjam/saml RelaxedTime that reads the
// UTC, "Z" and offset forms SAML documents carry.
func parseSAML2Time(value string) (time.Time, error) {
	var relaxed saml.RelaxedTime
	if err := relaxed.UnmarshalText([]byte(value)); err != nil {
		return time.Time{}, err
	}

	return time.Time(relaxed), nil
}

// sha256Hex is the lower-case SHA-256 of a string, the PHP hash('sha256', …).
func sha256Hex(value string) string {
	sum := sha256.Sum256([]byte(value))

	return hex.EncodeToString(sum[:])
}

// withLogoutNameIDFormat sets the NameID format of a LogoutRequest, the Go
// counterpart of the onelogin LogoutRequest's $nameIdFormat argument.
func withLogoutNameIDFormat(format string) saml.LogoutRequestOption {
	return func(request *saml.LogoutRequest) {
		if request.NameID != nil {
			request.NameID.Format = format
		}
	}
}