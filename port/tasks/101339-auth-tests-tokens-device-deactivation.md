needs: 101338
gate: port/gates/go.sh auth
mode: yolo
commit: test(auth): port the scoped token, device login, usage and deactivation tests
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the `auth` package's scoped token, device login, token usage and
deactivation tests 1:1. Read `port/LARAVEL-GO-NOTES.md` §10 first.

## PHP to read (line counts verified with `wc -l`)

- tests/API/ScopedTokensApiTest.php (347, 24 methods) — scoped token
  issue/list/revoke/update, scope enforcement, resource limits, presets.
- tests/API/DeviceLoginApiTest.php (291, 18 methods) — the RFC 8628 device
  code flow: code, poll, approve, deny, expiry.
- tests/API/TokenUsageApiTest.php (131, 6 methods) — the usage counters and
  the summary endpoint.
- tests/API/DeactivationRevokesTokensTest.php (89, 4 methods) —
  deactivating/deleting a user revokes tokens (RevokeUserTokens).

About 860 lines in total. The handlers are tasks 101321-101322, 101328 and
101333-101334; the services are tasks 101305-101306; the test base is task
101335.

## What to build

- `api-go/auth/tests_scoped_tokens_test.go`: the 1:1 port of
  ScopedTokensApiTest — all 24 methods, including the scope enforcement
  through the middleware, the resource limits and the token presets.
- `api-go/auth/tests_device_login_test.go`: the 1:1 port of
  DeviceLoginApiTest — all 18 methods with the clock helper for the expiry
  cases.
- `api-go/auth/tests_token_usage_test.go`: the 1:1 port of TokenUsageApiTest
  — all 6 methods.
- `api-go/auth/tests_deactivation_test.go`: the 1:1 port of
  DeactivationRevokesTokensTest — all 4 methods (the RevokeUserTokens
  listener on deactivate and delete).

## Tests

Every test method of the four files ported with the same assertions. Record
divergences in `port/packages/auth/deviations.md`. Keep the two-tenant
isolation coverage for the tokens and device authorizations.

## Deviations to record

- Any divergent assertion, especially around the Passport token internals
  and the RFC 8628 timing.