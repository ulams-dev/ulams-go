package identity_test

import (
	"testing"
	"time"

	"app/identity"
)

// This file ports tests/Unit/SamlAssertionQwenTest.php: the assertion value
// object and its first() lookup. The PHP constructs the object through its
// constructor; the Go port fills the struct fields directly.

// TestSamlAssertionConstructorSetsProperties ports
// SamlAssertionQwenTest::testConstructorSetsProperties.
func TestSamlAssertionConstructorSetsProperties(t *testing.T) {
	nameID := "user123"
	nameIDFormat := "urn:oasis:names:tc:SAML:1.1:nameid-format:unspecified"
	sessionIndex := "session123"
	attributes := map[string][]string{
		"email": {"user@example.com"},
		"role":  {"admin"},
	}
	assertionID := "assertion123"
	expiresAt := time.Now().Add(time.Hour).Unix()
	usedSha1 := true

	assertion := &identity.SamlAssertion{
		NameID:       nameID,
		NameIDFormat: &nameIDFormat,
		SessionIndex: &sessionIndex,
		Attributes:   attributes,
		AssertionID:  assertionID,
		ExpiresAt:    expiresAt,
		UsedSha1:     usedSha1,
	}

	if assertion.NameID != nameID {
		t.Errorf("NameID = %q, want %q", assertion.NameID, nameID)
	}
	if assertion.NameIDFormat == nil || *assertion.NameIDFormat != nameIDFormat {
		t.Errorf("NameIDFormat = %v, want %q", assertion.NameIDFormat, nameIDFormat)
	}
	if assertion.SessionIndex == nil || *assertion.SessionIndex != sessionIndex {
		t.Errorf("SessionIndex = %v, want %q", assertion.SessionIndex, sessionIndex)
	}
	if len(assertion.Attributes) != len(attributes) {
		t.Errorf("Attributes has %d entries, want %d", len(assertion.Attributes), len(attributes))
	}
	for name, want := range attributes {
		got := assertion.Attributes[name]
		if len(got) != len(want) {
			t.Errorf("Attributes[%q] = %v, want %v", name, got, want)

			continue
		}
		for i := range want {
			if got[i] != want[i] {
				t.Errorf("Attributes[%q][%d] = %q, want %q", name, i, got[i], want[i])
			}
		}
	}
	if assertion.AssertionID != assertionID {
		t.Errorf("AssertionID = %q, want %q", assertion.AssertionID, assertionID)
	}
	if assertion.ExpiresAt != expiresAt {
		t.Errorf("ExpiresAt = %d, want %d", assertion.ExpiresAt, expiresAt)
	}
	if assertion.UsedSha1 != usedSha1 {
		t.Errorf("UsedSha1 = %v, want %v", assertion.UsedSha1, usedSha1)
	}
}

// TestSamlAssertionFirstReturnsFirstNonEmptyValue ports
// SamlAssertionQwenTest::testFirstReturnsFirstNonEmptyValue.
func TestSamlAssertionFirstReturnsFirstNonEmptyValue(t *testing.T) {
	assertion := &identity.SamlAssertion{
		Attributes: map[string][]string{
			"email": {"user@example.com"},
			"role":  {"admin"},
		},
	}

	if got := assertion.First("email", "role"); got == nil || *got != "user@example.com" {
		t.Errorf("First(email, role) = %v, want user@example.com", got)
	}
	if got := assertion.First("role", "email"); got == nil || *got != "admin" {
		t.Errorf("First(role, email) = %v, want admin", got)
	}
}

// TestSamlAssertionFirstReturnsNullIfNoNonEmptyValue ports
// SamlAssertionQwenTest::testFirstReturnsNullIfNoNonEmptyValue.
func TestSamlAssertionFirstReturnsNullIfNoNonEmptyValue(t *testing.T) {
	assertion := &identity.SamlAssertion{
		Attributes: map[string][]string{
			"email": {""},
			"role":  {""},
		},
	}

	if got := assertion.First("email", "role"); got != nil {
		t.Errorf("First(email, role) = %v, want nil", *got)
	}
}

// TestSamlAssertionFirstReturnsFirstNonEmptyValueFromMultipleAttributes ports
// SamlAssertionQwenTest::testFirstReturnsFirstNonEmptyValueFromMultipleAttributes.
func TestSamlAssertionFirstReturnsFirstNonEmptyValueFromMultipleAttributes(t *testing.T) {
	assertion := &identity.SamlAssertion{
		Attributes: map[string][]string{
			"email": {""},
			"role":  {"admin"},
			"phone": {"123-456-7890"},
		},
	}

	if got := assertion.First("email", "role", "phone"); got == nil || *got != "admin" {
		t.Errorf("First(email, role, phone) = %v, want admin", got)
	}
	if got := assertion.First("phone", "email", "role"); got == nil || *got != "123-456-7890" {
		t.Errorf("First(phone, email, role) = %v, want 123-456-7890", got)
	}
}

// TestSamlAssertionFirstReturnsNullIfAttributesAreMissing ports
// SamlAssertionQwenTest::testFirstReturnsNullIfAttributesAreMissing.
func TestSamlAssertionFirstReturnsNullIfAttributesAreMissing(t *testing.T) {
	assertion := &identity.SamlAssertion{
		Attributes: map[string][]string{},
	}

	if got := assertion.First("email", "role"); got != nil {
		t.Errorf("First(email, role) = %v, want nil", *got)
	}
}