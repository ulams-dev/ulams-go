needs: 100302
gate: port/gates/go.sh bookmarksnotes
mode: yolo
commit: feat(bookmarks_notes): port the learner bookmark handlers and routes
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the learner HTTP layer of the `bookmarks_notes` package: the four
endpoints of `BookmarkController`, their validation, the permission checks
the policy carries, the response shaping (including the nested topic
rendering through the courses contract) and the routes. Also set up the
shared infrastructure (policy, resources, provider, routes file) that the
admin handler task (100304) extends.

## PHP to read (line counts verified with `wc -l`)

- `api/packages/bookmarks_notes/src/Http/Controllers/BookmarkController.php` (51)
- `api/packages/bookmarks_notes/src/Http/Requests/BookmarkRequest.php` (19)
- `api/packages/bookmarks_notes/src/Http/Requests/CreateBookmarkRequest.php` (56)
- `api/packages/bookmarks_notes/src/Http/Requests/UpdateBookmarkRequest.php` (33)
- `api/packages/bookmarks_notes/src/Http/Requests/DeleteBookmarkRequest.php` (18)
- `api/packages/bookmarks_notes/src/Http/Requests/ListBookmarkRequest.php` (38)
- `api/packages/bookmarks_notes/src/Policies/BookmarkPolicy.php` (58)
- `api/packages/bookmarks_notes/src/Http/Resources/BookmarkResource.php` (51)
- `api/packages/bookmarks_notes/src/Http/Resources/TopicResource.php` (22)
- `api/packages/bookmarks_notes/src/Http/Resources/UserResource.php` (42)
- `api/packages/bookmarks_notes/src/routes.php` (23)
- `api/packages/bookmarks_notes/src/UlamsBookmarksServiceProvider.php` (55)
- `api/packages/bookmarks_notes/src/Providers/AuthServiceProvider.php` (18)
- `api/packages/bookmarks_notes/src/config.php` (4)

488 lines in total. The Swagger annotations
(`src/Http/Controllers/Swagger/BookmarkControllerSwagger.php`, 255) are
annotation-only and are not ported (see the deviations below).

## Routes (the four learner endpoints, same paths, verbs and guards)

| Method | Path | Guard | Permission |
| --- | --- | --- | --- |
| POST | `/api/bookmarks` | `passport.Auth` | `bookmark_create-own` |
| PATCH | `/api/bookmarks/{id}` | `passport.Auth` | `bookmark_update-own` + owner |
| DELETE | `/api/bookmarks/{id}` | `passport.Auth` | `bookmark_delete-own` + owner |
| GET | `/api/bookmarks` | `passport.Auth` | `bookmark_list-own` |

Register on the API group (`app.API(routes)` in `Register`); the group
carries the `/api` prefix. The member routes bind `{id}`.

## Endpoints and their answers

- **Create** `POST /api/bookmarks` — input `{value, bookmarkable_type,
  bookmarkable_id}`; validation: `value` nullable string, `bookmarkable_id`
  required integer, `bookmarkable_type` required string. The submitted
  `user_id` is ignored (the DTO defaults it to the authenticated user).
  Answers **201** (`sendResponseForResource`):
  `compat.OK(bookmark, "Bookmark created successfully").WithStatus(compat.StatusCreated)`.
- **Update** `PATCH /api/bookmarks/{id}` — same validation as create. The
  update resets `user_id` to the current user (the DTO defaults it to
  `auth()->id()` and the request does not validate `user_id`). 404 when the
  id is missing (the PHP request loads the row with `findOrFail` inside
  `authorize()` **before** the policy check). 403 when the user is not the
  owner. Answers `compat.OK(bookmark, "Bookmark updated successfully")`.
- **Delete** `DELETE /api/bookmarks/{id}` — 404 when the id is missing
  (same `findOrFail` before policy). 403 when the user is not the owner.
  Answers `compat.OK(nil, "Bookmark deleted successfully")` — the `data` key
  is left out for null.
- **List** `GET /api/bookmarks` — query parameters: `order_by` (enum
  `created_at|id|value`), `order` (enum `ASC|DESC`), `page`, `per_page`,
  `has_value`, `bookmarkable_id`, `bookmarkable_type`, `bookmarkable_ids[]`,
  `user_id`, `skip`. The `user_id` filter is ignored for students (their
  list is already scoped by `ListUserBookmarks`). Answers
  `compat.Paginated` with the message "Bookmarks fetched successfully":
  `{"success": true, "data": [bookmark, ...], "meta": {...}, "message": "..."}`.

## The bookmark JSON shape

`BookmarkResource::toArray` returns `id`, `value`, `user` (UserResource),
`bookmarkable`, `bookmarkable_id`, `bookmarkable_type`. The handlers answer
a dedicated response struct:

```go
type bookmarkResponse struct {
	ID               int64            `json:"id"`
	Value            *string          `json:"value"`
	User             userResponse     `json:"user"`
	Bookmarkable     *topicResponse   `json:"bookmarkable"`
	BookmarkableID   int64            `json:"bookmarkable_id"`
	BookmarkableType string           `json:"bookmarkable_type"`
}

type userResponse struct {
	ID        int64  `json:"id"`
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
}

type topicResponse struct {
	ID       int64   `json:"id"`
	Title    string  `json:"title"`
	Type     string  `json:"type"`
	LessonID *int64  `json:"lesson_id"`
	CourseID *int64  `json:"course_id"`
	CourseTitle string `json:"course_title"`
}
```

The `bookmarkable_type` field shows the class name (via `morphClassOf` from
task 100301), not the stored alias.

The `bookmarkable` key: PHP builds the class name
`\Ulams\Bookmarks\Http\Resources\<Basename>Resource` and renders it only when
that class exists AND the morph target class exists AND the relation is
loaded; otherwise `null`. Only `TopicResource` exists, so only topic
bookmarks render a nested object. In Go, the handler switches on the morph
alias: for `topic`, it fetches topic data via the courses contract and
renders the nested object; for anything else, it renders `null`.

## The courses contract (topic rendering)

The courses package is not ported yet. The `TopicResource` reads the topic's
`lesson` and `lesson.course`. Add a `TopicRef` struct and a `TopicData`
method to the `contracts.Courses` interface in `api-go/contracts/contracts.go`:

```go
type TopicRef struct {
	ID            int64
	Title         string
	TopicableType string
	LessonID      *int64
	CourseID      *int64
	CourseTitle   string
}

type Courses interface {
	PublishedIDs(ctx context.Context) ([]int64, error)
	// TopicData returns the topic with the given id and the fields the
	// bookmark TopicResource needs. It answers a not-found error when no
	// topic carries the id.
	TopicData(ctx context.Context, id int64) (TopicRef, error)
}
```

The handler reads the contract with `contracts.Use[contracts.Courses](r)`.
Until the courses package provides the implementation, `Use` answers a
`*contracts.MissingError` and the topic rendering falls back to `null` (the
handler treats a missing provider or a not-found error as "no nested object").
The tests supply a fake courses package (see `port/CONTRACTS.md`, "How a
test supplies a fake").

## Authorization

`BookmarkPolicy` and `AuthServiceProvider` have no Go counterpart: the
permission checks ride on the routes as `permissions.Require("bookmark_create-own")`,
`permissions.Require("bookmark_update-own")`, `permissions.Require("bookmark_delete-own")`,
`permissions.Require("bookmark_list-own")` (the skill, section 3). The
owner check (`isOwner`: `$bookmark->user_id === auth()->id()`) is a
handler-level 403 with the same body a denied PHP policy answers
(`{"error": "This action is unauthorized."}`).

Order note (record as a deviation): the PHP update/delete requests run
`Bookmark::findOrFail` inside `authorize()` **before** the Gate check, so an
authenticated user without the permission gets a 404 for a missing id; the
Go `permissions.Require` middleware answers the 403 first. To preserve the
PHP order, the handler loads the row first (404 when missing) and then
checks the owner (403 when not the owner); the permission middleware runs
before the handler.

## Go files to create or change

- `api-go/contracts/contracts.go` — add `TopicRef` and `TopicData` to the
  `Courses` interface (above).
- `api-go/bookmarksnotes/handlers.go` — the four learner handlers and their
  input structs (named after the PHP FormRequests: `CreateBookmark`,
  `UpdateBookmark`, `DeleteBookmark`, `ListBookmarks` with `Rules()`), the
  response structs and the response shaping.
- `api-go/bookmarksnotes/routes.go` — the route registration (the four
  learner routes; the admin task adds the admin routes).
- `api-go/bookmarksnotes/package.go` — `Register` also calls `app.API(routes)`.
- `api-go/bookmarksnotes/helpers_test.go`,
  `api-go/bookmarksnotes/bookmarks_test.go`,
  `api-go/bookmarksnotes/isolation_test.go` — the tests below.

## Tests

Port the four learner PHPUnit test files (25 test methods;
`tests/TestCase.php`, 40 lines, carries no test methods — its setup grants
the permissions directly, which the Go setup helpers do with
`permissions.GivePermission`; `tests/BookmarkTesting.php`, 47 lines, is a
trait with no test methods):

- `tests/Api/BookmarkCreateApiTest.php` (108, 5 methods) → create answers
  201 with the bookmark under `data`; create with nullable value; create
  with invalid data answers 422 (4 cases); create without the permission
  answers 403; create without a token answers 401.
- `tests/Api/BookmarkUpdateApiTest.php` (125, 8 methods + 1 data provider) →
  update answers 200; update with nullable value; update resets `user_id` to
  the current user (student cannot change it); update with invalid data
  answers 422 (4 cases); update a missing id answers 404; update another
  student's bookmark answers 403; update without the permission answers 403;
  update without a token answers 401.
- `tests/Api/BookmarkDeleteApiTest.php` (57, 5 methods) → delete own answers
  200; delete a missing id answers 404; delete another student's bookmark
  answers 403; delete without the permission answers 403; delete without a
  token answers 401.
- `tests/Api/BookmarkIndexApiTest.php` (337, 5 methods + 2 data providers) →
  list with filters (6 cases: `has_value=0`/`1`, no filter,
  `bookmarkable_type`, `bookmarkable_type`+`bookmarkable_id`,
  `bookmarkable_type`+`bookmarkable_ids[]`; asserts the response structure
  `id`, `value`, `user.{id,first_name,last_name}`, `bookmarkable`,
  `bookmarkable_id`, `bookmarkable_type`); student's `user_id` filter
  ignored (only own rows); topic bookmark renders the nested object
  (`id`, `title`, `type`, `lesson_id`, `course_id` via the fake courses
  contract); pagination (`per_page=10`, `page=3`, `meta.total`); ordering
  (4 cases: `order_by` id/value × asc/desc).

Plus, on top of the PHP suite:

- the two-tenant isolation test for all four learner endpoints (the skill,
  section 2.9): a bookmark stored on tenant a is invisible to tenant b — the
  list is empty on b and the ids answer 404 there.

## Deviations to record (append to port/packages/bookmarks_notes/deviations.md)

- The Swagger annotations (`BookmarkControllerSwagger.php`, operationIds
  `bookmarks.post`, `bookmarks.by-id.patch`, `bookmarks.by-id.delete`,
  `bookmarks.get`) have no Go counterpart: the port has no OpenAPI layer
  yet. The operationIds are recorded here for a future OpenAPI task.
- `BookmarkPolicy` and `AuthServiceProvider` are replaced by the
  `permissions.Require` middleware on the routes and a handler-level owner
  check.
- The PHP update/delete requests check existence before the permission (404
  before 403 for a missing id without the permission); the Go
  `permissions.Require` middleware answers the 403 first, but the handler
  loads the row before the owner check, preserving the 404 for a missing id
  when the user has the permission.
- The learner update resets `user_id` to the current user (the DTO defaults
  it to `auth()->id()` and the request does not validate `user_id`); the Go
  handler does the same.
- The `bookmarkable` nested rendering: PHP checks for a Resource class by
  convention; the Go handler switches on the morph alias. Only `topic`
  renders a nested object (via the courses contract); everything else
  renders `null`.
- The courses contract (`TopicData`) is not provided yet; until the courses
  package is ported, topic bookmarks render `bookmarkable: null`. The tests
  supply a fake.
- The provider's `config('ulams_bookmarks')` merge and the `publishes` tags
  are not ported: the config file is an empty array and nothing reads it.