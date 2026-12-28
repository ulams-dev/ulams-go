package identity

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"app/core"
	"app/tenancy"
)

// This file ports Ulams\Identity\Services\Oidc\OidcClient
// (api/packages/identity/src/Services/Oidc/OidcClient.php): a small OpenID
// Connect relying party (ADR 0120) — discovery, authorization code with PKCE,
// ID token validation, optional userinfo. Every call to the provider goes
// through the core SafeHttp (SSRF guard). The PHP test seam
// identity.http_handler maps to a SafeHttp fake in the tests (deviations.md).
//
// ID token rules: the algorithm must be on the allow-list (no none, no HMAC:
// a public key must never become a shared secret), the key comes from the
// provider's JWKS and must fit the algorithm family, iss equals the issuer
// exactly, aud contains our client id (and azp equals it when there are
// several audiences), exp is required, iat and nbf are checked with a small
// leeway, the nonce is the one stored with the login state, and sub is
// present.

// Algorithms is the allow-list of ID token signing algorithms, the PHP
// OidcClient::ALGORITHMS constant. No none, no HMAC: a public key must never
// become a shared secret.
var Algorithms = []string{"RS256", "RS384", "RS512", "PS256", "ES256", "ES384"}

// rsaAlgs and ecAlgs are the algorithm families the PHP OidcClient uses to
// check the JWKS key type fits the token's algorithm.
var rsaAlgs = []string{"RS256", "RS384", "RS512", "PS256"}
var ecAlgs = []string{"ES256", "ES384"}

// DiscoveryDocument is the validated OpenID Connect discovery document, the
// Go counterpart of the PHP discover() return array.
type DiscoveryDocument struct {
	Issuer                string `json:"issuer"`
	AuthorizationEndpoint string `json:"authorization_endpoint"`
	TokenEndpoint         string `json:"token_endpoint"`
	JwksUri               string `json:"jwks_uri"`
	UserinfoEndpoint      string `json:"userinfo_endpoint,omitempty"`
}

// TokenResponse is the token endpoint response, the Go counterpart of the
// PHP exchangeCode() return array.
type TokenResponse struct {
	IDToken     string  `json:"id_token"`
	AccessToken *string `json:"access_token"`
}

// Discover returns the provider's discovery document, cached and validated:
// issuer exactly as configured, https endpoints, PKCE S256 when the provider
// says which methods it supports. The Go port of OidcClient::discover.
func Discover(ctx context.Context, provider *IdentityProvider, refresh bool) (*DiscoveryDocument, error) {
	cfg := ConfigFrom(ctx)

	issuer, err := providerIssuer(provider)
	if err != nil {
		return nil, err
	}

	cacheKey := "identity:oidc:discovery:" + provider.ID.String() + ":" + sha1Hex(issuer)
	cache := tenancy.Cache(ctx)

	if refresh {
		_ = cache.Forget(ctx, cacheKey)
	}

	if doc, found, err := cache.Get[DiscoveryDocument](ctx, cacheKey); err == nil && found {
		return &doc, nil
	}

	discoveryURL := strings.TrimRight(issuer, "/") + "/.well-known/openid-configuration"
	document, err := getJson(ctx, discoveryURL, nil, OidcDiscoveryFailed)
	if err != nil {
		return nil, err
	}

	// The issuer must match exactly.
	docIssuer, _ := document["issuer"].(string)
	if docIssuer != issuer {
		return nil, NewOidcException(OidcIssuerMismatch, nil)
	}

	// The three required endpoints must be present and allowed.
	for _, endpoint := range []string{"authorization_endpoint", "token_endpoint", "jwks_uri"} {
		val, ok := document[endpoint].(string)
		if !ok || !endpointAllowed(val, cfg.AllowInsecureURLs) {
			return nil, NewOidcException(OidcInsecureEndpoint, nil)
		}
	}

	// The userinfo endpoint is optional; drop it when it is not allowed.
	userinfoEndpoint := ""
	if val, ok := document["userinfo_endpoint"].(string); ok && endpointAllowed(val, cfg.AllowInsecureURLs) {
		userinfoEndpoint = val
	}

	// When the provider lists its supported code challenge methods, S256 must
	// be among them.
	if methods, ok := document["code_challenge_methods_supported"]; ok {
		if methodList, ok := methods.([]any); ok {
			found := false
			for _, m := range methodList {
				if s, ok := m.(string); ok && s == "S256" {
					found = true
					break
				}
			}
			if !found {
				return nil, NewOidcException(OidcDiscoveryFailed, nil)
			}
		}
	}

	doc := &DiscoveryDocument{
		Issuer:                issuer,
		AuthorizationEndpoint: document["authorization_endpoint"].(string),
		TokenEndpoint:         document["token_endpoint"].(string),
		JwksUri:               document["jwks_uri"].(string),
		UserinfoEndpoint:      userinfoEndpoint,
	}

	_ = cache.Put(ctx, cacheKey, doc, cfg.OIDC.DiscoveryTTL)

	return doc, nil
}

// AuthorizationUrl builds the provider's authorization URL with the PKCE
// challenge. The Go port of OidcClient::authorizationUrl.
func AuthorizationUrl(ctx context.Context, provider *IdentityProvider, redirectUri, state, nonce, codeVerifier string) (string, error) {
	doc, err := Discover(ctx, provider, false)
	if err != nil {
		return "", err
	}

	oidc := providerOidc(provider)
	clientId := oidcString(oidc, "client_id")

	// Merge openid with the configured scopes, deduplicate.
	scopes := []string{"openid"}
	if configured, ok := oidc["scopes"]; ok {
		switch v := configured.(type) {
		case []any:
			for _, s := range v {
				scopes = append(scopes, fmt.Sprintf("%v", s))
			}
		case []string:
			scopes = append(scopes, v...)
		}
	} else {
		scopes = append(scopes, "email", "profile")
	}
	seen := make(map[string]bool, len(scopes))
	unique := scopes[:0:0]
	for _, s := range scopes {
		if !seen[s] {
			seen[s] = true
			unique = append(unique, s)
		}
	}

	params := url.Values{}
	params.Set("response_type", "code")
	params.Set("client_id", clientId)
	params.Set("redirect_uri", redirectUri)
	params.Set("scope", strings.Join(unique, " "))
	params.Set("state", state)
	params.Set("nonce", nonce)
	params.Set("code_challenge", Challenge(codeVerifier))
	params.Set("code_challenge_method", "S256")

	// PHP http_build_query with PHP_QUERY_RFC3986 encodes spaces as %20; Go's
	// url.Values.Encode uses +, so replace it.
	query := strings.ReplaceAll(params.Encode(), "+", "%20")

	separator := "?"
	if strings.Contains(doc.AuthorizationEndpoint, "?") {
		separator = "&"
	}

	return doc.AuthorizationEndpoint + separator + query, nil
}

// ExchangeCode redeems the authorization code at the token endpoint. The Go
// port of OidcClient::exchangeCode.
func ExchangeCode(ctx context.Context, provider *IdentityProvider, code, redirectUri, codeVerifier string) (*TokenResponse, error) {
	doc, err := Discover(ctx, provider, false)
	if err != nil {
		return nil, err
	}

	oidc := providerOidc(provider)
	clientId := oidcString(oidc, "client_id")
	secret := providerSecret(provider)

	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("code", code)
	form.Set("redirect_uri", redirectUri)
	form.Set("code_verifier", codeVerifier)

	headers := map[string]string{"Accept": "application/json"}

	tokenAuth := oidcString(oidc, "token_auth")
	if tokenAuth == "" {
		tokenAuth = "client_secret_basic"
	}

	if tokenAuth == "client_secret_post" {
		form.Set("client_id", clientId)
		form.Set("client_secret", secret)
	} else {
		// RFC 6749 2.3.1: the id and the secret are form-encoded before they
		// are base64-encoded.
		credentials := url.QueryEscape(clientId) + ":" + url.QueryEscape(secret)
		headers["Authorization"] = "Basic " + base64.StdEncoding.EncodeToString([]byte(credentials))
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, doc.TokenEndpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, NewOidcException(OidcTokenRequestFailed, err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	for k, v := range headers {
		req.Header.Set(k, v)
	}

	client := safeHttpClient(ctx)
	resp, err := client.Do(req)
	if err != nil {
		var oidcErr *OidcException
		if errors.As(err, &oidcErr) {
			return nil, oidcErr
		}

		return nil, NewOidcException(OidcTokenRequestFailed, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, NewOidcException(OidcTokenRequestFailed, nil)
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, NewOidcException(OidcTokenRequestFailed, err)
	}

	var result map[string]any
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, NewOidcException(OidcTokenRequestFailed, err)
	}

	idToken, ok := result["id_token"].(string)
	if !ok || idToken == "" {
		return nil, NewOidcException(OidcNoIDToken, nil)
	}

	var accessToken *string
	if at, ok := result["access_token"].(string); ok {
		accessToken = &at
	}

	return &TokenResponse{IDToken: idToken, AccessToken: accessToken}, nil
}

// ValidateIdToken verifies the signature and the claims of an ID token. The
// Go port of OidcClient::validateIdToken.
func ValidateIdToken(ctx context.Context, provider *IdentityProvider, idToken, expectedNonce string) (map[string]any, error) {
	cfg := ConfigFrom(ctx)

	doc, err := Discover(ctx, provider, false)
	if err != nil {
		return nil, err
	}

	// The token must have exactly three segments and not exceed 16384 bytes.
	segments := strings.Split(idToken, ".")
	if len(segments) != 3 || len(idToken) > 16384 {
		return nil, NewOidcException(OidcMalformed, nil)
	}

	// Decode the header.
	headerBytes, err := base64.RawURLEncoding.DecodeString(segments[0])
	if err != nil {
		return nil, NewOidcException(OidcMalformed, err)
	}
	var header map[string]any
	if err := json.Unmarshal(headerBytes, &header); err != nil {
		return nil, NewOidcException(OidcMalformed, err)
	}

	// The algorithm must be on the allow-list.
	alg, ok := header["alg"].(string)
	if !ok || !slices.Contains(Algorithms, alg) {
		return nil, NewOidcException(OidcBadAlgorithm, nil)
	}

	// The kid is optional.
	var kid *string
	if k, ok := header["kid"].(string); ok {
		kid = &k
	}

	// Get the signing key from the provider's JWKS.
	key, err := signingKey(ctx, provider, doc.JwksUri, alg, kid)
	if err != nil {
		return nil, err
	}

	// Validate the signature. Claims validation is done manually below, the
	// way the PHP code separates JWT::decode from checkClaims.
	claims := jwt.MapClaims{}
	_, err = jwt.ParseWithClaims(idToken, claims, func(token *jwt.Token) (any, error) {
		return key, nil
	}, jwt.WithoutClaimsValidation())
	if err != nil {
		if errors.Is(err, jwt.ErrTokenSignatureInvalid) {
			return nil, NewOidcException(OidcBadSignature, err)
		}

		return nil, NewOidcException(OidcMalformed, err)
	}

	// Time claims: exp is required; exp, nbf and iat are checked with leeway.
	now := time.Now()
	leeway := cfg.OIDC.Leeway

	expVal, ok := claims["exp"]
	if !ok {
		return nil, NewOidcException(OidcMissingClaim, nil)
	}
	expFloat, ok := expVal.(float64)
	if !ok {
		return nil, NewOidcException(OidcMalformed, nil)
	}
	exp := time.Unix(int64(expFloat), 0)
	if now.After(exp.Add(leeway)) {
		return nil, NewOidcException(OidcExpired, nil)
	}

	if nbfVal, ok := claims["nbf"]; ok {
		nbfFloat, ok := nbfVal.(float64)
		if !ok {
			return nil, NewOidcException(OidcMalformed, nil)
		}
		nbf := time.Unix(int64(nbfFloat), 0)
		if now.Add(leeway).Before(nbf) {
			return nil, NewOidcException(OidcNotYetValid, nil)
		}
	}

	// A future iat is not yet valid either, the way firebase/php-jwt treats it.
	if iatVal, ok := claims["iat"]; ok {
		iatFloat, ok := iatVal.(float64)
		if !ok {
			return nil, NewOidcException(OidcMalformed, nil)
		}
		iat := time.Unix(int64(iatFloat), 0)
		if now.Add(leeway).Before(iat) {
			return nil, NewOidcException(OidcNotYetValid, nil)
		}
	}

	// The remaining claims.
	if err := checkClaims(provider, claims, expectedNonce); err != nil {
		return nil, err
	}

	return claims, nil
}

// MergeUserInfo merges the userinfo claims into the ID token claims (the ID
// token wins); the userinfo sub must be the ID token's. The Go port of
// OidcClient::mergeUserInfo.
func MergeUserInfo(ctx context.Context, provider *IdentityProvider, claims map[string]any, accessToken *string) (map[string]any, error) {
	oidc := providerOidc(provider)
	if !oidcBool(oidc, "userinfo") {
		return claims, nil
	}

	doc, err := Discover(ctx, provider, false)
	if err != nil {
		return nil, err
	}
	if doc.UserinfoEndpoint == "" || accessToken == nil {
		return claims, nil
	}

	info, err := getJson(ctx, doc.UserinfoEndpoint, map[string]string{
		"Authorization": "Bearer " + *accessToken,
	}, OidcUserinfoFailed)
	if err != nil {
		return nil, err
	}

	// The userinfo sub must match the ID token's sub.
	infoSub, _ := info["sub"].(string)
	claimsSub, _ := claims["sub"].(string)
	if infoSub != claimsSub {
		return nil, NewOidcException(OidcSubjectMismatch, nil)
	}

	// Merge: the ID token claims win (PHP $claims + $info keeps left-hand
	// values for duplicate keys).
	merged := make(map[string]any, len(claims)+len(info))
	for k, v := range info {
		merged[k] = v
	}
	for k, v := range claims {
		merged[k] = v
	}

	return merged, nil
}

// ---------------------------------------------------------------------------
// Private helpers
// ---------------------------------------------------------------------------

// checkClaims validates the ID token claims the way the PHP checkClaims does:
// exp presence, iss, aud, azp, nonce and sub.
func checkClaims(provider *IdentityProvider, claims map[string]any, expectedNonce string) error {
	oidc := providerOidc(provider)

	// exp presence (the time check is done in ValidateIdToken).
	if _, ok := claims["exp"]; !ok {
		return NewOidcException(OidcMissingClaim, nil)
	}

	// iss must equal the issuer exactly.
	issuer, err := providerIssuer(provider)
	if err != nil {
		return err
	}
	claimsIssuer, _ := claims["iss"].(string)
	if claimsIssuer != issuer {
		return NewOidcException(OidcWrongIssuer, nil)
	}

	// aud must contain the client id.
	clientId := oidcString(oidc, "client_id")
	var audiences []string
	switch aud := claims["aud"].(type) {
	case string:
		audiences = []string{aud}
	case []any:
		for _, a := range aud {
			if s, ok := a.(string); ok {
				audiences = append(audiences, s)
			}
		}
	}
	if clientId == "" || !slices.Contains(audiences, clientId) {
		return NewOidcException(OidcWrongAudience, nil)
	}

	// azp: when there are several audiences, azp must equal the client id;
	// when azp is present at all, it must equal the client id.
	azp, hasAzp := claims["azp"].(string)
	if len(audiences) > 1 && (!hasAzp || azp != clientId) {
		return NewOidcException(OidcWrongAuthorizedParty, nil)
	}
	if hasAzp && azp != clientId {
		return NewOidcException(OidcWrongAuthorizedParty, nil)
	}

	// nonce must be the one stored with the login state.
	nonce, ok := claims["nonce"].(string)
	if !ok || expectedNonce == "" || subtle.ConstantTimeCompare([]byte(expectedNonce), []byte(nonce)) != 1 {
		return NewOidcException(OidcNonceMismatch, nil)
	}

	// sub must be present, non-empty and at most 255 characters.
	subject, ok := claims["sub"].(string)
	if !ok || subject == "" || len(subject) > 255 {
		return NewOidcException(OidcMissingClaim, nil)
	}

	return nil
}

// signingKey finds the JWKS key that fits the token's algorithm and returns
// the parsed public key. The Go port of OidcClient::signingKey.
func signingKey(ctx context.Context, provider *IdentityProvider, jwksUri, alg string, kid *string) (any, error) {
	var jwk map[string]any

	// An unknown kid refetches once: the provider may have rotated its keys.
	for _, refresh := range []bool{false, true} {
		var err error
		jwk, err = findJwk(ctx, provider, jwksUri, kid, alg, refresh)
		if err != nil {
			return nil, err
		}
		if jwk != nil {
			break
		}
	}
	if jwk == nil {
		return nil, NewOidcException(OidcUnknownKey, nil)
	}

	// The key type must fit the algorithm family.
	kty, _ := jwk["kty"].(string)
	fits := (kty == "RSA" && slices.Contains(rsaAlgs, alg)) || (kty == "EC" && slices.Contains(ecAlgs, alg))
	if !fits {
		return nil, NewOidcException(OidcBadAlgorithm, nil)
	}

	// When the JWK carries an alg or use, they must match.
	if jwkAlg, ok := jwk["alg"].(string); ok && jwkAlg != alg {
		return nil, NewOidcException(OidcBadAlgorithm, nil)
	}
	if use, ok := jwk["use"].(string); ok && use != "sig" {
		return nil, NewOidcException(OidcBadAlgorithm, nil)
	}

	key, err := parseJwk(jwk, alg)
	if err != nil {
		return nil, NewOidcException(OidcJwksFailed, err)
	}
	if key == nil {
		return nil, NewOidcException(OidcUnknownKey, nil)
	}

	return key, nil
}

// findJwk returns the JWKS key that matches the kid (or the only key when no
// kid is given). The Go port of OidcClient::findJwk.
func findJwk(ctx context.Context, provider *IdentityProvider, jwksUri string, kid *string, alg string, refresh bool) (map[string]any, error) {
	cacheKey := "identity:oidc:jwks:" + provider.ID.String() + ":" + sha1Hex(jwksUri)
	cache := tenancy.Cache(ctx)

	if refresh {
		_ = cache.Forget(ctx, cacheKey)
	}

	var jwks map[string]any
	found := false
	if cached, ok, err := cache.Get[map[string]any](ctx, cacheKey); err == nil && ok {
		jwks = cached
		found = true
	}

	fresh := false
	if !found {
		var err error
		jwks, err = getJson(ctx, jwksUri, nil, OidcJwksFailed)
		if err != nil {
			return nil, err
		}
		fresh = true
	}

	// Filter keys to only objects.
	keys := []any{}
	if rawKeys, ok := jwks["keys"].([]any); ok {
		for _, k := range rawKeys {
			if _, ok := k.(map[string]any); ok {
				keys = append(keys, k)
			}
		}
	}

	if fresh {
		_ = cache.Put(ctx, cacheKey, map[string]any{"keys": keys}, ConfigFrom(ctx).OIDC.JWKSTTL)
	}

	// Find the matching key.
	var candidates []map[string]any
	if kid != nil {
		for _, k := range keys {
			keyMap, _ := k.(map[string]any)
			if keyKid, ok := keyMap["kid"].(string); ok && keyKid == *kid {
				candidates = append(candidates, keyMap)
			}
		}
	} else if len(keys) == 1 {
		// No kid: use the only key when there is exactly one.
		if keyMap, ok := keys[0].(map[string]any); ok {
			candidates = append(candidates, keyMap)
		}
	}

	if len(candidates) == 0 {
		return nil, nil
	}

	return candidates[0], nil
}

// parseJwk parses a JWK into a crypto public key. The Go port of the PHP
// JWK::parseKey call, including the EC coordinate padding (RFC 7518 6.2.1.2
// makes EC coordinates as wide as the curve, but some providers strip leading
// zero bytes).
func parseJwk(jwk map[string]any, alg string) (any, error) {
	kty, _ := jwk["kty"].(string)
	switch kty {
	case "RSA":
		return parseRsaJwk(jwk)
	case "EC":
		return parseEcJwk(jwk)
	default:
		return nil, fmt.Errorf("unsupported key type: %s", kty)
	}
}

// parseRsaJwk parses an RSA JWK into an *rsa.PublicKey.
func parseRsaJwk(jwk map[string]any) (*rsa.PublicKey, error) {
	nStr, _ := jwk["n"].(string)
	eStr, _ := jwk["e"].(string)

	nBytes, err := base64.RawURLEncoding.DecodeString(nStr)
	if err != nil {
		return nil, fmt.Errorf("decoding RSA modulus: %w", err)
	}
	eBytes, err := base64.RawURLEncoding.DecodeString(eStr)
	if err != nil {
		return nil, fmt.Errorf("decoding RSA exponent: %w", err)
	}

	n := new(big.Int).SetBytes(nBytes)
	e := new(big.Int).SetBytes(eBytes)

	return &rsa.PublicKey{N: n, E: int(e.Int64())}, nil
}

// parseEcJwk parses an EC JWK into an *ecdsa.PublicKey, padding the
// coordinates to the curve size the way the PHP padEcCoordinates does.
func parseEcJwk(jwk map[string]any) (*ecdsa.PublicKey, error) {
	crv, _ := jwk["crv"].(string)
	var curve elliptic.Curve
	var size int
	switch crv {
	case "P-256":
		curve = elliptic.P256()
		size = 32
	case "P-384":
		curve = elliptic.P384()
		size = 48
	default:
		return nil, fmt.Errorf("unsupported curve: %s", crv)
	}

	xStr, _ := jwk["x"].(string)
	yStr, _ := jwk["y"].(string)

	xBytes, err := base64.RawURLEncoding.DecodeString(xStr)
	if err != nil {
		return nil, fmt.Errorf("decoding EC x coordinate: %w", err)
	}
	yBytes, err := base64.RawURLEncoding.DecodeString(yStr)
	if err != nil {
		return nil, fmt.Errorf("decoding EC y coordinate: %w", err)
	}

	// Pad to the curve size: some providers strip leading zero bytes.
	xBytes = padLeft(xBytes, size)
	yBytes = padLeft(yBytes, size)

	x := new(big.Int).SetBytes(xBytes)
	y := new(big.Int).SetBytes(yBytes)

	return &ecdsa.PublicKey{Curve: curve, X: x, Y: y}, nil
}

// padLeft left-pads b with zero bytes to the given size.
func padLeft(b []byte, size int) []byte {
	if len(b) >= size {
		return b
	}
	padded := make([]byte, size)
	copy(padded[size-len(b):], b)

	return padded
}

// providerIssuer returns the provider's configured issuer. The Go port of
// OidcClient::issuer.
func providerIssuer(provider *IdentityProvider) (string, error) {
	oidc := providerOidc(provider)
	issuer := oidcString(oidc, "issuer")
	if issuer == "" {
		return "", NewOidcException(OidcDiscoveryFailed, nil)
	}

	return issuer, nil
}

// providerOidc returns the provider's oidc settings map.
func providerOidc(provider *IdentityProvider) map[string]any {
	if provider.OIDC == nil {
		return map[string]any{}
	}

	return provider.OIDC.V
}

// providerSecret returns the provider's decrypted OIDC client secret.
func providerSecret(provider *IdentityProvider) string {
	if provider.OIDCClientSecret == nil {
		return ""
	}

	return provider.OIDCClientSecret.Value
}

// oidcString reads a string value from the oidc settings map.
func oidcString(oidc map[string]any, key string) string {
	if v, ok := oidc[key].(string); ok {
		return v
	}

	return ""
}

// oidcBool reads a boolean value from the oidc settings map.
func oidcBool(oidc map[string]any, key string) bool {
	if v, ok := oidc[key].(bool); ok {
		return v
	}

	return false
}

// endpointAllowed reports whether the URL's scheme is https, or http when
// allow_insecure_urls lifts the guard. The Go port of
// OidcClient::endpointAllowed.
func endpointAllowed(rawURL string, allowInsecure bool) bool {
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return false
	}
	scheme := strings.ToLower(parsed.Scheme)

	return scheme == "https" || (scheme == "http" && allowInsecure)
}

// httpClientFactory creates the SafeHttp client for outbound provider calls.
// Tests replace it with a fake via SetHttpClientFactory (the Go counterpart
// of the PHP identity.http_handler container binding).
var httpClientFactory = defaultHttpClientFactory

// SetHttpClientFactory replaces the factory that creates the SafeHttp client
// for outbound provider calls. Tests use it to inject a fake; pass nil to
// restore the default. The Go counterpart of the PHP identity.http_handler
// container binding (deviations.md).
func SetHttpClientFactory(factory func(ctx context.Context) *http.Client) {
	if factory == nil {
		httpClientFactory = defaultHttpClientFactory

		return
	}
	httpClientFactory = factory
}

// defaultHttpClientFactory returns the core SafeHttp client configured for
// the identity package's outbound calls. The Go port of OidcClient::http.
func defaultHttpClientFactory(ctx context.Context) *http.Client {
	cfg := ConfigFrom(ctx)

	return core.Client(core.SafeHTTPOptions{
		AllowInsecure: cfg.AllowInsecureURLs,
		MaxBytes:      cfg.OIDC.MaxResponseBytes,
		Timeout:       cfg.OIDC.Timeout,
		Label:         "identity provider URLs",
		Exception: func(message string) error {
			return NewOidcException(OidcInsecureEndpoint, nil)
		},
	})
}

// safeHttpClient returns the SafeHttp client for outbound provider calls,
// going through the factory so tests can inject a fake.
func safeHttpClient(ctx context.Context) *http.Client {
	return httpClientFactory(ctx)
}

// getJson makes a GET request and parses the JSON response. The Go port of
// OidcClient::getJson.
func getJson(ctx context.Context, rawURL string, headers map[string]string, failure string) (map[string]any, error) {
	client := safeHttpClient(ctx)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, NewOidcException(failure, err)
	}
	req.Header.Set("Accept", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}

	resp, err := client.Do(req)
	if err != nil {
		var oidcErr *OidcException
		if errors.As(err, &oidcErr) {
			return nil, oidcErr
		}

		return nil, NewOidcException(failure, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, NewOidcException(failure, nil)
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, NewOidcException(failure, err)
	}

	var result map[string]any
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, NewOidcException(failure, err)
	}

	return result, nil
}

// sha1Hex returns the hex-encoded SHA-1 hash of s, the PHP sha1() equivalent
// used in cache keys.
func sha1Hex(s string) string {
	h := sha1.Sum([]byte(s))

	return hex.EncodeToString(h[:])
}