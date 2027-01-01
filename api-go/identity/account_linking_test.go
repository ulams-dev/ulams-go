package identity_test

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/db"
	"go.laravel.com/eventtest"
	"go.laravel.com/hash"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/auth"
	"app/compat"
	"app/identity"
	identitytest "app/identity/testing"
	"app/passport"
	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
)

// This file ports the PHP AccountLinkingTest
// (api/packages/identity/tests/Feature/AccountLinkingTest.php): who an
// identity may become — a new student, a trusted link, or a refusal. Each
// test signs in over the harness's fake OIDC provider and reads the coarse
// outcome the browser sees: the one-time code or the refusal reason the
// return URL carries.
//
// The resolver-level behaviour is ported in account_resolver_test.go; this
// file drives the same rules through the HTTP sign-in. The deliberate
// differences from the PHP assertions are recorded in
// port/packages/identity/deviations.md: a claimed account's password is an
// unusable random hash rather than null (the Go schema declares
// users.password NOT NULL), so the test asserts the old password no longer
// works.

// linkingTenant boots a tenant with the identity harness and one enabled
// "acme" OIDC provider pointed at the fake IdP, the setUp of the account
// linking tests. The mutate callback carries the provider's switches the
// test needs (trust, domains, JIT, default role); it may be nil.
func linkingTenant(t *testing.T, mutate func(*identity.IdentityProvider)) (*laraveltest.Client, tenancy.Tenant, *identitytest.Harness) {
	t.Helper()

	client := tests.New(t, append(identitytest.ClientOptions(),
		laraveltest.OptionFunc(func(_ testing.TB, options *laravel.Options) {
			options.Packages = append(options.Packages, scimModelFieldsPackage{fields: emptyModelFields()})
		}),
	)...)
	a, _ := tenancytest.TwoTenants(t, client)
	h := identitytest.New(t, client, a)
	h.ProviderWith(t, "acme", mutate)

	// Return the harness's tenant, not the throwaway one TwoTenants answered:
	// setupTenant stored the Passport keys on it, and the claim test issues a
	// token directly through passport.Issue, which reads the key from the
	// context's tenant.
	return client, h.Tenant, h
}

// linkingUser creates a local user with the given role, address, verified
// flag, active flag and optional password, the Go counterpart of the PHP
// localUser helper.
func linkingUser(t *testing.T, client *laraveltest.Client, a tenancy.Tenant, role, email string, verified, active bool, password string) auth.User {
	t.Helper()

	dto := auth.UserSaveDto{
		FirstName: "Ada", LastName: "Lovelace",
		Email:     &email,
		IsActive:  active,
		Roles:     []string{role},
		Verified:  verified,
	}
	if password != "" {
		dto.Password = &password
	}

	return createUser(t, client, a, dto)
}

// linkingOutcome signs in and answers the coarse outcome the browser sees:
// "code" on success, or the refusal reason the return URL carries. It is the
// Go counterpart of the PHP outcome helper.
func linkingOutcome(t *testing.T, a tenancy.Tenant, h *identitytest.Harness, claims map[string]any, opts identitytest.SignInOptions) string {
	t.Helper()

	host := a.APIHost
	if opts.Slug == "" {
		opts.Slug = "acme"
	}
	if opts.StartHost == nil {
		opts.StartHost = &host
	}
	if opts.Host == nil {
		opts.Host = &host
	}

	h.OIDC.NewVerifier()
	result := h.OIDC.SignIn(claims, opts)
	query := h.OIDC.Returned(result.Response)
	if code := query["code"]; code != "" {
		return "code"
	}

	return query["error"]
}

// TestAccountLinkingAnExistingAccountIsNotLinkedByEmailWithoutTrust ports
// testAnExistingAccountIsNotLinkedByEmailWithoutTrust: an existing account is
// not linked by e-mail while the provider is untrusted.
func TestAccountLinkingAnExistingAccountIsNotLinkedByEmailWithoutTrust(t *testing.T) {
	client, a, h := linkingTenant(t, nil)
	user := linkingUser(t, client, a, "student", "ada@example.com", true, true, "")

	if got := linkingOutcome(t, a, h, nil, identitytest.SignInOptions{}); got != "link_required" {
		t.Fatalf("the outcome = %q, want link_required", got)
	}
	if got := latestAuditReason(t, client, a); got != "not_trusted_for_domain" {
		t.Errorf("the audit reason = %q, want not_trusted_for_domain", got)
	}
	if count := countIdentityLinks(t, client, a); count != 0 {
		t.Errorf("the link count = %d, want 0", count)
	}
	if count := userCount(t, client, a, "ada@example.com"); count != 1 {
		t.Errorf("the user count for ada@example.com = %d, want 1", count)
	}
	if user.Email == nil {
		t.Error("the user's email is null")
	}
}

// TestAccountLinkingATrustedProviderLinksAnExistingStudentWhoseAddressItVouchesFor
// ports testATrustedProviderLinksAnExistingStudentWhoseAddressItVouchesFor: a
// trusted provider links an existing student whose address it vouches for.
func TestAccountLinkingATrustedProviderLinksAnExistingStudentWhoseAddressItVouchesFor(t *testing.T) {
	client, a, h := linkingTenant(t, func(p *identity.IdentityProvider) { p.TrustEmail = true })
	user := linkingUser(t, client, a, "student", "ada@example.com", true, true, "")

	if got := linkingOutcome(t, a, h, nil, identitytest.SignInOptions{}); got != "code" {
		t.Fatalf("the outcome = %q, want code", got)
	}

	var link identity.IdentityLink
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		link, err = model.Query[identity.IdentityLink]().First(ctx)
		return err
	}); err != nil {
		t.Fatalf("reading the link: %v", err)
	}
	if link.UserID != user.ID || link.LinkedVia != identity.LinkedViaEmailTrust || link.Subject != "subject-1" {
		t.Errorf("the link = %d/%s/%s, want %d/%s/subject-1",
			link.UserID, link.LinkedVia, link.Subject, user.ID, identity.LinkedViaEmailTrust)
	}
	if count := userCount(t, client, a, "ada@example.com"); count != 1 {
		t.Errorf("the user count for ada@example.com = %d, want 1", count)
	}
	if countAuditRows(t, client, a, "sso.link") == 0 {
		t.Error("no sso.link audit row was recorded")
	}
}

// TestAccountLinkingTrustNeedsTheProviderToSayTheAddressIsVerified ports
// testTrustNeedsTheProviderToSayTheAddressIsVerified: a trusted provider still
// needs the email_verified claim to be true; a false, absent or string value
// is not a verification.
func TestAccountLinkingTrustNeedsTheProviderToSayTheAddressIsVerified(t *testing.T) {
	client, a, h := linkingTenant(t, func(p *identity.IdentityProvider) { p.TrustEmail = true })
	linkingUser(t, client, a, "student", "ada@example.com", true, true, "")

	if got := linkingOutcome(t, a, h, map[string]any{"email_verified": false}, identitytest.SignInOptions{}); got != "link_required" {
		t.Fatalf("the outcome (email_verified=false) = %q, want link_required", got)
	}
	if got := latestAuditReason(t, client, a); got != "email_not_verified_by_provider" {
		t.Errorf("the audit reason = %q, want email_not_verified_by_provider", got)
	}
	if got := linkingOutcome(t, a, h, map[string]any{"email_verified": nil}, identitytest.SignInOptions{}); got != "link_required" {
		t.Errorf("the outcome (email_verified absent) = %q, want link_required", got)
	}
	// a string is not a verification
	if got := linkingOutcome(t, a, h, map[string]any{"email_verified": "yes"}, identitytest.SignInOptions{}); got != "link_required" {
		t.Errorf("the outcome (email_verified=\"yes\") = %q, want link_required", got)
	}
	if count := countIdentityLinks(t, client, a); count != 0 {
		t.Errorf("the link count = %d, want 0", count)
	}
}

// TestAccountLinkingTrustOnlyCoversTheDomainsOfTheOrganisation ports
// testTrustOnlyCoversTheDomainsOfTheOrganisation: trust covers only the
// provider's own domains.
func TestAccountLinkingTrustOnlyCoversTheDomainsOfTheOrganisation(t *testing.T) {
	client, a, h := linkingTenant(t, func(p *identity.IdentityProvider) {
		p.TrustEmail = true
		p.EmailDomains = &db.JSON[[]string]{V: []string{"corp.example"}}
	})
	linkingUser(t, client, a, "student", "ada@example.com", true, true, "")

	if got := linkingOutcome(t, a, h, nil, identitytest.SignInOptions{}); got != "link_required" {
		t.Fatalf("the outcome = %q, want link_required", got)
	}
	if got := latestAuditReason(t, client, a); got != "not_trusted_for_domain" {
		t.Errorf("the audit reason = %q, want not_trusted_for_domain", got)
	}
}

// TestAccountLinkingAdminsTutorsAndSuperadminsAreNeverLinkedByEmail ports
// testAdminsTutorsAndSuperadminsAreNeverLinkedByEmail: an admin, a tutor and a
// superadmin are never linked by e-mail, however the provider vouches.
func TestAccountLinkingAdminsTutorsAndSuperadminsAreNeverLinkedByEmail(t *testing.T) {
	// The superadmin list is the auth package's static config, which
	// loadStaticConfig reads into the package globals at registration. Both
	// the client registration and the tenancytest throwaway registration
	// re-register from the process environment, so the variable is set with
	// t.Setenv rather than through the client's laraveltest.Env.
	t.Setenv("AUTH_SUPERADMIN_EMAIL", "super@example.com")

	client, a, h := linkingTenant(t, func(p *identity.IdentityProvider) { p.TrustEmail = true })

	// An admin is never linked by e-mail.
	linkingUser(t, client, a, "admin", "admin@example.com", true, true, "")
	if got := linkingOutcome(t, a, h, map[string]any{"email": "admin@example.com"}, identitytest.SignInOptions{}); got != "link_required" {
		t.Errorf("the admin outcome = %q, want link_required", got)
	}

	// A tutor is never linked by e-mail.
	linkingUser(t, client, a, "tutor", "tutor@example.com", true, true, "")
	if got := linkingOutcome(t, a, h, map[string]any{"email": "tutor@example.com"}, identitytest.SignInOptions{}); got != "link_required" {
		t.Errorf("the tutor outcome = %q, want link_required", got)
	}

	// A superadmin is never linked by e-mail.
	linkingUser(t, client, a, "student", "super@example.com", true, true, "")
	if got := linkingOutcome(t, a, h, map[string]any{"email": "super@example.com"}, identitytest.SignInOptions{}); got != "link_required" {
		t.Errorf("the superadmin outcome = %q, want link_required", got)
	}

	if count := countIdentityLinks(t, client, a); count != 0 {
		t.Errorf("the link count = %d, want 0", count)
	}
}

// TestAccountLinkingClaimingAnUnconfirmedAccountDropsItsPasswordAndTokens
// ports testClaimingAnUnconfirmedAccountDropsItsPasswordAndTokens: claiming an
// account that never confirmed its address drops its password and tokens and
// fires AccountConfirmed.
func TestAccountLinkingClaimingAnUnconfirmedAccountDropsItsPasswordAndTokens(t *testing.T) {
	client, a, h := linkingTenant(t, func(p *identity.IdentityProvider) { p.TrustEmail = true })

	// somebody registered the address with a password of their own and never
	// confirmed it
	password := "squatter-password"
	squatter := linkingUser(t, client, a, "student", "ada@example.com", false, true, password)

	// The squatter holds a token of their own.
	var tokenID string
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		issued, err := passport.Issue(ctx, &squatter.User, "squatter", []string{"*"})
		if err != nil {
			return err
		}
		tokenID = issued.AccessToken.ID

		return nil
	}); err != nil {
		t.Fatalf("issuing the squatter's token: %v", err)
	}

	// The fake records AccountConfirmed only; every other event still runs its
	// listeners.
	dispatched := eventtest.New(client, eventtest.Only(auth.AccountConfirmed{}))

	if got := linkingOutcome(t, a, h, nil, identitytest.SignInOptions{}); got != "code" {
		t.Fatalf("the outcome = %q, want code", got)
	}

	// The password no longer works and the address turned verified. The PHP
	// asserts the password is null; the Go schema declares it NOT NULL, so the
	// port stores an unusable random hash and the old password stops working.
	var fresh auth.User
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		fresh, err = model.Find[auth.User](ctx, squatter.ID)
		return err
	}); err != nil {
		t.Fatalf("re-reading the claimed user: %v", err)
	}
	if hash.Check(password, fresh.Password) {
		t.Error("the claimed account still accepts the squatter's password")
	}
	if !fresh.EmailVerified() {
		t.Error("the claimed account's email is not verified")
	}

	// The squatter's token is revoked.
	var revoked bool
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		row, err := model.Query[passport.AccessToken]().WhereEq("id", tokenID).First(ctx)
		if err != nil {
			return err
		}
		revoked = row.Revoked

		return nil
	}); err != nil {
		t.Fatalf("re-reading the token: %v", err)
	}
	if !revoked {
		t.Error("the squatter's token is not revoked")
	}

	// The AccountConfirmed event fires for the claimed account.
	dispatched.AssertDispatched(func(e auth.AccountConfirmed) bool {
		return e.User.Email != nil && *e.User.Email == "ada@example.com"
	})
}

// TestAccountLinkingInactiveUsersAreRefusedByEveryRoute ports
// testInactiveUsersAreRefusedByEveryRoute: an inactive account is refused by
// e-mail and by an existing link.
func TestAccountLinkingInactiveUsersAreRefusedByEveryRoute(t *testing.T) {
	client, a, h := linkingTenant(t, func(p *identity.IdentityProvider) { p.TrustEmail = true })
	user := linkingUser(t, client, a, "student", "ada@example.com", true, false, "")

	// by e-mail
	if got := linkingOutcome(t, a, h, nil, identitytest.SignInOptions{}); got != "account_unavailable" {
		t.Fatalf("the outcome (by e-mail) = %q, want account_unavailable", got)
	}
	if got := latestAuditReason(t, client, a); got != "user_inactive" {
		t.Errorf("the audit reason = %q, want user_inactive", got)
	}

	// by an existing link
	provider := findProviderBySlug(t, client, a, "acme")
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		return model.Create(ctx, &identity.IdentityLink{
			ProviderID: provider.ID, UserID: user.ID, Subject: "subject-1", LinkedVia: "admin",
		})
	}); err != nil {
		t.Fatalf("creating the link: %v", err)
	}
	if got := linkingOutcome(t, a, h, map[string]any{"email": "other@example.com"}, identitytest.SignInOptions{}); got != "account_unavailable" {
		t.Errorf("the outcome (by link) = %q, want account_unavailable", got)
	}
}

// TestAccountLinkingDeletedUsersAreRefusedAndTheirAddressIsNotReused ports
// testDeletedUsersAreRefusedAndTheirAddressIsNotReused: a soft-deleted account
// is refused and its address is not reused.
func TestAccountLinkingDeletedUsersAreRefusedAndTheirAddressIsNotReused(t *testing.T) {
	client, a, h := linkingTenant(t, nil)
	user := linkingUser(t, client, a, "student", "ada@example.com", true, true, "")

	// a soft delete that kept the address (account deletion masks it; an admin
	// delete does not)
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		return compat.SoftDelete(ctx, &user.User)
	}); err != nil {
		t.Fatalf("soft-deleting the user: %v", err)
	}

	if got := linkingOutcome(t, a, h, nil, identitytest.SignInOptions{}); got != "account_unavailable" {
		t.Fatalf("the outcome = %q, want account_unavailable", got)
	}
	if got := latestAuditReason(t, client, a); got != "user_deleted" {
		t.Errorf("the audit reason = %q, want user_deleted", got)
	}
	if count := userCount(t, client, a, "ada@example.com"); count != 1 {
		t.Errorf("the trashed user count for ada@example.com = %d, want 1", count)
	}
}

// TestAccountLinkingAnAddressThatDiffersOnlyInCaseIsTheSameAddress ports
// testAnAddressThatDiffersOnlyInCaseIsTheSameAddress: the address lookup is
// case-insensitive.
func TestAccountLinkingAnAddressThatDiffersOnlyInCaseIsTheSameAddress(t *testing.T) {
	client, a, h := linkingTenant(t, nil)
	linkingUser(t, client, a, "student", "ada@example.com", true, true, "")

	if got := linkingOutcome(t, a, h, map[string]any{"email": "ADA@Example.com"}, identitytest.SignInOptions{}); got != "link_required" {
		t.Fatalf("the outcome = %q, want link_required", got)
	}
	if count := userCount(t, client, a, "ada@example.com"); count != 1 {
		t.Errorf("the user count for ada@example.com = %d, want 1", count)
	}
}

// TestAccountLinkingNothingIsCreatedForAnAddressTheProviderDoesNotVouchFor
// ports testNothingIsCreatedForAnAddressTheProviderDoesNotVouchFor: an address
// the provider does not vouch for creates nothing.
func TestAccountLinkingNothingIsCreatedForAnAddressTheProviderDoesNotVouchFor(t *testing.T) {
	client, a, h := linkingTenant(t, nil)

	if got := linkingOutcome(t, a, h, map[string]any{"email_verified": false}, identitytest.SignInOptions{}); got != "email_unverified" {
		t.Fatalf("the outcome = %q, want email_unverified", got)
	}
	if findUserByEmail(t, client, a, "ada@example.com") != nil {
		t.Error("the refused sign-in created an account")
	}
	if got := latestAuditReason(t, client, a); got != "email_not_verified_by_provider" {
		t.Errorf("the audit reason = %q, want email_not_verified_by_provider", got)
	}
}

// TestAccountLinkingATrustedProviderMayCreateAccountsForAddressesItDoesNotFlag
// ports testATrustedProviderMayCreateAccountsForAddressesItDoesNotFlag: a
// trusted provider may create accounts for addresses it does not flag
// (Entra ID and other business providers send no email_verified claim).
func TestAccountLinkingATrustedProviderMayCreateAccountsForAddressesItDoesNotFlag(t *testing.T) {
	client, a, h := linkingTenant(t, func(p *identity.IdentityProvider) { p.TrustEmail = true })

	if got := linkingOutcome(t, a, h, map[string]any{"email_verified": nil}, identitytest.SignInOptions{}); got != "code" {
		t.Fatalf("the outcome = %q, want code", got)
	}
	user := findUserByEmail(t, client, a, "ada@example.com")
	if user == nil {
		t.Fatal("the sign-in created no account")
	}
	if !user.EmailVerified() {
		t.Error("the created account's email is not verified")
	}
}

// TestAccountLinkingNoEmailMeansNoAccount ports testNoEmailMeansNoAccount: a
// missing or invalid email claim creates no account.
func TestAccountLinkingNoEmailMeansNoAccount(t *testing.T) {
	client, a, h := linkingTenant(t, nil)

	if got := linkingOutcome(t, a, h, map[string]any{"email": nil}, identitytest.SignInOptions{}); got != "email_required" {
		t.Fatalf("the outcome (email absent) = %q, want email_required", got)
	}
	if got := linkingOutcome(t, a, h, map[string]any{"email": "not-an-address"}, identitytest.SignInOptions{}); got != "email_required" {
		t.Fatalf("the outcome (email invalid) = %q, want email_required", got)
	}
	if count := countAllUsers(t, client, a); count != 0 {
		t.Errorf("the user count = %d, want 0", count)
	}
}

// TestAccountLinkingAProviderWithSignUpSwitchedOffCreatesNobody ports
// testAProviderWithSignUpSwitchedOffCreatesNobody: a provider with JIT
// switched off creates nobody.
func TestAccountLinkingAProviderWithSignUpSwitchedOffCreatesNobody(t *testing.T) {
	client, a, h := linkingTenant(t, func(p *identity.IdentityProvider) { p.JitEnabled = false })

	if got := linkingOutcome(t, a, h, nil, identitytest.SignInOptions{}); got != "signup_disabled" {
		t.Fatalf("the outcome = %q, want signup_disabled", got)
	}
	if count := countAllUsers(t, client, a); count != 0 {
		t.Errorf("the user count = %d, want 0", count)
	}
}

// TestAccountLinkingASignUpWithoutAVerifiedAddressNeverTouchesOtherAccounts
// ports testASignUpWithoutAVerifiedAddressNeverTouchesOtherAccounts: a refused
// sign-in never touches the other accounts.
func TestAccountLinkingASignUpWithoutAVerifiedAddressNeverTouchesOtherAccounts(t *testing.T) {
	client, a, h := linkingTenant(t, nil)
	victimEmail := "victim@example.com"
	victim := createUser(t, client, a, auth.UserSaveDto{
		FirstName: "Victim", LastName: "User", Email: &victimEmail,
		IsActive: true, Roles: []string{"student"}, Verified: true,
	})

	linkingOutcome(t, a, h, map[string]any{"email": "victim@example.com", "email_verified": false}, identitytest.SignInOptions{})

	if count := userCount(t, client, a, "victim@example.com"); count != 1 {
		t.Errorf("the user count for victim@example.com = %d, want 1", count)
	}
	fresh := findUserByEmail(t, client, a, "victim@example.com")
	if fresh == nil || fresh.ID != victim.ID {
		t.Error("the refused sign-in touched the other account")
	}
	if count := countIdentityLinks(t, client, a); count != 0 {
		t.Errorf("the link count = %d, want 0", count)
	}
}

// TestAccountLinkingNamesAreCleanedAndHaveFallbacks ports
// testNamesAreCleanedAndHaveFallbacks: the names are cleaned of control
// characters and have fallbacks.
func TestAccountLinkingNamesAreCleanedAndHaveFallbacks(t *testing.T) {
	client, a, h := linkingTenant(t, nil)

	linkingOutcome(t, a, h, map[string]any{
		"given_name": nil, "family_name": nil,
		"name":  "Grace\x00 Brewster Hopper",
		"sub":   "s1",
		"email": "grace@example.com",
	}, identitytest.SignInOptions{})
	linkingOutcome(t, a, h, map[string]any{
		"given_name": nil, "family_name": nil, "name": nil,
		"sub":   "s2",
		"email": "linus@example.com",
	}, identitytest.SignInOptions{})

	grace := findUserByEmail(t, client, a, "grace@example.com")
	if grace == nil {
		t.Fatal("the first sign-in created no account")
	}
	if grace.FirstName != "Grace" || grace.LastName != "Brewster Hopper" {
		t.Errorf("the names = %q %q, want %q %q", grace.FirstName, grace.LastName, "Grace", "Brewster Hopper")
	}

	linus := findUserByEmail(t, client, a, "linus@example.com")
	if linus == nil {
		t.Fatal("the second sign-in created no account")
	}
	if linus.FirstName != "linus" {
		t.Errorf("the first name = %q, want %q", linus.FirstName, "linus")
	}
}

// TestAccountLinkingTheTutorRoleCanBeTheDefaultOfAProvider ports
// testTheTutorRoleCanBeTheDefaultOfAProvider: the provider's default role is
// the role a JIT-created account gets.
func TestAccountLinkingTheTutorRoleCanBeTheDefaultOfAProvider(t *testing.T) {
	client, a, h := linkingTenant(t, func(p *identity.IdentityProvider) { p.DefaultRole = "tutor" })

	if got := linkingOutcome(t, a, h, nil, identitytest.SignInOptions{}); got != "code" {
		t.Fatalf("the outcome = %q, want code", got)
	}
	user := findUserByEmail(t, client, a, "ada@example.com")
	if user == nil {
		t.Fatal("the sign-in created no account")
	}
	if !hasRole(t, client, a, user, "tutor") {
		t.Error("the user does not hold the tutor role")
	}
	if hasRole(t, client, a, user, "student") {
		t.Error("the user also holds the student role")
	}
}

// TestAccountLinkingTheSameSubjectAtAnotherProviderIsAnotherIdentity ports
// testTheSameSubjectAtAnotherProviderIsAnotherIdentity: the same subject at
// another provider is another identity; the first provider's link does not
// carry over.
func TestAccountLinkingTheSameSubjectAtAnotherProviderIsAnotherIdentity(t *testing.T) {
	_, a, h := linkingTenant(t, nil)
	h.ProviderWith(t, "second", nil)

	if got := linkingOutcome(t, a, h, nil, identitytest.SignInOptions{}); got != "code" {
		t.Fatalf("the first outcome = %q, want code", got)
	}

	// same subject and address, but the first provider's link does not carry
	// over and trust is off
	if got := linkingOutcome(t, a, h, nil, identitytest.SignInOptions{Slug: "second"}); got != "link_required" {
		t.Fatalf("the second outcome = %q, want link_required", got)
	}
}

// TestAccountLinkingEveryRefusalIsAuditedWithoutPersonalData ports
// testEveryRefusalIsAuditedWithoutPersonalData: a refusal is audited by the
// IdP actor without any personal data.
func TestAccountLinkingEveryRefusalIsAuditedWithoutPersonalData(t *testing.T) {
	client, a, h := linkingTenant(t, nil)
	linkingUser(t, client, a, "student", "ada@example.com", true, true, "")

	if got := linkingOutcome(t, a, h, nil, identitytest.SignInOptions{}); got != "link_required" {
		t.Fatalf("the outcome = %q, want link_required", got)
	}

	var audit identity.IdentityAudit
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		audit, err = model.Query[identity.IdentityAudit]().
			WhereEq("action", "sso.login_failed").
			First(ctx)
		return err
	}); err != nil {
		t.Fatalf("reading the audit row: %v", err)
	}

	if audit.Actor != identity.ActorIdp {
		t.Errorf("the audit actor = %q, want %q", audit.Actor, identity.ActorIdp)
	}
	if audit.Data == nil {
		t.Fatal("the audit row carries no data")
	}

	encoded, err := json.Marshal(audit.Data.V)
	if err != nil {
		t.Fatalf("encoding the audit data: %v", err)
	}
	if strings.Contains(string(encoded), "ada@example.com") {
		t.Errorf("the audit data carries the e-mail address: %s", encoded)
	}

	keys := make([]string, 0, len(audit.Data.V))
	for key := range audit.Data.V {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	want := []string{"reason", "refused", "slug"}
	if len(keys) != len(want) {
		t.Fatalf("the audit data keys = %v, want %v", keys, want)
	}
	for i := range want {
		if keys[i] != want[i] {
			t.Errorf("the audit data keys = %v, want %v", keys, want)
			break
		}
	}
}