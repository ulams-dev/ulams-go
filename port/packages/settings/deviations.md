# Deviations: api-go/settings

Deliberate differences between the Go port (`api-go/settings/`) and the PHP
application's behaviour. Each entry names the PHP behaviour, the Go
behaviour, and why. Written for task 101201 (the settings data layer); later
tasks (the HTTP layer, 101206, and the config event, 101203) append to this
file.

## 1. The `data` accessor becomes a `Data(ctx)` method

- **PHP** — `Ulams\Settings\Models\Setting` appends a computed `data`
  attribute (`getDataAttribute()`, `api/packages/settings/src/Models/Setting.php`,
  lines 96-118) that types the raw `value` by `type`, and `$appends = ['data']`
  puts it in the model's JSON. `SettingResource` exposes `data`.
- **Go** — the framework has no model accessors, so `api-go/settings/models.go`
  carries the computation as a `Data(ctx context.Context) (any, error)` method
  on the `Setting` model. The handlers (task 101206) call it to build the
  `data` JSON field of the response; the model's JSON tags carry only the
  columns.
- **Why** — the framework's models are plain structs with no accessor hook. A
  method taking the context is the straightforward counterpart, and it lets the
  method reach the tenant disk (`tenancy.Disk(ctx)`) and the application config
  (`config.From(ctx)`) the accessor needs.

## 2. The `config` type reads the application config by key

- **PHP** — `getDataAttribute`'s `config` case returns `config($this->value)`:
  the framework's `config()` helper reads the named key from the application's
  config repository (the `config/*.php` files plus the environment), answering
  `null` for a key that does not exist.
- **Go** — the framework has no config files and no generic `config('key')`
  getter; `config.From(ctx)` answers a `*config.Config` struct. The port's
  `configValue` helper resolves the keys the settings package seeds and the
  other core app keys (`app.name`, `app.env`, `app.debug`, `app.url`,
  `app.key`) to their struct fields, and answers `nil` for an unknown key — the
  counterpart of PHP's `null`.
- **Why** — there is no dot-notation config lookup in the Go framework, so the
  resolver maps the keys that exist. A setting whose `value` names a key the
  resolver does not know answers `null`, matching PHP for a missing key.

## 3. The unused `Ulams\Settings\Casts\Setting` import has no Go counterpart

- **PHP** — `api/packages/settings/src/Models/Setting.php:7` imports
  `Ulams\Settings\Casts\Setting as SettingCast`, but the package has no
  `src/Casts/` directory: the import names a class that is not in the package
  and the model never references `SettingCast`. It is dead.
- **Go** — the `Setting` model has no cast import; the `type`, `public`,
  `enumerable`, `sort` and `value` columns are plain typed struct fields.
- **Why** — there is nothing to port: the PHP import resolves to no class and
  changes no behaviour.

## 4. The three enum-widening migrations fold into one

- **PHP** — `2021_09_01_110218_create_settings_tables.php` creates the `type`
  enum with six values (`text`, `markdown`, `json`, `image`, `file`, `config`);
  `2023_03_23_135807_add_boolean_to_type_enum_in_settings_table.php`,
  `2023_03_24_130120_add_number_to_type_enum_in_settings_table.php` and
  `2023_05_29_065231_add_array_to_type_enum_in_settings_table.php` widen it
  with `boolean`, `number` and `array` by dropping and re-adding the check
  constraint (pgsql) or the column (mysql).
- **Go** — `api-go/settings/migrations/migrations.go` creates the `settings`
  table once, with the `type` enum holding all nine values. The migration guards
  on the table's absence, so against a database the PHP application already
  migrated it is a no-op and the nine-value enum is already there.
- **Why** — the Go app creates the schema from scratch on a fresh tenant
  database; folding the widenings in avoids replaying three constraint changes
  to reach the state the PHP application ends at. The end state is identical:
  the `type` column accepts the same nine values.

## 5. `filter_var` and `floatval` are hand-rolled

- **PHP** — `getDataAttribute`'s `boolean` case returns
  `filter_var($this->value, FILTER_VALIDATE_BOOLEAN)` and its `number` case
  returns `floatval($this->value)`.
- **Go** — `filterVarBoolean` answers `true` for `"1"`, `"true"`, `"on"` and
  `"yes"` (any case, surrounding space ignored) and `false` otherwise, the
  values `FILTER_VALIDATE_BOOLEAN` treats as true; the `number` case parses with
  `strconv.ParseFloat` and answers `0` for a value with no leading number, the
  way `floatval` does.
- **Why** — the framework has no PHP-style filter or coercion helpers, so the
  two conversions are a few lines each. The boolean set matches PHP's true
  values; PHP's `FILTER_VALIDATE_BOOLEAN` answers `null` for values that are
  neither true nor false-ish, and the accessor's callers treat that as false,
  which the Go `false` default matches.

## 6. `SettingPackageConfigUpdated` is in-process

- **PHP** — the settings package dispatches a `SettingPackageConfigUpdated`
  event when a config-type setting changes (task 101203). It is dispatched
  synchronously and has no listeners.
- **Go** — classified **in-process**: the event is fast, has no external effect
  and no listeners, so losing it on a crash costs nothing. It is not queued.
- **Why** — per `port/LARAVEL-GO-NOTES.md` section 7 "Durable or in-process",
  a synchronous dispatch with no listeners and no external side effect belongs
  in-process; queueing it would add durability the event does not need.