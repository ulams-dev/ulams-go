needs: 100301
gate: port/gates/go.sh bookmarksnotes
mode: yolo
commit: feat(bookmarks_notes): port the bookmarks service and repository
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the service layer of the `bookmarks_notes` package: the
`BookmarkService` / `BookmarkRepository` pair behind a single Go service,
the DTO semantics (criteria, ordering, pagination) and the permission enum
constants.

## PHP to read (line counts verified with `wc -l`)

- `api/packages/bookmarks_notes/src/Services/BookmarkService.php` (59)
- `api/packages/bookmarks_notes/src/Services/Contracts/BookmarkServiceContract.php` (24)
- `api/packages/bookmarks_notes/src/Repositories/BookmarkRepository.php` (42)
- `api/packages/bookmarks_notes/src/Repositories/Contracts/BookmarkRepositoryContract.php` (13)
- `api/packages/bookmarks_notes/src/Dtos/CreateBookmarkDto.php` (66)
- `api/packages/bookmarks_notes/src/Dtos/UpdateBookmarkDto.php` (40)
- `api/packages/bookmarks_notes/src/Dtos/CriteriaDto.php` (47)
- `api/packages/bookmarks_notes/src/Dtos/OrderDto.php` (43)
- `api/packages/bookmarks_notes/src/Dtos/PageDto.php` (56)

390 lines in total.

## What the PHP does

The service is a thin wrapper over the repository. The repository extends the
core `BaseRepository` (create, update, delete, applyCriteria) and adds
`findAll` (with `user` eager load, criteria, ordering, pagination) and
`findAllUser` (same plus `where user_id = ?`). The DTOs translate request
input into service parameters:

- **CreateBookmarkDto**: `value` (nullable string), `user_id` (defaults to
  `auth()->id()` when null), `bookmarkable_type`, `bookmarkable_id`.
- **UpdateBookmarkDto**: extends CreateBookmarkDto, adds `id` from
  `route('id')`. `toArray()` includes `id` (harmless — the repository fills
  the model with it).
- **CriteriaDto** (extends core `CriteriaDto`): builds criteria from request
  query parameters:
  - `has_value` present → `NotNullCriterion('value')` when truthy, else
    `IsNullCriterion('value')`.
  - `user_id` → `EqualCriterion('user_id', ...)` only when the user
    `can(bookmark_list)` AND NOT `can(bookmark_list-own)` AND `user_id` is
    present. Admins can filter by user; students cannot (their list is
    already scoped by `findAllUser`).
  - `bookmarkable_type` + `bookmarkable_ids` → `EqualCriterion('bookmarkable_type')`
    + `InCriterion('bookmarkable_id', ...)`.
  - `bookmarkable_type` + `bookmarkable_id` → two `EqualCriterion`s.
  - `bookmarkable_type` alone → `EqualCriterion('bookmarkable_type')`.
  - Criteria compare through `MorphMap::queryValue`, so a class name in
    `bookmarkable_type` is compared as its alias (use `canonicalMorphType`
    from task 100301).
- **OrderDto**: `orderBy` defaults `'id'`, `orderDirection` defaults `'desc'`;
  reads request `order_by` and `order`.
- **PageDto**: `per_page` defaults to 15 (the config key `paginate.default.limit`
  is unset, so the fallback always applies); when `page` is present, `skip`
  defaults to `(page - 1) * per_page`, otherwise `skip` defaults to 0.

## Go files to create

- `api-go/bookmarksnotes/service.go` — the service functions. The PHP
  service/repository/DTO layering collapses into Go service functions that
  take the context and parameters directly:
  - `CreateBookmark(ctx, userID, value, bookmarkableType, bookmarkableID)` —
    creates a bookmark row.
  - `UpdateBookmark(ctx, id, userID, value, bookmarkableType, bookmarkableID)` —
    updates a bookmark row (the learner path resets `user_id` to the current
    user; the admin path sets it from the request).
  - `DeleteBookmark(ctx, id)` — deletes a bookmark row.
  - `ListBookmarks(ctx, criteria, page, order)` — paginated list with
    criteria, ordering and the `user` relation loaded (the handler shapes
    the response).
  - `ListUserBookmarks(ctx, userID, criteria, page, order)` — same scoped to
    one user.
  - A `BookmarkCriteria` struct holding the filter parameters (hasValue
    *bool, userID *int64, bookmarkableType string, bookmarkableID *int64,
    bookmarkableIDs []int64) and the canonicalisation logic.
- `api-go/bookmarksnotes/service_test.go` — the tests below.

## Semantics the Go service must preserve

- The `bookmarkable_type` criteria comparison canonicalises class names to
  aliases via `canonicalMorphType` (task 100301), so a query with
  `bookmarkable_type=Ulams\Courses\Models\Topic` matches rows stored as
  `topic`.
- The `user_id` filter is applied only when the caller passes it; the
  handler decides whether to pass it based on the user's permissions
  (the PHP CriteriaDto checks `can(bookmark_list) && !can(bookmark_list-own)`;
  the Go handler checks the same via the permissions package and passes
  `userID` to the service only when allowed).
- `ListUserBookmarks` adds `where user_id = ?` on top of the criteria.
- The default ordering is `id desc`; the default per-page is 15.
- The learner update path resets `user_id` to the current user (the DTO
  defaults it to `auth()->id()` and the request does not validate `user_id`).
  The admin update path sets `user_id` from the request (required).

## Tests (service_test.go)

The PHP package has no service-level PHPUnit tests; write Go tests that prove
the service layer, using the `api-go/example` test helpers' shape:

- `CreateBookmark` stores a bookmark and reads it back.
- `UpdateBookmark` changes the value and the `user_id`.
- `DeleteBookmark` removes the row.
- `ListBookmarks` with criteria: `has_value=true` returns only rows with a
  non-null value; `has_value=false` returns only null-value rows;
  `bookmarkable_type` filters by alias (canonicalising a class name);
  `bookmarkable_type` + `bookmarkable_id` filters by both;
  `bookmarkable_type` + `bookmarkable_ids` filters by type and id set.
- `ListUserBookmarks` scopes to the given user.
- Default ordering is `id desc`; custom ordering works.
- Pagination: `per_page` and `page` produce the correct page.

## Deviations to record (append to port/packages/bookmarks_notes/deviations.md)

- The PHP service/repository/DTO layering collapses into Go service
  functions: the DTOs are parameter structs, the repository methods are
  service functions, the service is a thin wrapper that adds nothing.
- The `BookmarkPermissionEnum` constants are Go string constants in
  `package.go` (defined in task 100301); no separate enum type.
- The `config('paginate.default.limit', 15)` read: the config key is unset
  in PHP, so the fallback 15 always applies; the Go service hardcodes 15 as
  the default per-page.
- The `UpdateBookmarkDto::toArray()` includes `id` (harmless — the
  repository fills the model with it); the Go service takes `id` as a
  separate parameter.