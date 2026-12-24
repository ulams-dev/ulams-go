needs: 101322
gate: port/gates/go.sh auth
mode: yolo
commit: feat(auth): port the user token manage handlers (revoke, update, usage)
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the `auth` package's user scoped-token management handlers. Read
`port/LARAVEL-GO-NOTES.md` §3 and §12 first.

## Routes (from the inventory)

- DELETE `api/auth/tokens/{id}` — TokenController@destroy, auth:api,
  throttle:60,1, ApiTokenPolicy@delete (owner or `token_manage`).
- PATCH `api/auth/tokens/{id}` — TokenController@update, auth:api,
  throttle:60,1, ApiTokenPolicy@update.
- GET `api/auth/tokens/{id}/usage` — TokenController@usage, auth:api,
  throttle:60,1, ApiTokenPolicy@viewUsage.

## PHP to read (line counts verified with `wc -l`)

- Http/Controllers/TokenController.php (103) — read only the destroy, update
  and usage method ranges.
- Http/Requests/Tokens/RevokeTokenRequest.php (11), UpdateTokenRequest.php
  (18), TokenUsageRequest.php (17), TokenInRouteRequest.php (34)

About 220 lines in total. The token services and TokenUsage are tasks 101305
and 101306; the policies are task 101309.

## What to build

- `api-go/auth/handlers_user_token_manage.go`: the three handlers as
  `func(r *web.Request) *web.Response`; the input structs with `Rules()`; the
  policy checks (the owner-or-token_manage rule); the responses through the
  compat envelopes. Register the routes in `api-go/auth/routes.go`.

## Go files to create or change

- api-go/auth/handlers_user_token_manage.go, api-go/auth/routes.go (append)
- port/packages/auth/deviations.md — append

## Tests

Go feature tests: revoke (the owner revokes, a non-owner without token_manage
is denied), update (the name/rate-limit/scopes change), usage (the daily
counters and the summary). Plus the two-tenant isolation test — the tokens and
their usage of tenant a are invisible to tenant b. The full 1:1 port of
tests/API/ScopedTokensApiTest.php and tests/API/TokenUsageApiTest.php (131
lines, 6 methods) happens in task 101339.

## Deviations to record

- The usage summary window (max 90 days) and the rate-limit window.