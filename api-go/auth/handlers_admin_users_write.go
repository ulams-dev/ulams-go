package auth

import (
	"errors"
	"net/http"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/compat"
	"app/models"
)

// This file ports the auth package's admin user update and delete handlers
// (task 101327): UserController@partialUpdateUser, @updateUser and
// @deleteUser (api/packages/auth/src/Http/Controllers/Admin/UserController.php),
// with the UserUpdateRequest and UserDeleteRequest rules and the
// UserPolicy@update and @delete checks the PHP requests' authorize() methods
// carry. The user service and repository are tasks 101303 and 101302 and the
// policies task 101309; this file only wires them to the routes. The
// responses go through the compat envelopes with the PHP messages; the
// resource shape lives in resources.go (newUserFullResource). See
// port/packages/auth/deviations.md.
//
// The PHP FormRequests carry the policy checks in their authorize() methods;
// the Go port runs the same checks through the package's policy functions
// (UserCanUpdate, UserCanDelete) before the validation step, answering the
// same 403 the PHP exception handler renders. Both requests resolve the
// route user before the policy check — the PHP
// AbstractUserIdInRouteRequest::getRouteUser() runs inside authorize() — so
// a missing or soft-deleted user answers the UserNotFoundException's 422
// "User Not Found" before the Gate check runs.

// --- PATCH / PUT api/admin/users/{id} ------------------------------------------

// AdminUserUpdateRequest is the input UserUpdateRequest validates into, the
// Go counterpart of Ulams\Auth\Http\Requests\Admin\UserUpdateRequest: the
// profile columns plus email, email_verified, password and roles. The PHP
// request's authorize() checks the UserPolicy@update against the route
// user; the handler runs the same check before the validation. The
// model-fields metadata rules (ModelFields::getFieldsMetadataRules) land
// with the model-fields package; the port validates the fixed rules only
// (see port/packages/auth/deviations.md).
type AdminUserUpdateRequest struct {
	FirstName *string `json:"first_name"`
	LastName  *string `json:"last_name"`
	// Email and Password are validation.Sometimes: the PHP rules carry
	// 'sometimes' plus 'required', so an absent key skips every rule and a
	// present null fails the required rule (the PHP test
	// testCanNotSetEmailToNull).
	Email         validation.Sometimes[*string] `json:"email"`
	EmailVerified *bool                         `json:"email_verified"`
	Password      validation.Sometimes[*string] `json:"password"`
	// Roles carries the PHP 'sometimes, array' rule: the slice type rejects
	// a non-array value at decode time, so the field carries no rule.
	Roles []any `json:"roles"`
}

// Rules validates the input the way UserUpdateRequest::rules does: the
// first and last name strings of at most 255 characters without HTML tags,
// required on PUT and optional on PATCH (the PHP requiredIfPut()), the
// email a required-if-sent unique string, the email_verified flag an
// optional boolean, the password the user's password rules
// (required-if-sent, string, min 6) and the roles an array. The email's
// unique rule ignores the route user's row and the soft-deleted rows, the
// way the PHP Rule::unique(User::query()->...)->ignore($id) does — the PHP
// User::query() carries the SoftDeletes global scope.
func (f *AdminUserUpdateRequest) Rules(r *web.Request) (validation.Rules, error) {
	id, err := r.PathInt("id")
	if err != nil {
		return validation.Rules{}, err
	}

	// The PHP requiredIfPut(): the first and last name are required on
	// PUT and optional on PATCH.
	isPut := r.Method == http.MethodPut

	return validation.For(f,
		rule.Field(&f.FirstName, rule.When(isPut, rule.Required), rule.String, rule.Max(255), NoHtmlTags{}),
		rule.Field(&f.LastName, rule.When(isPut, rule.Required), rule.String, rule.Max(255), NoHtmlTags{}),
		rule.Field(&f.Email, rule.Required, rule.String, rule.Email, rule.Max(255),
			rule.Unique("users", "email").Ignore(id).Where("deleted_at", nil)),
		rule.Field(&f.EmailVerified, rule.Boolean),
		rule.Field(&f.Password, rule.Required, rule.String, rule.Min(6)),
	), nil
}

// AdminPartialUpdateUser answers PATCH api/admin/users/{id}, the Go port of
// UserController@partialUpdateUser: it writes the columns the request
// carried (the UserUpdateDto's toArray filtered to the keys the request
// carried, the UserUpdateKeysDto gating the roles sync) onto the route
// user's row, writes the model-fields additional fields through the user
// service and answers the UserFullResource's shape behind the PHP success
// envelope with the "Updated user" message.
func AdminPartialUpdateUser(r *web.Request) *web.Response {
	user := models.CurrentUser(r)

	target, err := findAdminUser(r)
	if err != nil {
		return web.Fail(err)
	}

	// The PHP UserUpdateRequest::authorize() checks the UserPolicy@update
	// against the route user.
	allowed, err := UserCanUpdate(r, user, &target)
	if err != nil {
		return web.Fail(err)
	}
	if !allowed {
		return unauthorized()
	}

	if _, err := r.Validate[AdminUserUpdateRequest](); err != nil {
		return web.Fail(err)
	}

	// The PHP UserUpdateDto and UserUpdateKeysDto::instantiateFromRequest
	// read the body's user columns and the keys the request carried.
	dto, err := AdminUserUpdateFromRequest(r)
	if err != nil {
		return web.Fail(err)
	}

	keys, err := AdminUserUpdateKeysFromRequest(r)
	if err != nil {
		return web.Fail(err)
	}

	updated, err := NewUserService().PatchUsingDto(r, dto, keys, target.ID)
	if err != nil {
		return web.Fail(err)
	}

	// The PHP updateAdditionalFieldsFromRequest reads the request's values
	// for the user's additional fields; the port passes the request body
	// and the service keeps the keys the model-fields metadata names.
	body, err := r.Bind[map[string]any]()
	if err != nil {
		return web.Fail(err)
	}

	userService := NewUserService()
	if err := userService.UpdateAdditionalFieldsFromRequest(r, &updated, body); err != nil {
		return web.Fail(err)
	}

	fields, err := newUserFullResource(r, updated)
	if err != nil {
		return web.Fail(err)
	}

	return compat.OK(fields, compat.T(r.Context(), "Updated user", nil))
}

// AdminUpdateUser answers PUT api/admin/users/{id}, the Go port of
// UserController@updateUser: it writes the UserUpdateDto's columns onto the
// route user's row — the first and last name required by the request's
// rules — applies the admin columns (the email_verified flag, dispatching
// AccountConfirmed when it turns verified, and the roles) and answers the
// UserFullResource's shape behind the PHP success envelope with the
// "Updated user" message.
func AdminUpdateUser(r *web.Request) *web.Response {
	user := models.CurrentUser(r)

	target, err := findAdminUser(r)
	if err != nil {
		return web.Fail(err)
	}

	// The PHP UserUpdateRequest::authorize() checks the UserPolicy@update
	// against the route user.
	allowed, err := UserCanUpdate(r, user, &target)
	if err != nil {
		return web.Fail(err)
	}
	if !allowed {
		return unauthorized()
	}

	if _, err := r.Validate[AdminUserUpdateRequest](); err != nil {
		return web.Fail(err)
	}

	// The PHP UserUpdateDto::instantiateFromRequest reads the body's user
	// columns.
	dto, err := AdminUserUpdateFromRequest(r)
	if err != nil {
		return web.Fail(err)
	}

	updated, err := NewUserService().PutUsingDto(r, dto, target.ID)
	if err != nil {
		return web.Fail(err)
	}

	// The PHP updateAdditionalFieldsFromRequest reads the request's values
	// for the user's additional fields; the port passes the request body
	// and the service keeps the keys the model-fields metadata names.
	body, err := r.Bind[map[string]any]()
	if err != nil {
		return web.Fail(err)
	}

	userService := NewUserService()
	if err := userService.UpdateAdditionalFieldsFromRequest(r, &updated, body); err != nil {
		return web.Fail(err)
	}

	fields, err := newUserFullResource(r, updated)
	if err != nil {
		return web.Fail(err)
	}

	return compat.OK(fields, compat.T(r.Context(), "Updated user", nil))
}

// --- DELETE api/admin/users/{id} ------------------------------------------------

// AdminDeleteUser answers DELETE api/admin/users/{id}, the Go port of
// UserController@deleteUser: it soft-deletes the route user — the
// AccountDeleted event and its listeners (RevokeUserTokens,
// EmailAnonymisation, RemoveUserSocialAccounts, MaskUserData) run off the
// soft delete, the PHP model hook — and answers the PHP success envelope
// with the "User deleted" message.
//
// The PHP repository delete runs findOrFail before the soft delete, so the
// "User not deleted" 422 branch is dead code; the port answers the write's
// error instead (see port/packages/auth/deviations.md).
func AdminDeleteUser(r *web.Request) *web.Response {
	user := models.CurrentUser(r)

	target, err := findAdminUser(r)
	if err != nil {
		return web.Fail(err)
	}

	// The PHP UserDeleteRequest::authorize() checks the UserPolicy@delete
	// against the route user.
	allowed, err := UserCanDelete(r, user, &target)
	if err != nil {
		return web.Fail(err)
	}
	if !allowed {
		return unauthorized()
	}

	// The PHP userRepository->delete: findOrFail then the model's delete,
	// the users table soft-deleting. The soft delete fires the
	// AccountDeleted event through the model-event listeners.
	if err := compat.SoftDelete(r, &target); err != nil {
		return web.Fail(err)
	}

	return compat.OK(nil, "User deleted")
}

// findAdminUser resolves the route user the way the PHP
// AbstractUserIdInRouteRequest::getRouteUser does: the user of the id the
// route carries, the SoftDeletes global scope hiding the deleted rows, and
// a missing user answering the UserNotFoundException's 422 "User Not
// Found". A non-numeric id answers the same 422: the PHP find answers null
// for an id no row carries.
func findAdminUser(r *web.Request) (User, error) {
	id, err := r.PathInt("id")
	if err != nil {
		return User{}, NewUserNotFoundError("")
	}

	target, err := model.Query[User]().
		Scope(compat.NotDeleted[User]()).
		WhereEq("id", id).
		First(r)
	if err != nil {
		var notFound *db.NotFoundError
		if errors.As(err, &notFound) {
			return User{}, NewUserNotFoundError("")
		}

		return User{}, err
	}

	return target, nil
}