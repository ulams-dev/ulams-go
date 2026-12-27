needs: 101402 101005
gate: port/gates/go.sh identity
mode: yolo
commit: feat(identity): port the OIDC client — discovery, authorization, token exchange, ID-token validation
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the `identity` package's OpenID Connect client. This is outbound-HTTP
infrastructure: it gets its own task and is never bundled with routes. Read
`port/LARAVEL-GO-NOTES.md` §8 (config, cache) first.

## PHP to read (line counts verified with `wc -l`)

- src/Services/Oidc/OidcClient.php (393)

About 393 lines. The exceptions and Pkce are task 101402; SafeHttp is task
101005 (core).

## What to build

- api-go/identity/oidc_client.go: `discover(provider, refresh)` — cached,
  validated discovery document (issuer exact, https endpoints, PKCE S256);
  `authorizationUrl(provider, redirectUri, state, nonce, codeVerifier)`;
  `exchangeCode(provider, code, redirectUri, codeVerifier)` — token request
  (secret in header or body per `token_auth`); `validateIdToken(provider,
  idToken, expectedNonce)` — algorithm allow-list (RS/PS/ES, no none/HMAC),
  JWKS key fit, iss/aud/azp/exp/iat/nbf/nonce/sub checks; `mergeUserInfo(
  provider, claims, accessToken)` — optional userinfo, subject must match.
  Constant ALGORITHMS.
- All outbound calls go through the core SafeHttp (SSRF guard). The PHP test
  seam `identity.http_handler` maps to a SafeHttp fake in the tests.

## Third-party library

`firebase/php-jwt` (^7.0) → **github.com/golang-jwt/jwt/v5** (MIT, already
listed in port/DEPENDENCIES.md via the passport package). Reuse it; do not add
a new dependency. Record the reuse in port/packages/identity/deviations.md.

## Config

Reads `ulams_identity.oidc.*` (discovery_ttl 86400, jwks_ttl 3600, leeway 60,
timeout 10, max_response_bytes 1048576) via the config helper; `allow_insecure_urls`
lifts the SSRF guard for provider URLs in dev.

## Tests

Port tests/Unit tests of the client where they exist; the feature tests
(OidcLoginTest, IdTokenValidationTest, DiscoveryTest) are ported in task
101423. This task adds a client unit test with a faked SafeHttp: discovery
caching, the algorithm allow-list refusing none/HMAC, and the iss/aud/nonce
checks.

## Deviations to record

- firebase/php-jwt → golang-jwt/jwt/v5 (MIT, reused from passport).
- The `identity.http_handler` test seam is a SafeHttp fake, not a container
  binding.