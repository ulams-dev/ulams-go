package identitytest

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// This file ports tests/Support/FakeIdp.php
// (api/packages/identity/tests/Support): an OpenID Connect provider in
// memory — discovery, JWKS, token and userinfo endpoints, with locally
// generated RSA and EC keys. The PHP plugs it into the client as the
// `identity.http_handler` container binding; the Go port installs it through
// the identity package's SetHttpClientFactory seam (deviations.md). Every
// request the application makes to the provider is recorded.
//
// Nothing here needs an external service: the keys are generated in the
// process and the endpoints answer from memory.

// The fake provider's well-known values, the PHP FakeIdp constants.
const (
	Issuer        = "https://idp.example.test/realms/acme"
	ClientID      = "ulams-web"
	ClientSecret  = "correct-horse-battery-staple-9f3a1c"
)

// RecordedRequest is one request the application made to the fake provider:
// the method, the URL, the headers (joined with commas the way the PHP
// array_map does) and the form body of a POST.
type RecordedRequest struct {
	Method  string
	URL     string
	Headers map[string]string
	Form    map[string]string
}

// FakeIdp is an in-memory OpenID Connect provider. The zero value is not
// usable; call NewFakeIdp.
type FakeIdp struct {
	// Requests records every request the application made, in order.
	Requests []RecordedRequest
	// Discovery holds the overrides merged into the discovery document; a nil
	// value removes the key.
	Discovery map[string]any
	// JwksFetches counts the JWKS endpoint hits.
	JwksFetches int
	// DiscoveryFetches counts the discovery endpoint hits.
	DiscoveryFetches int
	// TokenStatus is the status the token endpoint answers; the PHP default
	// is 200.
	TokenStatus int
	// TokenBody is the body of the token endpoint; nil answers the PHP
	// default, an invalid_grant 400.
	TokenBody map[string]any
	// Userinfo is the body of the userinfo endpoint.
	Userinfo map[string]any
	// UserinfoStatus is the status the userinfo endpoint answers.
	UserinfoStatus int
	// Jwks is the key set served; it defaults to the RSA and the EC key.
	Jwks []map[string]any

	mu          sync.Mutex
	privateKeys map[string]interface{} // kid => *rsa.PrivateKey or *ecdsa.PrivateKey
	pems        map[string]string      // kid => PEM private key
}

// NewFakeIdp returns a fake provider holding a fresh RSA key (kid "rsa1")
// and a fresh EC key (kid "ec1"), the PHP constructor.
func NewFakeIdp() *FakeIdp {
	f := &FakeIdp{
		TokenStatus: 200,
		Userinfo:    map[string]any{},
		UserinfoStatus: 200,
		privateKeys: map[string]interface{}{},
		pems:        map[string]string{},
	}
	f.AddRsa("rsa1")
	f.AddEc("ec1")
	f.Jwks = []map[string]any{f.PublicJwk("rsa1", false), f.PublicJwk("ec1", false)}

	return f
}

// AddRsa adds a fresh 2048-bit RSA key under kid.
func (f *FakeIdp) AddRsa(kid string) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		panic(fmt.Sprintf("fake idp: generating the RSA key: %v", err))
	}
	f.store(kid, key, string(pem.EncodeToMemory(&pem.Block{
		Type:  "RSA PRIVATE KEY",
		Bytes: marshalPKCS1(key),
	})))
}

// AddEc adds a fresh prime256v1 EC key under kid.
func (f *FakeIdp) AddEc(kid string) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		panic(fmt.Sprintf("fake idp: generating the EC key: %v", err))
	}
	f.store(kid, key, string(pem.EncodeToMemory(&pem.Block{
		Type:  "PRIVATE KEY",
		Bytes: marshalEC(key),
	})))
}

// AddEcFromPem adds an EC key given as PEM under kid, for fixtures whose
// coordinates start with a zero byte.
func (f *FakeIdp) AddEcFromPem(kid, keyPEM string) {
	key, err := parsePrivateKeyPEM(keyPEM)
	if err != nil {
		panic(fmt.Sprintf("fake idp: parsing the EC key: %v", err))
	}

	if _, ok := key.(*ecdsa.PrivateKey); !ok {
		panic(fmt.Sprintf("fake idp: the key %s is not an EC private key", kid))
	}

	f.store(kid, key, keyPEM)
}

func (f *FakeIdp) store(kid string, key interface{}, keyPEM string) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.privateKeys[kid] = key
	f.pems[kid] = keyPEM
}

// PrivatePem answers the PEM private key stored under kid.
func (f *FakeIdp) PrivatePem(kid string) string {
	f.mu.Lock()
	defer f.mu.Unlock()

	return f.pems[kid]
}

// PublicJwk answers the public JWK of the key stored under kid. The EC
// coordinates are fixed-width 32 bytes (RFC 7518 6.2.1.2); stripLeadingZeros
// publishes them the way a sloppy provider would, without the padding.
func (f *FakeIdp) PublicJwk(kid string, stripLeadingZeros bool) map[string]any {
	f.mu.Lock()
	key := f.privateKeys[kid]
	f.mu.Unlock()

	b64 := func(bytes []byte) string {
		return strings.TrimRight(base64.RawURLEncoding.EncodeToString(bytes), "=")
	}

	switch k := key.(type) {
	case *rsa.PrivateKey:
		return map[string]any{
			"kty": "RSA", "kid": kid, "use": "sig",
			"n": b64(k.N.Bytes()),
			"e": b64(big.NewInt(int64(k.E)).Bytes()),
		}
	case *ecdsa.PrivateKey:
		coordinate := func(bytes []byte) []byte {
			if stripLeadingZeros {
				return trimLeftZero(bytes)
			}
			return padLeft(bytes, 32)
		}

		return map[string]any{
			"kty": "EC", "kid": kid, "use": "sig", "crv": "P-256",
			"x": b64(coordinate(k.X.Bytes())),
			"y": b64(coordinate(k.Y.Bytes())),
		}
	default:
		panic(fmt.Sprintf("fake idp: the key %s is neither RSA nor EC", kid))
	}
}

// PublicPem answers the PEM public key of the key stored under kid.
func (f *FakeIdp) PublicPem(kid string) string {
	f.mu.Lock()
	key := f.privateKeys[kid]
	f.mu.Unlock()

	switch k := key.(type) {
	case *rsa.PrivateKey:
		der, err := marshalPKIX(&k.PublicKey)
		if err != nil {
			panic(err)
		}

		return string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))
	case *ecdsa.PrivateKey:
		der, err := marshalPKIX(&k.PublicKey)
		if err != nil {
			panic(err)
		}

		return string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))
	default:
		panic(fmt.Sprintf("fake idp: the key %s is neither RSA nor EC", kid))
	}
}

// DiscoveryDocument answers the discovery document with the overrides merged
// in; a nil override removes the key.
func (f *FakeIdp) DiscoveryDocument() map[string]any {
	doc := map[string]any{
		"issuer":         Issuer,
		"authorization_endpoint": Issuer + "/protocol/openid-connect/auth",
		"token_endpoint":         Issuer + "/protocol/openid-connect/token",
		"jwks_uri":               Issuer + "/protocol/openid-connect/certs",
		"userinfo_endpoint":      Issuer + "/protocol/openid-connect/userinfo",
		"code_challenge_methods_supported": []string{"S256", "plain"},
	}

	for key, value := range f.Discovery {
		if value == nil {
			delete(doc, key)
		} else {
			doc[key] = value
		}
	}

	return doc
}

// IdToken signs an ID token. The defaults describe a valid one for nonce:
// alg RS256 over the "rsa1" key. A nil value in claims removes the claim; a
// non-nil secret signs with HS256 instead of the stored key.
func (f *FakeIdp) IdToken(nonce string, claims map[string]any, alg, kid string, secret *string) string {
	if alg == "" {
		alg = "RS256"
	}
	if kid == "" {
		kid = "rsa1"
	}

	now := time.Now()
	payload := map[string]any{
		"iss": Issuer,
		"aud": ClientID,
		"sub": "subject-1",
		"exp": now.Add(300 * time.Second).Unix(),
		"iat": now.Unix(),
		"nonce": nonce,
		"email": "ada@example.com",
		"email_verified": true,
		"given_name": "Ada",
		"family_name": "Lovelace",
	}

	for name, value := range claims {
		if value == nil {
			delete(payload, name)
		} else {
			payload[name] = value
		}
	}

	if alg == "none" {
		return Unsigned(map[string]any{"alg": "none", "typ": "JWT", "kid": kid}, payload)
	}

	f.mu.Lock()
	key := f.privateKeys[kid]
	f.mu.Unlock()

	token := jwt.NewWithClaims(signingMethodFor(alg), jwt.MapClaims(payload))
	token.Header["kid"] = kid

	var signingKey interface{} = key
	if secret != nil {
		signingKey = []byte(*secret)

		// An RSA or EC secret is a PEM private key signed with a key the
		// provider never published: golang-jwt signs with the parsed key, not
		// its bytes (the PHP firebase/php-jwt parses the PEM string the same
		// way). An HMAC secret stays the raw bytes.
		switch alg {
		case "RS256", "RS384", "RS512", "PS256", "ES256", "ES384":
			if parsed, err := parsePrivateKeyPEM(*secret); err == nil {
				signingKey = parsed
			}
		}
	}

	signed, err := token.SignedString(signingKey)
	if err != nil {
		panic(fmt.Sprintf("fake idp: signing the ID token: %v", err))
	}

	return signed
}

// Unsigned answers a token with the header and claims given as they are and
// an arbitrary signature, for the alg: none cases: the PHP
// FakeIdp::unsigned.
func Unsigned(header, payload map[string]any) string {
	b64 := func(v any) string {
		encoded, err := json.Marshal(v)
		if err != nil {
			panic(err)
		}

		return strings.TrimRight(base64.RawURLEncoding.EncodeToString(encoded), "=")
	}

	return b64(header) + "." + b64(payload) + "."
}

// RequestsTo answers the recorded requests whose URL path ends with suffix.
func (f *FakeIdp) RequestsTo(suffix string) []RecordedRequest {
	f.mu.Lock()
	defer f.mu.Unlock()

	var out []RecordedRequest
	for _, recorded := range f.Requests {
		parsed, err := url.Parse(recorded.URL)
		if err != nil {
			continue
		}
		if strings.HasSuffix(parsed.Path, suffix) {
			out = append(out, recorded)
		}
	}

	return out
}

// ServeHTTP answers the fake provider's endpoints and records the request,
// the Go counterpart of the PHP handler(). It answers the discovery, the
// JWKS, the token and the userinfo endpoints; anything else answers a 404.
func (f *FakeIdp) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.Requests = append(f.Requests, RecordedRequest{
		Method:  r.Method,
		URL:     r.URL.String(),
		Headers: flattenHeaders(r.Header),
		Form:    parseForm(r),
	})
	f.mu.Unlock()

	path := r.URL.Path
	jsonResponse := func(body any, status int) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		encoded, err := json.Marshal(body)
		if err != nil {
			panic(err)
		}
		_, _ = w.Write(encoded)
	}

	switch {
	case strings.HasSuffix(path, "/.well-known/openid-configuration"):
		f.mu.Lock()
		f.DiscoveryFetches++
		f.mu.Unlock()
		jsonResponse(f.DiscoveryDocument(), http.StatusOK)
	case strings.HasSuffix(path, "/openid-connect/certs"):
		f.mu.Lock()
		f.JwksFetches++
		keys := f.Jwks
		f.mu.Unlock()
		jsonResponse(map[string]any{"keys": keys}, http.StatusOK)
	case strings.HasSuffix(path, "/openid-connect/token"):
		f.mu.Lock()
		body, status := f.TokenBody, f.TokenStatus
		f.mu.Unlock()
		if body == nil {
			jsonResponse(map[string]any{"error": "invalid_grant"}, http.StatusBadRequest)

			return
		}
		jsonResponse(body, status)
	case strings.HasSuffix(path, "/openid-connect/userinfo"):
		f.mu.Lock()
		body, status := f.Userinfo, f.UserinfoStatus
		f.mu.Unlock()
		jsonResponse(body, status)
	default:
		jsonResponse(map[string]any{"error": "not_found"}, http.StatusNotFound)
	}
}

// parseForm reads a POST body as form values; the PHP parse_str.
func parseForm(r *http.Request) map[string]string {
	form := map[string]string{}
	if r.Method != http.MethodPost {
		return form
	}

	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		return form
	}
	r.Body = io.NopCloser(strings.NewReader(string(body)))

	values, err := url.ParseQuery(string(body))
	if err != nil {
		return form
	}
	for key, value := range values {
		if len(value) > 0 {
			form[key] = value[0]
		}
	}

	return form
}

// flattenHeaders joins every header's values with commas, the PHP
// array_map(fn => implode(',', $v)).
func flattenHeaders(header http.Header) map[string]string {
	out := make(map[string]string, len(header))
	for name, values := range header {
		out[name] = strings.Join(values, ",")
	}

	return out
}

// signingMethodFor maps the JWT algorithm names the fake signs with.
func signingMethodFor(alg string) jwt.SigningMethod {
	switch alg {
	case "RS512":
		return jwt.SigningMethodRS512
	case "RS384":
		return jwt.SigningMethodRS384
	case "ES256":
		return jwt.SigningMethodES256
	case "ES384":
		return jwt.SigningMethodES384
	case "HS256":
		return jwt.SigningMethodHS256
	default:
		return jwt.SigningMethodRS256
	}
}

// padLeft left-pads bytes with zero bytes to the given length.
func padLeft(bytes []byte, length int) []byte {
	if len(bytes) >= length {
		return bytes
	}

	out := make([]byte, length)
	copy(out[length-len(bytes):], bytes)

	return out
}

// trimLeftZero drops the leading zero bytes.
func trimLeftZero(bytes []byte) []byte {
	i := 0
	for i < len(bytes) && bytes[i] == 0 {
		i++
	}

	return bytes[i:]
}