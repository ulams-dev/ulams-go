# Inventory: api/packages/bookmarks_notes

## Summary

The `bookmarks_notes` package stores user bookmarks and notes in one polymorphic model: a bookmark points at any morphable entity (`bookmarkable_type`/`bookmarkable_id`), and a note is the same row carrying free text in `value` (README: "By convention, a note is a database entry containing a value in the value field"). It exposes four learner endpoints under `/api/bookmarks` (create, update, delete, list own) and four admin endpoints under `/api/admin/bookmarks` (create, update, delete, list all), all behind `auth:api` and Spatie permissions (`bookmark_create`, `bookmark_update`, `bookmark_delete`, `bookmark_list` for admin; the same four with an `-own` suffix for student, checked through `BookmarkPolicy`). The `Bookmark` model (`src/Models/Bookmark.php`) stores `bookmarkable_type` as a morph alias via the core trait `HasMorphTypeColumns` (`Ulams\Core\Models\Concerns`) while the API shows the class name; the list response embeds the bookmarkable through a same-named resource class in this package (only `TopicResource` exists, so only topics render; every other type serialises as `null`). The package has no events, listeners, jobs, commands or schedule; its only non-HTTP entry point is `BookmarkPermissionSeeder`, called from `api/database/seeds/PermissionsSeeder.php:107`. Source: 3070 lines of PHP across 37 files (controllers 102, requests 301, DTOs 252, resources 115, services+repositories+contracts 138, models 77, policy+providers 91, swagger 509, migrations 46, factory+seeder 49, routes+config 27). Tests: 8 API test files with 45 test methods plus `tests/TestCase.php` and the `tests/BookmarkTesting.php` trait (0 test methods each).

## Routes

All from `src/routes.php` (23 lines). Controllers: `src/Http/Controllers/AdminBookmarkController.php`, `src/Http/Controllers/BookmarkController.php`. Both groups carry `auth:api` (Passport guard). Additionally, `Ulams\Auth\UlamsAuthServiceProvider::boot()` attaches `RecordAgentAudit` and `EnforceTokenScopes` middleware to every package route on `RouteMatched` (auth package, `src/UlamsAuthServiceProvider.php:118`); `api/packages/auth/resources/token-scopes.php` maps `api/bookmarks*` → `learner` scope (line 230) and `api/admin/bookmarks*` → `courses` scope (line 147), so scoped tokens need those areas.

| Method | Path | Controller @method | Middleware | Permission or policy checked |
|---|---|---|---|---|
| GET | `/api/admin/bookmarks` | `AdminBookmarkController@findAll` | `auth:api` | `AdminListBookmarkRequest::authorize()` → `Gate::allows('list', Bookmark::class)` → policy `list` → `bookmark_list` |
| POST | `/api/admin/bookmarks` | `AdminBookmarkController@create` | `auth:api` | `AdminCreateBookmarkRequest::authorize()` → `Gate::allows('create', Bookmark::class)` → policy `create` → `bookmark_create` |
| PATCH | `/api/admin/bookmarks/{id}` | `AdminBookmarkController@update` | `auth:api` | `AdminUpdateBookmarkRequest::authorize()` → `Gate::allows('update', $bookmark)` → policy `update` → `bookmark_update` |
| DELETE | `/api/admin/bookmarks/{id}` | `AdminBookmarkController@delete` | `auth:api` | `AdminDeleteBookmarkRequest::authorize()` → `Gate::allows('delete', $bookmark)` → policy `delete` → `bookmark_delete` |
| POST | `/api/bookmarks` | `BookmarkController@create` | `auth:api` | `CreateBookmarkRequest::authorize()` → `Gate::allows('createOwn', Bookmark::class)` → policy `createOwn` → `bookmark_create-own` |
| PATCH | `/api/bookmarks/{id}` | `BookmarkController@update` | `auth:api` | `UpdateBookmarkRequest::authorize()` → `Gate::allows('updateOwn', $bookmark)` → policy `updateOwn` → `bookmark_update-own` + owner |
| DELETE | `/api/bookmarks/{id}` | `BookmarkController@delete` | `auth:api` | `DeleteBookmarkRequest::authorize()` → `Gate::allows('deleteOwn', $bookmark)` → policy `deleteOwn` → `bookmark_delete-own` + owner |
| GET | `/api/bookmarks` | `BookmarkController@findAll` | `auth:api` | `ListBookmarkRequest::authorize()` → `Gate::allows('listOwn', Bookmark::class)` → policy `listOwn` → `bookmark_list-own` |

Notes:
- Update and delete requests load the row inside `authorize()` via `BookmarkRequest::getBookmark()` = `Bookmark::findOrFail($this->route('id'))` (`src/Http/Requests/BookmarkRequest.php:12`), so a missing id answers 404 before the policy runs (tests `testUpdateBookmarkNotFound`, `testDeleteBookmarkNotFound` assert this).
- The admin `update`/`delete` policies do not check ownership; the learner `updateOwn`/`deleteOwn` do (`BookmarkPolicy::isOwner`, `src/Policies/BookmarkPolicy.php:55`).
- Learner create ignores a submitted `user_id` (`CreateBookmarkRequest::toDto()` builds the DTO without it; the DTO defaults `userId` to `auth()->id()`), admin create/update require it (`user_id` rule `required|integer|exists:users,id`).
- Swagger annotations for all eight operations: `src/Http/Controllers/Swagger/AdminBookmarkControllerSwagger.php` (254 lines, operationIds `admin.bookmarks.post`, `admin.bookmarks.by-id.patch`, `admin.bookmarks.by-id.delete`, `admin.bookmarks.get`, tag "Admin Bookmarks") and `src/Http/Controllers/Swagger/BookmarkControllerSwagger.php` (255 lines, operationIds `bookmarks.post`, `bookmarks.by-id.patch`, `bookmarks.by-id.delete`, `bookmarks.get`, tag "Bookmarks"); both declare `security={{"passport": {}}}`. The GET annotations document query parameters `order_by` (enum `created_at|id|value`), `order` (enum `ASC|DESC`), `page`, `per_page`, `has_value`, `bookmarkable_id`, `bookmarkable_type`, `bookmarkable_ids`, `user_id`, `skip`.

## Models

### Bookmark (`src/Models/Bookmark.php`, 56 lines)

- Table: `bookmarks` (Eloquent default from the class name).
- Columns (from the two migrations, see Migrations):
  - `id` — big integer, autoincrement, primary key (`$table->id()`).
  - `value` — text, nullable (created NOT NULL in 2023_02_23, changed to nullable in 2023_03_20).
  - `bookmarkable_type` — string (created by `$table->morphs('bookmarkable')`).
  - `bookmarkable_id` — unsigned big integer (created by `$table->morphs('bookmarkable')`; indexed).
  - `user_id` — unsigned big integer, foreign key constrained to `users` (`foreignId('user_id')->constrained('users')`).
  - `created_at`, `updated_at` — timestamps.
- Mass assignment: `protected $guarded = ['id']` (line 40) — everything except `id` is fillable.
- Morph-alias storage: `$morphTypeColumns = ['bookmarkable_type']` (line 37) with the core trait `HasMorphTypeColumns` (line 33), which merges a `Ulams\Core\Models\Casts\MorphType` cast onto the column, swaps in `Ulams\Core\Models\MorphTypeBuilder` (queries on the column accept alias or class name) and `Ulams\Core\Models\Relations\MorphToAlias` (eager loading groups by the stored alias). The database stores the morph alias (e.g. `topic`, `course` — registered by the courses package, `Ulams\Courses\UlamsCourseServiceProvider::MORPH_ALIASES`), the attribute and the API show the class name (see `Ulams\Core\Support\MorphMap`).
- Relations:
  - `user()` — `belongsTo(User::class)` (line 42), target `Ulams\Bookmarks\Models\User` (this package).
  - `bookmarkable()` — `morphTo()` (line 47), owner columns `bookmarkable_type`/`bookmarkable_id`. No inverse relation to `Bookmark` exists in any other package (grep for `Ulams\Bookmarks` found none).
- Casts: only the merged `MorphType` cast on `bookmarkable_type` (via the trait). No other `$casts`.
- Soft deletes: none. Scopes: none. Observers: none.
- Factory: `database/factories/BookmarkFactory.php` (namespace `Ulams\Bookmarks\Database\Factories`) — `value` = faker word; `user_id` = `Ulams\Core\Models\User` factory with a unique faker email; `bookmarkable_type` = a random non-existent class string `Ulams\<Word><N>\Models\<Word><N>`; `bookmarkable_id` = `faker->numberBetween(1)`. `newFactory()` (line 52) returns it.

### User (`src/Models/User.php`, 21 lines)

- Empty subclass of `Ulams\Core\Models\User` (table `users`). Used only as the `user()` relation target and in `UserResource`.
- The core user model (for context, `api/packages/core/src/Models/User.php`): `Authenticatable` + `MustVerifyEmail` + Passport `OAuthenticatable`; traits `Notifiable`, `HasRoles` (Spatie), `HasApiTokens` (Passport), `HasFactory`; `$guarded = ['id']`; hidden `password`, `remember_token`, `password_reset_token`; appends `avatar_url`; casts `is_active`, `onboarding_completed` to boolean; `getMorphClass()` returns the `user` morph alias.
- Tests authenticate as `Ulams\Auth\Models\User` (the auth package's user, which extends the core user and adds `SoftDeletes` and more), set via `auth.providers.users.model` in `tests/TestCase.php:32`.

## Migrations

Two, in order:

1. `database/migrations/2023_02_23_125723_create_bookmarks_table.php` (24 lines) — creates `bookmarks`: `id()` big integer PK, `text('value')` NOT NULL, `morphs('bookmarkable')` (`bookmarkable_type` string + `bookmarkable_id` unsignedBigInteger, indexed), `foreignId('user_id')->constrained('users')`, `timestamps()`. `down()` drops the table.
2. `database/migrations/2023_03_20_140703_make_value_field_nullable_in_bookmarks_table.php` (22 lines) — alters `bookmarks.value` to nullable (`text('value')->change()->nullable()`); `down()` sets it back to NOT NULL.

## Services

### BookmarkService (`src/Services/BookmarkService.php`, 59 lines)

Implements `BookmarkServiceContract`; registered as a singleton for the contract in `UlamsBookmarksServiceProvider::$singletons`. Constructor injects `BookmarkRepositoryContract`.

- `create(CreateBookmarkDto $dto): Bookmark` — `repository->create($dto->toArray())`.
- `update(UpdateBookmarkDto $dto): Bookmark` — `repository->update($dto->toArray(), $dto->getId())`.
- `delete(int $id): void` — `repository->delete($id)`.
- `findAll(CriteriaDto $criteria, PageDto $page, OrderDto $order): LengthAwarePaginator` — `repository->findAll($criteria->toArray(), $page->getPerPage(), $order->getOrderDirection(), $order->getOrderBy())`.
- `findAllUser(CriteriaDto $criteria, PageDto $page, OrderDto $order): LengthAwarePaginator` — same but `repository->findAllUser(auth()->id(), ...)`.

### BookmarkRepository (`src/Repositories/BookmarkRepository.php`, 42 lines)

Extends `Ulams\Core\Repositories\BaseRepository`, implements `BookmarkRepositoryContract`; singleton for the contract.

- `getFieldsSearchable(): array` — returns `[]`.
- `model(): string` — returns `Bookmark::class`.
- `findAll(?array $criteria, ?int $perPage = 15, ?string $orderDirection = 'desc', ?string $orderColumn = 'id'): LengthAwarePaginator` — `with('user')`, applies criteria (core `BaseRepository::applyCriteria` runs each `Criterion` object), `orderBy($orderColumn, $orderDirection)`, `paginate($perPage)`.
- `findAllUser(int $userId, ...same defaults...)` — same plus `where('user_id', '=', $userId)`.

Inherited from core `BaseRepository` (used by the service): `create(array)` (newInstance+save), `update(array, int)` (findOrFail+fill+save), `delete(int)` (findOrFail+delete).

### Contracts

- `src/Repositories/Contracts/BookmarkRepositoryContract.php` (13 lines) — extends core `BaseRepositoryContract`; declares `findAll`, `findAllUser`.
- `src/Services/Contracts/BookmarkServiceContract.php` (24 lines) — declares `create`, `update`, `delete`, `findAll`, `findAllUser`.

### DTOs (`src/Dtos/`)

- `CreateBookmarkDto.php` (66 lines) — implements core `DtoContract` + `InstantiateFromRequest`. Fields: `?string $value`, `int $userId` (constructor defaults it to `auth()->id()` when null), `string $bookmarkableType`, `int $bookmarkableId`. `toArray()` returns `value`, `user_id`, `bookmarkable_type`, `bookmarkable_id`. `instantiateFromRequest` reads `value`, `bookmarkable_type`, `bookmarkable_id`, `user_id` from the request input.
- `UpdateBookmarkDto.php` (40 lines) — extends `CreateBookmarkDto`, adds `int $id`; `toArray()` appends `id`; `instantiateFromRequest` reads `id` from `route('id')`.
- `CriteriaDto.php` (47 lines) — extends core `Ulams\Core\Dtos\CriteriaDto` (holds a `Collection` of `Criterion` objects; `toArray()` returns them). `instantiateFromRequest` builds criteria:
  - `has_value` present → `NotNullCriterion('value')` when truthy else `IsNullCriterion('value')`.
  - `user_id` → `EqualCriterion('user_id', ...)` only when the user `can(bookmark_list)` AND NOT `can(bookmark_list-own)` AND `user_id` is present (line 31) — i.e. admins can filter by user, students cannot (their list is already scoped by `findAllUser`).
  - `bookmarkable_type` + `bookmarkable_ids` → `EqualCriterion('bookmarkable_type')` + `InCriterion('bookmarkable_id', ...)`.
  - `bookmarkable_type` + `bookmarkable_id` → two `EqualCriterion`s.
  - `bookmarkable_type` alone (no id/ids) → `EqualCriterion('bookmarkable_type')`.
  - Criteria compare through `MorphMap::queryValue` (core `EqualCriterion`), so a class name in `bookmarkable_type` is compared as its alias.
- `OrderDto.php` (43 lines) — `orderBy` defaults `'id'`, `orderDirection` defaults `'desc'`; reads request `order_by` and `order`.
- `PageDto.php` (56 lines) — `skip`/`perPage`; `per_page` defaults to `config('paginate.default.limit', 15)`; when `page` is present, `skip` defaults to `(page - 1) * per_page`, otherwise `skip` defaults to `config('paginate.default.limit', 0)` (line 42 — note the odd fallback of the same config key, which is unset, so 0).

### Policy (`src/Policies/BookmarkPolicy.php`, 58 lines)

Registered in `src/Providers/AuthServiceProvider.php` (18 lines) as `protected $policies = [BookmarkPolicy::class]` (lines 10-12) — note: no model key, unlike other packages which use `[Model::class => Policy::class]` (see Unknowns). Methods (each returns `$user->can(<permission>)`):

- `createOwn(User $user): bool` — `bookmark_create-own`.
- `updateOwn(User $user, Bookmark $bookmark): bool` — `bookmark_update-own` AND `isOwner`.
- `deleteOwn(User $user, Bookmark $bookmark): bool` — `bookmark_delete-own` AND `isOwner`.
- `listOwn(User $user): bool` — `bookmark_list-own`.
- `create(User $user): bool` — `bookmark_create`.
- `update(User $user, Bookmark $bookmark): bool` — `bookmark_update` (no ownership check).
- `delete(User $user, Bookmark $bookmark): bool` — `bookmark_delete` (no ownership check).
- `list(User $user): bool` — `bookmark_list`.
- `isOwner(Bookmark $bookmark): bool` (private) — `$bookmark->user_id === auth()->id()`.

The `User` type in the policy is `Ulams\Auth\Models\User` (auth package).

### Requests (`src/Http/Requests/`)

- `BookmarkRequest.php` (19 lines, abstract) — `getBookmark(): Bookmark` = `Bookmark::findOrFail($this->route('id'))`; empty `rules()`.
- `CreateBookmarkRequest.php` (56 lines) — `authorize()`: `Gate::allows('createOwn', Bookmark::class)`. Rules: `value` nullable|string, `bookmarkable_id` required|integer, `bookmarkable_type` required|string. `toDto()`: `new CreateBookmarkDto(value, bookmarkable_type, bookmarkable_id)` — no `user_id`, so the DTO uses `auth()->id()`.
- `UpdateBookmarkRequest.php` (33 lines) — `authorize()`: `Gate::allows('updateOwn', $this->getBookmark())`. Same rules. `toDto()`: `new UpdateBookmarkDto(route('id'), value, bookmarkable_type, bookmarkable_id)` — no `user_id`, so an update resets `user_id` to the current user (test `testUpdateBookmarkExceptUser`).
- `DeleteBookmarkRequest.php` (18 lines) — `authorize()`: `Gate::allows('deleteOwn', $this->getBookmark())`. `getId()`: `route('id')`.
- `ListBookmarkRequest.php` (38 lines) — extends `FormRequest` directly (not `BookmarkRequest`). `authorize()`: `Gate::allows('listOwn', Bookmark::class)`. Empty rules. `getPage()`/`getOrder()`/`getCriteria()` build the DTOs from the request.
- `AdminCreateBookmarkRequest.php` (58 lines) — `authorize()`: `Gate::allows('create', Bookmark::class)`. Rules: the three above plus `user_id` required|integer|exists:users,id. `toDto()`: `CreateBookmarkDto::instantiateFromRequest($this)` (includes `user_id`).
- `AdminUpdateBookmarkRequest.php` (29 lines) — `authorize()`: `Gate::allows('update', $this->getBookmark())`. Rules: the three above plus `user_id` required|integer|exists:users,id. `toDto()`: `UpdateBookmarkDto::instantiateFromRequest($this)`.
- `AdminDeleteBookmarkRequest.php` (18 lines) — `authorize()`: `Gate::allows('delete', $this->getBookmark())`. `getId()`: `route('id')`.
- `AdminListBookmarkRequest.php` (32 lines) — extends `BookmarkRequest`. `authorize()`: `Gate::allows('list', Bookmark::class)`. `getPage()`/`getOrder()`/`getCriteria()`.

### Resources (`src/Http/Resources/`)

- `BookmarkResource.php` (51 lines) — `toArray()` returns `id`, `value`, `user` (`UserResource`), `bookmarkable`, `bookmarkable_id`, `bookmarkable_type`. The `bookmarkable` key: builds the class name `\Ulams\Bookmarks\Http\Resources\<class_basename(bookmarkable_type)>Resource` (line 33) and renders it only when that class exists AND the morph target class exists AND `$this->bookmarkable` is loaded; otherwise `null`. Only `TopicResource` exists in this package, so only topic bookmarks render a nested object.
- `TopicResource.php` (22 lines) — `id`, `title`, `type` (= `topicable_type`), `lesson_id` (`lesson?->getKey()`), `course_id` (`lesson?->course?->getKey()`), `course_title`. Reads the courses package models through the relation.
- `UserResource.php` (42 lines) — `id`, `first_name`, `last_name` (Swagger schema `UserBookmarkResource`).

### Provider (`src/UlamsBookmarksServiceProvider.php`, 55 lines)

- `CONFIG_KEY = 'ulams_bookmarks'`; `$singletons` = service + repository contract bindings.
- `register()`: merges `src/config.php` as `ulams_bookmarks`; registers `Ulams\Bookmarks\Providers\AuthServiceProvider` and `Ulams\Auth\UlamsAuthServiceProvider`.
- `boot()`: loads `routes.php`; in console loads migrations from `database/migrations` and publishes the config to `config/ulams_bookmarks.php` (tag `ulams_bookmarks.config`).
- Registered in `api/config/app.php:179`.

## Events, listeners, jobs, commands, schedule

None in the package: no `dispatch`, no queued jobs, no listeners, no artisan commands, no schedule (no `Events/`, `Listeners/`, `Jobs/`, `Console/` directories; grep over `src/` found none).

Indirect behaviour to be aware of when porting:

- The courses package listens to `eloquent.created/updated/deleted: Ulams*` and calls `ResponseCacheTags::clearFor(class)` (`api/packages/courses/src/Providers/EventServiceProvider.php:22-28`). `Ulams\Bookmarks\Models\Bookmark` matches `Ulams*`, and the IGNORED list contains `'Ulams\\BookmarksNotes\\'` (`api/packages/courses/src/Support/ResponseCacheTags.php:41`) which does NOT match the real namespace `Ulams\Bookmarks\` — so bookmark writes currently clear both response-cache tags (`catalogue` + `progress`) instead of being ignored (see Unknowns).
- `BookmarkPermissionSeeder` is invoked from `api/database/seeds/PermissionsSeeder.php:107` (and directly by every test's `setUp`).

## Cross-package dependencies

Uses of other packages by `bookmarks_notes`:

| Other package | Classes used | For what | Kind of use |
|---|---|---|---|
| core (`Ulams\Core`) | `Models\Concerns\HasMorphTypeColumns` | trait used by `Bookmark`; morph-alias storage for `bookmarkable_type` (brings `Casts\MorphType`, `MorphTypeBuilder`, `Relations\MorphToAlias`, `Support\MorphMap`) | hard (trait) |
| core | `Repositories\BaseRepository`, `Repositories\Contracts\BaseRepositoryContract` | `BookmarkRepository` extends/implements; `create`/`update`/`delete`/`applyCriteria` | hard |
| core | `Http\Controllers\UlamsBaseController` | both controllers extend (`sendResponseForResource`, `sendSuccess`) | hard |
| core | `Enums\BasicEnum` | `BookmarkPermissionEnum` extends | hard |
| core | `Dtos\Contracts\DtoContract`, `Dtos\Contracts\InstantiateFromRequest`, `Dtos\CriteriaDto` | DTO interfaces; `CriteriaDto` extends the core one | hard |
| core | `Repositories\Criteria\Criterion` + `Primitives\EqualCriterion`, `InCriterion`, `IsNullCriterion`, `NotNullCriterion` | filter criteria objects | hard |
| core | `Models\User` | parent of the package `User` model; used by `BookmarkFactory` | hard (inheritance) |
| core | `Tests\TestCase`, `Tests\CreatesUsers` (`makeStudent`/`makeAdmin`, `Enums\UserRole`) | test base and user helpers | tests |
| auth (`Ulams\Auth`) | `UlamsAuthServiceProvider` | registered by the bookmarks provider in `register()`; attaches token-scope/audit middleware to all package routes | hard (provider) |
| auth | `Models\User` | parameter type in `BookmarkPolicy`; the users model configured in tests | type hint + tests |
| courses (`Ulams\Courses`) | `UlamsCourseServiceProvider` (registers morph aliases `course`, `lesson`, `topic`), `Models\Course`, `Models\Lesson`, `Models\Topic` | tests register the provider and create course/lesson/topic bookmarks; `TopicResource` reads `lesson`/`course` of the bookmarkable | tests + resource relation |
| spatie/laravel-permission (3rd party) | `Models\Permission`, `Models\Role` | `BookmarkPermissionSeeder`; `PermissionServiceProvider` in tests | hard (seeder) + tests |
| laravel/passport (3rd party) | `PassportServiceProvider` | tests; `auth:api` guard | tests + guard |

Packages that use `bookmarks_notes` (found by grepping `Ulams\Bookmarks` and `bookmark` across `api/`):

| Package / location | What it uses | Kind of use |
|---|---|---|
| api root | `config/app.php:179` registers `UlamsBookmarksServiceProvider`; `database/seeds/PermissionsSeeder.php:107` calls `BookmarkPermissionSeeder` | provider + seeder |
| auth | `resources/token-scopes.php:147` (`api/admin/bookmarks*` → `courses`), `:230` (`api/bookmarks*` → `learner`); `resources/token-scopes.json:476,752` | route-pattern scope map (data, not a class reference) |
| courses | `src/Support/ResponseCacheTags.php:41` lists `'Ulams\\BookmarksNotes\\'` in IGNORED — stale: does not match the real `Ulams\Bookmarks\` namespace | string prefix match (currently ineffective) |
| any other package | none — no package imports `Ulams\Bookmarks\*` (grep over `api/packages` excluding this package found no matches); no model in any package owns a `bookmarks()` relation | — |

## Third-party libraries

- `spatie/laravel-permission` — roles and permissions on guard `api`: `Permission::findOrCreate` / `Role::findOrCreate` / `givePermissionTo` in `BookmarkPermissionSeeder`; `PermissionServiceProvider` in tests.
- `laravel/passport` — the `auth:api` guard; `PassportServiceProvider` in tests.
- `orchestra/testbench` — test harness, via `Ulams\Core\Tests\TestCase` (its comment says sqlite :memory:).
- `fzaninotto/faker` (Faker) — `BookmarkFactory` and the `BookmarkTesting` trait (`WithFaker`).
- `bensampo/laravel-enum` — indirect: `BookmarkPermissionEnum` extends `Ulams\Core\Enums\BasicEnum`, which extends `BenSampo\Enum\Enum` (the package itself only uses the constants and `asArray()` via the seeder).

## Config, settings, permissions, translations

- Config file `src/config.php` (4 lines): an empty array (`return [];`). Merged as `ulams_bookmarks` (`UlamsBookmarksServiceProvider::CONFIG_KEY`), publishable to `config/ulams_bookmarks.php` (tag `ulams_bookmarks.config`). Nothing in the package reads any key from it.
- `PageDto` reads `config('paginate.default.limit', 15)` (lines 32, 42). There is no `paginate.php` in `api/config/` (only `paginate_count` in `app.php`, unrelated), so the fallback 15 is always used (see Unknowns).
- Permissions (guard `api`, `src/Enums/BookmarkPermissionEnum.php`): `bookmark_create`, `bookmark_update`, `bookmark_delete`, `bookmark_list` (granted to role `admin`); `bookmark_create-own`, `bookmark_update-own`, `bookmark_delete-own`, `bookmark_list-own` (granted to role `student`). `BookmarkPermissionSeeder` creates all eight and grants them to the `admin` and `student` roles (roles created with `findOrCreate` on guard `api`). The seeder is called from `api/database/seeds/PermissionsSeeder.php:107`.
- Translations: none — the package has no `resources/` directory (only `LICENSE`, `README.md`, `ADMIN.md` at its root).
- Token scopes (auth package, not this package's config): `api/bookmarks*` → `learner`, `api/admin/bookmarks*` → `courses` (`api/packages/auth/resources/token-scopes.php:147,230`).

## Tests

All tests extend `tests/TestCase.php` (40 lines, 0 test methods): extends `Ulams\Core\Tests\TestCase` (Orchestra Testbench); registers Spatie `PermissionServiceProvider`, `PassportServiceProvider`, `UlamsAuthServiceProvider`, `UlamsBookmarksServiceProvider` and `Ulams\Courses\UlamsCourseServiceProvider` (for the `course`/`lesson`/`topic` morph aliases); sets `auth.providers.users.model` to `Ulams\Auth\Models\User`; uses `DatabaseTransactions`. `tests/BookmarkTesting.php` (47 lines, 0 test methods) is a trait: `bookmarkTable()`, `bookmarkPayload()` (random non-existent `bookmarkable_type` `Ulams\<Word><N>\Models\<Word><N>`), `prepareUri()`. Every test file seeds `BookmarkPermissionSeeder` in `setUp`. All need only a database (Testbench sqlite :memory: by default; per AGENTS.md CI runs PHPUnit against postgres in the API container); no other external services.

- `tests/Api/BookmarkCreateApiTest.php` (108 lines, 6 test methods + 1 data provider): `testCreateBookmark` (student POST → 201, row with own `user_id`), `testCreateBookmarkNullableValue` (value null accepted), `testCreateBookmarkExceptUserId` (submitted `user_id=123` ignored, row keeps the student), `testCreateBookmarkInvalidData` (4 cases: `bookmarkable_id` string/null, `bookmarkable_type` 123/null → 422 with validation errors), `testCreateBookmarkForbidden` (user without role → 403), `testCreateBookmarkUnauthorized` (no token → 401).
- `tests/Api/BookmarkUpdateApiTest.php` (125 lines, 8 test methods + 1 data provider): `testUpdateBookmark`, `testUpdateBookmarkNullableValue`, `testUpdateBookmarkExceptUser` (student cannot change `user_id`), `testUpdateBookmarkInvalidData` (4 cases → 422), `testUpdateBookmarkNotFound` (404), `testUpdateBookmarkNotOwner` (another student's bookmark → 403), `testUpdateBookmarkForbidden` (no role → 403), `testUpdateBookmarkUnauthorized` (401).
- `tests/Api/BookmarkDeleteApiTest.php` (57 lines, 5 test methods): `testDeleteBookmark` (own → 200), `testDeleteBookmarkNotFound` (404), `testDeleteBookmarkNotOwner` (403), `testDeleteBookmarkForbidden` (403), `testDeleteBookmarkUnauthorized` (401).
- `tests/Api/BookmarkIndexApiTest.php` (337 lines, 5 test methods + 2 data providers): `testIndexBookmarkFilters` (6 cases: `has_value=0`/`1`, no filter, `bookmarkable_type`, `bookmarkable_type`+`bookmarkable_id`, `bookmarkable_type`+`bookmarkable_ids[]`; asserts response structure `id`, `value`, `user.{id,first_name,last_name}`, `bookmarkable`, `bookmarkable_id`, `bookmarkable_type`), `testIndexBookmarkFiltersSkipUserIdFilter` (student's `user_id` filter ignored, only own rows), `testIndexBookmarkTopic` (bookmarkable `Ulams\Courses\Models\Topic` renders nested `id`, `title`, `type`, `lesson_id`, `course_id` via `TopicResource`), `testIndexBookmarkPagination` (`per_page=10`, `page=3`, `meta.total`), `testIndexBookmarkOrder` (4 cases: `order_by` id/value × asc/desc).
- `tests/Api/AdminBookmarkCreateApiTest.php` (96 lines, 5 test methods + 1 data provider): `testCreateBookmark` (admin sets another user's `user_id` → 201), `testCreateBookmarkNullableValue`, `testCreateBookmarkInvalidData` (4 cases → 422), `testCreateBookmarkForbidden` (403), `testCreateBookmarkUnauthorized` (401).
- `tests/Api/AdminBookmarkUpdateApiTest.php` (128 lines, 7 test methods + 1 data provider): `testUpdateBookmark`, `testUpdateBookmarkNullableValue`, `testUpdateBookmarkUpdateUser` (admin reassigns `user_id` to another student), `testUpdateBookmarkInvalidData` (4 cases → 422), `testUpdateBookmarkNotFound` (404), `testUpdateBookmarkForbidden` (403), `testUpdateBookmarkUnauthorized` (401).
- `tests/Api/AdminBookmarkDeleteApiTest.php` (57 lines, 5 test methods): `testDeleteBookmark` (200), `testDeleteBookmarkNotFound` (404), `testDeleteBookmarkNotOwner` (admin deletes someone else's bookmark → 200), `testDeleteBookmarkForbidden` (403), `testDeleteBookmarkUnauthorized` (401).
- `tests/Api/AdminBookmarkIndexApiTest.php` (290 lines, 4 test methods + 2 data providers): `testIndexBookmarkFilters` (same 6 filter cases as the learner index, across all users), `testIndexBookmarkFilterByUserId` (admin filters by `user_id` → only that student's rows), `testIndexBookmarkPagination` (`per_page=10`, `page=4`, `meta.total=35`), `testIndexBookmarkOrder` (4 order cases).

Total: 45 test methods across 8 files.

## Proposed task split

Line counts from the package listing; total 3070.

1. **migrations+models** (148 lines) — `database/migrations/2023_02_23_125723_create_bookmarks_table.php` (24), `database/migrations/2023_03_20_140703_make_value_field_nullable_in_bookmarks_table.php` (22), `src/Models/Bookmark.php` (56), `src/Models/User.php` (21), `database/factories/BookmarkFactory.php` (25). Depends on: nothing in this package; must replicate the core morph-alias convention (`bookmarkable_type` stored as the morph alias, e.g. `topic`/`course`/`user`, exposed as the class name — see `HasMorphTypeColumns`/`MorphType`/`MorphTypeBuilder`/`MorphToAlias`/`MorphMap` in core).
2. **services** (428 lines) — `src/Services/BookmarkService.php` (59), `src/Services/Contracts/BookmarkServiceContract.php` (24), `src/Repositories/BookmarkRepository.php` (42), `src/Repositories/Contracts/BookmarkRepositoryContract.php` (13), `src/Dtos/CreateBookmarkDto.php` (66), `src/Dtos/UpdateBookmarkDto.php` (40), `src/Dtos/CriteriaDto.php` (47), `src/Dtos/OrderDto.php` (43), `src/Dtos/PageDto.php` (56), `src/Enums/BookmarkPermissionEnum.php` (38). Depends on: task 1. Note the criteria semantics (has_value, user_id only for non-own listers, bookmarkable_type/id/ids) and that `bookmarkable_type` comparisons must accept alias or class name.
3. **handlers+routes** (1185 lines) — `src/Http/Controllers/BookmarkController.php` (51), `src/Http/Controllers/AdminBookmarkController.php` (51), `src/Http/Requests/BookmarkRequest.php` (19), `src/Http/Requests/CreateBookmarkRequest.php` (56), `src/Http/Requests/UpdateBookmarkRequest.php` (33), `src/Http/Requests/DeleteBookmarkRequest.php` (18), `src/Http/Requests/ListBookmarkRequest.php` (38), `src/Http/Requests/AdminCreateBookmarkRequest.php` (58), `src/Http/Requests/AdminUpdateBookmarkRequest.php` (29), `src/Http/Requests/AdminDeleteBookmarkRequest.php` (18), `src/Http/Requests/AdminListBookmarkRequest.php` (32), `src/Http/Resources/BookmarkResource.php` (51), `src/Http/Resources/TopicResource.php` (22), `src/Http/Resources/UserResource.php` (42), `src/Policies/BookmarkPolicy.php` (58), `src/Providers/AuthServiceProvider.php` (18), `src/routes.php` (23), `src/UlamsBookmarksServiceProvider.php` (55), `src/config.php` (4), `src/Http/Controllers/Swagger/AdminBookmarkControllerSwagger.php` (254), `src/Http/Controllers/Swagger/BookmarkControllerSwagger.php` (255). Depends on: tasks 1-2. Response envelope: `UlamsBaseController::sendResponseForResource`/`sendSuccess` (core) — `{success, message, data}` with `meta` for paginators, 201 on create. Update/delete load the row with `findOrFail` inside `authorize()` (404 before policy).
4. **jobs+listeners+commands** (24 lines) — `database/seeders/BookmarkPermissionSeeder.php` (24). The package has no events, listeners, jobs, commands or schedule; this task covers the only remaining non-HTTP code (permission/role seeding, guard `api`, called from `api/database/seeds/PermissionsSeeder.php:107`). Depends on: task 2 (permission names).
5. **tests** (1285 lines) — `tests/TestCase.php` (40), `tests/BookmarkTesting.php` (47), `tests/Api/BookmarkCreateApiTest.php` (108), `tests/Api/BookmarkUpdateApiTest.php` (125), `tests/Api/BookmarkDeleteApiTest.php` (57), `tests/Api/BookmarkIndexApiTest.php` (337), `tests/Api/AdminBookmarkCreateApiTest.php` (96), `tests/Api/AdminBookmarkUpdateApiTest.php` (128), `tests/Api/AdminBookmarkDeleteApiTest.php` (57), `tests/Api/AdminBookmarkIndexApiTest.php` (290). Depends on: tasks 1-4. Needs a database; no external services. The index tests need the courses morph aliases (`course`, `lesson`, `topic`) and the `TopicResource` nested rendering.

## Unknowns

- Policy registration: `src/Providers/AuthServiceProvider.php` uses `protected $policies = [BookmarkPolicy::class]` (no model key), unlike other packages (`[Model::class => Policy::class]`). How `Gate::allows('createOwn', Bookmark::class)` resolves the policy in the installed Laravel version (`laravel/framework: ^13.35`) could not be verified — `api/vendor/` is not present in this workspace. The tests pin the observable behaviour (403 without the permission, 2xx with it), so the Go port only needs the semantics, but the exact resolution mechanism is unconfirmed.
- `ResponseCacheTags::IGNORED` (courses) contains `'Ulams\\BookmarksNotes\\'`, which does not match the package's real namespace `Ulams\Bookmarks\`; bookmark writes therefore appear to clear both response-cache tags rather than being ignored. Whether the entry is stale (namespace renamed) or the Go port should treat bookmarks as ignored is unclear.
- `config('paginate.default.limit', 15)` in `PageDto`: no `paginate` config file exists in `api/config/`, so the fallback 15 is always used; whether a vendor package publishes such a config could not be checked (vendor not readable). The odd `config('paginate.default.limit', 0)` fallback for `skip` (line 42) likewise always yields 0.
- `BookmarkFactory` and `BookmarkTesting::bookmarkPayload()` generate `bookmarkable_type` values like `Ulams\Word12\Models\Word12` that are not real classes, so `bookmarkable` serialises as `null` unless a test passes a real type (e.g. `Ulams\Courses\Models\Topic`). The factory's `bookmarkable_id` is `faker->numberBetween(1)` (random).
- `UpdateBookmarkDto::toArray()` includes `id`, and `BaseRepository::update()` fills the model with it (harmless, `id` is the primary key).
- The learner update path resets `user_id` to the current user (the DTO defaults it to `auth()->id()` and the request does not validate `user_id`); whether this is intended (a student "re-owning" their bookmark) or a side effect is not documented.
- `BookmarkResource` renders a nested object only for bookmarkable types that have a `<Basename>Resource` class inside `Ulams\Bookmarks\Http\Resources\` (only `Topic` today). How the Go port should render other bookmarkable types (e.g. courses, lessons, or types from packages ported later) is not specified anywhere in the package.

INVENTORY-COMPLETE