needs: 100101 100102 100103 100104
gate: port/gates/go.sh && port/gates/file.sh port/packages/tags/review.md REVIEW-COMPLETE
mode: yolo
commit: docs(tags): review the tags port against the inventory
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Review the `tags` port: compare `api-go/tags/` with
`port/packages/tags/inventory.md` route by route, list what is missing, and
write `port/packages/tags/review.md`.

## What to check

- Every route the inventory names exists in `api-go/tags/routes.go` with the
  same path, verb, middleware and permission: GET `/api/tags`, GET
  `/api/tags/unique`, POST `/api/admin/tags`, DELETE `/api/admin/tags`, GET
  `/api/admin/tags/unique`, GET `/api/admin/tags/{tag}`.
- The `tags` table migration matches the PHP migration's columns and
  nullability; the model maps every column; nullable columns are pointers.
- The JSON shapes match: the tag envelope fields (id, title,
  morphable_type, morphable_id, created_at, updated_at), the unique
  endpoints' `[{"title": ...}]`, the success and error messages of
  `TagsAPIController` ("Tag created successfully", "Tags fetched
  successfully", "Tag fetched successfully", "Tags deleted successfully",
  "Tags unique fetched successfully", "Tag not found", "Tags not found"),
  the 404 of destroy when no row was deleted, the 200 (not 201) of create.
- The permissions: `tags_create`, `tags_delete`, `tags_list`, `tags_update`
  declared with `permissions.Define`; the seeder grants them to the admin and
  tutor roles.
- The contracts: `contracts.Tags` provided by the tags package;
  `contracts.Courses` consumed by `UniqueTagsFromActiveCourses`.
- The tests: every PHPUnit test method of `TagsApiTest.php` (9 methods) has
  a Go counterpart; the two-tenant isolation test covers all six endpoints.
- `port/packages/tags/deviations.md` exists and records every deliberate
  difference in the format the skill describes (PHP / Go / Why).

## What to write

`port/packages/tags/review.md` (at least 20 lines): the route-by-route
comparison, the list of what is missing or divergent, and the confirmation
that deviations.md is complete. End the file with the line
`REVIEW-COMPLETE`.

Fix what the review finds inside `api-go/tags/` (the gate builds, vets and
tests the package); record any remaining deliberate difference in
deviations.md. Do not change the PHP code.