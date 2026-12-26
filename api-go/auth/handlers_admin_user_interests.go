package auth

import (
	"net/http"

	"go.laravel.com/model"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/compat"
	"app/models"
)

// This file ports the auth package's admin user interests handlers
// (task 101329): UserInterestsController@listUserInterests,
// @updateUserInterests, @addUserInterest and @deleteUserInterest
// (api/packages/auth/src/Http/Controllers/Admin/UserInterestsController.php),
// with the four admin FormRequests' rules and the UserPolicy@view and
// @updateInterests checks the PHP requests' authorize() methods carry. The
// user repository's interest helpers (UpdateInterestsUsingDto,
// AddInterestById, RemoveInterestById) are task 101302, the policies task
// 101309 and the contracts.Categories contract task 101302; this file only
// wires them to the routes. The responses go through the compat envelopes
// with the PHP "User interests" message; the resource shape lives in
// resources.go (newUserInterestCollection over newUserInterestResource).
// See port/packages/auth/deviations.md.
//
// The PHP FormRequests carry the policy checks in their authorize()
// methods; the Go port runs the same checks through the package's policy
// functions (UserCanView, UserCanUpdateInterests) before the validation
// step, answering the same 403 the PHP exception handler renders. All
// requests resolve the route user before the policy check — the PHP
// AbstractUserIdInRouteRequest::getRouteUser() runs inside authorize() —
// so a missing or soft-deleted user answers the UserNotFoundException's
// 422 "User Not Found" before the Gate check runs.
//
// The PHP controller catches the repository's exception and answers the
// 400 {"error": message} (badRequest, handlers_admin_user_settings.go);
// the Go port answers the write's error the same way.

// --- the request inputs ---------------------------------------------------------

// AdminUserInterestsUpdateRequest is the input the admin
// UserInterestsUpdateRequest validates into, the Go counterpart of
// Ulams\Auth\Http\Requests\Admin\UserInterestsUpdateRequest: the interests
// (category ids) the request replaces the route user's interests with. The
// PHP rules carry interests (required, array) and interests.* (integer,
// exists:categories,id); the Go port validates the list the same way — the
// list required (the framework's required rule fails for an empty list,
// the PHP required rule's empty-array failure, so the admin request's
// missing min:1 changes nothing) and every item an integer the
// contracts.Categories contract confirms (CategoryExists, the PHP
// exists:categories,id rule). The PHP request's authorize() checks the
// UserPolicy@updateInterests against the route user; the handler runs the
// same check before the validation. The parent request's id rules
// (required, exists:users,id) are covered by the handler's route-user
// lookup, which answers the same 422 for a missing id.
type AdminUserInterestsUpdateRequest struct {
	Interests []int64 `json:"interests"`
}

// Rules validates the input the way the admin UserInterestsUpdateRequest's
// interests rule does: the interests a required list of category ids,
// every id an integer the categories contract confirms (see
// CategoryExists).
func (f *AdminUserInterestsUpdateRequest) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Interests, rule.Required, rule.Each(rule.Integer, CategoryExists{})),
	)
}

// AdminUserInterestAddRequest is the input the admin UserInterestAddRequest
// validates into, the Go counterpart of
// Ulams\Auth\Http\Requests\Admin\UserInterestAddRequest: the interest id
// the request adds to the route user's interests. The PHP rules carry
// interest_id (required, exists:categories,id); the Go port validates the
// id the same way — a required integer the contracts.Categories contract
// confirms (CategoryExists). The PHP request's authorize() checks the
// UserPolicy@updateInterests against the route user; the handler runs the
// same check before the validation.
type AdminUserInterestAddRequest struct {
	InterestID int64 `json:"interest_id"`
}

// Rules validates the input the way UserInterestAddRequest's interest_id
// rule does: the id a required category id the categories contract
// confirms (see CategoryExists).
func (f *AdminUserInterestAddRequest) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.InterestID, rule.Required, CategoryExists{}),
	)
}

// AdminUserInterestDeleteRequest is the input the admin
// UserInterestDeleteRequest validates into, the Go counterpart of
// Ulams\Auth\Http\Requests\Admin\UserInterestDeleteRequest: the interest
// id the route carries. The PHP request's prepareForValidation merges the
// route's interest_id into the input and its rules carry interest_id
// (required, exists:categories,id); the port fills the struct from the
// route parameter and validates it the same way — a required integer the
// contracts.Categories contract confirms (CategoryExists). The PHP request's
// authorize() checks the UserPolicy@updateInterests against the route user;
// the handler runs the same check before the validation.
type AdminUserInterestDeleteRequest struct {
	InterestID int64 `json:"interest_id"`
}

// Rules validates the input the way UserInterestDeleteRequest's
// interest_id rule does: the id a required category id the categories
// contract confirms (see CategoryExists).
func (f *AdminUserInterestDeleteRequest) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.InterestID, rule.Required, CategoryExists{}),
	)
}

// --- GET api/admin/users/{id}/interests -----------------------------------------

// AdminListUserInterests answers GET api/admin/users/{id}/interests, the
// Go port of UserInterestsController@listUserInterests: the route user's
// interests behind the PHP success envelope with the "User interests"
// message. The PHP answers the UserInterestCollection of the refreshed
// user's interests relation; the port reads the same relation and renders
// it through contracts.Categories (newUserInterestCollection).
func AdminListUserInterests(r *web.Request) *web.Response {
	user := models.CurrentUser(r)

	// The PHP UserInterestsListRequest::authorize() resolves the route
	// user (getRouteUser, the UserNotFoundException's 422 for a missing
	// one) and then checks the UserPolicy@view against it.
	target, err := findAdminUser(r)
	if err != nil {
		return web.Fail(err)
	}

	allowed, err := UserCanView(r, user, &target)
	if err != nil {
		return web.Fail(err)
	}
	if !allowed {
		return unauthorized()
	}

	// The PHP generateUserInterestsCollectionResponse refreshes the user
	// and answers its interests relation; the port reads the same rows.
	interests, err := model.Related[CategoryInterest](&target, "interests").Get(r)
	if err != nil {
		return web.Fail(err)
	}

	return adminUserInterestsResponse(r, interests)
}

// --- PUT api/admin/users/{id}/interests -----------------------------------------

// AdminUpdateUserInterests answers PUT api/admin/users/{id}/interests, the
// Go port of UserInterestsController@updateUserInterests: it replaces the
// route user's interests with the request's (the repository's
// updateInterestsUsingDto — the pivot sync) and answers the user's
// interests behind the PHP success envelope with the "User interests"
// message. The PHP controller catches the repository's exception and
// answers the 400 {"error": message} (badRequest); the Go port answers the
// write's error the same way.
func AdminUpdateUserInterests(r *web.Request) *web.Response {
	user := models.CurrentUser(r)

	// The PHP admin UserInterestsUpdateRequest::authorize() resolves the
	// route user (getRouteUser) and then checks the UserPolicy@
	// updateInterests against it.
	target, err := findAdminUser(r)
	if err != nil {
		return web.Fail(err)
	}

	allowed, err := UserCanUpdateInterests(r, user, &target)
	if err != nil {
		return web.Fail(err)
	}
	if !allowed {
		return unauthorized()
	}

	if _, err := r.Validate[AdminUserInterestsUpdateRequest](); err != nil {
		return web.Fail(err)
	}

	// The PHP UserUpdateInterestsDto::instantiateFromRequest plucks the
	// request's interests list into the deduplicating DTO.
	dto, err := UserUpdateInterestsFromRequest(r)
	if err != nil {
		return web.Fail(err)
	}

	// The PHP updateInterestsUsingDto syncs the user's interests to the
	// DTO's list; the repository answers the user's interests, the rows
	// the PHP $user->refresh() + interests relation read.
	interests, err := NewUserRepository().UpdateInterestsUsingDto(r, &target, dto)
	if err != nil {
		return badRequest(err)
	}

	return adminUserInterestsResponse(r, interests)
}

// --- POST api/admin/users/{id}/interests ----------------------------------------

// AdminAddUserInterest answers POST api/admin/users/{id}/interests, the Go
// port of UserInterestsController@addUserInterest: it links the interest to
// the route user without detaching the others (the repository's
// addInterestById — the pivot syncWithoutDetaching) and answers the user's
// interests behind the PHP success envelope with the "User interests"
// message. The PHP controller catches the repository's exception and
// answers the 400 {"error": message} (badRequest); the Go port answers the
// write's error the same way.
func AdminAddUserInterest(r *web.Request) *web.Response {
	user := models.CurrentUser(r)

	// The PHP admin UserInterestAddRequest::authorize() resolves the
	// route user (getRouteUser) and then checks the UserPolicy@
	// updateInterests against it.
	target, err := findAdminUser(r)
	if err != nil {
		return web.Fail(err)
	}

	allowed, err := UserCanUpdateInterests(r, user, &target)
	if err != nil {
		return web.Fail(err)
	}
	if !allowed {
		return unauthorized()
	}

	form, err := r.Validate[AdminUserInterestAddRequest]()
	if err != nil {
		return web.Fail(err)
	}

	// The PHP addInterestById links the interest without detaching the
	// others; the repository answers the user's interests, the rows the
	// PHP $user->refresh() + interests relation read.
	interests, err := NewUserRepository().AddInterestById(r, &target, form.InterestID)
	if err != nil {
		return badRequest(err)
	}

	return adminUserInterestsResponse(r, interests)
}

// --- DELETE api/admin/users/{id}/interests/{interest_id} ------------------------

// AdminDeleteUserInterest answers DELETE
// api/admin/users/{id}/interests/{interest_id}, the Go port of
// UserInterestsController@deleteUserInterest: it unlinks the interest from
// the route user (the repository's removeInterestById — the pivot detach)
// and answers the user's remaining interests behind the PHP success
// envelope with the "User interests" message. The PHP controller catches
// the repository's exception and answers the 400 {"error": message}
// (badRequest); the Go port answers the write's error the same way.
func AdminDeleteUserInterest(r *web.Request) *web.Response {
	user := models.CurrentUser(r)

	// The PHP admin UserInterestDeleteRequest::authorize() resolves the
	// route user (getRouteUser) and then checks the UserPolicy@
	// updateInterests against it.
	target, err := findAdminUser(r)
	if err != nil {
		return web.Fail(err)
	}

	allowed, err := UserCanUpdateInterests(r, user, &target)
	if err != nil {
		return web.Fail(err)
	}
	if !allowed {
		return unauthorized()
	}

	// The PHP UserInterestDeleteRequest's prepareForValidation merges the
	// route's interest_id into the input; the port fills the form from the
	// route parameter. A non-numeric id stays zero and the validation
	// fails for it, the PHP exists rule's 422 for an id that names no
	// category row.
	form := AdminUserInterestDeleteRequest{}
	if id, err := r.PathInt("interest_id"); err == nil {
		form.InterestID = id
	}

	// The PHP FormRequest answers the 422 for a failed validation; the
	// port validates the filled form the same way (the social handlers'
	// route-and-query validation, deviation 104).
	errs, err := validation.Validate(r, &form)
	if err != nil {
		return web.Fail(err)
	}
	if len(errs) > 0 {
		return compat.Error(http.StatusUnprocessableEntity, "The given data was invalid.", errs)
	}

	// The PHP removeInterestById unlinks the interest; the repository
	// answers the user's remaining interests, the rows the PHP
	// $user->refresh() + interests relation read.
	interests, err := NewUserRepository().RemoveInterestById(r, &target, form.InterestID)
	if err != nil {
		return badRequest(err)
	}

	return adminUserInterestsResponse(r, interests)
}

// --- the shared response --------------------------------------------------------

// adminUserInterestsResponse answers the PHP
// generateUserInterestsCollectionResponse: the user's interests behind the
// success envelope with the "User interests" message, the collection the
// UserInterestCollection renders. The PHP builds the response outside the
// controller's catch branch, so a contract failure here is a 500, the PHP
// exception's rendering.
func adminUserInterestsResponse(r *web.Request, interests []CategoryInterest) *web.Response {
	collection, err := newUserInterestCollection(r, interests)
	if err != nil {
		return web.Fail(err)
	}

	return compat.OK(collection, compat.T(r.Context(), "User interests", nil))
}