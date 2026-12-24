package auth_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	fauth "go.laravel.com/auth"
	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/eventtest"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/pagination"
	"go.laravel.com/routing"
	"go.laravel.com/web"

	"app/auth"
	"app/compat"
	"app/core"
	"app/models"
	"app/permissions"
	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
)

// This file proves the auth package's user-group layer: the group service's
// CRUD, the member attach and detach with their events, the bulk variants,
// the registration flows, the criteria-driven search and the registerable
// groups; the GroupTree helper's descendants, cycle safety and depth limit
// (the port of tests/Support/GroupTreeTest.php); the group filter DTO's
// request constructor; and the two-tenant isolation of the group data. The
// services are called directly with the tenant-bound context; the dispatched
// events are asserted with eventtest.

// --- helpers ---------------------------------------------------------------

// createGroup creates an auth.Group in tenant's database and answers it.
func createGroup(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, name string, registerable bool, parentID *int64) auth.Group {
	t.Helper()

	var group auth.Group
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		group = auth.Group{Name: name, Registerable: registerable, ParentID: parentID}

		return model.Create(ctx, &group)
	}); err != nil {
		t.Fatalf("creating the group: %v", err)
	}

	return group
}

// sameIDs reports whether the two id lists carry the same ids, in any order.
func sameIDs(got, want []int64) bool {
	if len(got) != len(want) {
		return false
	}

	set := make(map[int64]bool, len(want))
	for _, id := range want {
		set[id] = true
	}

	for _, id := range got {
		if !set[id] {
			return false
		}
	}

	return true
}

// groupPivotExists reports whether the group_user pivot links the user to
// the group.
func groupPivotExists(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, groupID, userID int64) bool {
	t.Helper()

	exists, err := tenancyRun2(t, client, tenant, func(ctx context.Context) (bool, error) {
		return model.Query[auth.GroupUser]().
			WhereEq("group_id", groupID).
			WhereEq("user_id", userID).
			Exists(ctx)
	})
	if err != nil {
		t.Fatalf("checking the pivot: %v", err)
	}

	return exists
}

// searchGroups runs the service's searchAndPaginate with the criteria and
// answers the paginator.
func searchGroups(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, service *auth.UserGroupService, criteria []core.Criterion[auth.Group], perPage, page int, orderDto *core.OrderDto) *pagination.Paginator[auth.Group] {
	t.Helper()

	paginator, err := tenancyRun2(t, client, tenant, func(ctx context.Context) (*pagination.Paginator[auth.Group], error) {
		return service.SearchAndPaginate(ctx, core.NewCriteriaDto[auth.Group](criteria), nil, perPage, page, orderDto)
	})
	if err != nil {
		t.Fatalf("searching the groups: %v", err)
	}

	return paginator
}

// --- group service tests ---------------------------------------------------

// TestUserGroupServiceCRUD proves the group CRUD: Create stores the group
// the DTO describes, Update writes the DTO's attributes and answers the
// refreshed row, and Delete soft-deletes — deleted_at is stamped and the
// scoped queries never see the group again, the way the PHP Group's
// SoftDeletes trait does.
func TestUserGroupServiceCRUD(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	service := auth.NewUserGroupService()

	parent := createGroup(t, client, a, "Parent group", false, nil)

	created, err := tenancyRun2(t, client, a, func(ctx context.Context) (auth.Group, error) {
		return service.Create(ctx, auth.NewUserGroupDto("Alpha group", true, &parent.ID))
	})
	if err != nil {
		t.Fatalf("creating the group: %v", err)
	}
	if created.ID == 0 {
		t.Fatal("Create did not set the group's id")
	}
	if created.Name != "Alpha group" {
		t.Errorf("the created group's name = %q, want %q", created.Name, "Alpha group")
	}
	if !created.Registerable {
		t.Error("the created group is not registerable, want it registerable")
	}
	if created.ParentID == nil || *created.ParentID != parent.ID {
		t.Errorf("the created group's parent_id = %v, want %d", created.ParentID, parent.ID)
	}

	updated, err := tenancyRun2(t, client, a, func(ctx context.Context) (auth.Group, error) {
		return service.Update(ctx, &created, auth.NewUserGroupDto("Beta group", false, nil))
	})
	if err != nil {
		t.Fatalf("updating the group: %v", err)
	}
	if updated.ID != created.ID {
		t.Errorf("the updated group's id = %d, want %d", updated.ID, created.ID)
	}
	if updated.Name != "Beta group" {
		t.Errorf("the updated group's name = %q, want %q", updated.Name, "Beta group")
	}
	if updated.Registerable {
		t.Error("the updated group is registerable, want it not")
	}
	if updated.ParentID != nil {
		t.Errorf("the updated group's parent_id = %v, want nil", *updated.ParentID)
	}

	deleted, err := tenancyRun2(t, client, a, func(ctx context.Context) (bool, error) {
		return service.Delete(ctx, &updated)
	})
	if err != nil {
		t.Fatalf("deleting the group: %v", err)
	}
	if !deleted {
		t.Error("Delete answered false, want true")
	}

	// The row is soft-deleted: deleted_at is stamped...
	row, err := tenancyRun2(t, client, a, func(ctx context.Context) (auth.Group, error) {
		return model.Query[auth.Group]().WhereEq("id", created.ID).First(ctx)
	})
	if err != nil {
		t.Fatalf("reading the deleted group's row: %v", err)
	}
	if row.DeletedAt == nil {
		t.Error("the deleted group's deleted_at is nil, want it stamped")
	}

	// ...and the scoped queries never see it again.
	found, err := tenancyRun2(t, client, a, func(ctx context.Context) (*auth.Group, error) {
		return auth.NewUserGroupRepository().Find(ctx, created.ID)
	})
	if err != nil {
		t.Fatalf("finding the deleted group: %v", err)
	}
	if found != nil {
		t.Error("the scoped find answered the soft-deleted group, want nil")
	}
}

// TestUserGroupServiceAddRemoveMember proves the member attach and detach:
// AddMember links the user through the pivot, fires UserAddedToGroup and
// answers the group's members; RemoveMember unlinks, fires
// UserRemovedFromGroup and answers the remaining members.
func TestUserGroupServiceAddRemoveMember(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	dispatched := eventtest.New(client)
	service := auth.NewUserGroupService()

	group := createGroup(t, client, a, "Team", false, nil)
	alice := createAuthUser(t, client, a, "Alice", "alice@a.test")

	members, err := tenancyRun2(t, client, a, func(ctx context.Context) ([]auth.User, error) {
		return service.AddMember(ctx, &group, &alice)
	})
	if err != nil {
		t.Fatalf("adding the member: %v", err)
	}
	if len(members) != 1 || members[0].ID != alice.ID {
		t.Errorf("AddMember answered %d members %v, want the one user", len(members), members)
	}
	if !groupPivotExists(t, client, a, group.ID, alice.ID) {
		t.Error("the pivot does not link the user to the group after AddMember")
	}
	dispatched.AssertDispatched(func(e auth.UserAddedToGroup) bool {
		return e.User.ID == alice.ID
	})

	members, err = tenancyRun2(t, client, a, func(ctx context.Context) ([]auth.User, error) {
		return service.RemoveMember(ctx, &group, &alice)
	})
	if err != nil {
		t.Fatalf("removing the member: %v", err)
	}
	if len(members) != 0 {
		t.Errorf("RemoveMember answered %d members, want none", len(members))
	}
	if groupPivotExists(t, client, a, group.ID, alice.ID) {
		t.Error("the pivot still links the user to the group after RemoveMember")
	}
	dispatched.AssertDispatched(func(e auth.UserRemovedFromGroup) bool {
		return e.User.ID == alice.ID
	})
}

// TestUserGroupServiceBulkMembers proves the bulk variants: AddMembers
// attaches the missing users — one event per added user, members already in
// the group stay and fire nothing — and answers how many were added;
// RemoveMembers detaches the present members — one event per removed user —
// and answers how many were removed.
func TestUserGroupServiceBulkMembers(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	dispatched := eventtest.New(client)
	service := auth.NewUserGroupService()

	group := createGroup(t, client, a, "Bulk group", false, nil)
	alice := createAuthUser(t, client, a, "Alice", "alice@a.test")
	bob := createAuthUser(t, client, a, "Bob", "bob@a.test")
	carol := createAuthUser(t, client, a, "Carol", "carol@a.test")

	added, err := tenancyRun2(t, client, a, func(ctx context.Context) (int, error) {
		return service.AddMembers(ctx, &group, []*auth.User{&alice, &bob, &bob})
	})
	if err != nil {
		t.Fatalf("adding the members: %v", err)
	}
	if added != 2 {
		t.Errorf("AddMembers answered %d, want 2 (the repeated user counts once)", added)
	}
	dispatched.AssertDispatchedTimes[auth.UserAddedToGroup](2)

	// Adding the members again attaches nothing and fires nothing.
	added, err = tenancyRun2(t, client, a, func(ctx context.Context) (int, error) {
		return service.AddMembers(ctx, &group, []*auth.User{&alice, &bob})
	})
	if err != nil {
		t.Fatalf("adding the members again: %v", err)
	}
	if added != 0 {
		t.Errorf("the second AddMembers answered %d, want 0", added)
	}
	dispatched.AssertDispatchedTimes[auth.UserAddedToGroup](2)

	// Removing a member and a non-member removes the member only.
	removed, err := tenancyRun2(t, client, a, func(ctx context.Context) (int, error) {
		return service.RemoveMembers(ctx, &group, []*auth.User{&bob, &carol})
	})
	if err != nil {
		t.Fatalf("removing the members: %v", err)
	}
	if removed != 1 {
		t.Errorf("RemoveMembers answered %d, want 1 (Carol was never a member)", removed)
	}
	dispatched.AssertDispatchedTimes[auth.UserRemovedFromGroup](1)
	dispatched.AssertDispatched(func(e auth.UserRemovedFromGroup) bool {
		return e.User.ID == bob.ID
	})

	if groupPivotExists(t, client, a, group.ID, bob.ID) {
		t.Error("the pivot still links Bob after RemoveMembers")
	}
	if !groupPivotExists(t, client, a, group.ID, alice.ID) {
		t.Error("the pivot lost Alice, want her to stay")
	}
}

// TestUserGroupServiceAddMemberIfGroupIsRegisterable proves the
// registration guard: the member is added only when the group is
// registerable, and the answer says whether it was.
func TestUserGroupServiceAddMemberIfGroupIsRegisterable(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	dispatched := eventtest.New(client)
	service := auth.NewUserGroupService()

	open := createGroup(t, client, a, "Open group", true, nil)
	closed := createGroup(t, client, a, "Closed group", false, nil)
	alice := createAuthUser(t, client, a, "Alice", "alice@a.test")

	added, err := tenancyRun2(t, client, a, func(ctx context.Context) (bool, error) {
		return service.AddMemberIfGroupIsRegisterable(ctx, &open, &alice)
	})
	if err != nil {
		t.Fatalf("adding to the registerable group: %v", err)
	}
	if !added {
		t.Error("AddMemberIfGroupIsRegisterable answered false for the registerable group, want true")
	}
	if !groupPivotExists(t, client, a, open.ID, alice.ID) {
		t.Error("the pivot does not link the user to the registerable group")
	}

	added, err = tenancyRun2(t, client, a, func(ctx context.Context) (bool, error) {
		return service.AddMemberIfGroupIsRegisterable(ctx, &closed, &alice)
	})
	if err != nil {
		t.Fatalf("adding to the closed group: %v", err)
	}
	if added {
		t.Error("AddMemberIfGroupIsRegisterable answered true for the closed group, want false")
	}
	if groupPivotExists(t, client, a, closed.ID, alice.ID) {
		t.Error("the pivot links the user to the closed group, want it unlinked")
	}
	dispatched.AssertDispatchedTimes[auth.UserAddedToGroup](1)
}

// TestUserGroupServiceMultipleGroups proves the registration flows:
// AddMemberToMultipleGroups adds the user to every group of the list — ids
// and Group instances alike, a missing id skipped — and
// RegisterMemberToMultipleGroups adds the user to every registerable group
// only.
func TestUserGroupServiceMultipleGroups(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	service := auth.NewUserGroupService()

	open := createGroup(t, client, a, "Open group", true, nil)
	closed := createGroup(t, client, a, "Closed group", false, nil)
	alice := createAuthUser(t, client, a, "Alice", "alice@a.test")

	// The id list and the Group instances mix; the missing id is skipped.
	_, err := tenancyRun2(t, client, a, func(ctx context.Context) (struct{}, error) {
		return struct{}{}, service.AddMemberToMultipleGroups(ctx, []any{open.ID, &closed, 999999, "nope"}, &alice)
	})
	if err != nil {
		t.Fatalf("adding to multiple groups: %v", err)
	}
	if !groupPivotExists(t, client, a, open.ID, alice.ID) {
		t.Error("the pivot does not link the user to the open group")
	}
	if !groupPivotExists(t, client, a, closed.ID, alice.ID) {
		t.Error("the pivot does not link the user to the closed group")
	}

	bob := createAuthUser(t, client, a, "Bob", "bob@a.test")
	_, err = tenancyRun2(t, client, a, func(ctx context.Context) (struct{}, error) {
		return struct{}{}, service.RegisterMemberToMultipleGroups(ctx, []any{open.ID, closed.ID}, &bob)
	})
	if err != nil {
		t.Fatalf("registering to multiple groups: %v", err)
	}
	if !groupPivotExists(t, client, a, open.ID, bob.ID) {
		t.Error("the pivot does not link Bob to the registerable group")
	}
	if groupPivotExists(t, client, a, closed.ID, bob.ID) {
		t.Error("the pivot links Bob to the closed group, want it unlinked")
	}
}

// TestUserGroupServiceSearchAndPaginate proves the criteria-driven listing:
// the search, root, parent_id, id and users criteria filter the page, the
// children relation eager-loads, the order DTO orders the page (including
// the aggregated parent name), and a perPage or page of -1 answers the whole
// collection.
func TestUserGroupServiceSearchAndPaginate(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	service := auth.NewUserGroupService()

	root := createGroup(t, client, a, "Root group", false, nil)
	child := createGroup(t, client, a, "Child group", false, &root.ID)
	other := createGroup(t, client, a, "Open group", true, nil)

	// Without criteria the page carries every group, and the children
	// relation eager-loads: the root's page item carries the child.
	paginator := searchGroups(t, client, a, service, nil, 10, 1, nil)
	if paginator.Total() != 3 {
		t.Fatalf("the unfiltered page's total = %d, want 3", paginator.Total())
	}
	for _, item := range paginator.Items() {
		if item.ID == root.ID && len(item.Children) != 1 {
			t.Errorf("the root's eager-loaded children = %d, want 1", len(item.Children))
		}
	}

	// The search criterion matches the name and the breadcrumb path.
	search := searchGroups(t, client, a, service, []core.Criterion[auth.Group]{
		auth.NewUserGroupSearchCriterion("Child"),
	}, 10, 1, nil)
	if search.Total() != 1 || search.Items()[0].ID != child.ID {
		t.Errorf("the search answered %d groups %v, want the child", search.Total(), search.Items())
	}

	// The root criterion keeps the parentless groups.
	roots := searchGroups(t, client, a, service, []core.Criterion[auth.Group]{
		auth.NewUserGroupRootCriterion(),
	}, 10, 1, nil)
	if roots.Total() != 2 || !sameIDs([]int64{roots.Items()[0].ID, roots.Items()[1].ID}, []int64{root.ID, other.ID}) {
		t.Errorf("the root criterion answered %d groups, want the two roots", roots.Total())
	}

	// The parent_id criterion keeps the child.
	children := searchGroups(t, client, a, service, []core.Criterion[auth.Group]{
		core.NewEqualCriterion[auth.Group]("parent_id", root.ID),
	}, 10, 1, nil)
	if children.Total() != 1 || children.Items()[0].ID != child.ID {
		t.Errorf("the parent_id criterion answered %d groups, want the child", children.Total())
	}

	// The id criterion keeps the listed groups.
	listed := searchGroups(t, client, a, service, []core.Criterion[auth.Group]{
		core.NewInCriterion[auth.Group]("id", []int64{root.ID, other.ID}),
	}, 10, 1, nil)
	if listed.Total() != 2 {
		t.Errorf("the id criterion answered %d groups, want 2", listed.Total())
	}

	// The users criterion keeps the groups the member belongs to.
	member := createAuthUser(t, client, a, "Member", "member@a.test")
	if _, err := tenancyRun2(t, client, a, func(ctx context.Context) ([]auth.User, error) {
		return service.AddMember(ctx, &root, &member)
	}); err != nil {
		t.Fatalf("adding the member: %v", err)
	}

	memberID := member.ID
	owned := searchGroups(t, client, a, service, []core.Criterion[auth.Group]{
		core.NewHasCriterion[auth.Group, auth.User]("users", func(q *model.Builder[auth.User]) *model.Builder[auth.User] {
			return q.WhereEq("id", memberID)
		}),
	}, 10, 1, nil)
	if owned.Total() != 1 || owned.Items()[0].ID != root.ID {
		t.Errorf("the users criterion answered %d groups, want the root", owned.Total())
	}

	// A perPage or page of -1 answers the whole collection.
	all := searchGroups(t, client, a, service, nil, -1, 1, nil)
	if all.Total() != 3 || len(all.Items()) != 3 {
		t.Errorf("the whole collection answered %d of %d, want all 3", len(all.Items()), all.Total())
	}

	// The order DTO orders the page by the column.
	nameColumn := "name"
	ascending := "asc"
	ordered := searchGroups(t, client, a, service, nil, 10, 1, &core.OrderDto{OrderBy: &nameColumn, Order: &ascending})
	items := ordered.Items()
	if len(items) != 3 || items[0].Name != "Child group" {
		t.Errorf("the name-ordered page starts with %v, want %q", items, "Child group")
	}

	// The parent_name column orders by the aggregated parent name: the
	// child's parent name sorts ahead of the parentless groups' nulls on
	// PostgreSQL, the way the PHP withAggregate order does.
	parentColumn := "parent_name"
	byParent := searchGroups(t, client, a, service, nil, 10, 1, &core.OrderDto{OrderBy: &parentColumn, Order: &ascending})
	byParentItems := byParent.Items()
	if len(byParentItems) != 3 || byParentItems[0].ID != child.ID {
		t.Errorf("the parent_name-ordered page starts with %v, want the child", byParentItems)
	}
}

// TestUserGroupServiceGetRegisterableGroups proves the registerable listing:
// only the groups carrying the registerable flag come back.
func TestUserGroupServiceGetRegisterableGroups(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	service := auth.NewUserGroupService()

	createGroup(t, client, a, "Open one", true, nil)
	createGroup(t, client, a, "Open two", true, nil)
	createGroup(t, client, a, "Closed", false, nil)

	groups, err := tenancyRun2(t, client, a, func(ctx context.Context) ([]auth.Group, error) {
		return service.GetRegisterableGroups(ctx)
	})
	if err != nil {
		t.Fatalf("listing the registerable groups: %v", err)
	}
	if len(groups) != 2 {
		t.Fatalf("the registerable groups = %d, want 2", len(groups))
	}
	for _, group := range groups {
		if !group.Registerable {
			t.Errorf("the group %q is not registerable, want it registerable", group.Name)
		}
	}
}

// --- GroupTree tests (the port of tests/Support/GroupTreeTest.php) ---------

// TestGroupTreeDescendants proves the walk: a three-level tree answers every
// descendant of the root, and a leaf answers none.
func TestGroupTreeDescendants(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	root := createGroup(t, client, a, "Root", false, nil)
	child := createGroup(t, client, a, "Child", false, &root.ID)
	otherChild := createGroup(t, client, a, "Other child", false, &root.ID)
	grandChild := createGroup(t, client, a, "Grandchild", false, &child.ID)
	greatGrandChild := createGroup(t, client, a, "Great grandchild", false, &grandChild.ID)
	unrelated := createGroup(t, client, a, "Unrelated", false, nil)
	createGroup(t, client, a, "Unrelated child", false, &unrelated.ID)

	descendants, err := tenancyRun2(t, client, a, func(ctx context.Context) ([]int64, error) {
		return auth.GroupTreeDescendants(ctx, root.ID)
	})
	if err != nil {
		t.Fatalf("walking the tree: %v", err)
	}
	if !sameIDs(descendants, []int64{child.ID, otherChild.ID, grandChild.ID, greatGrandChild.ID}) {
		t.Errorf("the descendants = %v, want the four below the root", descendants)
	}

	leaf, err := tenancyRun2(t, client, a, func(ctx context.Context) ([]int64, error) {
		return auth.GroupTreeDescendants(ctx, greatGrandChild.ID)
	})
	if err != nil {
		t.Fatalf("walking from the leaf: %v", err)
	}
	if len(leaf) != 0 {
		t.Errorf("the leaf's descendants = %v, want none", leaf)
	}
}

// TestGroupTreeCycleTerminates proves the cycle safety: a cycle (A -> B ->
// A) ends, and each side answers the one group the other carries.
func TestGroupTreeCycleTerminates(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	first := createGroup(t, client, a, "A", false, nil)
	second := createGroup(t, client, a, "B", false, &first.ID)

	// Close the cycle: A becomes a child of B.
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		_, err := db.Exec(ctx, "update groups set parent_id = ? where id = ?", second.ID, first.ID)

		return err
	}); err != nil {
		t.Fatalf("closing the cycle: %v", err)
	}

	fromFirst, err := tenancyRun2(t, client, a, func(ctx context.Context) ([]int64, error) {
		return auth.GroupTreeDescendants(ctx, first.ID)
	})
	if err != nil {
		t.Fatalf("walking from A: %v", err)
	}
	if !sameIDs(fromFirst, []int64{second.ID}) {
		t.Errorf("A's descendants = %v, want [B]", fromFirst)
	}

	fromSecond, err := tenancyRun2(t, client, a, func(ctx context.Context) ([]int64, error) {
		return auth.GroupTreeDescendants(ctx, second.ID)
	})
	if err != nil {
		t.Fatalf("walking from B: %v", err)
	}
	if !sameIDs(fromSecond, []int64{first.ID}) {
		t.Errorf("B's descendants = %v, want [A]", fromSecond)
	}
}

// TestGroupTreeDepthIsLimited proves the depth cap: a chain deeper than the
// limit answers only the first GroupTreeMaxDepth descendants.
func TestGroupTreeDepthIsLimited(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	root := createGroup(t, client, a, "Root", false, nil)
	group := root
	ids := []int64{}

	for i := 0; i < auth.GroupTreeMaxDepth+3; i++ {
		next := createGroup(t, client, a, fmt.Sprintf("Level %d", i+1), false, &group.ID)
		ids = append(ids, next.ID)
		group = next
	}

	descendants, err := tenancyRun2(t, client, a, func(ctx context.Context) ([]int64, error) {
		return auth.GroupTreeDescendants(ctx, root.ID)
	})
	if err != nil {
		t.Fatalf("walking the chain: %v", err)
	}

	want := ids[:auth.GroupTreeMaxDepth]
	if !sameIDs(descendants, want) {
		t.Errorf("the chain's descendants = %v, want the first %d", descendants, auth.GroupTreeMaxDepth)
	}
}

// TestGroupTreeManyGroups proves the many-root walk: the descendants of
// several groups come back together, without the groups themselves.
func TestGroupTreeManyGroups(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	first := createGroup(t, client, a, "First", false, nil)
	second := createGroup(t, client, a, "Second", false, nil)
	firstChild := createGroup(t, client, a, "First child", false, &first.ID)
	secondChild := createGroup(t, client, a, "Second child", false, &second.ID)

	descendants, err := tenancyRun2(t, client, a, func(ctx context.Context) ([]int64, error) {
		return auth.GroupTreeDescendantsOfMany(ctx, []int64{first.ID, second.ID})
	})
	if err != nil {
		t.Fatalf("walking the groups: %v", err)
	}
	if !sameIDs(descendants, []int64{firstChild.ID, secondChild.ID}) {
		t.Errorf("the descendants = %v, want the two children", descendants)
	}
}

// --- the filter DTO and the tenant isolation --------------------------------

// TestUserGroupFilterCriteriaDtoFromRequest proves the filter DTO's request
// constructor: the parameters add their criteria, the tree flag adds the
// root criterion for an empty list, and a user holding only the
// user-group_list_self permission gets the groups-they-belong-to criterion.
func TestUserGroupFilterCriteriaDtoFromRequest(t *testing.T) {
	var currentUser *models.User

	client := tests.New(t,
		laraveltest.OptionFunc(func(t testing.TB, options *laravel.Options) {
			api := options.Routes.API
			options.Routes.API = func(route *routing.Router, cfg *config.Config) {
				api(route, cfg)
				route.Get("group-filter", func(r *web.Request) *web.Response {
					var ctx context.Context = r
					if currentUser != nil {
						ctx = fauth.WithUser(r, currentUser)
					}

					dto, err := auth.UserGroupFilterCriteriaFromRequest(ctx, r, r.URL.Query().Get("tree") == "1")
					if err != nil {
						return web.Fail(err)
					}

					return compat.OK(map[string]any{"criteria": len(dto.Criteria)}, "ok")
				})
			}
		}),
	)

	a, _ := tenancytest.TwoTenants(t, client)

	getCriteria := func(query string) int {
		t.Helper()

		request := httptest.NewRequest(http.MethodGet, "/api/group-filter"+query, nil)
		request.Host = tenancytest.HostA
		request.Header.Set("Accept", "application/json")

		res := client.Do(request)
		if res.Status != http.StatusOK {
			t.Fatalf("GET group-filter%s = %d, want 200 (body %s)", query, res.Status, res.Body)
		}

		var envelope dtoEnvelope
		if err := json.Unmarshal([]byte(res.Body), &envelope); err != nil {
			t.Fatalf("decoding the response %q: %v", res.Body, err)
		}

		var answer struct {
			Criteria int `json:"criteria"`
		}
		if err := json.Unmarshal(envelope.Data, &answer); err != nil {
			t.Fatalf("decoding the data %s: %v", envelope.Data, err)
		}

		return answer.Criteria
	}

	// Without parameters the list carries no criteria.
	if got := getCriteria(""); got != 0 {
		t.Errorf("the criteria without parameters = %d, want 0", got)
	}

	// Each parameter adds its criterion.
	if got := getCriteria("?search=alpha"); got != 1 {
		t.Errorf("the criteria with search = %d, want 1", got)
	}
	if got := getCriteria("?parent_id=5"); got != 1 {
		t.Errorf("the criteria with parent_id = %d, want 1", got)
	}
	if got := getCriteria("?user_id=3"); got != 1 {
		t.Errorf("the criteria with user_id = %d, want 1", got)
	}
	if got := getCriteria("?id[]=1&id[]=2"); got != 1 {
		t.Errorf("the criteria with id = %d, want 1", got)
	}
	if got := getCriteria("?search=alpha&parent_id=5"); got != 2 {
		t.Errorf("the criteria with search and parent_id = %d, want 2", got)
	}

	// The tree flag adds the root criterion for an empty list only.
	if got := getCriteria("?tree=1"); got != 1 {
		t.Errorf("the criteria with tree = %d, want 1 (the root criterion)", got)
	}
	if got := getCriteria("?tree=1&search=alpha"); got != 1 {
		t.Errorf("the criteria with tree and search = %d, want 1 (the search criterion)", got)
	}

	// A user holding only the list-self permission gets the
	// groups-they-belong-to criterion.
	user := createAuthUser(t, client, a, "Student", "student@a.test")
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		return permissions.GivePermission(ctx, &user.User, string(auth.PermissionUserGroupListSelf))
	}); err != nil {
		t.Fatalf("granting the permission: %v", err)
	}

	currentUser = &user.User

	if got := getCriteria(""); got != 1 {
		t.Errorf("the criteria for the list-self user = %d, want 1 (the users criterion)", got)
	}
	if got := getCriteria("?tree=1"); got != 1 {
		t.Errorf("the criteria for the list-self user with tree = %d, want 1 (the users criterion, not the root)", got)
	}
}

// TestUserGroupsAreInvisibleAcrossTenants is the isolation test: a group of
// tenant a is invisible to tenant b — the search never lists it, the find
// answers nil and the tree walk finds nothing on b's database.
func TestUserGroupsAreInvisibleAcrossTenants(t *testing.T) {
	client := tests.New(t)
	a, b := tenancytest.TwoTenants(t, client)
	service := auth.NewUserGroupService()

	group := createGroup(t, client, a, "A's group", false, nil)
	createAuthUser(t, client, a, "Alice", "alice@a.test")

	// The group is visible on tenant a...
	onA := searchGroups(t, client, a, service, nil, 10, 1, nil)
	if onA.Total() != 1 {
		t.Fatalf("tenant a's total = %d, want 1", onA.Total())
	}

	// ...and invisible on tenant b: the search is empty...
	onB := searchGroups(t, client, b, service, nil, 10, 1, nil)
	if onB.Total() != 0 {
		t.Errorf("tenant b's total = %d, want 0", onB.Total())
	}

	// ...the find answers nil...
	found, err := tenancyRun2(t, client, b, func(ctx context.Context) (*auth.Group, error) {
		return auth.NewUserGroupRepository().Find(ctx, group.ID)
	})
	if err != nil {
		t.Fatalf("finding the group on tenant b: %v", err)
	}
	if found != nil {
		t.Error("tenant b found tenant a's group, want nil")
	}

	// ...and the tree walk finds nothing.
	descendants, err := tenancyRun2(t, client, b, func(ctx context.Context) ([]int64, error) {
		return auth.GroupTreeDescendants(ctx, group.ID)
	})
	if err != nil {
		t.Fatalf("walking the tree on tenant b: %v", err)
	}
	if len(descendants) != 0 {
		t.Errorf("tenant b's tree walk answered %v, want none", descendants)
	}
}