package identity_test

import (
	"testing"

	"app/identity"
)

// This file ports the PHP SsoRefusedExceptionQwenTest
// (api/packages/identity/tests/Unit/SsoRefusedExceptionQwenTest.php, 5
// methods): the SsoRefusedException constructor. The exception carries the
// coarse refusal reason the browser is sent back with and the precise detail
// code for the audit log; the message is the fixed "Sign-in refused: " prefix
// plus the reason, never text from the provider.

// TestSsoRefusedConstructorSetsReasonAndDetail ports
// testConstructorSetsReasonAndDetail: the constructor stores the reason and
// the detail as given.
func TestSsoRefusedConstructorSetsReasonAndDetail(t *testing.T) {
	reason := identity.SsoLinkRequired
	detail := "specific_detail"

	exception := identity.NewSsoRefusedException(reason, detail)

	if exception.Reason != reason {
		t.Errorf("the reason = %q, want %q", exception.Reason, reason)
	}
	if exception.Detail != detail {
		t.Errorf("the detail = %q, want %q", exception.Detail, detail)
	}
}

// TestSsoRefusedConstructorSetsMessage ports testConstructorSetsMessage: the
// message is the fixed prefix plus the reason.
func TestSsoRefusedConstructorSetsMessage(t *testing.T) {
	reason := identity.SsoEmailRequired

	exception := identity.NewSsoRefusedException(reason, "")

	if want := "Sign-in refused: " + reason; exception.Error() != want {
		t.Errorf("the message = %q, want %q", exception.Error(), want)
	}
}

// TestSsoRefusedConstructorWithEmptyDetail ports testConstructorWithEmptyDetail:
// a refusal without a detail carries the empty string, the PHP default.
func TestSsoRefusedConstructorWithEmptyDetail(t *testing.T) {
	reason := identity.SsoEmailUnverified

	exception := identity.NewSsoRefusedException(reason, "")

	if exception.Detail != "" {
		t.Errorf("the detail = %q, want the empty string", exception.Detail)
	}
}

// TestSsoRefusedConstructorWithNonEmptyDetail ports
// testConstructorWithNonEmptyDetail: the detail survives the constructor.
func TestSsoRefusedConstructorWithNonEmptyDetail(t *testing.T) {
	reason := identity.SsoAccountUnavailable
	detail := "user_not_found"

	exception := identity.NewSsoRefusedException(reason, detail)

	if exception.Detail != detail {
		t.Errorf("the detail = %q, want %q", exception.Detail, detail)
	}
}

// TestSsoRefusedConstructorSetsDefaultMessage ports
// testConstructorSetsDefaultMessage: the message carries the fixed prefix for
// every reason.
func TestSsoRefusedConstructorSetsDefaultMessage(t *testing.T) {
	reason := identity.SsoSignupDisabled

	exception := identity.NewSsoRefusedException(reason, "")

	if want := "Sign-in refused: " + reason; exception.Error() != want {
		t.Errorf("the message = %q, want %q", exception.Error(), want)
	}
}