needs: 101701 101702 101703 101704 101705 101706
gate: port/gates/go.sh && port/gates/file.sh port/packages/files/review.md REVIEW-COMPLETE
mode: yolo
commit: docs(files): review the ported files package
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Review task for the `files` package: compare `api-go/files/` with
`port/packages/files/inventory.md` route by route, service method by service
method and test by test, list what is missing, fix small gaps yourself, and
write `port/packages/files/review.md`.

## What to check

- All five routes exist with the same path, verb, middleware and permission
  check as the inventory's route table: GET /api/admin/file/list
  (`file_list` OR `file_list_self`), GET /api/admin/file/find (same),
  POST /api/admin/file/upload (`file_create`), POST /api/admin/file/move
  (`file_update`), DELETE /api/admin/file/delete (`file_delete`), all behind
  passport auth (PHP `auth:api`).
- The JSON envelopes and field names: list and find answer the manual
  pagination envelope `{success, message:"file list fetched successfully",
  data:{current_page, per_page, last_page, total, data:[{name, url,
  created_at, mime, isDir}]}}`; upload answers 200 with the result array and
  message "files uploaded successfully", or 409 "Following files already
  exist: ..." on duplicates; move "file moved successfully"; delete "file
  deleted successfully". The upload result `name` is the FULL storage path,
  not the basename (the PHP quirk).
- The error behaviour: `CannotDeleteFile` → 400, `DirectoryOutsideOfRoot` →
  405, `MoveException` → 422, `PutAllException` → 422; validation → 422;
  guest → 401; missing permission → 403 "This action is unauthorized."; the
  per-user access filter (`file_list` sees everything, `file_list_self` only
  the `access_to_directories` entries).
- The migration and seeder: `users.access_to_directories` json nullable; the
  five `file_*` permissions on guard "api" granted to `admin` and `tutor`,
  idempotent, and the five names declared with `permissions.Define`.
- The listeners: the seven in-process listeners; `AccountConfirmed` wired,
  the six whose events are not ported yet recorded under "Not yet ported".
- The helpers, rule, enums and config: `GetFilePath`/`GetMimesRule`, the
  file-or-string rule, the permission and directory-name constants,
  `files.mimes`/`files.max_size_kb`, and the `contracts.Files` interface.
- The tests: the 41 PHPUnit test methods ported, plus a two-tenant isolation
  test for every endpoint.
- `port/packages/files/deviations.md` exists and records every deliberate
  difference (the manual pagination envelope, the in-process listener
  classification, the `name`-is-the-full-path quirk, the 302/500 upload
  statuses, the unported listeners, the `files` → `app/auth` import
  exception, the Swagger operationIds under "Not yet ported").

## What to do

- Fix small gaps yourself (about 150 lines of Go in total).
- For larger gaps, write follow-up task files
  `port/tasks/10179N-files-<slug>.md` (N from 0 to 8, the same format and
  size rules as the other task files, `needs:` 101799), list them in
  `review.md`, and still end with `REVIEW-COMPLETE`.
- Write `port/packages/files/review.md`: the route-by-route and
  test-by-test comparison, what is missing, what you fixed, the follow-up
  tasks, and end the file with the line `REVIEW-COMPLETE`.
- Run the gate: `port/gates/go.sh && port/gates/file.sh
  port/packages/files/review.md REVIEW-COMPLETE`.