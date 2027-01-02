# Review: api-go/files

Task 101799-files-review. Compares `api-go/files/` with
`port/packages/files/inventory.md` route by route, service method by service
method and test by test. The port is complete: every route, service method,
helper, rule, enum, config value, listener, migration, seeder and the 41
PHPUnit test methods are present, and `deviations.md` records every deliberate
difference. Two small gaps were fixed during this review (the move endpoint's
missing two-tenant isolation coverage, and the `AccountConfirmed` listener's
registration timing, which broke three identity SCIM tests); no follow-up task
files were needed.

## Route-by-route comparison

The inventory's route table (src/routes.php, prefix `api`, inner prefix
`admin/file`, middleware `auth:api`) against `api-go/files/routes.go`:

| Method | Path | PHP permission | Go middleware | Match |
|--------|------|----------------|---------------|-------|
| GET | /api/admin/file/list | `file_list` OR `file_list_self` | `passport.Auth` + `permissions.RequireAny(file_list, file_list_self)` | yes |
| GET | /api/admin/file/find | `file_list` OR `file_list_self` | `passport.Auth` + `permissions.RequireAny(file_list, file_list_self)` | yes |
| POST | /api/admin/file/upload | `file_create` | `passport.Auth` + `permissions.Require(file_create)` | yes |
| POST | /api/admin/file/move | `file_update` | `passport.Auth` + `permissions.Require(file_update)` | yes |
| DELETE | /api/admin/file/delete | `file_delete` | `passport.Auth` + `permissions.Require(file_delete)` | yes |

All five routes carry the same path, verb and permission check as the
inventory. The PHP checks the permission in each FormRequest's `authorize()`;
the Go port carries it as route middleware (`permissions.Require` /
`RequireAny`), the house counterpart, answering the 403
`{"error": "This action is unauthorized."}` the PHP `AuthorizationException`
renders (asserted by `TestFileEndpointsWithoutPermissionForbidden` and
`TestFileWriteEndpointsWithoutPermissionForbidden`). The `auth:api` guard is
`passport.Auth`. The tenant is resolved by the global tenancy `Identify`
middleware, so the package's routes only add auth and permission.

## Envelope and field-name comparison

- **list / find** — `handlers.go` builds the manual pagination envelope by
  hand (`fileListPage` + `newFileListPage`): `{success, message:"file list
  fetched successfully", data:{current_page, per_page, last_page, total,
  data:[{name, url, created_at, mime, isDir}]}}`. This is NOT the framework
  paginator envelope (deviation 22). Field names match the PHP
  `metadataToArray` exactly; `mime` is `"directory"` for a directory.
- **upload** — answers 200 with the result array and message "files uploaded
  successfully", or 409 "Following files already exist: <paths joined by
  ', '>" on duplicates (`Upload`). The result `name` is the FULL storage path,
  not the basename — the PHP quirk, kept (`UploadResult.Name` = the stored
  path; deviation 9).
- **move** — "file moved successfully" (`Move`).
- **delete** — "file deleted successfully" (`Delete`).

## Error-behaviour comparison

| PHP exception / case | Status | Go type | Match |
|----------------------|--------|---------|-------|
| `CannotDeleteFile` | 400 | `CannotDeleteFileError` | yes |
| `DirectoryOutsideOfRootException` | 405 | `DirectoryOutsideOfRootError` | yes |
| `MoveException` | 422 | `MoveError` | yes |
| `PutAllException` | 422 | `PutAllError` | yes |
| validation failure | 422 | `web.Fail` on `r.Validate` | yes |
| guest (no token) | 401 | `passport.Auth` | yes |
| missing permission | 403 | `permissions.Require` | yes |

The four error types (`errors.go`) carry the PHP message and status behind a
`StatusCode() int` method; the framework's `web.Fail` renders the status with
the `{"message": ...}` body the PHP `render()` builds (deviation 8). The
per-user access filter (`CheckUserAccessToFile`): a user holding `file_list`
sees everything; otherwise only the `access_to_directories` entries
(`file_list_self`), matching the PHP `checkUserAccessToFile`.

## Service, helper, rule, enum and config comparison

- `FileService` methods — `findAll`→`FindAll`, `putAll`→`PutAll`,
  `listInfo`→`ListInfo`, `findByName`→`FindByNameEntries`, `delete`→
  `DeleteFile`, `move`→`MoveFile`, `addUserAccessToDirectory`→
  `AddUserAccessToDirectory`, `removeUserAccessToDirectory`→
  `RemoveUserAccessToDirectory`; private helpers `cleanFilenameString`,
  `urlToPath`, `getUserAccessToDirectories`→`userAccessToDirectories`,
  `saveUserAccessToDirectory`, `checkUserAccessToFile`→`CheckUserAccessToFile`,
  `isOfBounds`→`IsOfBounds`, `metadataToArray` all present (`service.go`).
- `FileHelper` — `GetFilePath` and `GetMimesRule` (`helpers.go`); the
  `contracts.Files` interface is provided via `contracts.Provide`
  (`helpers.go` filesService).
- `FileOrStringRule` — `rules.go`, with the PHP failure messages "File not
  exist" and "Path must start with :pathPrefix".
- Enums — `FilePermissions` (five `file_*` names) and `DirectoryNames`
  (avatars, course, webinar, stationary-events) as plain string constants
  (`permissions.go`; deviation 15).
- Config — `files.mimes` and `files.max_size_kb` read from `FILES_MIMES` /
  `FILES_MAX_SIZE_MB` (`config.go`; deviation 19).

## Migration, seeder and listener comparison

- **Migration** — `migrations/migrations.go` adds `users.access_to_directories`
  json nullable, guarded on the column's absence, PHP column name.
- **Seeder** — `seeders.go` `SeedFilePermissions` find-or-creates the `admin`
  and `tutor` roles and the five `file_*` permissions on guard `api`, grants
  all five to both roles, idempotent. The five names are declared with
  `permissions.Define` in `package.go`.
- **Listeners** — `listeners.go` registers the `AccountConfirmed` listener
  (in-process, `laravel.ListenAtDispatch` — the counterpart of the PHP
  synchronous `Event::listen` closure; see "What I fixed" #2); the six
  listeners whose events belong to the unported courses, webinar and
  stationary-events packages are commented stubs naming each event and
  directory path, recorded under "Not yet ported" (deviation 40). All seven
  are classified in-process (deviation 39).

## Test-by-test comparison

The 41 PHPUnit test methods (inventory's Tests table) against the Go tests in
`api-go/files/`:

| PHP test file (methods) | Go tests | Count |
|-------------------------|----------|-------|
| FilesApiListTest (7) | TestFileListMainDirectory, TestFileListGivenDirectory, TestFileListRecursiveListInDirectory, TestFileListInvalidDirectory, TestFileListInvalidPerPage, TestFileListInvalidPage, TestFileListWithAccessToDirectories | 7 |
| FilesApiFindByNameTest (6) | TestFileFindByNameEquals, TestFileFindByNameContains, TestFileFindInvalidDirectory, TestFileFindInvalidPerPage, TestFileFindInvalidPage, TestFileFindByNameWithAccessToDirectories | 6 |
| FilesApiUploadTest (9) | TestFileUploadSingleFile, TestFileUploadOverSizeLimit, TestFileUploadInvalidContentType, TestFileUploadMissingTarget, TestFileUploadMissingFile, TestFileUploadDuplicate, TestFileUploadDirectoryTraversal, TestFileUploadAllowedExtensions, TestFileUploadExcludedExtensions | 9 |
| FilesApiMoveTest (6) | TestFileMoveExistingFileInRoot, TestFileMoveExistingFileFromRoot, TestFileMoveExistingFileToRoot, TestFileMoveMissingFile, TestFileMoveFileWithMissingSource, TestFileMoveFileWithMissingDestination | 6 |
| FilesApiDeleteTest (5) | TestFileDeleteFromMainDirectory, TestFileDeleteFromSubdirectory, TestFileDeleteDirectoryWithFiles, TestFileDeleteNonExistentFile, TestFileDeleteOutOfBounds | 5 |
| FilesApiDeleteS3Test (3) | TestFileDeleteS3DeletesAFile, TestFileDeleteS3DeletesADirectoryWithItsFiles, TestFileDeleteS3NonExistentFile | 3 |
| FileServiceTest (2) | TestAddUserAccessToDirectory, TestRemoveUserAccessToDirectory | 2 |
| FileHelperTest (1) | TestGetFilePath | 1 |
| FileOrStringRuleTest (2) | TestFileOrStringRuleFileBranch, TestFileOrStringRulePathBranch | 2 |
| **Total** | | **41** |

All 41 PHPUnit test methods are ported. Additional Go tests beyond the 41:
guest 401 and no-permission 403 for the read and write endpoints, two-tenant
isolation tests, listener tests (TestAccountConfirmedAddsAvatarDirectory,
TestAccountConfirmedListenerRunsInProcessNotQueued,
TestAccountConfirmedListenerDataIsIsolatedBetweenTenants), seeder and
migration tests, and the unit tests TestIsOfBounds, TestCheckUserAccessToFile
and TestGetMimesRule.

## Two-tenant isolation coverage

The task requires a two-tenant isolation test for every endpoint:

- **list, find** — `TestFileEndpointsAreInvisibleAcrossTenants`: a file on
  tenant a is invisible on tenant b's list and find.
- **upload** — `TestFileUploadIsInvisibleAcrossTenants`: a file uploaded on
  tenant a is invisible on tenant b's list.
- **delete** — `TestFileUploadIsInvisibleAcrossTenants`: deleting tenant b's
  copy of tenant a's path answers 400.
- **move** — was NOT covered before this review; see "What I fixed" below.

## What is missing

Nothing structural. Every route, service method, helper, rule, enum, config
value, listener, migration, seeder and all 41 test methods are present. The
only gap found was the move endpoint's missing isolation coverage (fixed
below). `deviations.md` exists and records every deliberate difference: the
manual pagination envelope (22), the in-process listener classification (39),
the `name`-is-the-full-path quirk (9), the 302/500 upload statuses (31, 32,
33), the unported listeners (40), the `files` → `app/auth` import exception
(41), and the Swagger operationIds under "Not yet ported" (23, 36).

## What I fixed

**1. The move endpoint's missing isolation coverage.** The move endpoint had no
two-tenant isolation assertion. I extended
`TestFileUploadIsInvisibleAcrossTenants` (`handlers_test.go`) to assert that a
move of tenant a's file on tenant b fails with the 422 the `MoveException`
renders (the source does not exist on b's disk) and that tenant a's file is
untouched by the failed move. This brings the isolation coverage to all five
endpoints.

**2. The `AccountConfirmed` listener's registration timing.** The full gate
(`port/gates/go.sh`, all packages) failed three identity SCIM tests —
`TestScimUsersIfMatchGuardsPutPatchDelete`,
`TestScimUsersIfMatchGuardsPutPatchAndDelete` and
`TestScimUsersPatchFailingOperationChangesNothing` — each with a 412 or a
changed-resource where the PHP test expects a 200 / an unchanged resource. The
cause was in this package, not in identity: the SCIM user create dispatches
`AccountConfirmed` inside the provisioner's database transaction, and the files
`AccountConfirmed` listener (`AddAvatarDirectoryOnAccountConfirmed`) writes the
user's `access_to_directories`, which bumps `users.updated_at`. Registered with
`laravel.Listen`, that write is deferred to after the transaction commits, so
the create answer's `meta.lastModified`/`version` (hashed over
`max(user.updated_at, ext.updated_at)`) is computed from a stale
`user.updated_at` and no longer matches the row a later GET reads — the
If-Match precondition then answers the 412. The PHP listener is a synchronous
`Event::listen` closure that runs at dispatch, inside the transaction, so the
PHP answer carries the post-listener state. I changed the registration to
`laravel.ListenAtDispatch` (`listeners.go`), the framework's counterpart of the
PHP synchronous closure: the write takes part in the dispatching transaction,
the create answer carries the post-listener state, and the three identity tests
pass. `deviations.md` #39 records the change and its reason; the stale
"after the response" comments in `listeners.go` and `listeners_test.go` are
updated. The three files `AccountConfirmed` listener tests still pass (they
dispatch outside a transaction, where both registrations run the listener at
dispatch), and `go vet` is clean.

## Follow-up tasks

None. No larger gaps were found, so no `port/tasks/10179N-files-<slug>.md`
files were written.

REVIEW-COMPLETE