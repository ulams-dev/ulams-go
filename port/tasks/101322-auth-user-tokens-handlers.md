needs: 101321
gate: port/gates/go.sh auth
mode: yolo
commit: feat(auth): port the user scoped-token handlers (list, create, current)
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the `auth` package's user scoped-token handlers (ADR 0074). Read
`port/LARAVEL-GO-NOTES.md` §3 and §12 first.

## Routes (from the inventory)

- GET `api/auth/tokens` — TokenController@index, auth:api, throttle:60,1,
  ApiTokenPolicy@viewAny. Lists the user's scoped tokens.
- POST `api/auth/tokens` — TokenController@store, auth:api, throttle:60,1,
  ApiTokenPolicy@create. Issues a scoped token.
- GET `api/auth/tokens/current` — TokenController@current, auth:api,
  throttle:60,1, any signed-in user. Describes the current token.

## PHP to read (line counts verified with `wc -l`)

- Http/Controllers/TokenController.php (103) — read only the index, store and
  current method ranges.
- Http/Requests/Tokens/ListTokensRequest.php (20), CreateTokenRequest.php (39),
  CurrentTokenRequest.php (19)
- Http/Resources/ApiTokenResource.php (39), ApiTokenCreatedResource.php (20)
- Http/Controllers/Swagger/TokenSwagger.php (96), TokenSchemas.php (62)

About 400 lines in total. The token services are tasks 101305 and 101306; the
policies are task 101309.

## JSON shapes

ApiTokenResource: the token's id, name, scopes, kind, agent_name,
created_via, the rate limit, last_used_at, the expiry, revoked.
ApiTokenCreatedResource: the secret (shown once) + the token. Match the PHP
field names.

## What to build

- `api-go/auth/handlers_user_tokens.go`: the three handlers as
  `func(r *web.Request) *web.Response`; the input structs with `Rules()`; the
  policy checks; the responses through the compat envelopes (the created token
  answers the 201 the PHP sendResponseForResource uses). Register the routes
  in `api-go/auth/routes.go`.

## Go files to create or change

- api-go/auth/handlers_user_tokens.go, api-go/auth/routes.go (append),
  api-go/auth/resources.go (append)
- port/packages/auth/deviations.md — append

## Tests

Go feature tests: list (the user's tokens), create (a scoped token, the secret
shown once, the scope validation, the escalation rejection), current (the
current token's description). Plus the two-tenant isolation test — the tokens
of tenant a are invisible to tenant b. The full 1:1 port of
tests/API/ScopedTokensApiTest.php (347 lines, 24 methods) happens in task
101339.

## Deviations to record

- The `ulams_pat_` secret prefix and the one-time secret display.