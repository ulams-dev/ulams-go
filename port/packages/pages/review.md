# Review: api-go/pages (task 100299)

Reviewed `api-go/pages/` against `port/packages/pages/inventory.md` and the
PHP package `api/packages/pages/`. The gate (`port/gates/go.sh`) passes:
build, vet and the package's tests are green.

## Route-by-route comparison

`api-go/pages/routes.go` vs `api/packages/pages/src/routes.php`:

| PHP route | Go route | Match |
|---|---|---|
| GET `/api/admin/pages` → `list`, `auth:api`, Gate `list` → `page_list` | `admin.Get("", AdminList)` behind `passport.Auth` + `permissions.Require("page_list")` | yes |
| GET `/api/admin/pages/{id}` → `read`, `auth:api`, `page_read` (authorize runs `findOrFail` first → 404) | `admin.Get("/{id}", AdminRead)` behind `passport.Auth` + `permissions.Require("page_read")`; `model.FromRoute` answers the 404 | yes |
| POST `/api/admin/pages` → `create`, `auth:api`, `page_create` | `admin.Post("", Create)` behind `passport.Auth` + `permissions.Require("page_create")` | yes |
| DELETE `/api/admin/pages/{id}` → `delete`, `auth:api`, `page_delete` (authorize runs `findOrFail` first → 404) | `admin.Delete("/{id}", Destroy)` behind `passport.Auth` + `permissions.Require("page_delete")` | yes |
| PATCH `/api/admin/pages/{id}` → `update`, `auth:api`, `page_update` (authorize runs `findOrFail` first → 404) | `admin.Patch("/{id}", Update)` behind `passport.Auth` + `permissions.Require("page_update")` | yes |
| GET `/api/pages` → `list`, no middleware | `route.Get("/pages", FrontList)` | yes |
| GET `/api/pages/{slug}` → `read`, no middleware, `readFront` → `$page->active ?? false` | `route.Get("/pages/{page:slug}", FrontRead)`; the handler answers the 404 and the 403 | yes |

The admin group carries the prefix `/admin/pages` behind `passport.Auth`
(the PHP `auth:api` guard); the front group is public, as the PHP routes
file orders them. The package is listed in `Options.Packages` in
`api-go/bootstrap/app.go`; `Register` is idempotent.

## Migration and model

- The two migrations (`migrations/migrations.go`) keep the PHP names and
  dates and guard on the table's/columns' absence, so they are a no-op
  against a PHP-migrated database. The `pages` table carries the PHP
  columns: `id`, `slug` (no unique index — uniqueness is the validation's
  job), `title`, `author_id` (foreign key to `users`), `content` (longText),
  `active` (boolean, default `true`) and the nullable `created_at` /
  `updated_at` — matching both PHP migrations.
  `TestPagesMigrationCreatesThePHPTable` asserts the column set, the
  nullability, the `active` default and the absence of a unique index on
  `slug`.
- The one divergence: Laravel columns are nullable by default, so the real
  PHP table carries nullable `slug`, `title`, `author_id`, `content` and
  `active`, while the Go migration (the framework defaults to NOT NULL)
  creates them NOT NULL. Against the existing PHP database the migration is
  a no-op, so the real schema keeps the PHP nullability; recorded as
  deviation 22.
- The `Page` model maps every column; the nullable timestamps are pointers;
  the `json` tags match the PHP column names.

## JSON shapes and messages

- The page envelope (`pageResponse`) carries exactly the six `PageResource`
  fields — id, title, slug, author_id, content, active — no timestamps.
- Messages: "pages list retrieved successfully" (both lists), "page created
  successfully", "page updated successfully" (update and the delete
  copy-paste bug, reported as-is), "page fetched successfully" (both reads)
  — matching both controllers.
- Create answers 201 (`sendResponseForResource`); the lists answer the
  `compat.Paginated` envelope with `meta`; the read/update/delete answer 404
  for a missing id; the front read answers the 403
  `{"error": "This action is unauthorized."}` for an inactive page (the
  `readFront` policy).

## Permissions, contracts, seeders

- `page_list`, `page_read`, `page_create`, `page_update`, `page_delete` are
  declared with `permissions.Define` in `package.go`.
- The `pages:permissions` seeder find-or-creates the admin role and the five
  permissions on the `api` guard and grants all five to the admin role,
  matching `PermissionTableSeeder`; `seeders_test.go` asserts the role, the
  five permissions and the five grants. The `pages:demo` seeder ports the
  `DatabaseSeeder` (deviation 19).
- `contracts.Pages` (InsertPage, UpdatePage, DeletePage, GetBySlug over
  `PageRef` / `PageUpdate`) is provided by `pagesService` in `package.go`;
  `contracts.Users` is untouched.

## Tests

All 21 `tests/Api` PHPUnit methods have Go counterparts:

| PHPUnit | Go |
|---|---|
| PagesCreateTest::testAdminCanCreatePage | TestAdminCanCreateAPage (the 201, the inactive front read 403, the admin read 200) |
| PagesCreateTest::testAdminCannotCreatePageWithoutTitle | TestCreateWithoutTitleAnswers422 |
| PagesCreateTest::testAdminCannotCreatePageWithoutContent | TestCreateWithoutContentAnswers422 |
| PagesCreateTest::testAdminCannotCreateDuplicatePage | TestDuplicateSlugAnswers422 |
| PagesCreateTest::testGuestCannotCreatePage | TestGuestCannotCreateAPage |
| PagesDeleteTest::testAdminCanDeleteExistingPage | TestAdminCanDeleteAnExistingPage (the copy-paste message, data true, the row gone) |
| PagesDeleteTest::testAdminCannotDeleteMissingPage | TestDeleteMissingPageAnswers404 |
| PagesDeleteTest::testGuestCannotDeleteExistingPage | TestGuestCannotDeleteAPage |
| PagesListTest::testAdminCanListEmpty | TestAdminCanListEmpty |
| PagesListTest::testAdminCanList | TestAdminCanList |
| PagesListTest::testListWithFiltersAndSorts | TestAdminListFiltersAndSorts (the title/slug LIKE filters, the five columns ASC+DESC) |
| PagesListTest::testAnonymousCanListEmpty | TestAnonymousFrontListEmpty |
| PagesListTest::testAnonymousCanList | TestAnonymousFrontList |
| PagesReadTest::testCanReadExisting | TestFrontReadAnswersThePage |
| PagesReadTest::testCannotFindMissing | TestFrontReadMissingSlugAnswers404 |
| PagesReadTest::testAdminCanReadExistingById | TestAdminReadAnswersThePage |
| PagesUpdateTest::testAdminCanUpdateExistingPage | TestAdminCanUpdateATitleAndContent |
| PagesUpdateTest::testAdminCanUpdateExistingPageWithMissingTitle | TestUpdateContentOnlyLeavesTheTitle |
| PagesUpdateTest::testAdminCanUpdateExistingPageWithMissingContent | TestUpdateTitleOnlyLeavesTheContent |
| PagesUpdateTest::testAdminCannotUpdateMissingPage | TestUpdateMissingPageAnswers404 |
| PagesUpdateTest::testGuestCannotUpdateExistingPage | TestGuestCannotUpdateAPage |

The two-tenant isolation test (`TestPageEndpointsAreInvisibleAcrossTenants`)
covers all seven endpoints: a page created on tenant a is visible on a's
lists, admin read and front read, and invisible on b — both lists empty, the
id and the slug answering 404, the update and the delete answering 404, and
a's page untouched by b's attempts. The Go suite adds a permission test (the
five admin routes answer 403 without the permission) plus model, service and
seeder tests on top of the 21 ports.

## Missing or divergent

Nothing is missing: all seven routes, the two migrations, the model, the
service surface, the five permissions, the permission and demo seeders, the
contracts provider and all 21 tests are ported. The deliberate differences
are the 22 entries in `port/packages/pages/deviations.md` — this review
added entry 22 (the migration's NOT NULL columns where the Laravel schema is
nullable; the no-op guard keeps the real PHP schema untouched).

`deviations.md` exists, uses the PHP / Go / Why format the skill describes,
and is complete: every difference a client could tell is recorded.

REVIEW-COMPLETE