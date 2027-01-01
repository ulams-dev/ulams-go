# Inventory: `api/packages/translations`

## Summary

The `translations` package provides a database-backed translation system for the ULAMS API. It stores translation strings in a `language_lines` table (columns: `group`, `key`, `text` as JSON, `public` boolean flag) and exposes them through REST endpoints: an admin CRUD surface (`/api/admin/translations`) and a public read-only list (`/api/translations`). It integrates with `spatie/laravel-translation-loader` to load translations from the database at runtime, overriding Laravel's default file-based translation loader via a custom `TranslationLoaderManager`. An artisan command `translations:merge-permissions` merges permission translation strings from all registered package namespaces into per-language PHP files. The package defines six permissions (`translation_list`, `translation_create`, `translation_read`, `translation_update`, `translation_delete`, `translation_list_readonly`) and assigns them to admin and tutor roles via a seeder.

Source lines: ~1380 (including 419 lines of Swagger annotation interfaces).
Test lines: ~772 across 11 test files plus a shared `TestCase.php`.

## Routes

| Method | Path | Controller@Method | Middleware | Permission or policy checked |
|--------|------|-------------------|------------|------------------------------|
| GET | `api/admin/translations` | `TranslationAdminApiController@index` | `auth:api` | `Gate::allows('list', LanguageLine::class)` → `LanguageLinePolicy@list` (permissions `translation_list` or `translation_list_readonly`) |
| POST | `api/admin/translations` | `TranslationAdminApiController@store` | `auth:api` | `Gate::allows('create', LanguageLine::class)` → `LanguageLinePolicy@create` (permission `translation_create`) |
| PUT | `api/admin/translations/{id}` | `TranslationAdminApiController@update` | `auth:api` | `Gate::allows('update', $languageLine)` → `LanguageLinePolicy@update` (permission `translation_update`) |
| GET | `api/admin/translations/{id}` | `TranslationAdminApiController@show` | `auth:api` | `Gate::allows('read', $languageLine)` → `LanguageLinePolicy@read` (permission `translation_read`) |
| DELETE | `api/admin/translations/{id}` | `TranslationAdminApiController@delete` | `auth:api` | `Gate::allows('delete', $languageLine)` → `LanguageLinePolicy@delete` (permission `translation_delete`) |
| POST | `api/admin/translations/retrieve` | `TranslationAdminApiController@translate` | `auth:api` | No explicit policy check in `RetrieveTranslationRequest` (authorize defaults to true) |
| GET | `api/translations` | `TranslationApiController@index` | none (public) | `PublicListLanguageLineRequest@authorize()` returns `true` |

Route definitions: `src/routes.php` lines 8–18. The admin group uses middleware `['auth:api']` and prefix `api/admin/translations`. The public group has no middleware and prefix `api/translations`.

## Models

### `LanguageLine` (`src/Models/LanguageLine.php`, 22 lines)

- **Table:** `language_lines` (from migration; the base class `Spatie\TranslationLoader\LanguageLine` is in vendor and not read — it likely sets `$table` and `$fillable`).
- **Extends:** `Spatie\TranslationLoader\LanguageLine` (vendor, `spatie/laravel-translation-loader` ^2.7).
- **Traits:** `HasFactory` (Laravel Eloquent).
- **Casts:** `text` => `array`, `public` => `boolean`.
- **Soft deletes:** none.
- **Scopes:** none defined in this package.
- **Observers:** none.
- **Relations:** none defined in this package. The base Spatie model may define relations (unknown — vendor not read).
- **Factory:** `LanguageLineFactory` (`database/factories/LanguageLineFactory.php`, 21 lines) — generates `group` (slug), `key` (slug), `text` (array with `en` and `pl` keys), `public` (boolean).

**Columns (from migrations):**

| Column | Type | Notes |
|--------|------|-------|
| `id` | `bigIncrements` | Primary key |
| `group` | `string` | Indexed |
| `key` | `string` | |
| `text` | `text` | Stored as JSON, cast to array |
| `created_at` | `timestamp` | From `$table->timestamps()` |
| `updated_at` | `timestamp` | From `$table->timestamps()` |
| `public` | `boolean` | Default `false`, added by second migration |

## Migrations

1. `database/migrations/2022_06_20_182151_create_language_lines_table.php` (24 lines): Creates table `language_lines` with columns `id` (bigIncrements), `group` (string, indexed), `key` (string), `text` (text), `timestamps`.
2. `database/migrations/2022_07_22_081643_add_public_column_to_language_lines_table.php` (22 lines): Adds column `public` (boolean, default `false`) to `language_lines`.

## Services

### `LanguageLineService` (`src/Services/LanguageLineService.php`, 65 lines)

Implements `LanguageLineServiceContract` (`src/Services/Contracts/LanguageLineServiceContract.php`, 20 lines).

| Method | Description |
|--------|-------------|
| `getList(OrderDto $orderDto, array $search = []): Builder` | Returns an Eloquent builder with search filters and order criteria applied. |
| `getPublicLanguageLinesPaginatedList(PublicTranslationListCriteriaDto $searchDto, $perPage = 15): LengthAwarePaginator\|Collection` | Returns a paginated (or full) list of public language lines. |
| `create(array $data): LanguageLine` | Creates a new language line via the repository. |
| `update(LanguageLine $languageLine, array $data): LanguageLine` | Updates an existing language line via the repository. |
| `delete(LanguageLine $languageLine): bool` | Deletes a language line via the repository. |

### `TranslationService` (`src/Services/TranslationService.php`, 26 lines)

Implements `TranslationServiceContract` (`src/Services/Contracts/TranslationServiceContract.php`, 7 lines).

| Method | Description |
|--------|-------------|
| `retrieve(string $key, array $replace): array` | Retrieves translation(s) by key using Laravel's `__()` helper. If the result is a string, returns one `TranslationDto`. If it is an array, flattens it with `Arr::dot` and returns one `TranslationDto` per leaf key. |

### `LanguageLineRepository` (`src/Repositories/LanguageLineRepository.php`, 38 lines)

Extends `Ulams\Core\Repositories\BaseRepository`, implements `LanguageLineRepositoryContract` (`src/Repositories/Contracts/LanguageLineRepositoryContract.php`, 9 lines).

| Method | Description |
|--------|-------------|
| `getFieldsSearchable(): array` | Returns `['group', 'key', 'public']`. |
| `model(): string` | Returns `LanguageLine::class`. |
| `allQueryBuilder(array $search = [], array $criteria = []): Builder` | Builds a query with search filters and criteria applied. |

### `TranslationLoaderManager` (`src/Translations/TranslationLoaderManager.php`, 38 lines)

Extends `Spatie\TranslationLoader\TranslationLoaderManager` (vendor).

| Method | Description |
|--------|-------------|
| `load($locale, $group, $namespace = null): array` | Overrides the parent to strip the locale variant (e.g. `pl-PL` → `pl`) for file lookup, then merges DB translations from the translation loader. Falls back gracefully if the `language_lines` table does not exist (catches `QueryException`). |

### DTOs

- `PublicTranslationListCriteriaDto` (`src/Dto/PublicTranslationListCriteriaDto.php`, 38 lines): Extends `Ulams\Core\Dtos\CriteriaDto`, implements `DtoContract` and `InstantiateFromRequest`. Builds criteria: `OrderCriterion` (default `created_at` desc), `EqualCriterion('public', true)`, optional `InCriterion` for `key` and `group`.
- `TranslationDto` (`src/Dto/TranslationDto.php`, 14 lines): Simple DTO with public `$key` and `$value` string properties.

### Criteria

- `OrderCriterion` (`src/Repositories/Criteria/OrderCriterion.php`, 13 lines): Extends `Ulams\Core\Repositories\Criteria\Criterion`. Applies `$query->orderBy($this->key, $this->value)`.

### Enums

- `ConstantEnum` (`src/Enum/ConstantEnum.php`, 10 lines): `PER_PAGE = 15`, `DEFAULT_SORT = 'created_at'`, `DEFAULT_SORT_DIRECTION = 'desc'`.
- `TranslationsPermissionsEnum` (`src/Enum/TranslationsPermissionsEnum.php`, 15 lines): Extends `Ulams\Core\Enums\BasicEnum`. Defines six permission constants (see Config section).

## Events, listeners, jobs, commands, schedule

**Events:** None dispatched or listened to in this package.

**Listeners:** None.

**Jobs:** None.

**Scheduled tasks:** None.

**Artisan commands:**

| Command | Class | Durable or in-process | Reason |
|---------|-------|-----------------------|--------|
| `translations:merge-permissions` | `MergeTranslationsOfPermissionsCommand` (`src/Console/Command/MergeTranslationsOfPermissionsCommand.php`, 90 lines) | In-process | Synchronous artisan command; reads translation files from all registered namespaces, merges permission keys, and writes per-language PHP files. No queue, no `ShouldQueue`, no `afterResponse`. |

**Queued listeners / `afterResponse` dispatches:** None. The "durable or in-process" column applies only to jobs, `ShouldQueue` listeners, and `afterResponse` dispatches; this package has none of those.

## Cross-package dependencies

### Dependencies of THIS package

| Other package | Classes used | For what | Use type |
|---------------|-------------|----------|----------|
| `core` | `UlamsBaseController` | Base controller for both admin and public controllers | Hard call (extends) |
| `core` | `BaseRepository` | Base repository for `LanguageLineRepository` | Hard call (extends) |
| `core` | `OrderDto` | Order/pagination DTO used in `getList` and admin index | Hard call (uses) |
| `core` | `CriteriaDto` | Base DTO for `PublicTranslationListCriteriaDto` | Hard call (extends) |
| `core` | `Criterion` | Base criteria class for `OrderCriterion` | Hard call (extends) |
| `core` | `EqualCriterion` | Equal filter criterion in `PublicTranslationListCriteriaDto` | Hard call (uses) |
| `core` | `InCriterion` | In filter criterion in `PublicTranslationListCriteriaDto` | Hard call (uses) |
| `core` | `BasicEnum` | Base enum class for `TranslationsPermissionsEnum` | Hard call (extends) |
| `core` | `UserRole` | Role constants `ADMIN`, `TUTOR` in `TranslationsPermissionSeeder` | Hard call (uses) |
| `core` | `DtoContract`, `InstantiateFromRequest` | Interfaces for DTOs | Type hint |
| `core` | `BaseRepositoryContract`, `UserableRepositoryContract` | Implemented by `BaseRepository` (transitive) | Type hint |
| `auth` | `User` (`Ulams\Auth\Models\User`) | Type hint in `LanguageLinePolicy` methods | Type hint |
| (spatie) | `TranslationLoader\LanguageLine` | Base model for `LanguageLine` | Hard call (extends) |
| (spatie) | `TranslationLoader\TranslationLoaderManager` | Base manager for `TranslationLoaderManager` | Hard call (extends) |
| (spatie) | `TranslationLoader\TranslationServiceProvider` | Registered in `UlamsTranslationsServiceProvider@register()` | Hard call (registers) |
| (spatie) | `TranslationLoader\TranslationLoaders\Db` | Referenced in `config/translation-loader.php` | Config reference |
| (spatie) | `Permission\Models\Permission`, `Permission\Models\Role` | Used in `TranslationsPermissionSeeder` | Hard call (uses) |

### Packages that use THIS package

| Package | File | Classes used | For what | Use type |
|---------|------|-------------|----------|----------|
| (app-level) | `api/database/seeds/PermissionsSeeder.php` lines 55, 103 | `TranslationsPermissionSeeder` | Calls the seeder to create translation permissions and assign roles | Hard call |
| (app config) | `api/config/app.php` line 245 | `UlamsTranslationsServiceProvider` | Registers the service provider | Hard call (registers) |

No other `api/packages/<name>` package imports `Ulams\Translations\*` classes.

## Third-party libraries

| Library | Version constraint | Used for |
|---------|-------------------|----------|
| `spatie/laravel-translation-loader` | ^2.7 | Base `LanguageLine` model, `TranslationLoaderManager`, `TranslationServiceProvider`, `TranslationLoaders\Db` loader. Provides the DB-backed translation loading mechanism. |
| `spatie/laravel-permission` | ^6.3 | `Permission` and `Role` models used in `TranslationsPermissionSeeder` to create and assign permissions. |
| `laravel/passport` | (via `api/composer.json`) | `auth:api` middleware guard on admin routes; `Passport::useClientModel` in tests. |

## Config, settings, permissions, translations

### Config keys

- `ulams_translations.lang_path` — resource path for language files (default `resource_path('lang')`).
- `ulams_translations.permission_translation_file_name` — file name for merged permission translations (default `'permissions'`).
- `ulams_translations.languages` — array of language codes (default `['en', 'pl']`).
- `translation-loader.translation_loaders` — array of loader classes (default `[Spatie\TranslationLoader\TranslationLoaders\Db::class]`).
- `translation-loader.model` — model class for the DB loader (default `Ulams\Translations\Models\LanguageLine::class`).
- `translation-loader.translation_manager` — translation manager class (default `Ulams\Translations\Translations\TranslationLoaderManager::class`).

Config files: `config/config.php` (7 lines), `config/translation-loader.php` (23 lines). Both are merged into the app config by `UlamsTranslationsServiceProvider@boot()` and publishable under the `ulams_translations` tag.

### Permissions

Defined in `TranslationsPermissionsEnum` (`src/Enum/TranslationsPermissionsEnum.php`):

| Constant | Value |
|----------|-------|
| `TRANSLATION_LIST` | `translation_list` |
| `TRANSLATION_CREATE` | `translation_create` |
| `TRANSLATION_READ` | `translation_read` |
| `TRANSLATION_UPDATE` | `translation_update` |
| `TRANSLATION_DELETE` | `translation_delete` |
| `TRANSLATION_LIST_READONLY` | `translation_list_readonly` |

Assigned by `TranslationsPermissionSeeder` (`database/seeders/TranslationsPermissionSeeder.php`, 24 lines): all six permissions go to the `admin` role; `translation_list_readonly` goes to the `tutor` role. Permissions are created in the `api` guard.

### Language files

- `resources/lang/en/permissions.php` (12 lines): English labels for the six permissions.
- `resources/lang/pl/permissions.php` (12 lines): Polish labels for the six permissions.

Loaded via `$this->loadTranslationsFrom(__DIR__ . '/../resources/lang', 'translation')` in the service provider, making them available under the `translation::` namespace.

## Tests

| Test file | Lines | Test methods | Coverage | External services |
|-----------|-------|-------------|----------|-------------------|
| `tests/TestCase.php` | 72 | 0 (base class) | Shared setup: seeds `TranslationsPermissionSeeder`, registers providers (`UlamsAuthServiceProvider`, `UlamsTranslationsServiceProvider`, `TranslationServiceProvider`), sets Passport client model, configures `auth.providers.users.model`. Helper assertions: `assertApiResponse`, `assertApiSuccess`, `assertModelData`. | Database (via `DatabaseTransactions`) |
| `tests/Api/LanguageLineCreateApiTest.php` | 67 | 4 | Unauthorized, required validation, group+key uniqueness, successful create | Database |
| `tests/Api/LanguageLineDeleteApiTest.php` | 59 | 3 | Unauthorized, successful delete, not-found (404) | Database |
| `tests/Api/LanguageLineListApiTest.php` | 146 | 7 | Unauthorized, list, readonly list, list all, filter by group/key, filter by public field, order by public field | Database |
| `tests/Api/LanguageLinePublicListApiTest.php` | 126 | 7 | Public list only returns public lines, empty list, cannot filter by public, filter by group, filter by key, filter by multiple keys, filter by key only | Database |
| `tests/Api/LanguageLineShowApiTest.php` | 47 | 2 | Unauthorized, successful show | Database |
| `tests/Api/LanguageLineUpdateApiTest.php` | 54 | 2 | Unauthorized, successful update | Database |
| `tests/Api/RetrieveTranslationApiTest.php` | 53 | 3 | Unauthorized, retrieve by full key, retrieve by partial key (returns multiple) | Database |
| `tests/Command/MergeTranslationsOfPermissionsCommandTest.php` | 28 | 1 | Command creates per-language permission files with all permission keys | Database, filesystem |
| `tests/Middleware/AcceptLanguageTest.php` | 29 | 1 | `X-Locale` header sets the application locale | Database |
| `tests/TranslationLoader/TranslationLoaderTest.php` | 38 | 1 | DB translation loader resolves `validation.attributes.last_name` in `en` and `pl` | Database |
| `tests/TranslationManager/TranslationManagerTest.php` | 53 | 1 | `TranslationLoaderManager` merges file and DB translations, handles `pl-PL` locale variant, validates with DB translations | Database, filesystem |

All tests require a running database (Postgres per `AGENTS.md`). No external HTTP services, queues, or caches are needed. The command and translation-manager tests also use the filesystem.

## Proposed task split

Base number: `1016` (from `port/tasks/101600-plan-translations.md`). Go package: `translations` under `api-go/translations/`.

### Task 101601 — migrations+models

**Files (113 lines):**
- `database/migrations/2022_06_20_182151_create_language_lines_table.php` (24)
- `database/migrations/2022_07_22_081643_add_public_column_to_language_lines_table.php` (22)
- `src/Models/LanguageLine.php` (22)
- `database/factories/LanguageLineFactory.php` (21)
- `database/seeders/TranslationsPermissionSeeder.php` (24)

**Go files to create:** `api-go/translations/models/language_line.go`, `api-go/translations/database/migrations/`, `api-go/translations/database/seeders/`.

**Tables:** `language_lines` (id, group, key, text, public, created_at, updated_at).

**Depends on:** `core` (for `UserRole` enum in seeder), `permissions` (Spatie Permission/Role models).

**Tests:** None specific; factory and seeder are exercised by handler tests in later tasks.

### Task 101602 — services

**Files (255 lines):**
- `src/Services/LanguageLineService.php` (65)
- `src/Services/TranslationService.php` (26)
- `src/Services/Contracts/LanguageLineServiceContract.php` (20)
- `src/Services/Contracts/TranslationServiceContract.php` (7)
- `src/Repositories/LanguageLineRepository.php` (38)
- `src/Repositories/Contracts/LanguageLineRepositoryContract.php` (9)
- `src/Repositories/Criteria/OrderCriterion.php` (13)
- `src/Dto/PublicTranslationListCriteriaDto.php` (38)
- `src/Dto/TranslationDto.php` (14)
- `src/Enum/ConstantEnum.php` (10)
- `src/Enum/TranslationsPermissionsEnum.php` (15)

**Go files to create:** `api-go/translations/services/`, `api-go/translations/repositories/`, `api-go/translations/dtos/`, `api-go/translations/enums/`.

**Depends on:** Task 101601 (models).

**Tests:** None specific; services are exercised by handler tests.

### Task 101603 — handlers+routes (admin CRUD: index, store, show, update)

**Files (402 lines src + 415 lines tests = 817 lines):**
- `src/Http/Controllers/TranslationAdminApiController.php` (93)
- `src/Http/Requests/CreateLanguageLineRequest.php` (26)
- `src/Http/Requests/ListLanguageLineRequest.php` (20)
- `src/Http/Requests/ReadLanguageLineRequest.php` (25)
- `src/Http/Requests/UpdateLanguageLineRequest.php` (48)
- `src/Http/Resources/LanguageLineAdminResource.php` (21)
- `src/Policies/LanguageLinePolicy.php` (39)
- `src/Providers/AuthServiceProvider.php` (19)
- `src/Http/Middleware/AcceptLanguage.php` (17)
- `src/UlamsTranslationsServiceProvider.php` (66)
- `src/routes.php` (18)
- `tests/TestCase.php` (72)
- `tests/Api/LanguageLineListApiTest.php` (146)
- `tests/Api/LanguageLineShowApiTest.php` (47)
- `tests/Api/LanguageLineCreateApiTest.php` (67)
- `tests/Api/LanguageLineUpdateApiTest.php` (54)
- `tests/Middleware/AcceptLanguageTest.php` (29)

**Routes (4):** GET/POST `api/admin/translations`, GET/PUT `api/admin/translations/{id}`.

**JSON shapes:**
- Admin list response: `{ success: true, data: [{ id, group, key, text, public, created_at, updated_at }], message }`.
- Admin show/store/update response: `{ success: true, data: { id, group, key, text, public, created_at, updated_at }, message }`.
- Create/update request body: `{ group: string, key: string, text: { locale: string }, public?: boolean }`.

**Depends on:** Tasks 101601, 101602.

**Note:** `routes.php` defines all 7 routes; this task implements 4 handlers. The remaining 3 are implemented in task 101604. The `UlamsTranslationsServiceProvider` registers the middleware, routes, migrations, config, and commands; this task ports the provider registration.

### Task 101604 — handlers+routes (admin delete, translate + public index)

**Files (164 lines src + 238 lines tests = 402 lines):**
- `src/Http/Controllers/TranslationApiController.php` (33)
- `src/Http/Requests/DeleteLanguageLineRequest.php` (25)
- `src/Http/Requests/RetrieveTranslationRequest.php` (43)
- `src/Http/Requests/PublicListLanguageLineRequest.php` (30)
- `src/Http/Resources/LanguageLineResource.php` (18)
- `src/Http/Resources/RetrieveTranslationResource.php` (15)
- `tests/Api/LanguageLineDeleteApiTest.php` (59)
- `tests/Api/RetrieveTranslationApiTest.php` (53)
- `tests/Api/LanguageLinePublicListApiTest.php` (126)

**Routes (3):** DELETE `api/admin/translations/{id}`, POST `api/admin/translations/retrieve`, GET `api/translations`.

**JSON shapes:**
- Delete response: `{ success: true, message }` or `{ success: false, message }` on error.
- Translate request body: `{ key: string, replace?: object }`. Response: `{ success: true, data: [{ key, value }], message }`.
- Public list response: `{ success: true, data: [{ id, group, key, text }], message }`. Query params: `order_by`, `order`, `page`, `per_page`, `group[]`, `key[]`.

**Depends on:** Tasks 101601, 101602, 101603.

### Task 101605 — jobs+listeners+commands (command + translation loader infrastructure)

**Files (158 lines src + 119 lines tests = 277 lines):**
- `src/Console/Command/MergeTranslationsOfPermissionsCommand.php` (90)
- `src/Translations/TranslationLoaderManager.php` (38)
- `config/config.php` (7)
- `config/translation-loader.php` (23)
- `resources/lang/en/permissions.php` (12)
- `resources/lang/pl/permissions.php` (12)
- `tests/Command/MergeTranslationsOfPermissionsCommandTest.php` (28)
- `tests/TranslationManager/TranslationManagerTest.php` (53)
- `tests/TranslationLoader/TranslationLoaderTest.php` (38)

**Go files to create:** `api-go/translations/commands/`, `api-go/translations/translation_loader/`, `api-go/translations/config/`.

**Depends on:** Tasks 101601, 101602, 101603.

**Note:** The `MergeTranslationsOfPermissionsCommand` is a synchronous artisan command (in-process). The `TranslationLoaderManager` overrides the Spatie translation loader to merge DB translations with file translations and handle locale variants (e.g. `pl-PL` → `pl`).

### Task 101699 — review

Standard review task per `port/TASK-FORMAT.md`. Gate: `port/gates/go.sh && port/gates/file.sh port/packages/translations/review.md REVIEW-COMPLETE`.

## Unknowns

1. The base `Spatie\TranslationLoader\LanguageLine` model (vendor, not read) may define `$table`, `$fillable`, `$guarded`, relations, or scopes that affect the port. The migration in this package creates the `language_lines` table, but the base model's property definitions are unknown.
2. The base `Spatie\TranslationLoader\TranslationLoaderManager` (vendor, not read) — the `load()` method signature and behavior of the parent class are unknown. The override in this package calls `parent::load()`.
3. The `Ulams\Core\Models\User` base class (which `Ulams\Auth\Models\User` extends) — its methods and relationships are not inspected. The policy only type-hints `User`.
4. Whether `BaseRepository::allQuery()` applies search filters using `LIKE` or exact match on the `fieldSearchable` fields — the core `BaseRepository` was not read in full.
5. The `Ulams\Core\Tests\TestCase` base class (extends Orchestra Testbench) — its `setUp` behavior, database configuration, and any global middleware or provider registration are not inspected.
6. The `Spatie\TranslationLoader\TranslationLoaders\Db` loader (vendor) — its query logic (how it filters by locale, group, key) is not read.

INVENTORY-COMPLETE
