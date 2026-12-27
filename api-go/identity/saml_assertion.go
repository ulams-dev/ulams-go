package identity

import "strings"

// SamlAssertion is the Go port of Ulams\Identity\Services\Saml\SamlAssertion:
// what a validated SAML response says about the person who signed in. Nothing
// else of the message is kept.
type SamlAssertion struct {
	// NameID is the subject's name identifier.
	NameID string
	// NameIDFormat is the format of the name identifier, or nil.
	NameIDFormat *string
	// SessionIndex is the IdP session index, or nil.
	SessionIndex *string
	// Attributes maps an attribute name to its values.
	Attributes map[string][]string
	// AssertionID is the id of the assertion.
	AssertionID string
	// ExpiresAt is the Unix timestamp the assertion is accepted until.
	ExpiresAt int64
	// UsedSha1 reports whether the message used a SHA-1 algorithm.
	UsedSha1 bool
}

// First is the Go port of SamlAssertion::first: the first value of the first
// of these attributes that is present and not empty, trimmed. It answers nil
// when none is.
func (a *SamlAssertion) First(names ...string) *string {
	for _, name := range names {
		for _, value := range a.Attributes[name] {
			if trimmed := strings.TrimSpace(value); trimmed != "" {
				return &trimmed
			}
		}
	}

	return nil
}