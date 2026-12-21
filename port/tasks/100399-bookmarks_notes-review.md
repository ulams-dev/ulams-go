needs: 100301 100302 100303 100304 100305
gate: port/gates/go.sh && port/gates/file.sh port/packages/bookmarks_notes/review.md REVIEW-COMPLETE
mode: yolo
commit: docs(bookmarks_notes): review the bookmarks_notes port against the inventory
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Review the `bookmarks_notes` port: compare `api-go/bookmarksnotes/` with
`port/packages/bookmarks_notes/inventory.md` route by route, list what is
missing, and write `port/packages/bookmarks_notes/review.md`.

## What to check

- Every route the inventory names exists in `api-go/bookmarksnotes/routes.go`
  with the same path, verb, middleware and permission:
  GET `/api/admin/bookmarks`, POST `/api/admin/bookmarks`,
  PATCH `/api/admin/bookmarks/{id}`, DELETE `/api/admin/bookmarks/{id}`,
  POST `/api/bookmarks`, PATCH `/api/bookmarks/{id}`,
  DELETE `/api/bookmarks/{id}`, GET `/api/bookmarks`.
- The `bookmarks` table migrations match the PHP migrations' columns and
  nullability (`value` is nullable; `bookmarkable_type` and `bookmarkable_id`
  come from `morphs()`; `user_id` is a foreign key to `users`); the model
  maps every column; nullable columns are pointers.
- The JSON shapes match: the bookmark envelope fields (id, value,
  user.{id, first_name, last_name}, bookmarkable, bookmarkable_id,
  bookmarkable_type), the success messages ("Bookmark created successfully",
  "Bookmark updated successfully", "Bookmark deleted successfully",
  "Bookmarks fetched successfully"), the 201 of create, the pagination
  `meta` envelope, the 404 of the update/delete for a missing id, the 403 of
  the learner update/delete for a non-owner.
- The permissions: `bookmark_create`, `bookmark_update`, `bookmark_delete`,
  `bookmark_list`, `bookmark_create-own`, `bookmark_update-own`,
  `bookmark_delete-own`, `bookmark_list-own` declared with
  `permissions.Define`; the seeder grants the four admin permissions to the
  `admin` role and the four `-own` permissions to the `student` role.
- The contracts: `contracts.Courses` with `TopicData` (the courses package
  provides the implementation when it is ported); the `contracts.Users`
  interface untouched.
- The morph-alias convention: `bookmarkable_type` is stored as the alias and
  shown as the class name; `canonicalMorphType` and `morphClassOf` work
  correctly.
- The tests: every PHPUnit test method of the eight test files (45 methods)
  has a Go counterpart; the two-tenant isolation test covers all eight
  endpoints.
- `port/packages/bookmarks_notes/deviations.md` exists and records every
  deliberate difference in the format the skill describes (PHP / Go / Why).

## What to write

`port/packages/bookmarks_notes/review.md` (at least 20 lines): the
route-by-route comparison, the list of what is missing or divergent, and the
confirmation that deviations.md is complete. End the file with the line
`REVIEW-COMPLETE`.

Fix what the review finds inside `api-go/bookmarksnotes/` (the gate builds,
vets and tests the package); record any remaining deliberate difference in
deviations.md. Do not change the PHP code.