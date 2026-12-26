package auth

import (
	"net/http"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/compat"
	"app/models"
)

// This file ports the auth package's user group write handlers (task
// 101331): UserGroupsController@createGroup, @updateGroup and @deleteGroup
// (api/packages/auth/src/Http/Controllers/Admin/UserGroupsController.php),
// with the UserGroupCreateRequest and UserGroupUpdateRequest rules and the
// GroupPolicy@create, @update and @delete checks the PHP requests'
// authorize() methods carry. The group service and repository are task
// 101304 and the policies task 101309; this file only wires them to the
// routes. The responses go through the compat envelopes with the PHP
// messages; the resource shape lives in resources.go
// (newUserGroupDetailedResource) and the request DTO in dtos.go
// (UserGroupFromRequest). See port/packages/auth/deviations.md.
//
// The PHP FormRequests carry the policy checks in their authorize()
// methods; the Go port runs the same checks through the package's policy
// functions (GroupCanCreate, GroupCanUpdate, GroupCanDelete) before the
// validation step, answering the same 403 the PHP exception handler
// renders. The update and delete requests resolve the route group before
// the policy check — the PHP AbstractGroupIdInRouteRequest::
// getGroupFromRoute() runs inside authorize() — so a missing or
// soft-deleted group answers the ModelNotFoundException's 404 before the
// Gate check runs, and the requests' inherited id rule (required,
// exists:groups,id) stays dead code the way the PHP one is.

// --- POST api/admin/user-groups ------------------------------------------------

// UserGroupCreateRequest is the input UserGroupCreateRequest validates
// into, the Go counterpart of
// Ulams\Auth\Http\Requests\Admin\UserGroupCreateRequest: the group's name,
// its parent id and the registerable flag. The PHP request's authorize()
// checks the GroupPolicy@create against the signed-in user; the handler
// runs the same check before the validation.
type UserGroupCreateRequest struct {
	Name         string `json:"name"`
	ParentID     *int64 `json:"parent_id"`
	Registerable *bool  `json:"registerable"`
}

// Rules validates the input the way UserGroupCreateRequest::rules does:
// the name a required string, the parent_id an optional integer naming an
// existing group — the PHP Rule::exists reads the table directly, the
// soft-deleted rows included — and the registerable flag an optional
// boolean. The ordinary rules skip a nil pointer, the PHP 'nullable' does.
func (f *UserGroupCreateRequest) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Name, rule.Required, rule.String),
		rule.Field(&f.ParentID, rule.Integer, rule.Exists("groups", "id")),
		rule.Field(&f.Registerable, rule.Boolean),
	)
}

// CreateUserGroup answers POST api/admin/user-groups, the Go port of
// UserGroupsController@createGroup: it stores the group the request
// describes and answers the UserGroupDetailedResource's shape behind the
// PHP success envelope with the "Group created" message and the 201 the
// PHP sendResponseForResource answers a recently created model.
func CreateUserGroup(r *web.Request) *web.Response {
	user := models.CurrentUser(r)

	// The PHP UserGroupCreateRequest::authorize() checks the
	// GroupPolicy@create: the user may create groups when it holds
	// user-group_create.
	allowed, err := GroupCanCreate(r, user)
	if err != nil {
		return web.Fail(err)
	}
	if !allowed {
		return unauthorized()
	}

	if _, err := r.Validate[UserGroupCreateRequest](); err != nil {
		return web.Fail(err)
	}

	// The PHP UserGroupDto::instantiateFromRequest reads the body's group
	// columns: the name, the registerable flag (default false) and the
	// parent id (nil when the request carries none).
	dto, err := UserGroupFromRequest(r)
	if err != nil {
		return web.Fail(err)
	}

	group, err := NewUserGroupService().Create(r, dto)
	if err != nil {
		return web.Fail(err)
	}

	fields, err := newUserGroupDetailedResource(r, group)
	if err != nil {
		return web.Fail(err)
	}

	return compat.OK(fields, compat.T(r.Context(), "Group created", nil)).
		WithStatus(compat.StatusCreated)
}

// --- PUT / PATCH api/admin/user-groups/{id} ------------------------------------

// UserGroupUpdateRequest is the input UserGroupUpdateRequest validates
// into, the Go counterpart of
// Ulams\Auth\Http\Requests\Admin\UserGroupUpdateRequest: the group's name,
// its parent id and the registerable flag — the same rules the create
// request carries. The PHP request's authorize() checks the
// GroupPolicy@update against the route group; the handler resolves the
// route group and runs the same check before the validation. The request
// inherits the id rule (required, exists:groups,id) from the
// AbstractGroupIdInRouteRequest; it stays dead code — authorize()'s
// findOrFail throws before the validation does — and the port omits it
// (see port/packages/auth/deviations.md).
type UserGroupUpdateRequest struct {
	Name         string `json:"name"`
	ParentID     *int64 `json:"parent_id"`
	Registerable *bool  `json:"registerable"`
}

// Rules validates the input the way UserGroupUpdateRequest::rules does:
// the name a required string, the parent_id an optional integer naming an
// existing group and the registerable flag an optional boolean. The rules
// do not differ between PUT and PATCH — the PHP routes map both verbs to
// the same updateGroup handler and the same request.
func (f *UserGroupUpdateRequest) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Name, rule.Required, rule.String),
		rule.Field(&f.ParentID, rule.Integer, rule.Exists("groups", "id")),
		rule.Field(&f.Registerable, rule.Boolean),
	)
}

// UpdateUserGroup answers PUT and PATCH api/admin/user-groups/{id}, the Go
// port of UserGroupsController@updateGroup: it writes the request's group
// columns onto the route group's row and answers the
// UserGroupDetailedResource's shape behind the PHP success envelope with
// the "Group updated" message. The PHP routes map both verbs to the same
// handler and the same request; the port registers both verbs on this one
// handler (see port/packages/auth/deviations.md).
//
// The PHP update writes the DTO's attributes — the name, the registerable
// flag (false when the request carries none) and the parent id (null when
// the request carries none) — so an update without a registerable flag
// clears it and an update without a parent_id detaches the group from its
// parent, the way the PHP $request->input defaults do.
func UpdateUserGroup(r *web.Request) *web.Response {
	user := models.CurrentUser(r)

	// The PHP UserGroupUpdateRequest::authorize() resolves the route group
	// first — AbstractGroupIdInRouteRequest::getGroupFromRoute, the
	// findOrFail carrying the SoftDeletes scope — and then checks the
	// GroupPolicy@update against it.
	target, err := findUserGroupFromRoute(r)
	if err != nil {
		return web.Fail(err)
	}

	allowed, err := GroupCanUpdate(r, user, &target)
	if err != nil {
		return web.Fail(err)
	}
	if !allowed {
		return unauthorized()
	}

	if _, err := r.Validate[UserGroupUpdateRequest](); err != nil {
		return web.Fail(err)
	}

	// The PHP UserGroupDto::instantiateFromRequest reads the body's group
	// columns.
	dto, err := UserGroupFromRequest(r)
	if err != nil {
		return web.Fail(err)
	}

	updated, err := NewUserGroupService().Update(r, &target, dto)
	if err != nil {
		return web.Fail(err)
	}

	fields, err := newUserGroupDetailedResource(r, updated)
	if err != nil {
		return web.Fail(err)
	}

	return compat.OK(fields, compat.T(r.Context(), "Group updated", nil))
}

// --- DELETE api/admin/user-groups/{id} -----------------------------------------

// DeleteUserGroup answers DELETE api/admin/user-groups/{id}, the Go port
// of UserGroupsController@deleteGroup: it soft-deletes the route group —
// the PHP Group soft-deletes, so the repository stamps deleted_at and the
// group stays a row — and answers the PHP success envelope with the "Group
// deleted" message. The service's delete answers false only when no row
// was removed; the handler resolves the group before the delete, so that
// branch is dead code the way the PHP one is (the repository's findOrFail
// throws first), and the port keeps it for the shape (see
// port/packages/auth/deviations.md).
func DeleteUserGroup(r *web.Request) *web.Response {
	user := models.CurrentUser(r)

	// The PHP UserGroupDeleteRequest::authorize() resolves the route group
	// first — AbstractGroupIdInRouteRequest::getGroupFromRoute, the
	// findOrFail carrying the SoftDeletes scope — and then checks the
	// GroupPolicy@delete against it.
	target, err := findUserGroupFromRoute(r)
	if err != nil {
		return web.Fail(err)
	}

	allowed, err := GroupCanDelete(r, user, &target)
	if err != nil {
		return web.Fail(err)
	}
	if !allowed {
		return unauthorized()
	}

	// The PHP userGroupService->delete: the repository's findOrFail then
	// the model's delete, the groups table soft-deleting.
	deleted, err := NewUserGroupService().Delete(r, &target)
	if err != nil {
		return web.Fail(err)
	}
	if !deleted {
		return compat.Error(http.StatusUnprocessableEntity, "Group not deleted", nil)
	}

	return compat.OK(nil, compat.T(r.Context(), "Group deleted", nil))
}

// findUserGroupFromRoute resolves the route group the way the PHP
// AbstractGroupIdInRouteRequest::getGroupFromRoute does: the group of the
// id the route carries, the SoftDeletes global scope hiding the deleted
// rows, and a missing group answering the ModelNotFoundException's 404. A
// non-numeric id answers the same 404, the MySQL branch of the PHP
// behaviour (deviation 143).
func findUserGroupFromRoute(r *web.Request) (Group, error) {
	id, err := r.PathInt("id")
	if err != nil {
		return Group{}, &db.NotFoundError{Table: "groups"}
	}

	target, err := model.Query[Group]().
		Scope(compat.NotDeleted[Group]()).
		WhereEq("id", id).
		First(r)
	if err != nil {
		return Group{}, err
	}

	return target, nil
}