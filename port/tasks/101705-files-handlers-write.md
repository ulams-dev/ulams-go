needs: 101704
gate: port/gates/go.sh files
mode: yolo
commit: feat(files): port the file upload, move and delete handlers
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the three write routes of `/api/admin/file` — `upload`, `move` and
`delete` — with their FormRequest validation, permission checks, response
envelopes and tests. The service functions come from 101702; the mimes and
max-size config from 101703. The test harness from 101704 is reused.

## Routes (PHP `src/routes.php`: prefix `api/admin/file`, middleware `auth:api`)

| Method | Path | Controller@method | Permission (FormRequest `authorize`) |
|--------|------|-------------------|--------------------------------------|
| POST | /api/admin/file/upload | `FileApiController@upload` | `file_create` |
| POST | /api/admin/file/move | `FileApiController@move` | `file_update` |
| DELETE | /api/admin/file/delete | `FileApiController@delete` | `file_delete` |

In Go the `auth:api` guard is `passport.Auth` and the permission check is
`permissions.Require("<permission>")` route middleware. Register with
`app.API(routes)`; Register stays idempotent.

## JSON shapes (the envelopes `UlamsBaseController` builds)

- `upload` (multipart, `target` + `file[]`): if any file already exists,
  respond **409** with `"Following files already exist: <paths joined by ', '>"`;
  otherwise `service->putAll` and respond **200** with the result array and
  message `'files uploaded successfully'`. Validation: `mimes:` from
  `files.mimes` and `max:` from `files.max_size_kb` on each uploaded file.
- `move` (`source_url`, `destination_url`): message `'file moved
  successfully'`; `MoveException` → 422.
- `delete` (`url`): message `'file deleted successfully'`;
  `CannotDeleteFile` → 400; out-of-bounds → 405.
- Validation failures: 422 `{"message":..., "errors":{...}}`.

## PHP to read (line counts verified with `wc -l`)

- `api/packages/files/src/Http/Controllers/FileApiController.php` (98) — `upload` l.33-46, `move` l.65-70, `delete` l.72-77.
- `api/packages/files/src/Http/Requests/FileUploadRequest.php` (35)
- `api/packages/files/src/Http/Requests/FileMoveRequest.php` (48)
- `api/packages/files/src/Http/Requests/FileDeleteRequest.php` (42)
- `api/packages/files/src/Http/Controllers/Swagger/FileApiSwagger.php` (377) — annotations only; skim for the operationIds `admin.file.upload.post`, `admin.file.move.post`, `admin.file.delete.delete` and record them under "Not yet ported".
- `api/packages/files/tests/Api/FilesApiUploadTest.php` (181) — 9 methods.
- `api/packages/files/tests/Api/FilesApiMoveTest.php` (71) — 6 methods.
- `api/packages/files/tests/Api/FilesApiDeleteTest.php` (47) — 5 methods.
- `api/packages/files/tests/Api/FilesApiDeleteS3Test.php` (49) — 3 methods.

About 600 lines of source plus 348 lines of test.

## Go files to create or change

- `api-go/files/handlers.go` — the `Upload`, `Move` and `Delete` handlers and
  their input structs (named after the FormRequests: `FileUpload`,
  `FileMove`, `FileDelete`). The upload input carries a `*web.Upload` field
  (or a slice of them) with `rule.Mimes(...)` and `rule.Max(kb)`; store with
  the service's `PutAll` (notes §3, §8). Answer the 409 duplicate envelope
  with `compat.Error(409, message, nil)`.
- `api-go/files/routes.go` — extend with the three routes.
- `api-go/files/handlers_test.go` — extend with the tests below.

## Tests

Port `tests/Api/FilesApiUploadTest.php` (9), `FilesApiMoveTest.php` (6),
`FilesApiDeleteTest.php` (5) and `FilesApiDeleteS3Test.php` (3) as Go feature
tests over HTTP:

- upload: single upload, size-limit rejection, invalid content type, missing
  `target`/`file`, duplicate upload (409), directory-traversal `target`
  (assert the status the PHP test asserts — the inventory records 500), and
  the data-provider over every allowed extension from `files.mimes` (200) and
  over the excluded extensions `html,php,css,java,h5p,m3u8,heic` (the PHP
  test asserts 302 — reproduce the asserted status and record why).
- move: within root, from root, to root, missing file, missing source,
  missing destination.
- delete: file from the main directory, from a subdirectory, a directory with
  files, a non-existent file (400), out of bounds (405).
- deleteS3: delete through the S3 disk driver — delete a file, delete a
  directory prefix with nested files, non-existent → 400. The Go S3 disk comes
  from `tenancy.Disk(ctx)` for a tenant with S3 (the tenancy package's
  `aws-sdk-go-v2` support, already in `port/DEPENDENCIES.md`); fake it the way
  the tenancy S3 tests do, or record the deviation if an in-memory S3 fake is
  not reachable.
- Guest → 401; a user without the permission → 403.
- The two-tenant isolation test for these endpoints: a file uploaded on tenant
  a is invisible on tenant b (the list on b does not contain it; deleting b's
  copy of the path answers 400).

Tests that touch a stream or a timer use a timeout.

## Deviations to record (append to port/packages/files/deviations.md)

- The upload test's 302 for excluded extensions and 500 for a
  directory-traversal `target`: reproduce the asserted statuses and record the
  reason (the inventory notes the exact cause is undocumented).
- The S3 delete tests: whether an in-memory S3 fake is reachable or the tests
  run against a real S3-compatible disk.
- The Swagger operationIds are not ported (no OpenAPI layer yet).