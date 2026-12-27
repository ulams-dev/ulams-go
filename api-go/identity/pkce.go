package identity

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
)

// This file ports Ulams\Identity\Support\Pkce
// (api/packages/identity/src/Support/Pkce.php): PKCE (RFC 7636) with the
// S256 method.

// Verifier is the Go port of Pkce::verifier: a PKCE code verifier of 43
// characters of base64url — 256 bits of randomness (RFC 7636 section 4.1).
func Verifier() string {
	var bytes [32]byte
	if _, err := rand.Read(bytes[:]); err != nil {
		// crypto/rand.Read fails only when the system source of randomness
		// is unavailable; the PHP random_bytes throws the same way.
		panic(err)
	}

	return Base64URL(string(bytes[:]))
}

// Challenge is the Go port of Pkce::challenge: the S256 challenge of a
// verifier — base64url(sha256(verifier)), RFC 7636 section 4.2.
func Challenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))

	return Base64URL(string(sum[:]))
}

// Base64URL is the Go port of Pkce::base64Url: base64url encoding without
// padding.
func Base64URL(s string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(s))
}
