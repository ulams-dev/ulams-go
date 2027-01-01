needs: 101701
gate: port/gates/go.sh files
mode: yolo
commit: feat(files): port the FileService and its error types
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port `Ulams\Files\Http\Services\FileService` — the whole service behind the
five file endpoints — and the package's four error types with their HTTP
status codes. The service is the only place that touches the storage disk
and the `users.access_to_directories` column.

## PHP to read (line counts verified with `wc -l`)

- `api/packages/files/src/Http/Services/Contracts/FileServiceContract.php` (25) — the eight public methods.
- `api/packages/files/src/Http/Services/FileService.php` (267) — `findAll` (duplicate check), `putAll` (store each upload, `PutAllException` on false, returns `{name, created_at, mime, url}` where `name` is the FULL storage path), `listInfo` (bounds-check, top-level listing, per-user access filter, directories first, reindex), `findByName` (recursive listing + name/slug match), `delete` (strip URL prefix, bounds-check, deleteDirectory/delete/`CannotDeleteFile`), `move` (`MoveException` on false or `FileNotFoundException`), `addUserAccessToDirectory` / `removeUserAccessToDirectory` (append/remove one entry, dedupe, save through the user repository). Private helpers: `cleanFilename` (slug + original extension), `urlToPath`, `getUserAccessToDirectories`, `saveUserAccessToDirectory`, `checkUserAccessToFile` (a user with `file_list` sees everything; otherwise `access_to_directories` entries match directories, `Str::contains` matches files), `isOfBounds` (collapse `/./` and `x/../`, throw when `../` remains), `metadataToArray` (`{name, url, created_at, mime, isDir}`, `mime` is `"directory"` for dirs).
- `api/packages/files/src/Http/Exceptions/CannotDeleteFile.php` (25) — HTTP 400.
- `api/packages/files/src/Http/Exceptions/DirectoryOutsideOfRootException.php` (22) — extends `\LogicException`, HTTP 405.
- `api/packages/files/src/Http/Exceptions/MoveException.php` (33) — HTTP 422.
- `api/packages/files/src/Http/Exceptions/PutAllException.php` (32) — HTTP 422.
- `api/packages/files/src/Http/Exceptions/Contracts/Renderable.php` (12) — the render contract.
- `api/packages/files/src/Http/Exceptions/Handler.php` (60) — renders `Renderable`; maps `AccessDeniedHttpException` to 403 `{"error": message}`.
- `api/packages/files/src/UlamsFilesServiceProvider.php` (50) — the singleton binding (l.15-17) and the app-wide exception-handler binding (l.36-38).
- `api/packages/files/tests/Services/FileServiceTest.php` (57) — the two tests this task ports.

About 526 lines of source plus 57 lines of test.

## Go files to create

- `api-go/files/service.go` — the `FileService` as plain functions taking
  `context.Context` first (the house pattern; there is no interface layer in
  Go unless another package needs it). Every disk operation goes through
  `tenancy.Disk(ctx)` (notes §8) — the tenant's disk, the Go counterpart of
  PHP's default disk (`local` or `s3`). The `access_to_directories` read and
  write go through `models.User` (import `app/models`, add the exception row
  to `port/CONTRACTS.md` if one is not already listed for `files`): read the
  column, decode the JSON array, and write it back with `model.Update` — the
  Go counterpart of `UserRepositoryContract::update`. Port `isOfBounds`,
  `cleanFilename`, `urlToPath`, `checkUserAccessToFile` and
  `metadataToArray` exactly; the per-user access filter is the behaviour the
  `file_list_self` tests depend on.
- `api-go/files/errors.go` — the four error types as Go errors carrying the
  PHP status codes: `CannotDeleteFile` → 400, `DirectoryOutsideOfRoot` →
  405, `Move` → 422, `PutAll` → 422, each with the PHP message text
  (`Failed to delete the file "<name>"`, `Directory "<dir>" is outside of
  allowed root`, `Cannot move file <src> to <dst>`, `Cannot put file <name>
  to <dir>`). `web.Fail` must answer the status the error carries; follow how
  an existing package renders a status-carrying error (check the framework
  docs and `compat`). The `AccessDeniedHttpException` → 403
  `{"error": message}` mapping is already the framework's 403 shape — record
  it as parity, not a new handler.
- `api-go/files/service_test.go` — the tests below.

## Routes, tables, JSON

No routes in this task. Table: `users.access_to_directories` (from 101701).
JSON shapes the service produces (the handlers from 101704/101705 wrap them):
a listing entry `{name, url, created_at, mime, isDir}` and an upload result
`{name, created_at, mime, url}` where `name` is the full storage path, not
the basename — keep that quirk and record it.

## Tests

Port `tests/Services/FileServiceTest.php` (2 methods) as Go tests that call
the service functions directly with `client.Context()` (never
`context.Background()`):

- `addUserAccessToDirectory` appends the directory and deduplicates it.
- `removeUserAccessToDirectory` removes one entry.

Both assert the `users.access_to_directories` column after the call. Add a
bounds-check test (`isOfBounds` throws on `../` escape) and a
`checkUserAccessToFile` test (a `file_list` user sees everything; a
`file_list_self` user sees only the directories in
`access_to_directories`), because the handler tasks depend on them.

## Deviations to record (append to port/packages/files/deviations.md)

- The PHP `Handler` is bound app-wide by this package's provider
  (l.36-38); in Go the framework's exception handler renders the errors, so
  there is no per-package handler binding — record the mapping as parity.
- The `Renderable` contract has no Go counterpart; the error types carry the
  status directly.
- The singleton binding (`FileServiceContract => FileService`) has no Go
  counterpart; the service is a set of functions.
- Any difference in the `name`-is-the-full-path quirk or the error message
  text.