needs: 101206
gate: port/gates/go.sh settings
mode: yolo
commit: feat(settings): port the admin settings read endpoints
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the admin settings read endpoints: the settings index (search +
pagination), the settings show and the groups list. Three routes, one
controller (`Admin\SettingsController`). The service comes from task 101202.

## Routes (3, behind `auth:api`)

| Method | Path | Controller@method | Permission / policy |
|---|---|---|---|
| GET | `api/admin/settings/groups` | `Admin\SettingsController@groups` | policy `list` (`SettingsListRequest`) |
| GET | `api/admin/settings` | `Admin\SettingsController@index` | policy `list` (`SettingsListRequest`) |
| GET | `api/admin/settings/{setting}` | `Admin\SettingsController@show` | policy `view` (`SettingsReadRequest`) |

The `groups` route is registered before the resource, so
`GET api/admin/settings/groups` matches the groups action, not the resource
show. In Go, register the groups route before the resource (or use a distinct
path segment) so the order matches.

The policy `list` allows `settings_list` OR `settings_list_readonly`; the
policy `view` allows `settings_read`. Use `permissions.Require(...)` on the
routes; for the `list` policy accept both permission names (check whether
`permissions.Require` takes multiple names, or record a deviation).

## JSON shapes

- `GET api/admin/settings` — the pagination envelope
  (`compat.Paginated`): settings under `data`, paginator state under `meta`.
  Search filters by group/key; `per_page <= 0` answers the full list.
- `GET api/admin/settings/{setting}` — `SettingResource`: id, key, group,
  value, public, enumerable, sort, type, data.
- `GET api/admin/settings/groups` — the distinct group names.

## PHP to read (line counts verified with `wc -l`)

- `api/packages/settings/src/Http/Controllers/Admin/SettingsController.php` (94)
- `api/packages/settings/src/Http/Requests/Admin/SettingsListRequest.php` (21)
- `api/packages/settings/src/Http/Requests/Admin/SettingsReadRequest.php` (21)
- `api/packages/settings/src/Http/Controllers/Admin/Swagger/SettingsControllerContract.php` (198)
- `api/packages/settings/tests/API/SettingsAnonymousAdminTest.php` (126)
- `api/packages/settings/tests/API/SettingsTutorTest.php` (36)
- `api/packages/settings/tests/API/SettingsAdminTest.php` (466) — port the
  read tests only (lines ~30–142: index, search, pagination, show, groups).
  The write tests (lines ~143–466) belong to task 101208.

About 573 lines in total.

## Go files to create

- `api-go/settings/handlers_admin.go` — the admin read handlers: `Index`
  (search + pagination), `Show` (one setting, 404 when missing), `Groups`
  (distinct groups). The input structs `SettingsList` and `SettingsRead`
  carry the validation rules (search, per_page).
- `api-go/settings/routes.go` — add the three admin read routes behind
  `passport.Auth` and `permissions.Require`. Register the groups route before
  the resource.
- `api-go/settings/handlers_admin_test.go` — port SettingsAnonymousAdminTest
  (anonymous gets 401 on the admin endpoints), SettingsTutorTest (tutor can
  list), and the SettingsAdminTest read tests; plus the two-tenant isolation
  test: a setting on tenant a is invisible to tenant b (the index is empty on
  b, the show answers 404 on b). Copy the §2.7 helpers and §2.9 pattern.

## Deviations to record

- The policy `list` allows two permissions (settings_list OR
  settings_list_readonly); how the Go `permissions.Require` middleware
  expresses the OR (or whether a deviation is needed).
- The route order (groups before the resource) and how the Go router
  preserves it.
- The Swagger/OpenAPI annotations (operationIds in the
  `Admin\Swagger\SettingsControllerContract`) have no OpenAPI layer yet;
  record the operationIds under "Not yet ported".