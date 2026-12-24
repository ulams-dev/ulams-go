needs: 101316
gate: port/gates/go.sh auth
mode: yolo
commit: feat(auth): port the refresh and registerable-groups handlers
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the `auth` package's token-refresh and registerable-groups handlers.
Read `port/LARAVEL-GO-NOTES.md` §3 and §12 first.

## Routes (from the inventory)

- GET `api/auth/refresh` — AuthApiController@refresh, auth:api. Mints a new
  token for the signed-in user (AuthService.refreshToken; remember-me inferred
  from the current token's lifetime).
- GET `api/auth/registerable-groups` — AuthApiController@registerableGroups,
  no auth middleware. Lists the groups with `registerable = true`
  (UserGroupService.getRegisterableGroups).

## PHP to read (line counts verified with `wc -l`)

- Http/Controllers/AuthApiController.php (205) — read only the method ranges
  of refresh and registerableGroups.
- Http/Requests/RefreshTokenRequest.php (16)
- Http/Resources/UserGroupResource.php (35) — the group JSON shape.

About 260 lines in total. The auth and group services are tasks 101303 and
101304; the wiring is task 101312.

## What to build

- `api-go/auth/handlers_refresh.go`: the two handlers as
  `func(r *web.Request) *web.Response`; the RefreshTokenRequest input struct
  with `Rules()`; the responses through the compat envelopes. Register the
  routes in `api-go/auth/routes.go` (registerable-groups carries no auth
  middleware).

## Go files to create or change

- api-go/auth/handlers_refresh.go, api-go/auth/routes.go (append)
- port/packages/auth/deviations.md — append

## Tests

Go feature tests: refresh (a signed-in user gets a new token, the old token's
lifetime is inferred), registerable-groups (the public list of registerable
groups, empty when none). Plus the two-tenant isolation test — the tokens and
the registerable groups of tenant a are invisible to tenant b. The full 1:1
port of the refresh part of tests/API/AuthApiTest.php happens in task 101337.

## Deviations to record

- The remember-me inference from the current token's lifetime.