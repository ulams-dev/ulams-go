package auth_test

import (
	"testing"

	"app/auth"
)

// This file is the Go port of tests/Unit/EnforceKeyMicroTest.php: the
// rate-limiter key of a scoped token is "ulams-token:" followed by the
// token's id, verbatim.

func TestKeyFormatWithNonEmptyId(t *testing.T) {
	if key := auth.EnforceKeyFor("12345"); key != "ulams-token:12345" {
		t.Errorf("EnforceKeyFor(12345) = %q, want %q", key, "ulams-token:12345")
	}
}

func TestKeyFormatWithEmptyId(t *testing.T) {
	if key := auth.EnforceKeyFor(""); key != "ulams-token:" {
		t.Errorf("EnforceKeyFor('') = %q, want %q", key, "ulams-token:")
	}
}

func TestDifferentIdsGiveDifferentKeys(t *testing.T) {
	if auth.EnforceKeyFor("12345") == auth.EnforceKeyFor("67890") {
		t.Error("two different token ids give the same rate-limiter key")
	}
}

func TestKeyFormatWithNumericId(t *testing.T) {
	// The PHP test passes an int and casts it; the Go key takes the id
	// as a string, the oauth_access_tokens id.
	if key := auth.EnforceKeyFor("12345"); key != "ulams-token:12345" {
		t.Errorf("EnforceKeyFor(12345) = %q, want %q", key, "ulams-token:12345")
	}
}

func TestKeyFormatWithSpecialCharactersId(t *testing.T) {
	if key := auth.EnforceKeyFor("!@#$%^&*()"); key != "ulams-token:!@#$%^&*()" {
		t.Errorf("EnforceKeyFor(!@#$%%^&*()) = %q, want %q", key, "ulams-token:!@#$%^&*()")
	}
}

func TestKeyFormatWithWhitespaceId(t *testing.T) {
	if key := auth.EnforceKeyFor("   "); key != "ulams-token:   " {
		t.Errorf("EnforceKeyFor('   ') = %q, want %q", key, "ulams-token:   ")
	}
}