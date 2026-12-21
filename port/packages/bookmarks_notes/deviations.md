# Deviations: api-go/bookmarksnotes

Deliberate differences between the Go port (`api-go/bookmarksnotes/`) and
the PHP application's behaviour. Each entry names the PHP behaviour, the Go
behaviour, and why. Written for task 100301 (the data layer); later tasks
(the HTTP layer, the service and repository, the policy and the permission
seeder) append to this file.

## 1. BookmarkFactory has no Go counterpart

- **PHP** — `Ulams\Bookmarks\Database\Factories\BookmarkFactory`
  (`api/packages/bookmarks_notes/database/factories/BookmarkFactory.php`)
  builds bookmarks with a faker word as the value, a core user with a unique
  faker email, a random non-existent `bookmarkable_type` class string and a
  random `bookmarkable_id`.
- **Go** — the tests construct `Bookmark` structs directly.
- **Why** — the Go port has no factory layer; a struct literal is the
  straightforward way to build a row in a test.

## 2. The morph-alias table is a local minimal copy of the core MorphMap

- **PHP** — `Ulams\Core\Support\MorphMap` holds the alias → class map every
  package registers into; the `MorphType` cast
  (`Ulams\Core\Models\Casts\MorphType`) merged onto
  `Bookmark::$morphTypeColumns` (`bookmarkable_type`) canonicalises class
  names to aliases on write and resolves aliases to class names on read, so
  the database stores the alias and the API shows the class name.
- **Go** — `api-go/bookmarksnotes/morph.go` holds `morphAliases`, a local
  map of the bookmark owners the PHP application maps (`course`, `lesson`,
  `topic` from the courses package and `user` from core), and the two
  helpers `canonicalMorphType` (PHP `MorphMap::canonical`) and
  `morphClassOf` (PHP `MorphMap::classOf`). Unknown values pass through
  unchanged, the way PHP passes unmapped values through.
- **Why** — the compat package has no morph helper yet (see
  `port/packages/compat/deviations.md`, "Not yet ported"), and the
  bookmarks package may not import an unported one. The full map belongs to
  the core port, and the compat package will carry the shared morph helper
  later; the local copy is the minimal piece the bookmarks data layer needs,
  following the same pattern as `api-go/tags/morph.go`. PHP's `aliasOf` also
  walks class parents (a subclass uses its nearest mapped ancestor's alias);
  the Go map matches exact class names only, which covers every value the
  PHP application stores for the bookmarks table.

## 3. The user() belongsTo and bookmarkable() morphTo relations are not ported

- **PHP** — `Bookmark::user()` returns `belongsTo(User::class)` and
  `Bookmark::bookmarkable()` returns `morphTo()`
  (`api/packages/bookmarks_notes/src/Models/Bookmark.php`, lines 42-48);
  the repository eager-loads `user` (`with('user')`).
- **Go** — the `Bookmark` model has no relation fields.
- **Why** — the handlers shape the response through a dedicated response
  struct (task 100303): the PHP `BookmarkResource` embeds a `UserResource`
  and a same-named resource class for the bookmarkable (only
  `TopicResource` exists, so only topics render), which the response struct
  reproduces field by field. The task decision of 100301 keeps the model a
  plain column mapping.

## 4. The User model has no Go counterpart

- **PHP** — `Ulams\Bookmarks\Models\User`
  (`api/packages/bookmarks_notes/src/Models/User.php`, 21 lines) is an empty
  subclass of `Ulams\Core\Models\User`, used only as the `user()` relation
  target and in `UserResource`.
- **Go** — the `app/models` package's `User` serves the same purpose.
- **Why** — an empty subclass carries no fields, table or behaviour of its
  own; the shared user model is the one the ported packages use.

## 5. The second migration guards on the column's nullability

- **PHP** — `MakeValueFieldNullableInBookmarksTable`
  (`api/packages/bookmarks_notes/database/migrations/2023_03_20_140703_make_value_field_nullable_in_bookmarks_table.php`)
  runs `text('value')->change()->nullable()` unconditionally; against a
  database the PHP migrator already ran it on, it is a no-op in effect.
- **Go** — the migration guards on the column's nullability in
  `information_schema` (the schema package has no nullability helper): a
  PHP-migrated database already holds the column nullable, so the migration
  is a no-op; against a database the first Go migration created it, the
  Alter runs.
- **Why** — the house pattern: every Go migration guards on the state it
  changes, so re-running the migrations changes nothing. The guard keeps the
  migration idempotent and makes the no-op explicit.

## 6. The morph-helper test lives in its own internal test file

- **PHP** — the package has no model-level PHPUnit tests; the morph-alias
  behaviour is covered by the feature tests through the HTTP layer.
- **Go** — the task named `models_test.go` for all four tests, but the
  morph helpers are unexported and an internal test file may not import
  `app/tests` (it imports `app/bootstrap`, which imports the package under
  test — an import cycle in the test build). The database tests live in
  `models_test.go` (`package bookmarksnotes_test`) and the helper test in
  `morph_internal_test.go` (`package bookmarksnotes`), the same split as
  `api-go/tags`.
- **Why** — the framework's import rule; the split keeps every test the task
  names.

## Modification to 3 (task 100302): the user() belongsTo relation is ported

- **PHP** — the repository eager-loads `user` (`with(['user'])`) and
  `BookmarkResource` renders `UserResource::make($this->user)`.
- **Go** — the `Bookmark` model now carries the `User *models.User`
  `belongs_to` relation and the service eager-loads it with `.With("user")`
  in `ListBookmarks` and `ListUserBookmarks`, the way the PHP repository
  does. The `bookmarkable()` morphTo remains unported: the handlers shape
  the response through a dedicated response struct (task 100303).
- **Why** — the task 100302 names the user relation as part of the list
  service; eager-loading it in the service matches the PHP data flow and
  leaves the handler only the response shaping. The shared `app/models.User`
  serves the empty `Ulams\Bookmarks\Models\User` subclass (deviation 4).

## 7. The service, repository and DTO layering collapses into Go service functions (task 100302)

- **PHP** — `BookmarkService` wraps `BookmarkRepository` (which extends the
  core `BaseRepository`: create, update, delete, applyCriteria) and the
  DTOs (`CreateBookmarkDto`, `UpdateBookmarkDto`, `CriteriaDto`,
  `OrderDto`, `PageDto`) translate the request input into service
  parameters.
- **Go** — `api-go/bookmarksnotes/service.go` holds the service functions
  (`CreateBookmark`, `UpdateBookmark`, `DeleteBookmark`, `ListBookmarks`,
  `ListUserBookmarks`); the DTOs are parameter structs (`BookmarkCriteria`,
  `BookmarkOrder` and the framework's `pagination.Page`); the repository
  methods are the service functions and the PHP service is a thin wrapper
  that adds nothing.
- **Why** — the house pattern (the skill, section 2.4): the PHP
  service/repository/DTO layering carries no behaviour the Go service
  functions do not, and one layer fewer is the straightforward port.

## 8. The permission enum constants are Go string constants (task 100302)

- **PHP** — `BookmarkPermissionEnum` is an enum class with the eight
  permission names plus the `studentPermissions`/`adminPermissions`
  groupings.
- **Go** — the constants live in `package.go` (task 100301):
  `PermissionCreate`, `PermissionUpdate`, `PermissionDelete`,
  `PermissionList` and their `-own` counterparts; no separate enum type.
- **Why** — Go string constants are the house pattern for permission names
  (the example package's `Permission`, the tags package); the enum class
  carries no behaviour beyond the names, and the groupings belong to the
  policy and the seeder (a later task).

## 9. The per-page default is hardcoded and the DTO's skip is dropped (task 100302)

- **PHP** — `PageDto::instantiateFromRequest` reads
  `config('paginate.default.limit', 15)`; the config key is unset in the
  PHP application, so the fallback 15 always applies. The `skip` the DTO
  computes is dead code in this flow: the service passes only
  `getPerPage()` to the repository, and the repository paginates.
- **Go** — the service hardcodes 15 as the default per-page
  (`defaultPerPage`): a `pagination.Page` without a size reads 15 rows.
  The page number resolves through the framework's paginator (a number
  below 1 is page 1), the way Laravel's resolver does.
- **Why** — the config key is unset, so the fallback is the only behaviour
  there is; hardcoding it removes a config read the PHP application never
  exercises. A request carrying `per_page=0` reads 15 rows in Go where PHP
  would paginate with a size of 0; the edge is unreachable in practice
  because the handler's `compat.PerPage` fallback answers 15 first.

## 10. The update DTO's `id` is a separate parameter (task 100302)

- **PHP** — `UpdateBookmarkDto::toArray()` includes `id` alongside the
  writable columns; the repository fills the model with it, which is
  harmless because the row is found by that same id.
- **Go** — `UpdateBookmark` takes `id` as a separate parameter and writes
  only the four writable columns (value, user_id, bookmarkable_type,
  bookmarkable_id).
- **Why** — the `id` in the payload is a no-op the Go service does not
  need to carry.

## 11. The order column is allow-listed (task 100302)

- **PHP** — `OrderDto` passes any `order_by` value through to Eloquent's
  `orderBy`; an unknown column fails as a database error (500).
- **Go** — the framework validates an order column against the model's
  struct and panics on a name it does not know, so `BookmarkOrder.apply`
  allow-lists the Bookmark model's columns and falls back to the `id`/`desc`
  defaults for an unknown column or a direction that is not `asc`, the way
  `compat.Order` does for the handlers.
- **Why** — the panic is the framework's contract for unknown columns; the
  allow-list keeps a bad `order_by` a fallback instead of a crash. The
  package's FormRequests do not validate `order_by`, so the fallback is
  the closest behaviour.

## 12. The criteria filters ride on non-nil pointers (task 100302)

- **PHP** — `CriteriaDto` reads the raw query parameters and applies a
  filter on PHP truthiness: a `user_id`, `bookmarkable_id` or
  `bookmarkable_ids` of `0` or `""` is falsy and applies no filter.
- **Go** — `BookmarkCriteria` applies a filter when its pointer is
  non-nil (or its slice non-empty); the handler (task 100303) reads the
  query parameters and passes nil for an absent or zero value, keeping the
  PHP truthiness at the boundary where the raw request is read.
- **Why** — typed pointers are the Go counterpart of "the parameter is
  present"; moving the truthiness check to the handler keeps the service
  free of request parsing.

## Parity (not deviations)

These were checked and match the PHP application:

- The `bookmarks` table columns and nullability: `id` bigint autoincrement
  primary key (`$table->id()` is bigint, like `table.ID()`), `value` text
  nullable after the second migration, `bookmarkable_type` (string, not
  null) and `bookmarkable_id` (unsigned big integer, not null, indexed) from
  `morphs('bookmarkable')`, `user_id` unsigned big integer with a foreign
  key to `users.id` (`foreignId('user_id')->constrained('users')`), and the
  `created_at`/`updated_at` timestamps.
- The migration names keep the PHP dates
  (`2023_02_23_125723_create_bookmarks_table`,
  `2023_03_20_140703_make_value_field_nullable_in_bookmarks_table`), and the
  migrator orders them so both run after the users table exists.
- The eight permission names `bookmark_create`, `bookmark_update`,
  `bookmark_delete`, `bookmark_list` and their `-own` counterparts
  (`api/packages/bookmarks_notes/src/Enums/BookmarkPermissionEnum.php`).
- The morph-alias convention: the database stores the alias, the API shows
  the class name; unmapped values pass through unchanged.
- The service semantics (task 100302): the default ordering is `id desc`
  and the default per-page is 15 (the PHP OrderDto and PageDto defaults);
  the `user` relation is eager-loaded in the list queries (the PHP
  repository's `with(['user'])`); the `bookmarkable_type` criteria
  comparison canonicalises class names to aliases (PHP's
  `MorphMap::queryValue`); `ListUserBookmarks` adds `where user_id = ?`
  on top of the criteria (PHP's `findAllUser`); a missing id answers the
  404 on update and delete (PHP's `findOrFail`); writes canonicalise the
  `bookmarkable_type` to its alias (the PHP model's MorphType cast).

## Not yet ported (later tasks)

- The HTTP layer: the eight endpoints of `BookmarkController` and
  `AdminBookmarkController` behind `auth:api` and the policy permissions
  (task 100303), including the response struct that reproduces
  `BookmarkResource`, `UserResource` and `TopicResource`.
- The policy (`BookmarkPolicy`) and the permission seeder
  (`BookmarkPermissionSeeder`, as the `bookmarks:permissions` seeder).
  The service, the repository and the DTOs are ported (task 100302; see
  deviations 7-12).
- The Swagger annotations (recorded in the inventory for a future OpenAPI
  task).