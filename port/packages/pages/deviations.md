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