package auth_test

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/eventtest"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/auth"
	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
)

// This file ports the auth package's admin user group API tests 1:1 (task
// 101336): every one of the 17 test methods of
// api/packages/auth/tests/API/Admin/UserGroupApiTest.php as a Go test with
// the same name and the same assertions, against the admin user-groups
// routes the handlers_user_groups_read.go, handlers_user_groups_write.go
// and handlers_user_groups_members.go files serve.
//
// The PHP tests run through the Laravel HTTP kernel with the
// WithoutMiddleware trait, which bypasses authentication; the Go port
// carries no such trait, so every request carries an explicit bearer token
// for a user holding the permission the route's policy checks (the PHP
// tests grant the permissions through their admin, tutor and student
// roles). The Group factory's random name and registerable flag become the
// explicit values the createGroup helper carries. See
// port/packages/auth/deviations.md for the deviations.

// --- helpers -------------------------------------------------------------------

// setGroupCreatedAt writes the group's created_at column, the way the PHP
// test's factory created_at state does.
func setGroupCreatedAt(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, groupID int64, createdAt time.Time) {
	t.Helper()

	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		_, err := db.Exec(ctx, "update groups set created_at = ? where id = ?", createdAt, groupID)

		return err
	}); err != nil {
		t.Fatalf("setting the created_at of group %d: %v", groupID, err)
	}
}

// portUcfirst capitalises the first letter, the PHP ucfirst the tree
// breadcrumb assertion carries.
func portUcfirst(s string) string {
	if s == "" {
		return s
	}

	return strings.ToUpper(s[:1]) + s[1:]
}

// listGroupsQuery gets the admin group list on host with the query string
// and the bearer token and answers the decoded pagination envelope.
func listGroupsQuery(t *testing.T, client *laraveltest.Client, host, token, query string) groupListEnvelope {
	t.Helper()

	res := client.Do(apiRequest(http.MethodGet, "/api/admin/user-groups"+query, host, "Bearer "+token, nil))
	res.AssertOK()

	return res.JSON[groupListEnvelope]()
}

// --- 1. testGetGroup -------------------------------------------------------------

// TestGetGroup ports UserGroupApiTest::testGetGroup: the admin reads one
// group behind the success envelope carrying the group's id, name and
// users_count, and the group's members carry the member's id and first
// name.
func TestGetGroup(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	setupUserTokensTenant(t, client, &a)

	admin, adminToken := newUserTokenUser(t, client, a, "Admin", "admin@a.test")
	grantPolicyPermission(t, client, a, &admin, string(auth.PermissionUserGroupRead))

	student := newUserWithRole(t, client, a, "Student", "student@a.test", "student")
	group := createGroup(t, client, a, "Group", false, nil)
	attachGroupUser(t, client, a, &group, &student)

	res := client.Do(apiRequest(http.MethodGet, fmt.Sprintf("/api/admin/user-groups/%d", group.ID), tenancytest.HostA, "Bearer "+adminToken, nil))
	res.AssertOK()

	envelope := res.JSON[groupEnvelope]()
	if envelope.Data["id"] != float64(group.ID) {
		t.Errorf("the read group's id = %v, want %d", envelope.Data["id"], group.ID)
	}
	if envelope.Data["name"] != group.Name {
		t.Errorf("the read group's name = %v, want %s", envelope.Data["name"], group.Name)
	}
	if envelope.Data["users_count"] != float64(1) {
		t.Errorf("the read group's users_count = %v, want 1", envelope.Data["users_count"])
	}

	users, ok := envelope.Data["users"].([]any)
	if !ok || len(users) != 1 {
		t.Fatalf("the read group carries %v users, want 1", envelope.Data["users"])
	}

	member, _ := users[0].(map[string]any)
	if member["id"] != float64(student.ID) {
		t.Errorf("the member's id = %v, want %d", member["id"], student.ID)
	}
	if member["first_name"] != "Student" {
		t.Errorf("the member's first_name = %v, want Student", member["first_name"])
	}
}

// --- 2. testListGroups -----------------------------------------------------------

// TestListGroups ports UserGroupApiTest::testListGroups: the admin lists
// the tenant's groups; the list carries at least the five the test creates.
func TestListGroups(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	setupUserTokensTenant(t, client, &a)

	admin, adminToken := newUserTokenUser(t, client, a, "Admin", "admin@a.test")
	grantPolicyPermission(t, client, a, &admin, string(auth.PermissionUserGroupList))

	for i := 0; i < 5; i++ {
		createGroup(t, client, a, fmt.Sprintf("Group %d", i), false, nil)
	}

	list := listGroupsQuery(t, client, tenancytest.HostA, adminToken, "")
	if len(list.Data) < 5 {
		t.Errorf("the list carries %d groups, want at least 5", len(list.Data))
	}
}

// --- 3. testListGroupsWithSorts ---------------------------------------------------

// TestListGroupsWithSorts ports UserGroupApiTest::testListGroupsWithSorts:
// the admin orders the group list by created_at, name, id, registerable and
// parent_name in both directions, and the search parameter narrows the list
// before the order applies. The four groups carry the PHP test's names,
// registerable flags, parents and created_at values.
func TestListGroupsWithSorts(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	setupUserTokensTenant(t, client, &a)

	admin, adminToken := newUserTokenUser(t, client, a, "Admin", "admin@a.test")
	grantPolicyPermission(t, client, a, &admin, string(auth.PermissionUserGroupList))

	now := time.Now()

	parentOne := createGroup(t, client, a, "C parent", true, nil)
	parentTwo := createGroup(t, client, a, "D parent", true, nil)
	childA := createGroup(t, client, a, "A child", false, &parentOne.ID)
	childB := createGroup(t, client, a, "B child", true, &parentTwo.ID)

	setGroupCreatedAt(t, client, a, parentOne.ID, now.AddDate(0, 0, -3))
	setGroupCreatedAt(t, client, a, parentTwo.ID, now.AddDate(0, 0, -2))
	setGroupCreatedAt(t, client, a, childA.ID, now.AddDate(0, 0, -1))
	setGroupCreatedAt(t, client, a, childB.ID, now)

	// The created_at order, both directions.
	asc := listGroupsQuery(t, client, tenancytest.HostA, adminToken, "?order_by=created_at&order=ASC")
	wantAscIDs := []int64{parentOne.ID, parentTwo.ID, childA.ID, childB.ID}
	assertGroupIDOrder(t, asc, wantAscIDs)

	desc := listGroupsQuery(t, client, tenancytest.HostA, adminToken, "?order_by=created_at&order=DESC")
	assertGroupIDOrder(t, desc, []int64{childB.ID, childA.ID, parentTwo.ID, parentOne.ID})

	// The name order, both directions.
	asc = listGroupsQuery(t, client, tenancytest.HostA, adminToken, "?order_by=name&order=ASC")
	assertGroupNameOrder(t, asc, []string{"A child", "B child", "C parent", "D parent"})

	desc = listGroupsQuery(t, client, tenancytest.HostA, adminToken, "?order_by=name&order=DESC")
	assertGroupNameOrder(t, desc, []string{"D parent", "C parent", "B child", "A child"})

	// The id order, both directions: the creation order.
	asc = listGroupsQuery(t, client, tenancytest.HostA, adminToken, "?order_by=id&order=ASC")
	assertGroupNameOrder(t, asc, []string{"C parent", "D parent", "A child", "B child"})

	desc = listGroupsQuery(t, client, tenancytest.HostA, adminToken, "?order_by=id&order=DESC")
	assertGroupNameOrder(t, desc, []string{"B child", "A child", "D parent", "C parent"})

	// The search narrows to the children, then the registerable order:
	// B child (true) before A child (false) descending, the reverse
	// ascending.
	searched := listGroupsQuery(t, client, tenancytest.HostA, adminToken, "?search=child&order_by=registerable&order=DESC")
	assertGroupNameOrder(t, searched, []string{"B child", "A child"})

	searched = listGroupsQuery(t, client, tenancytest.HostA, adminToken, "?search=child&order_by=registerable&order=ASC")
	assertGroupNameOrder(t, searched, []string{"A child", "B child"})

	// The parent_name order: A child's parent (C parent) before B child's
	// (D parent) ascending, the reverse descending.
	searched = listGroupsQuery(t, client, tenancytest.HostA, adminToken, "?search=child&order_by=parent_name&order=ASC")
	assertGroupNameOrder(t, searched, []string{"A child", "B child"})

	searched = listGroupsQuery(t, client, tenancytest.HostA, adminToken, "?search=child&order_by=parent_name&order=DESC")
	assertGroupNameOrder(t, searched, []string{"B child", "A child"})
}

// assertGroupIDOrder asserts the list carries the given group ids, in order.
func assertGroupIDOrder(t *testing.T, list groupListEnvelope, want []int64) {
	t.Helper()

	if len(list.Data) != len(want) {
		t.Fatalf("the list carries %d groups, want %d", len(list.Data), len(want))
	}

	for i := range want {
		id, _ := list.Data[i]["id"].(float64)
		if int64(id) != want[i] {
			t.Errorf("the list's group %d = %v, want %d", i, list.Data[i]["id"], want[i])
		}
	}
}

// assertGroupNameOrder asserts the list carries the given group names, in
// order.
func assertGroupNameOrder(t *testing.T, list groupListEnvelope, want []string) {
	t.Helper()

	names := groupNames(list)
	if len(names) != len(want) {
		t.Fatalf("the list carries %v, want %v", names, want)
	}

	for i := range want {
		if names[i] != want[i] {
			t.Errorf("the list carries %v, want %v", names, want)

			break
		}
	}
}

// --- 4. testListSelfGroups --------------------------------------------------------

// TestListSelfGroups ports UserGroupApiTest::testListSelfGroups: the tutor
// holding the user-group_list_self permission lists only the groups it
// belongs to — the two it is a member of — and not the third.
func TestListSelfGroups(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	setupUserTokensTenant(t, client, &a)

	instructor := newUserWithRole(t, client, a, "Instructor", "instructor@a.test", "tutor")
	grantPolicyPermission(t, client, a, &instructor, string(auth.PermissionUserGroupListSelf))
	token := issueTokenFor(t, client, a, &instructor)

	group1 := createGroup(t, client, a, "Group one", false, nil)
	group2 := createGroup(t, client, a, "Group two", false, nil)
	group3 := createGroup(t, client, a, "Group three", false, nil)
	attachGroupUser(t, client, a, &group2, &instructor)
	attachGroupUser(t, client, a, &group3, &instructor)

	list := listGroupsQuery(t, client, tenancytest.HostA, token, "")
	if len(list.Data) != 2 {
		t.Fatalf("the list-self user's list carries %d groups, want 2", len(list.Data))
	}
	if list.Data[0]["id"] != float64(group2.ID) || list.Data[0]["name"] != group2.Name {
		t.Errorf("the first entry = %v, want the group %d", list.Data[0], group2.ID)
	}
	if list.Data[1]["id"] != float64(group3.ID) || list.Data[1]["name"] != group3.Name {
		t.Errorf("the second entry = %v, want the group %d", list.Data[1], group3.ID)
	}
	for _, entry := range list.Data {
		if entry["id"] == float64(group1.ID) {
			t.Errorf("the list-self user's list carries the group %d it does not belong to", group1.ID)
		}
	}
}

// --- 5. testSearchGroups ----------------------------------------------------------

// TestSearchGroups ports UserGroupApiTest::testSearchGroups: the search
// parameter narrows the list to the group whose name carries the text.
func TestSearchGroups(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	setupUserTokensTenant(t, client, &a)

	admin, adminToken := newUserTokenUser(t, client, a, "Admin", "admin@a.test")
	grantPolicyPermission(t, client, a, &admin, string(auth.PermissionUserGroupList))

	for i := 0; i < 4; i++ {
		createGroup(t, client, a, fmt.Sprintf("Group %d", i), false, nil)
	}
	group := createGroup(t, client, a, "asdfasdf", false, nil)

	list := listGroupsQuery(t, client, tenancytest.HostA, adminToken, "?search=asdfasdf")
	if len(list.Data) != 1 {
		t.Fatalf("the search-filtered list carries %d groups, want 1", len(list.Data))
	}
	if list.Data[0]["id"] != float64(group.ID) || list.Data[0]["name"] != group.Name {
		t.Errorf("the search-filtered list carries %v, want the group %d", list.Data[0], group.ID)
	}
}

// --- 6. testSearchGroupsWithParents ----------------------------------------------

// TestSearchGroupsWithParents ports
// UserGroupApiTest::testSearchGroupsWithParents: the search matches the
// breadcrumb full names — a search for an ancestor's breadcrumb path
// answers that group and its descendants, and a search for a name fragment
// answers every group whose name or breadcrumb carries it.
func TestSearchGroupsWithParents(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	setupUserTokensTenant(t, client, &a)

	admin, adminToken := newUserTokenUser(t, client, a, "Admin", "admin@a.test")
	grantPolicyPermission(t, client, a, &admin, string(auth.PermissionUserGroupList))

	parent := createGroup(t, client, a, "Parent group", false, nil)
	child1 := createGroup(t, client, a, "Child 1", false, &parent.ID)
	child2 := createGroup(t, client, a, "Child 2", false, &parent.ID)
	subChild11 := createGroup(t, client, a, "Subchild 1-1", false, &child1.ID)
	subChild12 := createGroup(t, client, a, "Subchild 1-2", false, &child1.ID)
	subChild21 := createGroup(t, client, a, "Subchild 2-1", false, &child2.ID)
	createGroup(t, client, a, "Subchild 2-2", false, &child2.ID)

	// The breadcrumb path search: the group and its descendants.
	list := listGroupsQuery(t, client, tenancytest.HostA, adminToken, "?search="+url.QueryEscape("Parent group. Child 1"))
	if len(list.Data) != 3 {
		t.Fatalf("the breadcrumb search carries %d groups, want 3", len(list.Data))
	}
	assertContainsGroup(t, list, child1.ID)
	assertContainsGroup(t, list, subChild11.ID)
	assertContainsGroup(t, list, subChild12.ID)

	// The deep breadcrumb path search: the one group.
	list = listGroupsQuery(t, client, tenancytest.HostA, adminToken, "?search="+url.QueryEscape("Parent group. Child 1. Subchild 1-2"))
	if len(list.Data) != 1 {
		t.Fatalf("the deep breadcrumb search carries %d groups, want 1", len(list.Data))
	}
	assertContainsGroup(t, list, subChild12.ID)

	list = listGroupsQuery(t, client, tenancytest.HostA, adminToken, "?search="+url.QueryEscape("Parent group. Child 2. Subchild 2-1"))
	if len(list.Data) != 1 {
		t.Fatalf("the deep breadcrumb search carries %d groups, want 1", len(list.Data))
	}
	assertContainsGroup(t, list, subChild21.ID)

	// The name fragment search: every group whose name carries "child",
	// the parent (whose name does not) staying out.
	list = listGroupsQuery(t, client, tenancytest.HostA, adminToken, "?search=child")
	if len(list.Data) != 6 {
		t.Fatalf("the name search carries %d groups, want 6", len(list.Data))
	}
	for _, entry := range list.Data {
		if entry["id"] == float64(parent.ID) {
			t.Errorf("the name search carries the parent %v, want it out", entry["name"])
		}
	}
}

// assertContainsGroup reports the list carries the group with the id, by
// failing the test when it does not.
func assertContainsGroup(t *testing.T, list groupListEnvelope, id int64) {
	t.Helper()

	for _, entry := range list.Data {
		if entryID, _ := entry["id"].(float64); int64(entryID) == id {
			return
		}
	}

	t.Errorf("the list carries no group %d: %v", id, groupNames(list))
}

// --- 7. testFilterListGroupsByUserId ---------------------------------------------

// TestFilterListGroupsByUserId ports
// UserGroupApiTest::testFilterListGroupsByUserId: the user_id parameter
// narrows the list to the groups the named user belongs to.
func TestFilterListGroupsByUserId(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	setupUserTokensTenant(t, client, &a)

	admin, adminToken := newUserTokenUser(t, client, a, "Admin", "admin@a.test")
	grantPolicyPermission(t, client, a, &admin, string(auth.PermissionUserGroupList))

	for i := 0; i < 5; i++ {
		createGroup(t, client, a, fmt.Sprintf("Group %d", i), false, nil)
	}

	student := newUserWithRole(t, client, a, "Student", "student@a.test", "student")
	studentGroup := createGroup(t, client, a, "Student group", false, nil)
	attachGroupUser(t, client, a, &studentGroup, &student)

	list := listGroupsQuery(t, client, tenancytest.HostA, adminToken, fmt.Sprintf("?user_id=%d", student.ID))
	if len(list.Data) != 1 {
		t.Fatalf("the user-filtered list carries %d groups, want 1", len(list.Data))
	}
	if list.Data[0]["id"] != float64(studentGroup.ID) {
		t.Errorf("the user-filtered list carries %v, want the group %d", list.Data[0]["id"], studentGroup.ID)
	}
}

// --- 8. testListTree --------------------------------------------------------------

// TestListTree ports UserGroupApiTest::testListTree: the admin reads the
// group tree — the root groups at the top level, each carrying its
// subgroups — with the per_page=-1 parameter answering the whole tree. The
// hundred child groups nest under the Parent root, and the first child's
// breadcrumb carries the parent's name.
func TestListTree(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	setupUserTokensTenant(t, client, &a)

	admin, adminToken := newUserTokenUser(t, client, a, "Admin", "admin@a.test")
	grantPolicyPermission(t, client, a, &admin, string(auth.PermissionUserGroupList))

	parent := createGroup(t, client, a, "Parent", false, nil)

	var firstChildName string
	for i := 0; i < 100; i++ {
		name := fmt.Sprintf("group%d", i)
		if i == 0 {
			firstChildName = name
		}

		createGroup(t, client, a, name, false, &parent.ID)
	}

	res := client.Do(apiRequest(http.MethodGet, "/api/admin/user-groups/tree?per_page=-1", tenancytest.HostA, "Bearer "+adminToken, nil))
	res.AssertOK()

	tree := res.JSON[groupListEnvelope]()

	// The tree carries one root: the Parent group (every other group has
	// a parent).
	if len(tree.Data) != 1 {
		t.Fatalf("the tree carries %d root groups, want 1", len(tree.Data))
	}

	var parentEntry map[string]any
	for _, entry := range tree.Data {
		if entry["name"] == "Parent" {
			parentEntry = entry
		}
	}
	if parentEntry == nil {
		t.Fatalf("the tree carries no Parent entry: %v", groupNames(tree))
	}

	subgroups, ok := parentEntry["subgroups"].([]any)
	if !ok || len(subgroups) != 100 {
		t.Fatalf("Parent carries %v subgroups, want 100", parentEntry["subgroups"])
	}

	// The first child's breadcrumb carries the parent's name and the
	// capitalised child name, the PHP 'Parent. ' . ucfirst(...) assertion.
	first, ok := subgroups[0].(map[string]any)
	if !ok {
		t.Fatalf("the first subgroup = %v, want a group", subgroups[0])
	}
	if first["name_with_breadcrumbs"] != "Parent. "+portUcfirst(firstChildName) {
		t.Errorf("the first child's breadcrumb = %v, want %q",
			first["name_with_breadcrumbs"], "Parent. "+portUcfirst(firstChildName))
	}
}

// --- 9. testListSelfGroupTree -----------------------------------------------------

// TestListSelfGroupTree ports UserGroupApiTest::testListSelfGroupTree: the
// tutor holding the user-group_list_self permission reads the group tree —
// only the groups it belongs to, its subgroups filtered the same way. The
// Parent1 root and its four member children appear; the Parent2 root and
// its two non-member children stay out.
//
// The PHP test's bare assertJsonCount(4) counts the envelope's top-level
// keys (success, data, meta, message); the port asserts the same.
func TestListSelfGroupTree(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	setupUserTokensTenant(t, client, &a)

	instructor := newUserWithRole(t, client, a, "Instructor", "instructor@a.test", "tutor")
	grantPolicyPermission(t, client, a, &instructor, string(auth.PermissionUserGroupListSelf))
	token := issueTokenFor(t, client, a, &instructor)

	// Parent1 and its four children, every one a member of the tutor.
	group1 := createGroup(t, client, a, "Parent1", false, nil)
	attachGroupUser(t, client, a, &group1, &instructor)
	for i := 0; i < 4; i++ {
		child := createGroup(t, client, a, fmt.Sprintf("Child 1-%d", i), false, &group1.ID)
		attachGroupUser(t, client, a, &child, &instructor)
	}

	// Parent2 and its two children, none of them members.
	group2 := createGroup(t, client, a, "Parent2", false, nil)
	for i := 0; i < 2; i++ {
		createGroup(t, client, a, fmt.Sprintf("Child 2-%d", i), false, &group2.ID)
	}

	res := client.Do(apiRequest(http.MethodGet, "/api/admin/user-groups/tree", tenancytest.HostA, "Bearer "+token, nil))
	res.AssertOK()

	// The PHP assertJsonCount(4): the envelope carries its four top-level
	// keys.
	body := res.JSON[map[string]any]()
	if len(body) != 4 {
		t.Errorf("the envelope carries %d top-level keys, want 4", len(body))
	}

	tree := res.JSON[groupListEnvelope]()

	var group1Entry map[string]any
	var group2Entry map[string]any
	for _, entry := range tree.Data {
		id, _ := entry["id"].(float64)
		if int64(id) == group1.ID {
			group1Entry = entry
		}
		if int64(id) == group2.ID {
			group2Entry = entry
		}
	}

	if group1Entry == nil {
		t.Fatalf("the tree carries no Parent1 entry: %v", groupNames(tree))
	}

	subgroups, ok := group1Entry["subgroups"].([]any)
	if !ok || len(subgroups) != 4 {
		t.Fatalf("Parent1 carries %v subgroups, want 4", group1Entry["subgroups"])
	}

	if group2Entry != nil {
		t.Errorf("the tree carries the Parent2 entry the tutor does not belong to")
	}
}

// --- 10. testSearchTree -----------------------------------------------------------

// TestSearchTree ports UserGroupApiTest::testSearchTree: the tree's
// parent_id parameter lists the named parent's children, each as a
// top-level entry.
func TestSearchTree(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	setupUserTokensTenant(t, client, &a)

	admin, adminToken := newUserTokenUser(t, client, a, "Admin", "admin@a.test")
	grantPolicyPermission(t, client, a, &admin, string(auth.PermissionUserGroupList))

	parent := createGroup(t, client, a, "Parent", false, nil)
	for i := 0; i < 4; i++ {
		createGroup(t, client, a, fmt.Sprintf("Child %d", i), false, &parent.ID)
	}

	res := client.Do(apiRequest(http.MethodGet, fmt.Sprintf("/api/admin/user-groups/tree?parent_id=%d", parent.ID), tenancytest.HostA, "Bearer "+adminToken, nil))
	res.AssertOK()

	tree := res.JSON[groupListEnvelope]()
	if len(tree.Data) != 4 {
		t.Fatalf("the filtered tree carries %d groups, want 4 (the children)", len(tree.Data))
	}
}

// --- 11. testCreateGroup ----------------------------------------------------------

// TestCreateGroup ports UserGroupApiTest::testCreateGroup: the admin
// creates a registerable group; the create answers the 201 and the group
// reads back with its name, registerable flag and a null parent.
func TestCreateGroup(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	setupUserTokensTenant(t, client, &a)

	admin, adminToken := newUserTokenUser(t, client, a, "Admin", "admin@a.test")
	grantPolicyPermission(t, client, a, &admin, string(auth.PermissionUserGroupCreate))
	grantPolicyPermission(t, client, a, &admin, string(auth.PermissionUserGroupRead))

	res := client.Do(apiRequest(http.MethodPost, "/api/admin/user-groups", tenancytest.HostA, "Bearer "+adminToken, map[string]any{
		"name":         "New group",
		"registerable": true,
	}))
	res.AssertCreated()

	idValue, ok := res.JSON[groupEnvelope]().Data["id"].(float64)
	if !ok {
		t.Fatalf("the created group's id = %v, want a number", res.JSON[groupEnvelope]().Data["id"])
	}

	get := client.Do(apiRequest(http.MethodGet, fmt.Sprintf("/api/admin/user-groups/%d", int64(idValue)), tenancytest.HostA, "Bearer "+adminToken, nil))
	get.AssertOK()

	envelope := get.JSON[groupEnvelope]()
	if envelope.Data["name"] != "New group" {
		t.Errorf("the read group's name = %v, want New group", envelope.Data["name"])
	}
	if envelope.Data["registerable"] != true {
		t.Errorf("the read group's registerable = %v, want true", envelope.Data["registerable"])
	}
	if envelope.Data["parent_id"] != nil {
		t.Errorf("the read group's parent_id = %v, want null", envelope.Data["parent_id"])
	}
}

// --- 12. testCreateGroupWithParent ------------------------------------------------

// TestCreateGroupWithParent ports
// UserGroupApiTest::testCreateGroupWithParent: the admin creates a group
// and then a second group under it; both read back with their name,
// registerable flag and the parent link.
func TestCreateGroupWithParent(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	setupUserTokensTenant(t, client, &a)

	admin, adminToken := newUserTokenUser(t, client, a, "Admin", "admin@a.test")
	grantPolicyPermission(t, client, a, &admin, string(auth.PermissionUserGroupCreate))
	grantPolicyPermission(t, client, a, &admin, string(auth.PermissionUserGroupRead))

	first := client.Do(apiRequest(http.MethodPost, "/api/admin/user-groups", tenancytest.HostA, "Bearer "+adminToken, map[string]any{
		"name":         "Parent group",
		"registerable": true,
	}))
	first.AssertCreated()

	idValue, ok := first.JSON[groupEnvelope]().Data["id"].(float64)
	if !ok {
		t.Fatalf("the first group's id = %v, want a number", first.JSON[groupEnvelope]().Data["id"])
	}
	parentID := int64(idValue)

	second := client.Do(apiRequest(http.MethodPost, "/api/admin/user-groups", tenancytest.HostA, "Bearer "+adminToken, map[string]any{
		"name":         "Child group",
		"registerable": true,
		"parent_id":    parentID,
	}))
	second.AssertCreated()

	id2Value, ok := second.JSON[groupEnvelope]().Data["id"].(float64)
	if !ok {
		t.Fatalf("the second group's id = %v, want a number", second.JSON[groupEnvelope]().Data["id"])
	}

	// The parent reads back unlinked.
	parentRes := client.Do(apiRequest(http.MethodGet, fmt.Sprintf("/api/admin/user-groups/%d", parentID), tenancytest.HostA, "Bearer "+adminToken, nil))
	parentRes.AssertOK()

	parentEnvelope := parentRes.JSON[groupEnvelope]()
	if parentEnvelope.Data["name"] != "Parent group" {
		t.Errorf("the parent's name = %v, want Parent group", parentEnvelope.Data["name"])
	}
	if parentEnvelope.Data["registerable"] != true {
		t.Errorf("the parent's registerable = %v, want true", parentEnvelope.Data["registerable"])
	}
	if parentEnvelope.Data["parent_id"] != nil {
		t.Errorf("the parent's parent_id = %v, want null", parentEnvelope.Data["parent_id"])
	}

	// The child reads back linked to its parent.
	childRes := client.Do(apiRequest(http.MethodGet, fmt.Sprintf("/api/admin/user-groups/%d", int64(id2Value)), tenancytest.HostA, "Bearer "+adminToken, nil))
	childRes.AssertOK()

	childEnvelope := childRes.JSON[groupEnvelope]()
	if childEnvelope.Data["name"] != "Child group" {
		t.Errorf("the child's name = %v, want Child group", childEnvelope.Data["name"])
	}
	if childEnvelope.Data["registerable"] != true {
		t.Errorf("the child's registerable = %v, want true", childEnvelope.Data["registerable"])
	}
	if childEnvelope.Data["parent_id"] != float64(parentID) {
		t.Errorf("the child's parent_id = %v, want %d", childEnvelope.Data["parent_id"], parentID)
	}
}

// --- 13. testUpdateGroup ----------------------------------------------------------

// TestUpdateGroup ports UserGroupApiTest::testUpdateGroup: the admin
// renames a group; the update answers the 200 and the group's name changes
// in the database.
func TestUpdateGroup(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	setupUserTokensTenant(t, client, &a)

	admin, adminToken := newUserTokenUser(t, client, a, "Admin", "admin@a.test")
	grantPolicyPermission(t, client, a, &admin, string(auth.PermissionUserGroupUpdate))

	group := createGroup(t, client, a, "Group", false, nil)

	newName := "asdf asdf"
	if newName == group.Name {
		t.Fatalf("the new name equals the group's name")
	}

	res := client.Do(apiRequest(http.MethodPut, fmt.Sprintf("/api/admin/user-groups/%d", group.ID), tenancytest.HostA, "Bearer "+adminToken, map[string]any{
		"name": newName,
	}))
	res.AssertOK()

	// The database carries the new name, the PHP $group->refresh().
	var updated auth.Group
	tenancyRun(t, client, a, func(ctx context.Context) error {
		var err error
		updated, err = model.Query[auth.Group]().WhereEq("id", group.ID).First(ctx)

		return err
	})
	if updated.Name != newName {
		t.Errorf("the group's stored name = %v, want %s", updated.Name, newName)
	}
}

// --- 14. testDeleteGroup ----------------------------------------------------------

// TestDeleteGroup ports UserGroupApiTest::testDeleteGroup: the admin reads
// a group, deletes it and the group reads back as gone — the 404 the PHP
// findOrFail answers for the soft-deleted row.
func TestDeleteGroup(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	setupUserTokensTenant(t, client, &a)

	admin, adminToken := newUserTokenUser(t, client, a, "Admin", "admin@a.test")
	grantPolicyPermission(t, client, a, &admin, string(auth.PermissionUserGroupRead))
	grantPolicyPermission(t, client, a, &admin, string(auth.PermissionUserGroupDelete))

	group := createGroup(t, client, a, "Group", false, nil)

	get := client.Do(apiRequest(http.MethodGet, fmt.Sprintf("/api/admin/user-groups/%d", group.ID), tenancytest.HostA, "Bearer "+adminToken, nil))
	get.AssertOK()

	envelope := get.JSON[groupEnvelope]()
	if envelope.Data["id"] != float64(group.ID) || envelope.Data["name"] != group.Name {
		t.Errorf("the read group = %v, want the group %d", envelope.Data, group.ID)
	}

	del := client.Do(apiRequest(http.MethodDelete, fmt.Sprintf("/api/admin/user-groups/%d", group.ID), tenancytest.HostA, "Bearer "+adminToken, nil))
	del.AssertOK()

	gone := client.Do(apiRequest(http.MethodGet, fmt.Sprintf("/api/admin/user-groups/%d", group.ID), tenancytest.HostA, "Bearer "+adminToken, nil))
	gone.AssertNotFound()
}

// --- 15. testAddMember ------------------------------------------------------------

// TestAddMember ports UserGroupApiTest::testAddMember: the admin adds a
// user to a group — the user is absent before, the UserAddedToGroup event
// fires and the user is a member after.
func TestAddMember(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	setupUserTokensTenant(t, client, &a)
	dispatched := eventtest.New(client)

	admin, adminToken := newUserTokenUser(t, client, a, "Admin", "admin@a.test")
	grantPolicyPermission(t, client, a, &admin, string(auth.PermissionUserGroupRead))
	grantPolicyPermission(t, client, a, &admin, string(auth.PermissionUserGroupMemberAdd))

	student := newUserWithRole(t, client, a, "Student", "student@a.test", "student")
	group := createGroup(t, client, a, "Team", false, nil)

	// The user is absent before the add.
	before := client.Do(apiRequest(http.MethodGet, fmt.Sprintf("/api/admin/user-groups/%d", group.ID), tenancytest.HostA, "Bearer "+adminToken, nil))
	before.AssertOK()

	if groupHasMember(before.JSON[groupEnvelope](), student.ID) {
		t.Errorf("the group carries the user %d before the add", student.ID)
	}

	// The add: the 200 and the UserAddedToGroup event.
	add := client.Do(apiRequest(http.MethodPost, fmt.Sprintf("/api/admin/user-groups/%d/members", group.ID), tenancytest.HostA, "Bearer "+adminToken, map[string]any{
		"user_id": student.ID,
	}))
	add.AssertOK()

	dispatched.AssertDispatched(func(e auth.UserAddedToGroup) bool {
		return e.User.ID == student.ID
	})

	// The user is a member after the add.
	after := client.Do(apiRequest(http.MethodGet, fmt.Sprintf("/api/admin/user-groups/%d", group.ID), tenancytest.HostA, "Bearer "+adminToken, nil))
	after.AssertOK()

	if !groupHasMember(after.JSON[groupEnvelope](), student.ID) {
		t.Errorf("the group carries no user %d after the add", student.ID)
	}
}

// groupHasMember reports the group envelope's members carry the user id.
func groupHasMember(envelope groupEnvelope, userID int64) bool {
	users, ok := envelope.Data["users"].([]any)
	if !ok {
		return false
	}

	for _, member := range users {
		if id, _ := member.(map[string]any)["id"].(float64); int64(id) == userID {
			return true
		}
	}

	return false
}

// --- 16. testRemoveMember ----------------------------------------------------------

// TestRemoveMember ports UserGroupApiTest::testRemoveMember: the admin
// removes a user from a group — the user is a member before, the
// UserRemovedFromGroup event fires and the user is absent after.
func TestRemoveMember(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	setupUserTokensTenant(t, client, &a)
	dispatched := eventtest.New(client)

	admin, adminToken := newUserTokenUser(t, client, a, "Admin", "admin@a.test")
	grantPolicyPermission(t, client, a, &admin, string(auth.PermissionUserGroupRead))
	grantPolicyPermission(t, client, a, &admin, string(auth.PermissionUserGroupMemberAdd))
	grantPolicyPermission(t, client, a, &admin, string(auth.PermissionUserGroupMemberRemove))

	student := newUserWithRole(t, client, a, "Student", "student@a.test", "student")
	group := createGroup(t, client, a, "Team", false, nil)
	attachGroupUser(t, client, a, &group, &student)

	// The user is a member before the remove.
	before := client.Do(apiRequest(http.MethodGet, fmt.Sprintf("/api/admin/user-groups/%d", group.ID), tenancytest.HostA, "Bearer "+adminToken, nil))
	before.AssertOK()

	if !groupHasMember(before.JSON[groupEnvelope](), student.ID) {
		t.Errorf("the group carries no user %d before the remove", student.ID)
	}

	// The remove: the 200 and the UserRemovedFromGroup event.
	removed := client.Do(apiRequest(http.MethodDelete, fmt.Sprintf("/api/admin/user-groups/%d/members/%d", group.ID, student.ID), tenancytest.HostA, "Bearer "+adminToken, nil))
	removed.AssertOK()

	dispatched.AssertDispatched(func(e auth.UserRemovedFromGroup) bool {
		return e.User.ID == student.ID
	})

	// The user is absent after the remove.
	after := client.Do(apiRequest(http.MethodGet, fmt.Sprintf("/api/admin/user-groups/%d", group.ID), tenancytest.HostA, "Bearer "+adminToken, nil))
	after.AssertOK()

	if groupHasMember(after.JSON[groupEnvelope](), student.ID) {
		t.Errorf("the group carries the user %d after the remove", student.ID)
	}
}

// --- 17. testListGroupsWithUsers ----------------------------------------------------

// TestListGroupsWithUsers ports UserGroupApiTest::testListGroupsWithUsers:
// the admin lists the groups with their members — every group carries its
// two members — and the id parameter narrows the list to the named group.
func TestListGroupsWithUsers(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	setupUserTokensTenant(t, client, &a)

	admin, adminToken := newUserTokenUser(t, client, a, "Admin", "admin@a.test")
	grantPolicyPermission(t, client, a, &admin, string(auth.PermissionUserGroupList))

	var groups []auth.Group
	for i := 0; i < 5; i++ {
		group := createGroup(t, client, a, fmt.Sprintf("Group %d", i), false, nil)
		for j := 0; j < 2; j++ {
			member := createAuthUser(t, client, a, fmt.Sprintf("User %d%d", i, j), fmt.Sprintf("user%d%d@a.test", i, j))
			attachGroupUser(t, client, a, &group, &member.User)
		}

		groups = append(groups, group)
	}

	res := client.Do(apiRequest(http.MethodGet, "/api/admin/user-groups/users", tenancytest.HostA, "Bearer "+adminToken, nil))
	res.AssertOK()

	list := res.JSON[groupListEnvelope]()
	if len(list.Data) != 5 {
		t.Fatalf("the members list carries %d groups, want 5", len(list.Data))
	}

	firstUsers, ok := list.Data[0]["users"].([]any)
	if !ok || len(firstUsers) != 2 {
		t.Fatalf("the first group carries %v users, want 2", list.Data[0]["users"])
	}

	filtered := client.Do(apiRequest(http.MethodGet, fmt.Sprintf("/api/admin/user-groups/users?id[]=%d", groups[0].ID), tenancytest.HostA, "Bearer "+adminToken, nil))
	filtered.AssertOK()

	filteredList := filtered.JSON[groupListEnvelope]()
	if len(filteredList.Data) != 1 {
		t.Fatalf("the id-filtered members list carries %d groups, want 1", len(filteredList.Data))
	}

	filteredUsers, ok := filteredList.Data[0]["users"].([]any)
	if !ok || len(filteredUsers) != 2 {
		t.Fatalf("the id-filtered group carries %v users, want 2", filteredList.Data[0]["users"])
	}
}

// --- tenant isolation -------------------------------------------------------------

// TestAdminGroupApiIsInvisibleAcrossTenants proves the two-tenant isolation
// the admin group API carries: tenant b's admin lists only its own groups,
// its tree only its own roots, and reading tenant a's group id answers the
// 404 the PHP findOrFail does.
func TestAdminGroupApiIsInvisibleAcrossTenants(t *testing.T) {
	client := tests.New(t)
	a, b := tenancytest.TwoTenants(t, client)
	setupUserTokensTenant(t, client, &a)
	setupUserTokensTenant(t, client, &b)

	adminA, tokenA := newUserTokenUser(t, client, a, "Admin", "admin@a.test")
	grantPolicyPermission(t, client, a, &adminA, string(auth.PermissionUserGroupList))
	grantPolicyPermission(t, client, a, &adminA, string(auth.PermissionUserGroupRead))

	groupA := createGroup(t, client, a, "Group a", false, nil)
	childA := createGroup(t, client, a, "Child a", false, &groupA.ID)

	adminB, tokenB := newUserTokenUser(t, client, b, "Admin", "admin@b.test")
	grantPolicyPermission(t, client, b, &adminB, string(auth.PermissionUserGroupList))
	grantPolicyPermission(t, client, b, &adminB, string(auth.PermissionUserGroupRead))

	createGroup(t, client, b, "Group b", false, nil)

	// Tenant a's admin reads its own group: it is there.
	own := client.Do(apiRequest(http.MethodGet, fmt.Sprintf("/api/admin/user-groups/%d", groupA.ID), tenancytest.HostA, "Bearer "+tokenA, nil))
	own.AssertOK()

	// Tenant b's list carries only its own groups.
	list := listGroupsQuery(t, client, tenancytest.HostB, tokenB, "")
	if len(list.Data) != 1 || list.Data[0]["name"] != "Group b" {
		t.Errorf("tenant b's list carries %v, want only its own group", groupNames(list))
	}

	// Tenant b's tree carries only its own roots.
	tree := listGroupsQuery(t, client, tenancytest.HostB, tokenB, "/tree")
	if len(tree.Data) != 1 || tree.Data[0]["name"] != "Group b" {
		t.Errorf("tenant b's tree carries %v, want only its own root", groupNames(tree))
	}

	// Tenant b cannot read the groups of tenant a.
	missing := client.Do(apiRequest(http.MethodGet, fmt.Sprintf("/api/admin/user-groups/%d", childA.ID), tenancytest.HostB, "Bearer "+tokenB, nil))
	missing.AssertNotFound()
}