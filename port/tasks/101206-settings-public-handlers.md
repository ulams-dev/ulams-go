needs: 101205
gate: port/gates/go.sh settings
mode: yolo
commit: feat(settings): port the public settings and config endpoints
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the public endpoints: the settings list, the settings show and the
public config list. Three routes, two controllers. The services come from
tasks 101202 and 101203.

## Routes (3, all public — no auth middleware)

| Method | Path | Controller@method | Permission |
|---|---|---|---|
| GET | `api/settings` | `SettingsController@index` | none (public) |
| GET | `api/settings/{group}/{key}` | `SettingsController@show` | none (public; `find(..., public: true)`) |
| GET | `api/config` | `ConfigController@list` | none (public; public config keys only) |

`SettingsAnonymousTest` confirms anonymous access (no token).

## JSON shapes

- `GET api/settings` — `SettingsCollection`: a nested map
  `data[group][key] = setting.data` (the computed `data` accessor, not the
  raw value). Only public+enumerable settings, ordered by sort.
- `GET api/settings/{group}/{key}` — `SettingResource`: id, key, group,
  value, public, enumerable, sort, type, data.
- `GET api/config` — the public config keys with their values
  (`getPublicConfig`: public, non-readonly keys).

The envelopes are the compat envelopes (`compat.OK`). The settings list uses
the nested-map shape, not the pagination envelope.

## PHP to read (line counts verified with `wc -l`)

- `api/packages/settings/src/Http/Controllers/SettingsController.php` (33)
- `api/packages/settings/src/Http/Controllers/ConfigController.php` (17)
- `api/packages/settings/src/Http/Resources/SettingResource.php` (29)
- `api/packages/settings/src/Http/Resources/SettingsCollection.php` (25)
- `api/packages/settings/src/Http/Controllers/Swagger/SettingsControllerContract.php` (85)
- `api/packages/settings/src/Http/Controllers/Swagger/ConfigControllerContract.php` (42)
- `api/packages/settings/src/routes.php` (28) — the public part only
- `api/packages/settings/tests/API/SettingsAnonymousTest.php` (94)

About 353 lines in total.

## Go files to create

- `api-go/settings/handlers.go` — the public handlers: `Index` (settings
  list, nested map), `Show` (one setting, 404 when missing or not public),
  `ConfigList` (public config keys). The `data` field comes from the Setting
  model's `Data(ctx)` method (task 101201).
- `api-go/settings/routes.go` — register the three public routes (no
  `passport.Auth`, no `permissions.Require`). Follow the `api-go/example`
  routes pattern; the tenant is already resolved by the global Identify
  middleware.
- `api-go/settings/handlers_test.go` — port SettingsAnonymousTest (public
  list and show, anonymous); plus the two-tenant isolation test: a setting
  stored on tenant a is invisible to tenant b (the list is empty on b, the
  show answers 404 on b). Copy the §2.7 test helpers and the §2.9 isolation
  pattern.

## Deviations to record

- The `SettingsCollection` nested-map shape (`data[group][key]`) is not the
  pagination envelope; the Go handler builds the map directly.
- The Swagger/OpenAPI annotations (operationIds in the two
  `Swagger\*ControllerContract` files) have no OpenAPI layer yet; record the
  operationIds under "Not yet ported" for a future OpenAPI task.
- The `data` field is computed by the model's `Data(ctx)` method, not a
  column or an accessor.