# Inventory: `api/packages/settings`

All paths relative to `api/packages/settings`. Line counts from the task briefing.

## Summary

The settings package provides two distinct features. (1) A key/value **settings store**: a `settings`
table with typed values (`text`, `markdown`, `json`, `image`, `file`, `config`, `boolean`, `number`,
`array`), grouping, sorting and `public`/`enumerable` flags, exposed through public JSON endpoints
(`GET /api/settings`, `GET /api/settings/{group}/{key}`) and a full admin CRUD API
(`Route::resource` under `api/admin/settings` plus `api/admin/settings/groups`). (2)
**Administrable config**: other packages register PHP config keys via the `AdministrableConfig`
facade at boot; admins list and update them through `api/admin/config` and the public subset through
`api/config`; values persist either to a `config` database table or by rewriting the published PHP
config files (vendored daftspunk/laravel-config-writer logic). It also carries tenant theme support
(`theme` group: preset name, accent colour, logo upload with an allow-list SVG sanitiser, alt text)
and the tenant default language (`global.language`, ADR 0106). Permissions are enforced in
FormRequest `authorize()` via `SettingsPolicy` and Spatie permissions; the provider is registered in
`api/config/app.php:215`. Source: 2,929 PHP lines (src 2,570, database 329, lang 30). Tests: 14
files, 1,922 lines, 82 test methods.

## Routes

From `src/routes.php` (28 lines). Permission column: enforced in the FormRequest `authorize()`
(policy method or permission constant), not by route middleware.

| Method | Path | Controller@method | Middleware | Permission / policy |
|---|---|---|---|---|
| GET | `api/settings` | `SettingsController@index` | none | none (public) |
| GET | `api/settings/{group}/{key}` | `SettingsController@show` | none | none (public; `find(..., public: true)`) |
| GET | `api/config` | `ConfigController@list` | none | none (public; public config keys only) |
| GET | `api/admin/settings/groups` | `Admin\SettingsController@groups` | `auth:api` | policy `list` (`SettingsListRequest`) |
| GET | `api/admin/settings` | `Admin\SettingsController@index` | `auth:api` | policy `list` (`SettingsListRequest`) |
| POST | `api/admin/settings` | `Admin\SettingsController@store` | `auth:api` | policy `create` (`SettingsCreateRequest`) |
| GET | `api/admin/settings/{setting}` | `Admin\SettingsController@show` | `auth:api` | policy `view` (`SettingsReadRequest`) |
| PUT/PATCH | `api/admin/settings/{setting}` | `Admin\SettingsController@update` | `auth:api` | policy `update` (`SettingsUpdateRequest`) |
| DELETE | `api/admin/settings/{setting}` | `Admin\SettingsController@destroy` | `auth:api` | policy `delete` (`SettingsDeleteRequest`) |
| POST | `api/admin/theme/logo` | `Admin\ThemeLogoController@store` | `auth:api`, `throttle:20,1,theme-logo` | policy `update` (`ThemeLogoRequest::authorize`, `Gate::allows`) |
| DELETE | `api/admin/theme/logo` | `Admin\ThemeLogoController@destroy` | `auth:api` | `Gate::authorize('update', Setting::class)` in the controller |
| GET | `api/admin/config` | `Admin\ConfigController@list` | `auth:api` | permission `settings_config_list` (`ConfigListRequest`) |
| POST | `api/admin/config` | `Admin\ConfigController@update` | `auth:api` | permission `settings_config_update` (`ConfigUpdateRequest`) |

`Route::resource('settings', Admin\SettingsController::class)` registers index/store/show/update
(PUT+PATCH)/destroy. The `throttle:20,1,theme-logo` limiter definition is app-level (not in this
package). Public routes have no auth middleware; `SettingsAnonymousTest` confirms anonymous access.

## Models

### `Setting` (`src/Models/Setting.php`, 121 lines)

Table `settings`. Columns (from migrations):

| Column | Type | Notes |
|---|---|---|
| id | bigIncrements | primary key |
| key | string(100) | |
| group | string(100) | |
| value | text | |
| public | boolean | default false |
| enumerable | boolean | default false |
| sort | integer | default 0 |
| type | enum | `text`,`markdown`,`json`,`image`,`file`,`config` default `text`; widened by later migrations to add `boolean`, `number`, `array` |
| created_at / updated_at | timestamps | |

- `$fillable`: key, group, value, public, enumerable, sort, type.
- Casts: `key`,`group`,`type`,`value` => string; `public`,`enumerable` => boolean; `sort` => integer.
- `$appends = ['data']`; computed accessor `getDataAttribute()` (lines 96–118): `config` =>
  `config($this->value)`; `json`/`array` => `json_decode($this->value)`; `image`/`file` => value
  as-is when it starts with `http`, else `Storage::url(trim(value,'/'))`; `boolean` =>
  `filter_var(..., FILTER_VALIDATE_BOOLEAN)`; `number` => `floatval`; default => raw value.
- Relations: none. Soft deletes: no. Scopes: none. Observers: none registered in this package
  (the `templates-email` package registers an observer on `Setting::saved` from outside).
- Unused import `Ulams\Settings\Casts\Setting as SettingCast` (line 7) — no `src/Casts/` directory
  exists (see Unknowns).
- Swagger `@OA\Schema` annotation "Setting" at lines 11–54.

### `Config` (`src/Models/Config.php`, 27 lines)

Table `config`. Columns: `id` smallInteger default 1, primary key; `value` json.
`$incrementing = false`, `$timestamps = false`. Fillable: id, value. Casts: `id` => integer,
`value` => array. No relations, soft deletes, scopes or observers. Only row id=1 is used by
`AdministrableConfigService`.

## Migrations

In order (all under `database/migrations/`):

1. `2021_09_01_110218_create_settings_tables.php` (43) — creates `settings` (columns above, enum
   without boolean/number/array).
2. `2021_11_08_000000_create_config_table.php` (33) — creates `config`: `id` smallInteger default 1
   with `primary('id')`, `value` json.
3. `2023_03_23_135807_add_boolean_to_type_enum_in_settings_table.php` (36) — adds `boolean` to the
   `type` enum (PostgreSQL: drop/re-add `settings_type_check` CHECK constraint; MySQL: `MODIFY`).
4. `2023_03_24_130120_add_number_to_type_enum_in_settings_table.php` (37) — adds `number` (same pattern).
5. `2023_05_29_065231_add_array_to_type_enum_in_settings_table.php` (37) — adds `array` (same pattern).

Seeders (`database/seeders/`): `DatabaseSeeder.php` (98) creates 8 sample settings via
`firstOrCreate` (currencies.default=USD, currencies.enum=["USD","EUR"], config.app.name,
config.app.env, stripe.publishable_key, texts.cookie markdown, images.tutor, files.tutor).
`PermissionTableSeeder.php` (45) creates the 9 permissions (guard `api`) and grants them: admin role
gets all except `settings_list_readonly`; tutor role gets `settings_list_readonly`.

## Services

Public classes other code calls:

- **`Ulams\Settings\Facades\AdministrableConfig`** (`src/Facades/AdministrableConfig.php`, 25) —
  facade for `AdministrableConfigServiceContract`. The main entry point used by ~15 other packages
  (`registerConfig`, `getConfig`, `setConfig`, `storeConfig`, `getPublicConfig`,
  `loadConfigFromCache`, `loadConfigFromDatabase`).
- **`AdministrableConfigService`** (`src/Services/AdministrableConfigService.php`, 209) implements
  `AdministrableConfigServiceContract` (`src/Services/Contracts/AdministrableConfigServiceContract.php`,
  20). Singleton (provider `$singletons`). Methods:
  - `registerConfig(key, rules, public, readonly): bool` — registers one administrable config key.
  - `storeConfig(): bool` — caches writable config (`Cache::forever('ulams_config_cache')`) and
    saves to database (`ulams_settings.use_database` true) or rewrites config files.
  - `loadConfigFromCache(forced=false): bool` — restores config from cache (only when
    use_database or forced).
  - `loadConfigFromDatabase(forced=false): bool` — loads `config` row id=1, sets non-readonly keys.
  - `setConfig(array): void` — validates against registered rules (dots replaced by `__` for the
    validator), throws `ValidationException`, sets config, re-caches.
  - `getConfig(?key): array` — registered keys merged with current values (undotted) or one key.
  - `getPublicConfig(): array` — public, non-readonly keys with values.
  - Note: the contract declares `loadConfigFromCache(): bool` / `loadConfigFromDatabase(): bool`
    without the implementation's `$forced` parameter (see Unknowns).
- **`SettingsService`** (`src/Services/SettingsService.php`, 64) implements
  `SettingsServiceContract` (`src/Services/Contracts/SettingsServiceContract.php`, 21). Singleton.
  - `publicList(): Collection` — settings where public and enumerable, ordered by sort.
  - `find(group, key, public=null): Model` — `firstOrFail`.
  - `searchAndPaginate(search, per_page=15)` — filters by group/key; paginate or full list when
    per_page <= 0.
  - `groups(): Collection` — distinct groups (query builder on `settings`).
  - `put(group, key, value, type='text', public=true): Model` — `updateOrCreate`; used by the logo
    endpoint and by course-builder `Apply\SiteTheme`.
- **`SettingsRepository`** (`src/Repositories/SettingsRepository.php`, 45) extends
  `Ulams\Core\Repositories\BaseRepository`, implements `SettingsRepositoryContract`
  (`src/Repositories/Contracts/SettingsRepositoryContract.php`, 12, extends core
  `BaseRepositoryContract`). Searchable fields: key, group. Adds
  `findOrCreate(array): Setting` (firstOrCreate on key+group). Inherits find/update/delete/etc.
  from `BaseRepositoryContract` (core). Singleton.
- **`SettingsPolicy`** (`src/Policies/SettingsPolicy.php`, 39) — registered for `Setting` by
  `AuthServiceProvider` (19). Methods list/view/create/update/delete map to permissions
  `settings_list`|`settings_list_readonly`, `settings_read`, `settings_create`, `settings_update`,
  `settings_delete`.
- **Support classes** (all final, static or value objects):
  - `ThemePresets` (`src/Support/ThemePresets.php`, 60) — reads `resources/themes.json` manifest;
    `all()`, `names()`, `has()`, `background()`, `isAccent()`, const `ACCENT_PATTERN`. Used by
    course-builder and policy-lifecycle.
  - `ThemeSettings` (`src/Support/ThemeSettings.php`, 44) — validation hook for the `theme` group
    (`theme` preset in list, `accent` hex, `logoAlt` max 120; `logo` refused on generic endpoints).
  - `DefaultLanguage` (`src/Support/DefaultLanguage.php`, 35) — validation hook for
    `global.language` (values en, pl, zh).
  - `SvgSanitizer` (`src/Support/SvgSanitizer.php`, 196) — allow-list SVG sanitiser;
    `sanitize(string): string` throws `UnsafeSvg`; `size(string): ?array`.
  - `UnsafeSvg` (`src/Support/UnsafeSvg.php`, 10) — RuntimeException carrying the reason.
- **ConfigRewriter** (`src/ConfigRewriter/`, 321 lines total) — `ConfigRepositoryExtension` extends
  `Illuminate\Config\Repository` and overrides `write()` to persist to file; `ConfigRewriter`
  locates and rewrites a key in a config file; `FileRewriter` (vendored
  daftspunk/laravel-config-writer, per its docblock) does regex-based value replacement preserving
  comments. Wired into the app's `config` repository by the service provider (see below).

Provider wiring (`src/UlamsSettingsServiceProvider.php`, 75): loads routes, migrations,
translations (`settings` namespace); merges `config.php` as `ulams_settings`; registers
`AuthServiceProvider`; binds the three singletons; extends the `config` repository with
`ConfigRepositoryExtension`; at boot calls `AdministrableConfig::loadConfigFromCache()` and falls
back to `loadConfigFromDatabase()`. Publishes `config.php` as `config/ulams_settings.php`.

## Events, listeners, jobs, commands, schedule

- **Event** `SettingPackageConfigUpdated` (`src/Events/SettingPackageConfigUpdated.php`, 27) —
  carries `Authenticatable $user` and `array $config`. Dispatched synchronously
  (`event(new ...)`) in `Admin\ConfigController@update` (line 24). **No listener exists anywhere in
  `api/`** (only `Event::assertDispatched` in `ConfigApiTest`); the README says it is emitted for
  consumers. Durable or in-process: **in-process** — synchronous dispatch, no listeners, nothing to
  survive a restart.
- **Jobs**: none. **Queued listeners (ShouldQueue)**: none. **afterResponse dispatches**: none.
  **Artisan commands**: none. **Scheduled tasks**: none.
- Outside the package: `templates-email` registers an observer on `Setting::saved` that dispatches
  its own `CompleteGlobalVariableJob` (`api/packages/templates-email/src/Observers/SettingObserver.php`)
  — belongs to the templates-email port, not this one.

## Cross-package dependencies

### This package uses

| Other package | Classes used | For what | Kind |
|---|---|---|---|
| core (`Ulams\Core`) | `Http\Controllers\UlamsBaseController` | `sendResponse`/`sendError`/`sendSuccess`/`sendResponseForResource` envelope helpers in all 5 controllers | hard call (inheritance) |
| core | `Repositories\BaseRepository`, `Repositories\Contracts\BaseRepositoryContract` | base of `SettingsRepository` | hard call (inheritance) |
| core | `Models\User` | type hint in `SettingsPolicy` methods | type hint |
| core | `Enums\BasicEnum` | base of `SettingTypes` and `SettingsPermissionsEnum` (`getValues()`) | hard call (inheritance) |
| core | `Enums\UserRole` | ADMIN/TUTOR role names in `PermissionTableSeeder` | hard call |
| core | `Tests\TestCase`, `Tests\CreatesUsers` | test base class and user factory helper | tests only |
| spatie/laravel-permission | `Models\Permission`, `Models\Role` | `PermissionTableSeeder` | hard call |
| laravel/passport | `PassportServiceProvider` | tests; `auth:api` guard | tests / middleware |

### Who uses this package (from `api/packages`, non-exhaustive)

| Package | Uses | Kind |
|---|---|---|
| images, video, questionnaire, courses, topic-type-gift, bulk-notifications, vouchers, code-exercises, course-builder, tags, mailerlite, mattermost, payments, demo, templates-email | `Facades\AdministrableConfig::registerConfig` in their own service providers (each has a `Providers/SettingsServiceProvider` or equivalent) | hard call at boot |
| course-builder | `Services\Contracts\SettingsServiceContract` (constructor injection in `Apply\SiteTheme`, calls `put`) | hard call |
| course-builder (`InterviewService`, `BriefService`, `StyleProfileExtractor`, `StyleProfileSanitizer`, `Publish\AccentContrast`), policy-lifecycle (`Services\DepartmentAcademy`) | `Support\ThemePresets` | hard call |
| youtube (`GoogleController`, `GoogleGenerateUrlRequest`) | `Enums\SettingsPermissionsEnum` | hard call |
| demo (`Support\DemoBaseline`), templates-email (`Observers\SettingObserver`) | `Models\Setting` | model relation/observer (direct queries) |
| tasks (tests), templates-email (tests) | `Models\Config`, `Models\Setting` | tests |
| ~20 packages' test suites | `UlamsSettingsServiceProvider`, `Database\Seeders\PermissionTableSeeder` | tests |

## Third-party libraries

- **spatie/laravel-permission** — `Permission`/`Role` models in `PermissionTableSeeder`; guard `api`.
- **laravel/passport** — `PassportServiceProvider` in tests; the `auth:api` guard.
- **daftspunk/laravel-config-writer** — not a composer dependency here; `ConfigRewriter\FileRewriter`
  is a vendored copy (docblock links the GitHub repo). Pure PHP regex rewriting, no other deps.
- No other non-Laravel libraries. `SvgSanitizer` uses PHP's built-in DOM/libxml; `ThemeLogoRequest`
  uses `finfo` and `getimagesize` (built-ins).

## Config, settings, permissions, translations

- **Config keys**: `ulams_settings.use_database` (`src/config.php`, env `CONFIG_USE_DATABASE`,
  default false) — whether administrable config persists to the `config` table or to config files.
  Publishable as `config/ulams_settings.php` (tag `ulams_settings.config`).
- **Cache key**: `ulams_config_cache` (`AdministrableConfigService::CACHE_KEY`, `Cache::forever`).
- **Registered settings at boot**: none — other packages register config keys via `registerConfig`.
- **Permissions** (`src/Enums/SettingsPermissionsEnum.php`, guard `api`): `settings_manage`,
  `settings_create`, `settings_delete`, `settings_update`, `settings_read`, `settings_list`,
  `settings_list_readonly`, `settings_config_list`, `settings_config_update`. Admin role gets all
  except `settings_list_readonly`; tutor gets `settings_list_readonly`.
- **Translations**: `resources/lang/en/permissions.php` and `resources/lang/pl/permissions.php`
  (15 lines each) — permission name translations, loaded under the `settings` namespace.
- **`resources/themes.json`** — generated theme preset manifest (from `front/ui/src/theme/presets.ts`
  via `yarn workspace @ulams/ui theme-manifest`; CI fails when stale). Read by `ThemePresets`.
- **Seeders**: `DatabaseSeeder` (8 sample settings), `PermissionTableSeeder` (permissions + roles).

## Tests

Base: `tests/TestCase.php` (38) — extends `Ulams\Core\Tests\TestCase`, `DatabaseTransactions`,
seeds `PermissionTableSeeder`, registers Passport + Spatie + Settings providers.

| File | Tests | Covers | External services |
|---|---|---|---|
| `tests/RepositoryTest.php` (103) | 3 | repository search, model casts, `data` accessor per type (data provider) | none |
| `tests/Feature/ConfigServiceTest.php` (253) | 9 | register/update config, store to files, store to DB, load from DB/cache, disabled-load, single key, rewriter + file-rewriter exceptions | `test_store_to_files` writes real config files (needs writable config path) |
| `tests/API/ConfigApiTest.php` (168) | 3 | public config list, admin config list, update (asserts `SettingPackageConfigUpdated` dispatched) | none |
| `tests/API/SettingsAdminTest.php` (466) | 21 | admin CRUD, search, pagination, number/boolean/array type validation | none |
| `tests/API/SettingsAnonymousAdminTest.php` (126) | 7 | anonymous access to admin settings endpoints (401s) | none |
| `tests/API/SettingsAnonymousTest.php` (94) | 2 | public list and show | none |
| `tests/API/SettingsTutorTest.php` (36) | 1 | tutor role can list settings | none |
| `tests/API/ThemeLogoTest.php` (235) | 15 | logo upload: PNG/SVG detection from content, sanitised SVG storage, size/pixel limits, replacement removes old file, delete, permissions, anonymous | `Storage::fake()` |
| `tests/API/ThemeLogoTenantIsolationTest.php` (63) | 1 | another tenant's token rejected on logo/theme endpoints | none |
| `tests/API/ThemeSettingsTest.php` (103) | 8 | theme preset/accent/logoAlt validation on generic endpoints | none |
| `tests/API/DefaultLanguageTest.php` (86) | 5 | `global.language` validation (en/pl/zh), permissions | none |
| `tests/Unit/SvgSanitizerTest.php` (104) | 4 | SVG allow-list pass/refuse cases, complexity limits | none |
| `tests/Unit/ThemePresetsTest.php` (47) | 3 | `themes.json` matches the front/ui catalogue manifest; preset tokens; lookups | reads `resources/themes.json` and compares against the front manifest (cross-repo) |

Total: 82 test methods. None need a running server; the two noted above touch the filesystem.

## Proposed task split

Go package `settings` under `api-go/settings/`. Base number 1012 (per `port/tasks/101200-plan-settings.md`).
Tests are folded into the task that builds the feature (per the plan task's rule); handler tasks
include the tenant isolation test. Each task ≤ 1,500 PHP lines to read.

1. **101201 — migrations+models** (618 PHP lines): `database/migrations/*` (5 files, 186),
   `src/Models/Setting.php` (121), `src/Models/Config.php` (27), `src/Enums/SettingTypes.php` (18),
   `src/Enums/SettingsPermissionsEnum.php` (20), `database/seeders/DatabaseSeeder.php` (98),
   `database/seeders/PermissionTableSeeder.php` (45), `tests/RepositoryTest.php` (103).
   Creates tables `settings` and `config`, both models, seeders; ports RepositoryTest.
   Depends on: core (BasicEnum, UserRole, test base).
2. **101202 — services (settings store)** (200): `src/Services/Contracts/SettingsServiceContract.php`
   (21), `src/Services/SettingsService.php` (64), `src/Repositories/Contracts/SettingsRepositoryContract.php`
   (12), `src/Repositories/SettingsRepository.php` (45), `src/Policies/SettingsPolicy.php` (39),
   `src/AuthServiceProvider.php` (19). Depends on: 101201, core repository.
3. **101203 — services (administrable config)** (361):
   `src/Services/Contracts/AdministrableConfigServiceContract.php` (20),
   `src/Services/AdministrableConfigService.php` (209), `src/Facades/AdministrableConfig.php` (25),
   `src/Events/SettingPackageConfigUpdated.php` (27), `src/config.php` (5),
   `src/UlamsSettingsServiceProvider.php` (75). Depends on: 101201.
4. **101204 — infrastructure: config file rewriter** (574): `src/ConfigRewriter/ConfigRepositoryExtension.php`
   (46), `src/ConfigRewriter/ConfigRewriter.php` (70), `src/ConfigRewriter/FileRewriter.php` (205),
   `tests/Feature/ConfigServiceTest.php` (253, split by function ranges). File processing — own task.
   Depends on: 101203.
5. **101205 — infrastructure: SVG sanitiser** (300): `src/Support/SvgSanitizer.php` (196),
   `src/Support/UnsafeSvg.php` (10), `tests/Unit/SvgSanitizerTest.php` (104). File/media processing —
   own task. Depends on: nothing (pure).
6. **101206 — handlers+routes: public settings and config** (353, 3 routes):
   `src/Http/Controllers/SettingsController.php` (33), `src/Http/Controllers/ConfigController.php`
   (17), `src/Http/Resources/SettingResource.php` (29), `src/Http/Resources/SettingsCollection.php`
   (25), `src/Http/Controllers/Swagger/SettingsControllerContract.php` (85),
   `src/Http/Controllers/Swagger/ConfigControllerContract.php` (42), `src/routes.php` (28, public
   part), `tests/API/SettingsAnonymousTest.php` (94). Depends on: 101202, 101203.
7. **101207 — handlers+routes: admin settings read** (461, 3 routes: index, show, groups):
   `src/Http/Controllers/Admin/SettingsController.php` (94), `src/Http/Requests/Admin/SettingsListRequest.php`
   (21), `src/Http/Requests/Admin/SettingsReadRequest.php` (21),
   `src/Http/Controllers/Admin/Swagger/SettingsControllerContract.php` (198),
   `tests/API/SettingsAnonymousAdminTest.php` (126) plus the read tests of
   `tests/API/SettingsAdminTest.php` (lines ~30–142 of 466). Depends on: 101202.
8. **101208 — handlers+routes: admin settings write** (450, 3 routes: store, update, destroy):
   `src/Http/Requests/Admin/SettingsCreateRequest.php` (49), `SettingsUpdateRequest.php` (51),
   `SettingsDeleteRequest.php` (22), `src/Support/DefaultLanguage.php` (35),
   `src/Support/ThemeSettings.php` (44), `src/Support/ThemePresets.php` (60),
   `tests/Unit/ThemePresetsTest.php` (47), `tests/API/ThemeSettingsTest.php` (103),
   `tests/API/DefaultLanguageTest.php` (86) plus the write tests of `SettingsAdminTest.php`
   (lines ~143–466). Depends on: 101207.
9. **101209 — handlers+routes: admin config** (376, 2 routes):
   `src/Http/Controllers/Admin/ConfigController.php` (27), `src/Http/Requests/Admin/ConfigListRequest.php`
   (19), `src/Http/Requests/Admin/ConfigUpdateRequest.php` (23),
   `src/Http/Controllers/Admin/Swagger/ConfigControllerContract.php` (139),
   `tests/API/ConfigApiTest.php` (168, also covers the public config endpoint). Depends on: 101203,
   101204.
10. **101210 — handlers+routes: theme logo** (532, 2 routes):
    `src/Http/Controllers/Admin/ThemeLogoController.php` (106),
    `src/Http/Requests/Admin/ThemeLogoRequest.php` (128), `tests/API/ThemeLogoTest.php` (235),
    `tests/API/ThemeLogoTenantIsolationTest.php` (63). Depends on: 101202, 101205.
11. **101299 — review**: route-by-route comparison, `review.md`, `deviations.md`.

No jobs+listeners+commands task: the package has no jobs, queued listeners, commands or schedule
(the single event is synchronous with no listeners).

## Unknowns

- `src/Models/Setting.php:7` imports `Ulams\Settings\Casts\Setting as SettingCast`, but no
  `src/Casts/` directory exists — an unused import of a class that is not in the package. Intent
  unclear (possibly a planned cast that was never added).
- `SettingsListRequest`, `SettingsReadRequest`, `SettingsDeleteRequest` import
  `Ulams\Settings\Enums\SettingsTypes`, but the enum class is `SettingTypes` (file
  `src/Enums/SettingTypes.php`) — unused/incorrect imports; no `SettingsTypes` class exists.
- `AdministrableConfigServiceContract` declares `loadConfigFromCache(): bool` and
  `loadConfigFromDatabase(): bool` without the implementation's `bool $forced = false` parameter;
  the service provider calls them without `forced`. Whether any caller uses `forced: true` was not
  searched outside the package.
- `SettingPackageConfigUpdated` has no listener in `api/`; the README implies external/plugin
  consumers. Consumers outside the repository are unknown.
- The `throttle:20,1,theme-logo` limiter definition lives in the app kernel (not read).
- The app-wide middleware stack applied to the public routes (rate limiting, CORS, etc.) was not
  inspected; only this package's `routes.php` was read.
- `resources/themes.json` content was not read (generated manifest); `ThemePresetsTest` compares it
  against the `front/ui` catalogue, whose exact path/CI wiring was not verified.
- Package `docs/`, `ADMIN.md` and `README.md` beyond the first 30 lines were not read (not PHP).
- Whether the `config` table is ever meant to hold rows other than id=1 (the service only uses
  id=1; the migration allows any smallInteger primary key).

INVENTORY-COMPLETE