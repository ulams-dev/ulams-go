needs: 100201
gate: port/gates/go.sh pages
mode: yolo
commit: feat(pages): port the page service and the contracts.Pages interface
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the service layer of the `pages` package: the page queries and writes
behind the handlers, and the `contracts.Pages` interface the course-builder
package will consume.

## PHP to read (line counts verified with `wc -l`)

- `api/packages/pages/src/Repository/Contracts/PageRepositoryContract.php` (14)
- `api/packages/pages/src/Repository/PageRepository.php` (66)
- `api/packages/pages/src/Http/Services/Contracts/PageServiceContract.php` (31)
- `api/packages/pages/src/Http/Services/PageService.php` (75)
- `api/packages/pages/src/Dtos/PagesFilterCriteriaDto.php` (31)
- `api/packages/pages/src/Http/Exceptions/PageAlreadyExistsException.php` (15)
- Core reference (read only the named ranges):
  - `api/packages/core/src/Repositories/BaseRepository.php` (411 — read
    lines 90-165: `allQuery` and `all`; lines 245-345: `createUsingModel`,
    `queryWithAppliedCriteria`, `applyCriteria`, `find`, `update`)
  - `api/packages/core/src/Repositories/Criteria/Primitives/LikeCriterion.php` (15)
  - `api/packages/core/src/Repositories/Criteria/Primitives/EqualCriterion.php` (16)
  - `api/packages/core/src/Dtos/OrderDto.php` (56)

About 520 lines in total.

## What the PHP does

- `PageRepository::getFieldsSearchable()` returns `[]`: core `allQuery`
  drops every search key, so `search(['active' => true])` (the front list)
  returns **all** pages, ordered by `id asc`, paginated.
- `PageRepository::getBySlug` — `firstOrNew()`: an unsaved empty model when
  missing (masked by the front read request's `firstOrFail`).
- `PageRepository::deletePage` — find; `false` when missing; `delete()` in
  try/catch, `false` on exception.
- `PageService::list` — applies the `Criterion` objects (title LIKE
  `%value%`, slug LIKE `%value%`, author_id equal), optional
  `orderBy(order_by, order ?? 'asc')`, then `paginate()`. No `order_by`
  means no ORDER BY at all.
- `PageService::insert` — builds a `Page`, saves it, then throws
  `PageAlreadyExistsException` if `!$page->exists()` — unreachable, because
  `createUsingModel` calls `save()`, which sets `exists = true`.
- `PageService::update` — `findOrFail` + fill + save; any fillable field
  (`slug`, `title`, `author_id`, `content`, `active`) can change.

## Contracts to add (api-go/contracts/contracts.go)

Read `port/CONTRACTS.md` first. Add one data struct, one payload struct and
one interface, and update its "What lives here today" table:

- `PageRef` — the page data that crosses the package boundary: `ID int64`,
  `Slug`, `Title`, `Content string`, `Active bool` (json tags). The
  course-builder's `PublishCheck` reads the landing page's `content`; its
  `BlueprintApplier` needs the created id.
- `PageUpdate` — the fillable columns as pointers: `Slug`, `Title`,
  `Content *string`, `AuthorID *int64`, `Active *bool`; only the non-nil
  fields are written.
- `Pages` — provided by the pages package, called by the course-builder
  package (its plan is task 105100):
  - `InsertPage(ctx context.Context, slug, title, content string, authorID int64, active bool) (PageRef, error)`
  - `UpdatePage(ctx context.Context, id int64, data PageUpdate) (PageRef, error)`
  - `DeletePage(ctx context.Context, id int64) (bool, error)`
  - `GetBySlug(ctx context.Context, slug string) (PageRef, error)` — answers
    a not-found error when no row matches (the caller treats a missing
    landing page as "use the blueprint fallback").

The pages package calls no other ported package: the `author_id` foreign key
is a database constraint, and the permission and auth checks ride on the
shared `app/permissions` and `app/passport` packages.

## Go files to create or change

- `api-go/contracts/contracts.go` — `PageRef`, `PageUpdate`, `Pages`
  (documented per `port/CONTRACTS.md`: what each method answers and the
  error it answers when the row is missing).
- `api-go/pages/service.go` — the service functions, every one taking
  `context.Context` first:
  - `SearchPages(ctx context.Context, page pagination.Page) (*pagination.Paginator[Page], error)`
    — the front list: every page (the `active` filter is dropped, parity),
    ordered by `id asc`, paginated.
  - `ListPages(ctx context.Context, page pagination.Page, title, slug *string, authorID *int64, orderBy, order string) (*pagination.Paginator[Page], error)`
    — the admin list: LIKE `%value%` on title and slug when set, equal on
    author_id when set, optional ORDER BY (empty `orderBy` means no
    ORDER BY), paginated.
  - `GetBySlug(ctx context.Context, slug string) (Page, error)` — answers
    `*db.NotFoundError` when missing (the PHP `firstOrNew` empty model has
    no caller that depends on it; see the deviations).
  - `GetByID(ctx context.Context, id int64) (Page, error)`.
  - `InsertPage(ctx context.Context, slug, title, content string, authorID int64, active bool) (Page, error)`.
  - `UpdatePage(ctx context.Context, id int64, data contracts.PageUpdate) (Page, error)`
    — find or answer not-found, write the non-nil fields, save.
  - `DeletePage(ctx context.Context, id int64) (bool, error)` — false when
    the row is missing.
- `api-go/pages/package.go` — `Register` also provides the contract:
  `contracts.Provide[contracts.Pages](app, pagesService{})` (name the
  interface explicitly). The implementation adapts the service functions
  and copies `Page` to `contracts.PageRef`.
- `api-go/pages/service_test.go` — the tests below.

## Tests (service_test.go)

Call the service directly with the test client's context inside `tenancy.Run`
(the skill, section 4):

- `SearchPages` returns every page including inactive ones (the `active`
  filter is dropped), ordered by `id asc`, paginated.
- `ListPages` filters by title LIKE, slug LIKE and author_id equal; sorts by
  the given column and direction; answers no ORDER BY when `orderBy` is
  empty.
- `GetBySlug` and `GetByID` find the page; a missing slug answers
  `*db.NotFoundError`.
- `InsertPage` stores the page with its `author_id` and `active`.
- `UpdatePage` writes only the non-nil fields; a missing id answers
  not-found.
- `DeletePage` deletes the row and answers true; a missing id answers false.
- `contracts.Use[contracts.Pages]` resolves the provided implementation and
  its four methods work through the interface.

## Deviations to record (append to port/packages/pages/deviations.md)

- `PageRepositoryContract`/`PageServiceContract` have no Go counterparts:
  the service functions are the package's surface; the cross-package surface
  is the `contracts.Pages` interface.
- `PagesFilterCriteriaDto` has no Go counterpart: the handler passes the
  validated fields to `ListPages` directly.
- `PageAlreadyExistsException` is dropped: its throw is unreachable (save
  sets `exists`), and no handler catches it. The admin create contract
  documents a 409 for a duplicate slug, but the `unique:pages` validation
  answers 422 (parity).
- `PageRepository::getBySlug`'s `firstOrNew` empty model becomes a
  not-found error: the front read request's `firstOrFail` answers the 404
  first, and the course-builder's `PublishCheck` treats a missing page as
  "no landing page".
- The front list's `active` filter is dropped by core `allQuery`
  (`getFieldsSearchable()` is `[]`): the Go `SearchPages` returns every
  page, the way PHP does. No test covers an inactive page in the front list.
- `deletePage`'s try/catch becomes the Go error return.