package identity_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"strings"
	"testing"
	"time"

	"go.laravel.com/cache"

	"app/identity"
	identitytest "app/identity/testing"
	"app/tenancy"
)

// This file ports the PHP IdTokenValidationTest
// (api/packages/identity/tests/Feature/IdTokenValidationTest.php): every way
// an ID token can be wrong ends in "provider_failed" for the browser, a reason
// in the audit and no account. The signature, audience, authorized party,
// issuer, expiry, not-before, issued-at, nonce and subject checks, the alg
// allow-list (none and HMAC refused), the EC keys (including a coordinate with
// a leading zero byte), the JWKS kid refetch and caching, and the token
// endpoint and malformed token failures.
//
// The PHP rides the firebase/php-jwt JWT::decode, which validates exp, nbf and
// iat with a leeway; the Go port validates them by hand (the iat check was
// added with this task, deviations.md).

// ecKeyWithLeadingZero is an EC private key whose x coordinate starts with a
// zero byte, so the coordinate is 31 bytes long without padding (the PHP
// IdTokenValidationTest::EC_KEY_WITH_LEADING_ZERO).
const ecKeyWithLeadingZero = `-----BEGIN PRIVATE KEY-----
MIGHAgEAMBMGByqGSM49AgEGCCqGSM49AwEHBG0wawIBAQQg0uR9yLYi28ZPmu/v
qRGQUpfxIdPXPIbt4n6gSHVkHOuhRANCAAQAOo2b+l4e/7eskDsG4i6rzH5hJwPF
KO68JCbFA2Uzwl/NKSnVOahQBTQ8thTLYpqBWgY6s2jGzTA/oGGnvR27
-----END PRIVATE KEY-----`

// TestIdTokenASignatureFromAnotherKeyIsRefused ports
// testASignatureFromAnotherKeyIsRefused: signed with a key we never published,
// claiming the kid of one we did.
func TestIdTokenASignatureFromAnotherKeyIsRefused(t *testing.T) {
	client, a, h := oidcTenant(t)
	host := a.APIHost

	attacker := identitytest.NewFakeIdp()
	secret := attacker.PrivatePem("rsa1")

	result := h.OIDC.SignIn(nil, identitytest.SignInOptions{
		Secret: &secret, StartHost: &host, Host: &host,
	})

	assertOidcRefused(t, client, a, result.Response, identity.OidcBadSignature)
}

// TestIdTokenAnotherAudienceIsRefused ports testAnotherAudienceIsRefused.
func TestIdTokenAnotherAudienceIsRefused(t *testing.T) {
	client, a, h := oidcTenant(t)
	host := a.APIHost

	result := h.OIDC.SignIn(map[string]any{"aud": "another-client"},
		identitytest.SignInOptions{StartHost: &host, Host: &host})

	assertOidcRefused(t, client, a, result.Response, identity.OidcWrongAudience)
}

// TestIdTokenSeveralAudiencesNeedOurClientAsAuthorizedParty ports
// testSeveralAudiencesNeedOurClientAsAuthorizedParty.
func TestIdTokenSeveralAudiencesNeedOurClientAsAuthorizedParty(t *testing.T) {
	client, a, h := oidcTenant(t)
	host := a.APIHost

	result := h.OIDC.SignIn(map[string]any{"aud": []any{identitytest.ClientID, "other-api"}},
		identitytest.SignInOptions{StartHost: &host, Host: &host})

	assertOidcRefused(t, client, a, result.Response, identity.OidcWrongAuthorizedParty)
}

// TestIdTokenSeveralAudiencesAreFineWithTheRightAuthorizedParty ports
// testSeveralAudiencesAreFineWithTheRightAuthorizedParty.
func TestIdTokenSeveralAudiencesAreFineWithTheRightAuthorizedParty(t *testing.T) {
	client, a, h := oidcTenant(t)
	host := a.APIHost

	h.OIDC.SignIn(map[string]any{
		"aud": []any{identitytest.ClientID, "other-api"},
		"azp": identitytest.ClientID,
	}, identitytest.SignInOptions{StartHost: &host, Host: &host})

	if userCount(t, client, a, "ada@example.com") != 1 {
		t.Error("the valid several-audience sign-in created no account")
	}
}

// TestIdTokenAnotherAuthorizedPartyIsRefusedEvenWithOneAudience ports
// testAnotherAuthorizedPartyIsRefusedEvenWithOneAudience.
func TestIdTokenAnotherAuthorizedPartyIsRefusedEvenWithOneAudience(t *testing.T) {
	client, a, h := oidcTenant(t)
	host := a.APIHost

	result := h.OIDC.SignIn(map[string]any{"azp": "someone-else"},
		identitytest.SignInOptions{StartHost: &host, Host: &host})

	assertOidcRefused(t, client, a, result.Response, identity.OidcWrongAuthorizedParty)
}

// TestIdTokenAnotherIssuerIsRefused ports testAnotherIssuerIsRefused.
func TestIdTokenAnotherIssuerIsRefused(t *testing.T) {
	client, a, h := oidcTenant(t)
	host := a.APIHost

	result := h.OIDC.SignIn(map[string]any{"iss": "https://idp.example.test/realms/other"},
		identitytest.SignInOptions{StartHost: &host, Host: &host})
	assertOidcRefused(t, client, a, result.Response, identity.OidcWrongIssuer)

	h.OIDC.NewVerifier()
	result = h.OIDC.SignIn(map[string]any{"iss": identitytest.Issuer + "/"},
		identitytest.SignInOptions{StartHost: &host, Host: &host})
	assertOidcRefused(t, client, a, result.Response, identity.OidcWrongIssuer)
}

// TestIdTokenAnExpiredTokenIsRefused ports testAnExpiredTokenIsRefused.
func TestIdTokenAnExpiredTokenIsRefused(t *testing.T) {
	client, a, h := oidcTenant(t)
	host := a.APIHost

	result := h.OIDC.SignIn(map[string]any{
		"exp": time.Now().Add(-120 * time.Second).Unix(),
		"iat": time.Now().Add(-400 * time.Second).Unix(),
	}, identitytest.SignInOptions{StartHost: &host, Host: &host})

	assertOidcRefused(t, client, a, result.Response, identity.OidcExpired)
}

// TestIdTokenASmallClockSkewIsTolerated ports testASmallClockSkewIsTolerated.
func TestIdTokenASmallClockSkewIsTolerated(t *testing.T) {
	client, a, h := oidcTenant(t)
	host := a.APIHost

	h.OIDC.SignIn(map[string]any{
		"exp": time.Now().Add(-30 * time.Second).Unix(),
		"iat": time.Now().Add(-400 * time.Second).Unix(),
	}, identitytest.SignInOptions{StartHost: &host, Host: &host})

	if userCount(t, client, a, "ada@example.com") != 1 {
		t.Error("the clock-skew token was refused")
	}
}

// TestIdTokenATokenThatIsNotValidYetIsRefused ports
// testATokenThatIsNotValidYetIsRefused.
func TestIdTokenATokenThatIsNotValidYetIsRefused(t *testing.T) {
	client, a, h := oidcTenant(t)
	host := a.APIHost

	result := h.OIDC.SignIn(map[string]any{"nbf": time.Now().Add(600 * time.Second).Unix()},
		identitytest.SignInOptions{StartHost: &host, Host: &host})
	assertOidcRefused(t, client, a, result.Response, identity.OidcNotYetValid)

	h.OIDC.NewVerifier()
	result = h.OIDC.SignIn(map[string]any{"iat": time.Now().Add(600 * time.Second).Unix()},
		identitytest.SignInOptions{StartHost: &host, Host: &host})
	assertOidcRefused(t, client, a, result.Response, identity.OidcNotYetValid)
}

// TestIdTokenATokenWithoutExpiryIsRefused ports testATokenWithoutExpiryIsRefused.
func TestIdTokenATokenWithoutExpiryIsRefused(t *testing.T) {
	client, a, h := oidcTenant(t)
	host := a.APIHost

	result := h.OIDC.SignIn(map[string]any{"exp": nil},
		identitytest.SignInOptions{StartHost: &host, Host: &host})

	assertOidcRefused(t, client, a, result.Response, identity.OidcMissingClaim)
}

// TestIdTokenATokenWithoutSubjectIsRefused ports testATokenWithoutSubjectIsRefused.
func TestIdTokenATokenWithoutSubjectIsRefused(t *testing.T) {
	client, a, h := oidcTenant(t)
	host := a.APIHost

	result := h.OIDC.SignIn(map[string]any{"sub": nil},
		identitytest.SignInOptions{StartHost: &host, Host: &host})

	assertOidcRefused(t, client, a, result.Response, identity.OidcMissingClaim)
}

// TestIdTokenAnotherNonceIsRefused ports testAnotherNonceIsRefused.
func TestIdTokenAnotherNonceIsRefused(t *testing.T) {
	client, a, h := oidcTenant(t)
	host := a.APIHost

	result := h.OIDC.SignIn(map[string]any{"nonce": "not-the-one-we-sent"},
		identitytest.SignInOptions{StartHost: &host, Host: &host})

	assertOidcRefused(t, client, a, result.Response, identity.OidcNonceMismatch)
}

// TestIdTokenATokenWithoutNonceIsRefused ports testATokenWithoutNonceIsRefused.
func TestIdTokenATokenWithoutNonceIsRefused(t *testing.T) {
	client, a, h := oidcTenant(t)
	host := a.APIHost

	result := h.OIDC.SignIn(map[string]any{"nonce": nil},
		identitytest.SignInOptions{StartHost: &host, Host: &host})

	assertOidcRefused(t, client, a, result.Response, identity.OidcNonceMismatch)
}

// TestIdTokenAlgNoneIsRefused ports testAlgNoneIsRefused.
func TestIdTokenAlgNoneIsRefused(t *testing.T) {
	client, a, h := oidcTenant(t)
	host := a.APIHost

	result := h.OIDC.SignIn(nil, identitytest.SignInOptions{
		Alg: "none", StartHost: &host, Host: &host,
	})

	assertOidcRefused(t, client, a, result.Response, identity.OidcBadAlgorithm)
}

// TestIdTokenAHmacTokenSignedWithThePublicKeyIsRefused ports
// testAHmacTokenSignedWithThePublicKeyIsRefused: the classic algorithm
// confusion, HS256 with the RSA public key as the shared secret.
func TestIdTokenAHmacTokenSignedWithThePublicKeyIsRefused(t *testing.T) {
	client, a, h := oidcTenant(t)
	host := a.APIHost

	publicPem := h.IdP.PublicPem("rsa1")
	result := h.OIDC.SignIn(nil, identitytest.SignInOptions{
		Alg: "HS256", Secret: &publicPem, StartHost: &host, Host: &host,
	})

	assertOidcRefused(t, client, a, result.Response, identity.OidcBadAlgorithm)
}

// TestIdTokenAnEcKeyCannotVerifyAnRsaAlgorithmAndTheOtherWayRound ports
// testAnEcKeyCannotVerifyAnRsaAlgorithmAndTheOtherWayRound: the header says
// RS256 but the kid points at the EC key.
func TestIdTokenAnEcKeyCannotVerifyAnRsaAlgorithmAndTheOtherWayRound(t *testing.T) {
	client, a, h := oidcTenant(t)
	host := a.APIHost

	started := h.OIDC.Start("acme", nil, &host)
	started.AssertStatus(http.StatusFound)
	authQuery := identitytest.QueryOf(started.Header.Get("Location"))

	token := h.IdP.IdToken(authQuery["nonce"], nil, "RS256", "rsa1", nil)
	forged := forgeKid(t, token, "ec1")
	h.IdP.TokenBody = map[string]any{"id_token": forged, "access_token": "a"}

	res := h.OIDC.AnswerCallback("acme", authQuery["state"], identitytest.SignInOptions{Host: &host})

	assertOidcRefused(t, client, a, res, identity.OidcBadAlgorithm)
}

// TestIdTokenAnEcSignedTokenIsAccepted ports testAnEcSignedTokenIsAccepted.
func TestIdTokenAnEcSignedTokenIsAccepted(t *testing.T) {
	client, a, h := oidcTenant(t)
	host := a.APIHost

	h.OIDC.SignIn(nil, identitytest.SignInOptions{
		Alg: "ES256", Kid: "ec1", StartHost: &host, Host: &host,
	})

	if userCount(t, client, a, "ada@example.com") != 1 {
		t.Error("the EC-signed token was refused")
	}
}

// TestIdTokenAnEcKeyWithALeadingZeroByteIsAccepted ports
// testAnEcKeyWithALeadingZeroByteIsAccepted: the x coordinate starts with a
// zero byte, so it is 31 bytes long without padding.
func TestIdTokenAnEcKeyWithALeadingZeroByteIsAccepted(t *testing.T) {
	client, a, h := oidcTenant(t)

	block, _ := pem.Decode([]byte(ecKeyWithLeadingZero))
	if block == nil {
		t.Fatal("decoding the EC key PEM")
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		t.Fatalf("parsing the EC key: %v", err)
	}
	ecKey, ok := parsed.(*ecdsa.PrivateKey)
	if !ok {
		t.Fatal("the key is not an EC private key")
	}
	if len(ecKey.X.Bytes()) != 31 {
		t.Fatalf("the x coordinate is %d bytes, want 31", len(ecKey.X.Bytes()))
	}

	h.IdP.AddEcFromPem("ec-zero", ecKeyWithLeadingZero)

	for _, strip := range []bool{false, true} {
		h.IdP.Jwks = []map[string]any{h.IdP.PublicJwk("ec-zero", strip)}

		slug := "zero0"
		if strip {
			slug = "zero1"
		}
		provider := h.ProviderWith(t, slug, nil)
		idToken := h.IdP.IdToken("n1", nil, "ES256", "ec-zero", nil)

		claims := validateIdTokenInTenant(t, client, a, provider, idToken, "n1")
		if claims["sub"] != "subject-1" {
			t.Errorf("the sub = %v, want subject-1", claims["sub"])
		}
	}
}

// TestIdTokenEveryRandomEcKeyValidatesWhetherOrNotItsCoordinatesAreStripped
// ports testEveryRandomEcKeyValidatesWhetherOrNotItsCoordinatesAreStripped:
// 500 fresh EC keys, each validated with and without the leading-zero strip.
func TestIdTokenEveryRandomEcKeyValidatesWhetherOrNotItsCoordinatesAreStripped(t *testing.T) {
	client, a, h := oidcTenant(t)

	provider := h.ProviderWith(t, "loop", nil)

	for i := 0; i < 500; i++ {
		h.IdP.AddEc("ec-loop")
		for _, strip := range []bool{false, true} {
			h.IdP.Jwks = []map[string]any{h.IdP.PublicJwk("ec-loop", strip)}
			idToken := h.IdP.IdToken("n1", nil, "ES256", "ec-loop", nil)

			claims := validateIdTokenInTenant(t, client, a, provider, idToken, "n1")
			if claims["sub"] != "subject-1" {
				t.Fatalf("iteration %d: the sub = %v, want subject-1", i, claims["sub"])
			}
		}
	}
}

// TestIdTokenAnUnknownKidRefetchesTheKeysOnceAndThenFails ports
// testAnUnknownKidRefetchesTheKeysOnceAndThenFails.
func TestIdTokenAnUnknownKidRefetchesTheKeysOnceAndThenFails(t *testing.T) {
	client, a, h := oidcTenant(t)
	host := a.APIHost

	h.IdP.AddRsa("rsa-unknown")

	// The provider does not publish rsa-unknown.
	result := h.OIDC.SignIn(nil, identitytest.SignInOptions{
		Kid: "rsa-unknown", StartHost: &host, Host: &host,
	})

	assertOidcRefused(t, client, a, result.Response, identity.OidcUnknownKey)

	if h.IdP.JwksFetches != 2 {
		t.Errorf("the JWKS fetches = %d, want 2", h.IdP.JwksFetches)
	}
}

// TestIdTokenARotatedKeyIsPickedUpByTheRefetch ports
// testARotatedKeyIsPickedUpByTheRefetch.
func TestIdTokenARotatedKeyIsPickedUpByTheRefetch(t *testing.T) {
	client, a, h := oidcTenant(t)
	host := a.APIHost

	h.OIDC.SignIn(nil, identitytest.SignInOptions{Kid: "rsa1", StartHost: &host, Host: &host})
	if h.IdP.JwksFetches != 1 {
		t.Fatalf("the JWKS fetches = %d, want 1", h.IdP.JwksFetches)
	}

	h.IdP.AddRsa("rsa2")
	h.IdP.Jwks = append(h.IdP.Jwks, h.IdP.PublicJwk("rsa2", false))
	h.OIDC.NewVerifier()
	h.OIDC.SignIn(map[string]any{"sub": "subject-2", "email": "bob@example.com"},
		identitytest.SignInOptions{Kid: "rsa2", StartHost: &host, Host: &host})

	if h.IdP.JwksFetches != 2 {
		t.Errorf("the JWKS fetches = %d, want 2", h.IdP.JwksFetches)
	}
	if userCount(t, client, a, "bob@example.com") != 1 {
		t.Error("the rotated-key sign-in created no account")
	}
}

// TestIdTokenKeysAndDiscoveryAreCachedBetweenLogins ports
// testKeysAndDiscoveryAreCachedBetweenLogins.
func TestIdTokenKeysAndDiscoveryAreCachedBetweenLogins(t *testing.T) {
	_, a, h := oidcTenant(t)
	host := a.APIHost

	// The first login fetches the discovery document and the signing keys.
	h.OIDC.SignIn(nil, identitytest.SignInOptions{StartHost: &host, Host: &host})
	if h.IdP.JwksFetches != 1 || h.IdP.DiscoveryFetches != 1 {
		t.Fatalf("the first login's fetches = [%d, %d], want [1, 1]", h.IdP.JwksFetches, h.IdP.DiscoveryFetches)
	}

	// The PHP test's second login re-fetches ([2, 2]) because creating the
	// account flushes the whole cache — the model-fields package is not ported
	// yet, so the Go port does not flush on user creation, and the second and
	// third logins read the cache instead (deviations.md).
	h.OIDC.NewVerifier()
	h.OIDC.SignIn(nil, identitytest.SignInOptions{StartHost: &host, Host: &host})
	if h.IdP.JwksFetches != 1 || h.IdP.DiscoveryFetches != 1 {
		t.Errorf("the second login's fetches = [%d, %d], want [1, 1] from the cache", h.IdP.JwksFetches, h.IdP.DiscoveryFetches)
	}

	h.OIDC.NewVerifier()
	h.OIDC.SignIn(nil, identitytest.SignInOptions{StartHost: &host, Host: &host})
	if h.IdP.JwksFetches != 1 || h.IdP.DiscoveryFetches != 1 {
		t.Errorf("the third login's fetches = [%d, %d], want [1, 1] from the cache", h.IdP.JwksFetches, h.IdP.DiscoveryFetches)
	}
}

// TestIdTokenAKeyMarkedForEncryptionIsNotUsedForSignatures ports
// testAKeyMarkedForEncryptionIsNotUsedForSignatures.
func TestIdTokenAKeyMarkedForEncryptionIsNotUsedForSignatures(t *testing.T) {
	client, a, h := oidcTenant(t)
	host := a.APIHost

	encKey := h.IdP.PublicJwk("rsa1", false)
	encKey["use"] = "enc"
	h.IdP.Jwks = []map[string]any{encKey}

	result := h.OIDC.SignIn(nil, identitytest.SignInOptions{StartHost: &host, Host: &host})

	assertOidcRefused(t, client, a, result.Response, identity.OidcBadAlgorithm)
}

// TestIdTokenAnIdTokenThatIsNotAJwtIsRefused ports
// testAnIdTokenThatIsNotAJwtIsRefused.
func TestIdTokenAnIdTokenThatIsNotAJwtIsRefused(t *testing.T) {
	client, a, h := oidcTenant(t)
	host := a.APIHost

	notJwt := "not.a.jwt.at.all"
	result := h.OIDC.SignIn(nil, identitytest.SignInOptions{
		IDToken: &notJwt, StartHost: &host, Host: &host,
	})
	assertOidcRefused(t, client, a, result.Response, identity.OidcMalformed)

	h.OIDC.NewVerifier()
	long := strings.Repeat("a", 20000)
	result = h.OIDC.SignIn(nil, identitytest.SignInOptions{
		IDToken: &long, StartHost: &host, Host: &host,
	})
	assertOidcRefused(t, client, a, result.Response, identity.OidcMalformed)
}

// TestIdTokenATokenEndpointErrorIsRefused ports testATokenEndpointErrorIsRefused.
func TestIdTokenATokenEndpointErrorIsRefused(t *testing.T) {
	client, a, h := oidcTenant(t)
	host := a.APIHost

	started := h.OIDC.Start("acme", nil, &host)
	started.AssertStatus(http.StatusFound)
	authQuery := identitytest.QueryOf(started.Header.Get("Location"))

	h.IdP.TokenBody = map[string]any{"error": "invalid_grant"}
	h.IdP.TokenStatus = 400

	res := h.OIDC.AnswerCallback("acme", authQuery["state"], identitytest.SignInOptions{Host: &host})

	assertOidcRefused(t, client, a, res, identity.OidcTokenRequestFailed)
}

// TestIdTokenAnAnswerWithoutAnIdTokenIsRefused ports
// testAnAnswerWithoutAnIdTokenIsRefused.
func TestIdTokenAnAnswerWithoutAnIdTokenIsRefused(t *testing.T) {
	client, a, h := oidcTenant(t)
	host := a.APIHost

	started := h.OIDC.Start("acme", nil, &host)
	started.AssertStatus(http.StatusFound)
	authQuery := identitytest.QueryOf(started.Header.Get("Location"))

	h.IdP.TokenBody = map[string]any{"access_token": "a", "token_type": "Bearer"}

	res := h.OIDC.AnswerCallback("acme", authQuery["state"], identitytest.SignInOptions{Host: &host})

	assertOidcRefused(t, client, a, res, identity.OidcNoIDToken)
}

// TestIdTokenACallbackWithoutACodeIsRefused ports testACallbackWithoutACodeIsRefused.
func TestIdTokenACallbackWithoutACodeIsRefused(t *testing.T) {
	client, a, h := oidcTenant(t)
	host := a.APIHost

	started := h.OIDC.Start("acme", nil, &host)
	started.AssertStatus(http.StatusFound)
	authQuery := identitytest.QueryOf(started.Header.Get("Location"))

	noCode := ""
	res := h.OIDC.AnswerCallback("acme", authQuery["state"], identitytest.SignInOptions{
		Code: &noCode, Host: &host,
	})

	assertOidcRefused(t, client, a, res, "no_code")
}

// validateIdTokenInTenant flushes the cache and validates the ID token in the
// tenant's context, the PHP app(OidcClient)->validateIdToken behind a
// Cache::flush.
func validateIdTokenInTenant(t *testing.T, client interface{ Context() context.Context }, tenant tenancy.Tenant, provider *identity.IdentityProvider, idToken, nonce string) map[string]any {
	t.Helper()

	var claims map[string]any
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		if err := cache.From(ctx).Flush(ctx); err != nil {
			return err
		}

		var err error
		claims, err = identity.ValidateIdToken(ctx, provider, idToken, nonce)

		return err
	}); err != nil {
		t.Fatalf("validating the ID token: %v", err)
	}

	return claims
}

// forgeKid answers the token with its header's kid replaced, the PHP
// IdTokenValidationTest's header forgery.
func forgeKid(t *testing.T, token, kid string) string {
	t.Helper()

	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		t.Fatalf("the token has %d segments, want 3", len(parts))
	}

	headerBytes, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		t.Fatalf("decoding the header: %v", err)
	}

	var header map[string]any
	if err := json.Unmarshal(headerBytes, &header); err != nil {
		t.Fatalf("decoding the header JSON: %v", err)
	}
	header["kid"] = kid

	forgedHeader, err := json.Marshal(header)
	if err != nil {
		t.Fatalf("encoding the header: %v", err)
	}

	return base64.RawURLEncoding.EncodeToString(forgedHeader) + "." + parts[1] + "." + parts[2]
}