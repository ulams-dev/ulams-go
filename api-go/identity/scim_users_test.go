package identity_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/hash"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/auth"
	"app/contracts"
	"app/core"
	"app/identity"
	"app/models"
	"app/permissions"
	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
	identitytest "app/identity/testing"
)

// This file is the 1:1 port of the PHP ScimUsersTest
// (api/packages/identity/tests/Feature/ScimUsersTest.php, 38 methods). It
// drives the seven Users endpoints through the identity test harness the way
// the PHP test drives them through the RunsScim trait: every IdP HTTP call is
// faked in memory, so no test needs an external service. The create (the
// default role, the e-mail fallback, the Entra "False" string, the uniqueness
// conflicts, the adoption rules, the invalid bodies and the size limits), the
// read and the list (the single user with the conditional-get, the visibility,
// the pagination, the filters, the attributes and the POST search), the PUT
// (the replace, the active-out, the id and the name conflicts, the If-Match),
// the PATCH (the Entra quirks, the pathless replace, the removals, the failing
// operation, the bad requests), the deprovisioning (the deactivation revokes
// every session and token, the delete keeps the account, the anonymise
// behaviour, the administrators' protection, the enterprise attributes, the
// manager) and the sign-in after the provisioning.
//
// The harness (identitytest.New) is the Go counterpart of the PHP TestCase:
// it seeds the permissions and the roles, stores a fresh Passport key pair and
// creates the personal access client, so the SCIM token service and the admin
// endpoints issue tokens the way the PHP application does. The enterprise
// attributes ride the contracts.ModelFields fake (provisioner_test.go) until
// the model-fields package is ported (port/packages/identity/deviations.md).

// --- helpers -----------------------------------------------------------------

// scimUsersTenant boots a tenant with the identity harness and the given
// contracts.ModelFields fake. It is the Go counterpart of the PHP
// TestCase's setUp for the SCIM users tests.
func scimUsersTenant(t *testing.T, fields *scimModelFields) (*identitytest.Harness, tenancy.Tenant) {
	t.Helper()

	options := append(identitytest.ClientOptions(), laraveltest.OptionFunc(func(_ testing.TB, opts *laravel.Options) {
		opts.Packages = append(opts.Packages, scimModelFieldsPackage{fields: fields})
	}))

	client := tests.New(t, options...)
	a, _ := tenancytest.TwoTenants(t, client)
	h := identitytest.New(t, client, a)

	return h, h.Tenant
}

// scimUsersSecret boots the tenant and the SCIM provider and token the PHP
// setUp's scimToken(scimProvider()) prepares, and answers the harness, the
// tenant and the bearer secret.
func scimUsersSecret(t *testing.T) (*identitytest.Harness, tenancy.Tenant, string) {
	t.Helper()

	h, tenant := scimUsersTenant(t, emptyModelFields())
	provider := h.SCIM.ScimProvider(t)
	secret := h.SCIM.ScimToken(provider, "")

	return h, tenant, secret
}

// scimRawRequest answers a SCIM request that carries a raw body string, the
// PHP test's $this->call with a hand-written body. It mirrors the harness
// runner's request — the SCIM media types and the tenant host.
func scimRawRequest(h *identitytest.Harness, method, path, rawBody, token string) *http.Request {
	request := httptest.NewRequest(method, identitytest.ScimBase+path, strings.NewReader(rawBody))
	request.Host = h.Tenant.APIHost
	request.Header.Set("Accept", "application/scim+json")
	request.Header.Set("Content-Type", "application/scim+json")
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}

	return request
}

// scimUserLocation answers the Location header the PHP test expects for a
// created user on the tenant's host.
func scimUserLocation(h *identitytest.Harness, id string) string {
	return "http://" + h.Tenant.APIHost + "/api/scim/v2/Users/" + id
}

// scimAuditActions answers the actions of the tenant's audit rows for the
// given actions, ordered by id — the PHP whereIn(...)->orderBy('id')->pluck.
func scimAuditActions(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, actions ...string) []string {
	t.Helper()

	var found []identity.IdentityAudit
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		var err error
		found, err = model.Query[identity.IdentityAudit]().
			WhereIn("action", actions).
			OrderBy("id").
			Get(ctx)

		return err
	}); err != nil {
		t.Fatalf("reading the audit rows: %v", err)
	}

	out := make([]string, 0, len(found))
	for _, row := range found {
		out = append(out, row.Action)
	}

	return out
}

// scimAuditCount answers the number of the tenant's audit rows for the action.
func scimAuditCount(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, action string) int {
	t.Helper()

	var count int
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		var err error
		count, err = model.Query[identity.IdentityAudit]().WhereEq("action", action).Count(ctx)

		return err
	}); err != nil {
		t.Fatalf("counting the audit rows: %v", err)
	}

	return count
}

// scimLocalUser creates a user of the tenant holding the role, with the
// verified e-mail when asked, and answers it — the PHP student(), tutor() and
// admin() factories with the email_verified_at override.
func scimLocalUser(t *testing.T, h *identitytest.Harness, name, email, role string, verified bool) models.User {
	t.Helper()

	var user models.User
	if err := tenancy.Run(h.Client.Context(), h.Tenant, func(ctx context.Context) error {
		user = models.User{Name: name, Email: &email}
		if verified {
			now := date.Now(ctx)
			user.EmailVerifiedAt = &now
		}
		if err := model.Create(ctx, &user); err != nil {
			return err
		}

		if role != "" {
			return permissions.Assign(ctx, &user, role)
		}

		return nil
	}); err != nil {
		t.Fatalf("creating the local user: %v", err)
	}

	return user
}

// scimSetPassword stores the hashed password on the user row — the PHP
// forceFill(['password' => Hash::make(...)]).
func scimSetPassword(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, userID int64, password string) {
	t.Helper()

	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		hashed, err := hash.Make(ctx, password)
		if err != nil {
			return err
		}

		return model.Update(ctx, &models.User{ID: userID}, map[string]any{"password": hashed})
	}); err != nil {
		t.Fatalf("setting the password: %v", err)
	}
}

// scimPersonalToken issues a personal access token for the user — the PHP
// PersonalAccessTokenService::issue($user, 'cli', ['learner:read'], 30).
func scimPersonalToken(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, user *models.User) string {
	t.Helper()

	var issued auth.IssuedToken
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		var err error
		issued, err = auth.NewPersonalAccessTokenService().Issue(
			ctx, tenant.APIHost, user, "cli", []string{"learner:read"}, 30,
			auth.ApiTokenKindCli, nil, "cli", nil, nil, nil)

		return err
	}); err != nil {
		t.Fatalf("issuing the personal token: %v", err)
	}

	return issued.Secret
}

// scimMeStatus answers the status of GET /api/profile/me carrying the token —
// the PHP meStatus helper.
func scimMeStatus(t *testing.T, client *laraveltest.Client, host, token string) int {
	t.Helper()

	return client.Do(apiRequest(http.MethodGet, "/api/profile/me", host, token, nil)).Status
}

// scimGrantUserPermission grants the permission to the user.
func scimGrantUserPermission(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, user *models.User, permission string) {
	t.Helper()

	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		return permissions.GivePermission(ctx, user, permission)
	}); err != nil {
		t.Fatalf("granting the permission: %v", err)
	}
}

// scimUserRoles answers the role names the user holds, sorted — the PHP
// getRoleNames()->all() for the canonicalizing assertions. The framework has
// no lazy loading and FindUser does not eager-load the roles relation, so the
// names are read through the model_has_roles pivot the way the production
// GroupRoleMapper::userRoleNames reads them.
func scimUserRoles(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, userID int64) []string {
	t.Helper()

	var names []string
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		roleIDs, err := model.Query[permissions.ModelHasRole]().
			WhereEq("model_type", permissions.ModelType).
			WhereEq("model_id", userID).
			Pluck[int64](ctx, "role_id")
		if err != nil {
			return err
		}
		if len(roleIDs) == 0 {
			return nil
		}

		names, err = model.Query[permissions.Role]().
			WhereIn("id", roleIDs).
			WhereEq("guard_name", permissions.Guard).
			Pluck[string](ctx, "name")

		return err
	}); err != nil {
		t.Fatalf("reading the user's roles: %v", err)
	}

	slices.Sort(names)

	return names
}

// scimUpdateProvider writes the columns on the provider row — the PHP
// forceFill(...)->save().
func scimUpdateProvider(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, provider *identity.IdentityProvider, values map[string]any) {
	t.Helper()

	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		return model.Update(ctx, provider, values)
	}); err != nil {
		t.Fatalf("updating the provider: %v", err)
	}
}

// --- create ------------------------------------------------------------------

// TestScimUsersCreateAUserFull ports testCreateAUser: the create answers the
// 201 with the Location and ETag headers and the full SCIM representation,
// and writes the user row, the external id row, the default role and the
// audit row.
func TestScimUsersCreateAUserFull(t *testing.T) {
	h, tenant, _ := scimUsersSecret(t)

	res := h.SCIM.Scim(http.MethodPost, "/Users", h.SCIM.UserBody("ada@example.com", map[string]any{
		"title":       "Nurse",
		"displayName": "Ada L.",
		identity.ScimEnterpriseUserSchema: map[string]any{
			"employeeNumber": "E-7",
			"department":     "ICU",
			"costCenter":     "4130",
		},
	}), nil, nil)
	res.AssertStatus(http.StatusCreated)
	assertScimContentType(t, res)

	doc := res.JSON[map[string]any]()
	id := scimString(doc["id"])

	if location := res.Header.Get("Location"); location != scimUserLocation(h, id) {
		t.Errorf("the Location header = %q, want the created user's URL", location)
	}
	meta, _ := doc["meta"].(map[string]any)
	version := scimString(meta["version"])
	if etag := res.Header.Get("ETag"); etag != version {
		t.Errorf("the ETag header = %q, want the resource's meta.version %q", etag, version)
	}
	if !regexp.MustCompile(`^W/"[0-9a-f]{24}"$`).MatchString(version) {
		t.Errorf("the meta.version = %q, want the weak ETag form", version)
	}

	schemas, _ := doc["schemas"].([]any)
	if len(schemas) != 2 || scimString(schemas[0]) != identity.ScimUserSchema || scimString(schemas[1]) != identity.ScimEnterpriseUserSchema {
		t.Errorf("the schemas = %v, want the User and the enterprise URNs", schemas)
	}
	if got := scimString(doc["userName"]); got != "ada@example.com" {
		t.Errorf("the userName = %q", got)
	}
	if got := scimString(doc["externalId"]); got != "ext-ada@example.com" {
		t.Errorf("the externalId = %q", got)
	}
	if got := scimString(doc["displayName"]); got != "Ada L." {
		t.Errorf("the displayName = %q", got)
	}
	if got := scimString(doc["title"]); got != "Nurse" {
		t.Errorf("the title = %q", got)
	}
	if active, _ := doc["active"].(bool); !active {
		t.Error("the active = false, want true")
	}
	name, _ := doc["name"].(map[string]any)
	if scimString(name["formatted"]) != "Ada Lovelace" || scimString(name["givenName"]) != "Ada" || scimString(name["familyName"]) != "Lovelace" {
		t.Errorf("the name = %v, want the Ada Lovelace parts", name)
	}
	emails, _ := doc["emails"].([]any)
	if len(emails) != 1 {
		t.Fatalf("the emails = %v, want one entry", emails)
	}
	email, _ := emails[0].(map[string]any)
	if scimString(email["value"]) != "ada@example.com" || scimString(email["type"]) != "work" {
		t.Errorf("the email entry = %v", email)
	}
	enterprise, _ := doc[identity.ScimEnterpriseUserSchema].(map[string]any)
	if scimString(enterprise["employeeNumber"]) != "E-7" || scimString(enterprise["department"]) != "ICU" || scimString(enterprise["costCenter"]) != "4130" {
		t.Errorf("the enterprise extension = %v", enterprise)
	}
	if resourceType := scimString(meta["resourceType"]); resourceType != "User" {
		t.Errorf("the meta.resourceType = %q, want User", resourceType)
	}

	userID, err := strconv.ParseInt(id, 10, 64)
	if err != nil {
		t.Fatalf("parsing the user id %q: %v", id, err)
	}
	rowEmail, firstName, lastName, isActive, verified, password := scimUserRow(t, h.Client, tenant, userID)
	if rowEmail == nil || *rowEmail != "ada@example.com" || firstName != "Ada" || lastName != "Lovelace" {
		t.Errorf("the user row = %v/%q/%q, want ada@example.com/Ada/Lovelace", rowEmail, firstName, lastName)
	}
	if !isActive {
		t.Error("the user row is not active")
	}
	if !verified {
		t.Error("the user row has no verified e-mail")
	}
	if password != "" {
		t.Error("the user row carries a password, want none")
	}
	if got := scimUserRoles(t, h.Client, tenant, userID); !slices.Equal(got, []string{"student"}) {
		t.Errorf("the user's roles = %v, want [student]", got)
	}

	ext := scimExternalRow(t, h.Client, tenant, userID)
	if ext.Source != "scim" || ext.UserNameKey == nil || *ext.UserNameKey != "ada@example.com" || ext.ExternalID == nil || *ext.ExternalID != "ext-ada@example.com" {
		t.Errorf("the external id row = %+v, want the scim row with the user name key and the external id", ext)
	}

	audit := scimAuditRow(t, h.Client, tenant, "scim.user_created")
	if audit.Actor != "scim" || audit.SubjectID == nil || *audit.SubjectID != id {
		t.Errorf("the audit row = actor %q subject %v, want scim and the user id", audit.Actor, audit.SubjectID)
	}
	if audit.ActorID == nil {
		t.Error("the audit row carries no actor id")
	}
	if strings.Contains(mustJSON(t, audit.Data), "Lovelace") {
		t.Error("the audit data carries the family name, want it masked")
	}
}

// TestScimUsersTheProvidersDefaultRoleIsUsedButNeverAdmin ports
// testTheProvidersDefaultRoleIsUsedButNeverAdmin: the provider's default role
// grants tutor, and an admin default role never grants admin.
func TestScimUsersTheProvidersDefaultRoleIsUsedButNeverAdmin(t *testing.T) {
	h, tenant := scimUsersTenant(t, emptyModelFields())

	tutorProvider := h.ProviderWith(t, "tutors", func(p *identity.IdentityProvider) {
		p.DefaultRole = "tutor"
	})
	tutorToken := h.SCIM.ScimToken(tutorProvider, "Okta")

	created := h.SCIM.Scim(http.MethodPost, "/Users", h.SCIM.UserBody("t@example.com", nil), nil, &tutorToken)
	created.AssertStatus(http.StatusCreated)
	firstID := scimString(created.JSON[map[string]any]()["id"])
	firstUserID, _ := strconv.ParseInt(firstID, 10, 64)
	if got := scimUserRoles(t, h.Client, tenant, firstUserID); !slices.Equal(got, []string{"tutor"}) {
		t.Errorf("the first user's roles = %v, want [tutor]", got)
	}

	scimUpdateProvider(t, h.Client, tenant, tutorProvider, map[string]any{"default_role": "admin"})

	second := h.SCIM.Scim(http.MethodPost, "/Users", h.SCIM.UserBody("u@example.com", nil), nil, &tutorToken)
	second.AssertStatus(http.StatusCreated)
	secondID := scimString(second.JSON[map[string]any]()["id"])
	secondUserID, _ := strconv.ParseInt(secondID, 10, 64)
	if got := scimUserRoles(t, h.Client, tenant, secondUserID); !slices.Equal(got, []string{"student"}) {
		t.Errorf("the second user's roles = %v, want [student] (the admin default never grants admin)", got)
	}
}

// TestScimUsersTheEmailDefaultsToTheUserNameAndNamesFallBack ports
// testTheEmailDefaultsToTheUserNameAndNamesFallBack: a userName without an
// e-mail entry becomes the e-mail, lower-cased, and the given name falls back
// to the local part.
func TestScimUsersTheEmailDefaultsToTheUserNameAndNamesFallBack(t *testing.T) {
	h, _, _ := scimUsersSecret(t)

	res := h.SCIM.Scim(http.MethodPost, "/Users", map[string]any{
		"schemas":  []string{identity.ScimUserSchema},
		"userName": "Grace.Hopper@Example.com",
	}, nil, nil)
	res.AssertStatus(http.StatusCreated)
	doc := res.JSON[map[string]any]()

	emails, _ := doc["emails"].([]any)
	if len(emails) != 1 {
		t.Fatalf("the emails = %v, want one entry", emails)
	}
	email, _ := emails[0].(map[string]any)
	if scimString(email["value"]) != "grace.hopper@example.com" {
		t.Errorf("the e-mail = %q, want the lower-cased userName", scimString(email["value"]))
	}
	if got := scimString(doc["userName"]); got != "Grace.Hopper@Example.com" {
		t.Errorf("the userName = %q, want it unchanged", got)
	}
	name, _ := doc["name"].(map[string]any)
	if scimString(name["givenName"]) != "grace.hopper" {
		t.Errorf("the givenName = %q, want the userName local part", scimString(name["givenName"]))
	}
}

// TestScimUsersActiveFalseAsEntraStringCreatesAnInactiveUser ports
// testActiveFalseAsEntraStringCreatesAnInactiveUser: the Entra "False" string
// creates an inactive user.
func TestScimUsersActiveFalseAsEntraStringCreatesAnInactiveUser(t *testing.T) {
	h, tenant, _ := scimUsersSecret(t)

	res := h.SCIM.Scim(http.MethodPost, "/Users", h.SCIM.UserBody("off@example.com", map[string]any{"active": "False"}), nil, nil)
	res.AssertStatus(http.StatusCreated)
	doc := res.JSON[map[string]any]()
	if active, _ := doc["active"].(bool); active {
		t.Error("the active = true, want false")
	}

	id := scimString(doc["id"])
	userID, _ := strconv.ParseInt(id, 10, 64)
	_, _, _, isActive, _, _ := scimUserRow(t, h.Client, tenant, userID)
	if isActive {
		t.Error("the user row is active, want it inactive")
	}
}

// TestScimUsersDuplicateUserNameAndExternalIdAreUniquenessErrors ports
// testDuplicateUserNameAndExternalIdAreUniquenessErrors: a taken userName and
// a taken externalId answer the 409 uniqueness conflict.
func TestScimUsersDuplicateUserNameAndExternalIdAreUniquenessErrors(t *testing.T) {
	h, tenant, _ := scimUsersSecret(t)

	h.SCIM.CreateScimUser("ada@example.com", nil)

	same := h.SCIM.Scim(http.MethodPost, "/Users", h.SCIM.UserBody("ADA@example.com", map[string]any{"externalId": "other"}), nil, nil)
	same.AssertStatus(http.StatusConflict)
	same.AssertJSONPath("status", "409")
	same.AssertJSONPath("scimType", "uniqueness")

	taken := h.SCIM.Scim(http.MethodPost, "/Users", h.SCIM.UserBody("bob@example.com", map[string]any{"externalId": "ext-ada@example.com"}), nil, nil)
	taken.AssertStatus(http.StatusConflict)
	taken.AssertJSONPath("scimType", "uniqueness")

	if count := scimExternalCount(t, h.Client, tenant); count != 1 {
		t.Errorf("the external ids = %d, want 1", count)
	}
}

// TestScimUsersAnotherAccountsEmailIsNeverClaimedUnlessTheProviderIsTrustedForTheDomain
// ports testAnotherAccountsEmailIsNeverClaimedUnlessTheProviderIsTrustedForTheDomain:
// a local account's e-mail is never claimed by a SCIM create unless the
// provider trusts the domain.
func TestScimUsersAnotherAccountsEmailIsNeverClaimedUnlessTheProviderIsTrustedForTheDomain(t *testing.T) {
	h, tenant, _ := scimUsersSecret(t)

	local := scimLocalUser(t, h, "Local", "local@example.com", string(core.UserRoleStudent), true)

	claimed := h.SCIM.Scim(http.MethodPost, "/Users", h.SCIM.UserBody("local@example.com", nil), nil, nil)
	claimed.AssertStatus(http.StatusConflict)
	claimed.AssertJSONPath("scimType", "uniqueness")

	other := h.SCIM.Scim(http.MethodPost, "/Users", h.SCIM.UserBody("someone@other.org", map[string]any{
		"emails": []any{map[string]any{"value": "local@example.com", "primary": true}},
	}), nil, nil)
	other.AssertStatus(http.StatusConflict)

	if count := scimExternalCount(t, h.Client, tenant); count != 0 {
		t.Errorf("the external ids = %d, want 0", count)
	}
	if local.Email == nil || *local.Email != "local@example.com" {
		t.Errorf("the local user's e-mail = %v, want it unchanged", local.Email)
	}
}

// TestScimUsersATrustedProviderAdoptsAnActiveVerifiedNonPrivilegedAccount
// ports testATrustedProviderAdoptsAnActiveVerifiedNonPrivilegedAccount: a
// provider that trusts the domain adopts the existing active, verified,
// non-privileged account.
func TestScimUsersATrustedProviderAdoptsAnActiveVerifiedNonPrivilegedAccount(t *testing.T) {
	h, tenant := scimUsersTenant(t, emptyModelFields())

	trusted := h.ProviderWith(t, "trusted", func(p *identity.IdentityProvider) {
		p.TrustEmail = true
	})
	token := h.SCIM.ScimToken(trusted, "Okta")
	local := scimLocalUser(t, h, "Old Name", "local@example.com", string(core.UserRoleStudent), true)
	scimUpdateProvider(t, h.Client, tenant, trusted, map[string]any{})
	if err := tenancy.Run(h.Client.Context(), tenant, func(ctx context.Context) error {
		return model.Update(ctx, &models.User{ID: local.ID}, map[string]any{"first_name": "Old"})
	}); err != nil {
		t.Fatalf("setting the first name: %v", err)
	}

	res := h.SCIM.Scim(http.MethodPost, "/Users", h.SCIM.UserBody("local@example.com", nil), nil, &token)
	res.AssertStatus(http.StatusCreated)
	doc := res.JSON[map[string]any]()

	localID := strconv.FormatInt(local.ID, 10)
	if scimString(doc["id"]) != localID {
		t.Errorf("the created id = %q, want the local user's id %q", scimString(doc["id"]), localID)
	}
	_, firstName, _, _, _, _ := scimUserRow(t, h.Client, tenant, local.ID)
	if firstName != "Ada" {
		t.Errorf("the adopted first name = %q, want Ada", firstName)
	}
	if got := scimUserRoles(t, h.Client, tenant, local.ID); !slices.Equal(got, []string{"student"}) {
		t.Errorf("the adopted user's roles = %v, want [student]", got)
	}

	audit := scimAuditRow(t, h.Client, tenant, "scim.user_created")
	if audit.Data == nil {
		t.Fatal("the audit row carries no data")
	}
	if adopted, _ := audit.Data.V["adopted"].(bool); !adopted {
		t.Errorf("the audit data's adopted = %v, want true", audit.Data.V["adopted"])
	}
}

// TestScimUsersAdoptionRefusesAdminsTutorsInactiveUnverifiedAndOtherDomains
// ports testAdoptionRefusesAdminsTutorsInactiveUnverifiedAndOtherDomains: the
// adoption refuses an admin, a tutor, an inactive account, an unverified
// account and another domain.
func TestScimUsersAdoptionRefusesAdminsTutorsInactiveUnverifiedAndOtherDomains(t *testing.T) {
	h, tenant := scimUsersTenant(t, emptyModelFields())

	trusted := h.ProviderWith(t, "trusted", func(p *identity.IdentityProvider) {
		p.TrustEmail = true
	})
	token := h.SCIM.ScimToken(trusted, "Okta")

	scimLocalUser(t, h, "Boss", "boss@example.com", string(core.UserRoleAdmin), true)
	scimLocalUser(t, h, "Teacher", "teacher@example.com", string(core.UserRoleTutor), true)

	inactive := scimLocalUser(t, h, "Gone", "gone@example.com", string(core.UserRoleStudent), true)
	if err := tenancy.Run(h.Client.Context(), tenant, func(ctx context.Context) error {
		// The query builder writes the column unconditionally: model.Update
		// against a fresh &models.User{ID: ...} would compare is_active
		// against its false zero value, see the change as "no change" and
		// skip the column.
		_, err := model.Query[models.User]().
			WhereEq("id", inactive.ID).
			Update(ctx, db.Values{"is_active": false})
		return err
	}); err != nil {
		t.Fatalf("deactivating the user: %v", err)
	}

	scimLocalUser(t, h, "Unverified", "unverified@example.com", string(core.UserRoleStudent), false)
	scimLocalUser(t, h, "X", "x@elsewhere.org", string(core.UserRoleStudent), true)

	for _, email := range []string{"boss@example.com", "teacher@example.com", "gone@example.com", "unverified@example.com", "x@elsewhere.org"} {
		res := h.SCIM.Scim(http.MethodPost, "/Users", h.SCIM.UserBody(email, nil), nil, &token)
		res.AssertStatus(http.StatusConflict)
	}

	if count := scimExternalCount(t, h.Client, tenant); count != 0 {
		t.Errorf("the external ids = %d, want 0", count)
	}
}

// TestScimUsersInvalidBodiesAreRejectedInTheScimFormat ports
// testInvalidBodiesAreRejectedInTheScimFormat: every invalid body answers the
// 400 with the right scimType.
func TestScimUsersInvalidBodiesAreRejectedInTheScimFormat(t *testing.T) {
	h, tenant, _ := scimUsersSecret(t)

	cases := []struct {
		name   string
		body   map[string]any
		typ    string
	}{
		{"no schema", map[string]any{"userName": "a@example.com"}, "invalidSyntax"},
		{"wrong schema", map[string]any{"schemas": []string{"x"}, "userName": "a@example.com"}, "invalidSyntax"},
		{"no userName", map[string]any{"schemas": []string{identity.ScimUserSchema}}, "invalidValue"},
		{"blank userName", map[string]any{"schemas": []string{identity.ScimUserSchema}, "userName": "  "}, "invalidValue"},
		{"userName not a string", map[string]any{"schemas": []string{identity.ScimUserSchema}, "userName": []any{"a"}}, "invalidValue"},
		{"no usable email", map[string]any{"schemas": []string{identity.ScimUserSchema}, "userName": "not-an-email"}, "invalidValue"},
		{"bad email", map[string]any{"schemas": []string{identity.ScimUserSchema}, "userName": "a@example.com", "emails": []any{map[string]any{"value": "nope"}}}, "invalidValue"},
		{"active not boolean", map[string]any{"schemas": []string{identity.ScimUserSchema}, "userName": "a@example.com", "active": "yes"}, "invalidValue"},
		{"name not object", map[string]any{"schemas": []string{identity.ScimUserSchema}, "userName": "a@example.com", "name": "Ada"}, "invalidValue"},
		{"name too long", map[string]any{"schemas": []string{identity.ScimUserSchema}, "userName": "a@example.com", "name": map[string]any{"givenName": strings.Repeat("a", 121)}}, "invalidValue"},
		{"manager not an id", map[string]any{"schemas": []string{identity.ScimUserSchema}, "userName": "a@example.com", identity.ScimEnterpriseUserSchema: map[string]any{"manager": map[string]any{"value": "bob"}}}, "invalidValue"},
		{"manager unknown", map[string]any{"schemas": []string{identity.ScimUserSchema}, "userName": "a@example.com", identity.ScimEnterpriseUserSchema: map[string]any{"manager": map[string]any{"value": "99999"}}}, "invalidValue"},
	}

	for _, tc := range cases {
		res := h.SCIM.Scim(http.MethodPost, "/Users", tc.body, nil, nil)
		res.AssertStatus(http.StatusBadRequest)
		if got := scimString(res.JSON[map[string]any]()["scimType"]); got != tc.typ {
			t.Errorf("%s: the scimType = %q, want %q", tc.name, got, tc.typ)
		}
	}

	if count := scimExternalCount(t, h.Client, tenant); count != 0 {
		t.Errorf("the external ids = %d, want 0", count)
	}
}

// TestScimUsersBodiesThatAreNotJsonObjectsOrTooLargeAreRefused ports
// testBodiesThatAreNotJsonObjectsOrTooLargeAreRefused: a malformed body and a
// JSON array answer the 400 invalidSyntax, and an oversized body answers 413.
func TestScimUsersBodiesThatAreNotJsonObjectsOrTooLargeAreRefused(t *testing.T) {
	h, _, secret := scimUsersSecret(t)

	malformed := h.Client.Do(scimRawRequest(h, http.MethodPost, "/Users", "{nope", secret))
	malformed.AssertStatus(http.StatusBadRequest)
	malformed.AssertJSONPath("scimType", "invalidSyntax")

	list := h.Client.Do(scimRawRequest(h, http.MethodPost, "/Users", "[1,2]", secret))
	list.AssertStatus(http.StatusBadRequest)
	list.AssertJSONPath("scimType", "invalidSyntax")

	oversized := h.Client.Do(scimRawRequest(h, http.MethodPost, "/Users",
		`{"schemas":["`+identity.ScimUserSchema+`"],"userName":"a@example.com","title":"`+strings.Repeat("x", 1048577)+`"}`, secret))
	oversized.AssertStatus(http.StatusRequestEntityTooLarge)
}

// mustJSON renders the audit data for the substring assertions.
func mustJSON(t *testing.T, data *db.JSON[map[string]any]) string {
	t.Helper()

	if data == nil {
		return ""
	}

	encoded, err := json.Marshal(data.V)
	if err != nil {
		t.Fatalf("encoding the audit data: %v", err)
	}

	return string(encoded)
}

// --- read and list ------------------------------------------------------------------

// TestScimUsersGetOneUserAndConditionalGet ports testGetOneUserAndConditionalGet:
// the single user answers the created representation with its ETag, the
// matching If-None-Match answers the 304 with the ETag, and a foreign tag
// answers the full document.
func TestScimUsersGetOneUserAndConditionalGet(t *testing.T) {
	h, _, _ := scimUsersSecret(t)

	created := h.SCIM.CreateScimUser("", nil)
	id := scimString(created["id"])

	show := h.SCIM.Scim(http.MethodGet, "/Users/"+id, nil, nil, nil)
	show.AssertOK()
	assertScimContentType(t, show)
	doc := show.JSON[map[string]any]()
	if scimString(doc["id"]) != id || scimString(doc["userName"]) != "ada@example.com" {
		t.Errorf("the shown user = %v, want the created one", doc)
	}
	meta, _ := doc["meta"].(map[string]any)
	version := scimString(meta["version"])
	if etag := show.Header.Get("ETag"); etag != version {
		t.Errorf("the ETag header = %q, want the resource's meta.version %q", etag, version)
	}

	notModified := h.SCIM.Scim(http.MethodGet, "/Users/"+id, nil, map[string]string{"If-None-Match": version}, nil)
	notModified.AssertStatus(http.StatusNotModified)
	if etag := notModified.Header.Get("ETag"); etag != version {
		t.Errorf("the 304 ETag header = %q, want %q", etag, version)
	}

	foreign := h.SCIM.Scim(http.MethodGet, "/Users/"+id, nil, map[string]string{"If-None-Match": `"other"`}, nil)
	foreign.AssertOK()
}

// TestScimUsersOnlyUsersTheProviderProvisionedAreVisible ports
// testOnlyUsersTheProviderProvisionedAreVisible: an admin and a student of the
// academy are invisible to the SCIM token, the ids the provider did not
// provision answer the 404, and the list carries only the provisioned user.
func TestScimUsersOnlyUsersTheProviderProvisionedAreVisible(t *testing.T) {
	h, _, _ := scimUsersSecret(t)

	admin, _ := h.Admin(t, "Boss", "boss@example.com")
	student, _ := h.Student(t, "Local", "local@example.com")
	mine := h.SCIM.CreateScimUser("", nil)

	for _, id := range []int64{admin.ID, student.ID} {
		res := h.SCIM.Scim(http.MethodGet, "/Users/"+strconv.FormatInt(id, 10), nil, nil, nil)
		res.AssertStatus(http.StatusNotFound)
	}

	for _, path := range []string{"/Users/abc", "/Users/0", "/Users/" + strings.Repeat("9", 25)} {
		res := h.SCIM.Scim(http.MethodGet, path, nil, nil, nil)
		res.AssertStatus(http.StatusNotFound)
	}

	list := h.SCIM.Scim(http.MethodGet, "/Users", nil, nil, nil)
	list.AssertOK()
	listDoc := list.JSON[map[string]any]()
	if total := listDoc["totalResults"]; total != float64(1) {
		t.Errorf("the totalResults = %v, want 1", total)
	}
	resources, _ := listDoc["Resources"].([]any)
	if len(resources) != 1 {
		t.Fatalf("the list = %v, want the provisioned user only", resources)
	}
	resource, _ := resources[0].(map[string]any)
	if scimString(resource["id"]) != scimString(mine["id"]) {
		t.Errorf("the listed id = %q, want %q", scimString(resource["id"]), scimString(mine["id"]))
	}
}

// TestScimUsersPaginationFollowsRfc7644 ports testPaginationFollowsRfc7644:
// the startIndex and count query parameters page the list, count=0 answers the
// empty page with the total, a negative startIndex clamps to 1, an oversized
// count is capped and a non-integer count answers the invalidValue error.
func TestScimUsersListPaginationFollowsRfc7644(t *testing.T) {
	h, _, _ := scimUsersSecret(t)

	for i := 1; i <= 5; i++ {
		h.SCIM.CreateScimUser("u"+strconv.Itoa(i)+"@example.com", nil)
	}

	page := h.SCIM.Scim(http.MethodGet, "/Users?startIndex=2&count=2", nil, nil, nil)
	page.AssertOK()
	pageDoc := page.JSON[map[string]any]()
	schemas, _ := pageDoc["schemas"].([]any)
	if len(schemas) != 1 || scimString(schemas[0]) != identity.ScimListResponseSchema {
		t.Errorf("the page schemas = %v, want the ListResponse URN", schemas)
	}
	if total := pageDoc["totalResults"]; total != float64(5) {
		t.Errorf("the totalResults = %v, want 5", total)
	}
	if start := pageDoc["startIndex"]; start != float64(2) {
		t.Errorf("the startIndex = %v, want 2", start)
	}
	if perPage := pageDoc["itemsPerPage"]; perPage != float64(2) {
		t.Errorf("the itemsPerPage = %v, want 2", perPage)
	}
	if got := scimResourceUserNames(pageDoc); len(got) != 2 || got[0] != "u2@example.com" || got[1] != "u3@example.com" {
		t.Errorf("the page = %v, want u2 and u3", got)
	}

	last := h.SCIM.Scim(http.MethodGet, "/Users?startIndex=5&count=10", nil, nil, nil)
	if got := scimResourceUserNames(last.JSON[map[string]any]()); len(got) != 1 || got[0] != "u5@example.com" {
		t.Errorf("the last page = %v, want u5", got)
	}

	empty := h.SCIM.Scim(http.MethodGet, "/Users?startIndex=50", nil, nil, nil)
	if got := scimResourceUserNames(empty.JSON[map[string]any]()); len(got) != 0 {
		t.Errorf("the empty page = %v, want none", got)
	}

	zero := h.SCIM.Scim(http.MethodGet, "/Users?count=0", nil, nil, nil)
	zero.AssertOK()
	zeroDoc := zero.JSON[map[string]any]()
	if total := zeroDoc["totalResults"]; total != float64(5) {
		t.Errorf("the count=0 totalResults = %v, want 5", total)
	}
	if perPage := zeroDoc["itemsPerPage"]; perPage != float64(0) {
		t.Errorf("the count=0 itemsPerPage = %v, want 0", perPage)
	}
	if got := scimResourceUserNames(zeroDoc); len(got) != 0 {
		t.Errorf("the count=0 Resources = %v, want none", got)
	}

	negative := h.SCIM.Scim(http.MethodGet, "/Users?startIndex=-3", nil, nil, nil)
	negativeDoc := negative.JSON[map[string]any]()
	if start := negativeDoc["startIndex"]; start != float64(1) {
		t.Errorf("the startIndex = %v, want 1", start)
	}
	if got := scimResourceUserNames(negativeDoc); len(got) != 5 {
		t.Errorf("the negative startIndex page = %d entries, want 5", len(got))
	}

	capped := h.SCIM.Scim(http.MethodGet, "/Users?count=100000", nil, nil, nil)
	if got := scimResourceUserNames(capped.JSON[map[string]any]()); len(got) != 5 {
		t.Errorf("the capped count page = %d entries, want 5", len(got))
	}

	bad := h.SCIM.Scim(http.MethodGet, "/Users?count=abc", nil, nil, nil)
	bad.AssertStatus(http.StatusBadRequest)
	bad.AssertJSONPath("scimType", "invalidValue")
}

// TestScimUsersFilters ports testFilters: the filter compiler over the
// filterable attributes — case-insensitive strings, exact externalIds,
// booleans, sub-attribute filters, presence, negation and the id comparisons.
func TestScimUsersListFilters(t *testing.T) {
	h, _, _ := scimUsersSecret(t)

	ada := h.SCIM.CreateScimUser("ada@example.com", map[string]any{
		"name":       map[string]any{"givenName": "Ada"},
		"externalId": "E1",
	})
	bob := h.SCIM.CreateScimUser("bob@example.org", map[string]any{
		"name":       map[string]any{"givenName": "Bob", "familyName": "O'Malley"},
		"externalId": "E2",
		"active":     false,
	})
	h.SCIM.CreateScimUser("cy@example.com", map[string]any{
		"name":       map[string]any{"givenName": "Cy"},
		"externalId": "E3",
	})

	names := func(filter string) []string {
		t.Helper()

		res := h.SCIM.Scim(http.MethodGet, "/Users?filter="+url.QueryEscape(filter), nil, nil, nil)
		res.AssertOK()

		return scimResourceUserNames(res.JSON[map[string]any]())
	}

	assertNames := func(filter string, want ...string) {
		t.Helper()

		got := names(filter)
		if len(got) != len(want) {
			t.Errorf("filter %q = %v, want %v", filter, got, want)

			return
		}
		for i := range want {
			if got[i] != want[i] {
				t.Errorf("filter %q = %v, want %v", filter, got, want)

				return
			}
		}
	}

	assertNames(`userName eq "ADA@example.com"`, "ada@example.com")
	assertNames(`userName ne "ada@example.com" and userName ne "cy@example.com"`, "bob@example.org")
	assertNames(`emails.value ew "example.com"`, "ada@example.com", "cy@example.com")
	assertNames(`emails.value co "example.org"`, "bob@example.org")
	assertNames(`userName sw "ad"`, "ada@example.com")
	assertNames(`active eq false`, "bob@example.org")
	assertNames(`active eq true`, "ada@example.com", "cy@example.com")
	assertNames(`externalId eq "E1" or externalId eq "E2"`, "ada@example.com", "bob@example.org")
	assertNames(`externalId eq "e1"`)
	assertNames(`not (active eq false)`, "ada@example.com", "cy@example.com")
	assertNames(`name.familyName co "o'mal"`, "bob@example.org")
	assertNames(`(userName eq "ada@example.com" or userName eq "zed@example.com") and active eq true`, "ada@example.com")
	assertNames(`name.familyName pr and not (name.familyName eq "Lovelace")`, "bob@example.org")
	assertNames(`emails[type eq "work"]`, "ada@example.com", "bob@example.org", "cy@example.com")
	assertNames(`emails[type eq "work" and value sw "ada"]`, "ada@example.com")
	assertNames(`emails[type eq "home"]`)
	assertNames(`meta.lastModified gt "2000-01-01T00:00:00Z"`, "ada@example.com", "bob@example.org", "cy@example.com")
	assertNames(`meta.lastModified lt "2000-01-01T00:00:00Z"`)
	assertNames(`id eq "`+scimString(ada["id"])+`"`, "ada@example.com")
	assertNames(`id eq "not-a-number"`)
	assertNames(`id ne "not-a-number"`, "ada@example.com", "bob@example.org", "cy@example.com")
	assertNames(`id eq `+scimString(bob["id"]), "bob@example.org")
}

// TestScimUsersFilterTextIsNeverPartOfTheQuery ports
// testFilterTextIsNeverPartOfTheQuery: the filter text is bound as a value,
// never interpolated into the query, so SQL metacharacters and LIKE wildcards
// match nothing and the users table is untouched.
func TestScimUsersFilterTextIsNeverPartOfTheQuery(t *testing.T) {
	h, tenant, _ := scimUsersSecret(t)

	h.SCIM.CreateScimUser("", nil)

	for _, filter := range []string{
		`userName eq "x' OR '1'='1"`,
		`userName eq "a%"`,
		`userName co "%"`,
		`userName co "_"`,
		`userName eq "\"; DROP TABLE users; --"`,
	} {
		res := h.SCIM.Scim(http.MethodGet, "/Users?filter="+url.QueryEscape(filter), nil, nil, nil)
		res.AssertOK()
		if got := scimResourceUserNames(res.JSON[map[string]any]()); len(got) != 0 {
			t.Errorf("filter %q = %v, want none", filter, got)
		}
	}

	var count int
	if err := tenancy.Run(h.Client.Context(), tenant, func(ctx context.Context) error {
		var err error
		count, err = model.Query[models.User]().WhereEq("email", "ada@example.com").Count(ctx)

		return err
	}); err != nil {
		t.Fatalf("counting the users: %v", err)
	}
	if count != 1 {
		t.Errorf("the ada@example.com users = %d, want 1", count)
	}
}

// TestScimUsersBadFiltersAreInvalidFilterErrors ports
// testBadFiltersAreInvalidFilterErrors: every malformed filter answers the 400
// with the invalidFilter scimType.
func TestScimUsersBadFiltersAreInvalidFilterErrors(t *testing.T) {
	h, _, _ := scimUsersSecret(t)

	for _, filter := range []string{
		"userName eq",
		`userName like "x"`,
		`password eq "x"`,
		"roles pr",
		`users.id eq "1"`,
		`active eq "true"`,
		"active gt true",
		`meta.lastModified gt "yesterday"`,
		"userName eq 5",
		`emails[type eq "work"[`,
		"name pr pr",
		`x[a eq "1"]`,
	} {
		res := h.SCIM.Scim(http.MethodGet, "/Users?filter="+url.QueryEscape(filter), nil, nil, nil)
		res.AssertStatus(http.StatusBadRequest)
		if got := scimString(res.JSON[map[string]any]()["scimType"]); got != "invalidFilter" {
			t.Errorf("filter %q: the scimType = %q, want invalidFilter", filter, got)
		}
	}
}

// TestScimUsersAttributesAndExcludedAttributes ports
// testAttributesAndExcludedAttributes: the projection keeps the named
// attributes (plus id and schemas) and drops the excluded ones,
// sub-attributes included.
func TestScimUsersListAttributesAndExcludedAttributes(t *testing.T) {
	h, _, _ := scimUsersSecret(t)

	h.SCIM.CreateScimUser("ada@example.com", map[string]any{
		"title": "Nurse",
		identity.ScimEnterpriseUserSchema: map[string]any{
			"department": "ICU",
			"costCenter": "4",
		},
	})

	only := h.SCIM.Scim(http.MethodGet, "/Users?attributes=userName,name.givenName,"+identity.ScimEnterpriseUserSchema+":department", nil, nil, nil)
	only.AssertOK()
	resources, _ := only.JSON[map[string]any]()["Resources"].([]any)
	if len(resources) != 1 {
		t.Fatalf("the projected page = %v, want one resource", resources)
	}
	resource, _ := resources[0].(map[string]any)
	keys := make([]string, 0, len(resource))
	for key := range resource {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	if !slices.Equal(keys, []string{"id", "name", "schemas", identity.ScimEnterpriseUserSchema, "userName"}) {
		t.Errorf("the projected resource keys = %v, want id, name, schemas, the enterprise URN and userName", keys)
	}
	if projectedName, _ := resource["name"].(map[string]any); len(projectedName) != 1 || scimString(projectedName["givenName"]) != "Ada" {
		t.Errorf("the projected name = %v, want the givenName only", projectedName)
	}
	if projectedEnterprise, _ := resource[identity.ScimEnterpriseUserSchema].(map[string]any); len(projectedEnterprise) != 1 || scimString(projectedEnterprise["department"]) != "ICU" {
		t.Errorf("the projected enterprise = %v, want the department only", projectedEnterprise)
	}

	without := h.SCIM.Scim(http.MethodGet, "/Users?excludedAttributes=emails,name.familyName,title", nil, nil, nil)
	without.AssertOK()
	resources, _ = without.JSON[map[string]any]()["Resources"].([]any)
	if len(resources) != 1 {
		t.Fatalf("the excluded page = %v, want one resource", resources)
	}
	resource, _ = resources[0].(map[string]any)
	if _, ok := resource["emails"]; ok {
		t.Error("the excluded resource still carries emails")
	}
	if _, ok := resource["title"]; ok {
		t.Error("the excluded resource still carries title")
	}
	projectedName, _ := resource["name"].(map[string]any)
	if _, ok := projectedName["familyName"]; ok {
		t.Error("the excluded resource still carries name.familyName")
	}
	if scimString(resource["userName"]) != "ada@example.com" {
		t.Error("the excluded resource lost its userName")
	}
}

// TestScimUsersPostSearch ports testPostSearch: the POST search variant
// filters, paginates and projects like the GET list, and a body without the
// SearchRequest schema or with a bad filter answers the SCIM error.
func TestScimUsersListPostSearch(t *testing.T) {
	h, _, _ := scimUsersSecret(t)

	h.SCIM.CreateScimUser("ada@example.com", nil)
	h.SCIM.CreateScimUser("bob@example.com", nil)

	res := h.SCIM.Scim(http.MethodPost, "/Users/.search", map[string]any{
		"schemas":    []string{identity.ScimSearchRequestSchema},
		"filter":     `userName eq "bob@example.com"`,
		"startIndex": 1,
		"count":      10,
		"attributes": []string{"userName"},
	}, nil, nil)
	res.AssertOK()
	assertScimContentType(t, res)

	doc := res.JSON[map[string]any]()
	if total := doc["totalResults"]; total != float64(1) {
		t.Errorf("the totalResults = %v, want 1", total)
	}
	resources, _ := doc["Resources"].([]any)
	if len(resources) != 1 {
		t.Fatalf("the search Resources = %v, want one entry", resources)
	}
	resource, _ := resources[0].(map[string]any)
	keys := make([]string, 0, len(resource))
	for key := range resource {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	if !slices.Equal(keys, []string{"id", "schemas", "userName"}) {
		t.Errorf("the projected resource keys = %v, want schemas, id and userName", keys)
	}
	if scimString(resource["userName"]) != "bob@example.com" {
		t.Errorf("the projected userName = %q", scimString(resource["userName"]))
	}

	noSchema := h.SCIM.Scim(http.MethodPost, "/Users/.search", map[string]any{
		"filter": `userName eq "x"`,
	}, nil, nil)
	noSchema.AssertStatus(http.StatusBadRequest)
	noSchema.AssertJSONPath("scimType", "invalidSyntax")

	bad := h.SCIM.Scim(http.MethodPost, "/Users/.search", map[string]any{
		"schemas": []string{identity.ScimSearchRequestSchema},
		"filter":  "bad filter",
	}, nil, nil)
	bad.AssertStatus(http.StatusBadRequest)
	bad.AssertJSONPath("scimType", "invalidFilter")
}

// --- PUT ---------------------------------------------------------------------------------

// TestScimUsersPutReplacesTheUser ports testPutReplacesTheUser: PUT replaces
// everything the document carries, clears what it omits (RFC 7644 3.5.1),
// moves the version, writes the user row and the audit entry.
func TestScimUsersPutReplacesTheUser(t *testing.T) {
	h, tenant, _ := scimUsersSecret(t)

	created := h.SCIM.CreateScimUser("ada@example.com", map[string]any{
		"title": "Nurse",
		identity.ScimEnterpriseUserSchema: map[string]any{"department": "ICU"},
	})
	id := scimString(created["id"])
	userID, err := strconv.ParseInt(id, 10, 64)
	if err != nil {
		t.Fatalf("parsing the user id %q: %v", id, err)
	}
	createdMeta, _ := created["meta"].(map[string]any)

	body := h.SCIM.UserBody("ada.king@example.com", map[string]any{
		"name":       map[string]any{"givenName": "Augusta", "familyName": "King"},
		"externalId": "new-ext",
	})
	body["id"] = id

	res := h.SCIM.Scim(http.MethodPut, "/Users/"+id, body, nil, nil)
	res.AssertOK()
	assertScimContentType(t, res)

	doc := res.JSON[map[string]any]()
	if scimString(doc["userName"]) != "ada.king@example.com" || scimString(doc["externalId"]) != "new-ext" {
		t.Errorf("the replaced user = %v/%v, want ada.king@example.com/new-ext", doc["userName"], doc["externalId"])
	}
	name, _ := doc["name"].(map[string]any)
	if scimString(name["givenName"]) != "Augusta" {
		t.Errorf("the replaced givenName = %q, want Augusta", scimString(name["givenName"]))
	}
	emails, _ := doc["emails"].([]any)
	if len(emails) != 1 {
		t.Fatalf("the replaced emails = %v, want one entry", emails)
	}
	email, _ := emails[0].(map[string]any)
	if scimString(email["value"]) != "ada.king@example.com" {
		t.Errorf("the replaced email = %q, want ada.king@example.com", scimString(email["value"]))
	}
	// Omitted attributes are cleared (RFC 7644 3.5.1).
	if _, ok := doc["title"]; ok {
		t.Error("the replaced user still carries title, want it cleared")
	}
	if _, ok := doc[identity.ScimEnterpriseUserSchema]; ok {
		t.Error("the replaced user still carries the enterprise extension, want it cleared")
	}
	meta, _ := doc["meta"].(map[string]any)
	if scimString(meta["version"]) == scimString(createdMeta["version"]) {
		t.Error("the version did not move on, want it changed")
	}

	rowEmail, firstName, lastName, _, _, _ := scimUserRow(t, h.Client, tenant, userID)
	if rowEmail == nil || *rowEmail != "ada.king@example.com" || firstName != "Augusta" || lastName != "King" {
		t.Errorf("the user row = %v/%q/%q, want ada.king@example.com/Augusta/King", rowEmail, firstName, lastName)
	}
	if got := scimUserRoles(t, h.Client, tenant, userID); !slices.Equal(got, []string{"student"}) {
		t.Errorf("the user's roles = %v, want [student]", got)
	}

	audit := scimAuditRow(t, h.Client, tenant, "scim.user_updated")
	want := []string{"emails", "enterprise", "externalId", "name.familyName", "name.givenName", "title", "userName"}
	if got := scimAuditChanged(audit); !slices.Equal(got, want) {
		t.Errorf("the audit changed = %v, want %v", got, want)
	}
}

// TestScimUsersPutLeavesActiveOutKeepsTheCurrentState ports
// testPutThatLeavesActiveOutKeepsTheCurrentState: a PUT without the active key
// keeps the user's current active state.
func TestScimUsersPutLeavesActiveOutKeepsTheCurrentState(t *testing.T) {
	h, tenant, _ := scimUsersSecret(t)

	created := h.SCIM.CreateScimUser("ada@example.com", map[string]any{"active": false})
	id := scimString(created["id"])
	userID, _ := strconv.ParseInt(id, 10, 64)

	body := h.SCIM.UserBody("ada@example.com", nil)
	delete(body, "active")

	res := h.SCIM.Scim(http.MethodPut, "/Users/"+id, body, nil, nil)
	res.AssertOK()
	doc := res.JSON[map[string]any]()
	if active, _ := doc["active"].(bool); active {
		t.Error("the active = true, want it kept false")
	}

	_, _, _, isActive, _, _ := scimUserRow(t, h.Client, tenant, userID)
	if isActive {
		t.Error("the user row is active, want it kept inactive")
	}
}

// TestScimUsersPutCannotChangeTheIdOrTakeAnotherUsersNames ports
// testPutCannotChangeTheIdOrTakeAnotherUsersNames: a PUT cannot change the id
// and cannot take another user's userName, email or externalId.
func TestScimUsersPutCannotChangeTheIdOrTakeAnotherUsersNames(t *testing.T) {
	h, tenant, _ := scimUsersSecret(t)

	a := h.SCIM.CreateScimUser("ada@example.com", nil)
	b := h.SCIM.CreateScimUser("bob@example.com", nil)
	aID := scimString(a["id"])
	aUserID, _ := strconv.ParseInt(aID, 10, 64)

	body := h.SCIM.UserBody("ada@example.com", nil)
	body["id"] = "999999"
	idConflict := h.SCIM.Scim(http.MethodPut, "/Users/"+aID, body, nil, nil)
	idConflict.AssertStatus(http.StatusBadRequest)
	idConflict.AssertJSONPath("scimType", "mutability")

	takenName := h.SCIM.Scim(http.MethodPut, "/Users/"+aID, h.SCIM.UserBody("bob@example.com", map[string]any{"externalId": "x"}), nil, nil)
	takenName.AssertStatus(http.StatusConflict)
	takenName.AssertJSONPath("scimType", "uniqueness")

	takenEmail := h.SCIM.Scim(http.MethodPut, "/Users/"+aID, h.SCIM.UserBody("ada@example.com", map[string]any{
		"emails": []any{map[string]any{"value": "bob@example.com"}},
	}), nil, nil)
	takenEmail.AssertStatus(http.StatusConflict)

	takenExternal := h.SCIM.Scim(http.MethodPut, "/Users/"+aID, h.SCIM.UserBody("ada@example.com", map[string]any{
		"externalId": scimString(b["externalId"]),
	}), nil, nil)
	takenExternal.AssertStatus(http.StatusConflict)

	rowEmail, _, _, _, _, _ := scimUserRow(t, h.Client, tenant, aUserID)
	if rowEmail == nil || *rowEmail != "ada@example.com" {
		t.Errorf("the user's email = %v, want it unchanged", rowEmail)
	}
}

// TestScimUsersIfMatchGuardsPutPatchAndDelete ports
// testIfMatchGuardsPutPatchAndDelete: a stale If-Match guards the PUT, the
// PATCH and the DELETE with the 412; the matching one answers the change and
// the version moves on; "*" always matches.
func TestScimUsersIfMatchGuardsPutPatchAndDelete(t *testing.T) {
	h, tenant, _ := scimUsersSecret(t)

	created := h.SCIM.CreateScimUser("", nil)
	id := scimString(created["id"])
	userID, _ := strconv.ParseInt(id, 10, 64)
	meta, _ := created["meta"].(map[string]any)
	version := scimString(meta["version"])

	stale := map[string]string{"If-Match": `W/"0000000000000000deadbeef"`}

	h.SCIM.Scim(http.MethodPut, "/Users/"+id, h.SCIM.UserBody("", nil), stale, nil).
		AssertStatus(http.StatusPreconditionFailed)
	h.SCIM.Scim(http.MethodPatch, "/Users/"+id, h.SCIM.PatchBody([]any{
		map[string]any{"op": "replace", "path": "title", "value": "x"},
	}), stale, nil).AssertStatus(http.StatusPreconditionFailed)
	h.SCIM.Scim(http.MethodDelete, "/Users/"+id, nil, stale, nil).
		AssertStatus(http.StatusPreconditionFailed)

	var reloaded *auth.User
	if err := tenancy.Run(h.Client.Context(), tenant, func(ctx context.Context) error {
		found, err := identity.FindUser(ctx, userID)
		reloaded = found

		return err
	}); err != nil {
		t.Fatalf("reloading the user: %v", err)
	}
	if reloaded == nil || reloaded.DeletedAt != nil {
		t.Error("the user was soft-deleted, want it kept")
	}
	if reloaded == nil || !reloaded.IsActive {
		t.Error("the user was deactivated, want it kept active")
	}

	ok := h.SCIM.Scim(http.MethodPatch, "/Users/"+id, h.SCIM.PatchBody([]any{
		map[string]any{"op": "replace", "path": "title", "value": "x"},
	}), map[string]string{"If-Match": version}, nil)
	ok.AssertOK()
	if scimString(ok.JSON[map[string]any]()["title"]) != "x" {
		t.Error("the PATCH did not set the title")
	}

	// The version moved on, so the old one is stale now.
	h.SCIM.Scim(http.MethodPatch, "/Users/"+id, h.SCIM.PatchBody([]any{
		map[string]any{"op": "replace", "path": "title", "value": "y"},
	}), map[string]string{"If-Match": version}, nil).
		AssertStatus(http.StatusPreconditionFailed)

	wildcard := h.SCIM.Scim(http.MethodPatch, "/Users/"+id, h.SCIM.PatchBody([]any{
		map[string]any{"op": "replace", "path": "title", "value": "z"},
	}), map[string]string{"If-Match": "*"}, nil)
	wildcard.AssertOK()
}

// --- PATCH ---------------------------------------------------------------------------------

// TestScimUsersPatchAsEntraSendsIt ports testPatchAsEntraSendsIt: the Entra
// PATCH quirks — capitalised ops, the "False"/"True" strings, the
// sub-attribute value path and the enterprise add — all land.
func TestScimUsersPatchAsEntraSendsIt(t *testing.T) {
	h, tenant, _ := scimUsersSecret(t)

	created := h.SCIM.CreateScimUser("ada@example.com", map[string]any{
		identity.ScimEnterpriseUserSchema: map[string]any{"department": "ICU"},
	})
	id := scimString(created["id"])
	userID, _ := strconv.ParseInt(id, 10, 64)

	res := h.SCIM.Scim(http.MethodPatch, "/Users/"+id, h.SCIM.PatchBody([]any{
		map[string]any{"op": "Replace", "path": "active", "value": "False"},
		map[string]any{"op": "Replace", "path": "name.givenName", "value": "Augusta"},
		map[string]any{"op": "Replace", "path": `emails[type eq "work"].value`, "value": "augusta@example.com"},
		map[string]any{"op": "Add", "path": identity.ScimEnterpriseUserSchema + ":department", "value": "Surgery"},
		map[string]any{"op": "Replace", "path": "userName", "value": "augusta@example.com"},
	}), nil, nil)
	res.AssertOK()

	doc := res.JSON[map[string]any]()
	if active, _ := doc["active"].(bool); active {
		t.Error("the active = true, want false")
	}
	name, _ := doc["name"].(map[string]any)
	if scimString(name["givenName"]) != "Augusta" {
		t.Errorf("the givenName = %q, want Augusta", scimString(name["givenName"]))
	}
	emails, _ := doc["emails"].([]any)
	if len(emails) != 1 {
		t.Fatalf("the emails = %v, want one entry", emails)
	}
	email, _ := emails[0].(map[string]any)
	if scimString(email["value"]) != "augusta@example.com" {
		t.Errorf("the email = %q, want augusta@example.com", scimString(email["value"]))
	}
	if scimString(doc["userName"]) != "augusta@example.com" {
		t.Errorf("the userName = %q, want augusta@example.com", scimString(doc["userName"]))
	}
	enterprise, _ := doc[identity.ScimEnterpriseUserSchema].(map[string]any)
	if scimString(enterprise["department"]) != "Surgery" {
		t.Errorf("the enterprise department = %q, want Surgery", scimString(enterprise["department"]))
	}

	_, _, _, isActive, _, _ := scimUserRow(t, h.Client, tenant, userID)
	if isActive {
		t.Error("the user row is active, want it inactive")
	}
}

// TestScimUsersPatchWithoutAPathReplacesTheObjectOfAttributes ports
// testPatchWithoutAPathReplacesTheObjectOfAttributes: a PATCH operation
// without a path replaces the whole object of attributes.
func TestScimUsersPatchWithoutAPathReplacesTheObjectOfAttributes(t *testing.T) {
	h, _, _ := scimUsersSecret(t)

	created := h.SCIM.CreateScimUser("", nil)
	id := scimString(created["id"])

	res := h.SCIM.Scim(http.MethodPatch, "/Users/"+id, h.SCIM.PatchBody([]any{
		map[string]any{"op": "replace", "value": map[string]any{"active": false, "title": "Retired"}},
	}), nil, nil)
	res.AssertOK()

	doc := res.JSON[map[string]any]()
	if active, _ := doc["active"].(bool); active {
		t.Error("the active = true, want false")
	}
	if scimString(doc["title"]) != "Retired" {
		t.Errorf("the title = %q, want Retired", scimString(doc["title"]))
	}
}

// TestScimUsersPatchRemovesAttributes ports testPatchRemovesAttributes: the
// remove operation drops the named attribute and the enterprise sub-attribute.
func TestScimUsersPatchRemovesAttributes(t *testing.T) {
	h, _, _ := scimUsersSecret(t)

	created := h.SCIM.CreateScimUser("ada@example.com", map[string]any{
		"title": "Nurse",
		identity.ScimEnterpriseUserSchema: map[string]any{"department": "ICU"},
	})
	id := scimString(created["id"])

	res := h.SCIM.Scim(http.MethodPatch, "/Users/"+id, h.SCIM.PatchBody([]any{
		map[string]any{"op": "remove", "path": "title"},
		map[string]any{"op": "remove", "path": identity.ScimEnterpriseUserSchema + ":department"},
	}), nil, nil)
	res.AssertOK()

	doc := res.JSON[map[string]any]()
	if _, ok := doc["title"]; ok {
		t.Error("the user still carries title, want it removed")
	}
	if _, ok := doc[identity.ScimEnterpriseUserSchema]; ok {
		t.Error("the user still carries the enterprise extension, want it removed")
	}
}

// TestScimUsersAFailingOperationChangesNothing ports
// testAFailingOperationChangesNothing: a PATCH whose third operation has no
// target answers the 400 noTarget and changes nothing at all.
func TestScimUsersAFailingOperationChangesNothing(t *testing.T) {
	h, tenant, _ := scimUsersSecret(t)

	created := h.SCIM.CreateScimUser("", nil)
	id := scimString(created["id"])
	userID, _ := strconv.ParseInt(id, 10, 64)

	res := h.SCIM.Scim(http.MethodPatch, "/Users/"+id, h.SCIM.PatchBody([]any{
		map[string]any{"op": "replace", "path": "title", "value": "Changed"},
		map[string]any{"op": "replace", "path": "active", "value": false},
		map[string]any{"op": "replace", "path": `emails[type eq "home"].value`, "value": "x@example.com"},
	}), nil, nil)
	res.AssertStatus(http.StatusBadRequest)
	res.AssertJSONPath("scimType", "noTarget")

	after := h.SCIM.Scim(http.MethodGet, "/Users/"+id, nil, nil, nil)
	after.AssertOK()
	afterDoc := after.JSON[map[string]any]()
	if scimString(afterDoc["title"]) == "Changed" {
		t.Error("the failing PATCH changed the title, want it untouched")
	}
	if active, _ := afterDoc["active"].(bool); !active {
		t.Error("the failing PATCH deactivated the user, want it untouched")
	}

	_, _, _, isActive, _, _ := scimUserRow(t, h.Client, tenant, userID)
	if !isActive {
		t.Error("the user row is inactive, want it untouched")
	}
}

// TestScimUsersBadPatchRequests ports testBadPatchRequests: the malformed
// PATCH bodies answer the right scimType.
func TestScimUsersBadPatchRequests(t *testing.T) {
	h, _, _ := scimUsersSecret(t)

	created := h.SCIM.CreateScimUser("", nil)
	id := scimString(created["id"])
	path := "/Users/" + id

	noOperations := h.SCIM.Scim(http.MethodPatch, path, map[string]any{"Operations": []any{}}, nil, nil)
	noOperations.AssertStatus(http.StatusBadRequest)
	noOperations.AssertJSONPath("scimType", "invalidSyntax")

	idPath := h.SCIM.Scim(http.MethodPatch, path, h.SCIM.PatchBody([]any{
		map[string]any{"op": "replace", "path": "id", "value": "5"},
	}), nil, nil)
	idPath.AssertStatus(http.StatusBadRequest)
	idPath.AssertJSONPath("scimType", "mutability")

	blankUserName := h.SCIM.Scim(http.MethodPatch, path, h.SCIM.PatchBody([]any{
		map[string]any{"op": "replace", "path": "userName", "value": ""},
	}), nil, nil)
	blankUserName.AssertStatus(http.StatusBadRequest)
	blankUserName.AssertJSONPath("scimType", "invalidValue")

	badActive := h.SCIM.Scim(http.MethodPatch, path, h.SCIM.PatchBody([]any{
		map[string]any{"op": "replace", "path": "active", "value": "maybe"},
	}), nil, nil)
	badActive.AssertStatus(http.StatusBadRequest)
	badActive.AssertJSONPath("scimType", "invalidValue")

	removeUserName := h.SCIM.Scim(http.MethodPatch, path, h.SCIM.PatchBody([]any{
		map[string]any{"op": "remove", "path": "userName"},
	}), nil, nil)
	removeUserName.AssertStatus(http.StatusBadRequest)

	noTarget := h.SCIM.Scim(http.MethodPatch, path, h.SCIM.PatchBody([]any{
		map[string]any{"op": "remove"},
	}), nil, nil)
	noTarget.AssertStatus(http.StatusBadRequest)
	noTarget.AssertJSONPath("scimType", "noTarget")
}

// --- deprovisioning ----------------------------------------------------------------------------

// scimUsersAnonymiseTenant boots a tenant with the identity harness, an empty
// model-fields fake and the anonymise delete behaviour — the Go counterpart
// of the PHP config(['ulams_identity.scim.delete_behaviour' => 'anonymise']).
func scimUsersAnonymiseTenant(t *testing.T) (*identitytest.Harness, tenancy.Tenant) {
	t.Helper()

	options := append(identitytest.ClientOptions(),
		laraveltest.Env(map[string]string{"IDENTITY_SCIM_DELETE": "anonymise"}),
		laraveltest.OptionFunc(func(_ testing.TB, opts *laravel.Options) {
			opts.Packages = append(opts.Packages, scimModelFieldsPackage{fields: emptyModelFields()})
		}))

	client := tests.New(t, options...)
	a, _ := tenancytest.TwoTenants(t, client)
	h := identitytest.New(t, client, a)

	return h, h.Tenant
}

// scimFindUser reloads the user row as the pointer the SCIM token and the
// personal token services take; it answers nil for a user the plain query no
// longer sees (a soft-deleted one).
func scimFindUser(t *testing.T, h *identitytest.Harness, tenant tenancy.Tenant, userID int64) *auth.User {
	t.Helper()

	var user *auth.User
	if err := tenancy.Run(h.Client.Context(), tenant, func(ctx context.Context) error {
		found, err := identity.FindUser(ctx, userID)
		if err != nil {
			return err
		}
		user = found

		return nil
	}); err != nil {
		t.Fatalf("reading the user: %v", err)
	}

	return user
}

// scimFirstProvider answers the tenant's first identity provider — the PHP
// IdentityProvider::query()->firstOrFail().
func scimFirstProvider(t *testing.T, h *identitytest.Harness, tenant tenancy.Tenant) identity.IdentityProvider {
	t.Helper()

	var provider identity.IdentityProvider
	if err := tenancy.Run(h.Client.Context(), tenant, func(ctx context.Context) error {
		found, err := model.Query[identity.IdentityProvider]().First(ctx)
		if err != nil {
			return err
		}
		provider = found

		return nil
	}); err != nil {
		t.Fatalf("reading the provider: %v", err)
	}

	return provider
}

// TestScimUsersActiveFalseDeactivatesAndRevokesEverySessionAndToken ports
// testActiveFalseDeactivatesAndRevokesEverySessionAndToken: deactivating a
// user revokes every session and token, and the audit carries the
// deactivation.
func TestScimUsersActiveFalseDeactivatesAndRevokesEverySessionAndToken(t *testing.T) {
	h, tenant, _ := scimUsersSecret(t)

	created := h.SCIM.CreateScimUser("", nil)
	id := scimString(created["id"])
	userID, _ := strconv.ParseInt(id, 10, 64)

	ensureScimCategories(t, h.Client, tenant)

	user := scimFindUser(t, h, tenant, userID)
	login := issueScimProfileToken(t, h.Client, tenant, user)
	personal := scimPersonalToken(t, h.Client, tenant, &user.User)

	if status := scimMeStatus(t, h.Client, tenant.APIHost, login); status != http.StatusOK {
		t.Fatalf("the me status before the deactivation = %d, want 200", status)
	}

	patch := h.SCIM.Scim(http.MethodPatch, "/Users/"+id, h.SCIM.PatchBody([]any{
		map[string]any{"op": "replace", "path": "active", "value": false},
	}), nil, nil)
	patch.AssertOK()

	if reloaded := scimFindUser(t, h, tenant, userID); reloaded != nil && reloaded.IsActive {
		t.Error("the user is still active, want it deactivated")
	}

	if status := scimMeStatus(t, h.Client, tenant.APIHost, login); status != http.StatusUnauthorized {
		t.Errorf("the login me status after the deactivation = %d, want 401", status)
	}
	if status := scimMeStatus(t, h.Client, tenant.APIHost, personal); status != http.StatusUnauthorized {
		t.Errorf("the personal token me status = %d, want 401", status)
	}

	if count := countScimLiveTokens(t, h.Client, tenant, userID); count != 0 {
		t.Errorf("the live tokens = %d, want 0", count)
	}

	actions := scimAuditActions(t, h.Client, tenant, "scim.user_created", "scim.user_deactivated", "scim.user_updated")
	if !slices.Equal(actions, []string{"scim.user_created", "scim.user_deactivated"}) {
		t.Errorf("the audit actions = %v, want [scim.user_created scim.user_deactivated]", actions)
	}
}

// TestScimUsersADeactivatedUserCannotSignInByPasswordOrAnyOtherMethod ports
// testADeactivatedUserCannotSignInByPasswordOrAnyOtherMethod: a deactivated
// user cannot sign in by password.
func TestScimUsersADeactivatedUserCannotSignInByPasswordOrAnyOtherMethod(t *testing.T) {
	h, tenant, _ := scimUsersSecret(t)

	created := h.SCIM.CreateScimUser("", nil)
	id := scimString(created["id"])
	userID, _ := strconv.ParseInt(id, 10, 64)

	scimSetPassword(t, h.Client, tenant, userID, "Secret-123")

	loginBody := map[string]any{"email": "ada@example.com", "password": "Secret-123"}
	before := h.Client.Do(apiRequest(http.MethodPost, "/api/auth/login", tenant.APIHost, "", loginBody))
	before.AssertOK()

	put := h.SCIM.Scim(http.MethodPut, "/Users/"+id, h.SCIM.UserBody("ada@example.com", map[string]any{"active": false}), nil, nil)
	put.AssertOK()

	after := h.Client.Do(apiRequest(http.MethodPost, "/api/auth/login", tenant.APIHost, "", loginBody))
	if after.Status == http.StatusOK {
		t.Error("the deactivated user can still sign in, want it refused")
	}
}

// TestScimUsersActiveTrueRestoresAccessWithoutOldTokens ports
// testActiveTrueRestoresAccessWithoutOldTokens: reactivating a user restores
// access, but the old tokens stay revoked; a fresh token works, and the
// reactivation is audited.
func TestScimUsersActiveTrueRestoresAccessWithoutOldTokens(t *testing.T) {
	h, tenant, _ := scimUsersSecret(t)

	created := h.SCIM.CreateScimUser("", nil)
	id := scimString(created["id"])
	userID, _ := strconv.ParseInt(id, 10, 64)

	ensureScimCategories(t, h.Client, tenant)

	user := scimFindUser(t, h, tenant, userID)
	old := issueScimProfileToken(t, h.Client, tenant, user)

	h.SCIM.Scim(http.MethodPatch, "/Users/"+id, h.SCIM.PatchBody([]any{
		map[string]any{"op": "replace", "path": "active", "value": "False"},
	}), nil, nil).AssertOK()

	restore := h.SCIM.Scim(http.MethodPatch, "/Users/"+id, h.SCIM.PatchBody([]any{
		map[string]any{"op": "replace", "path": "active", "value": "True"},
	}), nil, nil)
	restore.AssertOK()
	if active, _ := restore.JSON[map[string]any]()["active"].(bool); !active {
		t.Error("the active = false, want true")
	}

	if reloaded := scimFindUser(t, h, tenant, userID); reloaded == nil || !reloaded.IsActive {
		t.Error("the user is still inactive, want it active")
	}

	if status := scimMeStatus(t, h.Client, tenant.APIHost, old); status != http.StatusUnauthorized {
		t.Errorf("the old token me status = %d, want 401", status)
	}

	fresh := issueScimProfileToken(t, h.Client, tenant, scimFindUser(t, h, tenant, userID))
	if status := scimMeStatus(t, h.Client, tenant.APIHost, fresh); status != http.StatusOK {
		t.Errorf("the fresh token me status = %d, want 200", status)
	}

	if count := scimAuditCount(t, h.Client, tenant, "scim.user_reactivated"); count != 1 {
		t.Errorf("the scim.user_reactivated audit count = %d, want 1", count)
	}
}

// TestScimUsersDeleteDeactivatesUnlinksKeepsTheAccountAndAllowsReprovisioning
// ports testDeleteDeactivatesUnlinksKeepsTheAccountAndAllowsReprovisioning:
// the DELETE deactivates the user, unlinks the provider, keeps the account,
// tombstones the external id, and the client can provision the person again.
func TestScimUsersDeleteDeactivatesUnlinksKeepsTheAccountAndAllowsReprovisioning(t *testing.T) {
	h, tenant, _ := scimUsersSecret(t)

	created := h.SCIM.CreateScimUser("", nil)
	id := scimString(created["id"])
	userID, _ := strconv.ParseInt(id, 10, 64)

	ensureScimCategories(t, h.Client, tenant)

	user := scimFindUser(t, h, tenant, userID)
	login := issueScimProfileToken(t, h.Client, tenant, user)

	// The provider link (the PHP IdentityLink::create).
	provider := scimFirstProvider(t, h, tenant)
	if err := tenancy.Run(h.Client.Context(), tenant, func(ctx context.Context) error {
		return model.Create(ctx, &identity.IdentityLink{
			ProviderID: provider.ID,
			UserID:     userID,
			Subject:    "sub-1",
			LinkedVia:  identity.LinkedViaJIT,
		})
	}); err != nil {
		t.Fatalf("creating the identity link: %v", err)
	}

	del := h.SCIM.Scim(http.MethodDelete, "/Users/"+id, nil, nil, nil)
	del.AssertStatus(http.StatusNoContent)

	reloaded := scimFindUser(t, h, tenant, userID)
	if reloaded == nil {
		t.Fatal("the user is gone, want it kept (deactivate)")
	}
	if reloaded.DeletedAt != nil {
		t.Error("the user is soft-deleted, want it kept (deactivate)")
	}
	if reloaded.IsActive {
		t.Error("the user is still active, want it deactivated")
	}
	if reloaded.Email == nil || *reloaded.Email != "ada@example.com" {
		t.Errorf("the user's email = %v, want ada@example.com", reloaded.Email)
	}

	if status := scimMeStatus(t, h.Client, tenant.APIHost, login); status != http.StatusUnauthorized {
		t.Errorf("the me status after the delete = %d, want 401", status)
	}

	var links int
	if err := tenancy.Run(h.Client.Context(), tenant, func(ctx context.Context) error {
		var err error
		links, err = model.Query[identity.IdentityLink]().WhereEq("user_id", userID).Count(ctx)

		return err
	}); err != nil {
		t.Fatalf("counting the links: %v", err)
	}
	if links != 0 {
		t.Errorf("the links = %d, want 0", links)
	}

	ext := scimExternalRow(t, h.Client, tenant, userID)
	if ext.DeletedAt == nil {
		t.Error("the external id is not a tombstone, want deleted_at set")
	}

	h.SCIM.Scim(http.MethodGet, "/Users/"+id, nil, nil, nil).AssertStatus(http.StatusNotFound)
	h.SCIM.Scim(http.MethodDelete, "/Users/"+id, nil, nil, nil).AssertStatus(http.StatusNotFound)
	list := h.SCIM.Scim(http.MethodGet, "/Users", nil, nil, nil)
	list.AssertOK()
	if total := list.JSON[map[string]any]()["totalResults"]; total != float64(0) {
		t.Errorf("the totalResults = %v, want 0", total)
	}

	deleted := scimAuditRow(t, h.Client, tenant, "scim.user_deleted")
	if deleted.Data == nil {
		t.Error("the scim.user_deleted audit row carries no data")
	}

	// The client provisions the person again: the same account comes back.
	again := h.SCIM.Scim(http.MethodPost, "/Users", h.SCIM.UserBody("ada@example.com", nil), nil, nil)
	again.AssertStatus(http.StatusCreated)
	againDoc := again.JSON[map[string]any]()
	if scimString(againDoc["id"]) != id {
		t.Errorf("the re-provisioned id = %q, want %q", scimString(againDoc["id"]), id)
	}
	if active, _ := againDoc["active"].(bool); !active {
		t.Error("the re-provisioned user is not active")
	}

	if revived := scimFindUser(t, h, tenant, userID); revived == nil || !revived.IsActive {
		t.Error("the re-provisioned user row is not active")
	}
}

// TestScimUsersDeleteCanAnonymiseInsteadWhenConfigured ports
// testDeleteCanAnonymiseInsteadWhenConfigured: with the anonymise delete
// behaviour the account is soft-deleted, its personal data masked and the
// external id's identifiers cleared; the client can provision again.
func TestScimUsersDeleteCanAnonymiseInsteadWhenConfigured(t *testing.T) {
	h, tenant := scimUsersAnonymiseTenant(t)
	provider := h.SCIM.ScimProvider(t)
	h.SCIM.ScimToken(provider, "")

	created := h.SCIM.CreateScimUser("", nil)
	id := scimString(created["id"])
	userID, _ := strconv.ParseInt(id, 10, 64)

	del := h.SCIM.Scim(http.MethodDelete, "/Users/"+id, nil, nil, nil)
	del.AssertStatus(http.StatusNoContent)

	// The account is soft-deleted and its personal data masked.
	var trashed *auth.User
	if err := tenancy.Run(h.Client.Context(), tenant, func(ctx context.Context) error {
		found, err := identity.WithTrashedUsers(ctx).WhereEq("id", userID).First(ctx)
		if err != nil {
			return err
		}
		trashed = &found

		return nil
	}); err != nil {
		t.Fatalf("reloading the trashed user: %v", err)
	}
	if trashed == nil || trashed.DeletedAt == nil {
		t.Error("the user is not soft-deleted, want it anonymised")
	}

	// The plain query excludes the soft-deleted row.
	if live := scimFindUser(t, h, tenant, userID); live != nil {
		t.Error("the soft-deleted user is visible without the trashed scope")
	}

	if trashed != nil && trashed.Email != nil && *trashed.Email == "ada@example.com" {
		t.Errorf("the user's email = %v, want it masked", trashed.Email)
	}

	// The external id lost its identifiers.
	ext := scimExternalRow(t, h.Client, tenant, userID)
	if ext.UserNameKey != nil {
		t.Error("the external id still carries its user name key")
	}

	// The client provisions the person again: a fresh account answers 201.
	again := h.SCIM.Scim(http.MethodPost, "/Users", h.SCIM.UserBody("ada@example.com", nil), nil, nil)
	again.AssertStatus(http.StatusCreated)
}

// TestScimUsersAdministratorsCannotBeChangedThroughScim ports
// testAdministratorsCannotBeChangedThroughScim: an administrator cannot be
// changed, deactivated or deleted through SCIM.
func TestScimUsersAdministratorsCannotBeChangedThroughScim(t *testing.T) {
	h, tenant, _ := scimUsersSecret(t)

	created := h.SCIM.CreateScimUser("", nil)
	id := scimString(created["id"])
	userID, _ := strconv.ParseInt(id, 10, 64)

	// The user becomes an administrator.
	user := scimFindUser(t, h, tenant, userID)
	if err := tenancy.Run(h.Client.Context(), tenant, func(ctx context.Context) error {
		return permissions.Assign(ctx, &user.User, string(core.UserRoleAdmin))
	}); err != nil {
		t.Fatalf("granting the admin role: %v", err)
	}

	h.SCIM.Scim(http.MethodPatch, "/Users/"+id, h.SCIM.PatchBody([]any{
		map[string]any{"op": "replace", "path": "active", "value": false},
	}), nil, nil).AssertStatus(http.StatusForbidden)
	h.SCIM.Scim(http.MethodPut, "/Users/"+id, h.SCIM.UserBody("ada@example.com", map[string]any{"active": false}), nil, nil).
		AssertStatus(http.StatusForbidden)
	h.SCIM.Scim(http.MethodDelete, "/Users/"+id, nil, nil, nil).AssertStatus(http.StatusForbidden)

	if reloaded := scimFindUser(t, h, tenant, userID); reloaded == nil || !reloaded.IsActive {
		t.Error("the administrator was changed through SCIM, want it protected")
	}
	ext := scimExternalRow(t, h.Client, tenant, userID)
	if ext.DeletedAt != nil {
		t.Error("the administrator's external id is a tombstone, want it kept")
	}
}

// TestScimUsersAnotherProviderCannotTakeAProvisionedUserName ports
// testAnotherProviderCannotTakeAProvisionedUserName: another provider cannot
// take a userName the first provider already provisioned.
func TestScimUsersAnotherProviderCannotTakeAProvisionedUserName(t *testing.T) {
	h, _, _ := scimUsersSecret(t)

	h.SCIM.CreateScimUser("", nil)
	other := h.ProviderWith(t, "other", func(p *identity.IdentityProvider) {
		p.Name = "Other"
	})
	otherToken := h.SCIM.ScimToken(other, "")

	res := h.SCIM.Scim(http.MethodPost, "/Users", h.SCIM.UserBody("ada@example.com", nil), nil, &otherToken)
	res.AssertStatus(http.StatusConflict)
}

// --- attributes in the academy ----------------------------------------------------------------------------

// TestScimUsersEnterpriseAttributesAreMirroredIntoDefinedModelFieldsOnly ports
// testEnterpriseAttributesAreMirroredIntoDefinedModelFieldsOnly: the
// enterprise attributes are mirrored into the model fields the academy
// defines, and only those; both come back through SCIM, and the PATCH updates
// the mirrored field. The model-fields package is not ported yet, so the
// mirroring is asserted through the contracts.ModelFields fake
// (provisioner_test.go) instead of the user's own attributes
// (port/packages/identity/deviations.md).
func TestScimUsersEnterpriseAttributesAreMirroredIntoDefinedModelFieldsOnly(t *testing.T) {
	fields := &scimModelFields{
		fieldTypes: map[string]contracts.FieldMeta{
			"department": {Name: "department", Type: "varchar"},
		},
	}
	h, _ := scimUsersTenant(t, fields)
	provider := h.SCIM.ScimProvider(t)
	h.SCIM.ScimToken(provider, "")

	created := h.SCIM.CreateScimUser("ada@example.com", map[string]any{
		identity.ScimEnterpriseUserSchema: map[string]any{
			"department": "ICU",
			"division":   "North",
		},
	})
	id := scimString(created["id"])
	userID, _ := strconv.ParseInt(id, 10, 64)

	// The department is mirrored into the defined model field; the division is
	// not (the academy does not define it).
	if got := fields.set[userID]; got["department"] != "ICU" {
		t.Errorf("the mirrored department = %q, want ICU", got["department"])
	}
	if _, ok := fields.set[userID]["division"]; ok {
		t.Error("the division was mirrored, want it left alone")
	}

	// Both come back through SCIM: the field the academy has and the one it
	// has not.
	enterprise, _ := created[identity.ScimEnterpriseUserSchema].(map[string]any)
	if scimString(enterprise["department"]) != "ICU" || scimString(enterprise["division"]) != "North" {
		t.Errorf("the created enterprise = %v, want department ICU and division North", enterprise)
	}

	// The PATCH updates the mirrored field.
	patch := h.SCIM.Scim(http.MethodPatch, "/Users/"+id, h.SCIM.PatchBody([]any{
		map[string]any{"op": "replace", "path": identity.ScimEnterpriseUserSchema + ":department", "value": "ER"},
	}), nil, nil)
	patch.AssertOK()

	if got := fields.set[userID]; got["department"] != "ER" {
		t.Errorf("the mirrored department after the PATCH = %q, want ER", got["department"])
	}
}

// TestScimUsersAManagerIsAUserOfTheSameProvider ports
// testAManagerIsAUserOfTheSameProvider: the manager must be a user of the same
// provider; the manager is echoed with its $ref; a self or an outsider manager
// is refused; removing the manager clears the enterprise extension.
func TestScimUsersAManagerIsAUserOfTheSameProvider(t *testing.T) {
	h, _, _ := scimUsersSecret(t)

	boss := h.SCIM.CreateScimUser("boss@example.com", nil)
	bossID := scimString(boss["id"])

	ada := h.SCIM.CreateScimUser("ada@example.com", map[string]any{
		identity.ScimEnterpriseUserSchema: map[string]any{
			"manager": map[string]any{"value": bossID},
		},
	})
	adaID := scimString(ada["id"])

	adaEnterprise, _ := ada[identity.ScimEnterpriseUserSchema].(map[string]any)
	manager, _ := adaEnterprise["manager"].(map[string]any)
	if scimString(manager["value"]) != bossID {
		t.Errorf("the manager value = %q, want %q", scimString(manager["value"]), bossID)
	}
	if want := scimUserLocation(h, bossID); scimString(manager["$ref"]) != want {
		t.Errorf("the manager $ref = %q, want %q", scimString(manager["$ref"]), want)
	}

	// A user cannot be their own manager.
	self := h.SCIM.Scim(http.MethodPatch, "/Users/"+adaID, h.SCIM.PatchBody([]any{
		map[string]any{"op": "replace", "path": identity.ScimEnterpriseUserSchema + ":manager", "value": map[string]any{"value": adaID}},
	}), nil, nil)
	self.AssertStatus(http.StatusBadRequest)
	self.AssertJSONPath("scimType", "invalidValue")

	// An outsider (a local student, not a user of this provider) is refused.
	outsider, _ := h.Student(t, "Outsider", "outsider@example.com")
	h.SCIM.Scim(http.MethodPatch, "/Users/"+adaID, h.SCIM.PatchBody([]any{
		map[string]any{"op": "replace", "path": identity.ScimEnterpriseUserSchema + ":manager", "value": map[string]any{"value": strconv.FormatInt(outsider.ID, 10)}},
	}), nil, nil).AssertStatus(http.StatusBadRequest)

	// Removing the manager clears the enterprise extension.
	cleared := h.SCIM.Scim(http.MethodPatch, "/Users/"+adaID, h.SCIM.PatchBody([]any{
		map[string]any{"op": "remove", "path": identity.ScimEnterpriseUserSchema + ":manager"},
	}), nil, nil)
	cleared.AssertOK()
	if _, ok := cleared.JSON[map[string]any]()[identity.ScimEnterpriseUserSchema]; ok {
		t.Error("the user still carries the enterprise extension, want it cleared")
	}
}

// --- sign-in after provisioning ---------------------------------------------------------------------------

// TestScimUsersAProvisionedUserSignsInThroughTheProviderWithoutTrustEmail
// ports testAProvisionedUserSignsInThroughTheProviderWithoutTrustEmail: a user
// provisioned through SCIM can sign in through the provider even when the
// provider does not vouch for the e-mail; the sign-in links the account and
// creates nobody new.
func TestScimUsersAProvisionedUserSignsInThroughTheProviderWithoutTrustEmail(t *testing.T) {
	h, tenant, _ := scimUsersSecret(t)

	h.SCIM.CreateScimUser("ada@example.com", nil)
	h.OIDC.NewVerifier()

	host := tenant.APIHost
	result := h.OIDC.SignIn(map[string]any{
		"email":          "ada@example.com",
		"email_verified": false,
		"sub":            "idp-sub-1",
	}, identitytest.SignInOptions{
		StartHost: &host,
		Host:      &host,
	})

	returned := h.OIDC.Returned(result.Response)
	if returned["code"] == "" {
		t.Error("the returned query carries no code")
	}

	if count := countIdentityLinks(t, h.Client, tenant); count != 1 {
		t.Errorf("the identity links = %d, want 1", count)
	}

	var userCount int
	if err := tenancy.Run(h.Client.Context(), tenant, func(ctx context.Context) error {
		var err error
		userCount, err = model.Query[models.User]().WhereEq("email", "ada@example.com").Count(ctx)

		return err
	}); err != nil {
		t.Fatalf("counting the users: %v", err)
	}
	if userCount != 1 {
		t.Errorf("the ada@example.com users = %d, want 1", userCount)
	}
}

// TestScimUsersADeprovisionedUserCannotSignInThroughTheProvider ports
// testADeprovisionedUserCannotSignInThroughTheProvider: a user the provider
// deleted cannot sign in through the provider; the sign-in carries no code and
// creates no link.
func TestScimUsersADeprovisionedUserCannotSignInThroughTheProvider(t *testing.T) {
	h, tenant, _ := scimUsersSecret(t)

	created := h.SCIM.CreateScimUser("ada@example.com", nil)
	id := scimString(created["id"])

	h.SCIM.Scim(http.MethodDelete, "/Users/"+id, nil, nil, nil).AssertStatus(http.StatusNoContent)
	h.OIDC.NewVerifier()

	host := tenant.APIHost
	result := h.OIDC.SignIn(map[string]any{
		"email": "ada@example.com",
		"sub":   "idp-sub-1",
	}, identitytest.SignInOptions{
		StartHost: &host,
		Host:      &host,
	})

	params := h.OIDC.Returned(result.Response)
	if _, ok := params["code"]; ok {
		t.Error("the returned query carries a code, want it refused")
	}

	if count := countIdentityLinks(t, h.Client, tenant); count != 0 {
		t.Errorf("the identity links = %d, want 0", count)
	}
}