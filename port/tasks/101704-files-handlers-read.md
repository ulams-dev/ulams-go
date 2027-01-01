needs: 101703
gate: port/gates/go.sh files
mode: yolo
commit: feat(files): port the file list and find-by-name handlers
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port two of the five `/api/admin/file` routes — `list` and `find` — with
their FormRequest validation, permission checks, the manual pagination
envelope, and the package's Go test harness. The service functions come from
101702; the config and enums from 101703.

## Routes (PHP `src/routes.php`: prefix `api/admin/file`, middleware `auth:api`)

| Method | Path | Controller@method | Permission (FormRequest `authorize`) |
|--------|------|-------------------|--------------------------------------|
| GET | /api/admin/file/list | `FileApiController@list` | `file_list` OR `file_list_self` |
| GET | /api/admin/file/find | `FileApiController@findByName` | `file_list` OR `file_list_self` |

In Go the `auth:api` guard is `passport.Auth` and the OR permission check is
`permissions.RequireAny("file_list", "file_list_self")` route middleware (it
answers the 403 "This action is unauthorized." the PHP `AuthorizationException`
renders). Register the routes with `app.API(routes)`; the `/api` prefix comes
from the API group. Register stays idempotent.

## JSON shapes (the envelopes `UlamsBaseController` builds)

- `list` and `find` answer the manual pagination envelope
  `{"success": true, "message": "file list fetched successfully", "data":
  {"current_page":.., "per_page":.., "last_page":.., "total":.., "data":[...]}}`
  — `last_page` is `ceil(count/perPage)`. This is NOT the framework paginator
  envelope; build it by hand to match PHP exactly. Each data item is
  `{name, url, created_at, mime, isDir}`.
- Query params: `directory`, `name` (find only), `page` (default 1),
  `perPage` (default 50). Invalid `page`/`perPage` are rejected (422).
- An out-of-bounds `directory` answers the service's 405
  (`DirectoryOutsideOfRoot`); record the exact status the PHP test asserts.

## PHP to read (line counts verified with `wc -l`)

- `api/packages/files/src/routes.php` (14)
- `api/packages/files/src/Http/Controllers/FileApiController.php` (98) — `list` l.48-63, `findByName` l.79-97 (read the whole file; the write methods belong to 101705).
- `api/packages/files/src/Http/Requests/FileListingRequest.php` (54)
- `api/packages/files/src/Http/Requests/FileFindByNameRequest.php` (59)
- `api/packages/files/src/Http/Controllers/Swagger/FileApiSwagger.php` (377) — annotations only; skim for the operationIds `admin.file.list.get`, `admin.file.find.get` and record them under "Not yet ported".
- `api/packages/files/tests/TestCase.php` (109) — the test base: seeds `PermissionTableSeeder`, `Storage::fake()`, creates a user with all five file permissions, `actingAs(..., 'api')`.
- `api/packages/files/tests/Api/FilesApiListTest.php` (205) — 7 methods.
- `api/packages/files/tests/Api/FilesApiFindByNameTest.php` (168) — 6 methods.

About 602 lines of source plus 482 lines of test.

## Go files to create

- `api-go/files/handlers.go` — the `List` and `FindByName` handlers and
  their input structs (named after the FormRequests: `FileListing`,
  `FileFindByName`; `json` tags name the query fields, `Rules()` holds the
  validation). Read query params with `r.Query[T]()` (the pattern in
  `api-go/auth/handlers_admin_tokens.go`). Build the manual pagination
  envelope; answer through `compat`.
- `api-go/files/routes.go` — the routes function; extend `Package.Register`
  to register it with `passport.Auth` + `permissions.RequireAny`.
- `api-go/files/helpers_test.go` — the test harness (the example §2.7
  helpers: passport keys, personal access client, user, token) plus a
  `files`-specific setup that seeds a user holding the file permissions and a
  fake storage disk (`laraveltest.FakeDisk`, notes §8) with a known directory
  tree. The PHP `TestCase` fakes the default disk and creates a user with all
  five permissions; the Go harness does the same.
- `api-go/files/handlers_test.go` — the tests below.

## Tests

Port `tests/Api/FilesApiListTest.php` (7 methods) and
`tests/Api/FilesApiFindByNameTest.php` (6 methods) as Go feature tests over
HTTP (the example §2.8 pattern):

- list: main directory listing, listing a given directory, recursive
  listing, invalid directory (out of bounds), invalid `perPage`/`page`, and a
  `file_list_self` user filtered by `access_to_directories`.
- find: exact and contains matching, invalid directory/perPage/page, and
  access-to-directories filtering.
- Guest (no token) → 401; a user without either permission → 403.
- The two-tenant isolation test for these endpoints: a file stored on tenant
  a is invisible on tenant b (the list on b does not contain it).

Tests that touch a stream or a timer use a timeout so a hang fails instead of
stalling the loop.

## Deviations to record (append to port/packages/files/deviations.md)

- The manual pagination envelope is built by hand to match PHP, not the
  framework paginator (a client could tell: the keys `current_page`,
  `per_page`, `last_page`, `total` and the nested `data`).
- The Swagger operationIds are not ported (no OpenAPI layer yet).
- The exact status for an out-of-bounds directory, if it differs from the
  service's 405.