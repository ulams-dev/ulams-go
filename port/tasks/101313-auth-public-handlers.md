needs: 101312
gate: port/gates/go.sh auth
mode: yolo
commit: feat(auth): port the public auth handlers — meta, register, login, logout
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the `auth` package's public handlers: the capability document,
registration, login and logout. Read `port/LARAVEL-GO-NOTES.md` §3 (handlers)
and §12 (compat envelopes) first; copy `api-go/example/` and the
`api-go/settings/` handler patterns. The inventory's route table and
"Http\Resources" section name the routes and JSON shapes.

## Routes (from the inventory; same paths, verbs, middleware, permissions)

- GET `api/meta` — MetaController@show, throttle:60,1, public. The capability
  document: the app version, the platform-host flag, the demo/ai/course-builder/
  living-course feature flags (config reads).
- POST `api/auth/register` — RegisterApiController@register, guest only,
  RegistrationEnabled middleware (the setting `ulams_auth.registration` must be
  `enabled` else 403). Creates the user, fires AccountRegistered /
  AccountConfirmed / AccountMustBeEnableByAdmin, adds the user to the
  registerable groups, returns the token + user.
- POST `api/auth/login` — LoginApiController@login, guest only. Verifies the
  credentials (UserService.login), fires Login, returns the token + user.
- POST `api/auth/logout` — LogoutApiController@logout, auth:api. Fires Logout,
  revokes the current token.

## PHP to read (line counts verified with `wc -l`)

- Http/Controllers/MetaController.php (41), RegisterApiController.php (68),
  LoginApiController.php (62), LogoutApiController.php (20)
- Http/Requests/RegisterRequest.php (61), LoginRequest.php (22),
  LogoutRequest.php (26)
- Http/Resources/LoginResource.php (16), UserResource.php (71),
  UserSimpleResource.php (23)
- Http/Controllers/Swagger/MetaSwagger.php (25), RegisterSwagger.php (72),
  LoginSwagger.php (83), LogoutSwagger.php (26) — read the operations for the
  request/response shapes.

About 490 lines in total. The services are tasks 101303-101308; the policies
and config are task 101309; the middleware is task 101310; the wiring is task
101312.

## JSON shapes

- LoginResource: the token fields (the access token, its expiry) and the user.
- UserResource: the user's id, first_name, last_name, email, avatar_url, the
  interests (via contracts.Categories), the model-fields additional fields
  (via contracts.ModelFields, with visibility), the roles, the onboarding
  status, the timestamps. UserSimpleResource: the subset the listings use.
- The meta document: the version and the feature flags.

Match the PHP field names exactly (read the resources).

## What to build

- `api-go/auth/handlers_public.go` (or handlers_meta.go, handlers_register.go,
  handlers_login.go, handlers_logout.go): the four handlers as
  `func(r *web.Request) *web.Response`; the input structs (RegisterRequest,
  LoginRequest, LogoutRequest) with `Rules()` validation; the responses through
  the compat envelopes (compat.OK / compat.Error) with the PHP messages and
  status codes. Register the routes in `api-go/auth/routes.go` with the
  middleware and throttle the inventory names.

## Go files to create or change

- api-go/auth/handlers_public.go (or per-handler files), api-go/auth/routes.go
  (append), api-go/auth/resources.go (the UserResource/UserSimpleResource/
  LoginResource JSON shapes)
- port/packages/auth/deviations.md — append

## Tests

Go feature tests (package auth_test) covering the main behaviour the PHP tests
assert for these routes: register (a new user, the token, the 403 when
registration is disabled, the validation errors), login (valid credentials,
wrong password 401/422, the token), logout (the token revoked), meta (the
document). Plus the two-tenant isolation test — a user registered in tenant a
is invisible to tenant b, and tenant b's token does not work on tenant a. The
full 1:1 port of tests/API/AuthApiTest.php (768 lines, 26 methods) happens in
task 101337; this task covers these routes' main behaviour.

## Deviations to record

- The meta document's feature flags and their config sources.
- The UserResource's interests/model-fields via contracts (the categories and
  model-fields packages are not ported; the tests fake them).