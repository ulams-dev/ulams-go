package permissions_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"go.laravel.com/eventtest"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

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

// giveRolesPermissions grants the user the three admin-role permissions the
// index, show and create routes require, the way the PHP tests'
// authenticateAsAdmin does through the admin role.
func giveRolesPermissions(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, user *models.User) {
	t.Helper()

	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		return permissions.GivePermission(ctx, user,
			permissions.PermissionRoleList,
			permissions.PermissionRoleRead,
			permissions.PermissionRoleCreate)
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

// TestRolesGuestsAreUnauthorized ports the three tests' guest cases
// (RolesListTest::testGuestCannotListRole,
// RolesReadTest::testGuestCannotReadRole,
// RolesCreateTest::testGuestCannotCreateRole): a request without a bearer
// token gets the 401 the API guard answers.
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
}

// TestRolesUsersWithoutThePermissionGet403 ports
// RolesCreateTest::testTutorCantCreateRole: a user who lacks the
// permission gets the 403 the PHP application answers a denied check with,
// on all three routes.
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
