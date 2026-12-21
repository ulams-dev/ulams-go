needs: 100201 100202 100203 100204
gate: port/gates/go.sh && port/gates/file.sh port/packages/pages/review.md REVIEW-COMPLETE
mode: yolo
commit: docs(pages): review the pages port against the inventory
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Review the `pages` port: compare `api-go/pages/` with
`port/packages/pages/inventory.md` route by route, list what is missing, and
write `port/packages/pages/review.md`.

## What to check

- Every route the inventory names exists in `api-go/pages/routes.go` with
  the same path, verb, middleware and permission: GET `/api/admin/pages`,
  GET `/api/admin/pages/{id}`, POST `/api/admin/pages`, DELETE
  `/api/admin/pages/{id}`, PATCH `/api/admin/pages/{id}`, GET `/api/pages`,
  GET `/api/pages/{slug}`.
- The `pages` table migrations match the PHP migrations' columns and
  nullability (no unique index on `slug`; `active` defaults to `true`; the
  timestamps are nullable); the model maps every column; nullable columns
  are pointers.
- The JSON shapes match: the page envelope fields (id, title, slug,
  author_id, content, active — no timestamps), the success messages of both
  controllers ("pages list retrieved successfully", "page created
  successfully", "page updated successfully", "page fetched successfully"),
  the delete message "page updated successfully" (the copy-paste bug), the
  201 of create, the pagination `meta` envelope, the 404 of the read/update/
  delete for a missing id, the 403 of the front read for an inactive page.
- The permissions: `page_list`, `page_read`, `page_create`, `page_update`,
  `page_delete` declared with `permissions.Define`; the seeder grants them
  to the admin role.
- The contracts: `contracts.Pages` provided by the pages package
  (`PageRef`, `PageUpdate`); the `contracts.Users` interface untouched.
- The tests: every PHPUnit test method of the five test files (21 methods)
  has a Go counterpart; the two-tenant isolation test covers all seven
  endpoints.
- `port/packages/pages/deviations.md` exists and records every deliberate
  difference in the format the skill describes (PHP / Go / Why).

## What to write

`port/packages/pages/review.md` (at least 20 lines): the route-by-route
comparison, the list of what is missing or divergent, and the confirmation
that deviations.md is complete. End the file with the line
`REVIEW-COMPLETE`.

Fix what the review finds inside `api-go/pages/` (the gate builds, vets and
tests the package); record any remaining deliberate difference in
deviations.md. Do not change the PHP code.