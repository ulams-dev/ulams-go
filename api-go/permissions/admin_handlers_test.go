package permissions_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"go.laravel.com/eventtest"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/core"
	"app/models"
	"app/permissions"
	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
)

// The tests below port the PHP permissions admin API's RolesListTest,
// RolesReadTest and RolesCreateTest
// (api/packages/permissions/tests/Api/): an admin holding the
// permission_role_list, permission_role_read and permission_role_create
// permissions lists, reads and creates roles over HTTP, the envelopes the
// PHP UlamsBaseController builds, the 401 the API guard answers guests, the
// 403 the PHP exception handler answers a denied check, the 422 a failed
// validation answers, the 404 a missing role answers, and the two-tenant
// isolation every new endpoint gets.

// ---------------------------------------------------------------------------
// Helpers shared by the admin handler test files.
// ---------------------------------------------------------------------------

// apiRequest builds a request to path on the given host, carrying token as a
// bearer token when it is not empty and body as a JSON request body when it
// is not nil. The test client has no host option, so the tests send requests
// this way and hand them to client.Do.
func apiRequest(method, path, host, token string, body any) *http.Request {
	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			panic(err)
		}

		reader = strings.NewReader(string(encoded))
	}

	request := httptest.NewRequest(method, path, reader)
	request.Host = host
	request.Header.Set("Accept", "application/json")
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}

	return request
}

// rolesTenant stores a fresh passport key pair on tenant and drops the
// registry's cached entry so requests resolve the tenant with its new keys;
// it returns the key pair the tenant's tokens are signed with.
func rolesTenant(t *testing.T, client *laraveltest.Client, tenant *tenancy.Tenant) testKey {
	t.Helper()

	key := generateKey(t)
	setPassportKey(t, client, tenant, key.publicPEM)
	tenancy.RegistryFrom(client.Context()).Forget(tenant.APIHost)

	return key
}

// giveRolesPermissions grants the user the five admin-role permissions the
// index, show, create, update and delete routes require, the way the PHP
// tests' authenticateAsAdmin does through the admin role.
func giveRolesPermissions(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, user *models.User) {
	t.Helper()

	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		return permissions.GivePermission(ctx, user,
			permissions.PermissionRoleList,
			permissions.PermissionRoleRead,
			permissions.PermissionRoleCreate,
			permissions.PermissionRoleUpdate,
			permissions.PermissionRoleDelete)
	}); err != nil {
		t.Fatalf("granting the admin-role permissions: %v", err)
	}
}

// roleEnvelope decodes the compat.OK body around a single role view.
type roleEnvelope struct {
	Success bool                 `json:"success"`
	Message string               `json:"message"`
	Data    permissions.RoleView `json:"data"`
}

// rolePermissionsEnvelope decodes the compat.OK body around a role's
// permission views.
type rolePermissionsEnvelope struct {
	Success bool                             `json:"success"`
	Message string                           `json:"message"`
	Data    []permissions.RolePermissionView `json:"data"`
}

// roleListEnvelope decodes the compat.Paginated body around the role list:
// the items under data, the envelope keys around them. The meta key is part
// of the answer; the tests that assert it do so through AssertJSONPath.
type roleListEnvelope struct {
	Success bool                 `json:"success"`
	Message string               `json:"message"`
	Data    []permissions.RoleView `json:"data"`
}

// sendErrorEnvelope decodes the compat.Error body the PHP sendError builds.
type sendErrorEnvelope struct {
	Success bool   `json:"success"`
	Message string `json:"message"`
}

// ---------------------------------------------------------------------------
// The admin's three routes.
// ---------------------------------------------------------------------------

// TestAdminCanListReadAndCreateRoles ports RolesListTest::testAdminCanList,
// RolesReadTest::testAdminCanReadExistingByName and
// RolesCreateTest::testAdminCanCreateRole: an authenticated user holding the
// permissions creates a role (the answer is 200 — the PHP RoleResource
// quirk — with the slugified name under data and the PermissionRoleChanged
// event dispatched), lists the roles under the PHP pagination envelope and
// reads a role's permissions with the assigned flags.
func TestAdminCanListReadAndCreateRoles(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	key := rolesTenant(t, client, &a)
	user, token := tenantUser(t, client, a, key, "Alice", "alice@a.test", "roles-alice")
	giveRolesPermissions(t, client, a, &user)

	dispatched := eventtest.New(client)

	// Create answers 200, never 201: the PHP RoleResource::__construct
	// never calls the parent constructor, so sendResponseForResource
	// always answers 200 and the PHPUnit test asserts 200. The name is
	// slugified, the PHP Str::slug.
	created := client.Do(apiRequest(http.MethodPost, "/api/admin/roles", tenancytest.HostA, token, map[string]any{
		"name": "lorem ipsum test",
	}))
	created.AssertOK()
	created.AssertJSONPath("success", true)
	created.AssertJSONPath("message", "role created successfully")
	created.AssertJSONPath("data.name", "lorem-ipsum-test")
	created.AssertJSONPath("data.guard_name", permissions.Guard)

	// The PermissionRoleChanged event carries the authenticated user and
	// the created role, the PHP Event::assertDispatched assertion.
	dispatched.AssertDispatched(func(e permissions.PermissionRoleChanged) bool {
		return e.User != nil && e.User.ID == user.ID && e.Role.Name == "lorem-ipsum-test"
	})

	roleID := created.JSON[roleEnvelope]().Data.ID

	// Seed two permissions and assign one to the created role, the way
	// the PHP RolesReadTest does.
	mustRunInTenant(t, client, a, func(ctx context.Context) error {
		in, err := seedPermission(ctx, "permission_in")
		if err != nil {
			return err
		}
		if _, err := seedPermission(ctx, "permission_out"); err != nil {
			return err
		}

		return model.Create(ctx, &permissions.RoleHasPermission{ID: in.ID, RoleID: roleID})
	})

	// Index lists the roles under the PHP pagination envelope: the items
	// under data, the paginator state under meta. The RoleView carries
	// exactly the RoleResource fields — no timestamps.
	list := client.Do(apiRequest(http.MethodGet, "/api/admin/roles", tenancytest.HostA, token, nil))
	list.AssertOK()
	list.AssertJSONPath("success", true)
	list.AssertJSONPath("message", "roles list retrieved successfully")
	list.AssertJSONPath("meta.total", 1)
	list.AssertJSONPath("data.0.id", roleID)
	list.AssertJSONPath("data.0.name", "lorem-ipsum-test")
	list.AssertJSONPath("data.0.guard_name", permissions.Guard)

	// The name filter narrows the list, the PHP RolesListTest's
	// testFilterAndSortList.
	filtered := client.Do(apiRequest(http.MethodGet, "/api/admin/roles?name=lorem", tenancytest.HostA, token, nil))
	filtered.AssertOK()
	filtered.AssertJSONPath("meta.total", 1)
	filtered.AssertJSONPath("data.0.name", "lorem-ipsum-test")

	// Show answers the role's permissions with the assigned flags: every
	// permission of the guard "api", assigned true for the one the role
	// holds and false for the rest.
	show := client.Do(apiRequest(http.MethodGet, "/api/admin/roles/lorem-ipsum-test", tenancytest.HostA, token, nil))
	show.AssertOK()
	show.AssertJSONPath("success", true)
	show.AssertJSONPath("message", "role permissions list retrieved successfully")

	decoded := show.JSON[rolePermissionsEnvelope]()

	// The answer carries every permission of the guard "api" — the three
	// admin-role permissions the setup granted are among them, the way
	// the PHP test database carries the seeded permissions the PHP test
	// does not assert against — so the test looks the two it cares about
	// up by name, the PHP findPermissionByName.
	byName := make(map[string]permissions.RolePermissionView, len(decoded.Data))
	for _, view := range decoded.Data {
		byName[view.Name] = view
	}

	in, ok := byName["permission_in"]
	if !ok {
		t.Fatalf("the role answers no permission_in: %v", decoded.Data)
	}
	if !in.Assigned {
		t.Error("permission_in is granted but answers assigned false")
	}

	out, ok := byName["permission_out"]
	if !ok {
		t.Fatalf("the role answers no permission_out: %v", decoded.Data)
	}
	if out.Assigned {
		t.Error("permission_out is not granted but answers assigned true")
	}
}

// TestRolesGuestsAreUnauthorized ports the five tests' guest cases
// (RolesListTest::testGuestCannotListRole,
// RolesReadTest::testGuestCannotReadRole,
// RolesCreateTest::testGuestCannotCreateRole,
// RolesUpdateTest::testGuestCannotUpdateRole and
// RolesDeleteTest::testGuestCannotDeleteExistingRole): a request without a
// bearer token gets the 401 the API guard answers.
func TestRolesGuestsAreUnauthorized(t *testing.T) {
	client := tests.New(t)
	tenancytest.TwoTenants(t, client)

	anonymous := client.Do(apiRequest(http.MethodGet, "/api/admin/roles", tenancytest.HostA, "", nil))
	anonymous.AssertUnauthorized()

	anonymousShow := client.Do(apiRequest(http.MethodGet, "/api/admin/roles/any-role", tenancytest.HostA, "", nil))
	anonymousShow.AssertUnauthorized()

	anonymousCreate := client.Do(apiRequest(http.MethodPost, "/api/admin/roles", tenancytest.HostA, "", map[string]any{
		"name": "no token role",
	}))
	anonymousCreate.AssertUnauthorized()

	anonymousDelete := client.Do(apiRequest(http.MethodDelete, "/api/admin/roles/any-role", tenancytest.HostA, "", nil))
	anonymousDelete.AssertUnauthorized()

	anonymousUpdate := client.Do(apiRequest(http.MethodPatch, "/api/admin/roles/any-role", tenancytest.HostA, "", map[string]any{
		"permissions": []string{"any"},
	}))
	anonymousUpdate.AssertUnauthorized()
}

// TestRolesUsersWithoutThePermissionGet403 ports
// RolesCreateTest::testTutorCantCreateRole and the same check on the other
// routes: a user who lacks the permission gets the 403 the PHP application
// answers a denied check with, on all five routes.
func TestRolesUsersWithoutThePermissionGet403(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	key := rolesTenant(t, client, &a)
	_, token := tenantUser(t, client, a, key, "Mallory", "mallory@a.test", "roles-mallory")

	denied := client.Do(apiRequest(http.MethodGet, "/api/admin/roles", tenancytest.HostA, token, nil))
	denied.AssertForbidden()
	denied.AssertExactJSON(map[string]string{"error": "This action is unauthorized."})

	deniedShow := client.Do(apiRequest(http.MethodGet, "/api/admin/roles/any-role", tenancytest.HostA, token, nil))
	deniedShow.AssertForbidden()
	deniedShow.AssertExactJSON(map[string]string{"error": "This action is unauthorized."})

	deniedCreate := client.Do(apiRequest(http.MethodPost, "/api/admin/roles", tenancytest.HostA, token, map[string]any{
		"name": "mallory role",
	}))
	deniedCreate.AssertForbidden()
	deniedCreate.AssertExactJSON(map[string]string{"error": "This action is unauthorized."})

	deniedDelete := client.Do(apiRequest(http.MethodDelete, "/api/admin/roles/any-role", tenancytest.HostA, token, nil))
	deniedDelete.AssertForbidden()
	deniedDelete.AssertExactJSON(map[string]string{"error": "This action is unauthorized."})

	deniedUpdate := client.Do(apiRequest(http.MethodPatch, "/api/admin/roles/any-role", tenancytest.HostA, token, map[string]any{
		"permissions": []string{"any"},
	}))
	deniedUpdate.AssertForbidden()
	deniedUpdate.AssertExactJSON(map[string]string{"error": "This action is unauthorized."})
}

// TestRoleCreateValidatesItsInput ports
// RolesCreateTest::testAdminCannotCreateRoleWithoutName: a create without
// the name answers the 422 the PHP exception handler renders, with the
// errors keyed by field.
func TestRoleCreateValidatesItsInput(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	key := rolesTenant(t, client, &a)
	user, token := tenantUser(t, client, a, key, "Alice", "alice@a.test", "roles-alice")
	giveRolesPermissions(t, client, a, &user)

	invalid := client.Do(apiRequest(http.MethodPost, "/api/admin/roles", tenancytest.HostA, token, map[string]any{}))
	invalid.AssertUnprocessable()
	invalid.AssertJSONPathWhere("errors.name", func(messages []string) bool {
		return len(messages) > 0
	})
}

// TestShowOfAMissingRoleAnswersTheSendError404 ports
// RolesReadTest::testAdminMissingRole: a show of a role that does not exist
// answers the sendError envelope with the 404 the PHP sendError's default
// status carries. The exact ModelNotFoundException text is not asserted by
// the PHP tests; the Go error text stands in for it.
func TestShowOfAMissingRoleAnswersTheSendError404(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	key := rolesTenant(t, client, &a)
	user, token := tenantUser(t, client, a, key, "Alice", "alice@a.test", "roles-alice")
	giveRolesPermissions(t, client, a, &user)

	missing := client.Do(apiRequest(http.MethodGet, "/api/admin/roles/lorem-ipsum-test-missing", tenancytest.HostA, token, nil))
	missing.AssertNotFound()

	decoded := missing.JSON[sendErrorEnvelope]()
	if decoded.Success {
		t.Error("the missing role's answer carries success true, want false")
	}
	if decoded.Message == "" {
		t.Error("the missing role's answer carries no message")
	}
}

// TestRolesAreInvisibleAcrossTenants is the isolation test every new
// endpoint gets: a role created on tenant a is invisible to tenant b — the
// list on b does not carry it and the show on b's host answers 404. The two
// tenants run on separate databases the tenancytest helper provisions; the
// handlers carry no tenancy code, the Identify middleware binds the
// database.
func TestRolesAreInvisibleAcrossTenants(t *testing.T) {
	client := tests.New(t)
	a, b := tenancytest.TwoTenants(t, client)

	keyA := rolesTenant(t, client, &a)
	userA, tokenA := tenantUser(t, client, a, keyA, "Alice", "alice@a.test", "roles-a")
	giveRolesPermissions(t, client, a, &userA)

	keyB := rolesTenant(t, client, &b)
	userB, tokenB := tenantUser(t, client, b, keyB, "Bob", "bob@b.test", "roles-b")
	giveRolesPermissions(t, client, b, &userB)

	created := client.Do(apiRequest(http.MethodPost, "/api/admin/roles", tenancytest.HostA, tokenA, map[string]any{
		"name": "tenant a only role",
	}))
	created.AssertOK()
	created.AssertJSONPath("data.name", "tenant-a-only-role")

	// The role is visible on tenant a...
	listA := client.Do(apiRequest(http.MethodGet, "/api/admin/roles", tenancytest.HostA, tokenA, nil))
	listA.AssertOK()
	listA.AssertJSONPath("meta.total", 1)
	listA.AssertJSONPath("data.0.name", "tenant-a-only-role")

	// ...and invisible on tenant b: the list does not carry it...
	listB := client.Do(apiRequest(http.MethodGet, "/api/admin/roles", tenancytest.HostB, tokenB, nil))
	listB.AssertOK()
	listB.AssertJSONPath("meta.total", 0)

	// ...and the show on b's host answers 404.
	missing := client.Do(apiRequest(http.MethodGet, "/api/admin/roles/tenant-a-only-role", tenancytest.HostB, tokenB, nil))
	missing.AssertNotFound()
}

// ---------------------------------------------------------------------------
// The delete and update routes (task 101504).
// ---------------------------------------------------------------------------

// TestAdminCanDeleteRole ports RolesDeleteTest::testAdminCanDeleteExistingRole
// and RolesDeleteTest::testAdminCannotDeleteMissingRole: an authenticated
// user holding the permission deletes an existing role — the answer is the
// boolean true under data in the compat.OK envelope, the role is gone from
// the database and the PermissionRoleRemoved event goes out — and a delete
// of a missing role answers the sendError 404 without the event.
func TestAdminCanDeleteRole(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	key := rolesTenant(t, client, &a)
	user, token := tenantUser(t, client, a, key, "Alice", "alice@a.test", "roles-alice-delete")
	giveRolesPermissions(t, client, a, &user)

	mustRunInTenant(t, client, a, func(ctx context.Context) error {
		_, err := seedRole(ctx, "lorem-ipsum-test")
		return err
	})

	dispatched := eventtest.New(client)

	// The delete answers 200 with the boolean true under data, the PHP
	// sendResponse($deleted) shape, and the "role deleted successfully"
	// message.
	deleted := client.Do(apiRequest(http.MethodDelete, "/api/admin/roles/lorem-ipsum-test", tenancytest.HostA, token, nil))
	deleted.AssertOK()
	deleted.AssertJSONPath("success", true)
	deleted.AssertJSONPath("data", true)
	deleted.AssertJSONPath("message", "role deleted successfully")

	// The role is gone from the database.
	var remaining int
	mustRunInTenant(t, client, a, func(ctx context.Context) error {
		var err error
		remaining, err = model.Query[permissions.Role]().WhereEq("name", "lorem-ipsum-test").Count(ctx)
		return err
	})
	if remaining != 0 {
		t.Errorf("the deleted role still has %d rows in the database, want 0", remaining)
	}

	// The PermissionRoleRemoved event carries the authenticated user and
	// the deleted role's data, the PHP Event::assertDispatched assertion.
	dispatched.AssertDispatched(func(e permissions.PermissionRoleRemoved) bool {
		return e.User != nil && e.User.ID == user.ID && e.Role.Name == "lorem-ipsum-test"
	})

	// A delete of a missing role answers the sendError envelope with the
	// 404 the PHP sendError's default status carries, and the event is not
	// dispatched (RolesDeleteTest::testAdminCanNotDeleteRole).
	missing := client.Do(apiRequest(http.MethodDelete, "/api/admin/roles/lorem-ipsum-test-missing", tenancytest.HostA, token, nil))
	missing.AssertNotFound()

	decoded := missing.JSON[sendErrorEnvelope]()
	if decoded.Success {
		t.Error("the missing role's answer carries success true, want false")
	}
	if decoded.Message == "" {
		t.Error("the missing role's answer carries no message")
	}

	dispatched.AssertNotDispatched(func(e permissions.PermissionRoleRemoved) bool {
		return e.Role.Name == "lorem-ipsum-test-missing"
	})
}

// TestDeleteOfTheAdminRoleAnswers403 ports
// RolesDeleteTest::testAdminCannotDeleteAdminRole: the "admin" role answers
// 403 with the AdminRoleException message — the PHP delete controller
// catches the AdminRoleException first.
func TestDeleteOfTheAdminRoleAnswers403(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	key := rolesTenant(t, client, &a)
	user, token := tenantUser(t, client, a, key, "Alice", "alice@a.test", "roles-alice-delete-admin")
	giveRolesPermissions(t, client, a, &user)

	admin := client.Do(apiRequest(http.MethodDelete, "/api/admin/roles/admin", tenancytest.HostA, token, nil))
	admin.AssertForbidden()

	decoded := admin.JSON[sendErrorEnvelope]()
	if decoded.Success {
		t.Error("the admin role's answer carries success true, want false")
	}
	if decoded.Message != "Admin role cannot be deleted" {
		t.Errorf("the admin role's answer carries message %q, want %q", decoded.Message, "Admin role cannot be deleted")
	}
}

// TestAdminCanUpdateRolePermissions ports
// RolesUpdateTest::testAdminCanUpdateExistingByName: an authenticated user
// holding the permission reads a role's permissions, syncs two permissions
// onto it — the answer is the permission list with the assigned flags and
// the "role permissions list updated successfully" message — the
// PermissionRoleChanged event goes out with the authenticated user and the
// role, and the role's role_has_permissions rows carry exactly the two
// permissions after the sync. The PHP test's post-patch assigned
// assertions reuse the objects fetched before the patch (stale, trivially
// true); the database-state assertion is the meaningful counterpart
// (deviations.md section 11).
func TestAdminCanUpdateRolePermissions(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	key := rolesTenant(t, client, &a)
	user, token := tenantUser(t, client, a, key, "Alice", "alice@a.test", "roles-alice-update")
	giveRolesPermissions(t, client, a, &user)

	var roleID, inID, outID int64
	mustRunInTenant(t, client, a, func(ctx context.Context) error {
		role, err := seedRole(ctx, "lorem-ipsum-test")
		if err != nil {
			return err
		}
		roleID = role.ID

		in, err := seedPermission(ctx, "permission_in")
		if err != nil {
			return err
		}
		inID = in.ID

		out, err := seedPermission(ctx, "permission_out")
		if err != nil {
			return err
		}
		outID = out.ID

		return nil
	})

	// The role holds no permission before the update: the PHP
	// testAdminCanUpdateExistingByName reads the role first and asserts
	// both assigned flags false. The PHP findPermissionByName fails the
	// test when a permission is missing from the answer, so the Go test
	// requires both to be present.
	before := client.Do(apiRequest(http.MethodGet, "/api/admin/roles/lorem-ipsum-test", tenancytest.HostA, token, nil))
	before.AssertOK()

	beforeDecoded := before.JSON[rolePermissionsEnvelope]()
	beforeByName := make(map[string]permissions.RolePermissionView, len(beforeDecoded.Data))
	for _, view := range beforeDecoded.Data {
		beforeByName[view.Name] = view
	}
	for _, name := range []string{"permission_in", "permission_out"} {
		view, ok := beforeByName[name]
		if !ok {
			t.Fatalf("the role answers no %s before the update: %v", name, beforeDecoded.Data)
		}
		if view.Assigned {
			t.Errorf("%s holds no permission but answers assigned true before the update", name)
		}
	}

	dispatched := eventtest.New(client)

	// The update answers 200 with the permission list and the "role
	// permissions list updated successfully" message.
	updated := client.Do(apiRequest(http.MethodPatch, "/api/admin/roles/lorem-ipsum-test", tenancytest.HostA, token, map[string]any{
		"permissions": []string{"permission_in", "permission_out"},
	}))
	updated.AssertOK()
	updated.AssertJSONPath("success", true)
	updated.AssertJSONPath("message", "role permissions list updated successfully")

	decoded := updated.JSON[rolePermissionsEnvelope]()
	byName := make(map[string]permissions.RolePermissionView, len(decoded.Data))
	for _, view := range decoded.Data {
		byName[view.Name] = view
	}

	in, ok := byName["permission_in"]
	if !ok {
		t.Fatalf("the role answers no permission_in: %v", decoded.Data)
	}
	if !in.Assigned {
		t.Error("permission_in is synced but answers assigned false")
	}

	out, ok := byName["permission_out"]
	if !ok {
		t.Fatalf("the role answers no permission_out: %v", decoded.Data)
	}
	if !out.Assigned {
		t.Error("permission_out is synced but answers assigned false")
	}

	// The PermissionRoleChanged event carries the authenticated user and
	// the updated role, the PHP Event::assertDispatched assertion.
	dispatched.AssertDispatched(func(e permissions.PermissionRoleChanged) bool {
		return e.User != nil && e.User.ID == user.ID && e.Role.Name == "lorem-ipsum-test"
	})

	// The database state after the sync: the role carries exactly the two
	// permissions the PATCH named, no others. This is the meaningful
	// counterpart of the PHP test's post-patch assigned assertions, which
	// reuse the objects fetched before the patch.
	var granted []int64
	mustRunInTenant(t, client, a, func(ctx context.Context) error {
		rows, err := model.Query[permissions.RoleHasPermission]().WhereEq("role_id", roleID).Get(ctx)
		if err != nil {
			return err
		}
		for _, row := range rows {
			granted = append(granted, row.ID)
		}
		return nil
	})
	slices.Sort(granted)
	if !slices.Equal(granted, []int64{inID, outID}) {
		t.Errorf("the role carries permissions %v after the sync, want [%d %d]", granted, inID, outID)
	}
}

// TestUpdateWithAnUnknownPermissionAnswers404 ports
// RolesUpdateTest::testAdminCannotUpdateMissingRole: a sync naming a
// permission no permissions row carries answers the spatie message with the
// 404 the PHP sendError's default status carries.
func TestUpdateWithAnUnknownPermissionAnswers404(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	key := rolesTenant(t, client, &a)
	user, token := tenantUser(t, client, a, key, "Alice", "alice@a.test", "roles-alice-update-unknown")
	giveRolesPermissions(t, client, a, &user)

	mustRunInTenant(t, client, a, func(ctx context.Context) error {
		if _, err := seedRole(ctx, "lorem-ipsum-test"); err != nil {
			return err
		}
		_, err := seedPermission(ctx, "permission_in")
		return err
	})

	// permission_out does not exist: the sync fails on it.
	unknown := client.Do(apiRequest(http.MethodPatch, "/api/admin/roles/lorem-ipsum-test", tenancytest.HostA, token, map[string]any{
		"permissions": []string{"permission_in", "permission_out"},
	}))
	unknown.AssertNotFound()

	decoded := unknown.JSON[sendErrorEnvelope]()
	if decoded.Success {
		t.Error("the unknown permission's answer carries success true, want false")
	}
	if !strings.Contains(decoded.Message, "There is no permission named `permission_out` for guard `api`.") {
		t.Errorf("the unknown permission's answer carries message %q, want the spatie message", decoded.Message)
	}
}

// TestUpdateOfTheAdminRoleAnswers404 ports
// RolesUpdateTest::testAdminThrowUpdateRole: the "admin" role answers 404,
// not 403 — the PHP update catches the AdminRoleException as a generic
// Exception and answers sendError's default 404 — with the fragment
// {"success": false, "message": "Admin role cannot be updated"}.
func TestUpdateOfTheAdminRoleAnswers404(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	key := rolesTenant(t, client, &a)
	user, token := tenantUser(t, client, a, key, "Alice", "alice@a.test", "roles-alice-update-admin")
	giveRolesPermissions(t, client, a, &user)

	mustRunInTenant(t, client, a, func(ctx context.Context) error {
		if _, err := seedRole(ctx, "admin"); err != nil {
			return err
		}
		_, err := seedPermission(ctx, "permission_in")
		return err
	})

	admin := client.Do(apiRequest(http.MethodPatch, "/api/admin/roles/admin", tenancytest.HostA, token, map[string]any{
		"permissions": []string{"permission_in"},
	}))
	admin.AssertNotFound()

	decoded := admin.JSON[sendErrorEnvelope]()
	if decoded.Success {
		t.Error("the admin role's answer carries success true, want false")
	}
	if decoded.Message != "Admin role cannot be updated" {
		t.Errorf("the admin role's answer carries message %q, want %q", decoded.Message, "Admin role cannot be updated")
	}
}

// TestUpdateOfAMissingRoleCreatesItAndAnswers404 ports
// RolesUpdateTest::testAdminMissingRole: the service creates the role first
// (find-or-create) and the sync then fails on the unknown permissions, so
// the answer is 404 — and the role stays created, the PHP quirk the test
// relies on.
func TestUpdateOfAMissingRoleCreatesItAndAnswers404(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	key := rolesTenant(t, client, &a)
	user, token := tenantUser(t, client, a, key, "Alice", "alice@a.test", "roles-alice-update-missing")
	giveRolesPermissions(t, client, a, &user)

	// Neither permission exists: the find-or-create creates the role and
	// the sync fails on the unknown permissions.
	missing := client.Do(apiRequest(http.MethodPatch, "/api/admin/roles/lorem-ipsum-test-missing", tenancytest.HostA, token, map[string]any{
		"permissions": []string{"permission_in", "permission_out"},
	}))
	missing.AssertNotFound()

	// The role stays created even though the sync failed.
	var created int
	mustRunInTenant(t, client, a, func(ctx context.Context) error {
		var err error
		created, err = model.Query[permissions.Role]().WhereEq("name", "lorem-ipsum-test-missing").Count(ctx)
		return err
	})
	if created != 1 {
		t.Errorf("the missing role's rows count is %d, want 1: the find-or-create quirk leaves the role created", created)
	}
}

// seedSharedRoleData creates the two roles and the two permissions the
// isolation test needs and assigns permission_in to shared-update.
func seedSharedRoleData(ctx context.Context) error {
	if _, err := seedRole(ctx, "shared-delete"); err != nil {
		return err
	}

	sharedUpdate, err := seedRole(ctx, "shared-update")
	if err != nil {
		return err
	}

	in, err := seedPermission(ctx, "permission_in")
	if err != nil {
		return err
	}
	if _, err := seedPermission(ctx, "permission_out"); err != nil {
		return err
	}

	return model.Create(ctx, &permissions.RoleHasPermission{ID: in.ID, RoleID: sharedUpdate.ID})
}

// TestRoleDeleteAndUpdateAreScopedToTenants is the isolation test the
// delete and update endpoints get: a role deleted on tenant a still exists
// on tenant b, and a role whose permissions were replaced on tenant a keeps
// its old list on tenant b.
func TestRoleDeleteAndUpdateAreScopedToTenants(t *testing.T) {
	client := tests.New(t)
	a, b := tenancytest.TwoTenants(t, client)

	keyA := rolesTenant(t, client, &a)
	userA, tokenA := tenantUser(t, client, a, keyA, "Alice", "alice@a.test", "roles-iso-a")
	giveRolesPermissions(t, client, a, &userA)

	keyB := rolesTenant(t, client, &b)
	userB, tokenB := tenantUser(t, client, b, keyB, "Bob", "bob@b.test", "roles-iso-b")
	giveRolesPermissions(t, client, b, &userB)

	// Both tenants carry the two roles and the two permissions; the
	// shared-update role holds permission_in on both.
	mustRunInTenant(t, client, a, seedSharedRoleData)
	mustRunInTenant(t, client, b, seedSharedRoleData)

	// Replace the shared-update role's permissions on tenant a...
	updated := client.Do(apiRequest(http.MethodPatch, "/api/admin/roles/shared-update", tenancytest.HostA, tokenA, map[string]any{
		"permissions": []string{"permission_out"},
	}))
	updated.AssertOK()

	// ...and delete the shared-delete role on tenant a.
	deleted := client.Do(apiRequest(http.MethodDelete, "/api/admin/roles/shared-delete", tenancytest.HostA, tokenA, nil))
	deleted.AssertOK()

	// The deleted role still exists on tenant b...
	showB := client.Do(apiRequest(http.MethodGet, "/api/admin/roles/shared-delete", tenancytest.HostB, tokenB, nil))
	showB.AssertOK()

	// ...and the updated role keeps its old list on tenant b:
	// permission_in still assigned, permission_out not.
	showUpdateB := client.Do(apiRequest(http.MethodGet, "/api/admin/roles/shared-update", tenancytest.HostB, tokenB, nil))
	showUpdateB.AssertOK()

	decoded := showUpdateB.JSON[rolePermissionsEnvelope]()
	byName := make(map[string]permissions.RolePermissionView, len(decoded.Data))
	for _, view := range decoded.Data {
		byName[view.Name] = view
	}

	if in := byName["permission_in"]; !in.Assigned {
		t.Error("tenant b's shared-update role lost permission_in, want it still assigned")
	}
	if out := byName["permission_out"]; out.Assigned {
		t.Error("tenant b's shared-update role gained permission_out, want it unassigned")
	}
}

// ---------------------------------------------------------------------------
// The roles list filter and sort (task 101507).
// ---------------------------------------------------------------------------

// TestRoleListFiltersAndSorts ports RolesListTest::testFilterAndSortList:
// the tenant holds the student, tutor and admin roles, the name filter "tut"
// answers exactly one result, "tutor", and the order_by=name and order_by=id
// orders answer both directions in the order the PHP test asserts.
func TestRoleListFiltersAndSorts(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	key := rolesTenant(t, client, &a)
	user, token := tenantUser(t, client, a, key, "Alice", "alice@a.test", "roles-alice-sort")
	giveRolesPermissions(t, client, a, &user)

	// The PHP test database holds the student, tutor and admin roles the
	// core RoleTableSeeder creates, and the test deletes every other role
	// first (Role::query()->whereNotIn('name', [...])->delete()), because
	// the shared PHP test database carries roles other tests and seeders
	// leave behind. The Go tenant database starts empty per test, so the
	// test runs the core seeder in the tenant context instead: it
	// find-or-creates the three roles in the order student, tutor and
	// admin — the id order the PHP test asserts against — and carries no
	// other role, so the PHP delete step has nothing to remove here.
	mustRunInTenant(t, client, a, core.SeedRoles)

	// The name filter is a contains condition: "tut" matches exactly one
	// role, "tutor" — the PHP assertJsonCount(1, 'data') and
	// assertJsonFragment(['name' => 'tutor']).
	filtered := client.Do(apiRequest(http.MethodGet, "/api/admin/roles?name=tut", tenancytest.HostA, token, nil))
	filtered.AssertOK()
	filtered.AssertJSONPath("meta.total", 1)
	filtered.AssertJSONPath("data.0.name", "tutor")

	// listNames answers the role names of one list request, in the order
	// the answer carries them.
	listNames := func(query string) []string {
		t.Helper()

		response := client.Do(apiRequest(http.MethodGet, "/api/admin/roles"+query, tenancytest.HostA, token, nil))
		response.AssertOK()

		decoded := response.JSON[roleListEnvelope]()
		names := make([]string, 0, len(decoded.Data))
		for _, role := range decoded.Data {
			names = append(names, role.Name)
		}

		return names
	}

	// order_by=name, order=DESC: tutor, student, admin.
	if got := listNames("?order_by=name&order=DESC"); !slices.Equal(got, []string{"tutor", "student", "admin"}) {
		t.Errorf("the name DESC order found %v, want [tutor student admin]", got)
	}

	// order_by=name, order=ASC: admin, student, tutor.
	if got := listNames("?order_by=name&order=ASC"); !slices.Equal(got, []string{"admin", "student", "tutor"}) {
		t.Errorf("the name ASC order found %v, want [admin student tutor]", got)
	}

	// order_by=id, order=DESC: admin, tutor, student — the admin role
	// carries the highest id, the seeder created it last.
	if got := listNames("?order_by=id&order=DESC"); !slices.Equal(got, []string{"admin", "tutor", "student"}) {
		t.Errorf("the id DESC order found %v, want [admin tutor student]", got)
	}

	// order_by=id, order=ASC: student, tutor, admin.
	if got := listNames("?order_by=id&order=ASC"); !slices.Equal(got, []string{"student", "tutor", "admin"}) {
		t.Errorf("the id ASC order found %v, want [student tutor admin]", got)
	}
}
