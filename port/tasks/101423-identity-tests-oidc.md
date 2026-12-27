needs: 101422
gate: port/gates/go.sh identity
mode: yolo
commit: test(identity): port the OIDC feature and unit tests
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the `identity` package's OIDC tests: the OIDC login, the ID-token
validation, the discovery, the login state and the PKCE/exception unit tests.
Use the harness from task 101422.

## PHP to read (line counts verified with `wc -l`)

- tests/Feature/OidcLoginTest.php (273, 20 methods)
- tests/Feature/IdTokenValidationTest.php (276, 27 methods)
- tests/Feature/DiscoveryTest.php (105, 10 methods)
- tests/Feature/StateTest.php (88, 6 methods)
- tests/Unit/PkceTest.php (23, 2 methods)
- tests/Unit/OidcExceptionQwenTest.php (40, 3 methods)

About 805 lines. The OIDC client is task 101403; the SSO login service is
task 101406; the SSO handlers are task 101410.

## What to port

- OidcLoginTest (20) — OIDC start (PKCE, state, nonce), callback, code
  exchange, token request auth styles, JIT creation, link reuse, userinfo, role
  defaults, error handling, no token in URLs/audit. Go:
  api-go/identity/oidc_login_test.go.
- IdTokenValidationTest (27) — ID token signature/audience/azp/issuer/exp/nbf/
  nonce/sub checks, alg allow-list (none/HMAC refused), EC keys, JWKS kid
  refetch and caching, token endpoint errors. Go:
  api-go/identity/id_token_validation_test.go.
- DiscoveryTest (10) — OIDC discovery validation: issuer match, https
  endpoints, PKCE methods, caching. Go: api-go/identity/discovery_test.go.
- StateTest (6) — login state single-use, expiry, provider/host binding, forged
  states, encrypted verifier/nonce. Go: api-go/identity/state_test.go.
- PkceTest (2) and OidcExceptionQwenTest (3) — the unit tests. Go:
  api-go/identity/pkce_test.go, api-go/identity/oidc_exception_test.go.

## Tests

The files above. All IdP HTTP is faked in memory by the harness, so no test
needs an external service. The two-tenant isolation is covered by
IsolationTest in task 101429.

## Deviations to record

- The tests use the harness's SafeHttp fake instead of the PHP
  `identity.http_handler` binding.