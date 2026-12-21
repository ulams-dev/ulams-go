package tags_test

import (
	"context"
	"net/http"
	"slices"
	"strconv"
	"testing"

	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/permissions"
	"app/tags"
	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
)

// The seeder tests port the two PHPUnit tests that depend on the permission
// seeder's role grants (TagsApiTest::testAdminRoutesRequirePermissions and
// TagsApiTest::testTutorCanListTagsInAdmin) and prove the seeder itself:
// the roles, the permissions and the grants it writes, and that running it
// twice changes nothing.

// setupTenantKeys prepares tenant for an HTTP test the way setupTenant does,
// without granting any permission: it stores a fresh Passport key pair,
// creates the personal access client passport.Issue issues tokens for and
// drops the registry's cached entry so requests resolve the tenant with its
// new keys. The tests that need a user holding a role build on it.
func setupTenantKeys(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant) tenancy.Tenant {
	t.Helper()

	setPassportKeys(t, client, &tenant)
	tenancy.RegistryFrom(client.Context()).Forget(tenant.APIHost)
	createPersonalAccessClient(t, client, tenant)

	return tenant
}

// roleToken creates a user of tenant holding the named role and returns it
// with a bearer token issued for it. The role is created when it does not
// exist, the way the PHP tests' assignRole does.
func roleToken(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, role, name, email string) string {
	t.Helper()

	user := createUser(t, client, tenant, name, email)

	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		return permissions.Assign(ctx, &user, role)
	}); err != nil {
		t.Fatalf("assigning the %s role: %v", role, err)
	}

	return issueToken(t, client, tenant, &user)
}

// TestAdminRoutesRequirePermissions ports
// TagsApiTest::testAdminRoutesRequirePermissions: a student user — the
// student role holds none of the tags permissions — answers 403 on all four
// admin routes, and the database keeps the pre-existing tag.
func TestAdminRoutesRequirePermissions(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	tenantA := setupTenantKeys(t, client, a)
	tag := createTag(t, client, tenantA, "existing", "test", 1)

	token := roleToken(t, client, tenantA, "student", "Student", "student@a.test")

	unique := client.Do(apiRequest(http.MethodGet, "/api/admin/tags/unique", tenancytest.HostA, token, nil))
	unique.AssertForbidden()
	unique.AssertExactJSON(map[string]string{"error": "This action is unauthorized."})

	show := client.Do(apiRequest(http.MethodGet, "/api/admin/tags/"+strconv.FormatInt(tag.ID, 10), tenancytest.HostA, token, nil))
	show.AssertForbidden()

	create := client.Do(apiRequest(http.MethodPost, "/api/admin/tags", tenancytest.HostA, token, map[string]any{
		"model_type": "test",
		"model_id":   1,
		"tags":       []map[string]any{{"title": "student"}},
	}))
	create.AssertForbidden()

	destroy := client.Do(apiRequest(http.MethodDelete, "/api/admin/tags", tenancytest.HostA, token, map[string]any{
		"tags": []int64{tag.ID},
	}))
	destroy.AssertForbidden()

	// The database keeps the pre-existing tag.
	var kept int
	if err := tenancy.Run(client.Context(), tenantA, func(ctx context.Context) error {
		var err error
		kept, err = model.Query[tags.Tag]().WhereEq("id", tag.ID).Count(ctx)

		return err
	}); err != nil {
		t.Fatalf("counting the tags: %v", err)
	}
	if kept != 1 {
		t.Errorf("the database holds %d rows for the pre-existing tag, want 1", kept)
	}
}

// TestTutorCanListTagsInAdmin ports TagsApiTest::testTutorCanListTagsInAdmin:
// a user holding the tutor role answers 200 on the admin unique endpoint —
// the tags_list permission reaches the user through the role, the way the
// permissions package resolves role_has_permissions.
func TestTutorCanListTagsInAdmin(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	tenantA := setupTenantKeys(t, client, a)

	// The permission seeder creates the tutor role and grants it the four
	// tags permissions.
	if err := tenancy.Run(client.Context(), tenantA, func(ctx context.Context) error {
		return tags.SeedPermissions(ctx)
	}); err != nil {
		t.Fatalf("running the tags:permissions seeder: %v", err)
	}

	token := roleToken(t, client, tenantA, "tutor", "Tutor", "tutor@a.test")

	unique := client.Do(apiRequest(http.MethodGet, "/api/admin/tags/unique", tenancytest.HostA, token, nil))
	unique.AssertOK()
	unique.AssertJSONPath("success", true)
	unique.AssertJSONPath("message", "Tags unique fetched successfully")
}

// TestTagsPermissionSeederCreatesTheRolesPermissionsAndGrants runs the
// tags:permissions seeder and asserts what it writes: the two role rows, the
// four permission rows and the eight role_has_permissions rows, all on the
// api guard. Running it twice changes nothing, the way findOrCreate does.
func TestTagsPermissionSeederCreatesTheRolesPermissionsAndGrants(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	runSeeder := func() {
		t.Helper()

		if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
			return tags.SeedPermissions(ctx)
		}); err != nil {
			t.Fatalf("running the tags:permissions seeder: %v", err)
		}
	}

	assertSeeded := func() {
		t.Helper()

		var permNames, roleNames []string
		var grants int
		if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
			var err error
			permNames, err = model.Query[permissions.Permission]().
				WhereEq("guard_name", permissions.Guard).
				Pluck[string](ctx, "name")
			if err != nil {
				return err
			}

			roleNames, err = model.Query[permissions.Role]().
				WhereEq("guard_name", permissions.Guard).
				Pluck[string](ctx, "name")
			if err != nil {
				return err
			}

			grants, err = model.Query[permissions.RoleHasPermission]().Count(ctx)

			return err
		}); err != nil {
			t.Fatalf("reading the seeded rows: %v", err)
		}

		slices.Sort(permNames)
		if want := []string{"tags_create", "tags_delete", "tags_list", "tags_update"}; !slices.Equal(permNames, want) {
			t.Errorf("the permissions on the api guard = %v, want %v", permNames, want)
		}

		slices.Sort(roleNames)
		if want := []string{"admin", "tutor"}; !slices.Equal(roleNames, want) {
			t.Errorf("the roles on the api guard = %v, want %v", roleNames, want)
		}

		if grants != 8 {
			t.Errorf("role_has_permissions holds %d rows, want 8", grants)
		}
	}

	runSeeder()
	assertSeeded()

	// Running the seeder twice changes nothing.
	runSeeder()
	assertSeeded()
}