package auth_test

import (
	"context"
	"fmt"
	"net/http"
	"testing"

	"go.laravel.com/model"

	"app/auth"
	"app/compat"
	"app/tenancy/tenancytest"
	"app/tests"
)

// This file ports the user group write handler tests (task 101331): the
// group create (UserGroupsController@createGroup), the group update
// (@updateGroup, over PUT and PATCH) and the group delete (@deleteGroup,
// the soft delete) behind the admin user-groups routes. It covers the
// behaviour the PHP UserGroupApiTest asserts for these routes — the
// created group, the validation errors, the updated group, the soft
// delete — plus the two-tenant isolation test every new endpoint gets.
// The full 1:1 port of tests/API/Admin/UserGroupApiTest.php lands in task
// 101336.

// --- POST api/admin/user-groups ------------------------------------------------

// TestUserGroupCreate ports UserGroupsController@createGroup: the admin
// creates a group behind the success envelope with the 201 the PHP
// sendResponseForResource answers a recently created model, the created
// group carries the request's columns, the parent_id links the group to
// its parent, a missing name or an unknown parent_id answers the 422 and a
// user without the create permission is refused.
func TestUserGroupCreate(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	setupUserTokensTenant(t, client, &a)

	admin, adminToken := newUserTokenUser(t, client, a, "Admin", "admin@a.test")
	grantPolicyPermission(t, client, a, &admin, string(auth.PermissionUserGroupCreate))

	parent := createGroup(t, client, a, "Parent", false, nil)

	// The create: the 201 and the detailed resource under data.
	res := client.Do(apiRequest(http.MethodPost, "/api/admin/user-groups", tenancytest.HostA, "Bearer "+adminToken, map[string]any{
		"name":         "New group",
		"registerable": true,
	}))
	res.AssertCreated()

	envelope := res.JSON[groupEnvelope]()
	if !envelope.Success {
		t.Errorf("the create's success = %v, want true", envelope.Success)
	}
	if envelope.Message != "Group created" {
		t.Errorf("the create's message = %q, want %q", envelope.Message, "Group created")
	}
	if envelope.Data["name"] != "New group" {
		t.Errorf("the create carries %v, want the new group", envelope.Data["name"])
	}
	if envelope.Data["registerable"] != true {
		t.Errorf("the create's registerable = %v, want true", envelope.Data["registerable"])
	}
	if envelope.Data["parent_id"] != nil {
		t.Errorf("the create's parent_id = %v, want null", envelope.Data["parent_id"])
	}
	if envelope.Data["users_count"] != float64(0) {
		t.Errorf("the create's users_count = %v, want 0", envelope.Data["users_count"])
	}

	// The create with a parent: the group links to its parent and the
	// breadcrumbs carry the parent's name.
	childRes := client.Do(apiRequest(http.MethodPost, "/api/admin/user-groups", tenancytest.HostA, "Bearer "+adminToken, map[string]any{
		"name":      "Child group",
		"parent_id": parent.ID,
	}))
	childRes.AssertCreated()

	child := childRes.JSON[groupEnvelope]()
	if child.Data["parent_id"] != float64(parent.ID) {
		t.Errorf("the child's parent_id = %v, want %d", child.Data["parent_id"], parent.ID)
	}
	if child.Data["name_with_breadcrumbs"] != "Parent. Child group" {
		t.Errorf("the child's name_with_breadcrumbs = %v, want %q",
			child.Data["name_with_breadcrumbs"], "Parent. Child group")
	}

	// The missing name: the PHP 'required' rule answers the 422.
	noName := client.Do(apiRequest(http.MethodPost, "/api/admin/user-groups", tenancytest.HostA, "Bearer "+adminToken, map[string]any{
		"registerable": true,
	}))
	noName.AssertUnprocessable()
	noName.AssertJSONPathWhere("errors.name", func(messages []string) bool { return len(messages) > 0 })

	// The unknown parent_id: the PHP Rule::exists answers the 422.
	unknownParent := client.Do(apiRequest(http.MethodPost, "/api/admin/user-groups", tenancytest.HostA, "Bearer "+adminToken, map[string]any{
		"name":      "Orphan",
		"parent_id": 999999,
	}))
	unknownParent.AssertUnprocessable()
	unknownParent.AssertJSONPathWhere("errors.parent_id", func(messages []string) bool { return len(messages) > 0 })

	// A user without the create permission is refused.
	student, _ := newUserTokenUser(t, client, a, "Student", "student@a.test")
	studentToken := issueTokenFor(t, client, a, &student)
	denied := client.Do(apiRequest(http.MethodPost, "/api/admin/user-groups", tenancytest.HostA, "Bearer "+studentToken, map[string]any{
		"name": "Denied group",
	}))
	denied.AssertForbidden()
}

// --- PUT / PATCH api/admin/user-groups/{id} ------------------------------------

// TestUserGroupUpdate ports UserGroupsController@updateGroup: the admin
// updates a group over PUT and PATCH — the PHP routes map both verbs to
// the same handler — behind the success envelope, the update writes the
// request's columns, an update without the registerable flag clears it (the
// PHP input default), a missing name answers the 422, a missing group
// answers the 404 the PHP findOrFail does and a user without the update
// permission is refused.
func TestUserGroupUpdate(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	setupUserTokensTenant(t, client, &a)

	admin, adminToken := newUserTokenUser(t, client, a, "Admin", "admin@a.test")
	grantPolicyPermission(t, client, a, &admin, string(auth.PermissionUserGroupUpdate))

	group := createGroup(t, client, a, "Group", true, nil)

	// The PUT update: the 200 the PHP sendResponseForResource answers an
	// existing model, the updated group under data.
	putRes := client.Do(apiRequest(http.MethodPut, fmt.Sprintf("/api/admin/user-groups/%d", group.ID), tenancytest.HostA, "Bearer "+adminToken, map[string]any{
		"name":         "Renamed",
		"registerable": false,
	}))
	putRes.AssertOK()

	renamed := putRes.JSON[groupEnvelope]()
	if !renamed.Success {
		t.Errorf("the update's success = %v, want true", renamed.Success)
	}
	if renamed.Message != "Group updated" {
		t.Errorf("the update's message = %q, want %q", renamed.Message, "Group updated")
	}
	if renamed.Data["name"] != "Renamed" {
		t.Errorf("the update carries %v, want the renamed group", renamed.Data["name"])
	}
	if renamed.Data["registerable"] != false {
		t.Errorf("the update's registerable = %v, want false", renamed.Data["registerable"])
	}

	// The PATCH update: the PHP routes map both verbs to the same handler.
	patchRes := client.Do(apiRequest(http.MethodPatch, fmt.Sprintf("/api/admin/user-groups/%d", group.ID), tenancytest.HostA, "Bearer "+adminToken, map[string]any{
		"name":         "Renamed again",
		"registerable": true,
	}))
	patchRes.AssertOK()

	patched := patchRes.JSON[groupEnvelope]()
	if patched.Data["name"] != "Renamed again" {
		t.Errorf("the patch carries %v, want the patched group", patched.Data["name"])
	}
	if patched.Data["registerable"] != true {
		t.Errorf("the patch's registerable = %v, want true", patched.Data["registerable"])
	}

	// The update without the registerable flag clears it: the PHP
	// $request->input('registerable', false) default writes false.
	noFlag := client.Do(apiRequest(http.MethodPatch, fmt.Sprintf("/api/admin/user-groups/%d", group.ID), tenancytest.HostA, "Bearer "+adminToken, map[string]any{
		"name": "Renamed once more",
	}))
	noFlag.AssertOK()

	cleared := noFlag.JSON[groupEnvelope]()
	if cleared.Data["registerable"] != false {
		t.Errorf("the flagless update's registerable = %v, want false", cleared.Data["registerable"])
	}

	// The missing name: the PHP 'required' rule answers the 422.
	noName := client.Do(apiRequest(http.MethodPut, fmt.Sprintf("/api/admin/user-groups/%d", group.ID), tenancytest.HostA, "Bearer "+adminToken, map[string]any{
		"registerable": true,
	}))
	noName.AssertUnprocessable()
	noName.AssertJSONPathWhere("errors.name", func(messages []string) bool { return len(messages) > 0 })

	// The missing group: the PHP findOrFail answers the 404 before the
	// Gate check runs.
	missing := client.Do(apiRequest(http.MethodPut, "/api/admin/user-groups/999999", tenancytest.HostA, "Bearer "+adminToken, map[string]any{
		"name": "Ghost",
	}))
	missing.AssertNotFound()

	// A user without the update permission is refused.
	student, _ := newUserTokenUser(t, client, a, "Student", "student@a.test")
	studentToken := issueTokenFor(t, client, a, &student)
	denied := client.Do(apiRequest(http.MethodPut, fmt.Sprintf("/api/admin/user-groups/%d", group.ID), tenancytest.HostA, "Bearer "+studentToken, map[string]any{
		"name": "Denied",
	}))
	denied.AssertForbidden()
}

// --- DELETE api/admin/user-groups/{id} -----------------------------------------

// TestUserGroupDelete ports UserGroupsController@deleteGroup: the admin's
// delete soft-deletes the group — the row stays with its deleted_at
// stamped — behind the success envelope without a data key, the deleted
// group turns invisible to a subsequent read and a user without the delete
// permission is refused.
func TestUserGroupDelete(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	setupUserTokensTenant(t, client, &a)

	admin, adminToken := newUserTokenUser(t, client, a, "Admin", "admin@a.test")
	grantPolicyPermission(t, client, a, &admin, string(auth.PermissionUserGroupDelete))

	group := createGroup(t, client, a, "Group", false, nil)

	// The delete: the 200 and the success envelope without a data key.
	res := client.Do(apiRequest(http.MethodDelete, fmt.Sprintf("/api/admin/user-groups/%d", group.ID), tenancytest.HostA, "Bearer "+adminToken, nil))
	res.AssertOK()

	body := res.JSON[map[string]any]()
	if body["success"] != true {
		t.Errorf("the delete's success = %v, want true", body["success"])
	}
	if body["message"] != "Group deleted" {
		t.Errorf("the delete's message = %q, want %q", body["message"], "Group deleted")
	}
	if _, ok := body["data"]; ok {
		t.Errorf("the delete carries a data key, want none")
	}

	// The row soft-deletes: deleted_at holds a timestamp and the row
	// stays.
	var softDeleted bool
	tenancyRun(t, client, a, func(ctx context.Context) error {
		row, err := model.Query[auth.Group]().WhereEq("id", group.ID).First(ctx)
		if err != nil {
			return err
		}

		softDeleted = row.DeletedAt != nil

		return nil
	})
	if !softDeleted {
		t.Errorf("the deleted group's deleted_at = nil, want a timestamp")
	}

	// The soft-deleted group is invisible to a subsequent read: the PHP
	// findOrFail carries the SoftDeletes scope.
	gone := client.Do(apiRequest(http.MethodGet, fmt.Sprintf("/api/admin/user-groups/%d", group.ID), tenancytest.HostA, "Bearer "+adminToken, nil))
	gone.AssertNotFound()

	// A second delete answers the 404: the group is already gone.
	again := client.Do(apiRequest(http.MethodDelete, fmt.Sprintf("/api/admin/user-groups/%d", group.ID), tenancytest.HostA, "Bearer "+adminToken, nil))
	again.AssertNotFound()

	// A user without the delete permission is refused.
	other := createGroup(t, client, a, "Other", false, nil)

	student, _ := newUserTokenUser(t, client, a, "Student", "student@a.test")
	studentToken := issueTokenFor(t, client, a, &student)
	denied := client.Do(apiRequest(http.MethodDelete, fmt.Sprintf("/api/admin/user-groups/%d", other.ID), tenancytest.HostA, "Bearer "+studentToken, nil))
	denied.AssertForbidden()

	// The refused delete leaves the group alone.
	var untouched bool
	tenancyRun(t, client, a, func(ctx context.Context) error {
		row, err := model.Query[auth.Group]().
			Scope(compat.NotDeleted[auth.Group]()).
			WhereEq("id", other.ID).
			First(ctx)
		if err != nil {
			return err
		}

		untouched = row.DeletedAt == nil

		return nil
	})
	if !untouched {
		t.Errorf("the refused group's deleted_at holds a timestamp, want nil")
	}
}

// --- tenant isolation ----------------------------------------------------------

// TestUserGroupWriteHandlersAreInvisibleAcrossTenants proves the tenant
// isolation the user group write endpoints carry: the groups of tenant a
// are invisible to tenant b — updating or deleting tenant a's group id
// answers the 404 — and tenant b's create lands in its own database only.
func TestUserGroupWriteHandlersAreInvisibleAcrossTenants(t *testing.T) {
	client := tests.New(t)
	a, b := tenancytest.TwoTenants(t, client)
	setupUserTokensTenant(t, client, &a)
	setupUserTokensTenant(t, client, &b)

	adminA, tokenA := newUserTokenUser(t, client, a, "Admin", "admin@a.test")
	grantPolicyPermission(t, client, a, &adminA, string(auth.PermissionUserGroupCreate))
	grantPolicyPermission(t, client, a, &adminA, string(auth.PermissionUserGroupUpdate))
	grantPolicyPermission(t, client, a, &adminA, string(auth.PermissionUserGroupDelete))
	grantPolicyPermission(t, client, a, &adminA, string(auth.PermissionUserGroupRead))
	grantPolicyPermission(t, client, a, &adminA, string(auth.PermissionUserGroupList))

	adminB, tokenB := newUserTokenUser(t, client, b, "Admin", "admin@b.test")
	grantPolicyPermission(t, client, b, &adminB, string(auth.PermissionUserGroupCreate))
	grantPolicyPermission(t, client, b, &adminB, string(auth.PermissionUserGroupUpdate))
	grantPolicyPermission(t, client, b, &adminB, string(auth.PermissionUserGroupDelete))

	// Tenant a creates its group.
	created := client.Do(apiRequest(http.MethodPost, "/api/admin/user-groups", tenancytest.HostA, "Bearer "+tokenA, map[string]any{
		"name": "Group a",
	}))
	created.AssertCreated()

	groupA := created.JSON[groupEnvelope]()
	groupAID := int64(groupA.Data["id"].(float64))

	// Tenant b cannot update tenant a's group: the findOrFail in tenant
	// b's database answers the 404.
	missingUpdate := client.Do(apiRequest(http.MethodPut, fmt.Sprintf("/api/admin/user-groups/%d", groupAID), tenancytest.HostB, "Bearer "+tokenB, map[string]any{
		"name": "Hijacked",
	}))
	missingUpdate.AssertNotFound()

	// Tenant b cannot delete tenant a's group either.
	missingDelete := client.Do(apiRequest(http.MethodDelete, fmt.Sprintf("/api/admin/user-groups/%d", groupAID), tenancytest.HostB, "Bearer "+tokenB, nil))
	missingDelete.AssertNotFound()

	// Tenant a's group survives tenant b's attempts.
	survived := client.Do(apiRequest(http.MethodGet, fmt.Sprintf("/api/admin/user-groups/%d", groupAID), tenancytest.HostA, "Bearer "+tokenA, nil))
	survived.AssertOK()

	surviving := survived.JSON[groupEnvelope]()
	if surviving.Data["name"] != "Group a" {
		t.Errorf("tenant a's group = %v, want its own name", surviving.Data["name"])
	}

	// Tenant b's create lands in its own database: tenant a's list does
	// not carry it.
	bCreated := client.Do(apiRequest(http.MethodPost, "/api/admin/user-groups", tenancytest.HostB, "Bearer "+tokenB, map[string]any{
		"name": "Group b",
	}))
	bCreated.AssertCreated()

	aList := client.Do(apiRequest(http.MethodGet, "/api/admin/user-groups", tenancytest.HostA, "Bearer "+tokenA, nil))
	aList.AssertOK()

	list := aList.JSON[groupListEnvelope]()
	if len(list.Data) != 1 {
		t.Fatalf("tenant a's list carries %d groups, want 1 (its own)", len(list.Data))
	}
	if list.Data[0]["name"] != "Group a" {
		t.Errorf("tenant a's list carries %v, want only its own group", list.Data[0]["name"])
	}
}