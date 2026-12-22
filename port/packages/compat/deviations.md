# Deviations: api-go/compat

Deliberate differences between the Go port (`api-go/compat/`) and the PHP
application's behaviour. Each entry names the PHP behaviour, the Go
behaviour, and why. Written for task 000090 (the compat helpers); later
tasks append to this file.

## 1. The locale also comes from Accept-Language

- **PHP** — `Ulams\Translations\Http\Middleware\AcceptLanguage`
  (`api/packages/translations/src/Http/Middleware/AcceptLanguage.php`) reads
  one header: `App::setLocale($request->header('X-Locale',
  Config::get('app.locale')))`. `Accept-Language` is never consulted for the
  locale (only for the `Vary` header of the public catalogue cache).
- **Go** — `compat.AcceptLanguage` reads `X-Locale` first (as PHP does), then
  negotiates the best match in `Accept-Language`, then falls back to the
  default locale.
- **Why** — the port task asks for the locale to come from the
  `Accept-Language` header. The negotiation keeps the header's quality values
  and matches a tag's base language ("pl-PL" matches the "pl" files), the way
  Laravel's `getPreferredLanguage` does. `X-Locale` still wins, so a client
  that sets it gets exactly the PHP behaviour.

## 2. The X-Locale value is sanitised

- **PHP** — the header value goes to `App::setLocale` untouched; a value like
  `../../etc/passwd` would reach the language-file path as written.
- **Go** — `sanitizeLocale` keeps only `[a-zA-Z0-9-_]`, so the value can never
  escape the language directory when it names a file.
- **Why** — the Go `compat.T` builds a file path from the locale
  (`langDir/<locale>.json`); the sanitisation is the path-traversal guard. A
  sanitised value that names no file simply falls back to the default locale.

## 3. Namespaced translations become plain keys

- **PHP** — packages register their language directories under a namespace
  (`$this->loadTranslationsFrom(__DIR__.'/../resources/lang', 'cart')`), and
  the keys are reachable as `namespace::group.key`. One call site uses the
  namespaced form: `Ulams\LearnerInsights\Scoring\Reason::message` calls
  `trans('learner-insights::' . $this->messageKey, ...)`.
- **Go** — `lang:convert` merges every language directory into one flat map
  per locale, keyed `group.key`; the `namespace::` form is not produced. The
  ported learner-insights package reads `insights.<key>` instead of
  `learner-insights::insights.<key>`.
- **Why** — no other call site uses the namespaced form (the only other
  `namespace::` reader is the `translations:merge-permissions` command, which
  merges the packages' `permissions` groups into the app's `permissions`
  group — exactly what the flat merge produces). Within one locale the group
  files hold no colliding keys (the 28 `permissions.php` files share no key),
  so the flat merge answers the same lines as PHP for every key the
  application actually reads.

## 4. Database translations are not ported

- **PHP** — `Ulams\Translations\Translations\TranslationLoaderManager` merges
  the spatie `language_lines` database rows over the file translations for
  every lookup (`array_replace_recursive($fileTranslations,
  $loaderTranslations)`), so an admin can override a line at runtime.
- **Go** — `compat.T` reads the converted language files only.
- **Why** — the task scopes `compat.T` to the PHP language files. The database
  loader belongs to the translations package port, which will layer it over
  `compat.T`'s file lookup.

## 5. The validation envelope carries the given strings

- **PHP** — `App\Exceptions\Handler::invalidJson` translates the exception
  message with `__()` and renames every field through
  `validation.attributes.<key>` before answering the 422 body.
- **Go** — `compat.Error` answers `{"message": ..., "errors": {field:
  [messages]}}` with the strings it is given; the framework's `web.Fail`
  answers the same shape for a failed `r.Validate[T]()`.
- **Why** — the shape is what the task pins. Translating the message and the
  field names stays the caller's job: a ported package that needs the PHP
  renaming passes the translated strings, and the `validation.attributes`
  lines are in the converted language files for it to read.

## 6. The query helpers fall back silently; the FormRequests answer 422

- **PHP** — endpoints whose FormRequest validates `per_page`, `order_by` or
  `order` (with `Rule::in([...])` and friends) answer 422 for a value outside
  the bounds; the endpoints without a FormRequest read
  `$request->get('per_page') ?? ConstantEnum::PER_PAGE` and fall back.
- **Go** — `compat.PerPage`, `compat.Page` and `compat.Order` always fall back
  to the defaults; they never reject.
- **Why** — the helpers are the unvalidated pattern. An endpoint whose PHP
  FormRequest validates the parameter keeps that validation in its input
  struct (`rule.In(...)`, `rule.IntegerBetween(...)`), and `web.Fail` answers
  the 422 the way the PHP exception handler does.

## Parity (not deviations)

These were checked and match the PHP application:

- The `sendResponse` body `{"success": <2xx>, "message": ..., "data": ...}`
  with the `data` key left out for null (`UlamsBaseController::sendResponse`).
- The `sendError` body through the same formula (`sendError` calls
  `sendResponse(null, ...)`).
- The `sendResponseWithMeta` body `{"success", "data", "meta", "message"}` and
  the `meta` keys of `LengthAwarePaginator::toArray` once its `data` key is
  removed, including the navigation-link shapes (`linkCollection`) and the
  `pagination.previous` / `pagination.next` labels.
- The Laravel 422 validation body `{"message": ..., "errors": {field:
  [messages]}}` (`Handler::invalidJson`).
- The soft-delete behaviour of Eloquent's `SoftDeletes` trait: `deleted_at`
  stamps and clears, the global scope excludes trashed rows, `onlyTrashed` and
  `withTrashed` scope the query.
- The locale region stripping: `TranslationLoaderManager::load` reads
  `Str::before($locale, '-')`, so "pl-PL" reads the "pl" files; `compat.T`
  strips the region the same way.
- The fallback locale "en" (`config/app.php` `fallback_locale`) and the
  default locale "en" (`app.locale`); a key no file holds returns the key
  itself with the replacements applied.
- The `:name`, `:Name` and `:NAME` placeholder variants of
  `Translator::makeReplacements`.
- The `per_page` default of 15 (`Ulams\Core`'s and the translations package's
  `ConstantEnum::PER_PAGE`) and the paginator's page resolution (page 1 when
  the parameter is missing, empty, not a number or below 1).
- The converter covers every PHP language file: all 79 files under
  `api/resources/lang` and `api/packages/*/resources/lang` parse, including
  the `Enum::CONST` keys, the comments and the nested arrays; nothing is left
  unparseable. The `en-US` folder (laravel-scorm) converts too, though the PHP
  loader never reads it — the region stripping makes "en-US" read the "en"
  files.

## Not yet ported (later tasks)

- The database translation loader (deviation 4), with the translations
  package.

The morph alias mapping the mapping table row "Morph maps / morph aliases"
names (PHP stores aliases like `topic` and `course` in `*_type` columns) is
ported — in the `core` package (`api-go/core/morph.go`), not in `compat`:
packages register their aliases with `core.Register` during
`Package.Register` and read and write through `core.Canonical` and
`core.ClassOf` (see `port/LARAVEL-GO-NOTES.md` section 13).