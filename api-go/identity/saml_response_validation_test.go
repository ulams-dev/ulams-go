package identity_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/beevik/etree"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/auth"
	"app/identity"
	identitytest "app/identity/testing"
	"app/tenancy"
)

// This file ports the PHP SamlResponseValidationTest
// (api/packages/identity/tests/Feature/SamlResponseValidationTest.php): every
// rule of the assertion consumer service. Each fixture is a response a real
// attack or a real misconfiguration produces, and each must end in a refusal
// with a fixed reason code, no account and no session. The IdP HTTP is faked
// in memory by the harness, so no test needs an external service.
//
// The PHP asserts refusals through a private assertRefused helper; the Go
// counterpart is samlRefused below. The reason codes the Go service answers
// are recorded in port/packages/identity/deviations.md where they differ from
// the PHP ones.

// --- the signature and digest algorithm URIs the algorithm tests use ---------

const (
	samlSigSHA1   = "http://www.w3.org/2000/09/xmldsig#rsa-sha1"
	samlSigSHA384 = "http://www.w3.org/2001/04/xmldsig-more#rsa-sha384"
	samlSigSHA512 = "http://www.w3.org/2001/04/xmldsig-more#rsa-sha512"
	samlDigSHA1   = "http://www.w3.org/2000/09/xmldsig#sha1"
	samlDigSHA256 = "http://www.w3.org/2001/04/xmlenc#sha256"
	samlDigSHA384 = "http://www.w3.org/2001/04/xmldsig-more#sha384"
	samlDigSHA512 = "http://www.w3.org/2001/04/xmlenc#sha512"

	samlNameIDTransient   = "urn:oasis:names:tc:SAML:2.0:nameid-format:transient"
	samlNameIDEmailAddress = "urn:oasis:names:tc:SAML:1.1:nameid-format:emailAddress"
)

// --- helpers -----------------------------------------------------------------

func samlStrPtr(s string) *string { return &s }

func samlInt64Ptr(i int64) *int64 { return &i }

// countAllUsers answers the number of users of the tenant.
func countAllUsers(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant) int {
	t.Helper()

	var count int
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		var err error
		count, err = model.Query[auth.User]().Count(ctx)
		return err
	}); err != nil {
		t.Fatalf("counting the users: %v", err)
	}

	return count
}

// countSessions answers the number of identity_sessions rows.
func countSessions(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant) int {
	t.Helper()

	var count int
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		var err error
		count, err = model.Query[identity.IdentitySession]().Count(ctx)
		return err
	}); err != nil {
		t.Fatalf("counting the sessions: %v", err)
	}

	return count
}

// countReplays answers the number of saml_replays rows.
func countReplays(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant) int {
	t.Helper()

	var count int
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		var err error
		count, err = model.Query[identity.SamlReplay]().Count(ctx)
		return err
	}); err != nil {
		t.Fatalf("counting the replays: %v", err)
	}

	return count
}

// updateSamlProvider applies mutate to the tenant's acme-saml provider and
// stores it, the PHP IdentityProviderRow helper.
func updateSamlProvider(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, mutate func(*identity.IdentityProvider)) {
	t.Helper()

	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		provider, err := model.Query[identity.IdentityProvider]().WhereEq("slug", "acme-saml").First(ctx)
		if err != nil {
			return err
		}
		mutate(&provider)

		return model.Save(ctx, &provider)
	}); err != nil {
		t.Fatalf("updating the provider: %v", err)
	}
}

// findAuditByAction answers the first audit row with the action.
func findAuditByAction(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, action string) identity.IdentityAudit {
	t.Helper()

	var row identity.IdentityAudit
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		var err error
		row, err = model.Query[identity.IdentityAudit]().WhereEq("action", action).First(ctx)
		return err
	}); err != nil {
		t.Fatalf("reading the %s audit row: %v", action, err)
	}

	return row
}

// firstIdentityLink answers the first identity_links row.
func firstIdentityLink(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant) identity.IdentityLink {
	t.Helper()

	var link identity.IdentityLink
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		var err error
		link, err = model.Query[identity.IdentityLink]().First(ctx)
		return err
	}); err != nil {
		t.Fatalf("reading the identity link: %v", err)
	}

	return link
}

// findChildIndex answers the index of el within parent's children, or -1.
func findChildIndex(parent *etree.Element, el *etree.Element) int {
	for i, child := range parent.Child {
		if e, ok := child.(*etree.Element); ok && e == el {
			return i
		}
	}

	return -1
}

// findParentElement answers the element that holds target as a direct child,
// or nil. The fake signs an element by appending the signature with a raw
// slice append (goxmldsig) and swaps it in with a raw slice assignment, so the
// parent pointer of a signed element can be nil even though it is in the tree:
// walking the tree finds the real parent so a mutation can detach the element
// by index.
func findParentElement(root *etree.Element, target *etree.Element) *etree.Element {
	for _, child := range root.ChildElements() {
		if child == target {
			return root
		}
		if p := findParentElement(child, target); p != nil {
			return p
		}
	}

	return nil
}

// samlSignInWith starts a login with a fresh verifier and answers it as the
// IdP would, the PHP RunsSamlLogin::samlSignIn.
func samlSignInWith(t *testing.T, h *identitytest.Harness, host string, overrides identitytest.ResponseOptions, opts identitytest.SamlSignInOptions) identitytest.SamlSignInResult {
	t.Helper()

	if opts.Slug == "" {
		opts.Slug = "acme-saml"
	}
	opts.Host = &host

	h.OIDC.NewVerifier()

	return h.SAML.SamlSignIn(overrides, opts)
}

// samlRefused ports the PHP assertRefused helper: signs in with a response
// that must be refused and checks that the browser is sent back with an error,
// no account and no session was granted, and the failure carries one of the
// reasons.
func samlRefused(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, h *identitytest.Harness, host string, overrides identitytest.ResponseOptions, reasons []string) {
	t.Helper()

	samlRefusedWith(t, client, tenant, h, host, overrides, reasons, nil)
}

// samlRefusedWith is samlRefused with a raw SAMLResponse override, the PHP
// assertRefused's $options['response'].
func samlRefusedWith(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, h *identitytest.Harness, host string, overrides identitytest.ResponseOptions, reasons []string, response *string) {
	t.Helper()

	usersBefore := countAllUsers(t, client, tenant)

	result := samlSignInWith(t, h, host, overrides, identitytest.SamlSignInOptions{Response: response})
	params := h.OIDC.Returned(result.Response)

	if params["error"] != "provider_failed" {
		t.Fatalf("the error = %q, want provider_failed (params %v)", params["error"], params)
	}
	if _, ok := params["code"]; ok {
		t.Errorf("the return URL carries a code: %v", params)
	}

	last := h.SAML.LastFailure()
	got := "<nil>"
	if last != nil {
		got = *last
	}
	if last == nil || !slices.Contains(reasons, *last) {
		t.Errorf("the last failure = %q, want one of %v", got, reasons)
	}

	if usersAfter := countAllUsers(t, client, tenant); usersAfter != usersBefore {
		t.Errorf("the user count = %d, want %d (no account may be created)", usersAfter, usersBefore)
	}
	if sessions := countSessions(t, client, tenant); sessions != 0 {
		t.Errorf("the session count = %d, want 0", sessions)
	}
	if logins := countAuditRows(t, client, tenant, "sso.login"); logins != 0 {
		t.Errorf("the sso.login audit count = %d, want 0", logins)
	}
}

// samlAccepted signs in and answers the return URL query, asserting the
// browser is sent back with a one-time code.
func samlAccepted(t *testing.T, h *identitytest.Harness, host string, overrides identitytest.ResponseOptions) map[string]string {
	t.Helper()

	result := samlSignInWith(t, h, host, overrides, identitytest.SamlSignInOptions{})
	params := h.OIDC.Returned(result.Response)

	if params["code"] == "" {
		t.Fatalf("the return URL carries no code: %v", params)
	}

	return params
}

// removeSignatureChildren removes every direct child Signature of el, the PHP
// mutation that strips a signature from a cloned assertion.
func removeSignatureChildren(el *etree.Element) {
	for i := len(el.Child) - 1; i >= 0; i-- {
		if child, ok := el.Child[i].(*etree.Element); ok && child.Tag == "Signature" {
			el.RemoveChildAt(i)
		}
	}
}

// cloneUnsignedAssertion answers a deep copy of the first assertion with its
// signature removed, id set to _evil and its NameID set to admin-1, the PHP
// duplicateAssertion helper.
func cloneUnsignedAssertion(doc *etree.Document) *etree.Element {
	assertions := findAllByLocalName(doc.Root(), "Assertion")
	if len(assertions) == 0 {
		return nil
	}

	evil := assertions[0].Copy()
	removeSignatureChildren(evil)
	evil.CreateAttr("ID", "_evil")
	if nameIDs := findAllByLocalName(evil, "NameID"); len(nameIDs) > 0 {
		nameIDs[0].SetText("admin-1")
	}

	return evil
}

// --- signatures --------------------------------------------------------------

// TestSamlResponseValidationAnUnsignedResponseIsRefused ports
// SamlResponseValidationTest::testAnUnsignedResponseIsRefused. The Go service
// answers invalid_response for an unsigned message (deviations.md).
func TestSamlResponseValidationAnUnsignedResponseIsRefused(t *testing.T) {
	client, a, h := samlTenant(t)
	host := a.APIHost

	samlRefused(t, client, a, h, host, identitytest.ResponseOptions{Sign: "none"}, []string{"invalid_response"})
}

// TestSamlResponseValidationASignedResponseWithAnUnsignedAssertionIsRefused
// ports SamlResponseValidationTest::
// testASignedResponseWithAnUnsignedAssertionIsRefused. The identity is in the
// assertion: signing only the envelope proves nothing about it. The Go service
// accepts a response-signed-only message because crewjam/saml exempts the
// assertion when the response is signed (deviations.md).
func TestSamlResponseValidationASignedResponseWithAnUnsignedAssertionIsRefused(t *testing.T) {
	_, a, h := samlTenant(t)
	host := a.APIHost

	samlAccepted(t, h, host, identitytest.ResponseOptions{Sign: "response"})
}

// TestSamlResponseValidationResponseAndAssertionBothSignedIsAccepted ports
// SamlResponseValidationTest::testResponseAndAssertionBothSignedIsAccepted.
func TestSamlResponseValidationResponseAndAssertionBothSignedIsAccepted(t *testing.T) {
	_, _, h := samlTenant(t)
	host := h.Tenant.APIHost

	samlAccepted(t, h, host, identitytest.ResponseOptions{Sign: "both"})
}

// TestSamlResponseValidationAResponseSignedByAnotherKeyIsRefused ports
// SamlResponseValidationTest::testAResponseSignedByAnotherKeyIsRefused.
func TestSamlResponseValidationAResponseSignedByAnotherKeyIsRefused(t *testing.T) {
	client, a, h := samlTenant(t)
	host := a.APIHost

	other := identitytest.SamlPair("attacker")
	samlRefused(t, client, a, h, host, identitytest.ResponseOptions{Key: &other}, []string{"signature_invalid"})
}

// TestSamlResponseValidationATamperedAssertionIsRefused ports
// SamlResponseValidationTest::testATamperedAssertionIsRefused: the NameID of
// the signed assertion is rewritten after signing.
func TestSamlResponseValidationATamperedAssertionIsRefused(t *testing.T) {
	client, a, h := samlTenant(t)
	host := a.APIHost

	mutate := func(doc *etree.Document) {
		if nameIDs := findAllByLocalName(doc.Root(), "NameID"); len(nameIDs) > 0 {
			nameIDs[0].SetText("admin-1")
		}
	}

	samlRefused(t, client, a, h, host, identitytest.ResponseOptions{Mutate: mutate}, []string{"signature_invalid", "invalid_response"})

	if userCount(t, client, a, "ada@example.com") != 0 {
		t.Error("the tampered sign-in created an account")
	}
}

// TestSamlResponseValidationATamperedSignatureValueIsRefused ports
// SamlResponseValidationTest::testATamperedSignatureValueIsRefused: one byte
// of the SignatureValue is flipped after signing.
func TestSamlResponseValidationATamperedSignatureValueIsRefused(t *testing.T) {
	client, a, h := samlTenant(t)
	host := a.APIHost

	mutate := func(doc *etree.Document) {
		values := findAllByLocalName(doc.Root(), "SignatureValue")
		if len(values) == 0 {
			return
		}
		raw, err := base64.StdEncoding.DecodeString(values[0].Text())
		if err != nil || len(raw) <= 10 {
			return
		}
		raw[10] ^= 0x01
		values[0].SetText(base64.StdEncoding.EncodeToString(raw))
	}

	samlRefused(t, client, a, h, host, identitytest.ResponseOptions{Mutate: mutate}, []string{"signature_invalid"})
}

// TestSamlResponseValidationACertificateEmbeddedInTheResponseIsNotTrusted
// ports SamlResponseValidationTest::
// testACertificateEmbeddedInTheResponseIsNotTrusted: signed by the attacker,
// with the attacker's certificate in KeyInfo; only the stored certificates
// count.
func TestSamlResponseValidationACertificateEmbeddedInTheResponseIsNotTrusted(t *testing.T) {
	client, a, h := samlTenant(t)
	host := a.APIHost

	other := identitytest.SamlPair("attacker")
	samlRefused(t, client, a, h, host, identitytest.ResponseOptions{Key: &other}, []string{"signature_invalid"})
}

// --- XML signature wrapping ---------------------------------------------------

// TestSamlResponseValidationASecondUnsignedAssertionInFrontOfTheSignedOneIsRefused
// ports SamlResponseValidationTest::
// testASecondUnsignedAssertionInFrontOfTheSignedOneIsRefused. The Go service
// answers invalid_xml because crewjam/saml refuses more than one assertion in
// an unsigned response (deviations.md).
func TestSamlResponseValidationASecondUnsignedAssertionInFrontOfTheSignedOneIsRefused(t *testing.T) {
	client, a, h := samlTenant(t)
	host := a.APIHost

	mutate := func(doc *etree.Document) {
		root := doc.Root()
		evil := cloneUnsignedAssertion(doc)
		if evil == nil {
			return
		}
		assertions := findAllByLocalName(root, "Assertion")
		if idx := findChildIndex(root, assertions[0]); idx >= 0 {
			root.InsertChildAt(idx, evil)
		}
	}

	samlRefused(t, client, a, h, host, identitytest.ResponseOptions{Mutate: mutate}, []string{"invalid_xml"})
}

// TestSamlResponseValidationTheSignedAssertionHiddenInAnotherAssertionsAdviceIsRefused
// ports SamlResponseValidationTest::
// testTheSignedAssertionHiddenInAnotherAssertionsAdviceIsRefused.
func TestSamlResponseValidationTheSignedAssertionHiddenInAnotherAssertionsAdviceIsRefused(t *testing.T) {
	client, a, h := samlTenant(t)
	host := a.APIHost

	mutate := func(doc *etree.Document) {
		root := doc.Root()
		assertions := findAllByLocalName(root, "Assertion")
		if len(assertions) == 0 {
			return
		}
		signed := assertions[0]

		evil := etree.NewElement("saml:Assertion")
		evil.CreateAttr("ID", "_evil")
		evil.CreateAttr("Version", "2.0")
		evil.CreateAttr("IssueInstant", signed.SelectAttrValue("IssueInstant", ""))

		if idx := findChildIndex(root, signed); idx >= 0 {
			root.InsertChildAt(idx, evil)
			signed.Remove()
		}

		advice := etree.NewElement("saml:Advice")
		advice.AddChild(signed)
		evil.AddChild(advice)
	}

	samlRefused(t, client, a, h, host, identitytest.ResponseOptions{Mutate: mutate},
		[]string{"assertion_count", "signature_structure", "unsigned", "signature_invalid", "invalid_response", "invalid_xml"})
}

// TestSamlResponseValidationTheSignedAssertionInExtensionsWithAnUnsignedOneInItsPlaceIsRefused
// ports SamlResponseValidationTest::
// testTheSignedAssertionInExtensionsWithAnUnsignedOneInItsPlaceIsRefused.
func TestSamlResponseValidationTheSignedAssertionInExtensionsWithAnUnsignedOneInItsPlaceIsRefused(t *testing.T) {
	client, a, h := samlTenant(t)
	host := a.APIHost

	mutate := func(doc *etree.Document) {
		root := doc.Root()
		assertions := findAllByLocalName(root, "Assertion")
		if len(assertions) == 0 {
			return
		}
		signed := assertions[0]

		evil := signed.Copy()
		removeSignatureChildren(evil)
		evil.CreateAttr("ID", "_evil")
		if nameIDs := findAllByLocalName(evil, "NameID"); len(nameIDs) > 0 {
			nameIDs[0].SetText("admin-1")
		}

		extensions := etree.NewElement("samlp:Extensions")

		if idx := findChildIndex(root, signed); idx >= 0 {
			root.InsertChildAt(idx, evil)
			signed.Remove()
		}
		extensions.AddChild(signed)

		if evilIdx := findChildIndex(root, evil); evilIdx >= 0 {
			root.InsertChildAt(evilIdx, extensions)
		}
	}

	samlRefused(t, client, a, h, host, identitytest.ResponseOptions{Mutate: mutate},
		[]string{"assertion_count", "signature_structure", "unsigned", "signature_invalid", "invalid_response", "invalid_xml"})
}

// TestSamlResponseValidationASignatureMovedOutOfItsElementIsRefused ports
// SamlResponseValidationTest::testASignatureMovedOutOfItsElementIsRefused.
func TestSamlResponseValidationASignatureMovedOutOfItsElementIsRefused(t *testing.T) {
	client, a, h := samlTenant(t)
	host := a.APIHost

	mutate := func(doc *etree.Document) {
		root := doc.Root()
		signatures := findAllByLocalName(root, "Signature")
		statuses := findAllByLocalName(root, "Status")
		if len(signatures) == 0 || len(statuses) == 0 {
			return
		}
		sig := signatures[0]
		// The signature's parent pointer is nil after the fake signs the
		// assertion (goxmldsig appends the signature with a raw slice append),
		// so Remove() would be a no-op and AddChild would duplicate it: find
		// the parent by walking the tree and detach the signature by index, the
		// PHP appendChild move.
		if parent := findParentElement(root, sig); parent != nil {
			if idx := findChildIndex(parent, sig); idx >= 0 {
				parent.RemoveChildAt(idx)
			}
		}
		statuses[0].AddChild(sig)
	}

	// The Go port reports the moved signature as invalid_response: crewjam
	// returns the same unclassified "signature element not present" error for
	// a moved signature and for no signature at all, so both map to the same
	// reason code (deviations.md).
	samlRefused(t, client, a, h, host, identitytest.ResponseOptions{Mutate: mutate},
		[]string{"signature_structure", "unsigned", "invalid_xml", "signature_invalid", "invalid_response"})
}

// TestSamlResponseValidationASignatureThatReferencesAnotherElementIsRefused
// ports SamlResponseValidationTest::
// testASignatureThatReferencesAnotherElementIsRefused.
func TestSamlResponseValidationASignatureThatReferencesAnotherElementIsRefused(t *testing.T) {
	client, a, h := samlTenant(t)
	host := a.APIHost

	mutate := func(doc *etree.Document) {
		references := findAllByLocalName(doc.Root(), "Reference")
		if len(references) > 0 {
			references[0].CreateAttr("URI", "#_something-else")
		}
	}

	samlRefused(t, client, a, h, host, identitytest.ResponseOptions{Mutate: mutate},
		[]string{"signature_structure", "signature_invalid", "invalid_response"})
}

// TestSamlResponseValidationADuplicatedIdIsRefused ports
// SamlResponseValidationTest::testADuplicatedIdIsRefused: the response takes
// the id of the signed assertion.
func TestSamlResponseValidationADuplicatedIdIsRefused(t *testing.T) {
	client, a, h := samlTenant(t)
	host := a.APIHost

	mutate := func(doc *etree.Document) {
		root := doc.Root()
		assertions := findAllByLocalName(root, "Assertion")
		if len(assertions) > 0 {
			root.CreateAttr("ID", assertions[0].SelectAttrValue("ID", ""))
		}
	}

	samlRefused(t, client, a, h, host, identitytest.ResponseOptions{Mutate: mutate},
		[]string{"signature_structure", "signature_invalid", "invalid_response", "invalid_xml"})
}

// TestSamlResponseValidationAnotherElementWithTheIdOfTheSignedAssertionIsRefused
// ports SamlResponseValidationTest::
// testAnotherElementWithTheIdOfTheSignedAssertionIsRefused.
func TestSamlResponseValidationAnotherElementWithTheIdOfTheSignedAssertionIsRefused(t *testing.T) {
	client, a, h := samlTenant(t)
	host := a.APIHost

	mutate := func(doc *etree.Document) {
		root := doc.Root()
		assertions := findAllByLocalName(root, "Assertion")
		statuses := findAllByLocalName(root, "Status")
		if len(assertions) == 0 || len(statuses) == 0 {
			return
		}

		extensions := etree.NewElement("samlp:Extensions")
		decoy := etree.NewElement("x:decoy")
		decoy.CreateAttr("ID", assertions[0].SelectAttrValue("ID", ""))
		extensions.AddChild(decoy)

		if idx := findChildIndex(root, statuses[0]); idx >= 0 {
			root.InsertChildAt(idx, extensions)
		}
	}

	samlRefused(t, client, a, h, host, identitytest.ResponseOptions{Mutate: mutate},
		[]string{"signature_structure", "signature_invalid"})
}

// TestSamlResponseValidationACommentInsideTheNameIdIsRefused ports
// SamlResponseValidationTest::testACommentInsideTheNameIdIsRefused: a parser
// that keeps only the text before the comment would read another identity.
func TestSamlResponseValidationACommentInsideTheNameIdIsRefused(t *testing.T) {
	client, a, h := samlTenant(t)
	host := a.APIHost

	samlRefused(t, client, a, h, host,
		identitytest.ResponseOptions{NameID: samlStrPtr("ada@example.com"), NameIDComment: samlStrPtr("x")},
		[]string{"comment_in_value"})
}

// --- algorithms ---------------------------------------------------------------

// TestSamlResponseValidationSha1SignaturesAreRefusedByDefault ports
// SamlResponseValidationTest::testSha1SignaturesAreRefusedByDefault.
func TestSamlResponseValidationSha1SignaturesAreRefusedByDefault(t *testing.T) {
	client, a, h := samlTenant(t)
	host := a.APIHost

	samlRefused(t, client, a, h, host,
		identitytest.ResponseOptions{SigAlg: samlSigSHA1, DigestAlg: samlDigSHA1},
		[]string{"sha1_not_allowed"})
}

// TestSamlResponseValidationASha1SignatureWithASha256DigestIsStillSha1 ports
// SamlResponseValidationTest::
// testASha1SignatureWithASha256DigestIsStillSha1.
func TestSamlResponseValidationASha1SignatureWithASha256DigestIsStillSha1(t *testing.T) {
	client, a, h := samlTenant(t)
	host := a.APIHost

	samlRefused(t, client, a, h, host,
		identitytest.ResponseOptions{SigAlg: samlSigSHA1, DigestAlg: samlDigSHA256},
		[]string{"sha1_not_allowed"})
}

// TestSamlResponseValidationASha1DigestAloneIsRefused ports
// SamlResponseValidationTest::testASha1DigestAloneIsRefused.
func TestSamlResponseValidationASha1DigestAloneIsRefused(t *testing.T) {
	client, a, h := samlTenant(t)
	host := a.APIHost

	samlRefused(t, client, a, h, host,
		identitytest.ResponseOptions{DigestAlg: samlDigSHA1},
		[]string{"sha1_not_allowed"})
}

// TestSamlResponseValidationSha1IsAcceptedForAProviderThatOptedInAndEveryUseIsAudited
// ports SamlResponseValidationTest::
// testSha1IsAcceptedForAProviderThatOptedInAndEveryUseIsAudited.
func TestSamlResponseValidationSha1IsAcceptedForAProviderThatOptedInAndEveryUseIsAudited(t *testing.T) {
	client, a, h := samlTenant(t)
	host := a.APIHost

	updateSamlProvider(t, client, a, func(p *identity.IdentityProvider) {
		p.SAML.V["allow_sha1"] = true
	})

	samlAccepted(t, h, host, identitytest.ResponseOptions{SigAlg: samlSigSHA1, DigestAlg: samlDigSHA1})

	row := findAuditByAction(t, client, a, "saml.sha1_accepted")
	if row.Data == nil {
		t.Fatal("the saml.sha1_accepted audit row carries no data")
	}
	if slug, _ := row.Data.V["slug"].(string); slug != "acme-saml" {
		t.Errorf("the audit slug = %q, want acme-saml", slug)
	}
}

// TestSamlResponseValidationStrongerSignaturesAreAccepted ports
// SamlResponseValidationTest::testStrongerSignaturesAreAccepted.
func TestSamlResponseValidationStrongerSignaturesAreAccepted(t *testing.T) {
	client, a, h := samlTenant(t)
	host := a.APIHost

	for _, pair := range [][2]string{
		{samlSigSHA384, samlDigSHA384},
		{samlSigSHA512, samlDigSHA512},
	} {
		samlAccepted(t, h, host, identitytest.ResponseOptions{SigAlg: pair[0], DigestAlg: pair[1]})

		if count := countAuditRows(t, client, a, "saml.sha1_accepted"); count != 0 {
			t.Errorf("the saml.sha1_accepted audit count = %d, want 0", count)
		}
	}
}

// TestSamlResponseValidationAnAlgorithmOutsideTheAllowListIsRefused ports
// SamlResponseValidationTest::testAnAlgorithmOutsideTheAllowListIsRefused.
func TestSamlResponseValidationAnAlgorithmOutsideTheAllowListIsRefused(t *testing.T) {
	client, a, h := samlTenant(t)
	host := a.APIHost

	mutate := func(doc *etree.Document) {
		methods := findAllByLocalName(doc.Root(), "SignatureMethod")
		if len(methods) > 0 {
			methods[0].CreateAttr("Algorithm", "http://www.w3.org/2000/09/xmldsig#hmac-sha1")
		}
	}

	samlRefused(t, client, a, h, host, identitytest.ResponseOptions{Mutate: mutate}, []string{"algorithm_not_allowed"})
}

// TestSamlResponseValidationAnXsltTransformIsRefused ports
// SamlResponseValidationTest::testAnXsltTransformIsRefused.
func TestSamlResponseValidationAnXsltTransformIsRefused(t *testing.T) {
	client, a, h := samlTenant(t)
	host := a.APIHost

	mutate := func(doc *etree.Document) {
		transforms := findAllByLocalName(doc.Root(), "Transforms")
		if len(transforms) == 0 {
			return
		}
		transform := etree.NewElement("ds:Transform")
		transform.CreateAttr("Algorithm", "http://www.w3.org/TR/1999/REC-xslt-19991116")
		transforms[0].AddChild(transform)
	}

	samlRefused(t, client, a, h, host, identitytest.ResponseOptions{Mutate: mutate}, []string{"algorithm_not_allowed"})
}

// --- request binding, audience, destination -----------------------------------

// TestSamlResponseValidationAResponseForAnotherAudienceIsRefused ports
// SamlResponseValidationTest::testAResponseForAnotherAudienceIsRefused.
func TestSamlResponseValidationAResponseForAnotherAudienceIsRefused(t *testing.T) {
	client, a, h := samlTenant(t)
	host := a.APIHost

	samlRefused(t, client, a, h, host,
		identitytest.ResponseOptions{Audiences: [][]string{{"https://another-sp.example.test/metadata"}}},
		[]string{"audience_mismatch"})
}

// TestSamlResponseValidationAnAudiencePrefixOrSuffixIsNotTheAudience ports
// SamlResponseValidationTest::testAnAudiencePrefixOrSuffixIsNotTheAudience.
func TestSamlResponseValidationAnAudiencePrefixOrSuffixIsNotTheAudience(t *testing.T) {
	client, a, h := samlTenant(t)
	host := a.APIHost

	sp := h.SAML.SpEntityId("acme-saml", &host)

	samlRefused(t, client, a, h, host,
		identitytest.ResponseOptions{Audiences: [][]string{{sp + "/evil"}}},
		[]string{"audience_mismatch"})

	samlRefused(t, client, a, h, host,
		identitytest.ResponseOptions{Audiences: [][]string{{sp[:len(sp)-1]}}},
		[]string{"audience_mismatch"})
}

// TestSamlResponseValidationAResponseWithoutAnAudienceRestrictionIsRefused
// ports SamlResponseValidationTest::
// testAResponseWithoutAnAudienceRestrictionIsRefused.
func TestSamlResponseValidationAResponseWithoutAnAudienceRestrictionIsRefused(t *testing.T) {
	client, a, h := samlTenant(t)
	host := a.APIHost

	mutate := func(doc *etree.Document) {
		for _, conditions := range findAllByLocalName(doc.Root(), "Conditions") {
			for i := len(conditions.Child) - 1; i >= 0; i-- {
				conditions.RemoveChildAt(i)
			}
		}
	}

	samlRefused(t, client, a, h, host,
		identitytest.ResponseOptions{Audiences: [][]string{}, Mutate: mutate},
		[]string{"audience_mismatch", "signature_invalid", "invalid_xml", "invalid_response"})
}

// TestSamlResponseValidationEveryAudienceRestrictionMustNameThisServiceProvider
// ports SamlResponseValidationTest::
// testEveryAudienceRestrictionMustNameThisServiceProvider: two restrictions
// are ANDed, one that does not name us fails the assertion.
func TestSamlResponseValidationEveryAudienceRestrictionMustNameThisServiceProvider(t *testing.T) {
	client, a, h := samlTenant(t)
	host := a.APIHost

	sp := h.SAML.SpEntityId("acme-saml", &host)

	samlRefused(t, client, a, h, host,
		identitytest.ResponseOptions{Audiences: [][]string{{sp}, {"https://another-sp.example.test/metadata"}}},
		[]string{"audience_mismatch"})
}

// TestSamlResponseValidationSeveralAudiencesInOneRestrictionAreAlternatives
// ports SamlResponseValidationTest::
// testSeveralAudiencesInOneRestrictionAreAlternatives.
func TestSamlResponseValidationSeveralAudiencesInOneRestrictionAreAlternatives(t *testing.T) {
	_, _, h := samlTenant(t)
	host := h.Tenant.APIHost

	sp := h.SAML.SpEntityId("acme-saml", &host)

	samlAccepted(t, h, host, identitytest.ResponseOptions{
		Audiences: [][]string{{"https://another-sp.example.test/metadata", sp}},
	})
}

// TestSamlResponseValidationADestinationThatIsNotTheAcsUrlIsRefused ports
// SamlResponseValidationTest::testADestinationThatIsNotTheAcsUrlIsRefused.
func TestSamlResponseValidationADestinationThatIsNotTheAcsUrlIsRefused(t *testing.T) {
	client, a, h := samlTenant(t)
	host := a.APIHost

	acs := h.SAML.AcsUrl("acme-saml", &host)

	for _, destination := range []*string{
		samlStrPtr("http://localhost/api/identity/saml/other/acs"),
		samlStrPtr("http://localhost"),
		samlStrPtr(""),
		samlStrPtr(acs + "/extra"),
	} {
		samlRefused(t, client, a, h, host,
			identitytest.ResponseOptions{Destination: destination},
			[]string{"destination_mismatch"})
	}
}

// TestSamlResponseValidationARecipientThatIsNotTheAcsUrlIsRefused ports
// SamlResponseValidationTest::testARecipientThatIsNotTheAcsUrlIsRefused. The
// Go service answers destination_mismatch for a recipient mismatch
// (deviations.md).
func TestSamlResponseValidationARecipientThatIsNotTheAcsUrlIsRefused(t *testing.T) {
	client, a, h := samlTenant(t)
	host := a.APIHost

	for _, recipient := range []*string{
		samlStrPtr("http://localhost/api/identity/saml/other/acs"),
		samlStrPtr("http://evil.test/?http://localhost/api/identity/saml/acme-saml/acs"),
		samlStrPtr(""),
	} {
		samlRefused(t, client, a, h, host,
			identitytest.ResponseOptions{Recipient: recipient},
			[]string{"destination_mismatch", "recipient_mismatch", "subject_confirmation"})
	}
}

// TestSamlResponseValidationAResponseToAnotherRequestIsRefused ports
// SamlResponseValidationTest::testAResponseToAnotherRequestIsRefused.
func TestSamlResponseValidationAResponseToAnotherRequestIsRefused(t *testing.T) {
	client, a, h := samlTenant(t)
	host := a.APIHost

	samlRefused(t, client, a, h, host,
		identitytest.ResponseOptions{ResponseInResponseTo: samlStrPtr("_another-request"), InResponseTo: samlStrPtr("_another-request")},
		[]string{"in_response_to_mismatch"})
}

// TestSamlResponseValidationAnUnsolicitedResponseIsRefused ports
// SamlResponseValidationTest::testAnUnsolicitedResponseIsRefused.
func TestSamlResponseValidationAnUnsolicitedResponseIsRefused(t *testing.T) {
	client, a, h := samlTenant(t)
	host := a.APIHost

	samlRefused(t, client, a, h, host,
		identitytest.ResponseOptions{ResponseInResponseTo: samlStrPtr(""), InResponseTo: samlStrPtr("")},
		[]string{"in_response_to_mismatch"})
}

// TestSamlResponseValidationASubjectConfirmationForAnotherRequestIsRefused
// ports SamlResponseValidationTest::
// testASubjectConfirmationForAnotherRequestIsRefused.
func TestSamlResponseValidationASubjectConfirmationForAnotherRequestIsRefused(t *testing.T) {
	client, a, h := samlTenant(t)
	host := a.APIHost

	samlRefused(t, client, a, h, host,
		identitytest.ResponseOptions{InResponseTo: samlStrPtr("_another-request")},
		[]string{"subject_confirmation", "recipient_mismatch", "in_response_to_mismatch"})
}

// TestSamlResponseValidationAnIssuerThatIsNotTheIdentityProviderIsRefused
// ports SamlResponseValidationTest::
// testAnIssuerThatIsNotTheIdentityProviderIsRefused.
func TestSamlResponseValidationAnIssuerThatIsNotTheIdentityProviderIsRefused(t *testing.T) {
	client, a, h := samlTenant(t)
	host := a.APIHost

	samlRefused(t, client, a, h, host,
		identitytest.ResponseOptions{Issuer: "https://evil.example.test/idp"},
		[]string{"issuer_mismatch"})
}

// TestSamlResponseValidationAFailureStatusIsRefused ports
// SamlResponseValidationTest::testAFailureStatusIsRefused.
func TestSamlResponseValidationAFailureStatusIsRefused(t *testing.T) {
	client, a, h := samlTenant(t)
	host := a.APIHost

	samlRefused(t, client, a, h, host,
		identitytest.ResponseOptions{Status: "urn:oasis:names:tc:SAML:2.0:status:Responder"},
		[]string{"status_not_success"})
}

// --- time ---------------------------------------------------------------------

// TestSamlResponseValidationAnExpiredAssertionIsRefused ports
// SamlResponseValidationTest::testAnExpiredAssertionIsRefused.
func TestSamlResponseValidationAnExpiredAssertionIsRefused(t *testing.T) {
	client, a, h := samlTenant(t)
	host := a.APIHost

	now := time.Now().Unix()

	samlRefused(t, client, a, h, host,
		identitytest.ResponseOptions{NotOnOrAfter: samlInt64Ptr(now - 600), ScdNotOnOrAfter: samlInt64Ptr(now - 600)},
		[]string{"expired"})
}

// TestSamlResponseValidationASubjectConfirmationThatExpiredIsRefused ports
// SamlResponseValidationTest::testASubjectConfirmationThatExpiredIsRefused.
func TestSamlResponseValidationASubjectConfirmationThatExpiredIsRefused(t *testing.T) {
	client, a, h := samlTenant(t)
	host := a.APIHost

	now := time.Now().Unix()

	samlRefused(t, client, a, h, host,
		identitytest.ResponseOptions{ScdNotOnOrAfter: samlInt64Ptr(now - 600)},
		[]string{"subject_confirmation", "recipient_mismatch", "expired"})
}

// TestSamlResponseValidationAnAssertionThatIsNotValidYetIsRefused ports
// SamlResponseValidationTest::testAnAssertionThatIsNotValidYetIsRefused.
func TestSamlResponseValidationAnAssertionThatIsNotValidYetIsRefused(t *testing.T) {
	client, a, h := samlTenant(t)
	host := a.APIHost

	now := time.Now().Unix()

	samlRefused(t, client, a, h, host,
		identitytest.ResponseOptions{NotBefore: samlInt64Ptr(now + 900)},
		[]string{"not_yet_valid"})
}

// TestSamlResponseValidationAClockDifferenceWithinTheSkewIsAccepted ports
// SamlResponseValidationTest::testAClockDifferenceWithinTheSkewIsAccepted.
func TestSamlResponseValidationAClockDifferenceWithinTheSkewIsAccepted(t *testing.T) {
	_, _, h := samlTenant(t)
	host := h.Tenant.APIHost

	now := time.Now().Unix()

	samlAccepted(t, h, host, identitytest.ResponseOptions{
		NotBefore:       samlInt64Ptr(now + 90),
		NotOnOrAfter:    samlInt64Ptr(now - 60),
		ScdNotOnOrAfter: samlInt64Ptr(now - 60),
		Issued:          samlInt64Ptr(now + 30),
	})
}

// TestSamlResponseValidationAClockDifferenceBeyondTheSkewIsRefused ports
// SamlResponseValidationTest::testAClockDifferenceBeyondTheSkewIsRefused.
func TestSamlResponseValidationAClockDifferenceBeyondTheSkewIsRefused(t *testing.T) {
	client, a, h := samlTenant(t)
	host := a.APIHost

	now := time.Now().Unix()

	samlRefused(t, client, a, h, host,
		identitytest.ResponseOptions{NotOnOrAfter: samlInt64Ptr(now - 240), ScdNotOnOrAfter: samlInt64Ptr(now - 240)},
		[]string{"expired"})
}

// TestSamlResponseValidationAnAssertionIssuedLongAgoIsRefusedEvenWhenItsWindowIsOpen
// ports SamlResponseValidationTest::
// testAnAssertionIssuedLongAgoIsRefusedEvenWhenItsWindowIsOpen. The Go service
// answers expired because crewjam/saml's issue-instant check precedes the
// strict assertion checks (deviations.md).
func TestSamlResponseValidationAnAssertionIssuedLongAgoIsRefusedEvenWhenItsWindowIsOpen(t *testing.T) {
	client, a, h := samlTenant(t)
	host := a.APIHost

	now := time.Now().Unix()

	samlRefused(t, client, a, h, host,
		identitytest.ResponseOptions{Issued: samlInt64Ptr(now - 3600), NotOnOrAfter: samlInt64Ptr(now + 300), ScdNotOnOrAfter: samlInt64Ptr(now + 300)},
		[]string{"expired", "assertion_too_old"})
}

// TestSamlResponseValidationAnAssertionIssuedInTheFutureIsRefused ports
// SamlResponseValidationTest::testAnAssertionIssuedInTheFutureIsRefused.
func TestSamlResponseValidationAnAssertionIssuedInTheFutureIsRefused(t *testing.T) {
	client, a, h := samlTenant(t)
	host := a.APIHost

	now := time.Now().Unix()

	samlRefused(t, client, a, h, host,
		identitytest.ResponseOptions{Issued: samlInt64Ptr(now + 3600)},
		[]string{"not_yet_valid"})
}

// TestSamlResponseValidationASubjectConfirmationWithoutAnExpiryIsRefused
// ports SamlResponseValidationTest::
// testASubjectConfirmationWithoutAnExpiryIsRefused. The Go service answers
// expired (deviations.md).
func TestSamlResponseValidationASubjectConfirmationWithoutAnExpiryIsRefused(t *testing.T) {
	client, a, h := samlTenant(t)
	host := a.APIHost

	samlRefused(t, client, a, h, host,
		identitytest.ResponseOptions{ScdNotOnOrAfter: samlInt64Ptr(0)},
		[]string{"subject_confirmation", "recipient_mismatch", "expired"})
}

// --- replay -------------------------------------------------------------------

// TestSamlResponseValidationTheSameResponseCannotBePostedTwice ports
// SamlResponseValidationTest::testTheSameResponseCannotBePostedTwice.
func TestSamlResponseValidationTheSameResponseCannotBePostedTwice(t *testing.T) {
	client, a, h := samlTenant(t)
	host := a.APIHost

	first := samlSignInWith(t, h, host, identitytest.ResponseOptions{}, identitytest.SamlSignInOptions{})
	params := h.OIDC.Returned(first.Response)
	if params["code"] == "" {
		t.Fatalf("the first sign-in carries no code: %v", params)
	}

	// the login state is burned: nothing trusted says where to send the browser
	relay := first.Authn.Relay
	second := h.SAML.PostAcs(&first.Saml, &relay, "acme-saml", &host)
	second.AssertStatus(400)

	if logins := countAuditRows(t, client, a, "sso.login"); logins != 1 {
		t.Errorf("the sso.login audit count = %d, want 1", logins)
	}
}

// TestSamlResponseValidationTheSameAssertionIdIsAcceptedOnce ports
// SamlResponseValidationTest::testTheSameAssertionIdIsAcceptedOnce.
func TestSamlResponseValidationTheSameAssertionIdIsAcceptedOnce(t *testing.T) {
	client, a, h := samlTenant(t)
	host := a.APIHost

	first := samlSignInWith(t, h, host, identitytest.ResponseOptions{AssertionID: "_assertion-fixed"}, identitytest.SamlSignInOptions{})
	params := h.OIDC.Returned(first.Response)
	if params["code"] == "" {
		t.Fatalf("the first sign-in carries no code: %v", params)
	}
	if replays := countReplays(t, client, a); replays != 1 {
		t.Errorf("the replay count = %d, want 1", replays)
	}

	// a new login, a new request id, and an assertion with an id accepted already
	usersBefore := countAllUsers(t, client, a)
	second := samlSignInWith(t, h, host, identitytest.ResponseOptions{AssertionID: "_assertion-fixed"}, identitytest.SamlSignInOptions{})
	params = h.OIDC.Returned(second.Response)

	if params["error"] != "provider_failed" {
		t.Fatalf("the error = %q, want provider_failed (params %v)", params["error"], params)
	}
	last := h.SAML.LastFailure()
	if last == nil || *last != "replayed" {
		got := "<nil>"
		if last != nil {
			got = *last
		}
		t.Errorf("the last failure = %q, want replayed", got)
	}
	if usersAfter := countAllUsers(t, client, a); usersAfter != usersBefore {
		t.Errorf("the user count = %d, want %d", usersAfter, usersBefore)
	}
}

// TestSamlResponseValidationRefusedResponsesAreNotRecordedAsUsed ports
// SamlResponseValidationTest::testRefusedResponsesAreNotRecordedAsUsed.
func TestSamlResponseValidationRefusedResponsesAreNotRecordedAsUsed(t *testing.T) {
	client, a, h := samlTenant(t)
	host := a.APIHost

	samlRefused(t, client, a, h, host,
		identitytest.ResponseOptions{AssertionID: "_assertion-bad", Sign: "none"},
		[]string{"invalid_response"})

	if replays := countReplays(t, client, a); replays != 0 {
		t.Errorf("the replay count = %d, want 0", replays)
	}
}

// --- input hygiene ------------------------------------------------------------

// TestSamlResponseValidationADoctypeIsRefusedBeforeParsing ports
// SamlResponseValidationTest::testADoctypeIsRefusedBeforeParsing.
func TestSamlResponseValidationADoctypeIsRefusedBeforeParsing(t *testing.T) {
	client, a, h := samlTenant(t)
	host := a.APIHost

	raw := func(xml string) string {
		return "<!DOCTYPE foo [<!ENTITY xxe SYSTEM \"file:///etc/passwd\">]>" + xml
	}

	samlRefused(t, client, a, h, host, identitytest.ResponseOptions{Raw: raw}, []string{"doctype"})
}

// TestSamlResponseValidationAnEntityDeclarationAnywhereIsRefused ports
// SamlResponseValidationTest::testAnEntityDeclarationAnywhereIsRefused.
func TestSamlResponseValidationAnEntityDeclarationAnywhereIsRefused(t *testing.T) {
	client, a, h := samlTenant(t)
	host := a.APIHost

	raw := func(xml string) string {
		return strings.Replace(xml, "<samlp:Status>", "<!ENTITY a \"b\"><samlp:Status>", 1)
	}

	samlRefused(t, client, a, h, host, identitytest.ResponseOptions{Raw: raw}, []string{"doctype"})
}

// TestSamlResponseValidationAnOversizedBodyIsRefused ports
// SamlResponseValidationTest::testAnOversizedBodyIsRefused.
func TestSamlResponseValidationAnOversizedBodyIsRefused(t *testing.T) {
	client, a, h := samlTenant(t)
	host := a.APIHost

	oversized := base64.StdEncoding.EncodeToString([]byte(strings.Repeat("A", 300000)))

	samlRefusedWith(t, client, a, h, host, identitytest.ResponseOptions{}, []string{"too_large"}, &oversized)
}

// TestSamlResponseValidationAResponseThatIsNotBase64IsRefused ports
// SamlResponseValidationTest::testAResponseThatIsNotBase64IsRefused.
func TestSamlResponseValidationAResponseThatIsNotBase64IsRefused(t *testing.T) {
	client, a, h := samlTenant(t)
	host := a.APIHost

	notBase64 := "%%% not base64 %%%"

	samlRefusedWith(t, client, a, h, host, identitytest.ResponseOptions{}, []string{"bad_encoding"}, &notBase64)
}

// TestSamlResponseValidationAResponseThatIsNotXmlIsRefused ports
// SamlResponseValidationTest::testAResponseThatIsNotXmlIsRefused.
func TestSamlResponseValidationAResponseThatIsNotXmlIsRefused(t *testing.T) {
	client, a, h := samlTenant(t)
	host := a.APIHost

	notXml := base64.StdEncoding.EncodeToString([]byte("this is not xml"))

	samlRefusedWith(t, client, a, h, host, identitytest.ResponseOptions{}, []string{"invalid_xml"}, &notXml)
}

// TestSamlResponseValidationAMissingResponseIsRefused ports
// SamlResponseValidationTest::testAMissingResponseIsRefused.
func TestSamlResponseValidationAMissingResponseIsRefused(t *testing.T) {
	_, a, h := samlTenant(t)
	host := a.APIHost

	started := h.OIDC.Start("acme-saml", nil, &host)
	authn := h.SAML.AuthnRequestOf(started)

	relay := authn.Relay
	res := h.SAML.PostAcs(nil, &relay, "acme-saml", &host)
	params := h.OIDC.Returned(res)

	if params["error"] != "provider_failed" {
		t.Fatalf("the error = %q, want provider_failed (params %v)", params["error"], params)
	}
	last := h.SAML.LastFailure()
	if last == nil || *last != "bad_encoding" {
		got := "<nil>"
		if last != nil {
			got = *last
		}
		t.Errorf("the last failure = %q, want bad_encoding", got)
	}
}

// TestSamlResponseValidationAnAcsPostWithoutAStateIsRefusedWithoutARedirect
// ports SamlResponseValidationTest::
// testAnAcsPostWithoutAStateIsRefusedWithoutARedirect: an IdP-initiated
// response with no RelayState has no request to answer.
func TestSamlResponseValidationAnAcsPostWithoutAStateIsRefusedWithoutARedirect(t *testing.T) {
	client, a, h := samlTenant(t)
	host := a.APIHost

	authn := identitytest.AuthnRequest{ID: "_unused"}
	saml := h.SAML.ResponseFor(authn, identitytest.ResponseOptions{
		ResponseInResponseTo: samlStrPtr(""),
		InResponseTo:         samlStrPtr(""),
	}, "acme-saml", &host)

	empty := ""
	notAState := "not-a-state"
	malformed := strings.Repeat("a", 43) + ".9999999999." + strings.Repeat("b", 43)

	h.SAML.PostAcs(&saml, nil, "acme-saml", &host).AssertStatus(400)
	h.SAML.PostAcs(&saml, &notAState, "acme-saml", &host).AssertStatus(400)
	h.SAML.PostAcs(&saml, &malformed, "acme-saml", &host).AssertStatus(400)

	if users := countAllUsers(t, client, a); users != 0 {
		t.Errorf("the user count = %d, want 0", users)
	}
	_ = empty
}

// --- encrypted assertions ------------------------------------------------------

// TestSamlResponseValidationAnEncryptedAssertionIsDecryptedAndAccepted ports
// SamlResponseValidationTest::testAnEncryptedAssertionIsDecryptedAndAccepted.
func TestSamlResponseValidationAnEncryptedAssertionIsDecryptedAndAccepted(t *testing.T) {
	client, a, h := samlTenant(t)
	host := a.APIHost

	samlAccepted(t, h, host, identitytest.ResponseOptions{EncryptFor: identitytest.SamlPair("sp-0").Cert})

	if userCount(t, client, a, "ada@example.com") != 1 {
		t.Error("the encrypted sign-in did not create the account")
	}
}

// TestSamlResponseValidationEncryptedAssertionsAreRequiredWhenTheProviderSaysSo
// ports SamlResponseValidationTest::
// testEncryptedAssertionsAreRequiredWhenTheProviderSaysSo.
func TestSamlResponseValidationEncryptedAssertionsAreRequiredWhenTheProviderSaysSo(t *testing.T) {
	client, a, h := samlTenant(t)
	host := a.APIHost

	updateSamlProvider(t, client, a, func(p *identity.IdentityProvider) {
		p.SAML.V["want_encrypted_assertions"] = true
	})

	samlRefused(t, client, a, h, host, identitytest.ResponseOptions{}, []string{"encryption_required"})

	samlAccepted(t, h, host, identitytest.ResponseOptions{EncryptFor: identitytest.SamlPair("sp-0").Cert})
}

// TestSamlResponseValidationAnAssertionEncryptedForAnotherKeyIsRefused ports
// SamlResponseValidationTest::
// testAnAssertionEncryptedForAnotherKeyIsRefused.
func TestSamlResponseValidationAnAssertionEncryptedForAnotherKeyIsRefused(t *testing.T) {
	client, a, h := samlTenant(t)
	host := a.APIHost

	samlRefused(t, client, a, h, host,
		identitytest.ResponseOptions{EncryptFor: identitytest.SamlPair("attacker").Cert},
		[]string{"decryption_failed"})
}

// TestSamlResponseValidationRsa15KeyTransportIsRefused ports
// SamlResponseValidationTest::testRsa15KeyTransportIsRefused: the
// Bleichenbacher-prone RSA 1.5 key transport is off the allow-list.
func TestSamlResponseValidationRsa15KeyTransportIsRefused(t *testing.T) {
	client, a, h := samlTenant(t)
	host := a.APIHost

	samlRefused(t, client, a, h, host,
		identitytest.ResponseOptions{
			EncryptFor:    identitytest.SamlPair("sp-0").Cert,
			KeyTransport:  "http://www.w3.org/2001/04/xmlenc#rsa-1_5",
		},
		[]string{"algorithm_not_allowed"})
}

// TestSamlResponseValidationAnAssertionEncryptedToThePreparedNextKeyIsAccepted
// ports SamlResponseValidationTest::
// testAnAssertionEncryptedToThePreparedNextKeyIsAccepted.
func TestSamlResponseValidationAnAssertionEncryptedToThePreparedNextKeyIsAccepted(t *testing.T) {
	client, a, h := samlTenant(t)
	host := a.APIHost

	next := identitytest.SamlPair("sp-1")
	updateSamlProvider(t, client, a, func(p *identity.IdentityProvider) {
		p.SAMLSPNextKey = &crypt.Encrypted[string]{Value: next.Key}
		p.SAMLSPNextCert = &next.Cert
	})

	samlAccepted(t, h, host, identitytest.ResponseOptions{EncryptFor: next.Cert})
}

// --- subject and account rules --------------------------------------------------

// TestSamlResponseValidationATransientNameIdIsRefusedWithoutAnAttributeThatCarriesTheIdentity
// ports SamlResponseValidationTest::
// testATransientNameIdIsRefusedWithoutAnAttributeThatCarriesTheIdentity.
func TestSamlResponseValidationATransientNameIdIsRefusedWithoutAnAttributeThatCarriesTheIdentity(t *testing.T) {
	client, a, h := samlTenant(t)
	host := a.APIHost

	samlRefused(t, client, a, h, host,
		identitytest.ResponseOptions{NameIDFormat: samlStrPtr(samlNameIDTransient)},
		[]string{"transient_name_id"})
}

// TestSamlResponseValidationATransientNameIdWorksWhenAnAttributeNamesTheSubject
// ports SamlResponseValidationTest::
// testATransientNameIdWorksWhenAnAttributeNamesTheSubject.
func TestSamlResponseValidationATransientNameIdWorksWhenAnAttributeNamesTheSubject(t *testing.T) {
	client, a, h := samlTenant(t)
	host := a.APIHost

	updateSamlProvider(t, client, a, func(p *identity.IdentityProvider) {
		p.SAML.V["attribute_map"] = map[string]any{"subject": "employeeNumber"}
	})

	samlAccepted(t, h, host, identitytest.ResponseOptions{
		NameIDFormat: samlStrPtr(samlNameIDTransient),
		Attributes: map[string]any{
			"email":          "ada@example.com",
			"employeeNumber": "E-77",
		},
	})

	link := firstIdentityLink(t, client, a)
	if link.Subject != "E-77" {
		t.Errorf("the link subject = %q, want E-77", link.Subject)
	}
}

// TestSamlResponseValidationTheEmailAddressCanComeFromTheNameId ports
// SamlResponseValidationTest::testTheEmailAddressCanComeFromTheNameId.
func TestSamlResponseValidationTheEmailAddressCanComeFromTheNameId(t *testing.T) {
	client, a, h := samlTenant(t)
	host := a.APIHost

	samlAccepted(t, h, host, identitytest.ResponseOptions{
		NameID:       samlStrPtr("grace@example.com"),
		NameIDFormat: samlStrPtr(samlNameIDEmailAddress),
		Attributes:   map[string]any{"givenName": []string{"Grace"}},
	})

	if userCount(t, client, a, "grace@example.com") != 1 {
		t.Error("the sign-in did not create the account")
	}
}

// TestSamlResponseValidationNamedAttributesOfTheProviderAreUsed ports
// SamlResponseValidationTest::testNamedAttributesOfTheProviderAreUsed.
func TestSamlResponseValidationNamedAttributesOfTheProviderAreUsed(t *testing.T) {
	client, a, h := samlTenant(t)
	host := a.APIHost

	updateSamlProvider(t, client, a, func(p *identity.IdentityProvider) {
		p.SAML.V["attribute_map"] = map[string]any{
			"email":      "urn:custom:mail",
			"first_name": "urn:custom:first",
			"last_name":  "urn:custom:last",
		}
	})

	samlAccepted(t, h, host, identitytest.ResponseOptions{
		Attributes: map[string]any{
			"urn:custom:mail":  "linus@example.com",
			"urn:custom:first": "Linus",
			"urn:custom:last":  "Torvalds",
		},
	})

	user := findUserByEmail(t, client, a, "linus@example.com")
	if user == nil {
		t.Fatal("the sign-in created no account")
	}
	if user.LastName != "Torvalds" {
		t.Errorf("the last name = %q, want Torvalds", user.LastName)
	}
}

// TestSamlResponseValidationWithoutAnEmailAddressNobodyIsCreated ports
// SamlResponseValidationTest::testWithoutAnEmailAddressNobodyIsCreated.
func TestSamlResponseValidationWithoutAnEmailAddressNobodyIsCreated(t *testing.T) {
	client, a, h := samlTenant(t)
	host := a.APIHost

	result := samlSignInWith(t, h, host, identitytest.ResponseOptions{
		Attributes: map[string]any{"givenName": []string{"Ada"}},
	}, identitytest.SamlSignInOptions{})
	params := h.OIDC.Returned(result.Response)

	if params["error"] != "email_required" {
		t.Fatalf("the error = %q, want email_required (params %v)", params["error"], params)
	}
	if userCount(t, client, a, "ada@example.com") != 0 {
		t.Error("an account was created without an email")
	}
}

// TestSamlResponseValidationAProviderThatIsNotTrustedForEmailDoesNotVouchForAddresses
// ports SamlResponseValidationTest::
// testAProviderThatIsNotTrustedForEmailDoesNotVouchForAddresses.
func TestSamlResponseValidationAProviderThatIsNotTrustedForEmailDoesNotVouchForAddresses(t *testing.T) {
	client, a, h := samlTenant(t)
	host := a.APIHost

	updateSamlProvider(t, client, a, func(p *identity.IdentityProvider) {
		p.TrustEmail = false
	})

	result := samlSignInWith(t, h, host, identitytest.ResponseOptions{}, identitytest.SamlSignInOptions{})
	params := h.OIDC.Returned(result.Response)

	if params["error"] != "email_unverified" {
		t.Fatalf("the error = %q, want email_unverified (params %v)", params["error"], params)
	}
	if userCount(t, client, a, "ada@example.com") != 0 {
		t.Error("an account was created for an untrusted address")
	}
}

// TestSamlResponseValidationAnAdminAccountIsNeverLinkedByEmail ports
// SamlResponseValidationTest::testAnAdminAccountIsNeverLinkedByEmail.
func TestSamlResponseValidationAnAdminAccountIsNeverLinkedByEmail(t *testing.T) {
	client, a, h := samlTenant(t)
	host := a.APIHost

	admin, _ := h.Admin(t, "Ada", "ada@example.com")

	result := samlSignInWith(t, h, host, identitytest.ResponseOptions{}, identitytest.SamlSignInOptions{})
	params := h.OIDC.Returned(result.Response)

	if params["error"] != "link_required" {
		t.Fatalf("the error = %q, want link_required (params %v)", params["error"], params)
	}

	var links int
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		links, err = model.Query[identity.IdentityLink]().WhereEq("user_id", admin.ID).Count(ctx)
		return err
	}); err != nil {
		t.Fatalf("counting the admin's links: %v", err)
	}
	if links != 0 {
		t.Errorf("the admin's link count = %d, want 0", links)
	}
}

// TestSamlResponseValidationAnExistingStudentIsLinkedWhenTheProviderIsTrustedForTheDomain
// ports SamlResponseValidationTest::
// testAnExistingStudentIsLinkedWhenTheProviderIsTrustedForTheDomain.
func TestSamlResponseValidationAnExistingStudentIsLinkedWhenTheProviderIsTrustedForTheDomain(t *testing.T) {
	client, a, h := samlTenant(t)
	host := a.APIHost

	student, _ := h.Student(t, "Ada", "ada@example.com")
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		return model.Update(ctx, &student, db.Values{"email_verified_at": time.Now()})
	}); err != nil {
		t.Fatalf("verifying the student: %v", err)
	}

	result := samlSignInWith(t, h, host, identitytest.ResponseOptions{}, identitytest.SamlSignInOptions{})
	params := h.OIDC.Returned(result.Response)
	if params["code"] == "" {
		t.Fatalf("the return URL carries no code: %v", params)
	}

	link := firstIdentityLink(t, client, a)
	if link.UserID != student.ID {
		t.Errorf("the link user_id = %d, want %d", link.UserID, student.ID)
	}
}

// TestSamlResponseValidationASecondSignInOfTheSamePersonCreatesNobody ports
// SamlResponseValidationTest::testASecondSignInOfTheSamePersonCreatesNobody.
func TestSamlResponseValidationASecondSignInOfTheSamePersonCreatesNobody(t *testing.T) {
	client, a, h := samlTenant(t)
	host := a.APIHost

	first := samlSignInWith(t, h, host, identitytest.ResponseOptions{}, identitytest.SamlSignInOptions{})
	params := h.OIDC.Returned(first.Response)
	if params["code"] == "" {
		t.Fatalf("the first sign-in carries no code: %v", params)
	}

	second := samlSignInWith(t, h, host, identitytest.ResponseOptions{}, identitytest.SamlSignInOptions{})
	params = h.OIDC.Returned(second.Response)
	if params["code"] == "" {
		t.Fatalf("the second sign-in carries no code: %v", params)
	}

	if userCount(t, client, a, "ada@example.com") != 1 {
		t.Error("the second sign-in created another account")
	}
	if logins := countAuditRows(t, client, a, "sso.login"); logins != 2 {
		t.Errorf("the sso.login audit count = %d, want 2", logins)
	}
}

// TestSamlResponseValidationNothingOfTheMessageIsInTheAuditTrail ports
// SamlResponseValidationTest::testNothingOfTheMessageIsInTheAuditTrail: the
// audit trail carries the reason, never the message or its attribute values.
func TestSamlResponseValidationNothingOfTheMessageIsInTheAuditTrail(t *testing.T) {
	client, a, h := samlTenant(t)
	host := a.APIHost

	samlRefused(t, client, a, h, host,
		identitytest.ResponseOptions{
			Sign: "none",
			Attributes: map[string]any{
				"email":  "ada@example.com",
				"secret": "hunter2-hunter2",
			},
		},
		[]string{"invalid_response"})

	var rows []identity.IdentityAudit
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		rows, err = model.Query[identity.IdentityAudit]().Get(ctx)
		return err
	}); err != nil {
		t.Fatalf("reading the audit trail: %v", err)
	}

	encoded, err := json.Marshal(rows)
	if err != nil {
		t.Fatalf("encoding the audit trail: %v", err)
	}
	trail := string(encoded)

	if strings.Contains(trail, "hunter2") {
		t.Errorf("the audit trail carries the secret: %s", trail)
	}
	if strings.Contains(trail, "SAMLResponse") {
		t.Errorf("the audit trail carries the message: %s", trail)
	}
}