needs: 100303
gate: port/gates/go.sh bookmarksnotes
mode: yolo
commit: feat(bookmarks_notes): port the admin bookmark handlers and routes
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the admin HTTP layer of the `bookmarks_notes` package: the four
endpoints of `AdminBookmarkController`, their validation, the permission
checks the policy carries and the routes. The shared infrastructure (policy,
resources, provider, routes file, response structs) was set up in task
100303; this task adds the admin handlers and routes.

## PHP to read (line counts verified with `wc -l`)

- `api/packages/bookmarks_notes/src/Http/Controllers/AdminBookmarkController.php` (51)
- `api/packages/bookmarks_notes/src/Http/Requests/AdminCreateBookmarkRequest.php` (58)
- `api/packages/bookmarks_notes/src/Http/Requests/AdminUpdateBookmarkRequest.php` (29)
- `api/packages/bookmarks_notes/src/Http/Requests/AdminDeleteBookmarkRequest.php` (18)
- `api/packages/bookmarks_notes/src/Http/Requests/AdminListBookmarkRequest.php` (32)

188 lines in total. The Swagger annotations
(`src/Http/Controllers/Swagger/AdminBookmarkControllerSwagger.php`, 254) are
annotation-only and are not ported (see the deviations below).

## Routes (the four admin endpoints, same paths, verbs and guards)

| Method | Path | Guard | Permission |
| --- | --- | --- | --- |
| POST | `/api/admin/bookmarks` | `passport.Auth` | `bookmark_create` |
| PATCH | `/api/admin/bookmarks/{id}` | `passport.Auth` | `bookmark_update` |
| DELETE | `/api/admin/bookmarks/{id}` | `passport.Auth` | `bookmark_delete` |
| GET | `/api/admin/bookmarks` | `passport.Auth` | `bookmark_list` |

Register on the API group; the admin routes carry the `/api/admin` prefix.
The member routes bind `{id}`.

## Endpoints and their answers

- **Create** `POST /api/admin/bookmarks` — input `{value, bookmarkable_type,
  bookmarkable_id, user_id}`; validation: `value` nullable string,
  `bookmarkable_id` required integer, `bookmarkable_type` required string,
  `user_id` required integer `exists:users,id`. The admin sets the
  `user_id` (unlike the learner create, which ignores it). Answers **201**:
  `compat.OK(bookmark, "Bookmark created successfully").WithStatus(compat.StatusCreated)`.
- **Update** `PATCH /api/admin/bookmarks/{id}` — same validation as create
  (including `user_id` required). The admin can reassign `user_id` to
  another student. 404 when the id is missing (the PHP request loads the row
  with `findOrFail` inside `authorize()` **before** the policy check). The
  admin update policy does **not** check ownership. Answers
  `compat.OK(bookmark, "Bookmark updated successfully")`.
- **Delete** `DELETE /api/admin/bookmarks/{id}` — 404 when the id is missing
  (same `findOrFail` before policy). The admin delete policy does **not**
  check ownership (an admin can delete any bookmark). Answers
  `compat.OK(nil, "Bookmark deleted successfully")`.
- **List** `GET /api/admin/bookmarks` — query parameters: `order_by` (enum
  `created_at|id|value`), `order` (enum `ASC|DESC`), `page`, `per_page`,
  `has_value`, `bookmarkable_id`, `bookmarkable_type`, `bookmarkable_ids[]`,
  `user_id`, `skip`. The `user_id` filter is applied when the user has
  `bookmark_list` AND NOT `bookmark_list-own` (the PHP CriteriaDto checks
  this; in Go, the handler checks the permissions and passes `userID` to
  the service only when allowed). The admin list uses `ListBookmarks` (all
  rows), not `ListUserBookmarks`. Answers `compat.Paginated` with the
  message "Bookmarks fetched successfully".

## Authorization

The admin permission checks ride on the routes as
`permissions.Require("bookmark_create")`, `permissions.Require("bookmark_update")`,
`permissions.Require("bookmark_delete")`, `permissions.Require("bookmark_list")`.
The admin update/delete policies do **not** check ownership (unlike the
learner policies), so no handler-level owner check is needed.

Order note (same as the learner task): the PHP update/delete requests run
`Bookmark::findOrFail` inside `authorize()` **before** the Gate check, so an
authenticated user without the permission gets a 404 for a missing id; the
Go `permissions.Require` middleware answers the 403 first. The handler loads
the row (404 when missing) before the service call.

## Go files to create or change

- `api-go/bookmarksnotes/handlers.go` — add the four admin handlers and
  their input structs (named after the PHP FormRequests:
  `AdminCreateBookmark`, `AdminUpdateBookmark`, `AdminDeleteBookmark`,
  `AdminListBookmark` with `Rules()`).
- `api-go/bookmarksnotes/routes.go` — add the four admin routes.
- `api-go/bookmarksnotes/admin_test.go`,
  `api-go/bookmarksnotes/isolation_test.go` (extend) — the tests below.

## Tests

Port the four admin PHPUnit test files (21 test methods + 2 data providers;
`tests/TestCase.php` and `tests/BookmarkTesting.php` carry no test methods):

- `tests/Api/AdminBookmarkCreateApiTest.php` (96, 5 methods + 1 data
  provider) → admin sets another user's `user_id` → 201; create with
  nullable value; create with invalid data answers 422 (4 cases); create
  without the permission answers 403; create without a token answers 401.
- `tests/Api/AdminBookmarkUpdateApiTest.php` (128, 7 methods + 1 data
  provider) → update answers 200; update with nullable value; admin
  reassigns `user_id` to another student; update with invalid data answers
  422 (4 cases); update a missing id answers 404; update without the
  permission answers 403; update without a token answers 401.
- `tests/Api/AdminBookmarkDeleteApiTest.php` (57, 5 methods) → delete
  answers 200; delete a missing id answers 404; admin deletes someone else's
  bookmark → 200 (no ownership check); delete without the permission answers
  403; delete without a token answers 401.
- `tests/Api/AdminBookmarkIndexApiTest.php` (290, 4 methods + 2 data
  providers) → list with filters (same 6 filter cases as the learner index,
  across all users); admin filters by `user_id` → only that student's rows;
  pagination (`per_page=10`, `page=4`, `meta.total=35`); ordering (4 order
  cases).

Plus, on top of the PHP suite:

- extend the two-tenant isolation test to cover the four admin endpoints:
  a bookmark stored on tenant a is invisible to tenant b — the admin lists
  are empty on b and the ids answer 404 there.

## Deviations to record (append to port/packages/bookmarks_notes/deviations.md)

- The Swagger annotations (`AdminBookmarkControllerSwagger.php`, operationIds
  `admin.bookmarks.post`, `admin.bookmarks.by-id.patch`,
  `admin.bookmarks.by-id.delete`, `admin.bookmarks.get`) have no Go
  counterpart: the port has no OpenAPI layer yet. The operationIds are
  recorded here for a future OpenAPI task.
- The admin update/delete policies do not check ownership (parity — the Go
  handlers do the same).
- The `user_id` filter on the admin list: the PHP CriteriaDto checks
  `can(bookmark_list) && !can(bookmark_list-own)`; the Go handler checks the
  same via the permissions package and passes `userID` to the service only
  when allowed.