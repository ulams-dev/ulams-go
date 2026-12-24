package auth

import (
	"context"

	"go.laravel.com/model"
)

// This file ports Ulams\Auth\Support\GroupTree
// (api/packages/auth/src/Support/GroupTree.php), the helper that walks the
// group hierarchy (groups.parent_id) downwards. The PHP class is static; the
// Go port carries package-level functions, the house shape of a stateless
// helper. The course-variants package needs the helper through a contract
// its planner adds (port/CONTRACTS.md); until then it lives here. See
// port/packages/auth/deviations.md.

// GroupTreeMaxDepth is the Go port of GroupTree::MAX_DEPTH: the number of
// levels the walk descends, so a very deep or corrupt tree cannot trigger an
// unbounded number of queries.
const GroupTreeMaxDepth = 10

// GroupTreeDescendants is the Go port of GroupTree::descendants: the ids of
// all descendants of one group, without the group itself.
func GroupTreeDescendants(ctx context.Context, groupID int64) ([]int64, error) {
	return GroupTreeDescendantsOfMany(ctx, []int64{groupID})
}

// GroupTreeDescendantsOfMany is the Go port of GroupTree::
// descendantsOfMany: the ids of all descendants of the given groups, without
// the groups themselves. Breadth-first with a visited set, so a cycle
// (A -> B -> A) ends, and with the depth limit, so a very deep or corrupt
// tree cannot trigger an unbounded number of queries: one query per level.
//
// The PHP walk reads the groups table directly (DB::table), soft-deleted
// rows included; the port queries the Group model, which carries no automatic
// scope, so the rows match the PHP's.
func GroupTreeDescendantsOfMany(ctx context.Context, groupIDs []int64) ([]int64, error) {
	visited := make(map[int64]bool, len(groupIDs))
	frontier := make(map[int64]bool, len(groupIDs))

	for _, groupID := range groupIDs {
		visited[groupID] = true
		frontier[groupID] = true
	}

	descendants := []int64{}

	for depth := 0; depth < GroupTreeMaxDepth && len(frontier) > 0; depth++ {
		ids := make([]int64, 0, len(frontier))
		for id := range frontier {
			ids = append(ids, id)
		}

		children, err := model.Query[Group]().
			WhereIn("parent_id", ids).
			Pluck[int64](ctx, "id")
		if err != nil {
			return nil, err
		}

		next := make(map[int64]bool, len(children))
		for _, childID := range children {
			if visited[childID] {
				continue
			}

			visited[childID] = true
			next[childID] = true
			descendants = append(descendants, childID)
		}

		frontier = next
	}

	return descendants, nil
}