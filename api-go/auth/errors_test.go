package auth_test

import (
	"errors"
	"fmt"
	"testing"

	"app/auth"
)

// This file ports the auth package's PHPUnit unit tests for its exceptions:
// tests/Unit/LoginHandoffExceptionQwenTest.php (6 methods) and
// tests/Unit/InvalidReturnUrlExceptionQwenTest.php (5 methods). The PHP
// tests assert the exception message, code, class hierarchy, string form and
// previous exception; the Go ports assert the same on the error types in
// auth/errors.go.

// TestLoginHandoffExceptionReasons ports
// LoginHandoffExceptionQwenTest: every reason renders
// "Login hand-off refused: <reason>" with the code 400. The PHP test covers
// six reasons; the port covers all eight constants of the class.
func TestLoginHandoffExceptionReasons(t *testing.T) {
	reasons := []string{
		auth.LoginHandoffMalformed,
		auth.LoginHandoffBadSignature,
		auth.LoginHandoffExpired,
		auth.LoginHandoffReplayed,
		auth.LoginHandoffUnknown,
		auth.LoginHandoffWrongProvider,
		auth.LoginHandoffWrongHost,
		auth.LoginHandoffBadVerifier,
	}

	for _, reason := range reasons {
		t.Run(reason, func(t *testing.T) {
			err := auth.NewLoginHandoffError(reason)

			if want := "Login hand-off refused: " + reason; err.Error() != want {
				t.Errorf("the message = %q, want %q", err.Error(), want)
			}
			if err.Status != 400 {
				t.Errorf("the code = %d, want 400", err.Status)
			}
			if err.Reason != reason {
				t.Errorf("the reason = %q, want %q", err.Reason, reason)
			}
		})
	}
}

// TestInvalidReturnUrlExceptionMessage ports
// InvalidReturnUrlExceptionQwenTest::testExceptionMessage.
func TestInvalidReturnUrlExceptionMessage(t *testing.T) {
	err := auth.NewInvalidReturnUrlError()

	if want := "The return URL is not allowed for this site."; err.Error() != want {
		t.Errorf("the message = %q, want %q", err.Error(), want)
	}
}

// TestInvalidReturnUrlExceptionCode ports
// InvalidReturnUrlExceptionQwenTest::testExceptionCode.
func TestInvalidReturnUrlExceptionCode(t *testing.T) {
	err := auth.NewInvalidReturnUrlError()

	if err.Status != 422 {
		t.Errorf("the code = %d, want 422", err.Status)
	}
}

// TestInvalidReturnUrlExceptionType ports
// InvalidReturnUrlExceptionQwenTest::testExceptionInstanceOfRuntimeException:
// the PHP exception is a RuntimeException; the Go error is the concrete
// *InvalidReturnUrlError, which embeds the AuthError base — the promoted
// Status field proves the embedding.
func TestInvalidReturnUrlExceptionType(t *testing.T) {
	var err error = auth.NewInvalidReturnUrlError()

	var typed *auth.InvalidReturnUrlError
	if !errors.As(err, &typed) {
		t.Fatalf("the error %T is not *auth.InvalidReturnUrlError", err)
	}
	if typed.Status != 422 {
		t.Errorf("the embedded AuthError's status = %d, want 422", typed.Status)
	}
}

// TestInvalidReturnUrlExceptionToString ports
// InvalidReturnUrlExceptionQwenTest::testExceptionToString: the PHP string
// form starts with the class name and the message; the Go %v form is the
// message.
func TestInvalidReturnUrlExceptionToString(t *testing.T) {
	err := auth.NewInvalidReturnUrlError()

	got := fmt.Sprintf("%v", err)
	if want := "The return URL is not allowed for this site."; got != want {
		t.Errorf("the string form = %q, want %q", got, want)
	}
}

// TestInvalidReturnUrlExceptionWithoutPrevious ports
// InvalidReturnUrlExceptionQwenTest::testExceptionWithoutPreviousException:
// the PHP exception carries no previous exception.
func TestInvalidReturnUrlExceptionWithoutPrevious(t *testing.T) {
	err := error(auth.NewInvalidReturnUrlError())

	if errors.Unwrap(err) != nil {
		t.Errorf("the previous exception = %v, want nil", errors.Unwrap(err))
	}
}

// TestAuthExceptionMessagesAndCodes pins the messages and statuses of the
// remaining exception ports: the PHP defaults and the statuses the PHP
// handlers render them with.
func TestAuthExceptionMessagesAndCodes(t *testing.T) {
	tests := []struct {
		name    string
		err     error
		message string
		status  int
	}{
		{"deletion token expired", auth.NewDeletionTokenExpiredError(""), "Deletion token has expired", 401},
		{"deletion token expired custom", auth.NewDeletionTokenExpiredError("Deletion token is invalid"), "Deletion token is invalid", 401},
		{"onboarding not completed", auth.NewOnboardingNotCompletedError(""), "Onboarding not completed", 500},
		{"token expired", auth.NewTokenExpiredError(""), "Token has expired", 400},
		{"user not found", auth.NewUserNotFoundError(""), "User Not Found", 422},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.err.Error() != tt.message {
				t.Errorf("the message = %q, want %q", tt.err.Error(), tt.message)
			}
			if got := statusOf(tt.err); got != tt.status {
				t.Errorf("the status = %d, want %d", got, tt.status)
			}
		})
	}
}

// statusOf answers the HTTP status of an auth error, reading the Status
// field the concrete type promotes from its embedded AuthError base.
func statusOf(err error) int {
	switch typed := err.(type) {
	case *auth.AuthError:
		return typed.Status
	case *auth.DeletionTokenExpiredError:
		return typed.Status
	case *auth.InvalidReturnUrlError:
		return typed.Status
	case *auth.LoginHandoffError:
		return typed.Status
	case *auth.OnboardingNotCompletedError:
		return typed.Status
	case *auth.TokenExpiredError:
		return typed.Status
	case *auth.UserNotFoundError:
		return typed.Status
	}

	return 0
}