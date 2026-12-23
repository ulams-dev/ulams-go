needs: 101202
gate: port/gates/go.sh settings
mode: yolo
commit: feat(settings): port the administrable config service, event and provider wiring
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the administrable-config service: `AdministrableConfigService` (the
singleton other packages register config keys through), the
`SettingPackageConfigUpdated` event, the `ulams_settings` config and the
service-provider wiring. The config **file rewriter** is a separate, later
task (101204); this task builds the service with its database and cache
paths and leaves the file-rewrite path for 101204.

## Routes covered (built by later tasks; this task builds the service only)

- GET `api/config` (public) — `getPublicConfig`
- GET `api/admin/config` (auth:api) — `getConfig`
- POST `api/admin/config` (auth:api) — `setConfig` + dispatch the event

## Tables

`config` (from task 101201): id (smallInteger, default 1, primary key),
value (json). Only row id=1 is used.

## Config keys

`ulams_settings.use_database` (env `CONFIG_USE_DATABASE`, default false) —
whether administrable config persists to the `config` table or to config
files. Publishable as `config/ulams_settings.php`.

## Cache key

`ulams_config_cache` (`AdministrableConfigService::CACHE_KEY`,
`cache.Put` forever).

## PHP to read (line counts verified with `wc -l`)

- `api/packages/settings/src/Services/Contracts/AdministrableConfigServiceContract.php` (20)
- `api/packages/settings/src/Services/AdministrableConfigService.php` (209)
- `api/packages/settings/src/Facades/AdministrableConfig.php` (25)
- `api/packages/settings/src/Events/SettingPackageConfigUpdated.php` (27)
- `api/packages/settings/src/config.php` (5)
- `api/packages/settings/src/UlamsSettingsServiceProvider.php` (75)
- `api/packages/settings/tests/Feature/ConfigServiceTest.php` (253) — port
  the tests that do not need the file rewriter: test_register_and_update_config
  (lines 27–68), test_store_to_database (147–167), test_load_from_database
  (168–187), test_load_from_cache (188–207),
  test_load_from_database_fails_if_not_enabled_or_forced (208–227),
  test_get_single_config_key (228–239). The file-writing tests
  (test_store_to_files 69–146, the two rewriter-exception tests 240–253)
  belong to task 101204.

About 361 lines in total.

## Service methods (AdministrableConfigService, singleton)

- `registerConfig(key, rules, public, readonly)` — registers one
  administrable config key.
- `storeConfig()` — caches the writable config (`ulams_config_cache`) and
  saves to the database (`use_database` true) or rewrites config files
  (the file path is 101204).
- `loadConfigFromCache(forced)` — restores config from cache (only when
  use_database or forced).
- `loadConfigFromDatabase(forced)` — loads `config` row id=1, sets
  non-readonly keys.
- `setConfig(values)` — validates against the registered rules (dots replaced
  by `__` for the validator), throws ValidationException, sets config,
  re-caches.
- `getConfig(key)` — registered keys merged with current values (undotted) or
  one key.
- `getPublicConfig()` — public, non-readonly keys with values.

Note: the contract declares `loadConfigFromCache()`/`loadConfigFromDatabase()`
without the implementation's `$forced` parameter; the provider calls them
without `forced`. Whether any caller uses `forced: true` was not searched
outside the package — record the unknown in deviations.md.

## The event

`SettingPackageConfigUpdated` carries `Authenticatable $user` and
`array $config`. Dispatched synchronously in `Admin\ConfigController@update`
(task 101209). No listener exists anywhere in `api/`. Classify as
**in-process** (synchronous dispatch, no listeners, nothing to survive a
restart). In Go: `event.Dispatch(r, events.SettingPackageConfigUpdated{...})`
with a `laravel.Listen` or `laravel.ListenAtDispatch` listener if a consumer
appears; for now dispatch with no listener. Record the classification.

## The facade

`AdministrableConfig` is a facade for the service contract, used by ~15 other
packages at boot (`registerConfig`). None of those packages is ported yet.
Build the service internally; when consumers are ported, add a contracts
interface (e.g. `contracts.AdministrableConfig`) so they can call it across
the import boundary. Record this as "not yet ported" in deviations.md.

## Provider wiring

`UlamsSettingsServiceProvider` loads routes, migrations, translations
(`settings` namespace), merges `config.php` as `ulams_settings`, binds the
three singletons, extends the `config` repository with
`ConfigRepositoryExtension` (101204), and at boot calls
`AdministrableConfig::loadConfigFromCache()` falling back to
`loadConfigFromDatabase()`. In Go, the `Package.Register` does the
equivalent: register the service, load config from cache/database at boot.

## Go files to create

- `api-go/settings/config_service.go` — the AdministrableConfigService
  (register, store, load-from-cache, load-from-database, set, get,
  get-public), singleton per the framework's service model.
- `api-go/settings/events.go` — the `SettingPackageConfigUpdated` event
  struct.
- `api-go/settings/config.go` — the `ulams_settings.use_database` config key
  and the `ulams_config_cache` cache key.
- `api-go/settings/package.go` — register the service and the boot-time
  config load in `Register`.
- `api-go/settings/config_service_test.go` — port the six ConfigServiceTest
  methods listed above; plus a test that `setConfig` rejects an unregistered
  key and that readonly keys are not overwritten by
  `loadConfigFromDatabase`.

## Deviations to record

- The `AdministrableConfig` facade has no Go counterpart; the service is
  called directly. Cross-package consumers (none ported yet) will need a
  contracts interface — "not yet ported".
- The contract/implementation `$forced` parameter mismatch (unknown whether
  any caller uses forced:true).
- The `SettingPackageConfigUpdated` event: in-process, no listeners.
- The config-file-rewrite path is deferred to 101204; this task builds the
  database and cache paths only.