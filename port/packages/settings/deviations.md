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

## 6. The policy becomes `permissions.Require` middleware

- **PHP** — `Ulams\Settings\Policies\SettingsPolicy`
  (`api/packages/settings/src/Policies/SettingsPolicy.php`) maps list/view/
  create/update/delete to `$user->can(...)` checks: `list` allows
  `settings_list` **or** `settings_list_readonly`, `view` allows
  `settings_read`, `create` allows `settings_create`, `update` allows
  `settings_update`, `delete` allows `settings_delete`. The policy is
  registered for the `Setting` model (`AuthServiceProvider.php`).
- **Go** — the checks are simple permission checks with no per-model
  ownership, so the Go handlers use the `permissions.Require(...)`
  middleware on the routes (tasks 101207–101208), not `auth.Authorize`.
  There is no policy class to port.
- **The `list` policy's two-permission check** — `permissions.Require`
  (`api-go/permissions/middleware.go`) takes a single permission name, so
  it cannot express the `settings_list OR settings_list_readonly` check on
  its own. The admin list route (task 101207) must combine the two: either
  a small OR middleware in the settings package that answers the same 403
  when neither permission is held, or two chained checks. The 403 body
  (`{"error": "This action is unauthorized."}`) stays the same.
- **Why** — the framework's authorization for Spatie-style permissions is
  the `permissions` package's middleware; a policy object would add a layer
  the handlers never call. The single-name `Require` is the package's public
  API, so the OR check belongs to the route wiring, recorded here for
  tasks 101207–101208.

## 7. The repository/service split keeps the PHP shape

- **PHP** — `SettingsService` queries the `Setting` model directly;
  `SettingsRepository` extends `Ulams\Core\Repositories\BaseRepository`
  with `$fieldSearchable = ['key', 'group']` and adds `findOrCreate`. The
  split exists only because the container binds
  `SettingsRepositoryContract`; the admin controller uses the repository,
  the public endpoints use the service.
- **Go** — `api-go/settings/service.go` holds the service functions
  (`PublicList`, `Find`, `SearchAndPaginate`, `Groups`, `Put`) querying the
  model directly, and `api-go/settings/repository.go` holds
  `SettingsRepository` embedding the core `BaseRepository[Setting]` with
  the key and group searchable fields and `FindOrCreate`. The Go handlers
  (task 101206) call the same functions the PHP controller and service
  call.
- **Why** — the task allows either extending the core repository or
  querying directly; the port keeps the PHP split because the admin
  handlers were written against the repository's find/update/delete/
  findOrCreate calls and the core base already ports them. There is no
  container in Go, so the repository is a plain struct the handler
  constructs (`settings.NewSettingsRepository()`); nothing binds it.

## 8. The `contracts.Settings` provider maps to `exists()` and `updateOrCreate`

- **PHP** — the tenancy demo seeder checks and writes public settings
  through the `Setting` model: `Setting::query()->where([...])->exists()`
  and `Setting::query()->updateOrCreate(['group' => ..., 'key' => ...],
  ['value' => ..., 'type' => 'text', 'public' => true, 'enumerable' =>
  true])` (the `SettingsService::put` defaults).
- **Go** — `api-go/settings/contracts.go` implements
  `contracts.Settings`: `Has` runs the group-and-key query's `Exists`, and
  `Put` delegates to the package's `Put` with the PHP defaults — type
  `text`, public `true`, enumerable `true`, and sort left to the column
  default `0` on create (an updated row keeps its sort, the way the PHP
  `updateOrCreate` leaves the columns outside its values array alone). The
  package registers it in `Package.Register` with
  `contracts.Provide[contracts.Settings]`.
- **Why** — the contract carries only what the demo seeder calls, and the
  defaults must match the PHP `put` signature so the seeded settings are
  the public, enumerable, text settings the front reads.

## 9. `SearchAndPaginate` reads the page number from the request context

- **PHP** — `searchAndPaginate` calls `$query->paginate($per_page)`, which
  reads the current page number from the request's `page` query parameter.
- **Go** — `SearchAndPaginate` type-switches its context: when the caller
  passes the `*web.Request` the handler carries (the request is a
  `context.Context`), it reads the page number with `request.Page(perPage)`
  exactly as the PHP reads it; a context that is not a request (a test, a
  command) paginates the first page.
- **Why** — the service must not take the request as a separate parameter
  (the task gives every service function a `context.Context`), and the
  framework's `Paginate` needs the page number. Reading it from the request
  context keeps the PHP behaviour for HTTP callers and a sane default for
  the others.

## 10. `SettingPackageConfigUpdated` is in-process

- **PHP** — the settings package dispatches a `SettingPackageConfigUpdated`
  event when a config-type setting changes (task 101203). It is dispatched
  synchronously and has no listeners.
- **Go** — classified **in-process**: the event is fast, has no external effect
  and no listeners, so losing it on a crash costs nothing. It is not queued.
- **Why** — per `port/LARAVEL-GO-NOTES.md` section 7 "Durable or in-process",
  a synchronous dispatch with no listeners and no external side effect belongs
  in-process; queueing it would add durability the event does not need.