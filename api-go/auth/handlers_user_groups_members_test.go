package auth_test

import (
	"fmt"
	"net/http"
	"testing"

	"go.laravel.com/eventtest"

	"app/auth"
	"app/tenancy/tenancytest"
)

// This file ports the user group member handler tests (task 101332): the
// member add (UserGroupsController@addMember) and the member remove
// (@removeMember) behind the admin user-groups routes. It covers the
// behaviour the PHP UserGroupApiTest asserts for these routes — the user
// joins and leaves with their events, the validation errors, the 403 for a
// user without the permission — plus the two-tenant isolation test every
// new endpoint gets. The full 1:1 port of
// tests/API/Admin/UserGroupApiTest.php lands in task 101336.
//
// The member answers render the full UserResource, whose additional-fields
// step reads the model-fields contract; the model-fields package is not
// ported, so the tests fake it through the contracts registry (the
// handlerClient helper the other auth tests define) and the step is then a
// no-op.

// memberListEnvelope decodes the compat.OK body around the members
// collection the two endpoints answer.
type memberListEnvelope struct {
	Success bool             `json:"success"`
	Message string           `json:"message"`
	Data    []map[string]any `json:"data"`
}

// --- POST api/admin/user-groups/{id}/members/ -----------------------------------

// TestUserGroupMemberAdd ports UserGroupsController@addMember: the admin
// adds a user to a group behind the success envelope with the "User added
// to group" message, the user joins (the pivot links them), the
// UserAddedToGroup event fires, the trailing-slash form of the PHP route
// reaches the same handler, a missing or unknown user_id answers the 422
// and a user without the permission is refused.
func TestUserGroupMemberAdd(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	setupUserTokensTenant(t, client, &a)
	dispatched := eventtest.New(client)

	admin, adminToken := newUserTokenUser(t, client, a, "Admin", "admin@a.test")
	grantPolicyPermission(t, client, a, &admin, string(auth.PermissionUserGroupMemberAdd))

	group := createGroup(t, client, a, "Team", false, nil)
	alice := createAuthUser(t, client, a, "Alice", "alice@a.test")

	// The add: the 200 and the group's members under data.
	res := client.Do(apiRequest(http.MethodPost, fmt.Sprintf("/api/admin/user-groups/%d/members", group.ID), tenancytest.HostA, "Bearer "+adminToken, map[string]any{
		"user_id": alice.ID,
	}))
	res.AssertOK()

	envelope := res.JSON[memberListEnvelope]()
	if !envelope.Success {
		t.Errorf("the add's success = %v, want true", envelope.Success)
	}
	if envelope.Message != "User added to group" {
		t.Errorf("the add's message = %q, want %q", envelope.Message, "User added to group")
	}
	if len(envelope.Data) != 1 {
		t.Fatalf("the add carries %d members, want 1", len(envelope.Data))
	}
	if envelope.Data[0]["id"] != float64(alice.ID) {
		t.Errorf("the add carries member id %v, want %d", envelope.Data[0]["id"], alice.ID)
	}
	if envelope.Data[0]["email"] != "alice@a.test" {
		t.Errorf("the add carries member email %v, want alice@a.test", envelope.Data[0]["email"])
	}

	// The user joined: the pivot links them.
	if !groupPivotExists(t, client, a, group.ID, alice.ID) {
		t.Error("the pivot does not link the user to the group after the add")
	}

	// The UserAddedToGroup event fired for the user.
	dispatched.AssertDispatched(func(e auth.UserAddedToGroup) bool {
		return e.User.ID == alice.ID
	})

	// The trailing-slash form of the PHP route reaches the same handler:
	// the Go kernel drops a trailing slash from the request path.
	bob := createAuthUser(t, client, a, "Bob", "bob@a.test")
	slashed := client.Do(apiRequest(http.MethodPost, fmt.Sprintf("/api/admin/user-groups/%d/members/", group.ID), tenancytest.HostA, "Bearer "+adminToken, map[string]any{
		"user_id": bob.ID,
	}))
	slashed.AssertOK()

	slashedEnvelope := slashed.JSON[memberListEnvelope]()
	if len(slashedEnvelope.Data) != 2 {
		t.Fatalf("the slashed add carries %d members, want 2", len(slashedEnvelope.Data))
	}

	// The missing user_id: the PHP 'required' rule answers the 422.
	noUser := client.Do(apiRequest(http.MethodPost, fmt.Sprintf("/api/admin/user-groups/%d/members", group.ID), tenancytest.HostA, "Bearer "+adminToken, map[string]any{}))
	noUser.AssertUnprocessable()
	noUser.AssertJSONPathWhere("errors.user_id", func(messages []string) bool { return len(messages) > 0 })

	// The unknown user_id: the PHP exists rule answers the 422.
	unknown := client.Do(apiRequest(http.MethodPost, fmt.Sprintf("/api/admin/user-groups/%d/members", group.ID), tenancytest.HostA, "Bearer "+adminToken, map[string]any{
		"user_id": 999999,
	}))
	unknown.AssertUnprocessable()
	unknown.AssertJSONPathWhere("errors.user_id", func(messages []string) bool { return len(messages) > 0 })

	// A user without the permission is refused.
	student, _ := newUserTokenUser(t, client, a, "Student", "student@a.test")
	studentToken := issueTokenFor(t, client, a, &student)
	denied := client.Do(apiRequest(http.MethodPost, fmt.Sprintf("/api/admin/user-groups/%d/members", group.ID), tenancytest.HostA, "Bearer "+studentToken, map[string]any{
		"user_id": student.ID,
	}))
	denied.AssertForbidden()
}

// --- DELETE api/admin/user-groups/{id}/members/{user_id} ------------------------

// TestUserGroupMemberRemove ports UserGroupsController@removeMember: the
// admin removes a user from a group behind the success envelope with the
// "User removed from group" message, the user leaves (the pivot no longer
// links them), the UserRemovedFromGroup event fires, the answer carries
// the remaining members, an unknown user_id answers the 422 and a user
// without the permission is refused.
func TestUserGroupMemberRemove(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	setupUserTokensTenant(t, client, &a)
	dispatched := eventtest.New(client)

	admin, adminToken := newUserTokenUser(t, client, a, "Admin", "admin@a.test")
	grantPolicyPermission(t, client, a, &admin, string(auth.PermissionUserGroupMemberAdd))
	grantPolicyPermission(t, client, a, &admin, string(auth.PermissionUserGroupMemberRemove))

	group := createGroup(t, client, a, "Team", false, nil)
	alice := createAuthUser(t, client, a, "Alice", "alice@a.test")
	bob := createAuthUser(t, client, a, "Bob", "bob@a.test")

	// Both users join through the add handler, so the removal has members
	// to detach.
	for _, member := range []auth.User{alice, bob} {
		added := client.Do(apiRequest(http.MethodPost, fmt.Sprintf("/api/admin/user-groups/%d/members", group.ID), tenancytest.HostA, "Bearer "+adminToken, map[string]any{
			"user_id": member.ID,
		}))
		added.AssertOK()
	}

	// The remove: the 200 and the remaining members under data.
	res := client.Do(apiRequest(http.MethodDelete, fmt.Sprintf("/api/admin/user-groups/%d/members/%d", group.ID, alice.ID), tenancytest.HostA, "Bearer "+adminToken, nil))
	res.AssertOK()

	envelope := res.JSON[memberListEnvelope]()
	if !envelope.Success {
		t.Errorf("the remove's success = %v, want true", envelope.Success)
	}
	if envelope.Message != "User removed from group" {
		t.Errorf("the remove's message = %q, want %q", envelope.Message, "User removed from group")
	}
	if len(envelope.Data) != 1 {
		t.Fatalf("the remove carries %d members, want 1 (Bob stays)", len(envelope.Data))
	}
	if envelope.Data[0]["id"] != float64(bob.ID) {
		t.Errorf("the remove carries member id %v, want %d", envelope.Data[0]["id"], bob.ID)
	}

	// The user left: the pivot no longer links them.
	if groupPivotExists(t, client, a, group.ID, alice.ID) {
		t.Error("the pivot still links the user to the group after the remove")
	}

	// The UserRemovedFromGroup event fired for the user.
	dispatched.AssertDispatched(func(e auth.UserRemovedFromGroup) bool {
		return e.User.ID == alice.ID
	})

	// The unknown user_id: the PHP exists rule answers the 422.
	unknown := client.Do(apiRequest(http.MethodDelete, fmt.Sprintf("/api/admin/user-groups/%d/members/999999", group.ID), tenancytest.HostA, "Bearer "+adminToken, nil))
	unknown.AssertUnprocessable()
	unknown.AssertJSONPathWhere("errors.user_id", func(messages []string) bool { return len(messages) > 0 })

	// A user without the permission is refused.
	student, _ := newUserTokenUser(t, client, a, "Student", "student@a.test")
	studentToken := issueTokenFor(t, client, a, &student)
	denied := client.Do(apiRequest(http.MethodDelete, fmt.Sprintf("/api/admin/user-groups/%d/members/%d", group.ID, bob.ID), tenancytest.HostA, "Bearer "+studentToken, nil))
	denied.AssertForbidden()
}

// --- two-tenant isolation --------------------------------------------------------

// TestUserGroupMemberHandlersAreInvisibleAcrossTenants proves the two
// member endpoints keep the tenants apart: tenant b cannot reach the
// groups of tenant a — adding or removing a member on tenant a's group id
// answers the 404 the route group's findOrFail does — and tenant b's own
// group carries only its own members, never the members tenant a added.
func TestUserGroupMemberHandlersAreInvisibleAcrossTenants(t *testing.T) {
	client := handlerClient(t, nil)
	a, b := tenancytest.TwoTenants(t, client)
	setupUserTokensTenant(t, client, &a)
	setupUserTokensTenant(t, client, &b)

	adminA, tokenA := newUserTokenUser(t, client, a, "Admin", "admin@a.test")
	grantPolicyPermission(t, client, a, &adminA, string(auth.PermissionUserGroupMemberAdd))
	grantPolicyPermission(t, client, a, &adminA, string(auth.PermissionUserGroupMemberRemove))

	// Tenant a's groups. Every tenant's group ids start at 1, so tenant b's
	// own group (created below) carries id 1 too; the group whose id tenant
	// b does not carry is tenant a's second one, and that is the id the
	// invisibility checks below use — the way the read handlers' isolation
	// test reaches for the child group's id.
	createGroup(t, client, a, "Group a", false, nil)
	groupA2 := createGroup(t, client, a, "Group a2", false, nil)
	alice := createAuthUser(t, client, a, "Alice", "alice@a.test")

	added := client.Do(apiRequest(http.MethodPost, fmt.Sprintf("/api/admin/user-groups/%d/members", groupA2.ID), tenancytest.HostA, "Bearer "+tokenA, map[string]any{
		"user_id": alice.ID,
	}))
	added.AssertOK()

	adminB, tokenB := newUserTokenUser(t, client, b, "Admin", "admin@b.test")
	grantPolicyPermission(t, client, b, &adminB, string(auth.PermissionUserGroupMemberAdd))
	grantPolicyPermission(t, client, b, &adminB, string(auth.PermissionUserGroupMemberRemove))
	grantPolicyPermission(t, client, b, &adminB, string(auth.PermissionUserGroupRead))

	groupB := createGroup(t, client, b, "Group b", false, nil)
	bob := createAuthUser(t, client, b, "Bob", "bob@b.test")

	// Tenant b cannot add a member to the group of tenant a: the group id
	// names no row in tenant b's database.
	missingAdd := client.Do(apiRequest(http.MethodPost, fmt.Sprintf("/api/admin/user-groups/%d/members", groupA2.ID), tenancytest.HostB, "Bearer "+tokenB, map[string]any{
		"user_id": bob.ID,
	}))
	missingAdd.AssertNotFound()

	// Tenant b cannot remove a member from the group of tenant a.
	missingRemove := client.Do(apiRequest(http.MethodDelete, fmt.Sprintf("/api/admin/user-groups/%d/members/%d", groupA2.ID, alice.ID), tenancytest.HostB, "Bearer "+tokenB, nil))
	missingRemove.AssertNotFound()

	// Tenant b's own group carries only its own members.
	bAdded := client.Do(apiRequest(http.MethodPost, fmt.Sprintf("/api/admin/user-groups/%d/members", groupB.ID), tenancytest.HostB, "Bearer "+tokenB, map[string]any{
		"user_id": bob.ID,
	}))
	bAdded.AssertOK()

	read := client.Do(apiRequest(http.MethodGet, fmt.Sprintf("/api/admin/user-groups/%d", groupB.ID), tenancytest.HostB, "Bearer "+tokenB, nil))
	read.AssertOK()

	envelope := read.JSON[groupEnvelope]()
	members, ok := envelope.Data["users"].([]any)
	if !ok {
		t.Fatalf("the group read carries no members list: %v", envelope.Data["users"])
	}
	if len(members) != 1 {
		t.Fatalf("tenant b's group carries %d members, want 1 (its own)", len(members))
	}
	member, _ := members[0].(map[string]any)
	if member["email"] != "bob@b.test" {
		t.Errorf("tenant b's group carries member %v, want only its own", member["email"])
	}
}