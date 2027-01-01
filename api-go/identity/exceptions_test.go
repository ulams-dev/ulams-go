package identity_test

import (
	"errors"
	"testing"

	"app/identity"
)

// TestOidcExceptionConstructWithValidReason ports
// tests/Unit/OidcExceptionQwenTest.php::testConstructWithValidReason.
func TestOidcExceptionConstructWithValidReason(t *testing.T) {
	reason := identity.OidcDiscoveryFailed
	exception := identity.NewOidcException(reason, nil)

	if exception.Reason != reason {
		t.Errorf("Reason = %q, want %q", exception.Reason, reason)
	}

	if want := "OpenID Connect step failed: " + reason; exception.Error() != want {
		t.Errorf("Error() = %q, want %q", exception.Error(), want)
	}
}

// TestOidcExceptionConstructWithPreviousException ports
// tests/Unit/OidcExceptionQwenTest.php::testConstructWithPreviousException.
func TestOidcExceptionConstructWithPreviousException(t *testing.T) {
	reason := identity.OidcIssuerMismatch
	previous := errors.New("Previous error")
	exception := identity.NewOidcException(reason, previous)

	if exception.Reason != reason {
		t.Errorf("Reason = %q, want %q", exception.Reason, reason)
	}

	if want := "OpenID Connect step failed: " + reason; exception.Error() != want {
		t.Errorf("Error() = %q, want %q", exception.Error(), want)
	}

	if !errors.Is(exception, previous) {
		t.Error("the previous error does not unwrap, want errors.Is to find it")
	}
}

// TestOidcExceptionConstructWithUnknownReason ports
// tests/Unit/OidcExceptionQwenTest.php::testConstructWithUnknownReason:
// the exception carries any reason code, the constants are not a closed set.
func TestOidcExceptionConstructWithUnknownReason(t *testing.T) {
	reason := "unknown_reason"
	exception := identity.NewOidcException(reason, nil)

	if exception.Reason != reason {
		t.Errorf("Reason = %q, want %q", exception.Reason, reason)
	}

	if want := "OpenID Connect step failed: " + reason; exception.Error() != want {
		t.Errorf("Error() = %q, want %q", exception.Error(), want)
	}
}

// TestSamlExceptionCarriesTheReason covers the SAML exception the PHP unit
// suite leaves to the assertion tests: the reason rides along and the
// message carries nothing but the code.
func TestSamlExceptionCarriesTheReason(t *testing.T) {
	reason := identity.SamlCertificateWeak
	exception := identity.NewSamlException(reason)

	if exception.Reason != reason {
		t.Errorf("Reason = %q, want %q", exception.Reason, reason)
	}

	if want := "SAML message refused: " + reason; exception.Error() != want {
		t.Errorf("Error() = %q, want %q", exception.Error(), want)
	}
}

// The SsoRefusedException constructor tests live in
// sso_refused_exception_test.go, the file task 101429 names for
// tests/Unit/SsoRefusedExceptionQwenTest.php.
