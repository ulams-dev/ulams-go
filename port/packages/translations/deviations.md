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

## Not yet ported

- The `translation-loader.*` and `ulams_translations.*` config keys
  (`api/packages/translations/config/translation-loader.php` and
  `config/config.php`, merged by `UlamsTranslationsServiceProvider`) have no
  Go counterpart yet; task 101606 records how they are replaced.
- The package's routes, handlers and command are later tasks; the service
  layer is ported by task 101602.