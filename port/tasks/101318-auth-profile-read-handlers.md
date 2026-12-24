needs: 101317
gate: port/gates/go.sh auth
mode: yolo
commit: feat(auth): port the profile read and update handlers
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the `auth` package's profile self-management handlers (read and update).
Read `port/LARAVEL-GO-NOTES.md` §3 and §12 first.

## Routes (from the inventory)

- GET `api/profile/me` — ProfileAPIController@me, auth:api, UserPolicy@view
  (self). Returns the signed-in user's profile.
- PUT `api/profile/me` — ProfileAPIController@update, auth:api, UserPolicy@
  update (self). Updates the profile.
- PUT `api/profile/me-auth` — ProfileAPIController@updateAuthData, auth:api,
  UserPolicy@update (self). Updates the auth data (e-mail, password-related).
- PUT `api/profile/password` — ProfileAPIController@updatePassword, auth:api,
  UserPolicy@update (self). Changes the password (MatchOldPassword rule).

## PHP to read (line counts verified with `wc -l`)

- Http/Controllers/ProfileAPIController.php (163) — read only the method
  ranges of me, update, updateAuthData and updatePassword.
- Http/Requests/MyProfileRequest.php (26), ProfileUpdateRequest.php (35),
  ProfileUpdateAuthDataRequest.php (28), ProfileUpdatePasswordRequest.php (33)
- Http/Controllers/Swagger/ProfileSwagger.php (459) — read only the four
  operations for the request/response shapes.
- Http/Resources/UserResource.php (71), UserFullResource.php (54)

About 750 lines in total. The user service is task 101303; the policies are
task 101309; the wiring is task 101312.

## JSON shapes

UserResource / UserFullResource: the user's id, first_name, last_name, email,
avatar_url, the interests, the model-fields additional fields, the roles, the
onboarding status, the settings, the timestamps. Match the PHP field names.

## What to build

- `api-go/auth/handlers_profile.go`: the four handlers as
  `func(r *web.Request) *web.Response`; the input structs (MyProfileRequest,
  ProfileUpdateRequest, ProfileUpdateAuthDataRequest,
  ProfileUpdatePasswordRequest) with `Rules()` (the MatchOldPassword rule for
  the password); the policy checks (UserPolicy self); the responses through
  the compat envelopes. Register the routes in `api-go/auth/routes.go`.

## Go files to create or change

- api-go/auth/handlers_profile.go, api-go/auth/routes.go (append),
  api-go/auth/resources.go (append the profile shapes)
- port/packages/auth/deviations.md — append

## Tests

Go feature tests: me (the signed-in user's profile), update (the fields
change), updateAuthData (the e-mail change fires AccountConfirmed when
auto-verified), updatePassword (the old password must match, the new password
is set). Plus the two-tenant isolation test — tenant a's profile is invisible
to tenant b, and tenant b's token does not read tenant a's user. The full 1:1
port of tests/API/ProfileApiTest.php (499 lines, 26 methods) happens in task
101337.

## Deviations to record

- The model-fields additional fields via contracts.ModelFields (the
  model-fields package is not ported; the tests fake it).