package identity_test

// This file ports the PHP SamlLogoutTest
// (api/packages/identity/tests/Feature/SamlLogoutTest.php): single logout
// (plan 4.6), started here and started by the identity provider, and every
// way a message can be wrong. The IdP HTTP is faked in memory by the harness,
// so no test needs an external service.

import (
	"bytes"
	"compress/flate"
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/beevik/etree"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/webtest"

	"app/identity"
	identitytest "app/identity/testing"
	"app/tenancy"
)

// logoutSloURL answers the single logout endpoint of the acme-saml provider on
// host, the PHP SamlLogoutTest's SLO constant. The endpoint is built from the
// request host the way SamlContext::sloUrl does.
func logoutSloURL(host string) string {
	return "http://" + host + "/api/identity/saml/acme-saml/slo"
}

// logoutTenant boots the SAML tenant and creates the categories table the
// profile endpoint eager-loads (the categories package is not ported yet), the
// way the OIDC feature tests do.
func logoutTenant(t *testing.T) (*laraveltest.Client, tenancy.Tenant, *identitytest.Harness) {
	t.Helper()

	client, a, h := samlTenant(t)
	ensureScimCategories(t, client, a)

	return client, a, h
}

// logoutEnvelope decodes the compat.OK body around the logout resource.
type logoutEnvelope struct {
	Success bool   `json:"success"`
	Message string `json:"message"`
	Data    struct {
		RedirectURL *string `json:"redirect_url"`
	} `json:"data"`
}

// logoutLogin signs a person in through the fake IdP and answers their access
// token, the PHP SamlLogoutTest::login.
func logoutLogin(t *testing.T, h *identitytest.Harness, host string, nameID, sessionIndex, email string) string {
	t.Helper()

	h.OIDC.NewVerifier()
	result := h.SAML.SamlSignIn(identitytest.ResponseOptions{
		NameID:       &nameID,
		SessionIndex: &sessionIndex,
		Attributes:   map[string]any{"email": []string{email}},
	}, identitytest.SamlSignInOptions{
		Slug: "acme-saml",
		Host: &host,
	})

	params := h.OIDC.Returned(result.Response)
	ex := h.OIDC.Exchange(params["code"], nil, &host)
	ex.AssertOK()

	return ex.JSON[ssoLogin]().Data.Token
}

// logoutProfileStatusOf answers the status of GET api/profile/me with the
// token, the PHP SamlLogoutTest::profileStatus.
func logoutProfileStatusOf(t *testing.T, client *laraveltest.Client, host, token string) int {
	t.Helper()

	return client.Do(apiRequest(http.MethodGet, "/api/profile/me", host, token, nil)).Status
}

// logoutAuditRows answers the tenant's identity_audit rows with the given
// action, in id order.
func logoutAuditRows(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, action string) []identity.IdentityAudit {
	t.Helper()

	var rows []identity.IdentityAudit
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		var err error
		rows, err = model.Query[identity.IdentityAudit]().
			WhereEq("action", action).
			OrderBy("id").
			Get(ctx)
		return err
	}); err != nil {
		t.Fatalf("reading the %s audit rows: %v", action, err)
	}

	return rows
}

// logoutFirstAudit answers the first identity_audit row with the given action.
func logoutFirstAudit(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, action string) identity.IdentityAudit {
	t.Helper()

	rows := logoutAuditRows(t, client, tenant, action)
	if len(rows) == 0 {
		t.Fatalf("no %s audit row exists", action)
	}

	return rows[0]
}

// logoutSha256Hex answers the SHA-256 of s as a hex string, the PHP
// hash('sha256', ...).
func logoutSha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))

	return hex.EncodeToString(sum[:])
}

// logoutPending logs a person in and leaves their session waiting for the
// identity provider's answer to the LogoutRequest `$id`, the PHP
// SamlLogoutTest::pendingLogout.
func logoutPending(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, h *identitytest.Harness, host string, id, returnTo string) {
	t.Helper()

	logoutLogin(t, h, host, "user-1", "_session-1", "ada@example.com")

	hash := logoutSha256Hex(id)
	now := time.Now()
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		session, err := model.Query[identity.IdentitySession]().First(ctx)
		if err != nil {
			return err
		}

		return model.Update(ctx, &session, db.Values{
			"ended_at":            &now,
			"logout_request_hash": &hash,
			"logout_return_to":    &returnTo,
		})
	}); err != nil {
		t.Fatalf("arming the pending logout: %v", err)
	}
}

// logoutIDOf answers the ID attribute of a SAML document, the PHP
// SamlLogoutTest::idOf.
func logoutIDOf(xml string) string {
	if match := regexp.MustCompile(`\bID="([^"]+)"`).FindStringSubmatch(xml); len(match) > 1 {
		return match[1]
	}

	return ""
}

// logoutDecodeSaml base64 decodes and inflates a redirect binding message.
func logoutDecodeSaml(t *testing.T, encoded string) string {
	t.Helper()

	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		raw, err = base64.RawStdEncoding.DecodeString(encoded)
		if err != nil {
			t.Fatalf("decoding the SAML message: %v", err)
		}
	}

	body, err := io.ReadAll(flate.NewReader(bytes.NewReader(raw)))
	if err != nil {
		t.Fatalf("inflating the SAML message: %v", err)
	}

	return string(body)
}

// logoutRawQuery answers the query parameters of a URL with their values still
// percent-encoded, the way the redirect binding's signature is computed over
// them.
func logoutRawQuery(rawURL string) map[string]string {
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return map[string]string{}
	}

	out := map[string]string{}
	for _, pair := range strings.Split(parsed.RawQuery, "&") {
		if pair == "" {
			continue
		}
		key, value, _ := strings.Cut(pair, "=")
		if _, exists := out[key]; !exists {
			out[key] = value
		}
	}

	return out
}

// logoutVerifyRedirectSignature verifies the redirect binding signature of a
// message the application sent to the identity provider with the service
// provider's certificate, the PHP XMLSecurityKey::verifySignature calls. The
// signed string is the query without the Signature parameter — the exact
// percent-encoded bytes the service provider signed.
func logoutVerifyRedirectSignature(t *testing.T, location string, msgType string, certPEM string) {
	t.Helper()

	u, err := url.Parse(location)
	if err != nil {
		t.Fatalf("parsing the redirect %q: %v", location, err)
	}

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
		t.Fatal("the redirect carries no signed query parameters")
	}
	if u.Query().Get(msgType) == "" {
		t.Fatalf("the redirect carries no %s", msgType)
	}

	sigParam := u.Query().Get("Signature")
	if sigParam == "" {
		t.Fatal("the redirect carries no Signature")
	}
	signature, err := base64.StdEncoding.DecodeString(sigParam)
	if err != nil {
		t.Fatalf("decoding the redirect signature: %v", err)
	}

	block, _ := pem.Decode([]byte(certPEM))
	if block == nil {
		t.Fatal("the service provider certificate is not a PEM block")
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		t.Fatalf("parsing the service provider certificate: %v", err)
	}

	rsaKey, ok := cert.PublicKey.(*rsa.PublicKey)
	if !ok {
		t.Fatal("the service provider certificate carries no RSA key")
	}

	hashed := sha256.Sum256([]byte(strings.Join(signed, "&")))
	if err := rsa.VerifyPKCS1v15(rsaKey, crypto.SHA256, hashed[:], signature); err != nil {
		t.Errorf("the redirect signature does not verify: %v (signed %q)", err, strings.Join(signed, "&"))
	}
}

// logoutSloGet gets a message at the SLO endpoint and answers the response.
func logoutSloGet(t *testing.T, client *laraveltest.Client, host, query string) *webtest.Response {
	t.Helper()

	request := httptest.NewRequest(http.MethodGet, "/api/identity/saml/acme-saml/slo?"+query, nil)
	request.Host = host
	request.Header.Set("Accept", "application/json")

	return client.Do(request)
}

// logoutSloPost posts a form to the SLO endpoint and answers the response.
func logoutSloPost(t *testing.T, client *laraveltest.Client, host string, form map[string]string) *webtest.Response {
	t.Helper()

	values := url.Values{}
	for key, value := range form {
		values.Set(key, value)
	}

	request := httptest.NewRequest(http.MethodPost, "/api/identity/saml/acme-saml/slo", strings.NewReader(values.Encode()))
	request.Host = host
	request.Header.Set("Accept", "application/json")
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	return client.Do(request)
}

// logoutPostLogout posts the sign-out call and answers the response.
func logoutPostLogout(t *testing.T, client *laraveltest.Client, host, token string, body map[string]any) *webtest.Response {
	t.Helper()

	return client.Do(apiRequest(http.MethodPost, "/api/identity/saml/acme-saml/logout", host, token, body))
}

// strPtrLogout answers a pointer to s.
func strPtrLogout(s string) *string { return &s }

// boolPtrLogout answers a pointer to b.
func boolPtrLogout(b bool) *bool { return &b }

// int64PtrLogout answers a pointer to i.
func int64PtrLogout(i int64) *int64 { return &i }

// pairPtrLogout answers a pointer to the key pair.
func pairPtrLogout(pair identitytest.KeyPair) *identitytest.KeyPair { return &pair }

// --- the SP-initiated single logout ------------------------------------------------

// TestSamlLogoutSigningOutStartsSingleLogoutAtTheIdentityProvider ports
// SamlLogoutTest::testSigningOutStartsSingleLogoutAtTheIdentityProvider.
func TestSamlLogoutSigningOutStartsSingleLogoutAtTheIdentityProvider(t *testing.T) {
	client, a, h := logoutTenant(t)
	host := a.APIHost

	token := logoutLogin(t, h, host, "user-1", "_session-1", "ada@example.com")
	if status := logoutProfileStatusOf(t, client, host, token); status != http.StatusOK {
		t.Fatalf("the profile status before the logout = %d, want 200", status)
	}

	res := logoutPostLogout(t, client, host, token, map[string]any{"return_to": "https://app.example.test/goodbye"})
	res.AssertOK()

	redirectURL := res.JSON[logoutEnvelope]().Data.RedirectURL
	if redirectURL == nil {
		t.Fatal("the logout answer carries no redirect_url")
	}
	if !strings.HasPrefix(*redirectURL, identitytest.SamlSLOURL+"?") {
		t.Errorf("the redirect_url = %q, want it to start with %q", *redirectURL, identitytest.SamlSLOURL+"?")
	}

	// The token of this academy is revoked at once.
	if status := logoutProfileStatusOf(t, client, host, token); status != http.StatusUnauthorized {
		t.Errorf("the profile status after the logout = %d, want 401", status)
	}

	// The LogoutRequest names the person and the session and is addressed to
	// the IdP's single logout endpoint, issued by our entity id. The elements
	// carry namespace attributes, so the document is parsed rather than
	// substring-matched.
	params := identitytest.QueryOf(*redirectURL)
	xml := logoutDecodeSaml(t, params["SAMLRequest"])

	doc := etree.NewDocument()
	if err := doc.ReadFromString(xml); err != nil {
		t.Fatalf("parsing the LogoutRequest: %v\n%s", err, xml)
	}
	request := doc.Root()

	if nameID := findByLocalName(request, "NameID"); nameID == nil || nameID.Text() != "user-1" {
		t.Errorf("the LogoutRequest carries no NameID user-1:\n%s", xml)
	}
	if sessionIndex := findByLocalName(request, "SessionIndex"); sessionIndex == nil || sessionIndex.Text() != "_session-1" {
		t.Errorf("the LogoutRequest carries no SessionIndex _session-1:\n%s", xml)
	}
	if got := request.SelectAttrValue("Destination", ""); got != identitytest.SamlSLOURL {
		t.Errorf("the LogoutRequest Destination = %q, want %q:\n%s", got, identitytest.SamlSLOURL, xml)
	}
	spEntityID := h.SAML.SpEntityId("acme-saml", &host)
	issuer := findByLocalName(request, "Issuer")
	if issuer == nil {
		t.Errorf("the LogoutRequest carries no Issuer:\n%s", xml)
	} else if issuer.Text() != spEntityID {
		t.Errorf("the LogoutRequest issuer = %q, want %q:\n%s", issuer.Text(), spEntityID, xml)
	}

	// It is signed with the provider's service provider key.
	logoutVerifyRedirectSignature(t, *redirectURL, "SAMLRequest", identitytest.SamlPair("sp-0").Cert)

	// The session ended.
	var session identity.IdentitySession
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		session, err = model.Query[identity.IdentitySession]().First(ctx)
		return err
	}); err != nil {
		t.Fatalf("reading the session: %v", err)
	}
	if session.EndedAt == nil {
		t.Error("the session's ended_at is null, want it set")
	}
}

// TestSamlLogoutTheIdentityProvidersLogoutResponseSendsTheBrowserToTheReturnUrlOnce
// ports SamlLogoutTest::testTheIdentityProvidersLogoutResponseSendsTheBrowserToTheReturnUrlOnce.
func TestSamlLogoutTheIdentityProvidersLogoutResponseSendsTheBrowserToTheReturnUrlOnce(t *testing.T) {
	client, a, h := logoutTenant(t)
	host := a.APIHost

	token := logoutLogin(t, h, host, "user-1", "_session-1", "ada@example.com")
	res := logoutPostLogout(t, client, host, token, map[string]any{"return_to": "https://app.example.test/goodbye"})
	res.AssertOK()

	redirectURL := res.JSON[logoutEnvelope]().Data.RedirectURL
	if redirectURL == nil {
		t.Fatal("the logout answer carries no redirect_url")
	}
	params := identitytest.QueryOf(*redirectURL)
	id := logoutIDOf(logoutDecodeSaml(t, params["SAMLRequest"]))

	destination := logoutSloURL(host)
	message := h.SamlIdP.LogoutMessage(identitytest.LogoutOptions{
		Type:         "response",
		Destination:  &destination,
		InResponseTo: id,
	})

	first := logoutSloGet(t, client, host, message.Query)
	first.AssertRedirect("https://app.example.test/goodbye")

	second := logoutSloGet(t, client, host, message.Query)
	second.AssertStatus(http.StatusBadRequest)

	rows := logoutAuditRows(t, client, a, "saml.logout")
	count := 0
	for _, row := range rows {
		if row.Data != nil {
			if kind, _ := row.Data.V["kind"].(string); kind == "response" {
				count++
			}
		}
	}
	if count != 1 {
		t.Errorf("the saml.logout response audit rows = %d, want 1", count)
	}
}

// TestSamlLogoutAnAnswerToAnOldLogoutRequestIsRefused ports
// SamlLogoutTest::testAnAnswerToAnOldLogoutRequestIsRefused.
func TestSamlLogoutAnAnswerToAnOldLogoutRequestIsRefused(t *testing.T) {
	client, a, h := logoutTenant(t)
	host := a.APIHost

	logoutPending(t, client, a, h, host, "_old", "https://app.example.test/")

	// The session ended an hour ago, past the single logout window.
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		session, err := model.Query[identity.IdentitySession]().First(ctx)
		if err != nil {
			return err
		}
		old := time.Now().Add(-time.Hour)

		return model.Update(ctx, &session, db.Values{"ended_at": &old})
	}); err != nil {
		t.Fatalf("aging the session: %v", err)
	}

	destination := logoutSloURL(host)
	message := h.SamlIdP.LogoutMessage(identitytest.LogoutOptions{
		Type:         "response",
		Destination:  &destination,
		InResponseTo: "_old",
	})

	logoutSloGet(t, client, host, message.Query).AssertStatus(http.StatusBadRequest)
}

// TestSamlLogoutALogoutResponseToARequestWeNeverSentIsRefused ports
// SamlLogoutTest::testALogoutResponseToARequestWeNeverSentIsRefused.
func TestSamlLogoutALogoutResponseToARequestWeNeverSentIsRefused(t *testing.T) {
	client, a, h := logoutTenant(t)
	host := a.APIHost

	destination := logoutSloURL(host)
	message := h.SamlIdP.LogoutMessage(identitytest.LogoutOptions{
		Type:         "response",
		Destination:  &destination,
		InResponseTo: "_never-sent",
	})

	logoutSloGet(t, client, host, message.Query).AssertStatus(http.StatusBadRequest)
}

// TestSamlLogoutALogoutResponseThatIsNotSuccessfulOrNotSignedIsRefused ports
// SamlLogoutTest::testALogoutResponseThatIsNotSuccessfulOrNotSignedIsRefused.
func TestSamlLogoutALogoutResponseThatIsNotSuccessfulOrNotSignedIsRefused(t *testing.T) {
	client, a, h := logoutTenant(t)
	host := a.APIHost

	logoutPending(t, client, a, h, host, "_r1", "https://app.example.test/")

	destination := logoutSloURL(host)
	failed := h.SamlIdP.LogoutMessage(identitytest.LogoutOptions{
		Type:         "response",
		Destination:  &destination,
		InResponseTo: "_r1",
		Status:       "urn:oasis:names:tc:SAML:2.0:status:Responder",
	})
	logoutSloGet(t, client, host, failed.Query).AssertStatus(http.StatusBadRequest)

	unsigned := h.SamlIdP.LogoutMessage(identitytest.LogoutOptions{
		Type:         "response",
		Destination:  &destination,
		InResponseTo: "_r1",
		Sign:         boolPtrLogout(false),
	})
	logoutSloGet(t, client, host, unsigned.Query).AssertStatus(http.StatusBadRequest)

	// A refused response does not use up the request.
	hash := logoutSha256Hex("_r1")
	var found bool
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		found, err = model.Query[identity.IdentitySession]().
			WhereEq("logout_request_hash", hash).
			Exists(ctx)
		return err
	}); err != nil {
		t.Fatalf("reading the session: %v", err)
	}
	if !found {
		t.Error("a refused response used up the request, want the hash to stay")
	}
}

// TestSamlLogoutSigningOutWithoutAnIdpSessionJustRevokesTheToken ports
// SamlLogoutTest::testSigningOutWithoutAnIdpSessionJustRevokesTheToken.
func TestSamlLogoutSigningOutWithoutAnIdpSessionJustRevokesTheToken(t *testing.T) {
	client, a, h := logoutTenant(t)
	host := a.APIHost

	_, token := h.Student(t, "Ada", "ada@example.com")
	if status := logoutProfileStatusOf(t, client, host, token); status != http.StatusOK {
		t.Fatalf("the profile status before the logout = %d, want 200", status)
	}

	res := logoutPostLogout(t, client, host, token, nil)
	res.AssertOK()

	if redirectURL := res.JSON[logoutEnvelope]().Data.RedirectURL; redirectURL != nil {
		t.Errorf("the logout answer carries redirect_url = %q, want null", *redirectURL)
	}

	if status := logoutProfileStatusOf(t, client, host, token); status != http.StatusUnauthorized {
		t.Errorf("the profile status after the logout = %d, want 401", status)
	}
}

// TestSamlLogoutAProviderWithoutSingleLogoutOnlyRevokesTheToken ports
// SamlLogoutTest::testAProviderWithoutSingleLogoutOnlyRevokesTheToken.
func TestSamlLogoutAProviderWithoutSingleLogoutOnlyRevokesTheToken(t *testing.T) {
	client, a, h := logoutTenant(t)
	host := a.APIHost

	// The provider offers no single logout.
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		provider, err := model.Query[identity.IdentityProvider]().First(ctx)
		if err != nil {
			return err
		}
		saml := map[string]any{}
		for key, value := range provider.SAML.V {
			saml[key] = value
		}
		saml["slo_url"] = nil
		provider.SAML = &db.JSON[map[string]any]{V: saml}

		return model.Save(ctx, &provider)
	}); err != nil {
		t.Fatalf("removing the single logout URL: %v", err)
	}

	token := logoutLogin(t, h, host, "user-1", "_session-1", "ada@example.com")

	res := logoutPostLogout(t, client, host, token, nil)
	res.AssertOK()

	if redirectURL := res.JSON[logoutEnvelope]().Data.RedirectURL; redirectURL != nil {
		t.Errorf("the logout answer carries redirect_url = %q, want null", *redirectURL)
	}

	if status := logoutProfileStatusOf(t, client, host, token); status != http.StatusUnauthorized {
		t.Errorf("the profile status after the logout = %d, want 401", status)
	}
}

// TestSamlLogoutTheReturnUrlOfALogoutMustBeAnOriginOfTheAcademy ports
// SamlLogoutTest::testTheReturnUrlOfALogoutMustBeAnOriginOfTheAcademy.
func TestSamlLogoutTheReturnUrlOfALogoutMustBeAnOriginOfTheAcademy(t *testing.T) {
	client, a, h := logoutTenant(t)
	host := a.APIHost

	token := logoutLogin(t, h, host, "user-1", "_session-1", "ada@example.com")

	logoutPostLogout(t, client, host, token, map[string]any{"return_to": "https://evil.example.test/"}).
		AssertStatus(http.StatusUnprocessableEntity)

	if status := logoutProfileStatusOf(t, client, host, token); status != http.StatusOK {
		t.Errorf("the profile status after the refused logout = %d, want 200 (nothing happened)", status)
	}
}

// TestSamlLogoutLogoutNeedsAToken ports SamlLogoutTest::testLogoutNeedsAToken.
func TestSamlLogoutLogoutNeedsAToken(t *testing.T) {
	client, a, _ := logoutTenant(t)
	host := a.APIHost

	logoutPostLogout(t, client, host, "", nil).AssertStatus(http.StatusUnauthorized)
}

// --- the IdP-initiated single logout ------------------------------------------------

// TestSamlLogoutALogoutRequestFromTheIdentityProviderEndsTheTokensOfThatSession
// ports SamlLogoutTest::testALogoutRequestFromTheIdentityProviderEndsTheTokensOfThatSession.
func TestSamlLogoutALogoutRequestFromTheIdentityProviderEndsTheTokensOfThatSession(t *testing.T) {
	client, a, h := logoutTenant(t)
	host := a.APIHost

	one := logoutLogin(t, h, host, "user-1", "_session-1", "ada@example.com")
	two := logoutLogin(t, h, host, "user-1", "_session-2", "ada@example.com")
	other := logoutLogin(t, h, host, "user-2", "_session-3", "grace@example.com")

	destination := logoutSloURL(host)
	message := h.SamlIdP.LogoutMessage(identitytest.LogoutOptions{
		Destination:  &destination,
		NameID:       strPtrLogout("user-1"),
		SessionIndex: strPtrLogout("_session-1"),
		RelayState:   strPtrLogout("idp-relay"),
	})

	res := logoutSloGet(t, client, host, message.Query)
	res.AssertStatus(http.StatusFound)

	if status := logoutProfileStatusOf(t, client, host, one); status != http.StatusUnauthorized {
		t.Errorf("the first session's profile status = %d, want 401", status)
	}
	if status := logoutProfileStatusOf(t, client, host, two); status != http.StatusOK {
		t.Errorf("the second session's profile status = %d, want 200 (another session of the same person stays)", status)
	}
	if status := logoutProfileStatusOf(t, client, host, other); status != http.StatusOK {
		t.Errorf("the other person's profile status = %d, want 200", status)
	}

	// The answer is a signed LogoutResponse to the IdP, InResponseTo the
	// request, carrying the relay state.
	location := res.Header.Get("Location")
	if !strings.HasPrefix(location, identitytest.SamlSLOURL+"?") {
		t.Fatalf("the answer redirect = %q, want it to start with %q", location, identitytest.SamlSLOURL+"?")
	}
	params := identitytest.QueryOf(location)
	if params["RelayState"] != "idp-relay" {
		t.Errorf("the answer RelayState = %q, want idp-relay", params["RelayState"])
	}

	answerXML := logoutDecodeSaml(t, params["SAMLResponse"])
	// message.Query is a bare query string, so it is parsed as if it rode a
	// URL before its parameters are decoded.
	requestXML := logoutDecodeSaml(t, identitytest.QueryOf("http://localhost/slo?"+message.Query)["SAMLRequest"])
	if !strings.Contains(answerXML, `InResponseTo="`+logoutIDOf(requestXML)+`"`) {
		t.Errorf("the answer carries no InResponseTo:\n%s", answerXML)
	}
	if !strings.Contains(answerXML, "status:Success") {
		t.Errorf("the answer carries no success status:\n%s", answerXML)
	}

	logoutVerifyRedirectSignature(t, location, "SAMLResponse", identitytest.SamlPair("sp-0").Cert)

	row := logoutFirstAudit(t, client, a, "saml.logout")
	if row.Data == nil {
		t.Fatal("the saml.logout audit row carries no data")
	}
	if kind, _ := row.Data.V["kind"].(string); kind != "request" {
		t.Errorf("the audit kind = %q, want request", kind)
	}
	if revoked, _ := row.Data.V["revoked"].(float64); revoked != 1 {
		t.Errorf("the audit revoked = %v, want 1", row.Data.V["revoked"])
	}
}

// TestSamlLogoutALogoutRequestWithoutSessionIndexEndsEveryTokenOfThePerson
// ports SamlLogoutTest::testALogoutRequestWithoutSessionIndexEndsEveryTokenOfThePerson.
func TestSamlLogoutALogoutRequestWithoutSessionIndexEndsEveryTokenOfThePerson(t *testing.T) {
	client, a, h := logoutTenant(t)
	host := a.APIHost

	one := logoutLogin(t, h, host, "user-1", "_session-1", "ada@example.com")
	two := logoutLogin(t, h, host, "user-1", "_session-2", "ada@example.com")

	destination := logoutSloURL(host)
	message := h.SamlIdP.LogoutMessage(identitytest.LogoutOptions{
		Destination: &destination,
		NameID:      strPtrLogout("user-1"),
	})

	logoutSloGet(t, client, host, message.Query).AssertStatus(http.StatusFound)

	if status := logoutProfileStatusOf(t, client, host, one); status != http.StatusUnauthorized {
		t.Errorf("the first session's profile status = %d, want 401", status)
	}
	if status := logoutProfileStatusOf(t, client, host, two); status != http.StatusUnauthorized {
		t.Errorf("the second session's profile status = %d, want 401", status)
	}
}

// TestSamlLogoutALogoutRequestForAnUnknownPersonIsAnsweredAndChangesNothing
// ports SamlLogoutTest::testALogoutRequestForAnUnknownPersonIsAnsweredAndChangesNothing.
func TestSamlLogoutALogoutRequestForAnUnknownPersonIsAnsweredAndChangesNothing(t *testing.T) {
	client, a, h := logoutTenant(t)
	host := a.APIHost

	token := logoutLogin(t, h, host, "user-1", "_session-1", "ada@example.com")

	destination := logoutSloURL(host)
	message := h.SamlIdP.LogoutMessage(identitytest.LogoutOptions{
		Destination: &destination,
		NameID:      strPtrLogout("nobody"),
	})

	logoutSloGet(t, client, host, message.Query).AssertStatus(http.StatusFound)

	if status := logoutProfileStatusOf(t, client, host, token); status != http.StatusOK {
		t.Errorf("the profile status = %d, want 200 (nothing changed)", status)
	}
}

// TestSamlLogoutABadLogoutRequestEndsNothing ports
// SamlLogoutTest::testABadLogoutRequestEndsNothing with its
// badLogoutRequests data provider.
func TestSamlLogoutABadLogoutRequestEndsNothing(t *testing.T) {
	cases := []struct {
		name    string
		options identitytest.LogoutOptions
		reason  string
	}{
		{"unsigned", identitytest.LogoutOptions{Sign: boolPtrLogout(false)}, "unsigned"},
		{"signed by another key", identitytest.LogoutOptions{Key: pairPtrLogout(identitytest.SamlPair("attacker"))}, "signature_invalid"},
		{"wrong issuer", identitytest.LogoutOptions{Issuer: "https://evil.example.test/idp"}, "issuer_mismatch"},
		{"wrong destination", identitytest.LogoutOptions{Destination: strPtrLogout("http://localhost/api/identity/saml/other/slo")}, "destination_mismatch"},
		{"no destination", identitytest.LogoutOptions{}, "destination_mismatch"},
		{"expired", identitytest.LogoutOptions{NotOnOrAfter: int64PtrLogout(time.Now().Add(-600 * time.Second).Unix())}, "expired"},
		{"issued long ago", identitytest.LogoutOptions{Issued: int64PtrLogout(time.Now().Add(-3600 * time.Second).Unix()), NotOnOrAfter: int64PtrLogout(0)}, "assertion_too_old"},
		{"sha1", identitytest.LogoutOptions{SigAlg: "http://www.w3.org/2000/09/xmldsig#rsa-sha1"}, "sha1_not_allowed"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client, a, h := logoutTenant(t)
			host := a.APIHost

			token := logoutLogin(t, h, host, "user-1", "_session-1", "ada@example.com")

			options := tc.options
			if options.Destination == nil && tc.name != "no destination" {
				options.Destination = strPtrLogout(logoutSloURL(host))
			}
			options.NameID = strPtrLogout("user-1")

			message := h.SamlIdP.LogoutMessage(options)
			logoutSloGet(t, client, host, message.Query).AssertStatus(http.StatusBadRequest)

			if status := logoutProfileStatusOf(t, client, host, token); status != http.StatusOK {
				t.Errorf("the profile status = %d, want 200 (nothing ended)", status)
			}

			row := logoutFirstAudit(t, client, a, "saml.logout_failed")
			if row.Data == nil {
				t.Fatal("the saml.logout_failed audit row carries no data")
			}
			if reason, _ := row.Data.V["reason"].(string); reason != tc.reason {
				t.Errorf("the audit reason = %q, want %q", reason, tc.reason)
			}
		})
	}
}

// TestSamlLogoutATamperedLogoutRequestEndsNothing ports
// SamlLogoutTest::testATamperedLogoutRequestEndsNothing.
func TestSamlLogoutATamperedLogoutRequestEndsNothing(t *testing.T) {
	client, a, h := logoutTenant(t)
	host := a.APIHost

	token := logoutLogin(t, h, host, "user-1", "_session-1", "ada@example.com")

	destination := logoutSloURL(host)
	good := h.SamlIdP.LogoutMessage(identitytest.LogoutOptions{
		Destination: &destination,
		NameID:      strPtrLogout("user-1"),
	})
	evil := h.SamlIdP.LogoutMessage(identitytest.LogoutOptions{
		Destination:  &destination,
		NameID:       strPtrLogout("user-1"),
		SessionIndex: strPtrLogout("_session-1"),
	})

	// The attacker swaps the message but keeps the signature.
	goodRaw := logoutRawQuery("http://localhost/api/identity/saml/acme-saml/slo?" + good.Query)
	evilRaw := logoutRawQuery("http://localhost/api/identity/saml/acme-saml/slo?" + evil.Query)
	query := "SAMLRequest=" + evilRaw["SAMLRequest"] +
		"&SigAlg=" + goodRaw["SigAlg"] +
		"&Signature=" + goodRaw["Signature"]

	logoutSloGet(t, client, host, query).AssertStatus(http.StatusBadRequest)

	if status := logoutProfileStatusOf(t, client, host, token); status != http.StatusOK {
		t.Errorf("the profile status = %d, want 200 (nothing ended)", status)
	}
}

// TestSamlLogoutALogoutRequestWorksOnce ports
// SamlLogoutTest::testALogoutRequestWorksOnce.
func TestSamlLogoutALogoutRequestWorksOnce(t *testing.T) {
	client, a, h := logoutTenant(t)
	host := a.APIHost

	logoutLogin(t, h, host, "user-1", "_session-1", "ada@example.com")

	destination := logoutSloURL(host)
	message := h.SamlIdP.LogoutMessage(identitytest.LogoutOptions{
		Destination: &destination,
		NameID:      strPtrLogout("user-1"),
		ID:          "_fixed-logout-id",
	})

	logoutSloGet(t, client, host, message.Query).AssertStatus(http.StatusFound)
	logoutSloGet(t, client, host, message.Query).AssertStatus(http.StatusBadRequest)

	row := logoutFirstAudit(t, client, a, "saml.logout_failed")
	if row.Data == nil {
		t.Fatal("the saml.logout_failed audit row carries no data")
	}
	if reason, _ := row.Data.V["reason"].(string); reason != "replayed" {
		t.Errorf("the audit reason = %q, want replayed", reason)
	}
}

// TestSamlLogoutALogoutRequestInThePostBindingNeedsAnEnvelopedSignature ports
// SamlLogoutTest::testALogoutRequestInThePostBindingNeedsAnEnvelopedSignature.
func TestSamlLogoutALogoutRequestInThePostBindingNeedsAnEnvelopedSignature(t *testing.T) {
	client, a, h := logoutTenant(t)
	host := a.APIHost

	token := logoutLogin(t, h, host, "user-1", "_session-1", "ada@example.com")

	destination := logoutSloURL(host)

	unsigned := h.SamlIdP.LogoutMessage(identitytest.LogoutOptions{
		Destination: &destination,
		NameID:      strPtrLogout("user-1"),
		Binding:     "post",
		Sign:        boolPtrLogout(false),
	})
	logoutSloPost(t, client, host, unsigned.Form).AssertStatus(http.StatusBadRequest)
	if status := logoutProfileStatusOf(t, client, host, token); status != http.StatusOK {
		t.Errorf("the profile status = %d, want 200", status)
	}

	attacker := h.SamlIdP.LogoutMessage(identitytest.LogoutOptions{
		Destination: &destination,
		NameID:      strPtrLogout("user-1"),
		Binding:     "post",
		Key:         pairPtrLogout(identitytest.SamlPair("attacker")),
	})
	logoutSloPost(t, client, host, attacker.Form).AssertStatus(http.StatusBadRequest)
	if status := logoutProfileStatusOf(t, client, host, token); status != http.StatusOK {
		t.Errorf("the profile status = %d, want 200", status)
	}

	signed := h.SamlIdP.LogoutMessage(identitytest.LogoutOptions{
		Destination: &destination,
		NameID:      strPtrLogout("user-1"),
		Binding:     "post",
	})
	logoutSloPost(t, client, host, signed.Form).AssertStatus(http.StatusFound)
	if status := logoutProfileStatusOf(t, client, host, token); status != http.StatusUnauthorized {
		t.Errorf("the profile status = %d, want 401", status)
	}
}

// TestSamlLogoutASignatureThatDoesNotCoverTheLogoutRequestIsRefused ports
// SamlLogoutTest::testASignatureThatDoesNotCoverTheLogoutRequestIsRefused.
func TestSamlLogoutASignatureThatDoesNotCoverTheLogoutRequestIsRefused(t *testing.T) {
	client, a, h := logoutTenant(t)
	host := a.APIHost

	token := logoutLogin(t, h, host, "user-1", "_session-1", "ada@example.com")

	destination := logoutSloURL(host)
	// A signed element is wrapped inside the request; the request itself is
	// not signed.
	message := h.SamlIdP.LogoutMessage(identitytest.LogoutOptions{
		Destination: &destination,
		NameID:      strPtrLogout("user-1"),
		Binding:     "post",
		Mutate: func(doc *etree.Document) {
			root := doc.Root()
			index := -1
			var signature *etree.Element
			for i, child := range root.Child {
				if element, ok := child.(*etree.Element); ok && element.Tag == "Signature" {
					signature = element
					index = i

					break
				}
			}
			if signature == nil {
				return
			}

			root.Child = append(root.Child[:index], root.Child[index+1:]...)
			extensions := etree.NewElement("samlp:Extensions")
			extensions.CreateAttr("xmlns:samlp", "urn:oasis:names:tc:SAML:2.0:protocol")
			root.InsertChildAt(0, extensions)
			extensions.AddChild(signature)
		},
	})

	logoutSloPost(t, client, host, message.Form).AssertStatus(http.StatusBadRequest)

	if status := logoutProfileStatusOf(t, client, host, token); status != http.StatusOK {
		t.Errorf("the profile status = %d, want 200 (nothing ended)", status)
	}
}

// TestSamlLogoutASloEndpointWithoutAMessageOrWithBothIsRefused ports
// SamlLogoutTest::testASloEndpointWithoutAMessageOrWithBothIsRefused.
func TestSamlLogoutASloEndpointWithoutAMessageOrWithBothIsRefused(t *testing.T) {
	client, a, _ := logoutTenant(t)
	host := a.APIHost

	logoutSloGet(t, client, host, "").AssertStatus(http.StatusBadRequest)
	logoutSloPost(t, client, host, map[string]string{}).AssertStatus(http.StatusBadRequest)
	logoutSloGet(t, client, host, "SAMLRequest=a&SAMLResponse=b").AssertStatus(http.StatusBadRequest)

	unknown := httptest.NewRequest(http.MethodGet, "/api/identity/saml/nope/slo?SAMLRequest=a", nil)
	unknown.Host = host
	unknown.Header.Set("Accept", "application/json")
	client.Do(unknown).AssertStatus(http.StatusNotFound)
}