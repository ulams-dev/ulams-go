needs: 101318
gate: port/gates/go.sh auth
mode: yolo
commit: feat(auth): port the profile interests and settings handlers
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the `auth` package's profile interests and settings handlers. Read
`port/LARAVEL-GO-NOTES.md` §3 and §12 first.

## Routes (from the inventory)

- PUT `api/profile/interests` — ProfileAPIController@interests, auth:api,
  UserPolicy@updateInterests (self). Replaces the user's interests.
- GET `api/profile/settings` — ProfileAPIController@settings, auth:api.
  Returns the user's settings.
- PUT `api/profile/settings` — ProfileAPIController@settingsUpdate, auth:api,
  UserPolicy@updateSettings (self). Replaces the user's settings.

## PHP to read (line counts verified with `wc -l`)

- Http/Controllers/ProfileAPIController.php (163) — read only the method
  ranges of interests, settings and settingsUpdate.
- Http/Requests/UpdateInterests.php (29), UserSettingsUpdateRequest.php (35)
- Http/Resources/UserInterestResource.php (25), UserSettingResource.php (28),
  UserSettingCollection.php (31)

About 310 lines in total. The user service and repository are tasks 101303 and
101302; the policies are task 101309.

## JSON shapes

UserInterestResource: the interest's id and name (via contracts.Categories).
UserSettingResource: the setting's key and value (the UserSettingValueCast for
`option_` keys). Match the PHP field names.

## What to build

- `api-go/auth/handlers_profile_interests.go`: the three handlers as
  `func(r *web.Request) *web.Response`; the input structs (UpdateInterests,
  UserSettingsUpdateRequest) with `Rules()`; the policy checks; the responses
  through the compat envelopes. Register the routes in
  `api-go/auth/routes.go`.

## Go files to create or change

- api-go/auth/handlers_profile_interests.go, api-go/auth/routes.go (append),
  api-go/auth/resources.go (append)
- port/packages/auth/deviations.md — append

## Tests

Go feature tests: interests (the interests are replaced, validated against
contracts.Categories), settings (the settings are read and replaced, the
UserSettingValueCast for `option_` keys). Plus the two-tenant isolation test —
tenant a's interests and settings are invisible to tenant b. The full 1:1 port
of tests/API/ProfileApiTest.php happens in task 101337.

## Deviations to record

- The interests via contracts.Categories (the categories package is not
  ported; the tests fake it).