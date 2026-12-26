package auth

import (
	"cmp"
	"context"
	"net/url"
	"slices"
	"strconv"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/pagination"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/compat"
	"app/core"
	"app/models"
	"app/permissions"
)

// This file ports the auth package's user group read handlers (task
// 101330): UserGroupsController@listGroups, @listGroupsTree,
// @listWithUsers and @getGroup
// (api/packages/auth/src/Http/Controllers/Admin/UserGroupsController.php),
// with the UserGroupListRequest and UserGroupGetRequest rules and the
// GroupPolicy@viewAny and @view checks the PHP requests' authorize()
// methods carry. The group service, repository, criteria DTOs and the
// GroupTree helper are task 101304 and the policies task 101309; this file
// only wires them to the routes. The responses go through the compat
// envelopes with the PHP messages; the resource shapes live in
// resources.go (newUserGroupResource in handlers_refresh.go,
// newUserGroupDetailedResource and newUserGroupTreeResource here). See
// port/packages/auth/deviations.md.
//
// The PHP FormRequests carry the policy checks in their authorize()
// methods; the Go port runs the same checks through the package's policy
// functions (GroupCanViewAny, GroupCanView) before the validation step,
// answering the same 403 the PHP exception handler renders. The getGroup
// route resolves the route group before the policy check, the way the PHP
// AbstractGroupIdInRouteRequest::getGroupFromRoute does: a missing or
// soft-deleted group throws the ModelNotFoundException the exception
// handler renders as the 404 before the Gate check runs.

// --- GET api/admin/user-groups ------------------------------------------------

// userGroupsListOrderBy is the order_by whitelist the UserGroupListRequest's
// 'in:' rule carries: the columns the admin group list orders by.
var userGroupsListOrderBy = []string{"id", "name", "registerable", "parent_name", "created_at"}

// UserGroupListRequest is the input UserGroupListRequest validates into, the
// Go counterpart of Ulams\Auth\Http\Requests\Admin\UserGroupListRequest:
// the search, parent_id, order_by and order query parameters, all
// optional. The PHP request's authorize() checks the GroupPolicy@viewAny
// against the signed-in user; the handler runs the same check before the
// validation.
type UserGroupListRequest struct {
	Search   *string `json:"search"`
	ParentID *int64  `json:"parent_id"`
	OrderBy  *string `json:"order_by"`
	Order    *string `json:"order"`
}

// Rules validates the input the way UserGroupListRequest::rules does: the
// search an optional string, the parent_id an optional integer, the order_by
// one of the whitelist columns and the order one of ASC and DESC — the
// PHP 'in:ASC,DESC' rule compares the strings exactly, so a lower-case
// direction fails the validation.
func (f *UserGroupListRequest) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Search, rule.String),
		rule.Field(&f.ParentID, rule.Integer),
		rule.Field(&f.OrderBy, rule.In(userGroupsListOrderBy...)),
		rule.Field(&f.Order, rule.In("ASC", "DESC")),
	)
}

// checkUserGroupsListQuery validates the raw query parameters the way the
// UserGroupListRequest rules do and answers the 422 the PHP FormRequest
// does. An empty value reads as null, the way the PHP
// ConvertEmptyStringsToNull middleware turns it. The framework's r.Query is
// lenient for optional fields — it drops a parameter that fails a rule
// instead of answering the 422 — so the port checks the raw parameters
// first, the way the admin user list's checkUsersListQuery does.
func checkUserGroupsListQuery(r *web.Request) *web.Response {
	query := r.URL.Query()

	// parent_id: sometimes, integer.
	if raw, ok := query["parent_id"]; ok && raw[0] != "" {
		if _, err := strconv.Atoi(raw[0]); err != nil {
			return web.Invalid("parent_id", "The parent_id must be an integer.")
		}
	}

	// order_by: sometimes, in the whitelist.
	if raw, ok := query["order_by"]; ok && raw[0] != "" {
		if !slices.Contains(userGroupsListOrderBy, raw[0]) {
			return web.Invalid("order_by", "The selected order by is invalid.")
		}
	}

	// order: sometimes, in:ASC,DESC — the PHP rule compares the strings
	// exactly, a lower-case direction fails.
	if raw, ok := query["order"]; ok && raw[0] != "" {
		if raw[0] != "ASC" && raw[0] != "DESC" {
			return web.Invalid("order", "The selected order is invalid.")
		}
	}

	return nil
}

// groupListAppends reads the query parameters the PHP controllers hand to
// the service as $request->except('page'): every parameter but the page,
// carried into the paginator's page URLs.
func groupListAppends(r *web.Request) url.Values {
	appends := url.Values{}
	for key, values := range r.URL.Query() {
		if key != "page" {
			appends[key] = values
		}
	}

	return appends
}

// userGroupListSelfOnly answers whether the user sees only the groups it
// belongs to: it holds the user-group_list_self permission but not the
// user-group_list one. The PHP UserGroupFilterCriteriaDto and the
// UserGroupTreeResource carry the same check.
func userGroupListSelfOnly(ctx context.Context, user *models.User) (bool, error) {
	listSelf, err := permissions.Can(ctx, user, string(PermissionUserGroupListSelf))
	if err != nil {
		return false, err
	}

	list, err := permissions.Can(ctx, user, string(PermissionUserGroupList))
	if err != nil {
		return false, err
	}

	return listSelf && !list, nil
}

// ListUserGroups answers GET api/admin/user-groups, the Go port of
// UserGroupsController@listGroups: one page of the tenant's groups the
// criteria match, behind the PHP pagination envelope with the "Group list"
// message. The PHP sendResponseForResource wraps the paginator in the
// sendResponseWithMeta envelope; the port answers the same shape through
// compat.Paginated.
func ListUserGroups(r *web.Request) *web.Response {
	user := models.CurrentUser(r)

	// The PHP UserGroupListRequest::authorize() checks the
	// GroupPolicy@viewAny: the user may list groups when it holds
	// user-group_list or user-group_list_self.
	allowed, err := GroupCanViewAny(r, user)
	if err != nil {
		return web.Fail(err)
	}
	if !allowed {
		return unauthorized()
	}

	// The PHP FormRequest validates the query parameters and answers the
	// 422 for an invalid one.
	if res := checkUserGroupsListQuery(r); res != nil {
		return res
	}

	if _, err := r.Query[UserGroupListRequest](); err != nil {
		return web.Fail(err)
	}

	// The PHP UserGroupFilterCriteriaDto::instantiateFromRequest: the
	// search, parent_id, user_id and id parameters add their criteria.
	criteria, err := UserGroupFilterCriteriaFromRequest(r, r, false)
	if err != nil {
		return web.Fail(err)
	}

	// The PHP OrderDto::instantiateFromRequest and the service's
	// orderBy($orderDto->getOrderBy(), $orderDto->getOrder() ?? 'asc').
	order := core.OrderFromRequest(r)

	paginator, err := NewUserGroupService().SearchAndPaginate(r, criteria.CriteriaDto,
		groupListAppends(r), compat.PerPage(r, compat.DefaultPerPage), compat.Page(r), &order)
	if err != nil {
		return web.Fail(err)
	}

	// The PHP UserGroupResource::collection maps every group through the
	// UserGroupResource; the port builds the same resource map per group.
	// The framework's Paginator.Map carries no error, so the mapping
	// records its first failure and the handler answers it after.
	var resourceErr error
	resources := paginator.Map(func(g Group) map[string]any {
		if resourceErr != nil {
			return nil
		}

		fields, err := newUserGroupResource(r, g)
		if err != nil {
			resourceErr = err

			return nil
		}

		return fields
	})
	if resourceErr != nil {
		return web.Fail(resourceErr)
	}

	return compat.Paginated(r, resources, compat.T(r.Context(), "Group list", nil))
}

// ListUserGroupsWithUsers answers GET api/admin/user-groups/users, the Go
// port of UserGroupsController@listWithUsers: one page of the tenant's
// groups the criteria match, each with its members, behind the PHP
// pagination envelope with the "Group list" message.
func ListUserGroupsWithUsers(r *web.Request) *web.Response {
	user := models.CurrentUser(r)

	allowed, err := GroupCanViewAny(r, user)
	if err != nil {
		return web.Fail(err)
	}
	if !allowed {
		return unauthorized()
	}

	if res := checkUserGroupsListQuery(r); res != nil {
		return res
	}

	if _, err := r.Query[UserGroupListRequest](); err != nil {
		return web.Fail(err)
	}

	criteria, err := UserGroupFilterCriteriaFromRequest(r, r, false)
	if err != nil {
		return web.Fail(err)
	}

	order := core.OrderFromRequest(r)

	paginator, err := NewUserGroupService().SearchAndPaginate(r, criteria.CriteriaDto,
		groupListAppends(r), compat.PerPage(r, compat.DefaultPerPage), compat.Page(r), &order)
	if err != nil {
		return web.Fail(err)
	}

	// The PHP UserGroupDetailedResource::collection maps every group
	// through the detailed resource, which carries the members.
	var resourceErr error
	resources := paginator.Map(func(g Group) map[string]any {
		if resourceErr != nil {
			return nil
		}

		fields, err := newUserGroupDetailedResource(r, g)
		if err != nil {
			resourceErr = err

			return nil
		}

		return fields
	})
	if resourceErr != nil {
		return web.Fail(resourceErr)
	}

	return compat.Paginated(r, resources, compat.T(r.Context(), "Group list", nil))
}

// --- GET api/admin/user-groups/tree -------------------------------------------

// ListUserGroupsTree answers GET api/admin/user-groups/tree, the Go port of
// UserGroupsController@listGroupsTree: the group tree, one page of the
// tenant's groups the criteria match, each carrying its subgroups, behind
// the PHP pagination envelope with the "Group tree list" message.
//
// The PHP UserGroupTreeResource renders the children recursively — a fresh
// children query per group, filtered to the groups the user belongs to for
// a user holding user-group_list_self but not user-group_list. The port
// fetches the page groups' descendants with the GroupTree helper (task
// 101304) in one breadth-first walk, drops the soft-deleted rows and, for
// a list-self user, the groups the user does not belong to, and builds the
// tree in memory; the GroupTree walk stops at GroupTreeMaxDepth, the PHP
// recursion has no limit (see port/packages/auth/deviations.md). The PHP
// listGroupsTree passes no OrderDto; the port passes none either.
func ListUserGroupsTree(r *web.Request) *web.Response {
	user := models.CurrentUser(r)

	allowed, err := GroupCanViewAny(r, user)
	if err != nil {
		return web.Fail(err)
	}
	if !allowed {
		return unauthorized()
	}

	if res := checkUserGroupsListQuery(r); res != nil {
		return res
	}

	if _, err := r.Query[UserGroupListRequest](); err != nil {
		return web.Fail(err)
	}

	// The PHP instantiateFromRequest($request, true): the tree flag adds
	// the root criterion when no other criterion matched.
	criteria, err := UserGroupFilterCriteriaFromRequest(r, r, true)
	if err != nil {
		return web.Fail(err)
	}

	paginator, err := NewUserGroupService().SearchAndPaginate(r, criteria.CriteriaDto,
		groupListAppends(r), compat.PerPage(r, compat.DefaultPerPage), compat.Page(r), nil)
	if err != nil {
		return web.Fail(err)
	}

	listSelfOnly, err := userGroupListSelfOnly(r, user)
	if err != nil {
		return web.Fail(err)
	}

	tree, err := groupTreePaginator(r, paginator, listSelfOnly, user.ID)
	if err != nil {
		return web.Fail(err)
	}

	return compat.Paginated(r, tree, compat.T(r.Context(), "Group tree list", nil))
}

// groupTreePaginator maps the paginator's groups through the tree resource:
// every page group carries its subgroups, the PHP UserGroupTreeResource's
// rendering. The descendants of the page groups come from the GroupTree
// walk; the soft-deleted rows drop out through the scoped query and, for a
// list-self user, so do the groups the user does not belong to — the PHP
// children query filters them the same way.
func groupTreePaginator(ctx context.Context, p *pagination.Paginator[Group], listSelfOnly bool, userID int64) (*pagination.Paginator[map[string]any], error) {
	groups := p.Items()

	ids := make([]int64, 0, len(groups))
	for _, g := range groups {
		ids = append(ids, g.ID)
	}

	// The descendants of the page groups, the GroupTree breadth-first
	// walk. The walk reads the rows soft-deleted included, the PHP
	// DB::table walk does; the scoped query below drops them.
	descendantIDs, err := GroupTreeDescendantsOfMany(ctx, ids)
	if err != nil {
		return nil, err
	}

	// The rendered set: the page groups plus the descendants that stay.
	rendered := make(map[int64]Group, len(groups)+len(descendantIDs))
	for _, g := range groups {
		rendered[g.ID] = g
	}

	if len(descendantIDs) > 0 {
		descendants, err := model.Query[Group]().
			Scope(compat.NotDeleted[Group]()).
			WhereIn("id", descendantIDs).
			Get(ctx)
		if err != nil {
			return nil, err
		}

		if listSelfOnly {
			// The PHP children query filters the groups the user does
			// not belong to out; the port keeps only the members.
			memberIDs, err := model.Query[GroupUser]().
				WhereEq("user_id", userID).
				WhereIn("group_id", descendantIDs).
				Pluck[int64](ctx, "group_id")
			if err != nil {
				return nil, err
			}

			members := make(map[int64]bool, len(memberIDs))
			for _, id := range memberIDs {
				members[id] = true
			}

			for _, g := range descendants {
				if members[g.ID] {
					rendered[g.ID] = g
				}
			}
		} else {
			for _, g := range descendants {
				rendered[g.ID] = g
			}
		}
	}

	// The children index: every rendered group under its parent, ordered
	// by id for a deterministic order the PHP's unordered children query
	// leaves to the database.
	byParent := make(map[int64][]Group)
	for _, g := range rendered {
		if g.ParentID != nil {
			byParent[*g.ParentID] = append(byParent[*g.ParentID], g)
		}
	}
	for parentID := range byParent {
		slices.SortFunc(byParent[parentID], func(a, b Group) int {
			return cmp.Compare(a.ID, b.ID)
		})
	}

	// The framework's Paginator.Map carries no error, so the mapping
	// records its first failure and the caller answers it after.
	var resourceErr error
	mapped := p.Map(func(g Group) map[string]any {
		if resourceErr != nil {
			return nil
		}

		fields, err := newUserGroupTreeResource(ctx, g, byParent, map[int64]bool{})
		if err != nil {
			resourceErr = err

			return nil
		}

		return fields
	})
	if resourceErr != nil {
		return nil, resourceErr
	}

	return mapped, nil
}

// --- GET api/admin/user-groups/{id} --------------------------------------------

// GetUserGroup answers GET api/admin/user-groups/{id}, the Go port of
// UserGroupsController@getGroup: it reads one group of the tenant and
// answers the UserGroupDetailedResource's shape behind the PHP success
// envelope with the "Group details" message.
//
// The PHP AbstractGroupIdInRouteRequest::getGroupFromRoute resolves the
// route group first — Group::query()->findOrFail carries the SoftDeletes
// global scope and a missing or soft-deleted group throws the
// ModelNotFoundException the exception handler renders as the 404 — and
// only then checks the GroupPolicy@view against the route group. The port
// resolves the group the same way (the compat NotDeleted scope) and answers
// the 403 for a denied policy. A non-numeric id answers the same 404: the
// PHP findOrFail finds no row for an id no row carries (see
// port/packages/auth/deviations.md).
func GetUserGroup(r *web.Request) *web.Response {
	user := models.CurrentUser(r)

	id, err := r.PathInt("id")
	if err != nil {
		return web.Fail(&db.NotFoundError{Table: "groups"})
	}

	target, err := model.Query[Group]().
		Scope(compat.NotDeleted[Group]()).
		WhereEq("id", id).
		First(r)
	if err != nil {
		return web.Fail(err)
	}

	// The PHP UserGroupGetRequest::authorize() checks the GroupPolicy@view
	// against the route group.
	allowed, err := GroupCanView(r, user, &target)
	if err != nil {
		return web.Fail(err)
	}
	if !allowed {
		return unauthorized()
	}

	fields, err := newUserGroupDetailedResource(r, target)
	if err != nil {
		return web.Fail(err)
	}

	return compat.OK(fields, compat.T(r.Context(), "Group details", nil))
}