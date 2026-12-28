package identity_test

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/eventtest"
	"go.laravel.com/hash"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/auth"
	"app/compat"
	"app/identity"
	"app/passport"
	"app/permissions"
	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
)

// This file ports the account-resolver unit behaviour of the PHP
// AccountLinkingTest (api/packages/identity/tests/Feature/
// AccountLinkingTest.php): JIT creation, the e-mail linking rules (trust,
// domain, verified address, privileged accounts) and the AccountConfirmed
// dispatch on claim. The full feature tests (OidcLoginTest,
// AccountLinkingTest) are ported in tasks 101423 and 101429.

// providerSeq numbers the slugs createProvider hands out: the PHP fixture
// always uses the slug 'acme' because every PHP test starts from a fresh
// database, while the Go tests create several providers per tenant.
var providerSeq atomic.Int64

// createProvider creates an OIDC provider in tenant's database; the mutate
// callback carries the provider's switches the test needs.
func createProvider(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, mutate func(*identity.IdentityProvider)) *identity.IdentityProvider {
	t.Helper()

	provider := &identity.IdentityProvider{
		Slug:       fmt.Sprintf("acme-%d", providerSeq.Add(1)),
		Name:       "Acme SSO",
		Protocol:   identity.ProtocolOIDC,
		Enabled:    true,
		JitEnabled: true,
	}
	if mutate != nil {
		mutate(provider)
	}

	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		return model.Create(ctx, provider)
	}); err != nil {
		t.Fatalf("creating the provider: %v", err)
	}

	return provider
}

// createUser creates a user in tenant's database through the auth user
// service and answers it.
func createUser(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, dto auth.UserSaveDto) auth.User {
	t.Helper()

	var user auth.User
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		var err error
		user, err = auth.NewUserService().Create(ctx, dto)
		return err
	}); err != nil {
		t.Fatalf("creating the user: %v", err)
	}

	return user
}

// resolve runs the account resolver for subject-1 in tenant's context and
// answers its result and error.
func resolve(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, provider *identity.IdentityProvider, claims map[string]any) (identity.ResolveResult, error) {
	t.Helper()

	return resolveSubject(t, client, tenant, provider, "subject-1", claims)
}

// resolveSubject runs the account resolver for the given subject in tenant's
// context and answers its result and error.
func resolveSubject(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, provider *identity.IdentityProvider, subject string, claims map[string]any) (identity.ResolveResult, error) {
	t.Helper()

	var result identity.ResolveResult
	var resolveErr error
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		result, resolveErr = identity.ResolveAccount(ctx, provider, subject, claims, 0)
		return nil
	}); err != nil {
		t.Fatalf("resolving the account: %v", err)
	}

	return result, resolveErr
}

// refused fails the test unless the error is the SsoRefusedException it
// carries, and answers it.
func refused(t *testing.T, err error) *identity.SsoRefusedException {
	t.Helper()

	var ssoErr *identity.SsoRefusedException
	if !errors.As(err, &ssoErr) {
		t.Fatalf("the resolve error = %v, want a SsoRefusedException", err)
	}

	return ssoErr
}

// verifiedClaims builds the claims a verified OIDC identity carries.
func verifiedClaims(email string) map[string]any {
	return map[string]any{
		"sub":            "subject-1",
		"email":          email,
		"email_verified": true,
	}
}

// userCount answers the number of users of tenant holding the email,
// soft-deleted rows included.
func userCount(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, email string) int {
	t.Helper()

	var count int
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		var err error
		count, err = identity.WithTrashedUsers(ctx).WhereRaw("LOWER(email) = ?", email).Count(ctx)
		return err
	}); err != nil {
		t.Fatalf("counting the users: %v", err)
	}

	return count
}

// setPassportKeys stores a fresh RSA key pair on the tenant: the private key
// PEM signs the tokens passport.Issue issues and the public key PEM is what
// passport.Verify checks them against. Both the tenant row and the struct
// are updated, the row first.
func setPassportKeys(t *testing.T, client *laraveltest.Client, tenant *tenancy.Tenant) {
	t.Helper()

	private, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generating the RSA key pair: %v", err)
	}

	privatePEM := string(pem.EncodeToMemory(&pem.Block{
		Type:  "RSA PRIVATE KEY",
		Bytes: x509.MarshalPKCS1PrivateKey(private),
	}))

	der, err := x509.MarshalPKIXPublicKey(&private.PublicKey)
	if err != nil {
		t.Fatalf("marshalling the public key: %v", err)
	}
	publicPEM := string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))

	if err := model.Update(client.Context(), tenant, db.Values{
		"passport_private_key": privatePEM,
		"passport_public_key":  publicPEM,
	}); err != nil {
		t.Fatalf("persisting the %s tenant's passport keys: %v", tenant.Slug, err)
	}

	tenant.PassportPrivateKey = &crypt.Encrypted[string]{Value: privatePEM}
	tenant.PassportPublicKey = &crypt.Encrypted[string]{Value: publicPEM}
}

// createPersonalAccessClient writes the oauth_clients row
// `php artisan passport:client --personal` creates for the tenant: the
// client passport.Issue issues tokens for.
func createPersonalAccessClient(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant) {
	t.Helper()

	clientID, err := uuid.NewV7()
	if err != nil {
		t.Fatalf("generating the client id: %v", err)
	}

	provider := "users"
	secret := "$2y$10$c2VjcmV0c2VjcmV0c2VjcmV0c2VjcmV0c2VjcmV0c2VjcmV0"
	row := passport.Client{
		ID:           clientID,
		Name:         tenant.Name + " Personal Access Client",
		Secret:       &secret,
		Provider:     &provider,
		RedirectURIs: "[]",
		GrantTypes:   `["personal_access","refresh_token"]`,
	}

	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		return model.Create(ctx, &row)
	}); err != nil {
		t.Fatalf("creating the %s personal access client: %v", tenant.Slug, err)
	}
}

// TestResolveJitCreatesAStudent ports the PHP testATrustedProviderMayCreateAccountsForAddressesItDoesNotFlag
// and the JIT half of AccountLinkingTest: no link and no local account
// creates a verified student with a jit link, the names from the claims.
func TestResolveJitCreatesAStudent(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	provider := createProvider(t, client, a, nil)

	result, err := resolve(t, client, a, provider, map[string]any{
		"sub":            "subject-1",
		"email":          "ada@example.com",
		"email_verified": true,
		"given_name":     "Ada",
		"family_name":    "Lovelace",
	})
	if err != nil {
		t.Fatalf("the resolve error = %v, want none", err)
	}
	if !result.Created {
		t.Error("the resolve result created = false, want true")
	}
	if result.LinkedVia == nil || *result.LinkedVia != identity.LinkedViaJIT {
		t.Errorf("the resolve result linked_via = %v, want jit", result.LinkedVia)
	}
	if result.User.FirstName != "Ada" || result.User.LastName != "Lovelace" {
		t.Errorf("the JIT user's name = %q %q, want Ada Lovelace", result.User.FirstName, result.User.LastName)
	}
	if !result.User.EmailVerified() {
		t.Error("the JIT user's email is not verified")
	}

	// The user holds the student role and the link row exists.
	var student bool
	var link identity.IdentityLink
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		student, err = permissions.HasRole(ctx, &result.User.User, "student")
		if err != nil {
			return err
		}
		link, err = model.Query[identity.IdentityLink]().WhereEq("user_id", result.User.ID).First(ctx)

		return err
	}); err != nil {
		t.Fatalf("checking the role and the link: %v", err)
	}
	if !student {
		t.Error("the JIT user holds no student role")
	}
	if link.LinkedVia != identity.LinkedViaJIT || link.Subject != "subject-1" || link.ProviderID != provider.ID {
		t.Errorf("the link = %+v, want a jit link of the provider at subject-1", link)
	}
}

// TestResolveTrustedProviderCreatesForUnflaggedAddress ports the PHP
// testATrustedProviderMayCreateAccountsForAddressesItDoesNotFlag: Entra ID
// and other business providers send no email_verified claim; a trusted
// provider still creates the account, verified.
func TestResolveTrustedProviderCreatesForUnflaggedAddress(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	provider := createProvider(t, client, a, func(p *identity.IdentityProvider) { p.TrustEmail = true })

	result, err := resolve(t, client, a, provider, map[string]any{
		"sub":   "subject-1",
		"email": "ada@example.com",
	})
	if err != nil {
		t.Fatalf("the resolve error = %v, want none", err)
	}
	if !result.Created {
		t.Error("the resolve result created = false, want true")
	}
	if !result.User.EmailVerified() {
		t.Error("the JIT user's email is not verified")
	}
}

// TestResolveNoEmailMeansNoAccount ports the PHP testNoEmailMeansNoAccount:
// a missing, null or invalid address refuses with email_required and creates
// nobody.
func TestResolveNoEmailMeansNoAccount(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	provider := createProvider(t, client, a, nil)

	for _, claims := range []map[string]any{
		{"sub": "subject-1"},
		{"sub": "subject-1", "email": nil},
		{"sub": "subject-1", "email": "not-an-address"},
	} {
		_, err := resolve(t, client, a, provider, claims)
		if ssoErr := refused(t, err); ssoErr.Reason != identity.SsoEmailRequired {
			t.Errorf("the refusal reason = %s, want email_required", ssoErr.Reason)
		}
	}

	if count := userCount(t, client, a, "ada@example.com"); count != 0 {
		t.Errorf("the user count = %d, want 0", count)
	}
}

// TestResolveSignupDisabledRefuses ports the PHP
// testAProviderWithSignUpSwitchedOffCreatesNobody.
func TestResolveSignupDisabledRefuses(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	provider := createProvider(t, client, a, func(p *identity.IdentityProvider) { p.JitEnabled = false })

	_, err := resolve(t, client, a, provider, verifiedClaims("ada@example.com"))
	ssoErr := refused(t, err)
	if ssoErr.Reason != identity.SsoSignupDisabled || ssoErr.Detail != "jit_disabled" {
		t.Errorf("the refusal = %s/%s, want signup_disabled/jit_disabled", ssoErr.Reason, ssoErr.Detail)
	}

	if count := userCount(t, client, a, "ada@example.com"); count != 0 {
		t.Errorf("the user count = %d, want 0", count)
	}
}

// TestResolveUnverifiedAddressWithoutTrustRefuses ports the PHP
// testNothingIsCreatedForAnAddressTheProviderDoesNotVouchFor: an address the
// provider did not vouch for would let anybody claim it before its owner
// registers.
func TestResolveUnverifiedAddressWithoutTrustRefuses(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	provider := createProvider(t, client, a, nil)

	_, err := resolve(t, client, a, provider, map[string]any{
		"sub":            "subject-1",
		"email":          "ada@example.com",
		"email_verified": false,
	})
	ssoErr := refused(t, err)
	if ssoErr.Reason != identity.SsoEmailUnverified || ssoErr.Detail != "email_not_verified_by_provider" {
		t.Errorf("the refusal = %s/%s, want email_unverified/email_not_verified_by_provider", ssoErr.Reason, ssoErr.Detail)
	}

	if count := userCount(t, client, a, "ada@example.com"); count != 0 {
		t.Errorf("the user count = %d, want 0", count)
	}
}

// TestResolveEmailLinkingRules ports the PHP
// testAnExistingAccountIsNotLinkedByEmailWithoutTrust,
// testATrustedProviderLinksAnExistingStudentWhoseAddressItVouchesFor,
// testTrustNeedsTheProviderToSayTheAddressIsVerified and
// testTrustOnlyCoversTheDomainsOfTheOrganisation: the existing account links
// by e-mail only when the provider is trusted for the address's domain, the
// provider says the address is verified and the account is not privileged.
func TestResolveEmailLinkingRules(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	email := "ada@example.com"
	user := createUser(t, client, a, auth.UserSaveDto{
		FirstName: "Ada", LastName: "Lovelace", Email: &email,
		IsActive: true, Roles: []string{"student"}, Verified: true,
	})

	// An untrusted provider does not link the existing account.
	untrusted := createProvider(t, client, a, nil)
	_, err := resolve(t, client, a, untrusted, verifiedClaims(email))
	ssoErr := refused(t, err)
	if ssoErr.Reason != identity.SsoLinkRequired || ssoErr.Detail != "not_trusted_for_domain" {
		t.Errorf("the refusal = %s/%s, want link_required/not_trusted_for_domain", ssoErr.Reason, ssoErr.Detail)
	}

	// A trusted provider links the student whose address it vouches for.
	trusted := createProvider(t, client, a, func(p *identity.IdentityProvider) {
		p.TrustEmail = true
		p.EmailDomains = &db.JSON[[]string]{V: []string{"example.com"}}
	})
	result, err := resolve(t, client, a, trusted, verifiedClaims(email))
	if err != nil {
		t.Fatalf("the resolve error = %v, want none", err)
	}
	if result.Created {
		t.Error("the resolve result created = true, want false")
	}
	if result.LinkedVia == nil || *result.LinkedVia != identity.LinkedViaEmailTrust {
		t.Errorf("the resolve result linked_via = %v, want email_trust", result.LinkedVia)
	}
	if result.User.ID != user.ID {
		t.Errorf("the resolve user id = %d, want the existing user %d", result.User.ID, user.ID)
	}

	// Trust needs the provider to say the address is verified: a false, a
	// missing and a non-boolean claim all refuse. The subject carries no
	// link, so the e-mail lookup reaches the existing account.
	for _, verified := range []any{false, nil, "yes"} {
		_, err := resolveSubject(t, client, a, trusted, "subject-2", map[string]any{
			"sub":            "subject-2",
			"email":          email,
			"email_verified": verified,
		})
		ssoErr := refused(t, err)
		if ssoErr.Reason != identity.SsoLinkRequired || ssoErr.Detail != "email_not_verified_by_provider" {
			t.Errorf("the refusal for email_verified=%v = %s/%s, want link_required/email_not_verified_by_provider", verified, ssoErr.Reason, ssoErr.Detail)
		}
	}

	// Trust only covers the domains of the organisation.
	foreign := createProvider(t, client, a, func(p *identity.IdentityProvider) {
		p.TrustEmail = true
		p.EmailDomains = &db.JSON[[]string]{V: []string{"corp.example"}}
	})
	_, err = resolve(t, client, a, foreign, verifiedClaims(email))
	ssoErr = refused(t, err)
	if ssoErr.Reason != identity.SsoLinkRequired || ssoErr.Detail != "not_trusted_for_domain" {
		t.Errorf("the refusal = %s/%s, want link_required/not_trusted_for_domain", ssoErr.Reason, ssoErr.Detail)
	}

	// The address was not duplicated and no second link exists.
	if count := userCount(t, client, a, email); count != 1 {
		t.Errorf("the user count = %d, want 1", count)
	}
	var links int
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		links, err = model.Query[identity.IdentityLink]().Count(ctx)
		return err
	}); err != nil {
		t.Fatalf("counting the links: %v", err)
	}
	if links != 1 {
		t.Errorf("the link count = %d, want 1", links)
	}
}

// TestResolvePrivilegedAccountsAreNeverLinked ports the PHP
// testAdminsTutorsAndSuperadminsAreNeverLinkedByEmail: an admin, a tutor and
// a superadmin are never linked by e-mail, however the provider vouches.
func TestResolvePrivilegedAccountsAreNeverLinked(t *testing.T) {
	t.Setenv("AUTH_SUPERADMIN_EMAIL", "super@example.com")

	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	trusted := createProvider(t, client, a, func(p *identity.IdentityProvider) {
		p.TrustEmail = true
		p.EmailDomains = &db.JSON[[]string]{V: []string{"example.com"}}
	})

	for _, entry := range []struct {
		name  string
		email string
		roles []string
	}{
		{"admin@example.com", "admin@example.com", []string{"admin"}},
		{"tutor@example.com", "tutor@example.com", []string{"tutor"}},
		{"super@example.com", "super@example.com", []string{"student"}},
	} {
		createUser(t, client, a, auth.UserSaveDto{
			FirstName: "Privileged", LastName: entry.name, Email: &entry.email,
			IsActive: true, Roles: entry.roles, Verified: true,
		})

		_, err := resolve(t, client, a, trusted, verifiedClaims(entry.email))
		ssoErr := refused(t, err)
		if ssoErr.Reason != identity.SsoLinkRequired {
			t.Errorf("the %s refusal = %s, want link_required", entry.name, ssoErr.Reason)
		}
	}

	var links int
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		links, err = model.Query[identity.IdentityLink]().Count(ctx)
		return err
	}); err != nil {
		t.Fatalf("counting the links: %v", err)
	}
	if links != 0 {
		t.Errorf("the link count = %d, want 0", links)
	}
}

// TestResolveClaimDropsPasswordAndTokens ports the PHP
// testClaimingAnUnconfirmedAccountDropsItsPasswordAndTokens: somebody
// registered the address with a password of their own and never confirmed
// it; the trusted provider's sign-in claims it — the password no longer
// works, every token is revoked, the address turns verified and the
// AccountConfirmed event fires.
func TestResolveClaimDropsPasswordAndTokens(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	setPassportKeys(t, client, &a)
	createPersonalAccessClient(t, client, a)

	trusted := createProvider(t, client, a, func(p *identity.IdentityProvider) {
		p.TrustEmail = true
		p.EmailDomains = &db.JSON[[]string]{V: []string{"example.com"}}
	})

	email := "ada@example.com"
	password := "squatter-password"
	squatter := createUser(t, client, a, auth.UserSaveDto{
		FirstName: "Squatter", LastName: "User", Email: &email, Password: &password,
		IsActive: true, Roles: []string{"student"}, Verified: false,
	})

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

	// The fake records AccountConfirmed only; every other event still runs
	// its listeners.
	dispatched := eventtest.New(client, eventtest.Only(auth.AccountConfirmed{}))

	result, err := resolve(t, client, a, trusted, verifiedClaims(email))
	if err != nil {
		t.Fatalf("the resolve error = %v, want none", err)
	}
	if result.User.ID != squatter.ID {
		t.Errorf("the resolve user id = %d, want the squatter %d", result.User.ID, squatter.ID)
	}

	// The password no longer works and the address turned verified.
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
		return e.User.Email != nil && *e.User.Email == email
	})
}

// TestResolveInactiveAndDeletedRefused ports the PHP
// testInactiveUsersAreRefusedByEveryRoute and
// testDeletedUsersAreRefusedAndTheirAddressIsNotReused: an inactive or a
// soft-deleted account is refused by e-mail and by an existing link, and a
// deleted account's address is not reused.
func TestResolveInactiveAndDeletedRefused(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	trusted := createProvider(t, client, a, func(p *identity.IdentityProvider) { p.TrustEmail = true })

	// An inactive account is refused by e-mail.
	email := "ada@example.com"
	inactive := createUser(t, client, a, auth.UserSaveDto{
		FirstName: "Ada", LastName: "Lovelace", Email: &email,
		IsActive: false, Roles: []string{"student"}, Verified: true,
	})
	_, err := resolve(t, client, a, trusted, verifiedClaims(email))
	ssoErr := refused(t, err)
	if ssoErr.Reason != identity.SsoAccountUnavailable || ssoErr.Detail != "user_inactive" {
		t.Errorf("the refusal = %s/%s, want account_unavailable/user_inactive", ssoErr.Reason, ssoErr.Detail)
	}

	// An inactive account is refused by an existing link too, whatever the
	// e-mail claim says.
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		return model.Create(ctx, &identity.IdentityLink{
			ProviderID: trusted.ID, UserID: inactive.ID, Subject: "subject-1", LinkedVia: "admin",
		})
	}); err != nil {
		t.Fatalf("creating the link: %v", err)
	}
	_, err = resolve(t, client, a, trusted, map[string]any{
		"sub": "subject-1", "email": "other@example.com", "email_verified": true,
	})
	ssoErr = refused(t, err)
	if ssoErr.Reason != identity.SsoAccountUnavailable || ssoErr.Detail != "user_inactive" {
		t.Errorf("the link refusal = %s/%s, want account_unavailable/user_inactive", ssoErr.Reason, ssoErr.Detail)
	}

	// A deleted account is refused and its address is not reused: the JIT
	// path finds the trashed row and refuses instead of creating a second
	// account. The subject carries no link, so the e-mail lookup reaches
	// the trashed row (subject-1 already links the inactive account).
	other := "victim@example.com"
	victim := createUser(t, client, a, auth.UserSaveDto{
		FirstName: "Victim", LastName: "User", Email: &other,
		IsActive: true, Roles: []string{"student"}, Verified: true,
	})
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		return compat.SoftDelete(ctx, &victim.User)
	}); err != nil {
		t.Fatalf("soft-deleting the victim: %v", err)
	}
	_, err = resolveSubject(t, client, a, trusted, "subject-victim", verifiedClaims(other))
	ssoErr = refused(t, err)
	if ssoErr.Reason != identity.SsoAccountUnavailable || ssoErr.Detail != "user_deleted" {
		t.Errorf("the refusal = %s/%s, want account_unavailable/user_deleted", ssoErr.Reason, ssoErr.Detail)
	}
	if count := userCount(t, client, a, other); count != 1 {
		t.Errorf("the user count = %d, want 1 (the trashed row, not a new account)", count)
	}
}

// TestResolveEmailCaseInsensitive ports the PHP
// testAnAddressThatDiffersOnlyInCaseIsTheSameAddress: the address lookup is
// case-insensitive.
func TestResolveEmailCaseInsensitive(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	email := "ada@example.com"
	createUser(t, client, a, auth.UserSaveDto{
		FirstName: "Ada", LastName: "Lovelace", Email: &email,
		IsActive: true, Roles: []string{"student"}, Verified: true,
	})

	trusted := createProvider(t, client, a, func(p *identity.IdentityProvider) {
		p.TrustEmail = true
		p.EmailDomains = &db.JSON[[]string]{V: []string{"example.com"}}
	})
	result, err := resolve(t, client, a, trusted, verifiedClaims("ADA@Example.com"))
	if err != nil {
		t.Fatalf("the resolve error = %v, want none", err)
	}
	if result.LinkedVia == nil || *result.LinkedVia != identity.LinkedViaEmailTrust {
		t.Errorf("the resolve result linked_via = %v, want email_trust", result.LinkedVia)
	}

	if count := userCount(t, client, a, "ada@example.com"); count != 1 {
		t.Errorf("the user count = %d, want 1", count)
	}
}

// TestResolveNamesAreCleanedAndHaveFallbacks ports the PHP
// testNamesAreCleanedAndHaveFallbacks: control characters are stripped from
// the names, a single "name" claim splits at the first space and the
// address's local part is the last fallback for the first name.
func TestResolveNamesAreCleanedAndHaveFallbacks(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	provider := createProvider(t, client, a, nil)

	// The fake IdP carries email_verified in its default claims, so the
	// resolver receives it here as well; the two identities carry the
	// subjects s1 and s2, like the PHP test.
	grace, err := resolveSubject(t, client, a, provider, "s1", map[string]any{
		"sub":            "s1",
		"email":          "grace@example.com",
		"email_verified": true,
		"name":           "Grace\x00 Brewster Hopper",
	})
	if err != nil {
		t.Fatalf("the resolve error = %v, want none", err)
	}
	if grace.User.FirstName != "Grace" || grace.User.LastName != "Brewster Hopper" {
		t.Errorf("the created user's name = %q %q, want Grace / Brewster Hopper", grace.User.FirstName, grace.User.LastName)
	}

	linus, err := resolveSubject(t, client, a, provider, "s2", map[string]any{
		"sub":            "s2",
		"email":          "linus@example.com",
		"email_verified": true,
	})
	if err != nil {
		t.Fatalf("the resolve error = %v, want none", err)
	}
	if linus.User.FirstName != "linus" {
		t.Errorf("the created user's first name = %q, want linus", linus.User.FirstName)
	}
}

// TestResolveTutorRoleCanBeTheDefaultOfAProvider ports the PHP
// testTheTutorRoleCanBeTheDefaultOfAProvider: the provider's default_role
// names the role a JIT account gets, never admin.
func TestResolveTutorRoleCanBeTheDefaultOfAProvider(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	provider := createProvider(t, client, a, func(p *identity.IdentityProvider) { p.DefaultRole = "tutor" })

	result, err := resolve(t, client, a, provider, verifiedClaims("ada@example.com"))
	if err != nil {
		t.Fatalf("the resolve error = %v, want none", err)
	}

	var tutor, admin bool
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		tutor, err = permissions.HasRole(ctx, &result.User.User, "tutor")
		if err != nil {
			return err
		}
		admin, err = permissions.HasRole(ctx, &result.User.User, "admin")

		return err
	}); err != nil {
		t.Fatalf("checking the roles: %v", err)
	}
	if !tutor {
		t.Error("the JIT user holds no tutor role")
	}
	if admin {
		t.Error("the JIT user holds the admin role")
	}
}

// TestResolveExistingLinkWins ports the PHP
// testTheSameSubjectAtAnotherProviderIsAnotherIdentity: a link for
// (provider, subject) resolves to its user whatever e-mail the provider
// sends now, and the same subject at another provider is another identity.
func TestResolveExistingLinkWins(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	email := "ada@example.com"
	user := createUser(t, client, a, auth.UserSaveDto{
		FirstName: "Ada", LastName: "Lovelace", Email: &email,
		IsActive: true, Roles: []string{"student"}, Verified: true,
	})

	first := createProvider(t, client, a, nil)
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		return model.Create(ctx, &identity.IdentityLink{
			ProviderID: first.ID, UserID: user.ID, Subject: "subject-1", LinkedVia: "admin",
		})
	}); err != nil {
		t.Fatalf("creating the link: %v", err)
	}

	// The link resolves to its user whatever the e-mail claim says.
	result, err := resolve(t, client, a, first, verifiedClaims("other@example.com"))
	if err != nil {
		t.Fatalf("the resolve error = %v, want none", err)
	}
	if result.User.ID != user.ID || result.Created || result.LinkedVia != nil {
		t.Errorf("the resolve result = %+v, want the linked user, not created, no link", result)
	}

	// The same subject at another provider is another identity: no link
	// carries over and the untrusted provider refuses.
	second := createProvider(t, client, a, func(p *identity.IdentityProvider) { p.Slug = "second" })
	_, err = resolve(t, client, a, second, verifiedClaims(email))
	if ssoErr := refused(t, err); ssoErr.Reason != identity.SsoLinkRequired {
		t.Errorf("the second provider's refusal = %s, want link_required", ssoErr.Reason)
	}
}

// TestResolveAccountsStayPerTenant is the isolation test: the JIT account
// and the provider of tenant a are invisible to tenant b.
func TestResolveAccountsStayPerTenant(t *testing.T) {
	client := tests.New(t)
	a, b := tenancytest.TwoTenants(t, client)
	provider := createProvider(t, client, a, nil)

	result, err := resolve(t, client, a, provider, verifiedClaims("ada@example.com"))
	if err != nil {
		t.Fatalf("the resolve error = %v, want none", err)
	}
	if !result.Created {
		t.Fatal("the resolve result created = false, want true")
	}

	// Tenant b sees no provider and no account.
	var found bool
	if err := tenancy.Run(client.Context(), b, func(ctx context.Context) error {
		provider, err := identity.EnabledProviderBySlug(ctx, provider.Slug)
		if err != nil {
			return err
		}
		found = provider != nil

		return err
	}); err != nil {
		t.Fatalf("reading the provider on tenant b: %v", err)
	}
	if found {
		t.Error("tenant b sees tenant a's provider")
	}
	if count := userCount(t, client, b, "ada@example.com"); count != 0 {
		t.Errorf("tenant b holds %d accounts for the address, want 0", count)
	}
}