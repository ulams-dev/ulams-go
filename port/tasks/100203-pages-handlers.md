needs: 100202
gate: port/gates/go.sh pages
mode: yolo
commit: feat(pages): port the pages handlers and routes
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the HTTP layer of the `pages` package: the seven endpoints of
`PagesAdminApiController` and `PagesApiController`, their validation, the
permission checks the policies carry and the routes.

## PHP to read (line counts verified with `wc -l`)

- `api/packages/pages/src/routes.php` (19)
- `api/packages/pages/src/Http/Controllers/PagesAdminApiController.php` (74)
- `api/packages/pages/src/Http/Controllers/PagesApiController.php` (38)
- `api/packages/pages/src/Http/Controllers/Contracts/PagesAdminApiContract.php` (212 — annotation-only; read for the operationIds and the documented responses)
- `api/packages/pages/src/Http/Controllers/Contracts/PagesApiContract.php` (80 — annotation-only)
- `api/packages/pages/src/Http/Requests/PageCreateRequest.php` (39)
- `api/packages/pages/src/Http/Requests/PageDeleteRequest.php` (45)
- `api/packages/pages/src/Http/Requests/PageFrontListingRequest.php` (18)
- `api/packages/pages/src/Http/Requests/PageFrontReadRequest.php` (45)
- `api/packages/pages/src/Http/Requests/PageListingRequest.php` (26)
- `api/packages/pages/src/Http/Requests/PageReadRequest.php` (45)
- `api/packages/pages/src/Http/Requests/PageUpdateRequest.php` (63)
- `api/packages/pages/src/Http/Resources/PageResource.php` (26)
- `api/packages/pages/src/Policies/PagePolicy.php` (43)
- `api/packages/pages/src/AuthServiceProvider.php` (19)
- `api/packages/pages/src/UlamsPagesServiceProvider.php` (38)

About 830 lines in total.

## Routes (all seven, same paths, verbs and guards)

| Method | Path | Guard | Permission |
| --- | --- | --- | --- |
| GET | `/api/admin/pages` | `passport.Auth` | `page_list` |
| GET | `/api/admin/pages/{id}` | `passport.Auth` | `page_read` |
| POST | `/api/admin/pages` | `passport.Auth` | `page_create` |
| DELETE | `/api/admin/pages/{id}` | `passport.Auth` | `page_delete` |
| PATCH | `/api/admin/pages/{id}` | `passport.Auth` | `page_update` |
| GET | `/api/pages` | none | none |
| GET | `/api/pages/{slug}` | none | none (`readFront`: the page must be active) |

Register on the API group (`app.API(routes)` in `Register`); the group
carries the `/api` prefix. The admin member routes bind `{id}`; the front
read binds `{slug}` by column (`model.FromRoute` with the slug parameter,
notes §2).

## Endpoints and their answers

- **Admin list** `GET /api/admin/pages` — query parameters: `title` (LIKE
  `%value%`), `slug` (LIKE `%value%`), `author_id` (equal, `exists:users,id`),
  `order_by` in `id,title,slug,author_id,active,created_at`, `order` in
  `ASC,DESC`. No `order_by` means no ORDER BY. Paginates with the default
  per-page (PHP's `paginate(null)` ignores `per_page`; the `page` parameter
  selects the page). Answers `compat.Paginated` with the message "pages list
  retrieved successfully": `{"success": true, "data": [page, ...],
  "meta": {...}, "message": "..."}`.
- **Admin read** `GET /api/admin/pages/{id}` — 404 when the id is missing.
  Answers `compat.OK(page, "page fetched successfully")`.
- **Create** `POST /api/admin/pages` — input `{slug, title, content,
  active}`; validation: `slug` required string unique (`unique:pages`),
  `title` required string, `content` required string, `active` optional
  boolean. A duplicate slug answers 422 (the contract documents a 409, but
  the validation rule rejects it first). An absent `active` defaults to
  `true`, the database column default (PHP passes `null` to a `bool`
  parameter — see the deviations). Answers **201**
  (`sendResponseForResource` with `wasRecentlyCreated`):
  `compat.OK(page, "page created successfully").WithStatus(compat.StatusCreated)`.
- **Update** `PATCH /api/admin/pages/{id}` — validation: `slug` optional
  string unique ignoring the id, `title` optional string, `content` optional
  string; the controller passes `$request->all()` to the repository, so any
  fillable field (`slug`, `title`, `author_id`, `content`, `active`) in the
  body is written, unvalidated for `author_id` and `active` (parity). 404
  when the id is missing. Answers `compat.OK(page, "page updated
  successfully")`.
- **Delete** `DELETE /api/admin/pages/{id}` — 404 when the id is missing.
  Answers `compat.OK(true, "page updated successfully")` — the message is a
  copy-paste bug in PHP, reported as-is; `data` is the boolean `true`.
- **Front list** `GET /api/pages` — public, no query rules. Every page (the
  `active` filter is dropped by the service), ordered by `id asc`, paginated
  with the default per-page. Answers `compat.Paginated` with "pages list
  retrieved successfully".
- **Front read** `GET /api/pages/{slug}` — public. 404 when the slug is
  missing; 403 `{"error": "This action is unauthorized."}` when the page is
  inactive (`readFront` policy, the same body a denied PHP policy answers);
  otherwise `compat.OK(page, "page fetched successfully")`.

## The page JSON shape

`PageResource::toArray` returns exactly `id`, `title`, `slug`, `author_id`,
`content`, `active` — no timestamps. The handlers answer a dedicated
response struct (the skill, section 3):

```go
type pageResponse struct {
	ID       int64  `json:"id"`
	Title    string `json:"title"`
	Slug     string `json:"slug"`
	AuthorID int64  `json:"author_id"`
	Content  string `json:"content"`
	Active   bool   `json:"active"`
}
```

## Authorization

`PagePolicy` and `AuthServiceProvider` have no Go counterpart: the
permission checks ride on the admin routes as `permissions.Require("page_list")`,
`permissions.Require("page_read")`, `permissions.Require("page_create")`,
`permissions.Require("page_update")`, `permissions.Require("page_delete")`
(the skill, section 3). The middleware answers the 403
`{"error": "This action is unauthorized."}` a denied PHP policy answers.
The front read's `active` check is a handler-level 403 with the same body.

Order note (record as a deviation): the PHP read/update/delete requests run
`Page::findOrFail` inside `authorize()` **before** the Gate check, so an
authenticated user without the permission gets a 404 for a missing id; the
Go `permissions.Require` middleware answers the 403 first.

## Go files to create or change

- `api-go/pages/handlers.go` — the seven handlers and their input structs
  (named after the PHP FormRequests: `PageList`, `PageCreate`, `PageUpdate`,
  ... with `Rules()`), the `pageResponse` struct and the response shaping.
  The update input maps to `contracts.PageUpdate` for the service call.
- `api-go/pages/routes.go` — the route registration (the table above).
- `api-go/pages/package.go` — `Register` also calls `app.API(routes)`.
- `api-go/pages/helpers_test.go`, `api-go/pages/pages_test.go`,
  `api-go/pages/isolation_test.go` — the tests below.

## Tests

Port all five PHPUnit test files (21 test methods; `tests/TestCase.php`,
52 lines, carries no test methods — its `authenticateAsAdmin()` grants the
five permissions directly to the user, which the Go setup helpers do with
`permissions.GivePermission`):

- `tests/Api/PagesCreateTest.php` (91, 5 methods) → create answers 201 with
  the page under `data`; an inactive page's front read answers 403 and the
  admin read by id answers 200; create without title answers 422; create
  without content answers 422; a duplicate slug answers 422; a guest create
  answers 401.
- `tests/Api/PagesDeleteTest.php` (47, 3 methods) → admin delete answers
  200 with `data: true` and the row is gone; delete a missing id answers
  404; a guest answers 401.
- `tests/Api/PagesListTest.php` (229, 5 methods) → the admin empty list
  (envelope `success/data/meta/message`, count 0); the admin list of 10;
  the filters (title LIKE, slug LIKE) and the sorting by
  `title`/`created_at`/`author_id`/`slug`/`id` ASC+DESC; the anonymous
  front list empty; the anonymous front list of 10 active pages.
- `tests/Api/PagesReadTest.php` (43, 3 methods) → front read by slug answers
  200 with the page; a missing slug answers 404; the admin read by id
  answers 200.
- `tests/Api/PagesUpdateTest.php` (123, 5 methods) → update title+content;
  update content only (title unchanged); update title only (content
  unchanged); update a missing id answers 404; a guest answers 401.

Plus, on top of the PHP suite:

- the two-tenant isolation test for all seven endpoints (the skill, section
  2.9): a page stored on tenant a is invisible to tenant b — the lists are
  empty on b and the ids and slugs answer 404 there.
- a permission test: a user without the permission answers 403 on the five
  admin routes.

## Deviations to record (append to port/packages/pages/deviations.md)

- The Swagger contracts (`PagesAdminApiContract.php`,
  `PagesApiContract.php`; operationIds `admin.pages.get`, `pages.create`,
  `pages.update`, `pages.delete`, `admin.pages.by-id.get`, `pages.get`,
  `pages.by-slug.get`) have no Go counterpart: the port has no OpenAPI layer
  yet. The operationIds are recorded here for a future OpenAPI task. The
  create contract documents a 409 for a duplicate slug; the validation
  answers 422 (parity).
- `PagePolicy` and `AuthServiceProvider` are replaced by the
  `permissions.Require` middleware on the routes.
- The PHP read/update/delete requests check existence before the permission
  (404 before 403 for a missing id without the permission); the Go
  middleware answers the 403 first.
- The delete success message "page updated successfully" is a copy-paste
  bug in PHP, reported as-is (parity).
- An absent `active` on create: PHP passes `null` to a `bool` parameter
  (a TypeError, so a 500); the Go input treats an absent `active` as
  `true`, the database column default.
- `UlamsPagesServiceProvider`'s `publishes` tags (`pages-migrations`,
  `pages-seeders`) and the `config('ulams.tags.ignore_migrations')` read are
  not ported.