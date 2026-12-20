# Inventory: api/packages/pages

## Summary

The `pages` package manages static content pages (title, slug, content, `active` flag, author) for the LMS. It exposes two public endpoints (`GET /api/pages`, `GET /api/pages/{slug}`) and five admin endpoints under `/api/admin/pages` (list with LIKE filters and sorting, read by id, create, update, delete) guarded by `auth:api` and Spatie permissions (`page_list`, `page_read`, `page_create`, `page_update`, `page_delete`) enforced through `PagePolicy` via FormRequest `authorize()` calls. The `Page` model (`src/Models/Page.php`, 78 lines) belongs to `Ulams\Core\Models\User` through `author_id`; the `course-builder` package is the main consumer (`BlueprintApplier` creates/updates/deletes landing pages through `PageServiceContract`, `PublishCheck` queries `Page` directly, `DriftAbsorber` maps `Page::class`). The package has no events, jobs, listeners, commands or schedule — only two seeders (`DatabaseSeeder`, `PermissionTableSeeder`). Tests: five API test files (21 test methods) plus a base `tests/TestCase.php` (0 test methods); they need a database but no external services.

## Routes

All from `src/routes.php` (19 lines): admin group lines 7–13 (prefix `api/admin/pages`, middleware `auth:api`), front group lines 16–19 (prefix `api/pages`, no middleware).

| Method | Path | Controller @method | Middleware | Permission or policy checked |
|---|---|---|---|---|
| GET | `/api/admin/pages` | `PagesAdminApiController@list` | `auth:api` | `PageListingRequest::authorize()` → Gate `list` → `PagePolicy::list` → `page_list` |
| GET | `/api/admin/pages/{id}` | `PagesAdminApiController@read` | `auth:api` | `PageReadRequest::authorize()` → Gate `read` → `PagePolicy::read` → `page_read` (authorize does `Page::findOrFail` first → 404) |
| POST | `/api/admin/pages` | `PagesAdminApiController@create` | `auth:api` | `PageCreateRequest::authorize()` → Gate `create` → `PagePolicy::create` → `page_create` |
| DELETE | `/api/admin/pages/{id}` | `PagesAdminApiController@delete` | `auth:api` | `PageDeleteRequest::authorize()` → Gate `delete` → `PagePolicy::delete` → `page_delete` (authorize does `Page::findOrFail` first → 404) |
| PATCH | `/api/admin/pages/{id}` | `PagesAdminApiController@update` | `auth:api` | `PageUpdateRequest::authorize()` → Gate `update` → `PagePolicy::update` → `page_update` (authorize does `Page::findOrFail` first → 404) |
| GET | `/api/pages` | `PagesApiController@list` | none | none (`PageFrontListingRequest::authorize()` returns `true`) |
| GET | `/api/pages/{slug}` | `PagesApiController@read` | none | `PageFrontReadRequest::authorize()` → Gate `readFront` → `PagePolicy::readFront` → `$page->active ?? false` (authorize does `firstOrFail` first → 404) |

Notes:
- Swagger annotations live in the contracts (`src/Http/Controllers/Contracts/PagesAdminApiContract.php`, `PagesApiContract.php`); operationIds: `admin.pages.get`, `pages.create`, `pages.update`, `pages.delete`, `admin.pages.by-id.get`, `pages.get`, `pages.by-slug.get`. The create contract documents a 409 response for a duplicate slug (see Unknowns — duplicates are actually rejected with 422 by validation).
- Admin list query params (`PageListingRequest` rules, lines 17–23): `title`, `slug` (LIKE), `author_id` (equal, `exists:users,id`), `order_by` in `id,title,slug,author_id,active,created_at`, `order` in `ASC,DESC`.
- Front list: `PagesApiController::list` (line 23) calls `PageService::search(['active' => true])`, but `PageRepository::getFieldsSearchable()` returns `[]` (lines 17–20), so core `BaseRepository::allQuery` (core, lines 98–115) silently drops the `active` filter — the front list returns **all** pages ordered by `id asc`, paginated with the default per-page from Laravel's pagination config. No test covers an inactive page in the front list.
- Admin list without `order_by` applies no ORDER BY at all (`PageService::list`, lines 26–34, only orders when `order_by` is set).
- Create: `active` has no validation rule; the controller passes `$request->get('active')` (null when absent, `PagesAdminApiController.php:46`) to `PageService::insert(..., bool $active)` (see Unknowns).
- Update: the controller passes `$request->all()` to `BaseRepository::update` (findOrFail + fill + save), so any fillable field can be changed (including `active` and `author_id`); only `id`, `slug`, `title`, `content` are validated.
- Delete success message is "page updated successfully" (`PagesAdminApiController.php:65`, copy-paste).
- Response envelope: core `UlamsBaseController::sendResponse`/`sendResponseForResource` — `{success, message, data}`; paginated responses add `meta` (`sendResponseWithMeta`); a freshly created resource returns 201.

## Models

### Page (`src/Models/Page.php`, 78 lines)

- Table: `pages` (`public $table = 'pages'`, line 46).
- `public $timestamps = false` (line 47) — but the 2023 migration adds `created_at`/`updated_at` columns; tests set `created_at` explicitly and sort by it. Nothing in the package writes those columns.
- Columns (from migrations):
  - `id` — `$table->id('id')` → bigint autoincrement primary key.
  - `slug` — string (varchar 255). **No unique index in the database**; uniqueness is enforced only by `unique:pages` validation on create and `Rule::unique('pages')->ignore($id)` on update.
  - `title` — string.
  - `author_id` — `foreignIdFor(User::class, 'author_id')` → unsigned big integer, foreign key to `users.id` (core `User` model, default `users` table; the model declares no `$table`).
  - `content` — longText.
  - `active` — boolean, default `true`.
  - `created_at`, `updated_at` — timestamps (added by the 2023 migration).
- Casts (lines 54–61): `id` → integer, `slug` → string, `title` → string, `author_id` → integer, `content` → string, `active` → boolean.
- Fillable (lines 63–69): `slug`, `title`, `author_id`, `content`, `active`.
- Relations: `author()` — `belongsTo(User::class, 'author_id')`, target `Ulams\Core\Models\User` (core package), lines 74–77. No other relations.
- Soft deletes: none. Scopes: none. Observers: none.
- OpenAPI: `@OA\Schema(schema="Page")` annotation, lines 9–33 (required: `title`, `author_id`, `content`).
- Morph map: the pages provider registers **no** morph alias for `Page` (no `MorphMap::register` call in the package). course-builder stores its own `entity_type` string `'page'` in its entity map, not a morph to `Page`.
- Factory: `database/factories/PageFactory.php` (namespace `Database\Factories\Ulams\Pages\Models`) — `slug` = `Str::slug(faker catchPhrase, '-')`, `title` = catchPhrase, `author_id` = nested `UserFactory::new()` instance (the only nested-factory usage in the repo; Laravel resolves it to the created user's key), `content` = faker markdown, `active` = `true`. Adds `DavidBadura\FakerMarkdownGenerator\FakerProvider` in the constructor.

## Migrations

Two, in order:

1. `database/migrations/2021_05_12_000001_create_pages_table.php` — creates `pages`: `id` bigint PK (`$table->id('id')`), `slug` string, `title` string, `author_id` `foreignIdFor(User::class, 'author_id')` (unsigned bigint, FK `users.id`), `content` longText, `active` boolean default `true`. `down()` drops the table.
2. `database/migrations/2023_05_24_000001_add_timestamps_to_pages_table.php` — adds `timestamps()` (`created_at`, `updated_at`) to `pages`. `down()` drops them.

## Services

### PageService (`src/Http/Services/PageService.php`, 75 lines)

Implements `PageServiceContract` (`src/Http/Services/Contracts/PageServiceContract.php`, 31 lines). Registered as singleton for the contract in `UlamsPagesServiceProvider::$singletons` (lines 16–19). Injected into both controllers and into course-builder's `BlueprintApplier`.

- `search(array $search = []): LengthAwarePaginator` — `repository->searchAndPaginate($search)`; because `getFieldsSearchable()` is `[]`, every search key is dropped (the front list returns everything).
- `list(array $criteria, OrderDto $orderDto): LengthAwarePaginator` — `repository->queryWithAppliedCriteria($criteria)` (applies `Criterion` objects), optional `orderBy(order_by, order ?? 'asc')`, then `paginate()`.
- `getBySlug(string $slug): Page` — `repository->getBySlug($slug)` (`firstOrNew` — returns an unsaved empty model when missing; masked by the front read request's `firstOrFail`).
- `getById(int $id): Page` — `repository->find($id)` (nullable in the core signature).
- `insert(string $slug, string $title, string $content, int $userId, bool $active): Page` (line 49) — builds a `Page`, `repository->insert($page)` (save), then throws `PageAlreadyExistsException` if `!$page->exists()` (line 61; appears unreachable — see Unknowns).
- `deleteById(int $id): bool` — `repository->deletePage($id)`.
- `update(int $id, array $data): Page` — `repository->update($data, $id)` (findOrFail + fill + save).

### PageRepository (`src/Repository/PageRepository.php`, 66 lines)

Extends `Ulams\Core\Repositories\BaseRepository`, implements `PageRepositoryContract` (`src/Repository/Contracts/PageRepositoryContract.php`, 14 lines, extends core `BaseRepositoryContract`). Singleton for the contract.

- `model()` — `Page::class`.
- `getFieldsSearchable()` — `[]` (lines 17–20; core `allQuery` drops every search key).
- `searchAndPaginate(array $search = [], ?int $perPage = null, string $orderDirection = 'asc', string $orderColumn = 'id')` — `allQuery($search)->orderBy($orderColumn, $orderDirection)->paginate($perPage)`.
- `getBySlug(string $slug): Page` — `where('slug', $slug)->firstOrNew()`.
- `insert(Page $page): Page` — `createUsingModel($page)` (core: `$model->save()`).
- `deletePage(int $id): bool` — find; `false` when missing; `$page->delete()` in try/catch, `false` on exception.
- `save(Page $page): bool` — `$page->save()`.

### PagePolicy (`src/Policies/PagePolicy.php`, 43 lines)

Registered for `Page` in `src/AuthServiceProvider.php` (lines 11–13). Every check is `$user->can(<permission>)` (Spatie) except `readFront`:

- `list(User)` → `page_list`; `read(User, Page)` → `page_read`; `create(User)` → `page_create`; `delete(User, Page)` → `page_delete`; `update(User, Page)` → `page_update`.
- `readFront(?User, Page)` → `$page->active ?? false` (no permission; guest-accessible).

### PageResource (`src/Http/Resources/PageResource.php`, 26 lines)

- Constructor typed `Page`. `toArray` → `id`, `title`, `slug`, `author_id`, `content`, `active`.

### PagesFilterCriteriaDto (`src/Dtos/PagesFilterCriteriaDto.php`, 31 lines)

Extends core `CriteriaDto`, implements core `InstantiateFromRequest`. `instantiateFromRequest`: `title` → `LikeCriterion`, `slug` → `LikeCriterion`, `author_id` → `EqualCriterion`. `toArray()` returns the `Criterion` objects, applied by core `BaseRepository::applyCriteria`.

### PageAlreadyExistsException (`src/Http/Exceptions/PageAlreadyExistsException.php`, 15 lines)

Extends `\Exception`; message `Page with slug '%s' already exists`. No handler found in the package or anywhere else in `api/` (grep finds only the throw and docblocks).

## Events, listeners, jobs, commands, schedule

None. No `dispatch`, no listeners, no queued jobs, no artisan commands, no scheduled tasks in the package. Only seeders:

- `database/seeders/DatabaseSeeder.php` (21 lines) — creates 10 pages via `Page::factory()`.
- `database/seeders/PermissionTableSeeder.php` (31 lines) — forgets the Spatie permission cache, creates the five `page_*` permissions on guard `api` and grants them to role `admin` (findOrCreate).

## Cross-package dependencies

| Other package | Which classes | For what | Kind of use |
|---|---|---|---|
| core (`Ulams\Core`) | `Models\User` | FK target of `author_id`; `Page::author()` belongsTo; type hint in `PagePolicy` | model relation + FK |
| core | `Http\Controllers\UlamsBaseController` | base class of both controllers (`sendResponse`/`sendResponseForResource`) | inheritance |
| core | `Repositories\BaseRepository`, `Repositories\Contracts\BaseRepositoryContract` | `PageRepository` extends/implements | inheritance |
| core | `Dtos\OrderDto` | admin list ordering (controller line 32, `PageService::list`) | hard call |
| core | `Dtos\CriteriaDto`, `Dtos\Contracts\InstantiateFromRequest` | `PagesFilterCriteriaDto` extends/implements | inheritance |
| core | `Repositories\Criteria\Primitives\LikeCriterion`, `EqualCriterion` | filters in `PagesFilterCriteriaDto` | hard call |
| core | `Enums\BasicEnum` | `PagesPermissionsEnum` extends (wraps `BenSampo\Enum\Enum`) | inheritance |
| core | `Tests\TestCase` | base class of `tests/TestCase.php` | tests |
| course-builder (`Ulams\CourseBuilder`) | `Http\Services\Contracts\PageServiceContract` | `BlueprintApplier` injects it and calls `insert`/`update`/`deleteById` (`src/Apply/BlueprintApplier.php:57,318,425,428,463,470`) | hard call |
| course-builder | `Models\Page` | `PublishCheck` queries `Page` by slug (`src/Publish/PublishCheck.php:52`); `DriftAbsorber` type→model map (`src/CourseAsCode/DriftAbsorber.php:64`); `BlueprintApplier` entity map (`src/Apply/BlueprintApplier.php:222`) | hard call (model query) + type map |
| course-builder | `UlamsPagesServiceProvider` | registered by `UlamsCourseBuilderServiceProvider` (`src/UlamsCourseBuilderServiceProvider.php:71,139`) | provider |
| api root | — | `config/app.php:208` registers `Ulams\Pages\UlamsPagesServiceProvider` | provider |

Packages that use THIS package (grep of `Ulams\Pages` across `api/packages`): only `course-builder` (above).

## Third-party libraries

- `spatie/laravel-permission` (^6.3, `api/composer.json:79`) — `Permission`/`Role` models and `PermissionRegistrar` in `PermissionTableSeeder`; `$user->can()` in `PagePolicy` is backed by Spatie's trait on the core `User` model.
- `laravel/passport` (^13.9, `api/composer.json:57`) — the `auth:api` guard on admin routes; `PassportServiceProvider` registered in tests.
- `bensampo/laravel-enum` (^6, `api/composer.json:42`) — `PagesPermissionsEnum` extends core `BasicEnum`, which extends `BenSampo\Enum\Enum`.
- `davidbadura/faker-markdown-generator` (1.1.0, `api/composer.json:87`) — `FakerProvider` for markdown content in `PageFactory` (seeds/tests only).
- `orchestra/testbench` — test harness, via `Ulams\Core\Tests\TestCase`.

## Config, settings, permissions, translations

- No config file in the package. `UlamsPagesServiceProvider::boot()` reads `config('ulams.tags.ignore_migrations')` (line 33) to decide whether to load the migrations — that key is not defined anywhere I could find (the tags package merges its config as `ulams_tags`, core as `ulams.core`; no `api/config/ulams.php` defines `tags`), so it always evaluates to null and the pages migrations always load (see Unknowns).
- Publishes: migrations (tag `pages-migrations`) and seeders (tag `pages-seeders`).
- Permissions (guard `api`, `src/Enums/PagesPermissionsEnum.php`): `page_list`, `page_read`, `page_create`, `page_delete`, `page_update`. `PermissionTableSeeder` creates all five and grants them to role `admin` only.
- Translations: `resources/lang/en/permissions.php` and `resources/lang/pl/permissions.php` — permission labels keyed by permission name; loaded under namespace `page` (`loadTranslationsFrom(..., 'page')`, line 36). The controller messages ("pages list retrieved successfully", "page created successfully", "page updated successfully", "page fetched successfully") are not defined in these files; Laravel falls back to the key itself.

## Tests

- `tests/TestCase.php` (52 lines, 0 test methods): extends `Ulams\Core\Tests\TestCase` (Orchestra Testbench); registers `UlamsPagesServiceProvider`, `PassportServiceProvider`, Spatie `PermissionServiceProvider`, `AuthServiceProvider`; seeds `PermissionTableSeeder`; uses `DatabaseTransactions`; `authenticateAsAdmin()` creates a user from the configured users model with all five permissions.
- `tests/Api/PagesCreateTest.php` (91 lines, 5 test methods): admin create → 201, then inactive page front-read → 403 and admin read by id → 200; create without title → 422; create without content → 422; duplicate slug → 422; guest create → 401.
- `tests/Api/PagesDeleteTest.php` (47 lines, 3 test methods): admin delete → 200 and row gone; delete missing → 404; guest → 401. (Imports `PageRepository` but never uses it.)
- `tests/Api/PagesListTest.php` (229 lines, 5 test methods): admin empty list (envelope `success/data/meta/message`, count 0); admin list of 10; filters (`title` LIKE, `slug` LIKE) and sorting by `title`/`created_at`/`author_id`/`slug`/`id` ASC+DESC; anonymous front list empty; anonymous front list of 10 active pages.
- `tests/Api/PagesReadTest.php` (43 lines, 3 test methods): front read by slug → 200 + fragment; missing slug → 404; admin read by id → 200.
- `tests/Api/PagesUpdateTest.php` (123 lines, 5 test methods): update title+content; update content only (title unchanged); update title only (content unchanged); update missing → 404; guest → 401. (Imports `PageRepository` but never uses it.)
- Total: 21 test methods. All need a database (Testbench; per AGENTS.md, postgres in the API container); no external services (no HTTP, no LLM).

## Proposed task split

Line counts from the package listing; total 1905.

1. **migrations+models** (238 lines) — `database/migrations/2021_05_12_000001_create_pages_table.php` (31), `database/migrations/2023_05_24_000001_add_timestamps_to_pages_table.php` (31), `src/Models/Page.php` (78), `database/factories/PageFactory.php` (32), `database/seeders/DatabaseSeeder.php` (21), `database/seeders/PermissionTableSeeder.php` (31), `src/Enums/PagesPermissionsEnum.php` (14). Depends on: nothing in this package; the FK target is the core `users` table. Note: no unique DB index on `slug`; `$timestamps = false` on the model although the columns exist.
2. **services** (232 lines) — `src/Repository/Contracts/PageRepositoryContract.php` (14), `src/Repository/PageRepository.php` (66), `src/Http/Services/Contracts/PageServiceContract.php` (31), `src/Http/Services/PageService.php` (75), `src/Dtos/PagesFilterCriteriaDto.php` (31), `src/Http/Exceptions/PageAlreadyExistsException.php` (15). Depends on: task 1. Needs core `BaseRepository` semantics (`allQuery` drops keys not in `getFieldsSearchable()` — here `[]`), `OrderDto`, `LikeCriterion`/`EqualCriterion`, `CriteriaDto`.
3. **handlers+routes** (850 lines) — `src/routes.php` (19), `src/Http/Controllers/PagesAdminApiController.php` (74), `src/Http/Controllers/PagesApiController.php` (38), `src/Http/Controllers/Contracts/PagesAdminApiContract.php` (212), `src/Http/Controllers/Contracts/PagesApiContract.php` (80), `src/Http/Requests/PageCreateRequest.php` (39), `PageDeleteRequest.php` (45), `PageFrontListingRequest.php` (18), `PageFrontReadRequest.php` (45), `PageListingRequest.php` (26), `PageReadRequest.php` (45), `PageUpdateRequest.php` (63), `src/Http/Resources/PageResource.php` (26), `src/Policies/PagePolicy.php` (43), `src/AuthServiceProvider.php` (19), `src/UlamsPagesServiceProvider.php` (38), `resources/lang/en/permissions.php` (10), `resources/lang/pl/permissions.php` (10). Depends on: tasks 1–2. Response envelope from core `UlamsBaseController`; authorization via Gate → `PagePolicy` → Spatie permissions; the 404-on-missing behaviour comes from `findOrFail` inside each request's `authorize()`.
4. **jobs+listeners+commands** (0 lines) — none exist in the package.
5. **tests** (585 lines) — `tests/TestCase.php` (52), `tests/Api/PagesCreateTest.php` (91), `tests/Api/PagesDeleteTest.php` (47), `tests/Api/PagesListTest.php` (229), `tests/Api/PagesReadTest.php` (43), `tests/Api/PagesUpdateTest.php` (123). Depends on: tasks 1–3. Needs a database; no external services.

## Unknowns

- `config('ulams.tags.ignore_migrations')` (`src/UlamsPagesServiceProvider.php:33`): the key is not defined anywhere I could find (tags merges `ulams_tags`, core merges `ulams.core`, no `api/config/ulams.php` with a `tags` key). It always evaluates to null, so the pages migrations always load. Whether this is a copy-paste bug (intended `ulams.pages.*` or `ulams.core.ignore_migrations`) is unclear.
- `PageAlreadyExistsException` (`src/Http/Services/PageService.php:61`): thrown when `!$page->exists()` after `repository->insert()`, but core `createUsingModel` calls `save()`, which sets `exists = true` — the throw appears unreachable. No handler for the exception exists anywhere; the admin create contract documents a 409 response, but duplicates are actually rejected with 422 by the `unique:pages` validation rule (as the test asserts). Whether the 409 path is ever reached is unclear.
- Front list `active` filter: `PagesApiController::list` passes `['active' => true]` to `search()`, but `PageRepository::getFieldsSearchable()` returns `[]`, so core `allQuery` drops it — the front list returns inactive pages too. No test covers this. Whether the Go port should preserve the behaviour or filter by `active` is a product decision not documented in the package.
- `active` on create: `PageCreateRequest` has no rule for `active`; the controller passes `$request->get('active')` (null when absent) to `PageService::insert(..., bool $active)` (PHP ^8.4, coercive typing). Whether an absent `active` becomes `false`, `NULL` or a TypeError at runtime, and whether the DB default `true` applies, is not verified by tests (every test payload includes `active`).
- `Page::$timestamps = false` (line 47) although the 2023 migration adds `created_at`/`updated_at`; tests set `created_at` explicitly and sort by it. Whether anything maintains these columns in production is unclear (nothing in the package writes them).
- `PageRepository::getBySlug` uses `firstOrNew()` (returns an unsaved empty model when missing); the front read request's `authorize()` does `firstOrFail()` first, so the 404 comes from there. Whether any other caller relies on the empty-model behaviour is unclear (course-builder does not call `getBySlug`).
- `PagesAdminApiController::delete` returns the message "page updated successfully" (line 65) — presumably a copy-paste bug; reported as-is.
- The OpenAPI schemas `PageResponse` and `ApiBooleanResponse` referenced by the contracts are defined outside the package (`api/app/Http/Controllers/Swagger/ResponseSchemas.php:259,262`).
- The `Page` model is not registered in core's `MorphMap` by this package; whether any code stores `Page` in a polymorphic column was not found (course-builder stores its own `entity_type` string `'page'`).

INVENTORY-COMPLETE
