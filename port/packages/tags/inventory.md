# Inventory: api/packages/tags

## Summary

The `tags` package provides polymorphic tags (a free-text `title` attached to any morphable entity) for the LMS. It exposes two public read endpoints (`GET /api/tags`, `GET /api/tags/unique`) and four admin endpoints under `/api/admin/tags` (create many, delete many, show one, unique list) guarded by `auth:api` and Spatie permissions (`tags_create`, `tags_list`, `tags_delete`, `tags_update`). The `Tag` model (`src/Models/Tag.php`) stores `morphable_type`/`morphable_id`; the type column is persisted as a morph alias (e.g. `course`) via the core trait `HasMorphTypeColumns` (`Ulams\Core\Models\Concerns`), while the API shows the class name. The `courses` package is the main consumer: `Course::tags()` is a `morphMany` relation, `CourseAPIController::uniqueTags` calls `TagRepository::uniqueTagsFromActiveCourses()` (tags of published courses), and `cart` (`Product::tags()`) and `webinar` (`Webinar::tags()`) also own tag relations. The package has no events, jobs, listeners, commands or schedule; only two seeders. Tests: `tests/API/TagsApiTest.php` (9 test methods) plus a base `tests/TestCase.php` (0 test methods).

## Routes

All from `src/routes.php` (20 lines). Controller: `src/Http/Controllers/TagsAPIController.php`.

| Method | Path | Controller @method | Middleware | Permission or policy checked |
|---|---|---|---|---|
| GET | `/api/tags` | `TagsAPIController@index` | none | none |
| GET | `/api/tags/unique` | `TagsAPIController@unique` | none | none |
| POST | `/api/admin/tags` | `TagsAPIController@create` | `auth:api` | `TagInsertRequest::authorize()` → policy `create` on `Tag` → `tags_create` |
| DELETE | `/api/admin/tags` | `TagsAPIController@destroy` | `auth:api` | `TagRemoveRequest::authorize()` → policy `delete` on `Tag` → `tags_delete` |
| GET | `/api/admin/tags/unique` | `TagsAPIController@uniqueAdmin` | `auth:api` | `$this->authorize('list', Tag::class)` → `tags_list` |
| GET | `/api/admin/tags/{tag}` | `TagsAPIController@show` | `auth:api` + `Illuminate\Routing\Middleware\SubstituteBindings` | `$this->authorize('list', Tag::class)` → `tags_list` |

Notes:
- The provider registers a `role` middleware alias (Spatie `RoleMiddleware`, `src/UlamsTagsServiceProvider.php:38`) but no tags route uses it.
- `unique` is registered before `{tag}` in both groups, so it is not shadowed by the binding.
- `index` passes `$request->except(['skip','limit'])` to `TagRepository::all()`; the only searchable field is `title` (`TagRepository::$fieldSearchable`), ordering is `id asc`, `skip`/`limit` are applied by `BaseRepository::allQuery` (core).
- `show` uses route model binding; the `empty($tag)` 404 branch is unreachable in practice (binding throws first).
- Swagger annotations for all six operations: `src/Http/Controllers/Swagger/TagsApiSwagger.php` (operationIds `tags.get`, `tags.unique.get`, `admin.tags.post`, `admin.tags.delete`, `admin.tags.by-tag.get`, `admin.tags.unique.get`).

## Models

### Tag (`src/Models/Tag.php`, 69 lines)

- Table: `tags` (`public $table = 'tags'`).
- Columns (from `database/migrations/2021_04_26_092614_create_tags_table.php`):
  - `id` — integer, autoincrement, primary key.
  - `title` — string, nullable.
  - `morphable_type` — string (created by `$table->morphs('morphable')`).
  - `morphable_id` — unsigned big integer (created by `$table->morphs('morphable')`; the model docblock says "integer" but the migration is `morphs()`, i.e. unsignedBigInteger). Indexed.
  - `created_at`, `updated_at` — timestamps.
- Fillable: `title`, `morphable_type`, `morphable_id`.
- Casts (declared, lines 42-47): `id` → integer, `title` → string, `morphable_type` → string, `morphable_id` → integer. The trait `HasMorphTypeColumns` additionally merges a `MorphType` cast (`Ulams\Core\Models\Casts\MorphType`) onto `morphable_type` (`$morphTypeColumns = ['morphable_type']`, line 26): the database stores the morph alias (e.g. `course`), the attribute/API shows the class name; assigning either form stores the alias. Queries on the column accept either form (`MorphTypeBuilder`, `MorphToAlias`, all in `Ulams\Core\Models`).
- Relations: `morphable()` — `morphTo()` (owner columns `morphable_type`/`morphable_id`). Inverse `morphMany(Tag::class, 'morphable')` relations live in other packages: `Course::tags()` (courses, `src/Models/Course.php:345`), `Product::tags()` (cart, `src/Models/Product.php:156`), `Webinar::tags()` (webinar, `src/Models/Webinar.php:148`).
- Soft deletes: none. Scopes: none. Observers: none.
- `public static $rules` (lines 53-59) is declared but not referenced anywhere in the package (legacy; the FormRequests carry the real validation).
- Factory: `database/factories/TagFactory.php` (namespace `Database\Factories\Ulams\Tags\Models`) — default state sets only `title` (faker word); `morphable_type`/`morphable_id` must be passed explicitly (tests do so).

## Migrations

Only one, in order:

1. `database/migrations/2021_04_26_092614_create_tags_table.php` — creates `tags`: `id` integer autoincrement PK, `title` string nullable, `morphs('morphable')` (`morphable_type` string + `morphable_id` unsignedBigInteger, indexed), `timestamps()`. `down()` drops the table.

## Services

### TagRepository (`src/Repository/TagRepository.php`, 82 lines)

Extends `Ulams\Core\Repositories\BaseRepository`, implements `TagRepositoryContract` (which extends `Ulams\Core\Repositories\Contracts\BaseRepositoryContract`). Registered as singleton for `TagRepositoryContract` in `UlamsTagsServiceProvider::$singletons`.

- `getFieldsSearchable(): array` — returns `['title']` (used by core `BaseRepository::all()` filtering).
- `model(): string` — returns `Tag::class`.
- `insert(array $tagData): Tag` — `Tag::create($tagData)`.
- `deleteWhereIn(string $column, array $payload): ?bool` — `whereIn($column, $payload)->delete()`.
- `unique(): Collection` — `select('title')->distinct('title')->get()` (Tag models with only `title` populated).
- `uniqueTagsFromActiveCourses(): ?Collection` — `select('title')->whereHasMorph('morphable', Course::class, status = CourseStatusEnum::PUBLISHED ('published'))->distinct('title')->get()`. Hard dependency on the courses package.

### TagService (`src/Services/TagService.php`, 48 lines)

Implements `TagServiceContract`. Singleton for `TagServiceContract`.

- `insert(TagDto $tagDto): Collection` — for each tag with a non-empty `title`, creates a row via `TagRepository::insert` with `morphable_id`/`morphable_type` from the DTO; returns a collection of created Tags. No duplicate check.
- `removeTags(array $tags): bool` — `deleteWhereIn('id', $tags)`; returns the delete result (0 rows deleted → falsy → controller answers 404).

### TagDto (`src/Dto/TagDto.php`, 50 lines)

- Constructor takes `TagInsertRequest`; reads `model_type`, `model_id`, `tags` from input.
- `setModelName(): void` — `modelName = config("ulams_tags.tag_model_map.{$modelType}", null)` (public, called from constructor).
- `getModelName(): ?string`, `getTags()`, `getModelId()` — getters.

### Contracts

- `src/Repository/Contracts/TagRepositoryContract.php` (35 lines) — extends core `BaseRepositoryContract`; declares `insert`, `deleteWhereIn`, `unique`, `uniqueTagsFromActiveCourses`.
- `src/Services/Contracts/TagServiceContract.php` (14 lines) — declares `insert(TagDto): Collection`, `removeTags(array)`.

### Policy (`src/Policies/TagPolicy.php`, 40 lines)

Registered for `Tag` in `src/AuthServiceProvider.php`. Methods `create`, `list`, `delete` each return `$user->can(<TagsPermissionsEnum constant>)`. No `update` method despite the `tags_update` permission existing.

### Requests

- `src/Http/Request/TagInsertRequest.php` (33 lines) — `authorize()`: `auth()->user()?->can('create', Tag::class) ?? false`. Rules: `model_type` required|string, `model_id` required|integer, `tags` required|array.
- `src/Http/Request/TagRemoveRequest.php` (31 lines) — `authorize()`: `can('delete', Tag::class)`. Rules: `tags` required|array.

## Events, listeners, jobs, commands, schedule

None. No `dispatch`, no queued jobs, no listeners, no artisan commands, no schedule in the package (grep over `src/` found no matches). The only non-HTTP entry points are the two seeders (see Migrations/Config sections and task split).

## Cross-package dependencies

Uses of other packages by `tags`:

| Other package | Classes used | For what | Kind of use |
|---|---|---|---|
| core (`Ulams\Core`) | `Models\Concerns\HasMorphTypeColumns` | trait used by `Tag`; morph-alias storage for `morphable_type` | hard (trait) |
| core | `Repositories\BaseRepository`, `Repositories\Contracts\BaseRepositoryContract` | `TagRepository` extends/implements | hard |
| core | `Http\Controllers\UlamsBaseController` | `TagsAPIController` extends (sendResponse/sendError) | hard |
| core | `Enums\BasicEnum` | `TagsPermissionsEnum` extends | hard |
| core | `Models\User` | parameter type in `TagPolicy` methods | type hint |
| core | `Tests\TestCase` | base class of `tests/TestCase.php` | tests |
| settings (`Ulams\Settings`) | `UlamsSettingsServiceProvider` | registered by the tags provider in `register()` if not already bound | hard (provider) |
| settings | `Facades\AdministrableConfig` | `AdministrableConfig::registerConfig('ulams_tags.morphable_classes')` in `boot()` | hard call |
| courses (`Ulams\Courses`) | `Models\Course`, `Enum\CourseStatusEnum` | `TagRepository::uniqueTagsFromActiveCourses()` (`whereHasMorph`, status = `published`) | hard call |
| spatie/laravel-permission (3rd party) | `Middlewares\RoleMiddleware`, `Models\Permission`, `Models\Role` | middleware alias; permission seeder | hard |
| laravel/passport (3rd party) | `Passport`, `PassportServiceProvider` | tests only | tests |

Packages that use `tags` (found by grepping `Ulams\Tags\` across `api/`):

| Package | What it uses | Kind of use |
|---|---|---|
| courses | `Course::tags()` morphMany (`src/Models/Course.php:345`); `CourseAPIController` injects `TagRepositoryContract` and calls `uniqueTagsFromActiveCourses()` (`src/Http/Controllers/CourseAPIController.php:178`, route `GET /api/tags/uniqueTags`); `CourseRepository` creates/deletes tags via the relation (`src/Repositories/CourseRepository.php:253,259`); `UlamsCourseServiceProvider` registers `UlamsTagsServiceProvider` (line 108) | model relation + hard call + provider |
| cart | `Product::tags()` morphMany (`src/Models/Product.php:156`); `BaseProductResource`/`MyProductResource` map tags to titles (`:59`, `:98`); `ProductService` filters `whereHas('tags', ...)` and `tags()->createMany/delete` (`:224-225,406,412`) | model relation + hard call |
| webinar | `Webinar::tags()` morphMany (`src/Models/Webinar.php:148`); `WebinarWithTagsStrategy` deletes/saves `Tag` via the relation | model relation + hard call |
| courses-import-export | `ExportImportService` `$course->tags()->createMany($tags)` (`src/Services/ExportImportService.php:285`); tests use `Tag` | model relation |
| topic-types | `CoursesWithTopicSeeder` `Tag::create(...)` (`database/seeders/CoursesWithTopicSeeder.php:120`) | hard call (seeder) |
| vouchers | `@property-read ...Tag[] $tags` docblock only (`src/Models/Product.php:35`) | docblock/type hint only |
| invoices | docblock only (`tests/Models/Course.php:42`) | docblock only |
| api root | `config/app.php:217` registers `UlamsTagsServiceProvider`; `database/seeds/PermissionsSeeder.php:49` and `DatabaseSeeder.php:14` call the seeders | provider + seeders |
| many packages' test harnesses | register `UlamsTagsServiceProvider` in tests: demo, topic-type-layout, courses-import-export, cart, vouchers, code-exercises, video, interactive, mattermost, liascript, course-access, topic-types, courses | tests |

## Third-party libraries

- `spatie/laravel-permission` — roles/permissions (guard `api`): `RoleMiddleware` alias, `Permission`/`Role` models in `TagsPermissionSeeder`, `PermissionServiceProvider` in tests.
- `laravel/passport` — API auth in tests only (`Passport::useClientModel(Client::class)` with `Ulams\Auth\Tests\Models\Client`).
- `orchestra/testbench` — test harness, via `Ulams\Core\Tests\TestCase` (sqlite :memory: per its comment).
- Faker — `TagFactory`.

## Config, settings, permissions, translations

- Config file `src/config.php` (4 lines): single key `tag_model_map` (default `[]`). Merged as `ulams_tags`, publishable to `config/ulams_tags.php` (tag `ulams_tags.config`). `TagDto` reads `ulams_tags.tag_model_map.{model_type}` to map the API `model_type` string to a class name.
- `AdministrableConfig::registerConfig('ulams_tags.morphable_classes')` (`src/UlamsTagsServiceProvider.php:41`) registers an administrable config key `morphable_classes` that does not exist in the config file (the file defines `tag_model_map`); no code reads `ulams_tags.morphable_classes` (see Unknowns).
- Permissions (guard `api`, `src/Enums/TagsPermissionsEnum.php`): `tags_create`, `tags_delete`, `tags_list`, `tags_update`. `TagsPermissionSeeder` creates all four and grants them to roles `admin` and `tutor`. The `student` role (seeded at `api/database/seeds/UserTableSeeder.php`) has none of them. `tags_update` has no endpoint and no policy method.
- Translations: `resources/lang/en/permissions.php` and `resources/lang/pl/permissions.php` (permission labels), loaded under namespace `tags` (`loadTranslationsFrom(..., 'tags')`).

## Tests

- `tests/API/TagsApiTest.php` (174 lines, 9 test methods): `testTagsInsert` (POST create returns created tags), `testTagsIndex` (GET list), `testTagShow` (GET admin show by id), `testTagDestroy` (DELETE by id list), `testTagsUnique` (public unique list is distinct), `testTagsUniqueAdmin` (admin unique list), `testAdminRoutesRequireAuthentication` (401s on all admin routes), `testAdminRoutesRequirePermissions` (student role → 403 on all admin routes), `testTutorCanListTagsInAdmin` (tutor can GET admin unique). Uses `DatabaseTransactions`, seeds `TagsPermissionSeeder`, sets `ulams_tags.tag_model_map.test = 'test'` and creates tags with `morphable_type = 'test'` (not a real class). Needs a database (sqlite :memory: via Orchestra Testbench); no external services.
- `tests/TestCase.php` (37 lines, 0 test methods): extends `Ulams\Core\Tests\TestCase`; registers Spatie `PermissionServiceProvider`, `PassportServiceProvider`, `UlamsTagsServiceProvider`, `Ulams\Tags\AuthServiceProvider`; sets users model to `Ulams\Core\Models\User` and Passport client model to `Ulams\Auth\Tests\Models\Client`.

## Proposed task split

Line counts from the package listing; total 1255.

1. **migrations+models** (177 lines) — `database/migrations/2021_04_26_092614_create_tags_table.php` (33), `src/Models/Tag.php` (69), `database/factories/TagFactory.php` (28), `database/seeders/TagsSeeder.php` (47). Depends on: nothing in this package; must replicate the core morph-alias convention (`morphable_type` stored as alias, e.g. `course`, exposed as class name — see `HasMorphTypeColumns`/`MorphType`/`MorphMap` in core).
2. **services** (229 lines) — `src/Repository/TagRepository.php` (82), `src/Repository/Contracts/TagRepositoryContract.php` (35), `src/Services/TagService.php` (48), `src/Services/Contracts/TagServiceContract.php` (14), `src/Dto/TagDto.php` (50). Depends on: task 1. Note `uniqueTagsFromActiveCourses` needs the courses `Course` model and its `status = 'published'` filter; `index` search semantics come from core `BaseRepository::all()` (searchable `title`, order `id asc`, skip/limit).
3. **handlers+routes** (606 lines) — `src/Http/Controllers/TagsAPIController.php` (120), `src/Http/Request/TagInsertRequest.php` (33), `src/Http/Request/TagRemoveRequest.php` (31), `src/Policies/TagPolicy.php` (40), `src/AuthServiceProvider.php` (19), `src/routes.php` (20), `src/Http/Controllers/Swagger/TagsApiSwagger.php` (248), `src/UlamsTagsServiceProvider.php` (60), `src/config.php` (4), `src/Enums/TagsPermissionsEnum.php` (13), `resources/lang/en/permissions.php` (9), `resources/lang/pl/permissions.php` (9). Depends on: tasks 1-2. Response envelope: `UlamsBaseController::sendResponse/sendError` (core).
4. **jobs+listeners+commands** (32 lines) — `database/seeders/TagsPermissionSeeder.php` (32). The package has no events, listeners, jobs, commands or schedule; this task covers the only remaining non-HTTP code (permission/role seeding, guard `api`). Depends on: task 3 (permission names used by the policy).
5. **tests** (211 lines) — `tests/API/TagsApiTest.php` (174), `tests/TestCase.php` (37). Depends on: tasks 1-4. Needs a database; no external services.

## Unknowns

- `AdministrableConfig::registerConfig('ulams_tags.morphable_classes')` registers a key that does not exist in `src/config.php` (which defines `tag_model_map`), and nothing reads `ulams_tags.morphable_classes`. Whether this is stale or the Go port should expose `morphable_classes` instead of `tag_model_map` is unclear.
- `TagsSeeder` sets `config(['tag_model_map.test' => ...])` without the `ulams_tags.` prefix (line 14), so it likely does not affect `TagDto`; intended effect unclear.
- `Tag::$rules` (lines 53-59) is declared but referenced nowhere in the package; safe to drop, but not confirmed unused outside the package (no external references found by grep).
- `tags_update` permission is seeded and translated but has no endpoint or policy method; unclear whether an update flow is planned.
- `TagRepository::unique()` returns an Eloquent Collection, which is truthy even when empty, so the controller's "Tags not found" 404 branch appears unreachable; actual API behaviour on an empty table not verified by tests.
- `morphable_id` type: model docblock says integer, migration `morphs()` creates unsignedBigInteger; the Go port should follow the migration.

INVENTORY-COMPLETE
