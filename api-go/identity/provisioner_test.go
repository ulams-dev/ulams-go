package identity_test

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/auth"
	"app/contracts"
	"app/core"
	"app/identity"
	"app/permissions"
	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
)

// This file ports the SCIM provisioner unit behaviour of the PHP identity
// package (api/packages/identity/tests/): the UserProvisioner's create /
// adopt / revive and its delete behaviour (deactivate versus anonymise), the
// AssertManageable refusal of administrators, the GroupRoleMapper's grant and
// revocation (an administrator is never mapped) and the ScimTokenService's
// issuance limits (at most two active tokens, the 365-day ceiling). The full
// feature tests (ScimUsersTest, ScimGroupsTest, ScimDiscoveryAndAuthTest) are
// ported in tasks 101427 and 101428.
//
// The enterprise-attribute mirroring goes through contracts.ModelFields; the
// model-fields package is not ported yet, so these tests carry a fake
// (scimModelFields below) until it is (port/packages/identity/deviations.md).

// --- the contracts.ModelFields fake ------------------------------------------

// scimModelFields is a contracts.ModelFields fake for the provisioner tests.
// It answers the field metadata it is built with and records the values
// SetValuesForUser writes, so a test can assert the enterprise-attribute
// mirroring the UserProvisioner performs through the interface.
type scimModelFields struct {
	fieldTypes map[string]contracts.FieldMeta
	set        map[int64]map[string]string
}

func (f *scimModelFields) FieldTypes(ctx context.Context, classType string) (map[string]contracts.FieldMeta, error) {
	return f.fieldTypes, nil
}

func (f *scimModelFields) ValuesForUser(ctx context.Context, userID int64) (map[string]string, error) {
	return nil, nil
}

func (f *scimModelFields) SetValuesForUser(ctx context.Context, userID int64, values map[string]string) error {
	if f.set == nil {
		f.set = map[int64]map[string]string{}
	}
	f.set[userID] = values

	return nil
}

// scimModelFieldsPackage registers the scimModelFields fake.
type scimModelFieldsPackage struct {
	fields *scimModelFields
}

func (p scimModelFieldsPackage) Register(app *laravel.Registrar) error {
	contracts.Provide[contracts.ModelFields](app, p.fields)

	return nil
}

// provisionerClient builds the test client the provisioner tests need: the
// scimModelFields fake carrying the given field metadata, plus any extra
// environment the test needs (the SCIM delete behaviour, a superadmin email).
func provisionerClient(t *testing.T, fields *scimModelFields, env map[string]string) *laraveltest.Client {
	t.Helper()

	with := []laraveltest.Option{
		laraveltest.OptionFunc(func(t testing.TB, options *laravel.Options) {
			options.Packages = append(options.Packages, scimModelFieldsPackage{fields: fields})
		}),
	}
	if len(env) > 0 {
		with = append(with, laraveltest.Env(env))
	}

	return tests.New(t, with...)
}

// emptyModelFields answers a fake with no defined fields, so the mirroring is
// a no-op for the tests that do not exercise it.
func emptyModelFields() *scimModelFields {
	return &scimModelFields{fieldTypes: map[string]contracts.FieldMeta{}}
}

// --- the UserProvisioner ------------------------------------------------------

// TestUserProvisionerCreateAdoptRevive ports the PHP UserProvisioner create
// behaviour: a fresh address creates an account, an address of a domain the
// provider vouches for adopts the existing account, and a tombstoned external
// id revives the earlier account. It also asserts the enterprise-attribute
// mirroring through contracts.ModelFields.
func TestUserProvisionerCreateAdoptRevive(t *testing.T) {
	fields := &scimModelFields{
		fieldTypes: map[string]contracts.FieldMeta{
			"employee_id": {Name: "employee_id", Type: "text"},
			"department":  {Name: "department", Type: "text"},
		},
	}
	client := provisionerClient(t, fields, nil)
	a, _ := tenancytest.TwoTenants(t, client)

	provider := createProvider(t, client, a, func(p *identity.IdentityProvider) {
		p.TrustEmail = true
		p.EmailDomains = &db.JSON[[]string]{V: []string{"a.test"}}
	})

	provisioner := identity.NewUserProvisioner()

	// The create branch: no account holds the address yet.
	employeeNumber := "E123"
	department := "Engineering"
	var created auth.User
	var createdExt identity.ExternalId
	var createdOutcome string
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		created, createdExt, createdOutcome, err = provisioner.Create(ctx, provider, identity.UserParse{
			UserName:   "alice",
			Given:      "Alice",
			Family:     "Smith",
			Email:      "alice@a.test",
			Enterprise: map[string]*string{"employeeNumber": &employeeNumber, "department": &department},
		})
		return err
	}); err != nil {
		t.Fatalf("creating the user: %v", err)
	}

	if createdOutcome != identity.ScimUserCreated {
		t.Errorf("create outcome = %q, want %q", createdOutcome, identity.ScimUserCreated)
	}
	if created.Email == nil || *created.Email != "alice@a.test" {
		t.Errorf("the created user's email = %v, want alice@a.test", created.Email)
	}
	if !created.IsActive {
		t.Error("the created user is not active, want it active")
	}
	if createdExt.ProviderID != provider.ID || createdExt.ResourceType != identity.ExternalIdUser || createdExt.LocalID != created.ID {
		t.Errorf("the created external id = %+v, want the provider's user row for the new account", createdExt)
	}
	if got := fields.set[created.ID]; got["employee_id"] != "E123" || got["department"] != "Engineering" {
		t.Errorf("the mirrored model fields = %v, want employee_id=E123 and department=Engineering", got)
	}

	// The adopt branch: the provider vouches for the address's domain.
	bobEmail := "bob@a.test"
	bob := createUser(t, client, a, auth.UserSaveDto{
		FirstName: "Bob",
		LastName:  "Jones",
		Email:     &bobEmail,
		IsActive:  true,
		Roles:     []string{string(core.UserRoleStudent)},
		Verified:  true,
	})

	var adopted auth.User
	var adoptedExt identity.ExternalId
	var adoptedOutcome string
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		adopted, adoptedExt, adoptedOutcome, err = provisioner.Create(ctx, provider, identity.UserParse{
			UserName: "bob",
			Given:    "Bob",
			Family:   "Jones",
			Email:    "bob@a.test",
		})
		return err
	}); err != nil {
		t.Fatalf("adopting the account: %v", err)
	}

	if adoptedOutcome != identity.ScimUserAdopted {
		t.Errorf("adopt outcome = %q, want %q", adoptedOutcome, identity.ScimUserAdopted)
	}
	if adopted.ID != bob.ID {
		t.Errorf("the adopted user's id = %d, want the existing account's %d", adopted.ID, bob.ID)
	}
	if adoptedExt.LocalID != bob.ID || adoptedExt.ProviderID != provider.ID {
		t.Errorf("the adopted external id = %+v, want the provider's row for the existing account", adoptedExt)
	}

	// The revive branch: a tombstone of this provider revives the account.
	var carol auth.User
	var carolExt identity.ExternalId
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		carol, carolExt, _, err = provisioner.Create(ctx, provider, identity.UserParse{
			UserName: "carol",
			Given:    "Carol",
			Family:   "Dee",
			Email:    "carol@a.test",
		})
		return err
	}); err != nil {
		t.Fatalf("creating carol: %v", err)
	}
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		return provisioner.Delete(ctx, provider, &carol, &carolExt)
	}); err != nil {
		t.Fatalf("deleting carol: %v", err)
	}

	var revived auth.User
	var revivedExt identity.ExternalId
	var revivedOutcome string
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		revived, revivedExt, revivedOutcome, err = provisioner.Create(ctx, provider, identity.UserParse{
			UserName: "carol",
			Given:    "Carol",
			Family:   "Dee",
			Email:    "carol@a.test",
		})
		return err
	}); err != nil {
		t.Fatalf("reviving carol: %v", err)
	}

	if revivedOutcome != identity.ScimUserRevived {
		t.Errorf("revive outcome = %q, want %q", revivedOutcome, identity.ScimUserRevived)
	}
	if !revived.IsActive {
		t.Error("the revived user is not active, want it active again")
	}
	if revivedExt.DeletedAt != nil {
		t.Error("the revived external id is still a tombstone, want deleted_at cleared")
	}
}

// TestUserProvisionerDeleteDeactivates ports the PHP UserProvisioner delete
// with the default delete_behaviour: the account is kept (not soft-deleted),
// deactivated and unlinked, and its external id becomes a tombstone.
func TestUserProvisionerDeleteDeactivates(t *testing.T) {
	client := provisionerClient(t, emptyModelFields(), nil)
	a, _ := tenancytest.TwoTenants(t, client)

	provider := createProvider(t, client, a, nil)
	provisioner := identity.NewUserProvisioner()

	var user auth.User
	var ext identity.ExternalId
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		user, ext, _, err = provisioner.Create(ctx, provider, identity.UserParse{
			UserName: "dave",
			Given:    "Dave",
			Family:   "Brown",
			Email:    "dave@a.test",
		})
		return err
	}); err != nil {
		t.Fatalf("creating the user: %v", err)
	}

	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		return provisioner.Delete(ctx, provider, &user, &ext)
	}); err != nil {
		t.Fatalf("deleting the user: %v", err)
	}

	var reloaded *auth.User
	var reloadedExt identity.ExternalId
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		reloaded, err = identity.FindUser(ctx, user.ID)
		if err != nil {
			return err
		}
		reloadedExt, err = model.Query[identity.ExternalId]().WhereEq("id", ext.ID).First(ctx)
		return err
	}); err != nil {
		t.Fatalf("reloading the user: %v", err)
	}

	if reloaded == nil {
		t.Fatal("the user is gone, want it kept (deactivate)")
	}
	if reloaded.DeletedAt != nil {
		t.Error("the user is soft-deleted, want it kept (deactivate)")
	}
	if reloaded.IsActive {
		t.Error("the user is still active, want it deactivated")
	}
	if reloadedExt.DeletedAt == nil {
		t.Error("the external id is not a tombstone, want deleted_at set")
	}
}

// TestUserProvisionerDeleteAnonymises ports the PHP UserProvisioner delete
// with delete_behaviour = anonymise: the account is soft-deleted (the
// MaskUserData listener masks the personal data) and the external id's
// identifiers are cleared.
func TestUserProvisionerDeleteAnonymises(t *testing.T) {
	client := provisionerClient(t, emptyModelFields(), map[string]string{
		"IDENTITY_SCIM_DELETE": "anonymise",
	})
	a, _ := tenancytest.TwoTenants(t, client)

	provider := createProvider(t, client, a, nil)
	provisioner := identity.NewUserProvisioner()

	var user auth.User
	var ext identity.ExternalId
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		user, ext, _, err = provisioner.Create(ctx, provider, identity.UserParse{
			UserName: "erin",
			Given:    "Erin",
			Family:   "Green",
			Email:    "erin@a.test",
		})
		return err
	}); err != nil {
		t.Fatalf("creating the user: %v", err)
	}

	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		return provisioner.Delete(ctx, provider, &user, &ext)
	}); err != nil {
		t.Fatalf("deleting the user: %v", err)
	}

	var reloaded auth.User
	var reloadedExt identity.ExternalId
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		// The account is soft-deleted, so the query must include the trashed
		// rows: FindUser excludes them.
		reloaded, err = identity.WithTrashedUsers(ctx).WhereEq("id", user.ID).First(ctx)
		if err != nil {
			return err
		}
		reloadedExt, err = model.Query[identity.ExternalId]().WhereEq("id", ext.ID).First(ctx)
		return err
	}); err != nil {
		t.Fatalf("reloading the user: %v", err)
	}

	if reloaded.DeletedAt == nil {
		t.Error("the user is not soft-deleted, want it anonymised")
	}
	if reloadedExt.DeletedAt == nil {
		t.Error("the external id is not a tombstone, want deleted_at set")
	}
	if reloadedExt.ExternalID != nil || reloadedExt.UserName != nil || reloadedExt.UserNameKey != nil || reloadedExt.Meta != nil {
		t.Error("the external id still carries its identifiers, want them cleared")
	}
}

// TestUserProvisionerAssertManageable ports the PHP UserProvisioner
// assertManageable: an administrator and a superadmin's address are refused,
// an ordinary account is manageable.
func TestUserProvisionerAssertManageable(t *testing.T) {
	// The superadmin variable is the auth package's static config, which
	// loadStaticConfig reads into the package globals at registration. The
	// tenancytest.TwoTenants throwaway registration re-registers the package
	// from the process environment, so the test sets the variable with
	// t.Setenv (the process environment) rather than through the client's
	// laraveltest.Env, and both registrations load the same value.
	t.Setenv("AUTH_SUPERADMIN_EMAIL", "root@a.test")
	client := provisionerClient(t, emptyModelFields(), nil)
	a, _ := tenancytest.TwoTenants(t, client)

	adminEmail := "admin@a.test"
	admin := createUser(t, client, a, auth.UserSaveDto{
		FirstName: "Ad", LastName: "Min", Email: &adminEmail, IsActive: true,
		Roles: []string{string(core.UserRoleAdmin)}, Verified: true,
	})

	regularEmail := "reg@a.test"
	regular := createUser(t, client, a, auth.UserSaveDto{
		FirstName: "Reg", LastName: "Ular", Email: &regularEmail, IsActive: true,
		Roles: []string{string(core.UserRoleStudent)}, Verified: true,
	})

	rootEmail := "root@a.test"
	root := createUser(t, client, a, auth.UserSaveDto{
		FirstName: "Root", LastName: "User", Email: &rootEmail, IsActive: true,
		Roles: []string{string(core.UserRoleStudent)}, Verified: true,
	})

	provisioner := identity.NewUserProvisioner()

	assertForbidden := func(name string, user *auth.User) {
		t.Helper()

		var err error
		if runErr := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
			err = provisioner.AssertManageable(ctx, user)
			return nil
		}); runErr != nil {
			t.Fatalf("asserting %s: %v", name, runErr)
		}

		var scimErr *identity.ScimError
		if !errors.As(err, &scimErr) {
			t.Errorf("AssertManageable(%s) = %v (%T), want a *identity.ScimError", name, err, err)
			return
		}
		if scimErr.Status != http.StatusForbidden {
			t.Errorf("AssertManageable(%s) status = %d, want %d", name, scimErr.Status, http.StatusForbidden)
		}
	}

	assertForbidden("administrator", &admin)
	assertForbidden("superadmin", &root)

	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		return provisioner.AssertManageable(ctx, &regular)
	}); err != nil {
		t.Errorf("AssertManageable(regular) = %v, want nil", err)
	}
}

// --- the GroupRoleMapper ------------------------------------------------------

// TestGroupRoleMapperSyncGrantsAndRevokes ports the PHP GroupRoleMapper sync:
// a member of a provider-managed group whose display name maps to a role
// holds that role for as long as they are a member, and loses it when they
// leave.
func TestGroupRoleMapperSyncGrantsAndRevokes(t *testing.T) {
	client := provisionerClient(t, emptyModelFields(), nil)
	a, _ := tenancytest.TwoTenants(t, client)

	provider := createProvider(t, client, a, func(p *identity.IdentityProvider) {
		p.ScimGroupRoles = &db.JSON[map[string]string]{V: map[string]string{"instructors": "tutor"}}
	})

	userProvisioner := identity.NewUserProvisioner()
	groupProvisioner := identity.NewGroupProvisioner()

	var user auth.User
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		user, _, _, err = userProvisioner.Create(ctx, provider, identity.UserParse{
			UserName: "student1", Given: "Stu", Family: "Dent", Email: "student1@a.test",
		})
		return err
	}); err != nil {
		t.Fatalf("creating the user: %v", err)
	}

	// The provider-managed group whose display name maps to tutor; the member
	// is added, so the mapping grants the role.
	var group auth.Group
	var groupExt identity.ExternalId
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		group, groupExt, err = groupProvisioner.Create(ctx, provider, identity.GroupParse{
			DisplayName: "instructors",
			Members:     []string{strconv.FormatInt(user.ID, 10)},
		})
		return err
	}); err != nil {
		t.Fatalf("creating the group: %v", err)
	}

	hasTutor := false
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		hasTutor, err = permissions.HasRole(ctx, &user.User, string(core.UserRoleTutor))
		return err
	}); err != nil {
		t.Fatalf("checking the role: %v", err)
	}
	if !hasTutor {
		t.Error("the group member does not hold the mapped tutor role, want it granted")
	}

	// The member leaves: the mapped role is revoked.
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		_, err := groupProvisioner.Update(ctx, provider, &group, &groupExt, identity.GroupParse{
			DisplayName: "instructors",
			Members:     []string{},
		})
		return err
	}); err != nil {
		t.Fatalf("updating the group: %v", err)
	}

	hasTutor = true
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		hasTutor, err = permissions.HasRole(ctx, &user.User, string(core.UserRoleTutor))
		return err
	}); err != nil {
		t.Fatalf("checking the role: %v", err)
	}
	if hasTutor {
		t.Error("the group member still holds the tutor role, want it revoked")
	}
}

// TestGroupRoleMapperNeverMapsAdmins ports the PHP GroupRoleMapper's guard:
// an administrator is never mapped, so a member of a mapped group keeps only
// the admin role.
func TestGroupRoleMapperNeverMapsAdmins(t *testing.T) {
	client := provisionerClient(t, emptyModelFields(), nil)
	a, _ := tenancytest.TwoTenants(t, client)

	provider := createProvider(t, client, a, func(p *identity.IdentityProvider) {
		p.ScimGroupRoles = &db.JSON[map[string]string]{V: map[string]string{"instructors": "tutor"}}
	})

	adminEmail := "admin@a.test"
	admin := createUser(t, client, a, auth.UserSaveDto{
		FirstName: "Ad", LastName: "Min", Email: &adminEmail, IsActive: true,
		Roles: []string{string(core.UserRoleAdmin)}, Verified: true,
	})

	// Flag the administrator as provisioned by the provider so the group
	// provisioner sees it as a member.
	userName := "admin"
	userNameKey := "admin"
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		ext := identity.ExternalId{
			ProviderID:   provider.ID,
			ResourceType: identity.ExternalIdUser,
			LocalID:      admin.ID,
			UserName:     &userName,
			UserNameKey:  &userNameKey,
			Source:       "scim",
		}
		return model.Create(ctx, &ext)
	}); err != nil {
		t.Fatalf("creating the external id: %v", err)
	}

	groupProvisioner := identity.NewGroupProvisioner()
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		_, _, err := groupProvisioner.Create(ctx, provider, identity.GroupParse{
			DisplayName: "instructors",
			Members:     []string{strconv.FormatInt(admin.ID, 10)},
		})
		return err
	}); err != nil {
		t.Fatalf("creating the group: %v", err)
	}

	hasTutor := false
	hasAdmin := false
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		hasTutor, err = permissions.HasRole(ctx, &admin.User, string(core.UserRoleTutor))
		if err != nil {
			return err
		}
		hasAdmin, err = permissions.HasRole(ctx, &admin.User, string(core.UserRoleAdmin))
		return err
	}); err != nil {
		t.Fatalf("checking the roles: %v", err)
	}

	if hasTutor {
		t.Error("the administrator was mapped to tutor, want it never mapped")
	}
	if !hasAdmin {
		t.Error("the administrator lost the admin role, want it kept")
	}
}

// --- the ScimTokenService -----------------------------------------------------

// TestScimTokenServiceIssue ports the PHP ScimTokenService issue: at most two
// tokens are active at a time (a third is refused with 422), a revocation
// makes room for the rotation, and a token lives at most 365 days.
func TestScimTokenServiceIssue(t *testing.T) {
	client := provisionerClient(t, emptyModelFields(), nil)
	a, _ := tenancytest.TwoTenants(t, client)
	setPassportKeys(t, client, &a)
	createPersonalAccessClient(t, client, a)

	provider := createProvider(t, client, a, nil)
	tokens := identity.NewScimTokenService()

	// The first two tokens issue; the service user is created on first use.
	var first auth.IssuedToken
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		first, err = tokens.Issue(ctx, "a.test", provider, "first", 30)
		return err
	}); err != nil {
		t.Fatalf("issuing the first token: %v", err)
	}
	if first.Secret == "" {
		t.Error("the first token has no secret")
	}
	if first.Meta.Kind != auth.ApiTokenKindScim {
		t.Errorf("the first token's kind = %q, want %q", first.Meta.Kind, auth.ApiTokenKindScim)
	}

	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		_, err := tokens.Issue(ctx, "a.test", provider, "second", 30)
		return err
	}); err != nil {
		t.Fatalf("issuing the second token: %v", err)
	}

	// The third is refused: at most two are active.
	var thirdErr error
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		_, err := tokens.Issue(ctx, "a.test", provider, "third", 30)
		thirdErr = err
		return nil
	}); err != nil {
		t.Fatalf("issuing the third token: %v", err)
	}
	var serviceErr *auth.ServiceError
	if !errors.As(thirdErr, &serviceErr) || serviceErr.Status != http.StatusUnprocessableEntity {
		t.Fatalf("the third issue = %v (%T), want a 422 *auth.ServiceError", thirdErr, thirdErr)
	}

	// Revoke the first, then issue again: the rotation works.
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		meta, err := tokens.Find(ctx, provider, first.Meta.TokenID)
		if err != nil {
			return err
		}
		if meta == nil {
			t.Error("Find did not locate the first token")
			return nil
		}
		return tokens.Revoke(ctx, provider, meta)
	}); err != nil {
		t.Fatalf("revoking the first token: %v", err)
	}

	var rotated auth.IssuedToken
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		rotated, err = tokens.Issue(ctx, "a.test", provider, "third", 30)
		return err
	}); err != nil {
		t.Fatalf("issuing after the rotation: %v", err)
	}
	if rotated.Secret == "" {
		t.Error("the rotated token has no secret")
	}

	// The 365-day ceiling: a fresh provider cannot issue a longer-lived token.
	fresh := createProvider(t, client, a, nil)
	var daysErr error
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		_, err := tokens.Issue(ctx, "a.test", fresh, "long", 366)
		daysErr = err
		return nil
	}); err != nil {
		t.Fatalf("issuing the long-lived token: %v", err)
	}
	var daysServiceErr *auth.ServiceError
	if !errors.As(daysErr, &daysServiceErr) || daysServiceErr.Status != http.StatusUnprocessableEntity {
		t.Errorf("the 366-day issue = %v (%T), want a 422 *auth.ServiceError", daysErr, daysErr)
	}
}