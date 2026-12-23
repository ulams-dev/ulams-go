needs: 000080 000090 000100 101001
gate: port/gates/go.sh settings
mode: yolo
commit: feat(settings): port the settings and config migrations, models, enums and seeders
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the data layer of the `settings` package: the `settings` and `config`
table migrations, the `Setting` and `Config` models (including the computed
`data` accessor), the two enums, the two seeders and the package skeleton
registered in `api-go/bootstrap/app.go`.

## Tables

- `settings` — id (bigIncrements), key (string 100), group (string 100),
  value (text), public (boolean, default false), enumerable (boolean, default
  false), sort (integer, default 0), type (enum: text, markdown, json, image,
  file, config, boolean, number, array; default text), created_at, updated_at.
  The PHP enum starts at six values and three later migrations add boolean,
  number and array; the Go migration creates the table with all nine values
  (guarded on the table's absence, so it is a no-op against a PHP-migrated
  database).
- `config` — id (smallInteger, default 1, primary key), value (json). Only
  row id=1 is used.

## JSON fields (SettingResource)

id, key, group, value, public, enumerable, sort, type, data. The `data` field
is a computed accessor (see below), not a column.

## Permissions

settings_manage, settings_create, settings_delete, settings_update,
settings_read, settings_list, settings_list_readonly, settings_config_list,
settings_config_update (guard `api`). Declare all nine with
`permissions.Define`. Admin role gets all except settings_list_readonly;
tutor gets settings_list_readonly (PermissionTableSeeder).

## PHP to read (line counts verified with `wc -l`)

- `api/packages/settings/database/migrations/2021_09_01_110218_create_settings_tables.php` (43)
- `api/packages/settings/database/migrations/2021_11_08_000000_create_config_table.php` (33)
- `api/packages/settings/database/migrations/2023_03_23_135807_add_boolean_to_type_enum_in_settings_table.php` (36)
- `api/packages/settings/database/migrations/2023_03_24_130120_add_number_to_type_enum_in_settings_table.php` (37)
- `api/packages/settings/database/migrations/2023_05_29_065231_add_array_to_type_enum_in_settings_table.php` (37)
- `api/packages/settings/src/Models/Setting.php` (121)
- `api/packages/settings/src/Models/Config.php` (27)
- `api/packages/settings/src/Enums/SettingTypes.php` (18)
- `api/packages/settings/src/Enums/SettingsPermissionsEnum.php` (20)
- `api/packages/settings/database/seeders/DatabaseSeeder.php` (98)
- `api/packages/settings/database/seeders/PermissionTableSeeder.php` (45)
- `api/packages/settings/tests/RepositoryTest.php` (103) — port the model-cast
  and data-accessor tests (test_model_cast, test_setting_data_cast); the
  repository-search test (test_search_repository) belongs to task 101202.

About 618 lines in total.

## The `data` accessor

The PHP `Setting` model appends a computed `data` attribute
(`getDataAttribute()`, lines 96–118) that types the raw `value` by `type`:
`config` → reads the app config by key; `json`/`array` → JSON-decodes;
`image`/`file` → returns the value as-is when it starts with `http`, else the
tenant storage URL of the trimmed path; `boolean` → filter_var boolean;
`number` → float; default → raw value. The Go framework has no model
accessors: add a `Data(ctx context.Context) (any, error)` method on the
Setting model that computes the typed value. For `image`/`file` the tenant
disk URL comes from `tenancy.Disk(ctx)`; for `config` read the framework
config service. The handlers (task 101206) call this method to build the
response. Record the accessor-to-method translation in deviations.md.

## Go files to create

- `api-go/settings/package.go` — `Package`, `New()`, `Register`:
  `app.Migrations(migrations.All...)`, `permissions.Define(...)` for the nine
  permissions, and the seeders; idempotent.
- `api-go/settings/models.go` — `Setting` model (table `settings`, all
  columns, `Data(ctx)` method), `Config` model (table `config`, id + value).
- `api-go/settings/enums.go` — `SettingTypes` and `SettingsPermissions` as
  typed constants or `core.EnumSet` values, matching the PHP enums.
- `api-go/settings/migrations/migrations.go` — the `settings` and `config`
  table migrations, guarded on absence, PHP column names.
- `api-go/settings/seeders.go` — `DatabaseSeeder` (8 sample settings via
  firstOrCreate: currencies.default=USD, currencies.enum=["USD","EUR"],
  config.app.name, config.app.env, stripe.publishable_key, texts.cookie
  markdown, images.tutor, files.tutor) and `PermissionTableSeeder` (9
  permissions on guard `api`, admin gets all except settings_list_readonly,
  tutor gets settings_list_readonly). Follow the `api-go/tags/seeders.go` and
  `api-go/core/seeders.go` patterns.
- `api-go/settings/models_test.go` — port RepositoryTest's model-cast and
  data-accessor tests (table-driven: file, image, image-as-url, boolean true,
  boolean false, number, default text).
- `api-go/bootstrap/app.go` — add `settings.New()` to `Options.Packages`.
- `port/packages/settings/deviations.md` — create it; record the entries
  below.

## Deviations to record (create port/packages/settings/deviations.md)

- The `data` accessor (`getDataAttribute`) becomes a `Data(ctx)` method; the
  framework has no model accessors. The handlers build the `data` JSON field
  by calling it.
- `src/Models/Setting.php:7` imports `Ulams\Settings\Casts\Setting` but no
  `src/Casts/` directory exists — an unused import of a class not in the
  package; no Go counterpart.
- The three PHP enum-widening migrations (boolean, number, array) are folded
  into the single Go settings-table migration (the Go app creates the table
  with all nine type values; against a PHP-migrated database the migration is
  a no-op).
- The `SettingPackageConfigUpdated` event (task 101203) is synchronous with no
  listeners: classify as **in-process** (fast, no external effect, loss on
  crash costs nothing). Record the classification line here.