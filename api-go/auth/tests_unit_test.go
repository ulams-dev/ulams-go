package auth_test

import (
	"errors"
	"fmt"
	"testing"

	"app/auth"
	"app/passport"
)

// This file ports the auth package's PHPUnit unit tests:
// tests/Unit/EnforceKeyMicroTest.php (six methods),
// tests/Unit/InvalidReturnUrlExceptionQwenTest.php (five methods),
// tests/Unit/IssuedTokenQwenTest.php (three methods) and
// tests/Unit/LoginHandoffExceptionQwenTest.php (six methods). The PHP tests
// assert the rate-limiter key, the exception message, code, class hierarchy,
// string form and previous exception, and the value object's properties; the
// Go ports assert the same on the helpers, error types and value object in
// app/auth. The PHP classes are readonly and carry a class hierarchy; the Go
// ports carry plain fields and concrete error types (deviations 42 and the
// notes in each test below).

// --- EnforceKeyMicroTest ------------------------------------------------------
//
// The port of tests/Unit/EnforceKeyMicroTest.php: the rate-limiter key of a
// scoped token is "ulams-token:" followed by the token's id, verbatim.

// TestKeyFormatWithNonEmptyId ports testKeyFormatWithNonEmptyId.
func TestKeyFormatWithNonEmptyId(t *testing.T) {
	if key := auth.EnforceKeyFor("12345"); key != "ulams-token:12345" {
		t.Errorf("EnforceKeyFor(12345) = %q, want %q", key, "ulams-token:12345")
	}
}

// TestKeyFormatWithEmptyId ports testKeyFormatWithEmptyId.
func TestKeyFormatWithEmptyId(t *testing.T) {
	if key := auth.EnforceKeyFor(""); key != "ulams-token:" {
		t.Errorf("EnforceKeyFor('') = %q, want %q", key, "ulams-token:")
	}
}

// TestDifferentIdsGiveDifferentKeys ports testDifferentIdsGiveDifferentKeys.
func TestDifferentIdsGiveDifferentKeys(t *testing.T) {
	if auth.EnforceKeyFor("12345") == auth.EnforceKeyFor("67890") {
		t.Error("two different token ids give the same rate-limiter key")
	}
}

// TestKeyFormatWithNumericId ports testKeyFormatWithNumericId.
func TestKeyFormatWithNumericId(t *testing.T) {
	// The PHP test passes an int and casts it; the Go key takes the id
	// as a string, the oauth_access_tokens id.
	if key := auth.EnforceKeyFor("12345"); key != "ulams-token:12345" {
		t.Errorf("EnforceKeyFor(12345) = %q, want %q", key, "ulams-token:12345")
	}
}

// TestKeyFormatWithSpecialCharactersId ports testKeyFormatWithSpecialCharactersId.
func TestKeyFormatWithSpecialCharactersId(t *testing.T) {
	if key := auth.EnforceKeyFor("!@#$%^&*()"); key != "ulams-token:!@#$%^&*()" {
		t.Errorf("EnforceKeyFor(!@#$%%^&*()) = %q, want %q", key, "ulams-token:!@#$%^&*()")
	}
}

// TestKeyFormatWithWhitespaceId ports testKeyFormatWithWhitespaceId.
func TestKeyFormatWithWhitespaceId(t *testing.T) {
	if key := auth.EnforceKeyFor("   "); key != "ulams-token:   " {
		t.Errorf("EnforceKeyFor('   ') = %q, want %q", key, "ulams-token:   ")
	}
}

// --- InvalidReturnUrlExceptionQwenTest ----------------------------------------
//
// The port of tests/Unit/InvalidReturnUrlExceptionQwenTest.php. The PHP
// exception extends RuntimeException and carries 422; the Go error is the
// concrete *auth.InvalidReturnUrlError, which embeds the AuthError base.

// TestInvalidReturnUrlExceptionMessage ports testExceptionMessage.
func TestInvalidReturnUrlExceptionMessage(t *testing.T) {
	err := auth.NewInvalidReturnUrlError()

	if want := "The return URL is not allowed for this site."; err.Error() != want {
		t.Errorf("the message = %q, want %q", err.Error(), want)
	}
}

// TestInvalidReturnUrlExceptionCode ports testExceptionCode.
func TestInvalidReturnUrlExceptionCode(t *testing.T) {
	err := auth.NewInvalidReturnUrlError()

	if err.Status != 422 {
		t.Errorf("the code = %d, want 422", err.Status)
	}
}

// TestInvalidReturnUrlExceptionType ports testExceptionInstanceOfRuntimeException:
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

// TestInvalidReturnUrlExceptionToString ports testExceptionToString: the PHP
// string form starts with the class name and the message; the Go %v form is
// the message.
func TestInvalidReturnUrlExceptionToString(t *testing.T) {
	err := auth.NewInvalidReturnUrlError()

	got := fmt.Sprintf("%v", err)
	if want := "The return URL is not allowed for this site."; got != want {
		t.Errorf("the string form = %q, want %q", got, want)
	}
}

// TestInvalidReturnUrlExceptionWithoutPrevious ports
// testExceptionWithoutPreviousException: the PHP exception carries no
// previous exception.
func TestInvalidReturnUrlExceptionWithoutPrevious(t *testing.T) {
	err := error(auth.NewInvalidReturnUrlError())

	if errors.Unwrap(err) != nil {
		t.Errorf("the previous exception = %v, want nil", errors.Unwrap(err))
	}
}

// --- IssuedTokenQwenTest -------------------------------------------------------
//
// The port of tests/Unit/IssuedTokenQwenTest.php: the IssuedToken value
// object carries the secret, the Passport token and the api_token_meta row
// it was minted with. The PHP class is readonly; the Go value object carries
// plain fields and nothing in the port writes them after the constructor
// (deviation 42), so the read-only test has no Go counterpart.

// TestIssuedTokenCarriesTheMintedValues ports testConstructorSetsProperties.
func TestIssuedTokenCarriesTheMintedValues(t *testing.T) {
	secret := "test_secret"
	token := passport.AccessToken{ID: "token-id"}
	meta := auth.ApiTokenMeta{TokenID: "token-id", Kind: auth.ApiTokenKindAgent}

	issued := auth.IssuedToken{Secret: secret, Token: token, Meta: meta}

	if issued.Secret != secret {
		t.Errorf("the issued token's secret = %q, want %q", issued.Secret, secret)
	}

	if issued.Token.ID != token.ID {
		t.Errorf("the issued token's token = %v, want the token %s", issued.Token, token.ID)
	}

	if issued.Meta.TokenID != meta.TokenID || issued.Meta.Kind != meta.Kind {
		t.Errorf("the issued token's meta = %+v, want the meta %+v", issued.Meta, meta)
	}
}

// TestIssuedTokenMetaIsCorrect ports testTokenMetaIsCorrect.
func TestIssuedTokenMetaIsCorrect(t *testing.T) {
	// The PHP test builds the meta with a scope attribute and reads it
	// back through toArray(); the Go meta carries its columns as fields.
	meta := auth.ApiTokenMeta{TokenID: "token-id", Kind: auth.ApiTokenKindAgent, CreatedVia: "cli"}

	issued := auth.IssuedToken{Secret: "test_secret", Token: passport.AccessToken{ID: "token-id"}, Meta: meta}

	if issued.Meta.Kind != auth.ApiTokenKindAgent || issued.Meta.CreatedVia != "cli" {
		t.Errorf("the issued token's meta = %+v, want the agent kind created via the cli", issued.Meta)
	}
}

// --- LoginHandoffExceptionQwenTest ---------------------------------------------
//
// The port of tests/Unit/LoginHandoffExceptionQwenTest.php: every reason
// renders "Login hand-off refused: <reason>" with the code 400.

// TestLoginHandoffExceptionMalformedReason ports testConstructWithMalformedReason.
func TestLoginHandoffExceptionMalformedReason(t *testing.T) {
	err := auth.NewLoginHandoffError(auth.LoginHandoffMalformed)

	if want := "Login hand-off refused: malformed"; err.Error() != want {
		t.Errorf("the message = %q, want %q", err.Error(), want)
	}
	if err.Status != 400 {
		t.Errorf("the code = %d, want 400", err.Status)
	}
}

// TestLoginHandoffExceptionBadSignatureReason ports testConstructWithBadSignatureReason.
func TestLoginHandoffExceptionBadSignatureReason(t *testing.T) {
	err := auth.NewLoginHandoffError(auth.LoginHandoffBadSignature)

	if want := "Login hand-off refused: bad_signature"; err.Error() != want {
		t.Errorf("the message = %q, want %q", err.Error(), want)
	}
	if err.Status != 400 {
		t.Errorf("the code = %d, want 400", err.Status)
	}
}

// TestLoginHandoffExceptionExpiredReason ports testConstructWithExpiredReason.
func TestLoginHandoffExceptionExpiredReason(t *testing.T) {
	err := auth.NewLoginHandoffError(auth.LoginHandoffExpired)

	if want := "Login hand-off refused: expired"; err.Error() != want {
		t.Errorf("the message = %q, want %q", err.Error(), want)
	}
	if err.Status != 400 {
		t.Errorf("the code = %d, want 400", err.Status)
	}
}

// TestLoginHandoffExceptionReplayedReason ports testConstructWithReplayedReason.
func TestLoginHandoffExceptionReplayedReason(t *testing.T) {
	err := auth.NewLoginHandoffError(auth.LoginHandoffReplayed)

	if want := "Login hand-off refused: replayed"; err.Error() != want {
		t.Errorf("the message = %q, want %q", err.Error(), want)
	}
	if err.Status != 400 {
		t.Errorf("the code = %d, want 400", err.Status)
	}
}

// TestLoginHandoffExceptionUnknownReason ports testConstructWithUnknownReason.
func TestLoginHandoffExceptionUnknownReason(t *testing.T) {
	err := auth.NewLoginHandoffError(auth.LoginHandoffUnknown)

	if want := "Login hand-off refused: unknown"; err.Error() != want {
		t.Errorf("the message = %q, want %q", err.Error(), want)
	}
	if err.Status != 400 {
		t.Errorf("the code = %d, want 400", err.Status)
	}
}

// TestLoginHandoffExceptionWrongProviderReason ports
// testConstructWithWrongProviderReason.
func TestLoginHandoffExceptionWrongProviderReason(t *testing.T) {
	err := auth.NewLoginHandoffError(auth.LoginHandoffWrongProvider)

	if want := "Login hand-off refused: wrong_provider"; err.Error() != want {
		t.Errorf("the message = %q, want %q", err.Error(), want)
	}
	if err.Status != 400 {
		t.Errorf("the code = %d, want 400", err.Status)
	}
}

// TestLoginHandoffExceptionExtraReasons covers the two reason constants the
// Go port carries beyond the PHP test file (wrong_host, bad_verifier): the
// login hand-off service produces them, and they render like every other
// reason.
func TestLoginHandoffExceptionExtraReasons(t *testing.T) {
	for _, reason := range []string{auth.LoginHandoffWrongHost, auth.LoginHandoffBadVerifier} {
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

// --- the remaining exception ports ---------------------------------------------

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