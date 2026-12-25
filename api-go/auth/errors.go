package auth

import "fmt"

// This file ports the auth package's exceptions
// (api/packages/auth/src/Exceptions) to Go error types. The PHP classes
// carry their HTTP rendering in render() methods or in the framework's
// exception-to-response mapping; the Go port carries the message and the
// status the PHP code renders, and the handlers map these errors onto the
// compat error envelopes (see port/packages/auth/deviations.md).

// AuthError is the Go counterpart of Ulams\Auth\Exceptions\AuthException,
// the plain base class the auth package's exceptions extend. It carries the
// message and the HTTP status the PHP exception renders; the concrete
// errors below embed it.
type AuthError struct {
	// Message is the error message, the PHP exception's getMessage().
	Message string
	// Status is the HTTP status the PHP exception renders.
	Status int
}

// Error answers the message, the Go counterpart of getMessage().
func (e *AuthError) Error() string { return e.Message }

// StatusCode answers the HTTP status the PHP exception renders, so the
// framework's web.Fail answers the same status the PHP exception handler
// does (the framework reads the status off any error in the chain that
// implements StatusCode() int; the concrete errors below promote this
// method). See the ServiceError status method in user_service.go.
func (e *AuthError) StatusCode() int { return e.Status }

// DeletionTokenExpiredError is the Go port of
// Ulams\Auth\Exceptions\DeletionTokenExpiredException: the account deletion
// token has expired. The PHP exception renders as a 401
// {"message": …}; the default message is the __() translation, which the
// lang files do not define, so PHP answers the key itself.
type DeletionTokenExpiredError struct{ AuthError }

// NewDeletionTokenExpiredError builds the error; an empty message takes the
// PHP default, and message overrides it the way the PHP constructor's
// optional $message does.
func NewDeletionTokenExpiredError(message string) *DeletionTokenExpiredError {
	if message == "" {
		message = "Deletion token has expired"
	}

	return &DeletionTokenExpiredError{AuthError{Message: message, Status: 401}}
}

// InvalidReturnUrlError is the Go port of
// Ulams\Auth\Exceptions\InvalidReturnUrlException: a return URL that is not
// on the tenant's allow-list (see ReturnUrlPolicy). The PHP exception
// extends RuntimeException and carries 422.
type InvalidReturnUrlError struct{ AuthError }

// NewInvalidReturnUrlError builds the error with the PHP message and 422.
func NewInvalidReturnUrlError() *InvalidReturnUrlError {
	return &InvalidReturnUrlError{AuthError{
		Message: "The return URL is not allowed for this site.",
		Status:  422,
	}}
}

// The LoginHandoffException reason values, the Go ports of the PHP class's
// constants. The reason is for logs and tests, never for the browser.
const (
	LoginHandoffMalformed     = "malformed"
	LoginHandoffBadSignature  = "bad_signature"
	LoginHandoffExpired       = "expired"
	LoginHandoffReplayed      = "replayed"
	LoginHandoffUnknown       = "unknown"
	LoginHandoffWrongProvider = "wrong_provider"
	LoginHandoffWrongHost     = "wrong_host"
	LoginHandoffBadVerifier   = "bad_verifier"
)

// LoginHandoffError is the Go port of
// Ulams\Auth\Exceptions\LoginHandoffException: a login state or one-time
// code that cannot be used. The PHP exception carries the reason and
// renders "Login hand-off refused: <reason>" with 400.
type LoginHandoffError struct {
	AuthError
	// Reason is the refusal reason, the PHP exception's public $reason.
	Reason string
}

// NewLoginHandoffError builds the error for a reason.
func NewLoginHandoffError(reason string) *LoginHandoffError {
	return &LoginHandoffError{
		AuthError: AuthError{
			Message: fmt.Sprintf("Login hand-off refused: %s", reason),
			Status:  400,
		},
		Reason: reason,
	}
}

// OnboardingNotCompletedError is the Go port of
// Ulams\Auth\Exceptions\OnboardingNotCompleted: the authenticated user has
// not finished onboarding and the OnboardingCompleted middleware throws it.
// The PHP exception is a plain Exception with no rendering of its own, so
// Laravel answers it with its default 500; the port carries the same status.
type OnboardingNotCompletedError struct{ AuthError }

// NewOnboardingNotCompletedError builds the error; an empty message takes
// the PHP default.
func NewOnboardingNotCompletedError(message string) *OnboardingNotCompletedError {
	if message == "" {
		message = "Onboarding not completed"
	}

	return &OnboardingNotCompletedError{AuthError{Message: message, Status: 500}}
}

// TokenExpiredError is the Go port of
// Ulams\Auth\Exceptions\TokenExpiredException: the social login token has
// expired. The PHP exception extends AuthException with the __() message
// (undefined in the lang files, so PHP answers the key itself) and 400.
type TokenExpiredError struct{ AuthError }

// NewTokenExpiredError builds the error; an empty message takes the PHP
// default.
func NewTokenExpiredError(message string) *TokenExpiredError {
	if message == "" {
		message = "Token has expired"
	}

	return &TokenExpiredError{AuthError{Message: message, Status: 400}}
}

// UserNotFoundError is the Go port of
// Ulams\Auth\Exceptions\UserNotFoundException: the user of an admin route
// does not exist. The PHP exception extends the framework's
// UnprocessableEntityHttpException and carries 422 with "User Not Found".
type UserNotFoundError struct{ AuthError }

// NewUserNotFoundError builds the error; an empty message takes the PHP
// default.
func NewUserNotFoundError(message string) *UserNotFoundError {
	if message == "" {
		message = "User Not Found"
	}

	return &UserNotFoundError{AuthError{Message: message, Status: 422}}
}