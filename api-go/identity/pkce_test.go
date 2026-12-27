package identity_test

import (
	"regexp"
	"testing"

	"app/identity"
)

// verifierPattern is the RFC 7636 section 4.1 alphabet and length the PHP
// PkceTest asserts: 43 characters of [A-Za-z0-9_-].
var verifierPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)

// TestPkceTheChallengeIsTheS256OfTheVerifierPerRfc7636 ports
// tests/Unit/PkceTest.php::testTheChallengeIsTheS256OfTheVerifierPerRfc7636
// with the RFC 7636 appendix B vector.
func TestPkceTheChallengeIsTheS256OfTheVerifierPerRfc7636(t *testing.T) {
	got := identity.Challenge("dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk")
	want := "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM"

	if got != want {
		t.Errorf("Challenge = %q, want %q", got, want)
	}
}

// TestPkceVerifiersAreRandomAndWithinTheAllowedAlphabetAndLength ports
// tests/Unit/PkceTest.php::testVerifiersAreRandomAndWithinTheAllowedAlphabetAndLength.
func TestPkceVerifiersAreRandomAndWithinTheAllowedAlphabetAndLength(t *testing.T) {
	a := identity.Verifier()

	if !verifierPattern.MatchString(a) {
		t.Errorf("Verifier() = %q, want 43 characters of [A-Za-z0-9_-]", a)
	}

	if a == identity.Verifier() {
		t.Error("two Verifier() calls returned the same value, want random")
	}
}
