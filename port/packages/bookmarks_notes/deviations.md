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

## Resolution to 2 (task 000130): the aliases live in the core registry

- **PHP** — unchanged: `Ulams\Core\Support\MorphMap` holds the alias → class
  map; the `MorphType` cast canonicalises class names to aliases on write and
  resolves aliases to class names on read.
- **Go** — resolved: `api-go/bookmarksnotes/morph.go` is deleted. The four
  bookmark-owner aliases now live in `morphAliases` in `package.go` and are
  registered with the shared core registry (`core.Register`) during
  `Package.Register`, the way the PHP service providers register them into
  `MorphMap`. The service and the handlers read and write through
  `core.Canonical` (PHP `MorphMap::canonical`) and `core.ClassOf` (PHP
  `MorphMap::classOf`); there is no local helper. The stored `*_type` values
  and the class names in the JSON responses for the bookmark owners the
  package stores (`course`, `lesson`, `topic`, `user`) are unchanged. The
  shared registry also carries the aliases the other ported packages
  register (the tags package's `product`, `order`, `order_item`, `webinar`),
  so a bookmark carrying one of those types now resolves through the
  registry — matching PHP's global `MorphMap`, which the old local-only map
  did not; no bookmark the endpoints or seeders create carries one.
- **Why** — the core package now ports `MorphMap` (`api-go/core/morph.go`), so
  the bookmarks package imports the shared registry instead of keeping a local
  copy (the porting skill, section 3; `port/LARAVEL-GO-NOTES.md` section 13).
  The PHP bookmarks package registers no aliases of its own — the courses and
  core providers do — but those packages are not ported yet, so the bookmarks
  package registers the owners its `bookmarkable_type` column can hold; when
  the courses package is ported, its task registers the same aliases and the
  idempotent `core.Register` makes the overlap harmless.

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

## 13. The Swagger annotations have no Go counterpart (task 100303)

- **PHP** — `BookmarkControllerSwagger`
  (`api/packages/bookmarks_notes/src/Http/Controllers/Swagger/BookmarkControllerSwagger.php`,
  255 lines) carries the `@OA` annotations for the four learner endpoints;
  the operationIds are `bookmarks.post`, `bookmarks.by-id.patch`,
  `bookmarks.by-id.delete` and `bookmarks.get`.
- **Go** — the handlers carry no OpenAPI layer; the annotations are not
  ported.
- **Why** — the port has no OpenAPI layer yet. The operationIds are
  recorded here for a future OpenAPI task to pick up.

## 14. The policy and the auth service provider are replaced by middleware (task 100303)

- **PHP** — `BookmarkPolicy`
  (`api/packages/bookmarks_notes/src/Policies/BookmarkPolicy.php`) carries
  the eight checks (`createOwn`, `updateOwn`, `deleteOwn`, `listOwn` and
  their admin counterparts); `AuthServiceProvider`
  (`api/packages/bookmarks_notes/src/Providers/AuthServiceProvider.php`)
  registers the policy. The learner routes ride on `auth:api` and the
  policy's `-own` checks.
- **Go** — the permission checks ride on the routes as
  `permissions.Require("bookmark_create-own")`,
  `permissions.Require("bookmark_update-own")`,
  `permissions.Require("bookmark_delete-own")` and
  `permissions.Require("bookmark_list-own")` (the skill, section 3); the
  owner check (`isOwner`: `$bookmark->user_id === auth()->id()`) is a
  handler-level 403 with the body a denied PHP policy answers
  (`{"error": "This action is unauthorized."}`). There is no Go policy type
  and no auth service provider.
- **Why** — the house pattern: a Spatie permission name on the route
  replaces a policy check the middleware can express; the per-model owner
  rule the middleware cannot express is a handler-level check. The 403 body
  matches the PHP exception handler's rendering of a denied check.

## 15. The update and delete existence check answers 403 before 404 (task 100303)

- **PHP** — `UpdateBookmarkRequest::authorize()` and
  `DeleteBookmarkRequest::authorize()` run `Bookmark::findOrFail` (inside
  `BookmarkRequest::getBookmark()`) **before** the `Gate::allows` check, so
  an authenticated user without the permission gets a 404 for a missing id.
- **Go** — the `permissions.Require` middleware runs before the handler and
  answers the 403 first. To preserve the PHP order where the user holds the
  permission, the handler loads the row first (`model.FromRoute`, 404 when
  missing) and then checks the owner (403 when the user is not the owner).
- **Why** — the middleware cannot run the `findOrFail` the PHP request runs
  inside `authorize()`. The handler keeps the 404-before-403 order for a
  user who holds the permission; only the no-permission-plus-missing-id
  case differs (403 in Go where PHP answers 404), and that case is
  unreachable for a student who holds the `-own` permission.

## 16. The learner update resets user_id to the current user (task 100303)

- **PHP** — `UpdateBookmarkDto` defaults `user_id` to `auth()->id()` and
  `UpdateBookmarkRequest` does not validate `user_id`, so a learner update
  resets the row's owner to the current user; a submitted `user_id` is
  ignored.
- **Go** — the `Update` handler passes the current user's id to
  `ModifyBookmark`, which writes `user_id` from that parameter; the
  `UpdateBookmark` input struct does not carry `user_id`. The Go handler
  does the same as the PHP.
- **Why** — recorded because the task names it: the reset is a deliberate
  behaviour the Go handler reproduces, and the submitted `user_id` never
  reaches the row on the learner path.

## 17. The bookmarkable nested rendering switches on the morph alias (task 100303)

- **PHP** — `BookmarkResource::toArray` builds the class name
  `\Ulams\Bookmarks\Http\Resources\<Basename>Resource` from
  `class_basename($this->bookmarkable_type)` and renders it only when that
  class exists AND the morph target class exists AND the relation is
  loaded; otherwise `null`. Only `TopicResource` exists, so only topic
  bookmarks render a nested object.
- **Go** — the handler switches on the morph alias: for `topic` it fetches
  the topic data via the courses contract and renders the nested object; for
  anything else it renders `null`.
- **Why** — the Go port has no resource-class-by-convention layer; switching
  on the alias is the straightforward counterpart and produces the same
  answer (only topics render, everything else is null).

## 18. The courses contract is not provided yet; topic bookmarks render null (task 100303)

- **PHP** — `TopicResource` reads the topic's `lesson` and `lesson.course`
  and renders `id`, `title`, `type` (the `topicable_type`), `lesson_id`,
  `course_id` and `course_title`.
- **Go** — the handler reads the topic through `contracts.Courses`'
  `TopicData` method (added to `api-go/contracts/contracts.go` by this
  task). The courses package is not ported yet, so `contracts.Use` answers
  a `*contracts.MissingError` and the topic rendering falls back to `null`;
  the handler treats a missing provider or a not-found error as "no nested
  object". The tests supply a fake courses package (see `port/CONTRACTS.md`,
  "How a test supplies a fake").
- **Why** — the courses package is a later task; until it provides the
  implementation, topic bookmarks answer `bookmarkable: null`. The contract
  method and the fake let the handler and its tests land now.

## 19. The provider's config merge and publishes tags are not ported (task 100303)

- **PHP** — `UlamsBookmarksServiceProvider`
  (`api/packages/bookmarks_notes/src/UlamsBookmarksServiceProvider.php`)
  merges `config('ulams_bookmarks')` and registers `publishes` tags;
  `config.php` is an empty array.
- **Go** — the package's `Register` installs the routes, the migrations and
  the permission declarations; there is no config merge and no publishes
  tags.
- **Why** — the config file is an empty array and nothing reads it, so the
  merge carries no behaviour; the publishes tags are an artisan-publish
  concern the Go port has no counterpart for.

## 20. The response messages drop the trailing period and the list carries a message (task 100303)

- **PHP** — `BookmarkController` answers `'Bookmark created successfully.'`,
  `'Bookmark updated successfully.'` and `'Bookmark deleted successfully.'`
  (trailing periods), and `findAll` answers `sendResponseForResource` with
  an empty message (`""`).
- **Go** — the handlers answer `"Bookmark created successfully"`,
  `"Bookmark updated successfully"` and `"Bookmark deleted successfully"`
  (no trailing period), and the list answers `"Bookmarks fetched
  successfully"` (the task names these strings; they match the tags
  package's message style).
- **Why** — the task prompt gives the exact message strings; the trailing
  period is dropped and the list message is set, both client-visible
  differences from the PHP recorded here. The admin handlers (task 100304)
  answer the same message style: `"Bookmark created successfully"`,
  `"Bookmark updated successfully"`, `"Bookmark deleted successfully"` and
  `"Bookmarks fetched successfully"`, dropping the PHP trailing periods the
  same way.

## 21. The admin Swagger annotations have no Go counterpart (task 100304)

- **PHP** — `AdminBookmarkControllerSwagger`
  (`api/packages/bookmarks_notes/src/Http/Controllers/Swagger/AdminBookmarkControllerSwagger.php`,
  254 lines) carries the `@OA` annotations for the four admin endpoints; the
  operationIds are `admin.bookmarks.post`, `admin.bookmarks.by-id.patch`,
  `admin.bookmarks.by-id.delete` and `admin.bookmarks.get`.
- **Go** — the admin handlers carry no OpenAPI layer; the annotations are not
  ported.
- **Why** — the port has no OpenAPI layer yet (the same reason as deviation
  13 for the learner controller). The operationIds are recorded here for a
  future OpenAPI task to pick up.

## 22. The admin update and delete policies do not check ownership (task 100304)

- **PHP** — `BookmarkPolicy`
  (`api/packages/bookmarks_notes/src/Policies/BookmarkPolicy.php`) answers
  the admin checks (`update`, `delete`) without the `isOwner` check the
  learner checks carry, so an admin updates or deletes any bookmark.
- **Go** — the admin update and delete handlers carry no owner check (the
  learner handlers do); the admin permission checks ride on the routes as
  `permissions.Require`. The Go handlers do the same as the PHP.
- **Why** — recorded because the task names it: the absence of the owner
  check on the admin path is a deliberate behaviour the Go handler
  reproduces (parity), the contrast to the learner path's owner check
  (deviation 14).

## 23. The admin list's user_id filter is checked in the handler (task 100304)

- **PHP** — `CriteriaDto::instantiateFromRequest`
  (`api/packages/bookmarks_notes/src/Dtos/CriteriaDto.php`) applies the
  `user_id` filter only when `$request->user()->can(bookmark_list) &&
  !$request->user()->can(bookmark_list-own)` and the parameter is truthy.
- **Go** — the `AdminList` handler checks the same condition through the
  permissions package (`permissions.Can` for `bookmark_list` and
  `bookmark_list-own`) and passes `userID` to the service only when allowed;
  the service applies the equality filter. The Go handlers do the same as
  the PHP.
- **Why** — the condition is a per-user permission check the route middleware
  cannot express (the route requires `bookmark_list`, but the filter also
  depends on the absence of `bookmark_list-own`), so the handler carries it,
  the way the PHP CriteriaDto does.

## 24. The seeder is registered as `bookmarksnotes:permissions`; the root seeder is not ported (task 100305)

- **PHP** — `BookmarkPermissionSeeder`
  (`api/packages/bookmarks_notes/database/seeders/BookmarkPermissionSeeder.php`)
  is called from the root `PermissionsSeeder`
  (`api/database/seeds/PermissionsSeeder.php:107`), which runs every
  package's permission seeder in one place.
- **Go** — the seeder lives in `api-go/bookmarksnotes/seeders.go` and is
  registered with `app.Seeders` under the name `bookmarksnotes:permissions`
  (the Go package name prefix, the way the tags package registers
  `tags:permissions`); the Go application's seeder wiring calls the package
  seeders directly. The root `PermissionsSeeder` is not ported.
- **Why** — the Go port has no root seeder that aggregates the packages;
  each package registers its own seeders, which `db:seed` runs. The
  seeder's writes are the same find-or-create calls the PHP seeder makes.

## 25. The `student` role is created by the seeder (task 100305)

- **PHP** — `BookmarkPermissionSeeder` creates the `student` role with
  `Role::findOrCreate('student', 'api')` alongside the `admin` role.
- **Go** — the Go seeder creates both roles the same way (parity).
- **Why** — recorded because the task names it: the `student` role does not
  exist in the PHP application's base seed data either; the package seeder
  is what creates it, and the Go port reproduces that.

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

- The policy (`BookmarkPolicy`) is replaced by the permissions middleware
  and the handler-level owner check (deviation 14), not ported as a policy
  type. The permission seeder (`BookmarkPermissionSeeder`) is ported as the
  `bookmarksnotes:permissions` seeder (task 100305; deviations 24-25). The
  service, the repository and the DTOs are ported (task 100302; see
  deviations 7-12); the learner routes carry the permission checks as
  `permissions.Require` middleware (deviation 14) and the admin routes do
  the same (task 100304; deviations 22-23).
- The courses contract implementation (`TopicData`): the interface and the
  fake exist (deviation 18), but the courses package that provides the real
  implementation is a later task.
- The Swagger annotations, learner and admin (recorded in deviations 13 and
  21 for a future OpenAPI task).
- The auth package's `EnforceTokenScopes` and `RecordAgentAudit` middleware,
  which `UlamsAuthServiceProvider::boot()` attaches to every package route on
  `RouteMatched` (`api/packages/auth/src/UlamsAuthServiceProvider.php:118`);
  `api/packages/auth/resources/token-scopes.php` maps `api/bookmarks*` → the
  `learner` scope (line 230) and `api/admin/bookmarks*` → the `courses` scope
  (line 147), so a scoped token needs those areas. The auth package is a later
  task (the passport package records the deferred scope vocabulary in
  `port/packages/passport/deviations.md`, deviation 5). Until it lands, any
  valid token whose user holds the permission reaches the bookmark routes
  regardless of the token's scope, and no agent audit row is written.
- The courses package's `ResponseCacheTags` listener, which clears the
  response-cache tags on `eloquent.created/updated/deleted: Ulams*`
  (`api/packages/courses/src/Providers/EventServiceProvider.php:22-28`). A
  `Bookmark` write matches `Ulams*`, and the IGNORED entry
  `'Ulams\\BookmarksNotes\\'` does not match the real `Ulams\\Bookmarks\\`
  namespace, so in PHP a bookmark write clears both the `catalogue` and
  `progress` tags. The courses package is a later task; until it lands, a
  bookmark write clears no response-cache tag.

The HTTP layer is fully ported: the four learner endpoints of
`BookmarkController` (task 100303; see deviations 13-20) and the four admin
endpoints of `AdminBookmarkController` (task 100304; see deviations 21-23),
both carrying the response struct that reproduces `BookmarkResource`,
`UserResource` and `TopicResource`.