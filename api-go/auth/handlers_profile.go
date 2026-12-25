package auth

import (
	"fmt"
	"net/http"

	"go.laravel.com/db"
	"go.laravel.com/event"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/compat"
	"app/models"
)

// This file ports the auth package's profile self-management handlers
// (task 101318): ProfileAPIController@me, @update, @updateAuthData and
// @updatePassword (api/packages/auth/src/Http/Controllers/
// ProfileAPIController.php), with the four FormRequests' rules (MyProfile-
// Request, ProfileUpdateRequest, ProfileUpdateAuthDataRequest,
// ProfileUpdatePasswordRequest). Each handler is a
// func(r *web.Request) *web.Response the routes register (routes.go); the
// responses go through the compat envelopes with the PHP messages and
// status codes.
//
// The PHP FormRequests carry the policy checks in their authorize()
// methods (UserPolicy@view and @update against the signed-in user
// themselves); the Go port runs the same checks through the package's
// policy functions (UserCanView, UserCanUpdate) before the validation step,
// answering the same 403 the PHP exception handler renders (unauthorized).
// The model-fields additional fields go through contracts.ModelFields —
// the model-fields package is not ported; see
// port/packages/auth/deviations.md.

// --- GET api/profile/me ------------------------------------------------------

// MyProfileRequest is the input MyProfileRequest validates into, the Go
// counterpart of Ulams\Auth\Http\Requests\MyProfileRequest: the PHP request
// carries no rules (rules() returns an empty array) and its authorize()
// checks the UserPolicy@view against the signed-in user themselves. The
// struct carries no fields; the handler runs the validation step the PHP
// FormRequest does and answers the policy's 403 for a user without the
// read-self permission.
type MyProfileRequest struct{}

// Rules validates the input the way MyProfileRequest::rules does: no rules,
// the empty array the PHP request returns.
func (f *MyProfileRequest) Rules() validation.Rules {
	return validation.For(f)
}

// Me answers GET api/profile/me, the Go port of
// ProfileAPIController@me: the signed-in user's own profile, the
// UserFullResource's shape behind the PHP success envelope with the "My
// profile" message. The PHP request loads the user with the interests and
// interests.parent relations; the port loads the interests the same way —
// the Go user resource renders the interests through contracts.Categories
// from the pivot, and the categories placeholder model carries no parent
// relation (see port/packages/auth/deviations.md).
func Me(r *web.Request) *web.Response {
	user := models.CurrentUser(r)

	// The PHP MyProfileRequest::authorize() checks the UserPolicy@view
	// against the signed-in user themselves.
	allowed, err := UserCanView(r, user, &User{User: *user})
	if err != nil {
		return web.Fail(err)
	}
	if !allowed {
		return unauthorized()
	}

	if _, err := r.Validate[MyProfileRequest](); err != nil {
		return web.Fail(err)
	}

	repo := NewUserRepository()
	profile, err := repo.FindByIdWithRelations(r, user.ID, "interests")
	if err != nil {
		return web.Fail(err)
	}
	if profile == nil {
		// The PHP findByIdWithRelations answers null for a trashed user and
		// the resource renders it; the port answers the 404 the missing row
		// carries (see port/packages/auth/deviations.md).
		return web.Fail(&db.NotFoundError{Table: "users"})
	}

	fields, err := newUserFullResource(r, *profile)
	if err != nil {
		return web.Fail(err)
	}

	return compat.OK(fields, compat.T(r.Context(), "My profile", nil))
}

// --- PUT api/profile/me ------------------------------------------------------

// ProfileUpdateRequest is the input ProfileUpdateRequest validates into,
// the Go counterpart of Ulams\Auth\Http\Requests\ProfileUpdateRequest: the
// profile columns the request validates. The PHP rules carry first_name and
// last_name (string, max 255, no HTML tags), age (numeric) and gender (in
// the GenderType values); country, city, street, postcode and phone carry
// no rules and the port validates no rules for them either. The model-
// fields additional fields' rules (the PHP getFieldsMetadataRules with the
// sometimes prefix) land with the model-fields package; the port writes the
// additional fields through contracts.ModelFields unvalidated (see
// port/packages/auth/deviations.md).
type ProfileUpdateRequest struct {
	FirstName *string `json:"first_name"`
	LastName  *string `json:"last_name"`
	Age       *int64  `json:"age"`
	Gender    *int64  `json:"gender"`
}

// Rules validates the input the way ProfileUpdateRequest::rules does: the
// first and last name text of at most 255 characters without HTML tags, the
// age a number and the gender one of the GenderType values.
func (f *ProfileUpdateRequest) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.FirstName, rule.String, rule.Max(255), NoHtmlTags{}),
		rule.Field(&f.LastName, rule.String, rule.Max(255), NoHtmlTags{}),
		rule.Field(&f.Age, rule.Numeric),
		rule.Field(&f.Gender, rule.In(GenderMale, GenderFemale)),
	)
}

// Update answers PUT api/profile/me, the Go port of
// ProfileAPIController@update: it writes the profile columns the request
// carried (the UserUpdateDto's toArray, filtered to the keys the request
// carried) onto the signed-in user's row, writes the model-fields
// additional fields through contracts.ModelFields and answers the
// UserFullResource's shape behind the PHP success envelope with the
// "Updated profile" message.
func Update(r *web.Request) *web.Response {
	user := models.CurrentUser(r)

	// The PHP ProfileUpdateRequest::authorize() checks the UserPolicy@update
	// against the signed-in user themselves.
	allowed, err := UserCanUpdate(r, user, &User{User: *user})
	if err != nil {
		return web.Fail(err)
	}
	if !allowed {
		return unauthorized()
	}

	if _, err := r.Validate[ProfileUpdateRequest](); err != nil {
		return web.Fail(err)
	}

	dto, err := UserUpdateFromRequest(r)
	if err != nil {
		return web.Fail(err)
	}

	attributes, ok := dto.ToArray().(map[string]any)
	if !ok {
		return web.Fail(fmt.Errorf("auth: the profile update DTO's toArray is not a map"))
	}

	repo := NewUserRepository()
	updated, err := repo.Update(r, attributes, user.ID)
	if err != nil {
		return web.Fail(err)
	}

	// The PHP updateAdditionalFieldsFromRequest reads the request's values
	// for the user's additional fields; the port passes the request body and
	// the service keeps the keys the model-fields metadata names.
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

	return compat.OK(fields, compat.T(r.Context(), "Updated profile", nil))
}

// --- PUT api/profile/me-auth -------------------------------------------------

// ProfileUpdateAuthDataRequest is the input ProfileUpdateAuthDataRequest
// validates into, the Go counterpart of
// Ulams\Auth\Http\Requests\ProfileUpdateAuthDataRequest: the auth data the
// request updates — the e-mail address, required and an e-mail address.
type ProfileUpdateAuthDataRequest struct {
	Email string `json:"email"`
}

// Rules validates the input the way ProfileUpdateAuthDataRequest::rules
// does: the email a required e-mail address.
func (f *ProfileUpdateAuthDataRequest) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Email, rule.Required, rule.String, rule.Email),
	)
}

// UpdateAuthData answers PUT api/profile/me-auth, the Go port of
// ProfileAPIController@updateAuthData: it writes the new e-mail onto the
// signed-in user's row and answers the UserFullResource's shape behind the
// PHP success envelope with the "Updated email" message. The PHP
// userRepository::update always answers the model (findOrFail throws when
// the row is missing), so the "Email not updated" 422 branch is dead code;
// the port answers the write's error instead (see
// port/packages/auth/deviations.md).
//
// The port additionally auto-verifies the new e-mail and fires the
// AccountConfirmed event while the tenant's ulams_auth.auto_verified_email
// config carries the enabled flag — the Go counterpart of the registration
// flow's auto-verification branch, the task's profile-auth-data behaviour
// (see port/packages/auth/deviations.md).
func UpdateAuthData(r *web.Request) *web.Response {
	user := models.CurrentUser(r)

	// The PHP ProfileUpdateAuthDataRequest::authorize() checks the
	// UserPolicy@update against the signed-in user themselves.
	allowed, err := UserCanUpdate(r, user, &User{User: *user})
	if err != nil {
		return web.Fail(err)
	}
	if !allowed {
		return unauthorized()
	}

	form, err := r.Validate[ProfileUpdateAuthDataRequest]()
	if err != nil {
		return web.Fail(err)
	}

	repo := NewUserRepository()
	updated, err := repo.Update(r, map[string]any{"email": form.Email}, user.ID)
	if err != nil {
		return web.Fail(err)
	}

	// The auto-verified e-mail change: the enabled config verifies the new
	// e-mail and confirms the account, the way the registration flow's
	// auto-verification branch does.
	if AutoVerifiedEmail(r.Context()) {
		userService := NewUserService()
		if err := userService.markEmailAsVerified(r, &updated); err != nil {
			return web.Fail(err)
		}

		event.Dispatch(r, AccountConfirmed{User: updated.User})
	}

	fields, err := newUserFullResource(r, updated)
	if err != nil {
		return web.Fail(err)
	}

	return compat.OK(fields, compat.T(r.Context(), "Updated email", nil))
}

// --- PUT api/profile/password ------------------------------------------------

// ProfileUpdatePasswordRequest is the input ProfileUpdatePasswordRequest
// validates into, the Go counterpart of
// Ulams\Auth\Http\Requests\ProfileUpdatePasswordRequest: the password change
// body. The PHP rules carry the current_password (required, the
// MatchOldPassword rule), the new_password (the User::PASSWORD_RULES —
// required, string, min 6) and the new_confirm_password (same as the new
// password; the PHP rule list carries no required, so an absent
// confirmation skips the rule).
type ProfileUpdatePasswordRequest struct {
	CurrentPassword    string `json:"current_password"`
	NewPassword        string `json:"new_password"`
	NewConfirmPassword string `json:"new_confirm_password"`
}

// Rules validates the input the way ProfileUpdatePasswordRequest::rules
// does: the current password the required MatchOldPassword rule, the new
// password the user's password rules and the confirmation equal to the new
// password when the request carries one.
func (f *ProfileUpdatePasswordRequest) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.CurrentPassword, rule.Required, rule.String, MatchOldPassword{}),
		rule.Field(&f.NewPassword, rule.Required, rule.String, rule.Min(6)),
		rule.Field(&f.NewConfirmPassword, rule.Same(&f.NewPassword)),
	)
}

// UpdatePassword answers PUT api/profile/password, the Go port of
// ProfileAPIController@updatePassword: it hashes the new password onto the
// signed-in user's row (the repository's updatePassword, which fires the
// PasswordChanged event) and answers the PHP success envelope with the
// "Password updated" message. The PHP sendError branch — the repository
// update always answers the model, so it is dead code — answers the 404 the
// PHP sendError's default code carries (see
// port/packages/auth/deviations.md).
func UpdatePassword(r *web.Request) *web.Response {
	user := models.CurrentUser(r)

	// The PHP ProfileUpdatePasswordRequest::authorize() checks the
	// UserPolicy@update against the signed-in user themselves.
	allowed, err := UserCanUpdate(r, user, &User{User: *user})
	if err != nil {
		return web.Fail(err)
	}
	if !allowed {
		return unauthorized()
	}

	form, err := r.Validate[ProfileUpdatePasswordRequest]()
	if err != nil {
		return web.Fail(err)
	}

	repo := NewUserRepository()
	success, err := repo.UpdatePassword(r, &User{User: *user}, form.NewPassword)
	if err != nil {
		return web.Fail(err)
	}

	if success {
		return compat.OK(nil, compat.T(r.Context(), "Password updated", nil))
	}

	return compat.Error(http.StatusNotFound, compat.T(r.Context(), "Password not updated", nil), nil)
}