package auth

import "app/passport"

// IssuedToken is a freshly minted scoped token, the Go port of
// Ulams\Auth\Support\IssuedToken (api/packages/auth/src/Support/IssuedToken.php):
// the secret exists only in this object and in the one response that carries
// it, never in the database. PersonalAccessTokenService::issue (task 101306)
// builds one inside its transaction and answers it to the controller.
//
// The PHP class carries readonly properties; the Go value object carries
// plain exported fields and nothing in the port writes them after the
// constructor (port/packages/auth/deviations.md).
type IssuedToken struct {
	// Secret is the plaintext token the client receives once; the
	// database stores only its hash.
	Secret string

	// Token is the Passport access token row the secret authenticates.
	Token passport.AccessToken

	// Meta is the api_token_meta row that marks the token as scoped.
	Meta ApiTokenMeta
}