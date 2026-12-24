# Review: api-go/settings vs the PHP settings package

Task 101299. Compared `api-go/settings/` against `port/packages/settings/inventory.md`
and the PHP reference in `api/packages/settings/`. The gate (`port/gates/go.sh settings`)
passes: build, vet and tests green (84 Go test functions).

## Route-by-route comparison

All 13 routes from the inventory exist in `api-go/settings/routes.go` with the same
path, verb, middleware and permission check:

| PHP route | Go registration | Match |
|---|---|---|
| GET `api/settings` (public) | `route.Prefix("/settings").Get("", Index)` | yes |
| GET `api/settings/{group}/{key}` (public) | `Get("/{group}/{key}", Show)` | yes |
| GET `api/config` (public) | `route.Prefix("/config").Get("", ConfigList)` | yes |
| GET `api/admin/settings/groups` (auth:api, policy list) | `admin.Get("/groups", AdminGroups)` + `RequireAny(settings_list, settings_list_readonly)` | yes |
| GET `api/admin/settings` (auth:api, policy list) | `admin.Get("", AdminIndex)` + `RequireAny(...)` | yes |
| POST `api/admin/settings` (auth:api, policy create) | `admin.Post("", Store)` + `Require(settings_create)` | yes |
| GET `api/admin/settings/{setting}` (auth:api, policy view) | `admin.Get("/{setting}", AdminShow)` + `Require(settings_read)` | yes |
| PUT/PATCH `api/admin/settings/{setting}` (auth:api, policy update) | `admin.Match([]string{"PUT","PATCH"}, "/{setting}", Update)` + `Require(settings_update)` | yes |
| DELETE `api/admin/settings/{setting}` (auth:api, policy delete) | `admin.Delete("/{setting}", Destroy)` + `Require(settings_delete)` | yes |
| POST `api/admin/theme/logo` (auth:api, throttle:20,1,theme-logo, policy update) | `themeLogo.Post("/logo", ThemeLogoStore)` + `ThrottlePerMinute(20).WithBucket("theme-logo")` + `Require(settings_update)` | yes |
| DELETE `api/admin/theme/logo` (auth:api, policy update) | `themeLogo.Delete("/logo", ThemeLogoDestroy)` + `Require(settings_update)` | yes |
| GET `api/admin/config` (auth:api, settings_config_list) | `adminConfig.Get("", AdminConfigList)` + `Require(settings_config_list)` | yes |
| POST `api/admin/config` (auth:api, settings_config_update) | `adminConfig.Post("", AdminConfigUpdate)` + `Require(settings_config_update)` | yes |

The policy checks ride on the routes as permissions middleware instead of FormRequest
`authorize()` (deviation 6/32); the 403 body is the same. The groups route registers
before the resource parameter, matching the PHP order (deviation 33).

## Tables

- `settings`: every PHP column present in `migrations/migrations.go` — id (big id),
  key/group varchar(100), value text, public/enumerable boolean default false, sort
  integer default 0, type enum with all nine values (the three widenings folded into
  one migration, deviation 4), timestamps. Matches the PHP end state.
- `config`: `id` smallInteger default 1 primary, `value` json — matches the PHP
  migration `2021_11_08_000000_create_config_table.php`.

## JSON shapes

- `SettingResource` fields (id, key, group, value, public, enumerable, sort, type,
  data): `settingResponse` in `handlers.go` carries exactly these json tags.
- `SettingsCollection` nested map (`data[group][key]`): `Index` builds the nested map
  directly, with the empty-list `[]` special case (deviation 30).
- Public and admin config lists: `GetPublicConfig`/`GetConfig` answer the undotted
  nested shape with the empty-`[]` case; the envelopes carry the empty message the
  PHP `sendResponse` default carries.
- Envelope messages verified against the PHP controllers: "index success",
  "show success", "Order search results", "Setting saved/retrieved/updated/deleted
  successfully", "Setting not found", "Settings groups retrieved successfully",
  "Logo saved.", "Logo removed.", "The logo could not be stored." — all match.

## Data accessor, services, rewriter, sanitiser, theme, contracts, permissions, seeders, event

- `Setting.Data(ctx)` computes the typed value for all eight type cases
  (config, json, array, image, file, boolean, number, default) — deviation 1.
- `SettingsService`: PublicList, Find, SearchAndPaginate, Groups, Put — all present
  in `service.go` with the PHP semantics (public+enumerable filter, firstOrFail 404,
  group/key filters, distinct groups, updateOrCreate).
- `SettingsRepository`: FindOrCreate plus the core base's Find/Update/Delete, with
  key and group searchable (deviation 7).
- `AdministrableConfigService`: RegisterConfig, StoreConfig, LoadConfigFromCache,
  LoadConfigFromDatabase, SetConfig, GetConfig, GetPublicConfig — all present in
  `config_service.go`, including the `use_database` branch (database vs config-file
  rewrite), the per-tenant values map (deviation 14) and the lazy boot load
  (deviation 16).
- Config file rewriter: `ConfigRepositoryExtension`, `ConfigRewriter` and
  `FileRewriter` in `config_rewriter.go`; the vendored daftspunk logic ported
  in-house (deviations 19–23).
- SVG sanitiser: allow-list, complexity limits (2000 elements, depth 32),
  `UnsafeSvgError` (deviations 24–29).
- Theme support: `ThemePresets` over the embedded `themes.json` manifest,
  `themeSettingsRules`, `defaultLanguageRules` (deviations 36–38).
- `contracts.Settings` provider (Has, Put) registered in `Package.Register`; the
  tenancy demo seeder consumes it via `contracts.Use` (verified in
  `api-go/tenancy/seed_demo_command.go`).
- Permissions: all nine declared with `permissions.Define`; `SeedPermissions` grants
  admin all except `settings_list_readonly` and tutor `settings_list_readonly`.
- Seeders: `SeedDatabase` seeds the eight sample settings; both seeders idempotent.
- Event: `SettingPackageConfigUpdated` dispatched in-process in `AdminConfigUpdate`
  with no listeners; classification recorded in deviations.md #10; the Go test
  asserts the dispatch through `eventtest`.

## Tests

82 PHP test methods across the 14 files; 84 Go test functions. Mapping verified
file by file: RepositoryTest (3), ConfigServiceTest (9, split across
config_service_test.go and config_rewriter_test.go), ConfigApiTest (3),
SettingsAdminTest (21), SettingsAnonymousAdminTest (7), SettingsAnonymousTest (2),
SettingsTutorTest (1), ThemeLogoTest (15), ThemeLogoTenantIsolationTest (1),
ThemeSettingsTest (8), DefaultLanguageTest (5), SvgSanitizerTest (4),
ThemePresetsTest (3 — the cross-repo manifest check is not ported, deviation 37).
Two-tenant isolation: TestSettingsArePerTenant, TestSettingsAreInvisibleAcrossTenants,
TestAdminSettingsAreInvisibleAcrossTenants, TestAdminSettingsWritesAreInvisibleAcrossTenants,
TestAdminConfigAreInvisibleAcrossTenants, TestThemeLogoIsInvisibleAcrossTenants —
the settings and config endpoints are covered.

## What the review found and fixed

1. **Missing test counterparts** — `SettingsAnonymousAdminTest::test_admin_anonymous_update`
   and `::test_admin_anonymous_delete` had no Go counterpart (the anonymous create was
   covered by TestThemeSettingsStudentsAndAnonymousCannotWrite). Fixed:
   `TestAdminSettingsRequireAuthentication` now sends the anonymous PUT (with the PHP
   test's input body) and DELETE and asserts the 401. All seven methods are covered.
2. **Missing deviation entry** — the throttle limiter was not recorded in
   deviations.md although the task requires it. Fixed: deviation 45 records the
   `throttle:20,1,theme-logo` → `middleware.ThrottlePerMinute(20).WithBucket("theme-logo")`
   translation (same limit, window, per-user counting and bucket name; only the
   definition site differs).

## Divergences remaining (all recorded in deviations.md)

The 45 deviations cover every deliberate difference: the accessor-to-method
translation (1), the config-type key resolver (2), the enum-widening fold (4), the
policy-to-middleware translation (6, 32), the facade-to-service translation (11), the
per-tenant values map (14), the lazy boot load (16), the config-file rewriter
(13, 19–23), the SVG sanitiser (24–29), the nested-map and empty-array shapes (30),
the missing OpenAPI layer (31, 34, 39, 40), the 201-on-create (35), the theme hooks
fold (36), the cross-repo theme manifest check (37), the not-yet-ported consumers
(11, 38), the local-disk url degradation (43), the finfo sniff (44) and the throttle
limiter (45). No unrecorded divergence found.

## Confirmation

`port/packages/settings/deviations.md` is complete: it exists, carries 45 entries in
the PHP / Go / Why format, and records every deliberate difference the review
checked, including the durable/in-process classification of the event (#10), the
facade-to-service translation (#11), the accessor-to-method translation (#1), the
enum-widening fold (#4), the cross-repo theme manifest check (#37) and the throttle
limiter (#45).

REVIEW-COMPLETE