needs: 101327
gate: port/gates/go.sh auth
mode: yolo
commit: feat(auth): port the admin user settings handlers
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the `auth` package's admin user settings handlers. Read
`port/LARAVEL-GO-NOTES.md` §3 and §12 first.

## Routes (from the inventory)

- GET `api/admin/users/{id}/settings` — UserSettingsController@listUserSettings,
  auth:api, UserPolicy@view.
- PATCH `api/admin/users/{id}/settings` — UserSettingsController@patchUserSettings,
  auth:api, UserPolicy@updateSettings.
- PUT `api/admin/users/{id}/settings` — UserSettingsController@putUserSettings,
  auth:api, UserPolicy@updateSettings.

## PHP to read (line counts verified with `wc -l`)

- Http/Controllers/Admin/UserSettingsController.php (51)
- Http/Requests/Admin/UserSettingsListRequest.php (11),
  UserSettingsUpdateRequest.php (35)
- Http/Resources/UserSettingResource.php (28), UserSettingCollection.php (31)
- Http/Controllers/Admin/Swagger/UserSettingsSwagger.php (132)

About 290 lines in total. The user repository (the settings helpers) is task
101302; the policies are task 101309; the UserSetting model and the
UserSettingValueCast are task 101301.

## JSON shapes

UserSettingResource: the setting's key and value (the UserSettingValueCast for
`option_` keys). Match the PHP field names.

## What to build

- `api-go/auth/handlers_admin_user_settings.go`: the three handlers as
  `func(r *web.Request) *web.Response`; the input structs with `Rules()`; the
  policy checks; the responses through the compat envelopes. Register the
  routes in `api-go/auth/routes.go`.

## Go files to create or change

- api-go/auth/handlers_admin_user_settings.go, api-go/auth/routes.go (append),
  api-go/auth/resources.go (append)
- port/packages/auth/deviations.md — append

## Tests

Go feature tests: list (the user's settings), patch (the keys change), put
(the settings are replaced). Plus the two-tenant isolation test — the settings
of tenant a's user are invisible to tenant b. The full 1:1 port of
tests/API/Admin/UserSettingsApiTest.php (167 lines, 4 methods) happens in task
101336.

## Deviations to record

- The UserSettingValueCast for `option_` keys.