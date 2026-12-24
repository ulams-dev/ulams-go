needs: 101323
gate: port/gates/go.sh auth
mode: yolo
commit: feat(auth): port the admin token handlers (list, revoke, update)
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the `auth` package's admin scoped-token handlers. Read
`port/LARAVEL-GO-NOTES.md` §3 and §12 first.

## Routes (from the inventory)

- GET `api/admin/tokens` — TokenAdminController@index, auth:api, throttle:60,1,
  ApiTokenPolicy@manage (`token_manage`). Lists every user's tokens.
- DELETE `api/admin/tokens/{id}` — TokenAdminController@destroy, auth:api,
  throttle:60,1, ApiTokenPolicy@delete.
- PATCH `api/admin/tokens/{id}` — TokenAdminController@update, auth:api,
  throttle:60,1, ApiTokenPolicy@update.

## PHP to read (line counts verified with `wc -l`)

- Http/Controllers/Admin/TokenAdminController.php (83) — read only the index,
  destroy and update method ranges.
- Http/Requests/Tokens/AdminListTokensRequest.php (27)
- Http/Controllers/Admin/Swagger/TokenAdminSwagger.php (76)

About 220 lines in total. The token services are tasks 101305 and 101306; the
policies are task 101309.

## What to build

- `api-go/auth/handlers_admin_tokens.go`: the three handlers as
  `func(r *web.Request) *web.Response`; the input structs with `Rules()`; the
  policy checks (`token_manage`); the responses through the compat envelopes.
  Register the routes in `api-go/auth/routes.go`.

## Go files to create or change

- api-go/auth/handlers_admin_tokens.go, api-go/auth/routes.go (append)
- port/packages/auth/deviations.md — append

## Tests

Go feature tests: list (an admin lists every user's tokens, a non-admin is
denied), revoke, update. Plus the two-tenant isolation test — the tokens of
tenant a are invisible to tenant b. The full 1:1 port of
tests/API/ScopedTokensApiTest.php happens in task 101339.

## Deviations to record

- The admin listing spans every user (the PHP paginateAll).