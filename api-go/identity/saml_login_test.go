package identity_test

import (
	"context"
	"strings"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/identity"
	identitytest "app/identity/testing"
	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
)

// This file ports the PHP SamlLoginTest
// (api/packages/identity/tests/Feature/SamlLoginTest.php): a SAML sign-in
// creates a student and hands the browser a one-time code. The IdP HTTP is
// faked in memory by the harness, so no test needs an external service.

// samlTenant boots a tenant with the identity harness and one enabled SAML
// provider that trusts the fake SAML identity provider's certificate, the
// setUp of the PHP SAML feature tests. It registers the contracts.ModelFields
// fake the way oidcTenant does: the model-fields package is not ported yet and
// the account provisioner reads the contract through it (deviations.md).
func samlTenant(t *testing.T) (*laraveltest.Client, tenancy.Tenant, *identitytest.Harness) {
	t.Helper()

	client := tests.New(t, append(identitytest.ClientOptions(),
		laraveltest.OptionFunc(func(_ testing.TB, options *laravel.Options) {
			options.Packages = append(options.Packages, scimModelFieldsPackage{fields: emptyModelFields()})
		}),
	)...)
	a, _ := tenancytest.TwoTenants(t, client)
	h := identitytest.New(t, client, a)
	h.SamlProvider(t, nil)

	return client, a, h
}

// TestSamlLoginASamlSignInCreatesAStudentAndHandsTheBrowserAOneTimeCode ports
// SamlLoginTest::testASamlSignInCreatesAStudentAndHandsTheBrowserAOneTimeCode.
func TestSamlLoginASamlSignInCreatesAStudentAndHandsTheBrowserAOneTimeCode(t *testing.T) {
	client, a, h := samlTenant(t)
	host := a.APIHost

	h.OIDC.NewVerifier()
	result := h.SAML.SamlSignIn(identitytest.ResponseOptions{}, identitytest.SamlSignInOptions{
		Slug: "acme-saml",
		Host: &host,
	})

	params := h.OIDC.Returned(result.Response)
	if params["complete"] != "true" {
		t.Errorf("the complete flag = %q, want true", params["complete"])
	}
	if _, ok := params["error"]; ok {
		t.Errorf("the return URL carries an error: %v", params)
	}

	// The browser is handed a one-time code, never a JWT.
	if location := result.Response.Header.Get("Location"); strings.Contains(location, "eyJ") {
		t.Errorf("the return URL carries a JWT:\n%s", location)
	}

	ex := h.OIDC.Exchange(params["code"], nil, &host)
	ex.AssertOK()
	login := ex.JSON[ssoLogin]()
	if login.Data.Token == "" {
		t.Error("the exchange answered no token")
	}

	user := findUserByEmail(t, client, a, "ada@example.com")
	if user == nil {
		t.Fatal("the SAML sign-in created no account")
	}
	if user.FirstName != "Ada" {
		t.Errorf("the JIT first name = %q, want Ada", user.FirstName)
	}
	if !hasRole(t, client, a, user, "student") {
		t.Error("the JIT user does not hold the student role")
	}
	if !user.EmailVerified() {
		t.Error("the JIT user is not verified")
	}

	var session identity.IdentitySession
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		session, err = model.Query[identity.IdentitySession]().First(ctx)
		return err
	}); err != nil {
		t.Fatalf("reading the session: %v", err)
	}
	if session.NameID != "user-1" {
		t.Errorf("the session NameID = %q, want user-1", session.NameID)
	}
	if session.SessionIndex == nil || *session.SessionIndex != "_session-1" {
		t.Errorf("the session SessionIndex = %v, want _session-1", session.SessionIndex)
	}
	if session.UserID != user.ID {
		t.Errorf("the session user_id = %d, want %d", session.UserID, user.ID)
	}

	var loginAudit identity.IdentityAudit
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		loginAudit, err = model.Query[identity.IdentityAudit]().
			WhereEq("action", "sso.login").
			First(ctx)
		return err
	}); err != nil {
		t.Fatalf("reading the sso.login audit row: %v", err)
	}
	if loginAudit.Data == nil {
		t.Fatal("the sso.login audit row carries no data")
	}
	if protocol, _ := loginAudit.Data.V["protocol"].(string); protocol != "saml" {
		t.Errorf("the audit protocol = %q, want saml", protocol)
	}
}