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

## Not yet ported (later tasks)

- The HTTP layer: the eight endpoints of `BookmarkController` and
  `AdminBookmarkController` behind `auth:api` and the policy permissions
  (task 100303), including the response struct that reproduces
  `BookmarkResource`, `UserResource` and `TopicResource`.
- The service and repository (`BookmarkService`, `BookmarkRepository` and
  their contracts), the DTOs, the policy (`BookmarkPolicy`) and the
  permission seeder (`BookmarkPermissionSeeder`, as the
  `bookmarks:permissions` seeder).
- The Swagger annotations (recorded in the inventory for a future OpenAPI
  task).