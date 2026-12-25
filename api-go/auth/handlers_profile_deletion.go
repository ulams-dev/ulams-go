package auth

import (
	"net/http"
	"strconv"

	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/compat"
	"app/models"
	"app/passport"
)

// This file ports the auth package's profile self-deletion handlers
// (task 101320): ProfileAPIController@delete, @initProfileDeletion and
// @confirmDeletionProfile (api/packages/auth/src/Http/Controllers/
// ProfileAPIController.php), with the two FormRequests' rules
// (ProfileDeleteRequest, InitProfileDeletionRequest). Each handler is a
// func(r *web.Request) *web.Response the routes register (routes.go); the
// responses go through the compat envelopes with the PHP messages and
// status codes.
//
// The PHP FormRequests carry the policy check in their authorize() methods
// (Gate::allows('delete', $this->user()), UserPolicy@delete against the
// signed-in user themselves); the Go port runs the same check through the
// package's policy function (UserCanDelete) before the validation step,
// answering the same 403 the PHP exception handler renders (unauthorized).
//
// The deletion work itself lives in the user service (task 101303):
// InitProfileDeletion stores the encrypted deletion token and dispatches
// AccountDeletionRequested — the confirmation e-mail the templates-email
// package's listener sends, that package not being ported yet — and
// ConfirmDeletionProfile verifies the token and soft-deletes the user. The
// soft delete fires the AccountDeleted event through the model-event
// listeners (task 101308): RevokeUserTokens, EmailAnonymisation,
// RemoveUserSocialAccounts and MaskUserData.

// --- DELETE api/profile -------------------------------------------------------

// ProfileDeleteRequest is the input ProfileDeleteRequest validates into, the
// Go counterpart of Ulams\Auth\Http\Requests\ProfileDeleteRequest: the PHP
// request carries no rules (rules() returns an empty array) and its
// authorize() checks the UserPolicy@delete against the signed-in user
// themselves. The struct carries no fields; the handler runs the validation
// step the PHP FormRequest does and answers the policy's 403 for a user
// without the delete-self permission.
type ProfileDeleteRequest struct{}

// Rules validates the input the way ProfileDeleteRequest::rules does: no
// rules, the empty array the PHP request returns.
func (f *ProfileDeleteRequest) Rules() validation.Rules {
	return validation.For(f)
}

// DeleteProfile answers DELETE api/profile, the Go port of
// ProfileAPIController@delete: it soft-deletes the signed-in user — the
// AccountDeleted event and its listeners (RevokeUserTokens,
// EmailAnonymisation, RemoveUserSocialAccounts, MaskUserData) run off the
// soft delete, the PHP model hook — revokes the user's tokens the way the
// PHP controller does after the delete, and answers the PHP success
// envelope with the "User deleted" message.
//
// The PHP repository delete runs findOrFail before the soft delete, so the
// "User not deleted" 422 branch is dead code; the port answers the write's
// error instead (see port/packages/auth/deviations.md).
func DeleteProfile(r *web.Request) *web.Response {
	user := models.CurrentUser(r)

	// The PHP ProfileDeleteRequest::authorize() checks the UserPolicy@delete
	// against the signed-in user themselves.
	allowed, err := UserCanDelete(r, user, &User{User: *user})
	if err != nil {
		return web.Fail(err)
	}
	if !allowed {
		return unauthorized()
	}

	if _, err := r.Validate[ProfileDeleteRequest](); err != nil {
		return web.Fail(err)
	}

	// The PHP userRepository->delete: findOrFail then the model's delete,
	// the users table soft-deleting. The soft delete fires the
	// AccountDeleted event through the model-event listeners.
	authUser := &User{User: *user}
	if err := compat.SoftDelete(r, authUser); err != nil {
		return web.Fail(err)
	}

	// The PHP controller revokes every token of the deleted user after the
	// delete ($request->user()->tokens()->get()->each(revoke)); the
	// AccountDeleted listener revokes them too, and the double revocation
	// is idempotent, the PHP behaviour.
	if err := passport.RevokeAll(r, user.ID); err != nil {
		return web.Fail(err)
	}

	return compat.OK(nil, compat.T(r.Context(), "User deleted", nil))
}

// --- POST api/profile/delete/init ---------------------------------------------

// InitProfileDeletionRequest is the input InitProfileDeletionRequest
// validates into, the Go counterpart of
// Ulams\Auth\Http\Requests\InitProfileDeletionRequest: the return URL the
// confirmation e-mail's link is built from — required text of at most 2048
// characters on one of the tenant's trusted origins (the AllowedReturnUrl
// rule, the PHP rule of the same name).
type InitProfileDeletionRequest struct {
	ReturnURL string `json:"return_url"`
}

// Rules validates the input the way InitProfileDeletionRequest::rules does:
// the return_url a required text of at most 2048 characters the
// ReturnUrlPolicy allows.
func (f *InitProfileDeletionRequest) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.ReturnURL, rule.Required, rule.String, rule.Max(2048), AllowedReturnUrl{}),
	)
}

// InitProfileDeletion answers POST api/profile/delete/init, the Go port of
// ProfileAPIController@initProfileDeletion: the user service stores the
// encrypted deletion token on the user's delete_user_token column and
// dispatches AccountDeletionRequested — the confirmation e-mail the
// templates-email package's listener sends — and the handler answers the
// PHP success envelope with the "User deletion request created" message.
func InitProfileDeletion(r *web.Request) *web.Response {
	user := models.CurrentUser(r)

	// The PHP InitProfileDeletionRequest::authorize() checks the
	// UserPolicy@delete against the signed-in user themselves.
	allowed, err := UserCanDelete(r, user, &User{User: *user})
	if err != nil {
		return web.Fail(err)
	}
	if !allowed {
		return unauthorized()
	}

	form, err := r.Validate[InitProfileDeletionRequest]()
	if err != nil {
		return web.Fail(err)
	}

	userService := NewUserService()
	if _, err := userService.InitProfileDeletion(r, &User{User: *user}, form.ReturnURL); err != nil {
		return web.Fail(err)
	}

	return compat.OK(nil, compat.T(r.Context(), "User deletion request created", nil))
}

// --- GET api/profile/delete/{userId}/{token} ----------------------------------

// ConfirmDeletionProfile answers GET api/profile/delete/{userId}/{token},
// the Go port of ProfileAPIController@confirmDeletionProfile: the user
// service verifies the deletion token — decrypting it, comparing it with
// the user's delete_user_token and checking it has not expired — and
// soft-deletes the user; the handler answers the PHP success envelope with
// the "User deleted" message. A token that is invalid, missing or expired
// fails with the DeletionTokenExpired error, the 401 the PHP exception
// renders.
//
// The route is public — the user id and the token in the URL are the
// credential — and carries the PHP route's whereNumber('userId')
// constraint through the route's Where("userId", routing.Number): a
// non-numeric user id answers the 404 the route mismatch does, before the
// handler runs.
func ConfirmDeletionProfile(r *web.Request) *web.Response {
	userID, err := strconv.ParseInt(r.PathValue("userId"), 10, 64)
	if err != nil {
		// The Where("userId", routing.Number) constraint answers the 404
		// before the handler; this guard covers a route registered without
		// it.
		return web.Abort(http.StatusNotFound)
	}

	userService := NewUserService()
	if err := userService.ConfirmDeletionProfile(r, userID, r.PathValue("token")); err != nil {
		return web.Fail(err)
	}

	return compat.OK(nil, compat.T(r.Context(), "User deleted", nil))
}
