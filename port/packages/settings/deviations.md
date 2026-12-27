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
  in-process; queueing it would add durability the event does not need. The
  event type itself is carried in `api-go/settings/events.go`; the dispatch
  landed with the admin config controller in task 101209
  (`AdminConfigUpdate` in `api-go/settings/handlers_admin_config.go`). The
  PHP test asserts the dispatch with `Event::fake()` +
  `Event::assertDispatched`; the Go test asserts it with `eventtest.New` +
  `AssertDispatched` (the user and the non-empty config), not a queued job.

## 11. The `AdministrableConfig` facade has no Go counterpart — not yet ported

- **PHP** — `Ulams\Settings\Facades\AdministrableConfig` is a facade over the
  `AdministrableConfigService` contract. About fifteen other packages call
  `AdministrableConfig::registerConfig(...)` at boot to register their config
  keys, and the config endpoints call it through the facade.
- **Go** — `api-go/settings/config_service.go` builds the service
  (`AdministrableConfigService`) and registers it as an application service in
  `Package.Register`; callers resolve it with
  `laravel.ServicesOf[*settings.AdministrableConfigService](ctx)` and call it
  directly. There is no facade class.
- **Why** — none of the ~15 consumer packages is ported yet, so there is no
  cross-package caller to give the facade's job to. When a consumer is ported,
  add a contracts interface (e.g. `contracts.AdministrableConfig`) so it can
  reach the service across the import boundary. Recorded as **not yet ported**.

## 12. The contract/implementation `$forced` parameter mismatch

- **PHP** — the `AdministrableConfigService` contract declares
  `loadConfigFromCache()` and `loadConfigFromDatabase()` with no parameter,
  while the implementation declares `loadConfigFromCache(bool $forced = false)`
  and `loadConfigFromDatabase(bool $forced = false)`. The service provider's
  boot calls them without `forced`. Whether any caller outside the package
  passes `forced: true` was not searched.
- **Go** — `LoadConfigFromCache(ctx, forced bool)` and
  `LoadConfigFromDatabase(ctx, forced bool)` carry the implementation's
  signature (the `forced` parameter is part of the ported service). The lazy
  boot load calls them with `forced=false`, matching the provider.
- **Why** — the port keeps the richer implementation signature so a future
  caller can force a load; the contract's narrower declaration is a PHP-side
  inconsistency. The unknown (any `forced:true` caller) stays open.

## 13. The config-file-rewrite path (ported in task 101204)

- **PHP** — `storeConfig` writes the config to files when
  `ulams_settings.use_database` is false, through the `ConfigRepositoryExtension`
  and the `ConfigRewriter`/`FileRewriter` classes
  (`api/packages/settings/src/ConfigRewriter/`).
- **Go** — `StoreConfig` caches the writable config and, when `use_database` is
  not set, calls `saveConfigToFiles` (`config_service.go`): a key whose config
  file exists is rewritten in place through the `ConfigRepositoryExtension`
  (`config_rewriter.go`), a key whose file was not published gets a whole file
  written from the tenant's values, the PHP `var_export` branch.
- **Why** — task 101203 scoped the database and cache paths; the file-rewrite
  path landed in 101204. The deviations below record how the port differs from
  the PHP rewriter.

## 14. The config repository becomes a per-tenant values map

- **PHP** — the service keeps the current values of the registered keys in
  Laravel's config repository: `Config::set($key, $value)` and
  `Config::get($key)`, a generic key-value store.
- **Go** — the framework has no generic config repository, so
  `AdministrableConfigService` carries the values as a per-tenant map keyed by
  tenant id (`values map[int64]map[string]any`). `Set` writes one value (the
  `Config::set` counterpart); the get methods read the map. One Go process
  serves every tenant while one PHP process serves one request, so the map is
  keyed by tenant.
- **Why** — there is no `Config::get`/`Config::set` in the Go framework; a
  per-tenant map is the straightforward counterpart and keeps tenants isolated.

## 15. `Cache::forever` becomes a 100-year TTL

- **PHP** — `storeConfigInCache` and the tests use `Cache::forever(CACHE_KEY,
  ...)`, which stores the entry with no expiry.
- **Go** — the framework's `cache.Put(ctx, key, value, ttl)` removes the key
  when the ttl is zero or negative and has no "forever" ttl, so the port stores
  the entry under `cacheForever = 100 * 365 * 24 * time.Hour`, which outlives
  any process.
- **Why** — there is no forever ttl in the framework; a century is the closest
  stand-in and never expires in practice.

## 16. The provider's per-request boot load becomes a lazy per-tenant load

- **PHP** — `UlamsSettingsServiceProvider::boot` calls
  `AdministrableConfig::loadConfigFromCache()` falling back to
  `loadConfigFromDatabase()`. The provider boots per request, so the load runs
  for the current tenant on every request.
- **Go** — `Package.Register` runs once at startup, before any tenant is known,
  so it registers the service but cannot load a tenant's config. The load runs
  lazily on the tenant's first use: `ensureLoaded` runs the cache-first,
  database-fallback load once per tenant per process, the Go counterpart of the
  per-request boot.
- **Why** — one long-lived Go process serves every tenant; a per-tenant lazy
  load reproduces the boot load's effect without a boot hook per tenant.

## 17. Rule validation runs through a one-field wrapper

- **PHP** — `setConfig` builds `Validator::make($data, $rules)` over the whole
  config map and keys the failures by the key with dots replaced by `__`.
- **Go** — the framework's validator is struct-based and has no map validator,
  so `validateValue` checks each value on its own through a one-field
  `valueWrapper{Value any}` and `validation.Validate`, then keys the messages
  by the config key with dots replaced by `__` (the PHP flat-key trick). The
  failure answers the `*web.InputError` the handler renders as the 422 the PHP
  `ValidationException` produces. `parseRules` maps the registered PHP rule
  strings (required, string, numeric, integer, boolean, json, email, url,
  array, nullable, in, min, max) to framework checks; an unrecognised rule is
  ignored, and `arrayRule` stands in for the PHP `array` rule the framework's
  rule package does not carry.
- **Why** — there is no map validator; the one-field wrapper is the
  straightforward way to run the registered rules per value and keep the PHP
  error keys.

## 18. `ulams_settings.use_database` becomes the `CONFIG_USE_DATABASE` variable

- **PHP** — the package publishes `config/ulams_settings.php` with a single
  key, `use_database`, read through `Config::get('ulams_settings.use_database')`.
- **Go** — the framework has no config files, so `api-go/settings/config.go`
  reads the `CONFIG_USE_DATABASE` environment variable through
  `config.Env.Bool(UseDatabaseEnv, false)`, defaulting to false the way the PHP
  config file does.
- **Why** — there are no config files in the Go port; an environment variable
  is the straightforward counterpart of the single published config key.

## 19. The vendored daftspunk/laravel-config-writer is ported in-house

- **PHP** — `ConfigRewriter\FileRewriter` is a vendored copy of
  daftspunk/laravel-config-writer (its docblock links the GitHub repo), pure
  PHP regex rewriting with no other dependencies.
- **Go** — `api-go/settings/config_rewriter.go` ports the regex rewriting
  directly with the standard library's `regexp`; there is no Go dependency. The
  original is MIT-licensed; see `port/DEPENDENCIES.md`.
- **Why** — no Go library rewrites values inside PHP config files; the regex
  rewriting is small enough to port in-house and keeps the dependency tree flat.

## 20. The rewriter is a package helper, not a config-repository extension

- **PHP** — `ConfigRepositoryExtension` extends `Illuminate\Config\Repository`
  and overrides `write()` so `Config::write($key, $value)` persists to the file
  and updates the runtime repository. The service provider extends the app's
  config repository with it.
- **Go** — the framework's config package has no writable repository and no
  runtime file writing (`config.Config` is a typed struct, read-only once
  built; there are no config files). The rewriter is a package helper the
  service calls from `saveConfigToFiles`; `ConfigRepositoryExtension` is kept
  as a thin type whose `Write` splits the key and rewrites the file. The
  runtime half of PHP's `write()` (the `$this->set($key, $value)`) is inherent:
  `SetConfig` already stored the value in the service's per-tenant values map
  before `StoreConfig` runs.
- **Why** — there is no config repository to extend; the helper is the
  straightforward counterpart and the runtime update already happened.

## 21. The PHP eval-based verification becomes a PHP array parser

- **PHP** — `ConfigRewriter::hasKey` and `FileRewriter::toContent` verify with
  `eval('?>' . $contents)`: they evaluate the config file and check the key
  exists (hasKey) or its value changed (toContent).
- **Go** — `parsePHPArray` (`config_rewriter.go`) reads the config file's
  top-level array: quoted string keys and values, integers, floats,
  true/false/null in any case, arrays in `[..]` and `array(..)` syntax, and
  comments. Values it cannot read (`env()` calls, class constants,
  concatenations) are marked present-but-unverifiable: the key still counts as
  present for `hasKey`, and `toContent` skips the value comparison for them.
- **Why** — Go cannot evaluate PHP; the parser covers the literal subset the
  rewriter writes and the config files carry, and the unverifiable case keeps a
  key present instead of failing a rewrite the PHP code would accept.

## 22. The config directory is the ULAMS_CONFIG_PATH variable or base_path/config

- **PHP** — `saveConfigToFiles` resolves the config files through
  `App::configPath()`, the application's `config/` directory.
- **Go** — `configDir` (`config_service.go`) reads the `ULAMS_CONFIG_PATH`
  environment variable, defaulting to the `config` directory beneath the
  application's base path (`config.From(ctx).App.BasePath`), the counterpart of
  PHP's `config_path()`. The `test_store_to_files` test writes to `t.TempDir()`
  through the variable instead of the application's config path.
- **Why** — the Go framework has no config directory of its own; the variable
  points the rewriter at the published PHP config files and lets the test use a
  temp dir.

## 23. The rewriter's regex patterns are ported verbatim, quirks included

- **PHP** — the vendored `FileRewriter` matches `array(` with no space, so a
  value written as `array (` (the `var_export` output) is not rewritten by the
  array pattern; the second `storeConfig` leaves those values as the first
  write left them, and the test's assertions still hold because the values are
  unchanged.
- **Go** — the patterns in `config_rewriter.go` are ported verbatim, including
  the `array\(` quirk and the `['|"]` character class (the `|` is a literal
  inside the class). The key and item names are `regexp.QuoteMeta`-escaped,
  which the PHP code does not do; a key with a regex metacharacter rewrites in
  the Go port where PHP would mis-match.
- **Why** — porting the patterns verbatim keeps the rewrite behaviour identical
  to the vendored library; the QuoteMeta is a safe improvement for keys the PHP
  code would mishandle.

## 24. The SVG sanitiser walks `encoding/xml`; the allow-list is ported by hand

- **PHP** — `Ulams\Settings\Support\SvgSanitizer` parses the upload with
  DOM/libxml (`loadXML` with `LIBXML_NONET | LIBXML_NOBLANKS | LIBXML_COMPACT`),
  walks the DOM, and answers `$dom->saveXML($root)` — the re-serialised
  document. `Ulams\Settings\Support\UnsafeSvg` is a RuntimeException carrying
  the reason.
- **Go** — `api-go/settings/svg_sanitizer.go` parses with the standard
  library's `encoding/xml` and re-serialises the surviving tree by hand. No
  third-party SVG library is used (the Go toolchain carries none and the
  allow-list is small enough to port by hand), so `port/DEPENDENCIES.md`
  gains no entry. `UnsafeSvg` becomes `settings.UnsafeSvgError`, an error
  type carrying the reason.
- **Why** — the task names `encoding/xml` as the parser; the dependency tree
  stays flat.

## 25. The sanitiser's node handling differs from DOM/libxml in three places

- **Entities** — PHP loads without `LIBXML_NOENT`, so an undefined entity
  stays an entity-reference node and the walk refuses it (node type 5);
  predefined entities are decoded by libxml. Go's decoder errors on any
  undefined entity (the DOCTYPE that would define one is refused before
  parsing), so both answer "The file is not well-formed SVG (XML).";
  predefined entities decode in both.
- **CDATA** — PHP sees a CDATA-section node and applies the same text rule
  as text nodes. Go's decoder merges CDATA into character data, so the rule
  applies to the merged text; the outcome is the same.
- **Comments and the XML declaration** — PHP drops comments during the walk
  and `saveXML($root)` never carries the declaration or a comment outside
  the root. Go skips comment tokens and writes neither, so the outcome is
  the same.
- **Why** — the three differences are in how the parser reports nodes, not
  in what survives; the allow-list, the complexity limits and every refusal
  message match the PHP.

## 26. The sanitiser's messages are hardcoded English

- **PHP** — every refusal goes through `__('…')`. None of the sanitiser's
  keys exists in `api/resources/lang` (checked: the keys appear only in
  `SvgSanitizer.php`), so `__()` answers the English key with its
  replacements in every locale.
- **Go** — `svg_sanitizer.go` carries the English messages directly; there
  is no `compat.T` call because a lookup would answer the same string.
- **Why** — the translation is a no-op for these keys; hardcoding keeps
  `Sanitize` pure (no context) as the task specifies.

## 27. `size` answers `([2]int, error)`; PHP answers a float pair or null

- **PHP** — `SvgSanitizer::size` answers `[float, float]` or `null` (when
  the document does not parse or carries no readable dimensions).
- **Go** — `settings.Size` answers `([2]int, error)`: the dimensions
  truncated to integers, or `settings.ErrSVGSizeUnknown` in the cases PHP
  answers `null`. The `viewBox` regex and the PHP `(float)` cast for
  `width`/`height` (leading number, 0 when none) are ported as they are.
- **Why** — the task fixes the `([2]int, error)` signature; the only caller
  (the theme-logo endpoint, task 101210) compares the size against a pixel
  limit, where truncation changes nothing.

## 28. `html.UnescapeString` stands in for `html_entity_decode`

- **PHP** — `checkValue` decodes the value with
  `html_entity_decode($value, ENT_QUOTES | ENT_HTML5)` before matching the
  unsafe-value and `url()` patterns.
- **Go** — `checkSVGValue` decodes with the standard library's
  `html.UnescapeString`, which covers the HTML5 named entities and numeric
  references the check relies on (the XML parser has already resolved the
  numeric references by the time the value is checked).
- **Why** — Go has no `html_entity_decode`; `html.UnescapeString` is the
  standard-library counterpart and the patterns only match ASCII sequences,
  so the narrower entity set changes no refusal.

## 29. The prefix map for error messages is not scope-aware

- **PHP** — DOM keeps each element's `nodeName` ("x:y"), so a refusal names
  the element or attribute exactly as written.
- **Go** — `encoding/xml` resolves prefixes to namespace URIs, so the
  sanitiser records every `xmlns:prefix` declaration it walks into one map
  and reverses it when naming an offender. A prefix redeclared deeper in
  the tree under another name would be named by the last declaration seen;
  only error-message text can differ, never a decision.
- **Why** — the map exists only to reproduce the `nodeName` in the refusal
  messages; the allow-list decisions are made on the resolved namespace URI,
  which the decoder reports exactly.

## 30. The settings list builds the nested map directly (task 101206)

- **PHP** — `SettingsController::index` answers
  `sendResponse(new SettingsCollection($settings), "index success")`.
  `SettingsCollection` (a `ResourceCollection`,
  `api/packages/settings/src/Http/Resources/SettingsCollection.php`) builds
  `data[group][key] = $value->data` in `toArray`, so the response is the
  nested map, not the pagination envelope. An empty collection leaves `$data
  = []`, and `json_encode([])` answers `[]`.
- **Go** — `api-go/settings/handlers.go` `Index` builds the nested map
  (`map[string]map[string]any`) directly and answers it through `compat.OK`
  with the message "index success"; the framework has no `ResourceCollection`
  layer. The empty case answers `json.RawMessage("[]")` so an empty list
  keeps the PHP `[]` shape rather than `{}`. The public config endpoint
  (`ConfigList`) applies the same empty-array special case: PHP's
  `getPublicConfig` answers `undot([])` = `[]` for no public keys.
- **Why** — the task fixes the nested-map shape (not the pagination
  envelope); the empty-array special case keeps the `json_encode([])` shape
  a client could otherwise tell.

## 31. The Swagger operationIds have no OpenAPI layer yet — not yet ported

- **PHP** — `SettingsControllerContract` and `ConfigControllerContract`
  (`api/packages/settings/src/Http/Controllers/Swagger/`) carry `@OA`
  annotations with the operationIds `settings.get`
  (`GET /api/settings`), `settings.by-group.by-key.get`
  (`GET /api/settings/{group}/{key}`) and `config.get`
  (`GET /api/config`).
- **Go** — the port has no OpenAPI layer; the three public routes carry no
  annotations. The operationIds are recorded here for a future OpenAPI task.
- **Why** — there is no OpenAPI layer to annotate yet.

## 32. The list policy's OR check becomes `permissions.RequireAny` (task 101207)

- **PHP** — `SettingsPolicy::list` allows `settings_list` OR
  `settings_list_readonly`
  (`api/packages/settings/src/Policies/SettingsPolicy.php`); the admin index
  and groups routes resolve `SettingsListRequest`, whose `authorize()` runs
  that policy.
- **Go** — `permissions.Require` takes a single permission name, so it cannot
  express the OR on its own (deviation 6 left this open). Task 101207 adds
  `permissions.RequireAny(names ...string)` to the shared permissions package
  (`api-go/permissions/middleware.go`): it lets a request through when the
  user holds at least one of the named permissions and answers the same 403
  (`{"error": "This action is unauthorized."}`) when the user holds none.
  `Require` now delegates to `RequireAny` with one name, so the two share one
  implementation and the 403 body is identical. The admin index and groups
  routes carry `RequireAny(settings_list, settings_list_readonly)`; the show
  route carries `Require(settings_read)` (the view policy, a single name).
- **Why** — the OR is a client-visible behaviour (a user holding only
  `settings_list_readonly` — the tutor role — can list), so the port keeps it
  rather than narrowing the route to one permission. A shared primitive in
  the permissions package is cleaner than an OR middleware copied into the
  settings package, and other packages' policies may OR checks the same way.

## 33. The admin routes register individually, groups first (task 101207)

- **PHP** — `api/packages/settings/src/routes.php` registers
  `Route::get('settings/groups', ...)` before `Route::resource('settings',
  ...)` inside the `api/admin` group, so the groups action matches before the
  resource's `{setting}` parameter would.
- **Go** — `api-go/settings/routes.go` registers the three admin read routes
  individually (`/admin/settings/groups`, `/admin/settings`,
  `/admin/settings/{setting}`), the groups route first, matching the PHP
  order. The routes register individually rather than through
  `routing.Resource` because the two read actions carry different permission
  checks (the list policy on groups and index, the view policy on show), and
  a single `Resource` call carries one middleware set. The Go router answers
  the static segment over the parameter whichever order the routes register
  in (docs/routing.md: "the most specific route, not the first one you
  registered"), so the order is parity, not a requirement.
- **Why** — per-action permissions do not fit one `Resource` registration;
  the individual routes keep the PHP paths, verbs and order.

## 34. The admin Swagger operationIds have no OpenAPI layer yet — not yet ported

- **PHP** — `Admin\Swagger\SettingsControllerContract`
  (`api/packages/settings/src/Http/Controllers/Admin/Swagger/`) carries
  `@OA` annotations with the operationIds `admin.settings.get`
  (`GET /api/admin/settings`), `admin.settings.by-id.get`
  (`GET /api/admin/settings/{id}`), `admin.settings.groups.get`
  (`GET /api/admin/settings/groups`), `admin.settings.post`,
  `admin.settings.by-id.put` and `admin.settings.by-id.delete`.
- **Go** — the port has no OpenAPI layer; the three admin read routes carry
  no annotations. The read operationIds are recorded here for a future
  OpenAPI task; the three write operationIds belong to task 101208.
- **Why** — there is no OpenAPI layer to annotate yet.

## 35. The admin store endpoint answers 201, the PHP sendResponse answers 200 (task 101208)

- **PHP** — `Admin\SettingsController::store` answers
  `sendResponse(new SettingResource($setting), 'Setting saved successfully')`;
  `UlamsBaseController::sendResponse` defaults to HTTP 200, so the PHP store
  answers 200 even though it creates a row.
- **Go** — the task's JSON shape mandates 201 for the create, so `Store`
  answers `compat.OK(...).WithStatus(compat.StatusCreated)`. The update and
  destroy endpoints answer 200, matching the PHP.
- **Why** — the task specifies the 201 create status (the house example's
  create answers 201); the PHP's 200-on-create is an inconsistency the port
  corrects. The update and destroy statuses match the PHP.

## 36. The ThemeSettings and DefaultLanguage hooks fold into the input structs' Rules (task 101208)

- **PHP** — `SettingsCreateRequest` and `SettingsUpdateRequest` attach the
  theme and language rules after the fact, from `withValidator`: the
  `ThemeSettings` and `DefaultLanguage` support classes add rules to the
  `value` field when the group/key is a theme setting or `global.language`.
- **Go** — the framework builds the rules from the bound form, so the hooks
  become helpers (`themeSettingsRules`, `defaultLanguageRules` in
  `api-go/settings/theme.go`) that return the rules they add to the value
  field; the `SettingsCreate` and `SettingsUpdate` `Rules` methods fold them
  in. The update input reads the stored row's group and key when the request
  omits them, the way `SettingsUpdateRequest::withValidator` does.
- **Why** — the framework has no `withValidator` hook; folding the rules into
  the input structs' `Rules` keeps the validation in one place and the hooks'
  behaviour identical.

## 37. The theme preset manifest is embedded; the cross-repo CI check is not ported (task 101208)

- **PHP** — `resources/themes.json` is a generated theme preset manifest (from
  `front/ui/src/theme/presets.ts` via `yarn workspace @ulams/ui theme-manifest`);
  CI fails when it is stale, and `ThemePresetsTest::testTheApiCopyIsTheCatalogueManifest`
  compares it against `front/ui/catalogue/themes.json` across repositories.
- **Go** — `api-go/settings/themes.json` is copied from the PHP manifest and
  embedded with `//go:embed`; `ThemePresets` reads the embedded manifest. The
  cross-repo CI check (comparing against front/ui) is not ported — the Go app
  is a separate build and the manifest is committed. The structural checks
  (preset tokens, lookups) are ported.
- **Why** — the manifest is generated and committed, so embedding it is the
  straightforward counterpart; the cross-repo staleness check belongs to the
  front/ui build, not the Go API.

## 38. ThemePresets for course-builder and policy-lifecycle — not yet ported (task 101208)

- **PHP** — `Ulams\Settings\Support\ThemePresets` is also used by the
  course-builder and policy-lifecycle packages.
- **Go** — those packages are not yet ported. When they are, they will need a
  contracts interface in `api-go/contracts` to read the preset list, since a
  ported package may import only the shared packages. Recorded as "not yet
  ported".
- **Why** — the consuming packages do not exist in the Go port yet.

## 39. The admin write Swagger operationIds have no OpenAPI layer yet — not yet ported (task 101208)

- **PHP** — `Admin\Swagger\SettingsControllerContract` carries `@OA`
  annotations with the operationIds `admin.settings.post`
  (`POST /api/admin/settings`), `admin.settings.by-id.put`
  (`PUT/PATCH /api/admin/settings/{setting}`) and
  `admin.settings.by-id.delete` (`DELETE /api/admin/settings/{setting}`).
- **Go** — the port has no OpenAPI layer; the three admin write routes carry
  no annotations. The operationIds are recorded here for a future OpenAPI
  task (deviation 34 recorded the read ones).
- **Why** — there is no OpenAPI layer to annotate yet.

## 40. The admin config Swagger operationIds have no OpenAPI layer yet — not yet ported (task 101209)

- **PHP** — `Admin\Swagger\ConfigControllerContract`
  (`api/packages/settings/src/Http/Controllers/Admin/Swagger/`) carries
  `@OA` annotations with the operationIds `admin.config.get`
  (`GET /api/admin/config`) and `admin.config.post`
  (`POST /api/admin/config`).
- **Go** — the port has no OpenAPI layer; the two admin config routes carry
  no annotations. The operationIds are recorded here for a future OpenAPI
  task (deviations 31, 34 and 39 recorded the other ones).
- **Why** — there is no OpenAPI layer to annotate yet.

## 41. The admin config handlers carry the Admin prefix (task 101209)

- **PHP** — the controller is `Admin\ConfigController` with the actions
  `list` and `update`.
- **Go** — the handlers are `AdminConfigList` and `AdminConfigUpdate`
  (`api-go/settings/handlers_admin_config.go`): the package's admin
  handlers carry the `Admin` prefix (`AdminGroups`, `AdminIndex`,
  `AdminShow` of task 101207) and the name `Update` is taken by the
  settings update handler of task 101208. The names are not client-visible;
  the routes, verbs, permissions, envelopes and status codes match the PHP.
- **Why** — the Go package is one namespace; the prefix keeps the admin
  config handlers apart from the settings handlers the way the PHP
  controllers are apart.

## 42. The config table is per-tenant — parity, proven by the isolation test (task 101209)

- **PHP** — each tenant database carries its own `config` table with the
  single row id 1 (`ModelsConfig::find(1)`); the admin config update writes
  that row through `storeConfig` when `ulams_settings.use_database` is set.
- **Go** — the same: the settings migration creates the `config` table in
  every tenant database and `saveConfigToDatabase` writes the tenant's row
  id 1 on the tenant's connection. The key registrations are global (the Go
  counterpart of the PHP service providers' boot registrations), so every
  tenant sees the same registered keys; only the values are per-tenant.
- **Why** — this is parity, not a difference; the isolation test
  `TestAdminConfigAreInvisibleAcrossTenants` proves it: a config value set
  on tenant a is invisible to tenant b (the admin config answers the key
  with no value on b, and b's database holds no config row).

## 43. The stored logo's url degrades to the empty string on the local fallback disk (task 101210)

- **PHP** — `Admin\ThemeLogoController::store` answers `$disk->url($path)`,
  and the `Setting` model's `getDataAttribute` answers `$disk->url(...)` for
  the `image` and `file` types. The tenant's disk is the platform's S3 bucket
  (the tenant's `Bucket`), whose `url()` always answers a public URL.
- **Go** — `tenancy.Disk` falls back to a local directory beneath
  `storage/app/tenants/<slug>` when the platform has no S3 configured, and a
  built local disk has no public URL (`disk.URL` answers an error). So both
  the store handler (`ThemeLogoStore` in
  `api-go/settings/handlers_theme_logo.go`) and the `Setting.Data` method
  (`api-go/settings/models.go`) degrade the url to the empty string instead of
  failing the request.
- **Why** — in production the tenant's disk is S3 and `url()` always answers,
  so the port matches the PHP there. The local fallback is the test and
  development disk (the framework's S3 tests need an external MinIO via
  `LARAVEL_TEST_S3_URL` and there is no in-process S3 mock), and a local disk
  has no public URL to answer. Degrading to `""` keeps the request succeeding;
  the ported test asserts the store's `url` and the public setting's `data`
  stay equal (both empty), the way the PHP test asserts they are equal.

## 44. The finfo content check becomes an `http.DetectContentType` sniff (task 101210)

- **PHP** — `ThemeLogoRequest::withValidator`
  (`api/packages/settings/src/Http/Requests/Admin/ThemeLogoRequest.php`)
  reads the uploaded file's MIME type with `finfo` (libmagic) and accepts
  `image/svg+xml`, `text/xml`, `application/xml`, `text/plain` and
  `text/html`, refusing everything else with "The logo must be a PNG or SVG
  file."
- **Go** — `logoSniffTextual` (`api-go/settings/handlers_theme_logo.go`)
  sniffs the content with the standard library's `http.DetectContentType` and
  accepts the `text/*`, `application/xml` and `image/svg+xml` types it
  answers; an empty file is refused (finfo's `inode/x-empty` is not in the
  allow-list). The sanitiser (`Sanitize`) makes the final decision on what the
  text is.
- **Why** — Go carries no finfo/libmagic binding; `http.DetectContentType` is
  the standard-library content sniffer. The two can disagree on an edge case
  (finfo reads magic bytes more thoroughly), but the allow-list decision and
  the refusal message match, and a file that passes the sniff but is not
  really an SVG is refused by `Sanitize` anyway, so the refusal set is the
  same.

## 45. The `throttle:20,1,theme-logo` limiter becomes route middleware (task 101210)

- **PHP** — the POST `api/admin/theme/logo` route carries the
  `throttle:20,1,theme-logo` middleware: the named limiter `theme-logo` is
  defined at the application level (the kernel, not this package) as 20
  requests per minute per user.
- **Go** — `api-go/settings/routes.go` attaches
  `middleware.ThrottlePerMinute(20).WithBucket("theme-logo")` to the route:
  the framework's throttle counts per logged-in user (by user id) or per IP
  for a guest, answers 429 when the limit is exceeded, and the bucket name
  keeps the count separate from every other throttled route — the same
  semantics the named PHP limiter carries. The throttle rides before the
  permission check, the way the PHP route middleware runs before the
  FormRequest's `authorize`.
- **Why** — the Go framework has no named-limiter registry; the middleware
  carries the limit and the bucket inline on the route. The limit (20), the
  window (one minute) and the per-user counting match the PHP limiter; only
  the definition site differs.

The `data` field of the settings responses is computed by the `Setting.Data`
method, not a column or an accessor — deviation 1 above; the handlers
(task 101206, the admin read handlers of task 101207 and the admin write
handlers of task 101208) call it to build the `data` JSON field.
## 46. The whole-file config write answers the registered keys with nil (task 101399)

- **PHP** — `AdministrableConfigService::saveConfigToFiles` publishes an
  unpublished config file from `Config::get($master_key)`: the config
  repository carries every config value, the package `config.php` merges
  included, so the published file holds the master key's registered keys
  with their current values, and a later `storeConfig` rewrites them in
  place.
- **Go** — `configForMasterKey` answers the tenant's repository values plus
  the registered keys the repository does not hold, with nil: the Go
  service's repository only carries the administrable values (the package
  config lives in the providing package's static config), and a published
  file that lacked the registered keys would break the next `storeConfig`'s
  in-place rewrite of them with the missing-key error — which is what the
  auth package's `services.*` and `ulams_auth.*` registrations exposed in
  `TestStoreToFiles` (its temp config dir has no published `services.php`).
- **Why** — answering the registered keys with nil keeps the published file
  complete, the way the PHP `Config::get` does; the values are the tenant's
  (empty) ones, where PHP would answer the package config's defaults. The
  admin write flow re-caches and rewrites the real values right after, so
  the nil only ever lands in a file the next `storeConfig` rewrites.
