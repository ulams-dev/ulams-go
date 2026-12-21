# Deviations: api-go/pages

Deliberate differences between the Go port (`api-go/pages/`) and the PHP
application's behaviour. Each entry names the PHP behaviour, the Go
behaviour, and why. Written for task 100201 (the pages data layer); later
tasks append to this file.

## 1. Page::$timestamps = false, yet the Go model's timestamps are stamped

- **PHP** — `Ulams\Pages\Models\Page::$timestamps = false`
  (`api/packages/pages/src/Models/Page.php`, line 47) although the 2023
  migration adds the `created_at`/`updated_at` columns; nothing in the
  package writes those columns.
- **Go** — the `Page` model maps the timestamps as nullable pointers and the
  framework stamps them on create and update, where PHP writes nothing.
- **Why** — the framework stamps the columns whenever the model carries the
  fields; suppressing the stamping has no clean framework hook. The page JSON
  never carries the timestamps (the response struct answers the six resource
  fields only), so the only observable difference is the admin list's
  `created_at` sorting.

## 2. PageFactory has no Go counterpart

- **PHP** — `Database\Factories\Ulams\Pages\Models\PageFactory`
  (`api/packages/pages/database/factories/PageFactory.php`) builds pages
  with faker slugs, titles and markdown content, and nests a `UserFactory`
  for the author; the `DatabaseSeeder` uses it to create 10 pages.
- **Go** — the tests construct `Page` structs directly. The
  `davidbadura/faker-markdown-generator` dependency (seeds/tests only) is
  not ported.
- **Why** — the Go port has no factory layer; a struct literal is the
  straightforward way to build a row in a test, and the markdown faker has no
  Go counterpart to port.

## 3. No unique database index on slug (parity)

- **PHP** — the 2021 migration creates the `slug` column with no unique
  index; uniqueness is enforced by the `unique:pages` validation rule on
  create and `Rule::unique('pages')->ignore($id)` on update only.
- **Go** — the migration creates the same schema: no unique index on `slug`.
- **Why** — parity with the PHP schema; the later handlers task carries the
  uniqueness validation in the create and update input structs.

## 4. The provider's ignore_migrations read always evaluates to null (parity)

- **PHP** — `UlamsPagesServiceProvider::boot()` reads
  `config('ulams.tags.ignore_migrations')` to decide whether to load the
  pages migrations; the key is defined nowhere, so it always evaluates to
  null and the pages migrations always load.
- **Go** — the Go migrations always load too (registered unconditionally in
  `Package.Register`).
- **Why** — parity: the PHP condition never suppresses the migrations, so
  the Go port does not reproduce the dead condition.

## 5. The author() belongsTo relation is not ported

- **PHP** — `Page::author()` returns `$this->belongsTo(User::class,
  'author_id')` (`api/packages/pages/src/Models/Page.php`, lines 74-77).
- **Go** — the `Page` model has no relation fields.
- **Why** — no endpoint reads the relation: the admin list filters on
  `author_id`, an equal filter the service applies in task 100202, and no
  controller or resource eager-loads `author`.

## 6. The repository and service contracts have no Go counterparts

- **PHP** — `PageRepositoryContract` and `PageServiceContract`
  (`api/packages/pages/src/Repository/Contracts/`,
  `src/Http/Services/Contracts/`) declare the package's surface.
- **Go** — the service functions in `api-go/pages/service.go` are the
  package's surface; the cross-package surface is the `contracts.Pages`
  interface (`api-go/contracts/contracts.go`), provided by
  `api-go/pages/package.go`.
- **Why** — Go has no container-bound interfaces inside a package: the
  functions are the interface, and only the cross-package boundary needs a
  declared contract.

## 7. PagesFilterCriteriaDto has no Go counterpart

- **PHP** — `PagesFilterCriteriaDto`
  (`api/packages/pages/src/Dtos/PagesFilterCriteriaDto.php`) turns the
  request's `title`, `slug` and `author_id` into LikeCriterion and
  EqualCriterion objects.
- **Go** — the handlers task passes the validated fields to
  `pages.ListPages` directly; the service applies the LIKE and equal
  filters itself.
- **Why** — the criterion objects are a PHP indirection over three simple
  filters; the Go service applies them without the collection of Criterion
  objects.

## 8. PageAlreadyExistsException is dropped

- **PHP** — `PageService::insert` throws
  `PageAlreadyExistsException` when `!$page->exists()`
  (`api/packages/pages/src/Http/Services/PageService.php`, line 57).
- **Go** — `pages.InsertPage` has no such check.
- **Why** — the throw is unreachable: `createUsingModel` calls `save()`,
  which sets `exists = true`, and no handler catches the exception. The
  admin create contract documents a 409 for a duplicate slug, but the
  `unique:pages` validation answers 422 (parity).

## 9. getBySlug's firstOrNew empty model becomes a not-found error

- **PHP** — `PageRepository::getBySlug` returns
  `firstOrNew()` (`api/packages/pages/src/Repository/PageRepository.php`,
  line 33): an unsaved empty model when no row matches.
- **Go** — `pages.GetBySlug` answers a `*db.NotFoundError` when no row
  matches.
- **Why** — the empty model has no caller that depends on it: the front
  read request's `firstOrFail` answers the 404 first, and the
  course-builder's `PublishCheck` treats a missing landing page as "no
  landing page" (the `contracts.Pages` contract documents the not-found
  error).

## 10. The front list's active filter is dropped (parity)

- **PHP** — the front list passes `search(['active' => true])`, but core
  `BaseRepository::allQuery` drops every search key because
  `PageRepository::getFieldsSearchable()` returns `[]`
  (`api/packages/pages/src/Repository/PageRepository.php`, line 15): the
  front list returns every page, inactive ones included.
- **Go** — `pages.SearchPages` returns every page, the way PHP does.
- **Why** — parity: the Go port reproduces the dead filter's effect. No
  test covers an inactive page in the front list because the handlers task
  owns the endpoint tests.

## 11. deletePage's try/catch becomes the Go error return

- **PHP** — `PageRepository::deletePage` wraps `$page->delete()` in a
  try/catch and answers `false` on an exception
  (`api/packages/pages/src/Repository/PageRepository.php`, lines 41-53).
- **Go** — `pages.DeletePage` answers `(false, err)` when the delete
  fails; a missing id still answers `(false, nil)`.
- **Why** — the framework's error return is the straightforward Go
  counterpart of the try/catch; a caller that wants the PHP behaviour
  ignores the error.

The entries below were written for task 100203 (the HTTP layer).

## 12. The Swagger contracts have no Go counterpart

- **PHP** — `PagesAdminApiContract.php` and `PagesApiContract.php`
  (`api/packages/pages/src/Http/Controllers/Contracts/`) carry the
  OpenAPI annotations: the operationIds `admin.pages.get`, `pages.create`,
  `pages.update`, `pages.delete`, `admin.pages.by-id.get`, `pages.get`
  and `pages.by-slug.get`. The create contract documents a 409 response
  for a duplicate slug.
- **Go** — the port has no OpenAPI layer yet; the operationIds are
  recorded here for a future OpenAPI task. A duplicate slug answers 422
  from the `unique:pages` validation, the way the PHP validation does.
- **Why** — the documented 409 is unreachable in PHP too: the validation
  rule rejects the duplicate before the controller runs (entry 8), so
  the 422 is parity, not a deviation.

## 13. PagePolicy and AuthServiceProvider are replaced by route middleware

- **PHP** — `PagePolicy`
  (`api/packages/pages/src/Policies/PagePolicy.php`) maps the five Gate
  abilities to the Spatie permissions; `AuthServiceProvider` registers it
  for the Page model; each admin FormRequest's `authorize()` calls
  `Gate::allows`.
- **Go** — the permission checks ride on the admin routes as
  `permissions.Require("page_list")`, `permissions.Require("page_read")`,
  `permissions.Require("page_create")`, `permissions.Require("page_update")`
  and `permissions.Require("page_delete")` (`api-go/pages/routes.go`); the
  middleware answers the 403 `{"error": "This action is unauthorized."}` a
  denied PHP policy answers. The front read's `active` check (the
  `readFront` policy) is a handler-level 403 with the same body.
- **Why** — a policy that only maps abilities to Spatie permission names
  has no Go counterpart beyond the route middleware (the skill, section 3).

## 14. The permission check answers 403 before the existence check answers 404

- **PHP** — `PageReadRequest`, `PageUpdateRequest` and
  `PageDeleteRequest` run `Page::findOrFail` inside `authorize()`
  **before** the Gate check
  (`api/packages/pages/src/Http/Requests/Page*Request.php`): an
  authenticated user without the permission gets a 404 for a missing id.
- **Go** — the `permissions.Require` middleware answers the 403 before the
  handler runs, so a user without the permission gets a 403 for a missing
  id.
- **Why** — the middleware runs before the handler; reproducing the PHP
  order would mean moving the permission check into the handlers.

## 15. The delete success message is the PHP copy-paste bug (parity)

- **PHP** — `PagesAdminApiController::delete` answers
  `sendResponse($deleted, __("page updated successfully"))`
  (`api/packages/pages/src/Http/Controllers/PagesAdminApiController.php`,
  line 65) — the message of the update endpoint.
- **Go** — the `Destroy` handler answers the same message, and `data` is
  the boolean `true`.
- **Why** — parity: the bug is reported as-is.

## 16. An absent active on create defaults to true

- **PHP** — `PagesAdminApiController::create` passes
  `$request->get('active')` (null when absent) to
  `PageService::insert(..., bool $active)`
  (`api/packages/pages/src/Http/Services/PageService.php`, line 49): PHP
  8's coercive typing turns the null into a TypeError, so a create without
  `active` answers 500.
- **Go** — the `PageCreate` input's `Active` is a `*bool`; an absent
  `active` defaults to `true`, the database column default.
- **Why** — a task decision: the Go input treats the absent flag as the
  column default instead of reproducing the TypeError.

## 17. The provider's publishes tags are not ported

- **PHP** — `UlamsPagesServiceProvider::boot()` publishes the migrations
  under the tag `pages-migrations` and the seeders under `pages-seeders`
  (`api/packages/pages/src/UlamsPagesServiceProvider.php`, lines 24-31),
  and reads `config('ulams.tags.ignore_migrations')` (always null; entry 4).
- **Go** — no publishes layer: the migrations are registered
  unconditionally in `Package.Register`; the seeders are registered with
  `app.Seeders` unconditionally too (task 100204 ported both: the
  `pages:permissions` and `pages:demo` seeders).
- **Why** — the Go port has no vendor:publish layer, and the config read
  is dead code (entry 4).

## 18. The admin list's query validation is lenient

- **PHP** — `PageListingRequest::rules()` validates the query parameters
  (`title`/`slug` sometimes string, `author_id` sometimes integer
  `exists:users,id`, `order_by` in `id,title,slug,author_id,active,created_at`,
  `order` in `ASC,DESC`): an invalid value answers 422.
- **Go** — `r.Query[PageList]` is lenient for optional fields: a query
  parameter that does not fit its field or fails a rule is dropped and the
  field keeps its zero value instead of failing the request.
- **Why** — framework behaviour: the query binding drops bad optional
  parameters (the framework's `Request.Query` contract); the endpoints'
  behaviour for valid values is unchanged.

The entries below were written for task 100204 (the seeders).

## 19. The demo-data seeder (DatabaseSeeder) is ported as pages:demo

- **PHP** — `Ulams\Pages\Database\Seeders\DatabaseSeeder`
  (`api/packages/pages/database/seeders/DatabaseSeeder.php`) creates 10
  pages through `Page::factory()->count(10)->create()`; the factory nests a
  `UserFactory` instance for every page (a fresh author per page) and draws
  faker catchphrases, slugs and markdown content.
- **Go** — the `pages:demo` seeder (`api-go/pages/seeders.go`, `SeedDemo`)
  creates 10 users and 10 pages, each page with its own author, through the
  package's `InsertPage` service function. The rows are deterministic
  ("Demo Page 1" … "Demo Page 10", slug `demo-page-N`, a fixed markdown
  body, `active = true`, password `Hash::make("secret")` like the PHP
  `UserFactory`), because the Go port has no faker dependency (entry 2).
  Like the PHP seeder it is not idempotent: every run adds ten more pages.
- **Why** — a task decision: implement, not defer. Unlike the tags demo
  seeder (deferred until the courses package exists, tags deviation 19),
  the pages demo seeder needs nothing beyond the package itself, the
  `users` table and `app/models.User`, which the pages package already
  imports (handlers.go). The faker content has no Go counterpart, so the
  demo rows are deterministic instead of random.

## 20. The permission labels are not read by the pages package

- **PHP** — `api/packages/pages/resources/lang/{en,pl}/permissions.php`
  hold the permission labels ('Page list', 'Read page', 'Create page',
  'Delete page', 'Update page' and the Polish equivalents) in the `page`
  translation namespace; the pages package never reads them itself.
- **Go** — the pages package reads no labels; the labels reach the admin UI
  through the converted language files (`permissions.page_list` etc.,
  already in `api-go/lang/en.json` and `pl.json`), the way `lang:convert`
  merges them.
- **Why** — parity with the PHP package, which only declares the labels for
  the translations namespace.

## 21. The Spatie permission cache reset is not ported

- **PHP** — `PermissionTableSeeder::run()` calls
  `app()[\Spatie\Permission\PermissionRegistrar::class]->forgetCachedPermissions()`
  (`api/packages/pages/database/seeders/PermissionTableSeeder.php`, line 13)
  before writing the roles and permissions.
- **Go** — the `pages:permissions` seeder makes no cache call; the
  permissions package manages its own cache (the tags permission seeder
  needed none either).
- **Why** — the Go port has no Spatie `PermissionRegistrar`: the
  permissions package resolves role grants from the database through its own
  cache, which the seeder's find-or-create writes keep consistent.

The entry below was written for task 100299 (the review).

## 22. The migration's columns are NOT NULL where the Laravel schema is nullable

- **PHP** — Laravel columns are nullable by default: the pages migrations
  never call `->nullable(false)`, so the real `pages` table carries nullable
  `slug`, `title`, `author_id`, `content` and `active` (and the nullable
  timestamps the 2023 migration adds).
- **Go** — the Go schema builder defaults columns to NOT NULL (the opposite
  of Laravel), so `api-go/pages/migrations` creates the five columns NOT
  NULL and the `Page` model maps them as non-pointer fields. Against the
  existing PHP database the migration is a no-op (the `HasTable` guard), so
  the real schema keeps the PHP nullability; only a fresh Go-only database
  gets the stricter constraint.
- **Why** — the application always writes all five fields (the create
  validation requires slug, title and content, `author_id` comes from the
  authenticated user, `active` defaults to true), so no row the application
  writes can hold NULL; the NOT NULL columns match the non-pointer model,
  and the tags package made the same choice for its morphs columns. The
  front read's `$page->active ?? false` (a NULL `active` answers 403) has no
  Go counterpart because a Go-created database cannot hold a NULL `active`.