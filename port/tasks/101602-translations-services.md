needs: 101601
gate: port/gates/go.sh translations
mode: yolo
commit: feat(translations): port the language line and translation services
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the services of the `translations` package: the queries and writes
behind the handlers. The PHP package keeps a repository behind a service
(`LanguageLineService` → `LanguageLineRepository` → core `BaseRepository`);
the Go port collapses those layers into service functions over the
`LanguageLine` model, the way `api-go/example/service.go` does. This task
also ports `TranslationService.retrieve` and the translation-resolution
helper the retrieve endpoint and the loader tests need.

## PHP to read (line counts verified with `wc -l`)

- `api/packages/translations/src/Services/LanguageLineService.php` (65)
- `api/packages/translations/src/Services/TranslationService.php` (26)
- `api/packages/translations/src/Services/Contracts/LanguageLineServiceContract.php` (20)
- `api/packages/translations/src/Services/Contracts/TranslationServiceContract.php` (7)
- `api/packages/translations/src/Repositories/LanguageLineRepository.php` (38)
- `api/packages/translations/src/Repositories/Contracts/LanguageLineRepositoryContract.php` (9)
- `api/packages/translations/src/Repositories/Criteria/OrderCriterion.php` (13)
- `api/packages/translations/src/Dto/PublicTranslationListCriteriaDto.php` (38)
- `api/packages/translations/src/Dto/TranslationDto.php` (14)
- `api/packages/translations/src/Enum/ConstantEnum.php` (10)

About 240 lines in total. `TranslationsPermissionsEnum` (15) was read in
task 101601; its six permission-name constants live in `package.go`.

## Constants

`ConstantEnum`: `PER_PAGE = 15`, `DEFAULT_SORT = "created_at"`,
`DEFAULT_SORT_DIRECTION = "desc"`. Define them as Go constants in the
package.

## Go files to create

- `api-go/translations/service.go` — the service functions below.
- `api-go/translations/service_test.go` — the tests below.

## Service functions

Every function takes the `context.Context` the caller carries, so its queries
run on the tenant's database (the service never chooses a connection). The
PHP repository's `$fieldSearchable = ['group', 'key', 'public']` and its
`allQuery` apply the search as **exact** `where` matches on those three
columns (core `BaseRepository::allQuery`, verified); the Go service applies
the same exact matches.

- `List(ctx, search, orderBy, order)` — the admin list query. Applies the
  exact-match search filters on `group`, `key` and `public` for the search
  keys present, then the order criterion (`orderBy`/`order`, defaulting to
  `created_at` desc). Returns a `*model.Builder[LanguageLine]` the handler
  paginates or drains. The PHP `getList` returns a builder; mirror that.
- `PublicList(ctx, key, group, orderBy, order, perPage)` — the public list
  query: `where public = true`, plus an optional `whereIn` on `key` and on
  `group` when those query params are present, plus the order criterion
  (default `created_at` desc). This is the
  `PublicTranslationListCriteriaDto` port: `OrderCriterion` +
  `EqualCriterion('public', true)` + optional `InCriterion('key')` +
  optional `InCriterion('group')`. Returns a builder; the handler paginates
  when `perPage > 0` and drains when `perPage <= 0`.
- `Create(ctx, data)` — create a language line from the validated input
  (`group`, `key`, `text`, `public`); `model.Create`.
- `Update(ctx, line, data)` — update the given line's columns; `model.Update`
  writes only the changed columns and stamps `updated_at`.
- `Delete(ctx, line)` — remove the line; returns whether a row was deleted.
- `Retrieve(ctx, key, replace)` — the `TranslationService.retrieve` port
  (below).

Define a `Translation` struct (`Key`, `Value` strings, `json:"key"` /
`json:"value"`) for the retrieve result; it is the `TranslationDto` port and
the `RetrieveTranslationResource` shape.

## The translation resolver (Retrieve)

`Retrieve(ctx, key, replace)` is the Go counterpart of
`TranslationService.retrieve` calling `__($key, $replace)`, which the
`TranslationLoaderManager` resolves by merging file and database
translations. Reproduce the observable behaviour:

- Resolve `key` through the translation system. A key may carry a Laravel
  namespace prefix (`translation::permissions.translation_list`); the
  converted language files hold the flat key (`permissions.translation_list`),
  so strip a leading `namespace::` before the lookup and keep the original
  string for the response.
- Database translations: query `language_lines` for the group/key the key
  names and read `text[locale]` for the locale `compat.Locale(ctx)` returns
  (region stripped, `pl-PL` → `pl`, as compat does).
- File translations: `compat.T(ctx, flatKey, replace)` for an exact key; for
  a key that names a group rather than a line, enumerate the language-file
  keys under that prefix (`compat.LangDir()` gives the directory; read the
  locale's JSON and keep the keys with the prefix).
- Database translations override file translations, the way
  `array_replace_recursive` does in `TranslationLoaderManager::load`.
- If the key resolves to one string, answer one `Translation{Key: key,
  Value: line}`. If it names a group holding several lines, answer one
  `Translation` per leaf, each `Key` the full leaf key and `Value` its line,
  the way `Arr::dot` + the `array_map` in `TranslationService.retrieve` do.
- Apply `replace` to the `:name` placeholders the way compat does.

This resolver is also what the loader tests in task 101606 exercise; keep it
a callable function, not something only the handler can reach.

## Tests (service_test.go)

The PHP package has no service-level PHPUnit tests (the services are
exercised through the API tests); write Go tests that prove the service
functions, copying the setup helpers from `api-go/example/helpers_test.go`
and running queries inside `tenancy.Run(client.Context(), tenant, ...)`:

- `List` filters by `group`, `key` and `public` with exact matches and
  orders by the given column/direction; an empty search returns every line.
- `PublicList` returns only `public = true` lines, honours the `key` and
  `group` filters, and defaults to `created_at` desc.
- `Create` / `Update` / `Delete` round-trip a language line.
- `Retrieve` resolves a full file key to one `Translation`, resolves a group
  key to one `Translation` per leaf, and prefers a database translation over
  a file translation for the same key.

## Deviations to record (append to port/packages/translations/deviations.md)

- The PHP repository/criteria/DTO layers (`LanguageLineRepository`,
  `OrderCriterion`, `PublicTranslationListCriteriaDto`, `TranslationDto`)
  collapse into service functions and a `Translation` struct; there is no
  separate repository or criteria layer in Go.
- The `__()` merge that `TranslationLoaderManager` performs is reproduced by
  the `Retrieve` resolver rather than by a framework translation-loader hook;
  `compat.T` itself still reads only the converted language files.