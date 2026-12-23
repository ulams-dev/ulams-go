needs: 101208
gate: port/gates/go.sh settings
mode: yolo
commit: feat(settings): port the admin config endpoints
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the admin config endpoints: the config list and the config update. Two
routes, one controller (`Admin\ConfigController`). The service comes from
task 101203; the file rewriter from 101204.

## Routes (2, behind `auth:api`)

| Method | Path | Controller@method | Permission |
|---|---|---|---|
| GET | `api/admin/config` | `Admin\ConfigController@list` | permission `settings_config_list` (`ConfigListRequest`) |
| POST | `api/admin/config` | `Admin\ConfigController@update` | permission `settings_config_update` (`ConfigUpdateRequest`) |

Use `permissions.Require(...)` on the routes.

## JSON shapes

- `GET api/admin/config` — the registered config keys with their current
  values (`getConfig`).
- `POST api/admin/config` — the updated config values (`setConfig`), and the
  `SettingPackageConfigUpdated` event is dispatched (in-process, no
  listeners).

## PHP to read (line counts verified with `wc -l`)

- `api/packages/settings/src/Http/Controllers/Admin/ConfigController.php` (27)
- `api/packages/settings/src/Http/Requests/Admin/ConfigListRequest.php` (19)
- `api/packages/settings/src/Http/Requests/Admin/ConfigUpdateRequest.php` (23)
- `api/packages/settings/src/Http/Controllers/Admin/Swagger/ConfigControllerContract.php` (139)
- `api/packages/settings/tests/API/ConfigApiTest.php` (168) — also covers
  the public config endpoint (GET `api/config`), already ported in 101206;
  port the admin config tests (list, update, the event dispatch assertion).

About 376 lines in total.

## Go files to create

- `api-go/settings/handlers_admin_config.go` — the admin config handlers:
  `List` (registered keys + values) and `Update` (setConfig + dispatch the
  event). The input struct `ConfigUpdate` carries the validation rules.
- `api-go/settings/routes.go` — add the two admin config routes behind
  `passport.Auth` and `permissions.Require`.
- `api-go/settings/handlers_admin_config_test.go` — port the ConfigApiTest
  admin tests (list, update, the `SettingPackageConfigUpdated` dispatch
  assertion via `eventtest`); plus the two-tenant isolation test: a config
  value set on tenant a is invisible to tenant b (the config table is
  per-tenant). Copy the §2.7 helpers and §2.9 pattern.

## Deviations to record

- The `SettingPackageConfigUpdated` event is dispatched in-process with no
  listeners (the PHP event has no listener anywhere in `api/`); the Go test
  asserts the dispatch via `eventtest`, not a queued job.
- The Swagger/OpenAPI annotations (operationIds in the
  `Admin\Swagger\ConfigControllerContract`) have no OpenAPI layer yet; record
  the operationIds under "Not yet ported".
- The config table is per-tenant (each tenant database has its own `config`
  row id=1); the isolation test proves it.