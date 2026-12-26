package auth_test

import (
	"context"
	"fmt"
	"net/http"
	"testing"

	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/auth"
	"app/compat"
	"app/models"
	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
)

// This file ports the user group read handler tests (task 101330): the
// group list (UserGroupsController@listGroups), the group tree
// (@listGroupsTree), the groups with their users (@listWithUsers) and the
// single group read (@getGroup) behind the admin user-groups routes. It
// covers the behaviour the PHP UserGroupApiTest asserts for these routes —
// the filtered, paginated and ordered list, the tree hierarchy, the members
// listing, the group details, the validation errors, the permission
// refusals — plus the two-tenant isolation test every new endpoint gets.
// The full 1:1 port of tests/API/Admin/UserGroupApiTest.php lands in task
// 101336.

// groupListEnvelope decodes the compat.Paginated body around the admin
// group list: the items under data, the paginator state under meta.
type groupListEnvelope struct {
	Success bool             `json:"success"`
	Message string           `json:"message"`
	Data    []map[string]any `json:"data"`
	Meta    map[string]any   `json:"meta"`
}

// groupEnvelope decodes the compat.OK body around one group.
type groupEnvelope struct {
	Success bool           `json:"success"`
	Message string         `json:"message"`
	Data    map[string]any `json:"data"`
}

// groupNames answers the name of every group the list envelope carries, in
// order.
func groupNames(list groupListEnvelope) []string {
	names := make([]string, 0, len(list.Data))
	for _, group := range list.Data {
		if name, ok := group["name"].(string); ok {
			names = append(names, name)
		}
	}

	return names
}

// attachGroupUser attaches the user to the group in tenant's context.
func attachGroupUser(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, group *auth.Group, user *models.User) {
	t.Helper()

	tenancyRun(t, client, tenant, func(ctx context.Context) error {
		return model.AttachTo(ctx, group, "users", user.ID)
	})
}

// issueTokenFor issues a plain login token for an existing user of tenant.
func issueTokenFor(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, user *models.User) string {
	t.Helper()

	return issueProfileToken(t, client, tenant, user)
}

// --- GET api/admin/user-groups -------------------------------------------------

// TestUserGroupsList ports UserGroupsController@listGroups: the admin
// lists the tenant's groups behind the pagination envelope, the search,
// parent_id, user_id and id parameters filter them, the per_page and page
// parameters paginate, the order_by and order parameters order them, a user
// without the group-list permission is refused, the list-self user sees
// only the groups it belongs to and the invalid parameters answer the 422.
func TestUserGroupsList(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	setupUserTokensTenant(t, client, &a)

	admin, adminToken := newUserTokenUser(t, client, a, "Admin", "admin@a.test")
	grantPolicyPermission(t, client, a, &admin, string(auth.PermissionUserGroupList))

	parentOne := createGroup(t, client, a, "C parent", true, nil)
	parentTwo := createGroup(t, client, a, "D parent", true, nil)
	childA := createGroup(t, client, a, "A child", false, &parentOne.ID)
	childB := createGroup(t, client, a, "B child", true, &parentTwo.ID)

	// The full list: every group of the tenant behind the pagination
	// envelope, the default per page, ordered by id ascending.
	res := client.Do(apiRequest(http.MethodGet, "/api/admin/user-groups", tenancytest.HostA, "Bearer "+adminToken, nil))
	res.AssertOK()

	list := res.JSON[groupListEnvelope]()
	if !list.Success {
		t.Errorf("the list's success = %v, want true", list.Success)
	}
	if list.Message != "Group list" {
		t.Errorf("the list's message = %q, want %q", list.Message, "Group list")
	}
	if len(list.Data) != 4 {
		t.Fatalf("the list carries %d groups, want 4", len(list.Data))
	}
	if list.Meta["total"] != float64(4) {
		t.Errorf("the list's meta.total = %v, want 4", list.Meta["total"])
	}
	if list.Data[0]["id"] != float64(parentOne.ID) {
		t.Errorf("the list's first group = %v, want the first parent", list.Data[0]["id"])
	}
	if list.Data[0]["registerable"] != true {
		t.Errorf("the first group's registerable = %v, want true", list.Data[0]["registerable"])
	}

	// The search filter: the groups whose name carries the text.
	searchRes := client.Do(apiRequest(http.MethodGet, "/api/admin/user-groups?search=child", tenancytest.HostA, "Bearer "+adminToken, nil))
	searchRes.AssertOK()

	searched := searchRes.JSON[groupListEnvelope]()
	if len(searched.Data) != 2 {
		t.Fatalf("the search-filtered list carries %d groups, want 2", len(searched.Data))
	}

	// The parent_id filter: the children of one parent.
	parentRes := client.Do(apiRequest(http.MethodGet, fmt.Sprintf("/api/admin/user-groups?parent_id=%d", parentOne.ID), tenancytest.HostA, "Bearer "+adminToken, nil))
	parentRes.AssertOK()

	filtered := parentRes.JSON[groupListEnvelope]()
	if len(filtered.Data) != 1 {
		t.Fatalf("the parent-filtered list carries %d groups, want 1", len(filtered.Data))
	}
	if filtered.Data[0]["name"] != "A child" {
		t.Errorf("the parent-filtered list carries %v, want A child", filtered.Data[0]["name"])
	}

	// The user_id filter: the groups one user belongs to.
	student, _ := newUserTokenUser(t, client, a, "Student", "student@a.test")
	attachGroupUser(t, client, a, &childB, &student)

	userRes := client.Do(apiRequest(http.MethodGet, fmt.Sprintf("/api/admin/user-groups?user_id=%d", student.ID), tenancytest.HostA, "Bearer "+adminToken, nil))
	userRes.AssertOK()

	byUser := userRes.JSON[groupListEnvelope]()
	if len(byUser.Data) != 1 {
		t.Fatalf("the user-filtered list carries %d groups, want 1", len(byUser.Data))
	}
	if byUser.Data[0]["name"] != "B child" {
		t.Errorf("the user-filtered list carries %v, want B child", byUser.Data[0]["name"])
	}

	// The id filter: the groups the ids name.
	idRes := client.Do(apiRequest(http.MethodGet, fmt.Sprintf("/api/admin/user-groups?id[]=%d&id[]=%d", childA.ID, childB.ID), tenancytest.HostA, "Bearer "+adminToken, nil))
	idRes.AssertOK()

	byID := idRes.JSON[groupListEnvelope]()
	if len(byID.Data) != 2 {
		t.Fatalf("the id-filtered list carries %d groups, want 2", len(byID.Data))
	}

	// The pagination: per_page and page.
	pageRes := client.Do(apiRequest(http.MethodGet, "/api/admin/user-groups?per_page=1&page=2", tenancytest.HostA, "Bearer "+adminToken, nil))
	pageRes.AssertOK()

	page := pageRes.JSON[groupListEnvelope]()
	if len(page.Data) != 1 {
		t.Errorf("the second page carries %d groups, want 1", len(page.Data))
	}
	if page.Meta["total"] != float64(4) {
		t.Errorf("the second page's meta.total = %v, want 4", page.Meta["total"])
	}
	if page.Meta["current_page"] != float64(2) {
		t.Errorf("the second page's meta.current_page = %v, want 2", page.Meta["current_page"])
	}

	// The order: order_by and order.
	orderRes := client.Do(apiRequest(http.MethodGet, "/api/admin/user-groups?order_by=name&order=ASC", tenancytest.HostA, "Bearer "+adminToken, nil))
	orderRes.AssertOK()

	ordered := orderRes.JSON[groupListEnvelope]()
	names := groupNames(ordered)
	want := []string{"A child", "B child", "C parent", "D parent"}
	if len(names) != len(want) {
		t.Fatalf("the ordered list carries %v, want %v", names, want)
	}
	for i := range want {
		if names[i] != want[i] {
			t.Errorf("the ordered list carries %v, want %v", names, want)

			break
		}
	}

	// The invalid parameters answer the 422 the PHP FormRequest does.
	badOrderRes := client.Do(apiRequest(http.MethodGet, "/api/admin/user-groups?order_by=bogus", tenancytest.HostA, "Bearer "+adminToken, nil))
	badOrderRes.AssertUnprocessable()

	badDirectionRes := client.Do(apiRequest(http.MethodGet, "/api/admin/user-groups?order=asc", tenancytest.HostA, "Bearer "+adminToken, nil))
	badDirectionRes.AssertUnprocessable()

	// A user without the group-list permissions is refused.
	studentToken := issueTokenFor(t, client, a, &student)
	denied := client.Do(apiRequest(http.MethodGet, "/api/admin/user-groups", tenancytest.HostA, "Bearer "+studentToken, nil))
	denied.AssertForbidden()

	// The list-self user sees only the groups it belongs to.
	selfOnly, selfToken := newUserTokenUser(t, client, a, "Self", "self@a.test")
	grantPolicyPermission(t, client, a, &selfOnly, string(auth.PermissionUserGroupListSelf))
	attachGroupUser(t, client, a, &childA, &selfOnly)

	selfRes := client.Do(apiRequest(http.MethodGet, "/api/admin/user-groups", tenancytest.HostA, "Bearer "+selfToken, nil))
	selfRes.AssertOK()

	selfList := selfRes.JSON[groupListEnvelope]()
	if len(selfList.Data) != 1 {
		t.Fatalf("the list-self user's list carries %d groups, want 1", len(selfList.Data))
	}
	if selfList.Data[0]["name"] != "A child" {
		t.Errorf("the list-self user's list carries %v, want A child", selfList.Data[0]["name"])
	}
}

// --- GET api/admin/user-groups/tree --------------------------------------------

// TestUserGroupsTree ports UserGroupsController@listGroupsTree: the admin
// lists the group tree — the root groups carry their subgroups, nested as
// deep as the hierarchy goes — and the list-self user sees only the groups
// it belongs to, its subgroups filtered the same way.
func TestUserGroupsTree(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	setupUserTokensTenant(t, client, &a)

	admin, adminToken := newUserTokenUser(t, client, a, "Admin", "admin@a.test")
	grantPolicyPermission(t, client, a, &admin, string(auth.PermissionUserGroupList))

	root := createGroup(t, client, a, "Root", false, nil)
	childOne := createGroup(t, client, a, "Child one", false, &root.ID)
	childTwo := createGroup(t, client, a, "Child two", false, &root.ID)
	grandChild := createGroup(t, client, a, "Grand child", false, &childOne.ID)
	other := createGroup(t, client, a, "Other root", false, nil)

	// The tree: the roots at the top level, the children nested under
	// their parent, the grandchildren under theirs.
	res := client.Do(apiRequest(http.MethodGet, "/api/admin/user-groups/tree", tenancytest.HostA, "Bearer "+adminToken, nil))
	res.AssertOK()

	tree := res.JSON[groupListEnvelope]()
	if tree.Message != "Group tree list" {
		t.Errorf("the tree's message = %q, want %q", tree.Message, "Group tree list")
	}
	if len(tree.Data) != 2 {
		t.Fatalf("the tree carries %d top-level groups, want 2 (the roots)", len(tree.Data))
	}

	var rootEntry map[string]any
	for _, entry := range tree.Data {
		if entry["name"] == "Root" {
			rootEntry = entry
		}
	}
	if rootEntry == nil {
		t.Fatalf("the tree carries no Root entry: %v", groupNames(tree))
	}

	subgroups, ok := rootEntry["subgroups"].([]any)
	if !ok || len(subgroups) != 2 {
		t.Fatalf("Root carries %v subgroups, want 2", rootEntry["subgroups"])
	}

	first, ok := subgroups[0].(map[string]any)
	if !ok || first["name"] != "Child one" {
		t.Fatalf("the first subgroup = %v, want Child one", subgroups[0])
	}

	second, ok := subgroups[1].(map[string]any)
	if !ok || second["name"] != childTwo.Name {
		t.Fatalf("the second subgroup = %v, want %s", subgroups[1], childTwo.Name)
	}

	nested, ok := first["subgroups"].([]any)
	if !ok || len(nested) != 1 {
		t.Fatalf("Child one carries %v subgroups, want 1", first["subgroups"])
	}
	if nested[0].(map[string]any)["name"] != "Grand child" {
		t.Errorf("the nested subgroup = %v, want Grand child", nested[0])
	}

	if rootEntry["name_with_breadcrumbs"] != "Root" {
		t.Errorf("Root's name_with_breadcrumbs = %v, want Root", rootEntry["name_with_breadcrumbs"])
	}

	// The breadcrumb of a nested group carries its ancestors' names.
	if nested[0].(map[string]any)["name_with_breadcrumbs"] != "Root. Child one. Grand child" {
		t.Errorf("the grandchild's name_with_breadcrumbs = %v, want %q",
			nested[0].(map[string]any)["name_with_breadcrumbs"], "Root. Child one. Grand child")
	}

	// The parent_id filter: the tree lists the groups the parameter names,
	// each with its own subgroups.
	filterRes := client.Do(apiRequest(http.MethodGet, fmt.Sprintf("/api/admin/user-groups/tree?parent_id=%d", root.ID), tenancytest.HostA, "Bearer "+adminToken, nil))
	filterRes.AssertOK()

	filtered := filterRes.JSON[groupListEnvelope]()
	if len(filtered.Data) != 2 {
		t.Fatalf("the filtered tree carries %d groups, want 2 (the children)", len(filtered.Data))
	}

	// The list-self user: only the groups it belongs to, the subgroups
	// filtered to the groups it belongs to as well.
	selfOnly, selfToken := newUserTokenUser(t, client, a, "Self", "self@a.test")
	grantPolicyPermission(t, client, a, &selfOnly, string(auth.PermissionUserGroupListSelf))
	attachGroupUser(t, client, a, &childOne, &selfOnly)
	attachGroupUser(t, client, a, &grandChild, &selfOnly)

	selfRes := client.Do(apiRequest(http.MethodGet, "/api/admin/user-groups/tree", tenancytest.HostA, "Bearer "+selfToken, nil))
	selfRes.AssertOK()

	selfTree := selfRes.JSON[groupListEnvelope]()
	if len(selfTree.Data) != 2 {
		t.Fatalf("the list-self tree carries %d top-level groups, want 2 (Child one and Grand child)", len(selfTree.Data))
	}

	for _, entry := range selfTree.Data {
		if entry["name"] == "Child one" {
			subs, ok := entry["subgroups"].([]any)
			if !ok || len(subs) != 1 {
				t.Fatalf("Child one carries %v subgroups, want 1", entry["subgroups"])
			}
			if subs[0].(map[string]any)["name"] != "Grand child" {
				t.Errorf("the nested subgroup = %v, want Grand child", subs[0])
			}
		}
	}

	// The soft-deleted group stays out of the tree.
	tenancyRun(t, client, a, func(ctx context.Context) error {
		return compat.SoftDelete(ctx, &other)
	})

	softRes := client.Do(apiRequest(http.MethodGet, "/api/admin/user-groups/tree", tenancytest.HostA, "Bearer "+adminToken, nil))
	softRes.AssertOK()

	softTree := softRes.JSON[groupListEnvelope]()
	for _, entry := range softTree.Data {
		if entry["name"] == "Other root" {
			t.Errorf("the tree carries the soft-deleted Other root")
		}
	}
}

// --- GET api/admin/user-groups/users -------------------------------------------

// TestUserGroupsWithUsers ports UserGroupsController@listWithUsers: the
// admin lists the groups with their members — the users_count and the
// users of every group — and the id parameter filters them.
func TestUserGroupsWithUsers(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	setupUserTokensTenant(t, client, &a)

	admin, adminToken := newUserTokenUser(t, client, a, "Admin", "admin@a.test")
	grantPolicyPermission(t, client, a, &admin, string(auth.PermissionUserGroupList))

	groupOne := createGroup(t, client, a, "Group one", false, nil)
	groupTwo := createGroup(t, client, a, "Group two", false, nil)

	userOne, _ := newUserTokenUser(t, client, a, "User one", "one@a.test")
	userTwo, _ := newUserTokenUser(t, client, a, "User two", "two@a.test")
	attachGroupUser(t, client, a, &groupOne, &userOne)
	attachGroupUser(t, client, a, &groupOne, &userTwo)
	attachGroupUser(t, client, a, &groupTwo, &userOne)

	// The full list: every group with its members.
	res := client.Do(apiRequest(http.MethodGet, "/api/admin/user-groups/users", tenancytest.HostA, "Bearer "+adminToken, nil))
	res.AssertOK()

	list := res.JSON[groupListEnvelope]()
	if len(list.Data) != 2 {
		t.Fatalf("the list carries %d groups, want 2", len(list.Data))
	}
	if list.Data[0]["users_count"] != float64(2) {
		t.Errorf("the first group's users_count = %v, want 2", list.Data[0]["users_count"])
	}

	users, ok := list.Data[0]["users"].([]any)
	if !ok || len(users) != 2 {
		t.Fatalf("the first group carries %v users, want 2", list.Data[0]["users"])
	}

	memberEmails := make(map[string]bool, len(users))
	for _, member := range users {
		if email, ok := member.(map[string]any)["email"].(string); ok {
			memberEmails[email] = true
		}
	}
	if !memberEmails[*userOne.Email] || !memberEmails[*userTwo.Email] || len(memberEmails) != 2 {
		t.Errorf("the first group's members = %v, want [%s %s]", memberEmails, *userOne.Email, *userTwo.Email)
	}

	if list.Data[1]["users_count"] != float64(1) {
		t.Errorf("the second group's users_count = %v, want 1", list.Data[1]["users_count"])
	}

	// The id filter: the group the id names.
	idRes := client.Do(apiRequest(http.MethodGet, fmt.Sprintf("/api/admin/user-groups/users?id[]=%d", groupTwo.ID), tenancytest.HostA, "Bearer "+adminToken, nil))
	idRes.AssertOK()

	filtered := idRes.JSON[groupListEnvelope]()
	if len(filtered.Data) != 1 {
		t.Fatalf("the id-filtered list carries %d groups, want 1", len(filtered.Data))
	}
	if filtered.Data[0]["name"] != "Group two" {
		t.Errorf("the id-filtered list carries %v, want Group two", filtered.Data[0]["name"])
	}
}

// --- GET api/admin/user-groups/{id} --------------------------------------------

// TestUserGroupGet ports UserGroupsController@getGroup: the admin reads one
// group with its members behind the success envelope, a missing or
// soft-deleted group answers the 404 the PHP findOrFail does, a user
// without the read permission is refused and the read-self user reads the
// group only when it belongs to it.
func TestUserGroupGet(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	setupUserTokensTenant(t, client, &a)

	admin, adminToken := newUserTokenUser(t, client, a, "Admin", "admin@a.test")
	grantPolicyPermission(t, client, a, &admin, string(auth.PermissionUserGroupRead))

	parent := createGroup(t, client, a, "Parent", false, nil)
	group := createGroup(t, client, a, "Group", false, &parent.ID)

	member, _ := newUserTokenUser(t, client, a, "Member", "member@a.test")
	attachGroupUser(t, client, a, &group, &member)

	// The group read: the detailed resource with the members.
	res := client.Do(apiRequest(http.MethodGet, fmt.Sprintf("/api/admin/user-groups/%d", group.ID), tenancytest.HostA, "Bearer "+adminToken, nil))
	res.AssertOK()

	envelope := res.JSON[groupEnvelope]()
	if !envelope.Success {
		t.Errorf("the read's success = %v, want true", envelope.Success)
	}
	if envelope.Message != "Group details" {
		t.Errorf("the read's message = %q, want %q", envelope.Message, "Group details")
	}
	if envelope.Data["name"] != "Group" {
		t.Errorf("the read carries %v, want the group", envelope.Data["name"])
	}
	if envelope.Data["users_count"] != float64(1) {
		t.Errorf("the read's users_count = %v, want 1", envelope.Data["users_count"])
	}
	if envelope.Data["name_with_breadcrumbs"] != "Parent. Group" {
		t.Errorf("the read's name_with_breadcrumbs = %v, want %q",
			envelope.Data["name_with_breadcrumbs"], "Parent. Group")
	}

	users, ok := envelope.Data["users"].([]any)
	if !ok || len(users) != 1 {
		t.Fatalf("the read carries %v users, want 1", envelope.Data["users"])
	}
	if users[0].(map[string]any)["email"] != *member.Email {
		t.Errorf("the member = %v, want the member user", users[0].(map[string]any)["email"])
	}

	// A missing group answers the 404 the PHP findOrFail does.
	missing := client.Do(apiRequest(http.MethodGet, "/api/admin/user-groups/999999", tenancytest.HostA, "Bearer "+adminToken, nil))
	missing.AssertNotFound()

	// A user without the read permissions is refused. The PHP
	// AbstractGroupIdInRouteRequest::getGroupFromRoute resolves the route
	// group before the Gate check, so the refused read carries a group
	// that exists.
	student, _ := newUserTokenUser(t, client, a, "Student", "student@a.test")
	studentToken := issueTokenFor(t, client, a, &student)
	denied := client.Do(apiRequest(http.MethodGet, fmt.Sprintf("/api/admin/user-groups/%d", parent.ID), tenancytest.HostA, "Bearer "+studentToken, nil))
	denied.AssertForbidden()

	// The read-self user reads the group it belongs to and is refused the
	// one it does not.
	selfOnly, selfToken := newUserTokenUser(t, client, a, "Self", "self@a.test")
	grantPolicyPermission(t, client, a, &selfOnly, string(auth.PermissionUserGroupReadSelf))
	attachGroupUser(t, client, a, &group, &selfOnly)

	own := client.Do(apiRequest(http.MethodGet, fmt.Sprintf("/api/admin/user-groups/%d", group.ID), tenancytest.HostA, "Bearer "+selfToken, nil))
	own.AssertOK()

	stranger, _ := newUserTokenUser(t, client, a, "Stranger", "stranger@a.test")
	grantPolicyPermission(t, client, a, &stranger, string(auth.PermissionUserGroupReadSelf))
	strangerToken := issueTokenFor(t, client, a, &stranger)

	notOwn := client.Do(apiRequest(http.MethodGet, fmt.Sprintf("/api/admin/user-groups/%d", parent.ID), tenancytest.HostA, "Bearer "+strangerToken, nil))
	notOwn.AssertForbidden()

	// The soft-deleted group answers the 404: the PHP findOrFail carries
	// the SoftDeletes scope, so a deleted group is a missing group, and
	// the route resolves it before the Gate check runs.
	tenancyRun(t, client, a, func(ctx context.Context) error {
		return compat.SoftDelete(ctx, &group)
	})

	deleted := client.Do(apiRequest(http.MethodGet, fmt.Sprintf("/api/admin/user-groups/%d", group.ID), tenancytest.HostA, "Bearer "+adminToken, nil))
	deleted.AssertNotFound()
}

// --- tenant isolation ----------------------------------------------------------

// TestUserGroupReadHandlersAreInvisibleAcrossTenants proves the tenant
// isolation the user group read endpoints carry: the groups of tenant a are
// invisible to tenant b — tenant b's list carries only its own groups, its
// tree only its own roots and reading tenant a's group id answers the 404.
func TestUserGroupReadHandlersAreInvisibleAcrossTenants(t *testing.T) {
	client := tests.New(t)
	a, b := tenancytest.TwoTenants(t, client)
	setupUserTokensTenant(t, client, &a)
	setupUserTokensTenant(t, client, &b)

	adminA, _ := newUserTokenUser(t, client, a, "Admin", "admin@a.test")
	grantPolicyPermission(t, client, a, &adminA, string(auth.PermissionUserGroupList))
	grantPolicyPermission(t, client, a, &adminA, string(auth.PermissionUserGroupRead))

	groupA := createGroup(t, client, a, "Group a", false, nil)
	childA := createGroup(t, client, a, "Child a", false, &groupA.ID)

	adminB, tokenB := newUserTokenUser(t, client, b, "Admin", "admin@b.test")
	grantPolicyPermission(t, client, b, &adminB, string(auth.PermissionUserGroupList))
	grantPolicyPermission(t, client, b, &adminB, string(auth.PermissionUserGroupRead))

	createGroup(t, client, b, "Group b", false, nil)

	// Tenant b's list carries only its own groups.
	res := client.Do(apiRequest(http.MethodGet, "/api/admin/user-groups", tenancytest.HostB, "Bearer "+tokenB, nil))
	res.AssertOK()

	list := res.JSON[groupListEnvelope]()
	if len(list.Data) != 1 {
		t.Fatalf("tenant b's list carries %d groups, want 1 (its own)", len(list.Data))
	}
	if list.Data[0]["name"] != "Group b" {
		t.Errorf("tenant b's list carries %v, want only its own group", list.Data[0]["name"])
	}

	// Tenant b's tree carries only its own roots.
	treeRes := client.Do(apiRequest(http.MethodGet, "/api/admin/user-groups/tree", tenancytest.HostB, "Bearer "+tokenB, nil))
	treeRes.AssertOK()

	tree := treeRes.JSON[groupListEnvelope]()
	if len(tree.Data) != 1 {
		t.Fatalf("tenant b's tree carries %d groups, want 1 (its own root)", len(tree.Data))
	}
	if tree.Data[0]["name"] != "Group b" {
		t.Errorf("tenant b's tree carries %v, want only its own root", tree.Data[0]["name"])
	}

	// Tenant b's members list carries only its own groups.
	usersRes := client.Do(apiRequest(http.MethodGet, "/api/admin/user-groups/users", tenancytest.HostB, "Bearer "+tokenB, nil))
	usersRes.AssertOK()

	withUsers := usersRes.JSON[groupListEnvelope]()
	if len(withUsers.Data) != 1 {
		t.Fatalf("tenant b's members list carries %d groups, want 1", len(withUsers.Data))
	}

	// Tenant b cannot read the groups of tenant a.
	missing := client.Do(apiRequest(http.MethodGet, fmt.Sprintf("/api/admin/user-groups/%d", childA.ID), tenancytest.HostB, "Bearer "+tokenB, nil))
	missing.AssertNotFound()
}