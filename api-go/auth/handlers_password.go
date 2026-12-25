package auth

import (
	"context"
	"crypto/sha1"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"strconv"

	"go.laravel.com/event"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/compat"
	"app/models"
)

// This file ports the auth package's password reset and e-mail verification
// handlers (task 101314): AuthApiController@forgotPassword, @resetPassword,
// @verifyEmail and @resendEmailVerification
// (api/packages/auth/src/Http/Controllers/AuthApiController.php), with the
// three FormRequests' rules (ForgotPasswordRequest, ResetPasswordRequest,
// ResendVerificationEmailRequest). Each handler is a
// func(r *web.Request) *web.Response the routes register (routes.go); the
// responses go through the compat envelopes with the PHP messages and status
// codes. See port/packages/auth/deviations.md.

// --- POST api/auth/password/forgot ------------------------------------------

// ForgotPasswordInput is the input ForgotPasswordRequest validates into: the
// password reset body.
type ForgotPasswordInput struct {
	Email     string `json:"email"`
	ReturnURL string `json:"return_url"`
}

// Rules validates the input the way ForgotPasswordRequest::rules does: the
// email a required e-mail address, the return_url a required allowed URL of
// at most 2048 characters.
func (f *ForgotPasswordInput) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Email, rule.Required, rule.Email),
		rule.Field(&f.ReturnURL, rule.Required, rule.String, rule.Max(2048), AllowedReturnUrl{}),
	)
}

// ForgotPassword answers POST api/auth/password/forgot, the Go port of
// AuthApiController@forgotPassword: it asks the auth service to dispatch the
// ForgotPassword event — the CreatePasswordResetToken listener stores the
// reset token and sends the reset mail — and answers the PHP success
// envelope. An unknown e-mail answers the same envelope (the service's
// timing equalisation sleeps instead), so the response does not reveal
// whether the account exists. The route is guest-only (the PHP
// ForgotPasswordRequest::authorize() check).
func ForgotPassword(r *web.Request) *web.Response {
	// The PHP authorize() admits only a guest; an authenticated request
	// fails with the authorization 403.
	if r.User[models.User]() != nil {
		return unauthorized()
	}

	form, err := r.Validate[ForgotPasswordInput]()
	if err != nil {
		return web.Fail(err)
	}

	authService := NewAuthService()
	if err := authService.ForgotPassword(r, form.Email, form.ReturnURL); err != nil {
		return web.Fail(err)
	}

	return compat.OK(nil, compat.T(r.Context(), "Password reset email sent", nil))
}

// --- POST api/auth/password/reset -------------------------------------------

// ResetPasswordInput is the input ResetPasswordRequest validates into: the
// password reset body.
type ResetPasswordInput struct {
	Email    string `json:"email"`
	Token    string `json:"token"`
	Password string `json:"password"`
}

// Rules validates the input the way ResetPasswordRequest::rules does: the
// email a required string that exists in the users table, the token a
// required string and the password the user's password rules (required,
// string, min 6).
func (f *ResetPasswordInput) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Email, rule.Required, rule.String, rule.Exists("users", "email")),
		rule.Field(&f.Token, rule.Required, rule.String),
		rule.Field(&f.Password, rule.Required, rule.String, rule.Min(6)),
	)
}

// ResetPassword answers POST api/auth/password/reset, the Go port of
// AuthApiController@resetPassword: the auth service verifies the e-mail and
// token, writes the hashed new password, clears the token and fires the
// ResetPassword event. A wrong token answers the PHP controller's
// sendError envelope with the 401 it maps the AuthorizationException to.
func ResetPassword(r *web.Request) *web.Response {
	form, err := r.Validate[ResetPasswordInput]()
	if err != nil {
		return web.Fail(err)
	}

	authService := NewAuthService()
	if err := authService.ResetPassword(r, form.Email, form.Token, form.Password); err != nil {
		// The PHP controller maps the AuthorizationException the service
		// throws for a wrong token to sendError($e->getMessage(), 401),
		// the {"success": false, "message": ...} envelope.
		var serviceErr *ServiceError
		if errors.As(err, &serviceErr) {
			return compat.Error(serviceErr.Status, serviceErr.Message, nil)
		}

		return web.Fail(err)
	}

	return compat.OK(nil, compat.T(r.Context(), "New password saved", nil))
}

// --- GET api/auth/email/verify/{id}/{hash} ----------------------------------

// VerifyEmail answers GET api/auth/email/verify/{id}/{hash}, the Go port of
// AuthApiController@verifyEmail: the id and hash path parameters are the
// user id and the sha1 hash of the verification e-mail — the pair the
// verification mail carries (VerifyEmailURL builds it). When the pair
// matches the user and the e-mail is not verified yet, the handler stamps
// email_verified_at and fires the AccountConfirmed event. The PHP route is
// not a framework signed route: the controller compares the hash itself
// (hash_equals against the sha1 of the verification e-mail), and the port
// reproduces that manual check with a constant-time comparison (see
// port/packages/auth/deviations.md). A request that verifies nothing — an
// unknown id, a bad hash, an already verified e-mail — still answers the
// PHP success envelope, the way the PHP controller does.
func VerifyEmail(r *web.Request) *web.Response {
	idParam := r.PathValue("id")
	hashParam := r.PathValue("hash")

	userID, err := strconv.ParseInt(idParam, 10, 64)
	if err != nil {
		return web.Fail(err)
	}

	repo := NewUserRepository()
	user, err := repo.Find(r, userID)
	if err != nil {
		return web.Fail(err)
	}

	// The PHP find() runs on a SoftDeletes model, so a trashed row answers
	// null and the verification is skipped; the framework has no automatic
	// soft-delete scope, so the port drops a trashed user here (see
	// port/packages/auth/deviations.md).
	if user != nil && user.DeletedAt != nil {
		user = nil
	}

	if user != nil && emailVerificationMatches(user, idParam, hashParam) {
		userService := NewUserService()
		if err := userService.markEmailAsVerified(r, user); err != nil {
			return web.Fail(err)
		}

		event.Dispatch(r, AccountConfirmed{User: user.User})
	}

	if r.WantsJSON() {
		return compat.OK(nil, compat.T(r.Context(), "Your email address was successfully verified", nil))
	}

	return web.HTML(emailVerifiedPage(r.Context()))
}

// emailVerificationMatches answers whether the id and hash path parameters
// verify the user: the PHP hash_equals pair — the id must equal the user's
// key as a string and the hash must equal the sha1 of the user's
// verification e-mail — plus the !hasVerifiedEmail() guard.
func emailVerificationMatches(user *User, idParam, hashParam string) bool {
	if subtle.ConstantTimeCompare([]byte(idParam), []byte(strconv.FormatInt(user.ID, 10))) != 1 {
		return false
	}

	sum := sha1.Sum([]byte(emailForVerification(user)))

	return subtle.ConstantTimeCompare([]byte(hashParam), []byte(hex.EncodeToString(sum[:]))) == 1 &&
		!user.EmailVerified()
}

// emailVerifiedPage renders the auth::email-verified view the PHP
// controller answers a browser with: the verified notice in the request's
// locale. The Go port carries the page inline — the app has no blade views
// (see port/packages/auth/deviations.md).
func emailVerifiedPage(ctx context.Context) string {
	title := compat.T(ctx, "Email verified", nil)
	notice := compat.T(ctx, "Your account is already activated, go to the application to log in.", nil)

	return "<!DOCTYPE html>\n<html lang=\"en\">\n<head>\n" +
		"  <meta charset=\"utf-8\">\n" +
		"  <meta name=\"viewport\" content=\"width=device-width, initial-scale=1\">\n" +
		"  <title>" + title + "</title>\n</head>\n" +
		"  <body>\n" +
		"    <section class=\"section\">\n" +
		"      <div style=\"text-align:center\">\n" +
		"        <h1>" + title + "</h1>\n" +
		"        <p>" + notice + "</p>\n" +
		"      </div>\n" +
		"    </section>\n" +
		"  </body>\n</html>\n"
}

// --- POST api/auth/email/resend ----------------------------------------------

// ResendVerificationEmailInput is the input
// ResendVerificationEmailRequest validates into: the resend body. The
// return_url is nullable; it becomes required while the tenant's
// ulams_auth.return_url config carries none (the PHP requiredIf).
type ResendVerificationEmailInput struct {
	Email     string  `json:"email"`
	ReturnURL *string `json:"return_url"`
}

// Rules validates the input the way ResendVerificationEmailRequest::rules
// does: the email a required e-mail address, the return_url a nullable
// allowed URL of at most 2048 characters, required while the
// ulams_auth.return_url config carries none.
func (f *ResendVerificationEmailInput) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Email, rule.Required, rule.String, rule.Email),
		rule.Field(&f.ReturnURL, rule.URL, rule.Max(2048), AllowedReturnUrl{}, RequiredIfNoConfigReturnURL{}),
	)
}

// RequiredIfNoConfigReturnURL is the Go counterpart of the PHP
// Rule::requiredIf(fn () => !Config::get('ulams_auth.return_url')): the
// field is required while the tenant's ulams_auth.return_url config carries
// none. The framework has no requiredIf rule; the port carries the
// condition as a rule (see port/packages/auth/deviations.md).
type RequiredIfNoConfigReturnURL struct{}

// Implicit reports that the rule runs even when the field is missing, null
// or blank: a requiredIf must fire on an absent field, the way Laravel's
// required rule (itself implicit) does. Without it the framework would
// skip the rule on the empty return_url and the condition would never be
// checked.
func (RequiredIfNoConfigReturnURL) Implicit() bool { return true }

// Validate answers the rule's outcome: the field must carry a value while
// the config carries no return URL. The emptiness test is the framework's
// own filled() semantics (missing, null or blank), the PHP required rule.
func (RequiredIfNoConfigReturnURL) Validate(ctx context.Context, field validation.Field) error {
	if ReturnURL(ctx) != "" {
		return nil
	}

	if field.Empty() {
		return field.Fail("The :attribute field is required.")
	}

	return nil
}

// ResendEmailVerification answers POST api/auth/email/resend, the Go port
// of AuthApiController@resendEmailVerification: it finds the user by e-mail
// and, when the e-mail is not verified yet, fires the AccountRegistered
// event — the SendEmailVerificationNotification listener queues the
// verification mail. The return URL falls back to the tenant's
// ulams_auth.return_url config, the PHP input() default. An unknown e-mail
// or an already verified one still answers the PHP success envelope. The
// route sits behind the auth:api guard and the throttle:6,1 limiter
// (routes.go).
func ResendEmailVerification(r *web.Request) *web.Response {
	form, err := r.Validate[ResendVerificationEmailInput]()
	if err != nil {
		return web.Fail(err)
	}

	repo := NewUserRepository()
	user, err := repo.FindByEmail(r, form.Email)
	if err != nil {
		return web.Fail(err)
	}

	if user != nil && !user.EmailVerified() {
		// The PHP input('return_url', config) default: the request's value
		// when it carries one, the config's when it does not.
		var returnURL *string
		if form.ReturnURL != nil {
			value := *form.ReturnURL
			returnURL = &value
		} else if config := ReturnURL(r.Context()); config != "" {
			returnURL = &config
		}

		event.Dispatch(r, AccountRegistered{User: user.User, ReturnURL: returnURL})
	}

	return compat.OK(nil, compat.T(r.Context(), "Verification message resent if email exists in database", nil))
}