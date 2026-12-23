needs: 101201 101202 101203 101204 101205 101206 101207 101208 101209 101210
gate: port/gates/go.sh && port/gates/file.sh port/packages/settings/review.md REVIEW-COMPLETE
mode: yolo
commit: docs(settings): review the settings port against the inventory
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Review the `settings` port: compare `api-go/settings/` with
`port/packages/settings/inventory.md` route by route, list what is missing,
and write `port/packages/settings/review.md`.

## What to check

- Every route the inventory names exists with the same path, verb, middleware
  and permission: GET `api/settings` (public), GET `api/settings/{group}/{key}`
  (public), GET `api/config` (public), GET `api/admin/settings/groups`
  (auth:api, policy list), GET `api/admin/settings` (auth:api, policy list),
  POST `api/admin/settings` (auth:api, policy create), GET
  `api/admin/settings/{setting}` (auth:api, policy view), PUT/PATCH
  `api/admin/settings/{setting}` (auth:api, policy update), DELETE
  `api/admin/settings/{setting}` (auth:api, policy delete), POST
  `api/admin/theme/logo` (auth:api, throttle:20,1,theme-logo, policy update),
  DELETE `api/admin/theme/logo` (auth:api, policy update), GET
  `api/admin/config` (auth:api, permission settings_config_list), POST
  `api/admin/config` (auth:api, permission settings_config_update).
- The tables: `settings` carries every PHP column (id, key, group, value,
  public, enumerable, sort, type with all nine enum values, created_at,
  updated_at); `config` matches its PHP migration (id smallInteger default 1
  primary, value json).
- The JSON shapes: the SettingResource fields (id, key, group, value, public,
  enumerable, sort, type, data), the SettingsCollection nested map
  (`data[group][key]`), the public config list, the admin config list, the
  compat envelopes and their messages.
- The `data` accessor: the typed value by type (config, json, array, image,
  file, boolean, number, default) computed by the model's `Data(ctx)` method.
- The services: SettingsService (publicList, find, searchAndPaginate, groups,
  put), SettingsRepository (findOrCreate, searchable fields),
  AdministrableConfigService (registerConfig, storeConfig,
  loadConfigFromCache, loadConfigFromDatabase, setConfig, getConfig,
  getPublicConfig).
- The config file rewriter: ConfigRepositoryExtension, ConfigRewriter,
  FileRewriter; the `use_database` branch; the vendored
  daftspunk/laravel-config-writer logic ported in-house.
- The SVG sanitiser: the allow-list, the complexity limits, the UnsafeSvg
  error.
- The theme support: ThemePresets (embedded manifest), ThemeSettings,
  DefaultLanguage validation hooks.
- The contracts: the `contracts.Settings` provider (Has, Put) registered by
  the settings package; the tenancy demo seeder consumes it.
- The permissions: all nine declared with `permissions.Define`; the
  PermissionTableSeeder grants (admin all except settings_list_readonly,
  tutor settings_list_readonly).
- The seeders: DatabaseSeeder (8 sample settings), PermissionTableSeeder.
- The event: `SettingPackageConfigUpdated` dispatched in-process with no
  listeners (the classification recorded in deviations.md).
- The tests: every PHPUnit test method of the 14 test files (82 methods) has
  a Go counterpart or a recorded deviation; the two-tenant isolation tests
  cover the settings and config endpoints.
- `port/packages/settings/deviations.md` exists and records every deliberate
  difference in the format the skill describes (PHP / Go / Why), including
  the durable/in-process classification of the event, the facade-to-service
  translation, the accessor-to-method translation, the enum-widening fold,
  the cross-repo theme manifest check, and the throttle limiter.

## What to write

`port/packages/settings/review.md` (at least 20 lines): the route-by-route
comparison, the list of what is missing or divergent, and the confirmation
that deviations.md is complete. End the file with the line
`REVIEW-COMPLETE`.

Fix what the review finds inside `api-go/settings/` (the gate builds, vets
and tests the package); record any remaining deliberate difference in
deviations.md. Do not change the PHP code.