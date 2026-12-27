package auth_test

import (
	"context"
	"fmt"
	"testing"

	"go.laravel.com/db"

	"app/auth"
	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
)

// This file ports the auth package's GroupTreeTest
// (api/packages/auth/tests/Support/GroupTreeTest.php, four methods): the
// descendants walk, the cycle safety, the depth limit and the many-root
// walk. The groups are created through createGroup and the walk runs on the
// tenant-bound context through tenancyRun2, the helpers the group service's
// tests carry (group_service_test.go).

// --- GroupTree tests (the port of tests/Support/GroupTreeTest.php) ---------

// TestGroupTreeDescendants proves the walk: a three-level tree answers every
// descendant of the root, and a leaf answers none. It ports
// testThreeLevelTreeReturnsAllDescendants.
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
// A) ends, and each side answers the one group the other carries. It ports
// testCycleTerminates.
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
// limit answers only the first GroupTreeMaxDepth descendants. It ports
// testDepthIsLimited.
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
// several groups come back together, without the groups themselves. It ports
// testManyGroupsAreWalkedTogether.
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