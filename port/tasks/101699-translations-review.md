needs: 101601 101602 101603 101604 101605 101606
gate: port/gates/go.sh && port/gates/file.sh port/packages/translations/review.md REVIEW-COMPLETE
mode: yolo
commit: docs(translations): review the translations port against the inventory
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Review the `translations` port: compare `api-go/translations/` with
`port/packages/translations/inventory.md` route by route, list what is
missing, and write `port/packages/translations/review.md`.

## What to check

- Every route the inventory names exists with the same path, verb, middleware
  and permission: GET `/api/admin/translations` (auth:api, `translation_list`
  or `translation_list_readonly`), POST `/api/admin/translations` (auth:api,
  `translation_create`), PUT `/api/admin/translations/{id}` (auth:api,
  `translation_update`), GET `/api/admin/translations/{id}` (auth:api,
  `translation_read`), DELETE `/api/admin/translations/{id}` (auth:api,
  `translation_delete`), POST `/api/admin/translations/retrieve` (auth:api,
  no permission), GET `/api/translations` (public, no middleware).
- The table: `language_lines` carries every PHP column (id, group indexed,
  key, text holding the `{locale: translation}` JSON object, public boolean
  default false, created_at, updated_at); the two PHP migrations are ported
  forward-only with the PHP column names.
- The JSON shapes: the admin resource (id, group, key, text, public,
  created_at, updated_at), the public resource (id, group, key, text — no
  public, no timestamps), the retrieve resource (key, value), the compat
  envelopes and their messages ("Language lines retrieved successfully",
  "Language line saved successfully", "Language line updated successfully",
  "Language line deleted successfully", "Error while deleting a language
  line", "Retrieve translation successfully"), the 201 on create, the 404 on
  a missing id and on a failed delete.
- The permissions: the six names (`translation_list`, `translation_create`,
  `translation_read`, `translation_update`, `translation_delete`,
  `translation_list_readonly`) are declared with `permissions.Define`, and the
  `translations:permissions` seeder grants all six to admin and
  `translation_list_readonly` to tutor.
- The services: the admin list search (exact matches on group, key, public)
  and order, the public list criteria (public = true, optional key/group
  filters, created_at desc default), create/update/delete, and the retrieve
  resolver (database translations merged over file translations, the locale
  region stripped, full key → one result, group key → one result per leaf).
- The command: `translations:merge-permissions` is in-process and regenerates
  the merged permission keys into the lang files.
- The tests: every PHPUnit test method of the 11 test files (32 methods) has a
  Go counterpart or a recorded deviation — the create (4), delete (3), list
  (7), public list (7), show (2), update (2), retrieve (3), merge command (1),
  AcceptLanguage (1, ported in compat), translation loader (1) and translation
  manager (1) tests; the two-tenant isolation tests cover the endpoints.
- `port/packages/translations/deviations.md` exists and records every
  deliberate difference in the format the skill describes (PHP / Go / Why),
  including the in-process classification of the merge command, the
  AcceptLanguage-in-compat and the Swagger-operationIds "Not yet ported"
  entries.

## What to write

`port/packages/translations/review.md` (at least 20 lines): the route-by-route
comparison, the list of what is missing or divergent, and the confirmation
that deviations.md is complete. End the file with the line `REVIEW-COMPLETE`.

Fix what the review finds inside `api-go/translations/` (the gate builds,
vets and tests the package); record any remaining deliberate difference in
deviations.md. For larger gaps write follow-up task files
`10169Na-translations-<slug>.md` (N from 0 to 8, same format and size rules,
`needs:` this review), list them in `review.md`, and still end with
`REVIEW-COMPLETE`. Do not change the PHP code.