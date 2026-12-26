package auth_test

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"testing"

	"go.laravel.com/eventtest"
	"go.laravel.com/model"

	"app/auth"
	"app/compat"
	"app/permissions"
	"app/tenancy/tenancytest"
)

// This file ports the admin user read and create handler tests (task
// 101326): the list (UserController@listUsers), the create (@createUser)
// and the get (@getUser) behind the admin user routes. It covers the
// behaviour the PHP UserApiTest asserts for these routes — the filtered,
// paginated and ordered list, the created user with its roles, groups and
// settings, the validation errors, the permission refusals and the
// UserNotFoundException's 422 — plus the two-tenant isolation test every
// new endpoint gets. The full 1:1 port of tests/API/Admin/UserApiTest.php
// lands in task 101335.
//
// The categories and model-fields packages are not ported, so the tests
// fake them through the contracts registry (the handlerClient helper); the
// additional-fields steps are then no-ops. The getUser not-found answers
// the PHP UserNotFoundException's 422 "User Not Found", not a 404 (see
// port/packages/auth/deviations.md).

// usersListEnvelope decodes the compat.Paginated body around the admin
// user list: the items under data, the paginator state under meta.
type usersListEnvelope struct {
	Success bool             `json:"success"`
	Message string           `json:"message"`
	Data    []map[string]any `json:"data"`
	Meta    map[string]any   `json:"meta"`
}

// userEnvelope decodes the compat.OK body around one user.
type userEnvelope struct {
	Success bool           `json:"success"`
	Message string         `json:"message"`
	Data    map[string]any `json:"data"`
}

// --- GET api/admin/users -------------------------------------------------------

// TestAdminUsersList ports UserController@listUsers: the admin lists the
// tenant's users behind the pagination envelope, the role parameter
// filters them, the per_page and page parameters paginate, the order_by
// and order parameters order them, a user without user_list is refused
// and the invalid parameters answer the 422.
func TestAdminUsersList(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	setupUserTokensTenant(t, client, &a)

	admin, adminToken := newUserTokenUser(t, client, a, "Admin", "admin@a.test")
	grantPolicyPermission(t, client, a, &admin, string(auth.PermissionUserList))

	student, _ := newUserTokenUser(t, client, a, "Student", "student@a.test")
	tutor, _ := newUserTokenUser(t, client, a, "Tutor", "tutor@a.test")
	tenancyRun(t, client, a, func(ctx context.Context) error {
		if err := permissions.SyncRoles(ctx, &student, "student"); err != nil {
			return err
		}

		return permissions.SyncRoles(ctx, &tutor, "tutor")
	})

	// The full list: every user of the tenant behind the pagination
	// envelope, the default per page.
	res := client.Do(apiRequest(http.MethodGet, "/api/admin/users", tenancytest.HostA, "Bearer "+adminToken, nil))
	res.AssertOK()

	list := res.JSON[usersListEnvelope]()
	if !list.Success {
		t.Errorf("the list's success = %v, want true", list.Success)
	}
	if list.Message != "Users search results" {
		t.Errorf("the list's message = %q, want %q", list.Message, "Users search results")
	}
	if len(list.Data) != 3 {
		t.Errorf("the list carries %d users, want 3", len(list.Data))
	}
	if list.Meta["total"] != float64(3) {
		t.Errorf("the list's meta.total = %v, want 3", list.Meta["total"])
	}
	if list.Meta["per_page"] != float64(compat.DefaultPerPage) {
		t.Errorf("the list's meta.per_page = %v, want %d", list.Meta["per_page"], compat.DefaultPerPage)
	}

	// The role filter: only the users holding the role.
	roleRes := client.Do(apiRequest(http.MethodGet, "/api/admin/users?role=student", tenancytest.HostA, "Bearer "+adminToken, nil))
	roleRes.AssertOK()

	roleList := roleRes.JSON[usersListEnvelope]()
	if len(roleList.Data) != 1 {
		t.Errorf("the role-filtered list carries %d users, want 1", len(roleList.Data))
	} else if roleList.Data[0]["email"] != "student@a.test" {
		t.Errorf("the role-filtered list carries %v, want the student", roleList.Data[0]["email"])
	}

	// The pagination: per_page and page.
	pageRes := client.Do(apiRequest(http.MethodGet, "/api/admin/users?per_page=1&page=2", tenancytest.HostA, "Bearer "+adminToken, nil))
	pageRes.AssertOK()

	page := pageRes.JSON[usersListEnvelope]()
	if len(page.Data) != 1 {
		t.Errorf("the second page carries %d users, want 1", len(page.Data))
	}
	if page.Meta["total"] != float64(3) {
		t.Errorf("the second page's meta.total = %v, want 3", page.Meta["total"])
	}
	if page.Meta["current_page"] != float64(2) {
		t.Errorf("the second page's meta.current_page = %v, want 2", page.Meta["current_page"])
	}

	// The order: order_by and order.
	orderRes := client.Do(apiRequest(http.MethodGet, "/api/admin/users?order_by=id&order=desc", tenancytest.HostA, "Bearer "+adminToken, nil))
	orderRes.AssertOK()

	ordered := orderRes.JSON[usersListEnvelope]()
	if len(ordered.Data) != 3 {
		t.Errorf("the ordered list carries %d users, want 3", len(ordered.Data))
	} else if ordered.Data[0]["id"] != float64(tutor.ID) {
		t.Errorf("the descending list leads with %v, want the newest user %d", ordered.Data[0]["id"], tutor.ID)
	}

	// The permission: a user without user_list is refused.
	_, plainToken := newUserTokenUser(t, client, a, "Plain", "plain@a.test")

	refused := client.Do(apiRequest(http.MethodGet, "/api/admin/users", tenancytest.HostA, "Bearer "+plainToken, nil))
	refused.AssertForbidden()

	// The validation: the invalid role, status, onboarding, date and
	// order_by parameters answer the 422.
	for _, tc := range []struct{ query, field string }{
		{"role=bogus", "role"},
		{"status=5", "status"},
		{"onboarding=2", "onboarding"},
		{"from=not-a-date", "from"},
		{"order_by=bogus", "order_by"},
	} {
		invalid := client.Do(apiRequest(http.MethodGet, "/api/admin/users?"+tc.query, tenancytest.HostA, "Bearer "+adminToken, nil))
		invalid.AssertUnprocessable()
		invalid.AssertJSONPathWhere("errors."+tc.field, func(messages []string) bool { return len(messages) > 0 })
	}
}

// --- POST api/admin/users ------------------------------------------------------

// TestAdminUsersCreate ports UserController@createUser: the admin creates
// a user with its roles, groups and settings, the AccountRegistered event
// fires for the unverified account, the validation errors answer the 422
// and a user without user_create is refused.
func TestAdminUsersCreate(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	setupUserTokensTenant(t, client, &a)

	admin, adminToken := newUserTokenUser(t, client, a, "Admin", "admin@a.test")
	grantPolicyPermission(t, client, a, &admin, string(auth.PermissionUserCreate))

	group := createPolicyGroup(t, client, a, "Cohort")
	// The fake records AccountRegistered only; every other event — the
	// model.Updated bridge and the AccountDeleted listeners the soft
	// delete below relies on — still runs its listeners.
	dispatched := eventtest.New(client, eventtest.Only(auth.AccountRegistered{}))

	res := client.Do(apiRequest(http.MethodPost, "/api/admin/users", tenancytest.HostA, "Bearer "+adminToken, map[string]any{
		"first_name": "Bob",
		"last_name":  "Newman",
		"email":      "bob@a.test",
		"password":   "secret",
		"roles":      []string{"student"},
		"groups":     []int64{group.ID},
		"settings":   []map[string]any{{"key": "theme", "value": "dark"}},
		"return_url": "http://localhost:3000/after-create",
	}))
	res.AssertCreated()

	created := res.JSON[userEnvelope]()
	if !created.Success {
		t.Errorf("the create's success = %v, want true", created.Success)
	}
	if created.Message != "Created user" {
		t.Errorf("the create's message = %q, want %q", created.Message, "Created user")
	}
	if created.Data["first_name"] != "Bob" {
		t.Errorf("the created user's first_name = %v, want Bob", created.Data["first_name"])
	}
	if created.Data["last_name"] != "Newman" {
		t.Errorf("the created user's last_name = %v, want Newman", created.Data["last_name"])
	}
	if created.Data["email"] != "bob@a.test" {
		t.Errorf("the created user's email = %v, want bob@a.test", created.Data["email"])
	}
	if created.Data["is_active"] != true {
		t.Errorf("the created user's is_active = %v, want true", created.Data["is_active"])
	}

	roles, _ := created.Data["roles"].([]any)
	if !slices.Contains(roles, any("student")) {
		t.Errorf("the created user's roles = %v, want them to carry student", created.Data["roles"])
	}

	if count := countUsers(t, client, a, "bob@a.test"); count != 1 {
		t.Errorf("the created users of tenant a = %d, want 1", count)
	}

	idValue, ok := created.Data["id"].(float64)
	if !ok {
		t.Fatalf("the created user's id = %v, want a number", created.Data["id"])
	}
	bobID := int64(idValue)

	// The group membership and the setting landed in the tenant database.
	tenancyRun(t, client, a, func(ctx context.Context) error {
		memberships, err := model.Query[auth.GroupUser]().WhereEq("group_id", group.ID).WhereEq("user_id", bobID).Count(ctx)
		if err != nil {
			return err
		}
		if memberships != 1 {
			t.Errorf("the group's memberships of the created user = %d, want 1", memberships)
		}

		setting, err := model.Query[auth.UserSetting]().WhereEq("user_id", bobID).WhereEq("key", "theme").First(ctx)
		if err != nil {
			return err
		}
		if setting.Value == nil || *setting.Value != "dark" {
			t.Errorf("the created user's theme setting = %v, want dark", setting.Value)
		}

		return nil
	})

	// The AccountRegistered event fires for the unverified account.
	dispatched.AssertDispatched(func(e auth.AccountRegistered) bool {
		return e.User.Email != nil && *e.User.Email == "bob@a.test"
	})

	// The validation: the required first name and the malformed email.
	invalid := client.Do(apiRequest(http.MethodPost, "/api/admin/users", tenancytest.HostA, "Bearer "+adminToken, map[string]any{
		"last_name":  "Newman",
		"email":      "not-an-email",
		"password":   "secret",
		"return_url": "http://localhost:3000/x",
	}))
	invalid.AssertUnprocessable()
	invalid.AssertJSONPathWhere("errors.first_name", func(messages []string) bool { return len(messages) > 0 })
	invalid.AssertJSONPathWhere("errors.email", func(messages []string) bool { return len(messages) > 0 })

	// The missing return URL: the config carries none, so the rule is
	// required.
	noReturn := client.Do(apiRequest(http.MethodPost, "/api/admin/users", tenancytest.HostA, "Bearer "+adminToken, map[string]any{
		"first_name": "Bob",
		"last_name":  "Newman",
		"email":      "bob2@a.test",
		"password":   "secret",
	}))
	noReturn.AssertUnprocessable()
	noReturn.AssertJSONPathWhere("errors.return_url", func(messages []string) bool { return len(messages) > 0 })

	// The duplicate email.
	duplicate := client.Do(apiRequest(http.MethodPost, "/api/admin/users", tenancytest.HostA, "Bearer "+adminToken, map[string]any{
		"first_name": "Bob",
		"last_name":  "Newman",
		"email":      "bob@a.test",
		"password":   "secret",
		"return_url": "http://localhost:3000/x",
	}))
	duplicate.AssertUnprocessable()
	duplicate.AssertJSONPathWhere("errors.email", func(messages []string) bool { return len(messages) > 0 })

	// The soft-deleted user's email does not block a new account: the
	// unique rule ignores the soft-deleted rows and the soft delete
	// anonymises the email, the way the PHP test
	// testCreateUserWithDeletedUserEmail expects (assertCreated). The
	// user is an auth.User so the soft delete fires the model.Updated
	// bridge the EmailAnonymisation listener hangs off.
	deletedUser := createServiceUser(t, client, a, "Deleted", "deleted@a.test", "secret", false, true)
	tenancyRun(t, client, a, func(ctx context.Context) error {
		return compat.SoftDelete(ctx, &deletedUser)
	})

	revived := client.Do(apiRequest(http.MethodPost, "/api/admin/users", tenancytest.HostA, "Bearer "+adminToken, map[string]any{
		"first_name": "Deleted",
		"last_name":  "User",
		"email":      "deleted@a.test",
		"password":   "secret",
		"return_url": "http://localhost:3000/x",
	}))
	revived.AssertCreated()

	// The permission: a user without user_create is refused.
	_, plainToken := newUserTokenUser(t, client, a, "Plain", "plain@a.test")

	refused := client.Do(apiRequest(http.MethodPost, "/api/admin/users", tenancytest.HostA, "Bearer "+plainToken, map[string]any{
		"first_name": "Bob",
		"last_name":  "Newman",
		"email":      "bob3@a.test",
		"password":   "secret",
		"return_url": "http://localhost:3000/x",
	}))
	refused.AssertForbidden()
}

// --- GET api/admin/users/{id} --------------------------------------------------

// TestAdminUsersGet ports UserController@getUser: the admin reads one
// user of the tenant behind the success envelope, a missing or
// soft-deleted user answers the PHP UserNotFoundException's 422 "User Not
// Found", a non-numeric id answers the same 422 and a user without
// user_read is refused.
func TestAdminUsersGet(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	setupUserTokensTenant(t, client, &a)

	admin, adminToken := newUserTokenUser(t, client, a, "Admin", "admin@a.test")
	grantPolicyPermission(t, client, a, &admin, string(auth.PermissionUserRead))

	target, _ := newUserTokenUser(t, client, a, "Target", "target@a.test")

	res := client.Do(apiRequest(http.MethodGet, fmt.Sprintf("/api/admin/users/%d", target.ID), tenancytest.HostA, "Bearer "+adminToken, nil))
	res.AssertOK()

	details := res.JSON[userEnvelope]()
	if !details.Success {
		t.Errorf("the get's success = %v, want true", details.Success)
	}
	if details.Message != "User details" {
		t.Errorf("the get's message = %q, want %q", details.Message, "User details")
	}
	if details.Data["id"] != float64(target.ID) {
		t.Errorf("the read user's id = %v, want %d", details.Data["id"], target.ID)
	}
	if details.Data["email"] != "target@a.test" {
		t.Errorf("the read user's email = %v, want target@a.test", details.Data["email"])
	}

	// The missing user: the PHP UserNotFoundException's 422.
	missing := client.Do(apiRequest(http.MethodGet, "/api/admin/users/999999", tenancytest.HostA, "Bearer "+adminToken, nil))
	missing.AssertUnprocessable()
	missing.AssertJSONPath("message", "User Not Found")

	// The non-numeric id answers the same 422.
	nonNumeric := client.Do(apiRequest(http.MethodGet, "/api/admin/users/not-a-number", tenancytest.HostA, "Bearer "+adminToken, nil))
	nonNumeric.AssertUnprocessable()
	nonNumeric.AssertJSONPath("message", "User Not Found")

	// The soft-deleted user is invisible.
	gone, _ := newUserTokenUser(t, client, a, "Gone", "gone@a.test")
	tenancyRun(t, client, a, func(ctx context.Context) error {
		return compat.SoftDelete(ctx, &gone)
	})

	trashed := client.Do(apiRequest(http.MethodGet, fmt.Sprintf("/api/admin/users/%d", gone.ID), tenancytest.HostA, "Bearer "+adminToken, nil))
	trashed.AssertUnprocessable()
	trashed.AssertJSONPath("message", "User Not Found")

	// The permission: a user without user_read is refused.
	_, plainToken := newUserTokenUser(t, client, a, "Plain", "plain@a.test")

	refused := client.Do(apiRequest(http.MethodGet, fmt.Sprintf("/api/admin/users/%d", target.ID), tenancytest.HostA, "Bearer "+plainToken, nil))
	refused.AssertForbidden()
}

// --- tenant isolation ----------------------------------------------------------

// TestAdminUsersAreInvisibleAcrossTenants proves the tenant isolation the
// admin user endpoints carry: the users of tenant a are invisible to
// tenant b — tenant b's list carries only its own users and reading
// tenant a's user id answers the UserNotFoundException's 422.
func TestAdminUsersAreInvisibleAcrossTenants(t *testing.T) {
	client := handlerClient(t, nil)
	a, b := tenancytest.TwoTenants(t, client)
	setupUserTokensTenant(t, client, &a)
	setupUserTokensTenant(t, client, &b)

	adminA, _ := newUserTokenUser(t, client, a, "Admin", "admin@a.test")
	grantPolicyPermission(t, client, a, &adminA, string(auth.PermissionUserList))
	studentA, _ := newUserTokenUser(t, client, a, "Student", "student@a.test")

	adminB, tokenB := newUserTokenUser(t, client, b, "Admin", "admin@b.test")
	grantPolicyPermission(t, client, b, &adminB, string(auth.PermissionUserList))

	// Tenant b's list carries only its own users.
	res := client.Do(apiRequest(http.MethodGet, "/api/admin/users", tenancytest.HostB, "Bearer "+tokenB, nil))
	res.AssertOK()

	list := res.JSON[usersListEnvelope]()
	if len(list.Data) != 1 {
		t.Errorf("tenant b's list carries %d users, want 1 (its own admin)", len(list.Data))
	} else if list.Data[0]["email"] != "admin@b.test" {
		t.Errorf("tenant b's list carries %v, want only its own admin", list.Data[0]["email"])
	}
	if list.Meta["total"] != float64(1) {
		t.Errorf("tenant b's meta.total = %v, want 1", list.Meta["total"])
	}

	// Tenant b cannot read the user of tenant a.
	missing := client.Do(apiRequest(http.MethodGet, fmt.Sprintf("/api/admin/users/%d", studentA.ID), tenancytest.HostB, "Bearer "+tokenB, nil))
	missing.AssertUnprocessable()
	missing.AssertJSONPath("message", "User Not Found")
}