package auth

import (
	"context"
	"net/http"

	"go.laravel.com/model"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/compat"
	"app/models"
)

// This file ports the auth package's user group member handlers (task
// 101332): UserGroupsController@addMember and @removeMember
// (api/packages/auth/src/Http/Controllers/Admin/UserGroupsController.php),
// with the UserGroupMemberAddRequest and UserGroupMemberRemoveRequest rules
// and the GroupPolicy@addMember and @removeMember checks the PHP requests'
// authorize() methods carry. The group service (addMember/removeMember and
// the UserAddedToGroup / UserRemovedFromGroup events) is task 101304 and
// the policies task 101309; this file only wires them to the routes. The
// responses go through the compat envelopes with the PHP messages; the
// member resource shape lives in resources.go (newUserResource). See
// port/packages/auth/deviations.md.
//
// The PHP FormRequests carry the policy checks in their authorize()
// methods; the Go port runs the same checks through the package's policy
// functions (GroupCanAddMember, GroupCanRemoveMember) before the
// validation step, answering the same 403 the PHP exception handler
// renders. Both requests resolve the route group before the policy check —
// the PHP AbstractGroupIdInRouteRequest::getGroupFromRoute() runs inside
// authorize() — so a missing or soft-deleted group answers the
// ModelNotFoundException's 404 before the Gate check runs, and the
// requests' inherited id rule (required, exists:groups,id) stays dead code
// the way the PHP one is.

// --- POST api/admin/user-groups/{id}/members/ -----------------------------------

// UserGroupMemberAddRequest is the input UserGroupMemberAddRequest
// validates into, the Go counterpart of
// Ulams\Auth\Http\Requests\Admin\UserGroupMemberAddRequest: the id of the
// user the request adds to the route group. The PHP request inherits the
// id rule (required, exists:groups,id) from the
// AbstractGroupIdInRouteRequest; it stays dead code — authorize()'s
// findOrFail throws before the validation does — and the port omits it
// (see port/packages/auth/deviations.md).
type UserGroupMemberAddRequest struct {
	UserID int64 `json:"user_id"`
}

// Rules validates the input the way UserGroupMemberAddRequest::rules does:
// the user_id a required id of an existing user — the PHP exists rule
// reads the users table directly, the soft-deleted rows included.
func (f *UserGroupMemberAddRequest) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.UserID, rule.Required, rule.Exists("users", "id")),
	)
}

// AddUserGroupMember answers POST api/admin/user-groups/{id}/members/, the
// Go port of UserGroupsController@addMember: it attaches the request's
// user to the route group — the UserAddedToGroup event fires — and answers
// the group's members behind the PHP success envelope with the "User added
// to group" message. The PHP sendResponseForResource answers a collection
// with the 200 sendResponse carries; its 201 branch needs a recently
// created single model, which a collection never is.
//
// The PHP route carries the trailing slash; the Go kernel drops a trailing
// slash from the request path, so the route registers without it and both
// forms reach the handler (see port/packages/auth/deviations.md).
func AddUserGroupMember(r *web.Request) *web.Response {
	user := models.CurrentUser(r)

	// The PHP UserGroupMemberAddRequest::authorize() resolves the route
	// group first — AbstractGroupIdInRouteRequest::getGroupFromRoute, the
	// findOrFail carrying the SoftDeletes scope — and then checks the
	// GroupPolicy@addMember against it.
	group, err := findUserGroupFromRoute(r)
	if err != nil {
		return web.Fail(err)
	}

	allowed, err := GroupCanAddMember(r, user, &group)
	if err != nil {
		return web.Fail(err)
	}
	if !allowed {
		return unauthorized()
	}

	form, err := r.Validate[UserGroupMemberAddRequest]()
	if err != nil {
		return web.Fail(err)
	}

	// The PHP getUserFromInput: User::query()->findOrFail($request->
	// input('user_id')). The validation's exists rule guarantees the row
	// (soft-deleted rows included); the findOrFail's SoftDeletes scope
	// hides them, so a soft-deleted user answers the 404 the PHP
	// ModelNotFoundException does.
	member, err := model.Query[User]().
		Scope(compat.NotDeleted[User]()).
		WhereEq("id", form.UserID).
		First(r)
	if err != nil {
		return web.Fail(err)
	}

	// The PHP userGroupService->addMember: the pivot attach, the
	// UserAddedToGroup event and the group's members, the PHP
	// $group->refresh()->users.
	members, err := NewUserGroupService().AddMember(r, &group, &member)
	if err != nil {
		return web.Fail(err)
	}

	fields, err := newUserResourceCollection(r, members)
	if err != nil {
		return web.Fail(err)
	}

	return compat.OK(fields, compat.T(r.Context(), "User added to group", nil))
}

// --- DELETE api/admin/user-groups/{id}/members/{user_id} ------------------------

// UserGroupMemberRemoveRequest is the input UserGroupMemberRemoveRequest
// validates into, the Go counterpart of
// Ulams\Auth\Http\Requests\Admin\UserGroupMemberRemoveRequest: the id of
// the user the request removes from the route group. The PHP request's
// prepareForValidation merges the route's user_id into the input; the port
// fills the form from the route parameter the same way. The request
// inherits the id rule (required, exists:groups,id) from the
// AbstractGroupIdInRouteRequest; it stays dead code — authorize()'s
// findOrFail throws before the validation does — and the port omits it
// (see port/packages/auth/deviations.md).
type UserGroupMemberRemoveRequest struct {
	UserID int64 `json:"user_id"`
}

// Rules validates the input the way UserGroupMemberRemoveRequest::rules
// does: the user_id a required id of an existing user — the PHP exists
// rule reads the users table directly, the soft-deleted rows included.
func (f *UserGroupMemberRemoveRequest) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.UserID, rule.Required, rule.Exists("users", "id")),
	)
}

// RemoveUserGroupMember answers DELETE api/admin/user-groups/{id}/members/
// {user_id}, the Go port of UserGroupsController@removeMember: it detaches
// the route user from the route group — the UserRemovedFromGroup event
// fires — and answers the group's remaining members behind the PHP success
// envelope with the "User removed from group" message.
func RemoveUserGroupMember(r *web.Request) *web.Response {
	user := models.CurrentUser(r)

	// The PHP UserGroupMemberRemoveRequest::authorize() resolves the route
	// group first — AbstractGroupIdInRouteRequest::getGroupFromRoute, the
	// findOrFail carrying the SoftDeletes scope — and then checks the
	// GroupPolicy@removeMember against it.
	group, err := findUserGroupFromRoute(r)
	if err != nil {
		return web.Fail(err)
	}

	allowed, err := GroupCanRemoveMember(r, user, &group)
	if err != nil {
		return web.Fail(err)
	}
	if !allowed {
		return unauthorized()
	}

	// The PHP UserGroupMemberRemoveRequest's prepareForValidation merges
	// the route's user_id into the input; the port fills the form from the
	// route parameter. A non-numeric id stays zero and the validation
	// fails for it, the PHP exists rule's 422 for an id that names no user
	// row (the interests handlers' route-parameter validation, deviation
	// 104).
	form := UserGroupMemberRemoveRequest{}
	if id, err := r.PathInt("user_id"); err == nil {
		form.UserID = id
	}

	// The PHP FormRequest answers the 422 for a failed validation; the
	// port validates the filled form the same way.
	errs, err := validation.Validate(r, &form)
	if err != nil {
		return web.Fail(err)
	}
	if len(errs) > 0 {
		return compat.Error(http.StatusUnprocessableEntity, "The given data was invalid.", errs)
	}

	// The PHP getUserFromRoute: User::query()->findOrFail($request->
	// route('user_id')). The validation's exists rule guarantees the row
	// (soft-deleted rows included); the findOrFail's SoftDeletes scope
	// hides them, so a soft-deleted user answers the 404 the PHP
	// ModelNotFoundException does.
	member, err := model.Query[User]().
		Scope(compat.NotDeleted[User]()).
		WhereEq("id", form.UserID).
		First(r)
	if err != nil {
		return web.Fail(err)
	}

	// The PHP userGroupService->removeMember: the pivot detach, the
	// UserRemovedFromGroup event and the group's remaining members, the
	// PHP $group->refresh()->users.
	members, err := NewUserGroupService().RemoveMember(r, &group, &member)
	if err != nil {
		return web.Fail(err)
	}

	fields, err := newUserResourceCollection(r, members)
	if err != nil {
		return web.Fail(err)
	}

	return compat.OK(fields, compat.T(r.Context(), "User removed from group", nil))
}

// newUserResourceCollection renders the members behind the PHP
// UserResource::collection: one UserResource's shape per member, in the
// order the service answers them.
func newUserResourceCollection(ctx context.Context, members []User) ([]map[string]any, error) {
	fields := make([]map[string]any, 0, len(members))
	for _, member := range members {
		resource, err := newUserResource(ctx, member)
		if err != nil {
			return nil, err
		}

		fields = append(fields, resource)
	}

	return fields, nil
}