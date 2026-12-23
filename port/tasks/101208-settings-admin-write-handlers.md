needs: 101207
gate: port/gates/go.sh settings
mode: yolo
commit: feat(settings): port the admin settings write endpoints and the theme/language validation hooks
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the admin settings write endpoints: store, update and destroy. Three
routes, one controller (`Admin\SettingsController`). Also port the theme and
language validation hooks (`ThemePresets`, `ThemeSettings`,
`DefaultLanguage`) that the create/update requests use, and the theme preset
manifest. The service comes from task 101202.

## Routes (3, behind `auth:api`)

| Method | Path | Controller@method | Permission / policy |
|---|---|---|---|
| POST | `api/admin/settings` | `Admin\SettingsController@store` | policy `create` (`SettingsCreateRequest`) |
| PUT/PATCH | `api/admin/settings/{setting}` | `Admin\SettingsController@update` | policy `update` (`SettingsUpdateRequest`) |
| DELETE | `api/admin/settings/{setting}` | `Admin\SettingsController@destroy` | policy `delete` (`SettingsDeleteRequest`) |

The policy `create` allows `settings_create`; `update` allows
`settings_update`; `delete` allows `settings_delete`. Use
`permissions.Require(...)` on the routes.

## JSON shapes

- `POST api/admin/settings` — `SettingResource` of the created setting
  (201, `compat.OK(...).WithStatus(compat.StatusCreated)`).
- `PUT/PATCH api/admin/settings/{setting}` — `SettingResource` of the
  updated setting.
- `DELETE api/admin/settings/{setting}` — the delete envelope (no data key).

The create/update input validates key, group, value, type, public,
enumerable, sort. The `type` must be one of the nine SettingTypes. The
`ThemeSettings` hook validates the `theme` group (preset name in the manifest,
accent hex, logoAlt max 120, logo refused on the generic endpoints). The
`DefaultLanguage` hook validates `global.language` (en, pl, zh).

## Theme preset manifest

`resources/themes.json` is a generated theme preset manifest (from
`front/ui/src/theme/presets.ts` via `yarn workspace @ulams/ui theme-manifest`;
CI fails when stale). `ThemePresets` reads it: `all()`, `names()`, `has()`,
`background()`, `isAccent()`, const `ACCENT_PATTERN`. In Go, copy
`api/packages/settings/resources/themes.json` to `api-go/settings/themes.json`
and embed it with `//go:embed`. `ThemePresetsTest` compares the manifest
against the front/ui catalogue (cross-repo); port the structural checks
(preset tokens, lookups) and record the cross-repo CI check as a deviation.
`ThemePresets` is also used by course-builder and policy-lifecycle (not yet
ported); they will need a contracts interface later — record as "not yet
ported".

## PHP to read (line counts verified with `wc -l`)

- `api/packages/settings/src/Http/Requests/Admin/SettingsCreateRequest.php` (49)
- `api/packages/settings/src/Http/Requests/Admin/SettingsUpdateRequest.php` (51)
- `api/packages/settings/src/Http/Requests/Admin/SettingsDeleteRequest.php` (22)
- `api/packages/settings/src/Support/DefaultLanguage.php` (35)
- `api/packages/settings/src/Support/ThemeSettings.php` (44)
- `api/packages/settings/src/Support/ThemePresets.php` (60)
- `api/packages/settings/tests/Unit/ThemePresetsTest.php` (47)
- `api/packages/settings/tests/API/ThemeSettingsTest.php` (103)
- `api/packages/settings/tests/API/DefaultLanguageTest.php` (86)
- `api/packages/settings/tests/API/SettingsAdminTest.php` (466) — port the
  write tests only (lines ~143–466: store, update, destroy, number/boolean/
  array type validation). The read tests were ported in 101207.

About 821 lines in total. This is the largest task; keep the Go under about
600 lines by folding the validation hooks into the input structs' `Rules()`
where the framework allows, rather than separate files.

## Go files to create

- `api-go/settings/handlers_admin.go` — add the write handlers: `Store`,
  `Update`, `Destroy`. The input structs `SettingsCreate`, `SettingsUpdate`,
  `SettingsDelete` carry the validation rules (key, group, value, type,
  public, enumerable, sort; the theme and language hooks).
- `api-go/settings/theme.go` — `ThemePresets` (reads the embedded manifest),
  `ThemeSettings` and `DefaultLanguage` validation hooks (or fold into the
  input structs' `Rules()` per the decision above).
- `api-go/settings/themes.json` — the embedded theme preset manifest (copied
  from `api/packages/settings/resources/themes.json`).
- `api-go/settings/routes.go` — add the three admin write routes behind
  `passport.Auth` and `permissions.Require`.
- `api-go/settings/handlers_admin_test.go` — port the SettingsAdminTest write
  tests, ThemeSettingsTest, DefaultLanguageTest and ThemePresetsTest
  (structural checks); plus the two-tenant isolation test for the write
  endpoints: a setting created on tenant a is invisible to tenant b (update
  and delete of a's setting answer 404 on b). Copy the §2.7 helpers and §2.9
  pattern.

## Deviations to record

- The `ThemeSettings` and `DefaultLanguage` validation hooks are folded into
  the input structs' `Rules()` (or kept as separate helpers) — record the
  decision.
- The theme preset manifest is embedded (`//go:embed`); the cross-repo CI
  check (comparing against front/ui) is not ported.
- `ThemePresets` is used by course-builder and policy-lifecycle (not yet
  ported); they will need a contracts interface — "not yet ported".
- The Swagger/OpenAPI annotations have no OpenAPI layer yet; record the
  operationIds under "Not yet ported".