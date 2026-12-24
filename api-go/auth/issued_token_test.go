package auth_test

import (
	"testing"

	"app/auth"
	"app/passport"
)

// This file is the Go port of tests/Unit/IssuedTokenQwenTest.php: the
// IssuedToken value object carries the secret, the Passport token and the
// api_token_meta row it was minted with. The PHP class is readonly; the Go
// value object carries plain fields and nothing in the port writes them
// after the constructor (port/packages/auth/deviations.md), so the
// read-only test has no Go counterpart.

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

func TestIssuedTokenMetaIsCorrect(t *testing.T) {
	// The PHP test builds the meta with a scope attribute and reads it
	// back through toArray(); the Go meta carries its columns as fields.
	meta := auth.ApiTokenMeta{TokenID: "token-id", Kind: auth.ApiTokenKindAgent, CreatedVia: "cli"}

	issued := auth.IssuedToken{Secret: "test_secret", Token: passport.AccessToken{ID: "token-id"}, Meta: meta}

	if issued.Meta.Kind != auth.ApiTokenKindAgent || issued.Meta.CreatedVia != "cli" {
		t.Errorf("the issued token's meta = %+v, want the agent kind created via the cli", issued.Meta)
	}
}