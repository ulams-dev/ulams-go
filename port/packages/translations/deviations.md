# Deviations: api-go/translations

Deliberate differences between the Go port (`api-go/translations/`) and the
PHP application's behaviour. Each entry names the PHP behaviour, the Go
behaviour, and why. Written for task 101601 (the data layer); later tasks
append to this file.

## 1. LanguageLineFactory has no Go counterpart

- **PHP** — `Ulams\Translations\Database\Factories\LanguageLineFactory`
  (`api/packages/translations/database/factories/LanguageLineFactory.php`)
  builds language lines with faker slugs as group and key and a two-locale
  text object.
- **Go** — the tests construct `LanguageLine` structs directly.
- **Why** — the Go port has no factory layer; a struct literal is the
  straightforward way to build a row in a test.

## 2. The Spatie base model's $table and $fillable are replaced

- **PHP** — `Ulams\Translations\Models\LanguageLine`
  (`api/packages/translations/src/Models/LanguageLine.php`) extends
  `Spatie\TranslationLoader\LanguageLine`, whose base carries `$table` and
  `$fillable`; the subclass adds the `text`/`public` casts and the factory.
- **Go** — `api-go/translations/models.go` declares `LanguageLine` with an
  explicit `TableName()` returning `language_lines` and the struct fields as
  the column mapping; the casts become the field types (`db.JSON` for text,
  `bool` for public).
- **Why** — the framework maps columns by field name and `TableName()`;
  there is no `$table`/`$fillable` property, and the explicit mapping is the
  house pattern (the example package).

## 3. The text column is a db.JSON of map[string]string, not a generic array

- **PHP** — the model casts `text` to `array`, so any JSON document round-
  trips; the application only ever stores `{locale: translation}` objects
  (the factory and the translation loader write locale-to-string maps).
- **Go** — the `Text` field is `db.JSON[map[string]string]`, the framework
  type that round-trips a JSON document through a `text` column (it encodes
  on write and decodes on read). A document holding a non-string value would
  fail to scan.
- **Why** — the task names the value a map from a locale code to a
  translation string, and every writer in the PHP package writes that shape;
  the narrower type keeps the model honest. If a later task meets a
  non-string value, widen the type to `map[string]any`.

## 4. The public column carries its default through db:",default"

- **PHP** — the migration adds `public` as `boolean ->default(false)`; the
  model casts it to boolean.
- **Go** — the migration adds the same column with the same default, and the
  model tags the field `db:",default"`: an insert that leaves a false value
  out omits the column and gets the database default, the way PHP's
  `->default(false)` does.
- **Why** — the house pattern for a column with a database default
  (`models/user.go` `IsActive`); it keeps the database as the single source
  of the default.

## Parity (not deviations)

- The `group` and `public` columns are SQL-reserved-ish words; the framework
  quotes every identifier the query builder and the schema grammar emit
  (double quotes on Postgres), so both the migration and the queries work
  without a workaround — Laravel quotes the same way.
- The timestamps are nullable, the way Laravel's `timestamps()` and the
  framework's `Timestamps()` both declare them.
- The index on `group` carries the conventional name `language_lines_group_index`,
  the name Laravel's `->index()` gives it.
- The seeder writes the same rows as `TranslationsPermissionSeeder`: six
  permissions, the `admin` and `tutor` roles on the `api` guard, six grants
  to admin and `translation_list_readonly` to tutor, all find-or-create.

## Durable or in-process

The data layer carries no PHP jobs, queued listeners or `afterResponse`
dispatches, so there is nothing to classify in this task. The package's
command (`MergeTranslationsOfPermissionsCommand`) and the translation
loader belong to later tasks.

## Task 101602 (services): deviations

## 5. The repository, criteria and DTO layers collapse into service functions

- **PHP** — `LanguageLineService` delegates to `LanguageLineRepository`,
  which extends the core `BaseRepository`; the list queries are built from
  criteria objects (`OrderCriterion`, `EqualCriterion`, `InCriterion`)
  assembled by `PublicTranslationListCriteriaDto`, and the retrieve endpoint
  answers `Dto\TranslationDto` objects.
- **Go** — `api-go/translations/service.go` holds the queries and writes
  directly over the `LanguageLine` model (`List`, `PublicList`, `Create`,
  `Update`, `Delete`, `Retrieve`); the criteria become plain query-builder
  calls (`WhereEq`, `WhereIn`, `OrderBy`/`OrderByDesc` with the
  `ConstantEnum` defaults) and `TranslationDto` becomes the `Translation`
  struct. There is no separate repository or criteria layer.
- **Why** — the house pattern (`api-go/example/service.go`,
  `api-go/permissions/admin_service.go`): the framework's query builder
  already provides what the criteria classes express, so the extra layers
  would carry no behaviour.

## 6. The `__()` merge is reproduced by the Retrieve resolver

- **PHP** — `TranslationService::retrieve` calls `__($key, $replace)`; the
  `TranslationLoaderManager` merges the converted language files with the
  tenant's database translations via `array_replace_recursive`, so a database
  translation overrides a file translation for the same key.
- **Go** — `Retrieve` reproduces that observable behaviour: it reads the
  converted language files through `compat.Load` (with the `en` fallback the
  way `compat.T` falls back), reads `language_lines` at the resolved locale,
  and lets the database value win. `compat.T` itself still reads only the
  converted language files; there is no framework translation-loader hook.
- **Why** — the Go port has no translation-loader registration step; the
  resolver is the one place that answers translations, so it performs the
  merge itself. Laravel namespace prefixes (`translation::key`) are stripped
  for the file lookup while the answer keeps the original key.

## Durable or in-process (task 101602)

The services carry no PHP jobs, queued listeners or `afterResponse`
dispatches, so there is nothing to classify in this task.

## Task 101603 (admin list and show): deviations

## 7. AcceptLanguage lives in the compat package

- **PHP** — `UlamsTranslationsServiceProvider::boot` pushes
  `TranslateRequest` (`AcceptLanguage` middleware) onto the router, and
  `api/packages/translations/tests/Middleware/AcceptLanguageTest.php` tests
  it.
- **Go** — the middleware is already a global compat middleware
  (`compat/lang_test.go` covers it); the package does not re-port it.
- **Why** — the skill's provider-registration mapping: the provider's boot
  work is either already shared or belongs to another task; re-porting the
  middleware would register it twice.

## 8. A user without translation_read gets 403, not 404, for a missing id

- **PHP** — `ReadLanguageLineRequest::authorize()`
  (`api/packages/translations/src/Http/Requests/ReadLanguageLineRequest.php`)
  runs `LanguageLine::findOrFail($this->route('id'))` before the Gate check,
  so a user without `translation_read` asking for a missing id gets a 404.
- **Go** — `permissions.Require(PermissionRead)` answers 403 before the
  handler loads the row, so the same request answers 403.
- **Why** — the skill's accepted policy-mapping resolution (pages,
  bookmarks_notes): the permission middleware cannot run after a model load;
  the 403-first order is the house pattern.

## 9. LanguageLineAdminResource has no Go resource layer

- **PHP** — `LanguageLineAdminResource`
  (`api/packages/translations/src/Http/Resources/LanguageLineAdminResource.php`)
  reshapes the model into `{id, group, key, text, public, created_at,
  updated_at}`.
- **Go** — the `LanguageLine` model's json tags are exactly those fields, so
  the model is the response; there is no resource struct.
- **Why** — the skill's resource mapping: when the PHP resource copies the
  model's fields without reshaping, the model's json tags are the response.

## Not yet ported

- The `translation-loader.*` and `ulams_translations.*` config keys
  (`api/packages/translations/config/translation-loader.php` and
  `config/config.php`, merged by `UlamsTranslationsServiceProvider`) have no
  Go counterpart yet; task 101606 records how they are replaced.
- The package's command (`MergeTranslationsOfPermissionsCommand`) and the
  public retrieve/list endpoints are later tasks; the admin list and show
  endpoints are ported by task 101603, the remaining admin endpoints
  (store, update, delete) by task 101604, the retrieve and public endpoints
  by task 101605.
- The Swagger annotation interfaces
  (`TranslationAdminApiSwagger`,
  `api/packages/translations/src/Http/Controllers/Swagger/TranslationAdminApiSwagger.php`)
  have no OpenAPI layer in the port; their operationIds, for a future
  OpenAPI task: `admin.translations.get` (GET /api/admin/translations),
  `admin.translations.post` (POST /api/admin/translations),
  `admin.translations.by-id.get` (GET /api/admin/translations/{id}),
  `admin.translations.by-id.put` (PUT /api/admin/translations/{id}),
  `admin.translations.by-id.delete` (DELETE /api/admin/translations/{id}),
  `admin.translations.retrieve.post` (POST /api/admin/translations/retrieve).

## Durable or in-process (task 101603)

The admin list and show endpoints carry no PHP jobs, queued listeners or
`afterResponse` dispatches, so there is nothing to classify in this task.

## Task 101604 (admin create, update and delete): deviations

## 10. A user without the write permission gets 403, not 404, for a missing id

- **PHP** — `UpdateLanguageLineRequest::authorize()` and
  `DeleteLanguageLineRequest::authorize()`
  (`api/packages/translations/src/Http/Requests/UpdateLanguageLineRequest.php`
  and `DeleteLanguageLineRequest.php`) run
  `LanguageLine::findOrFail($this->route('id'))` before the Gate check, so a
  user without the permission asking for a missing id gets a 404.
- **Go** — `permissions.Require(PermissionUpdate)` and
  `permissions.Require(PermissionDelete)` answer 403 before the handler loads
  the row, so the same request answers 403.
- **Why** — the skill's accepted policy-mapping resolution (task 101603's
  entry 8, pages, bookmarks_notes): the permission middleware cannot run
  after a model load; the 403-first order is the house pattern.

## 11. The delete failure path answers the sendError 404 in the handler

- **PHP** — `TranslationAdminApiController::delete` calls
  `LanguageLineService::delete`, which returns the repository result; when it
  is falsy the controller answers `sendError(__('Error while deleting a
  language line'))`, the sendError envelope with the 404 default status.
- **Go** — the `Delete` service reports whether a row was deleted
  (`model.Delete` answers a `*db.NotFoundError` when the row is already
  gone); the `Destroy` handler answers `compat.Error(404, "Error while
  deleting a language line", nil)` when the service reports false. The
  handler loads the row with `model.FromRoute` first, so the false path only
  fires on a row that vanished between the load and the delete.
- **Why** — the task's specified shape; the Go service has no repository
  whose result could be null the way the PHP one can.

## 12. The service's update function is named UpdateLine

- **PHP** — `LanguageLineService::update`.
- **Go** — `translations.UpdateLine` (service.go), not `Update`: the package
  also declares the `Update` HTTP handler, and Go forbids two functions with
  the same name in one package. The example package resolves the same
  collision with the `Note` suffix (`UpdateNote`).
- **Why** — a naming collision, not a behaviour change; the handler merges
  the request's present fields over the row's current values and the service
  writes only the columns that differ, the way the PHP repository writes the
  dirty attributes.

## 13. The update key-uniqueness check reads the request's group

- **PHP** — `UpdateLanguageLineRequest`'s unique rule is
  `unique:language_lines,key,<id>,id,group,<group>` with `<group>` taken from
  `$this->input('group')`; when the request carries no group the rule
  compares against an empty group value, which matches no row, so the check
  passes.
- **Go** — `UpdateLanguageLine.Rules` expresses the same rule with
  `model.Unique[LanguageLine]("key").Where("group", f.Group.Value).Ignore(id)`;
  when the request carries no group, `f.Group.Value` is empty and the check
  passes the same way.
- **Why** — parity, recorded because the check's group source is a request
  input rather than the row's stored group: updating a key without sending
  the group skips the uniqueness check, exactly as PHP does.

## 14. The public field accepts only JSON booleans

- **PHP** — the `public` field's `boolean` rule accepts `true`, `false`, `1`,
  `0`, `"1"`, `"0"`, `"true"`, `"false"`, `"on"`, `"off"`, `"yes"`, `"no"`.
- **Go** — the input struct's `bool`/`validation.Sometimes[bool]` field
  accepts the JSON booleans `true` and `false`; any other JSON value fails
  the request binding before validation runs.
- **Why** — the Go field types enforce the shape (the validation-and-input
  skill); the string spellings PHP accepts are a form-input convenience the
  JSON API clients do not use.

## Durable or in-process (task 101604)

The admin create, update and delete endpoints carry no PHP jobs, queued
listeners or `afterResponse` dispatches, so there is nothing to classify in
this task.

## Task 101605 (retrieve and public list): deviations

## 15. The public list has no Go resource layer; the handler shapes the item

- **PHP** — `LanguageLineResource`
  (`api/packages/translations/src/Http/Resources/LanguageLineResource.php`)
  reshapes the model into `{id, group, key, text}` — no `public` and no
  timestamps, unlike `LanguageLineAdminResource`.
- **Go** — the `LanguageLine` model's json tags carry `public`, `created_at`
  and `updated_at`, so the public list cannot answer the model directly. The
  `PublicIndex` handler maps each row through the unexported
  `publicLanguageLine` response struct (`api-go/translations/handlers.go`),
  which carries exactly `{id, group, key, text}`, both on the paginated path
  (`paginator.Map(LanguageLine.toPublic)`) and on the whole-collection path.
  There is no resource struct per se; the handler owns the shape.
- **Why** — the skill's resource mapping: when the PHP resource drops fields
  the model carries, the port needs a narrower response shape; the handler is
  the one place that builds it. The admin list keeps answering the model
  because its resource copies the model's fields without reshaping
  (entry 9).

## 16. The retrieve endpoint resolves keys through the Retrieve resolver

- **PHP** — `TranslationAdminApiController::translate` calls
  `TranslationService::retrieve($key, $replace)`, which calls `__($key,
  $replace)`; the `TranslationLoaderManager` merges the converted language
  files with the tenant's database translations.
- **Go** — the `Translate` handler calls the `Retrieve` service function
  (task 101602, entry 6), which merges the converted language files
  (`compat.Load`) with the tenant's `language_lines` and lets the database
  win. A Laravel namespace prefix (`translation::`) is stripped for the file
  and database lookup while the answer echoes the original key, and a group
  key answers one `{key, value}` per leaf with the full leaf key.
- **Why** — parity with the PHP `__()` merge; the resolver is the one place
  that answers translations in the Go port (entry 6).

## Not yet ported (task 101605)

- The Swagger annotation interface `TranslationApiSwagger`
  (`api/packages/translations/src/Http/Controllers/Swagger/TranslationApiSwagger.php`,
  90 lines) has no OpenAPI layer in the port; its operationId, for a future
  OpenAPI task: `translations.get` (GET /api/translations). The retrieve
  endpoint's operationId `admin.translations.retrieve.post` is already
  recorded under task 101603's "Not yet ported".

## Durable or in-process (task 101605)

The retrieve and public list endpoints carry no PHP jobs, queued listeners or
`afterResponse` dispatches, so there is nothing to classify in this task.