# Deviations: api-go/files

Deliberate differences between the Go port (`api-go/files/`) and the PHP
application's behaviour. Each entry names the PHP behaviour, the Go
behaviour, and why. Written for task 101701 (the files package data layer:
the users-table migration, the models.User field and the permission
seeder); later tasks append to this file.

## 1. The seeder skips the Spatie permission cache

- **PHP** — `Ulams\Files\Database\Seeders\PermissionTableSeeder::run`
  (`api/packages/files/database/seeders/PermissionTableSeeder.php`) starts
  with `app()[\Spatie\Permission\PermissionRegistrar::class]->forgetCachedPermissions()`.
- **Go** — `files.SeedFilePermissions` does not invalidate any cache.
- **Why** — the Go permissions package invalidates its per-user cache on
  assignment, and the seeder runs against a database whose cache is empty,
  so the port skips it (the same note `api-go/core/seeders.go` and
  `api-go/permissions/seeders.go` carry).

## 2. No DatabaseSeeder wrapper

- **PHP** — the package's `DatabaseSeeder`
  (`api/packages/files/database/seeders/DatabaseSeeder.php`) only calls
  `PermissionTableSeeder::class`; the wrapper exists because Laravel's
  per-package seeder convention expects one.
- **Go** — the port registers `SeedFilePermissions` directly as the
  `files:permissions` seeder (`api-go/files/seeders.go`), with no wrapper.
- **Why** — the Go seeder list has one entry per seeder; a wrapper that
  calls one seeder adds nothing.

## 3. The migration is forward-only

- **PHP** — `AddAccessToDirectoriesToUsersTable::down`
  (`api/packages/files/database/migrations/2022_04_05_120000_add_access_to_directories_to_users_table.php`)
  drops the `access_to_directories` column.
- **Go** — `files/migrations` carries the `up` only: the guarded column
  add, no `down`.
- **Why** — the port's migrations are forward-only (the house rule every
  ported migration follows); a rollback that drops the column has no
  counterpart in the Go migrator.

## 4. models.User.AccessToDirectories is hidden from JSON

- **PHP** — the `access_to_directories` column is not in any files-package
  resource or in the core user resource's exposed fields; `FileService`
  reads it with `json_decode` and writes it back with `json_encode`
  (`api/packages/files/src/Http/Services/FileService.php`).
- **Go** — `models.User.AccessToDirectories` is a nullable
  `*db.JSON[[]string]` carrying `json:"-"`.
- **Why** — no endpoint returns the column, so a client cannot tell whether
  the field carries a json tag; hiding it keeps the model's JSON surface at
  the PHP one. The pointer is required because the column is nullable; the
  `db.JSON[[]string]` type is the framework's mapping for a json column
  (the identity package's `EmailDomains` uses the same shape).

## 5. Not yet ported

- The files package's HTTP layer (routes, handlers, the FileService
  directory-access logic) ports in a later task; this task ports the data
  layer only.
- Swagger/OpenAPI annotations: the port has no OpenAPI layer yet; record
  the operationIds for a future OpenAPI task once the HTTP layer ports.

## 6. The package listing in bootstrap/app.go

- **PHP** — the package's service provider registers the migration and the
  seeder when the application boots.
- **Go** — task 101701 added `files.New()` to `Options.Packages` in
  `api-go/bootstrap/app.go` itself; the orchestrator's listing step had not
  run yet when the task was executed.
- **Why** — the task's tests build the application through
  `bootstrap.Options()` (`app/tests`), so the package must be listed for
  its migration and seeder to register; the listing is the orchestrator's
  to keep, and this entry records that it was done here.

## 7. The service is a set of functions, not a singleton (task 101702)

- **PHP** — `UlamsFilesServiceProvider` binds
  `FileServiceContract::class => FileService::class` as a singleton
  (`api/packages/files/src/UlamsFilesServiceProvider.php` l.15-17); the
  service is a class with the disk and the user repository injected.
- **Go** — `api-go/files/service.go` is a set of plain functions taking
  `context.Context` first (the house pattern); there is no interface
  layer in Go unless another package needs one, and no singleton
  binding.
- **Why** — the Go port has no container singleton for package services;
  the context carries the tenant's database and disk instead of
  constructor injection.

## 8. The error types carry the status; there is no Renderable contract (task 101702)

- **PHP** — the four exceptions implement
  `Http/Exceptions/Contracts/Renderable.php` and build their own
  `JsonResponse(["message" => ...], $status)` in `render()`; the
  package's `Handler` (l.36-38 of the provider) is bound app-wide and
  renders `Renderable` exceptions.
- **Go** — `api-go/files/errors.go` carries the message and the status
  (`CannotDeleteFileError` 400, `DirectoryOutsideOfRootError` 405,
  `MoveError` 422, `PutAllError` 422) behind a `StatusCode() int`
  method; the framework's `web.Fail` answers the status with the
  `{"message": ...}` JSON envelope, the same body the PHP `render()`
  builds. There is no per-package handler binding and no `Renderable`
  counterpart.
- **Why** — the framework's exception handler renders the errors, so the
  per-package `Handler` binding has no counterpart; the mapping is
  parity, not a new handler. The `AccessDeniedHttpException` → 403
  `{"error": message}` mapping the PHP `Handler::register` adds is
  already the framework's 403 shape — recorded as parity.

## 9. The upload result's name is the full storage path (task 101702)

- **PHP** — `FileService::putAll` returns `['name' => $path, ...]` where
  `$path` is the FULL storage path (`directory/cleaned-filename`), not
  the basename.
- **Go** — `files.UploadResult.Name` keeps the quirk: it carries the
  path `Upload.StoreAs` returns, the full storage path.
- **Why** — the handlers from tasks 101704/101705 wrap the service's
  output; the JSON field names and values stay the PHP ones, quirk
  included.

## 10. A disk without public URLs degrades to the empty string (task 101702)

- **PHP** — `FileService` reads `$this->disk->url($path)`, which always
  answers (the default disk is `local` or `s3`, both with a URL).
- **Go** — `tenancy.Disk(ctx)` answers a local directory beneath
  `storage/app/tenants/<slug>` when the platform has no S3 configured,
  and a built local disk has no public URL: `disk.URL` answers an
  unsupported error. The port degrades the URL to the empty string
  (`diskURL`) and treats "no prefix" for the delete/move prefix strip
  (`urlToPath`, `diskBaseURL`), the way the settings package degrades
  its image and file values.
- **Why** — the Go tenant disk has no public URL in the no-S3 case;
  failing the whole listing or upload over the URL would break the
  endpoint where PHP answers. See port/packages/settings/deviations.md
  for the same decision.

## 11. The disk URL prefix comes from a probe path (task 101702)

- **PHP** — `FileService::delete` and `urlToPath` compute the prefix
  with `trim($this->disk->url('/'), '/')`; Flysystem answers the disk's
  root URL.
- **Go** — the Go disk rejects a leading-slash path, so there is no
  `url('/')` call; `diskBaseURL` asks for the URL of a probe path
  (`ulams-files-base-probe`) and strips it back off. The port also
  trims the leading slash off the result: PHP's Flysystem normalizes it
  away, the Go disk rejects it.
- **Why** — the Go disk's `clean` rejects paths starting with `/`; the
  probe and the trim are the closest equivalent of the PHP prefix strip.

## 12. created_at comes from Stat; the listing has no Flysystem metadata (task 101702)

- **PHP** — `listContents` answers metadata with `timestamp` (files) and
  the local adapter's directory entries; `metadataToArray` reads
  `timestamp`/`last_modified` and answers null when neither is set.
- **Go** — the Go disk's listing iterators answer paths only;
  `metadataToArray` reads the entry's last-modified time with
  `disk.Stat` and answers null when the disk reports none.
- **Why** — the Go disk has no Flysystem metadata structure; Stat is
  its counterpart of the metadata's timestamp.

## 13. listInfo and findByName answer an error for a missing user (task 101702)

- **PHP** — `listInfo` and `findByName` read `auth()->user()` and call
  `$user->can(...)` on it; a null user crashes with a 500.
- **Go** — the service reads `models.CurrentUser(ctx)` and answers an
  error when it is nil.
- **Why** — the Go nil dereference would panic instead of answering a
  500; the endpoints sit behind passport.Auth, so the error path is
  unreachable in practice.

## 14. No jobs, queued listeners or afterResponse dispatches (task 101702)

The files package's `FileService` carries no PHP job, queued listener or
`afterResponse` dispatch, so the durable/in-process classification of
notes §7 has nothing to record for this task. The package's
`EventServiceProvider` belongs to a later task.

## 15. The enums are plain string constants (task 101703)

- **PHP** — `Ulams\Files\Enums\FilePermissionsEnum` and
  `Ulams\Files\Enums\DirectoryNamesEnum` extend
  `Ulams\Core\Enums\BasicEnum`
  (`api/packages/files/src/Enums/*.php`).
- **Go** — `api-go/files/permissions.go` groups the names as plain string
  constants: `FilePermissions` reuses the five `permissions.Define`
  constants the package already declares (`seeders.go`), and
  `DirectoryNames` carries the four directory names.
- **Why** — the Go port has no `BasicEnum` base class; plain constants carry
  the same values, and reusing the declared permission constants keeps one
  source of truth for the five `file_*` names.

## 16. FileOrStringRule is a validation.Rule (task 101703)

- **PHP** — `Ulams\Files\Rules\FileOrStringRule` implements
  `Illuminate\Contracts\Validation\Rule` (`passes($attribute, $value)` and
  `message()`, `api/packages/files/src/Rules/FileOrStringRule.php`).
- **Go** — `api-go/files/rules.go` implements `validation.Rule`
  (`Validate(ctx, field)`), the framework's custom-rule contract.
- **Why** — the framework's rule contract is `validation.Rule`; the failure
  messages are the PHP ones ("File not exist", "Path must start with
  :pathPrefix"), the prefix placeholder filled through
  `validation.Failure.Replace`.

## 17. The contracts.Files interface is added ahead of any consumer (task 101703)

- **Go** — `contracts.Files` (`StorePublicly`, the `GetFilePath` upload
  branch) is added to `api-go/contracts` and the files package provides it
  with `contracts.Provide[contracts.Files]` in its `Register`. No ported
  package calls it yet.
- **Why** — the task adds the contract ahead of its consumers so the
  unported packages (topic-types, courses, categories, stationary-events,
  webinar, cart, consultations) can store uploads through it once they are
  ported; until then `contracts.Use` answers the missing-provider error and
  nothing reads it.

## 18. The helpers answer the empty string for the PHP null (task 101703)

- **PHP** — `FileHelper::getFilePath` returns `?string`: `null` for a string
  the disk does not hold, and for a value that is neither an `UploadedFile`
  nor a string. `FileHelper::getMimesRule` returns `?string`: `null` when
  the mimes config is falsy.
- **Go** — `files.GetFilePath` and `files.GetMimesRule` return `string`; the
  empty string stands for the PHP null.
- **Why** — Go has no nullable string return. An empty string is never a
  valid storage path or mimes rule, so it unambiguously stands for "no
  value"; callers check `path != ""` / `rule != ""`.

## 19. The files config reads the process environment directly (task 101703)

- **PHP** — `api/packages/files/src/config/files.php` reads
  `env('FILES_MIMES', ...)` and `env('FILES_MAX_SIZE_MB', 512)`.
- **Go** — `api-go/files/config.go` reads the process environment with
  `os.LookupEnv` on every call (the tags package's runtime-config pattern),
  not the settings package's `*config.Env` threaded through a constructor.
- **Why** — `GetMimesRule` takes a `context.Context`, and a bare context
  carries no `*config.Env`; the application exports its `.env` into the
  process environment at startup (`serve.go`), so `os.LookupEnv` sees the
  same values PHP's `env()` helper does. A variable set to an empty value
  falls back to the default, the framework's `config.Env` semantics (an
  empty value counts as unset); PHP's `env()` would answer the empty
  string, which its `getMimesRule` turns into `null` and its `(int)` cast
  turns into `0`. Neither deployment sets the variables to an empty value.

## 20. The slugified filename follows the framework str.Slug (task 101703)

- **PHP** — `FileHelper::getFilePath` stores the upload as
  `Str::slug(pathinfo($name, PATHINFO_FILENAME)) . '.' .
  $file->getClientOriginalExtension()`.
- **Go** — `files.StorePublicly` reuses the FileService's
  `cleanFilenameString` (`api-go/files/service.go`), the framework
  `str.Slug` of the filename without its extension joined with the original
  extension.
- **Why** — reusing `cleanFilenameString` keeps the helper's stored names
  identical to the FileService's uploads. The framework `str.Slug` preserves
  accented Unicode letters ("Café" stays "café"), while PHP's `Str::slug`
  transliterates them to ASCII, so an accented filename can store a different
  name than the PHP application would. The common ASCII case matches.

## 21. The file-branch failures are joined, not comma-concatenated (task 101703)

- **PHP** — `FileOrStringRule::isValidFile` concatenates the nested
  validation messages with `","` into one message.
- **Go** — `files.FileOrStringRule.validateFile` answers the nested failures
  joined (`errors.Join`), so the validation engine reports each as a separate
  message for the field.
- **Why** — the Go engine reports a field's failures as a list of messages;
  joining the failures preserves every message. With a single nested rule —
  the common case — the reported message is identical to the PHP one.

## 22. The manual pagination envelope is built by hand (task 101704)

- **PHP** — `FileApiController::list` and `findByName`
  (`api/packages/files/src/Http/Controllers/FileApiController.php`) build
  the pagination envelope by hand: `{"success": true, "message": "file list
  fetched successfully", "data": {"current_page": …, "per_page": …,
  "last_page": ceil(total/perPage), "total": …, "data": […]}}` — the keys
  and the nested `data` array, not the framework paginator's envelope.
- **Go** — `api-go/files/handlers.go` builds the same envelope by hand
  (`fileListPage` + `newFileListPage`), not the framework paginator or
  `compat.Paginated`.
- **Why** — a client could tell the two envelopes apart (the framework
  paginator answers `meta`/`links`, PHP answers `current_page`/`per_page`/
  `last_page`/`total`); the hand-built envelope is the parity one.

## 23. The Swagger operationIds are not ported (task 101704)

- **PHP** — `FileApiSwagger`
  (`api/packages/files/src/Http/Controllers/Swagger/FileApiSwagger.php`)
  annotates the two read endpoints with operationIds `admin.file.list.get`
  and `admin.file.find.get`.
- **Go** — the port has no OpenAPI layer yet; the operationIds are recorded
  here for a future OpenAPI task, as deviation 5 already commits to.

## 24. The out-of-bounds directory status matches the service's 405 (task 101704)

- **PHP** — `DirectoryOutsideOfRootException` renders 405 with its message;
  the controller lets it propagate.
- **Go** — the handlers let `DirectoryOutsideOfRootError` propagate; the
  framework renders its `StatusCode()` (405) with the PHP message. The
  status matches the service's 405 — recorded for completeness, no
  deviation.

## 25. An invalid page or perPage answers 422, not the redirect-back 302 (task 101704)

- **PHP** — the FormRequest validation failure on the web-shaped request
  redirects back (302) for a non-JSON client; the PHP tests assert the 302.
- **Go** — the API group always answers JSON, so an invalid `page` or
  `perPage` answers 422 with the validation failures
  (`web.Invalid`), the shape the PHP JSON client receives.
- **Why** — the Go port has one JSON API surface; the redirect-back branch
  has no counterpart.

## 26. perPage=0 answers last_page=0, not the PHP divide-by-zero 500 (task 101704)

- **PHP** — `perPage` passes `min:0`, and `last_page = ceil($total /
  $perPage)` divides by zero: PHP 8 answers a `DivisionByZeroError`, a 500.
- **Go** — the hand-built envelope computes `last_page` as an integer
  division of the float ceiling; `perPage=0` answers `last_page=0` with the
  200 envelope.
- **Why** — the Go port answers the envelope instead of crashing; the PHP
  500 is an accident of the divide, not a designed response.

## 27. The service's findByName carries the Entries suffix (task 101704)

- **Go** — the task 101704 handler for GET api/admin/file/find carries the
  `FindByName` name (the PHP controller method), so the service function
  carries the `Entries` suffix (`files.FindByNameEntries`): Go forbids two
  package-level functions with the same name.
- **Why** — naming only; the service behaviour is unchanged.

## 28. The directory is normalised before it reaches the Go disk (task 101704)

- **PHP** — `FileService` hands the raw `directory` to Flysystem, which
  normalises a leading slash and a `..` segment away.
- **Go** — the Go disk's `clean` rejects a leading slash and a `..` segment
  ("storage paths are relative"), so `listEntries` normalises the directory
  first (`normalizeDirectory`, the PHP `isOfBounds` collapsing with the
  slashes trimmed); `IsOfBounds` has already checked the bounds, so the
  collapsed path stays in bounds.
- **Why** — the two disks normalise differently; the port normalises where
  the PHP disk normalises, keeping the listing parity.

## 29. The two read endpoints carry no jobs, listeners or dispatches (task 101704)

The `list` and `findByName` endpoints dispatch no PHP job, queued listener
or `afterResponse` hook, so the durable/in-process classification of notes
§7 has nothing to record for them (as with the service, deviation 14).

## 30. A duplicate upload answers 409, the PHP 200 (task 101705)

- **PHP** — `FileApiController@upload` builds the 409 `sendError` response
  for the existing files but never returns it (the `return` is missing), so
  the request falls through to `putAll` and `sendResponse` and answers 200;
  `FilesApiUploadTest::testSingleDuplicateFileUpload` asserts the 200.
- **Go** — the handler answers the 409 the task specifies
  (`compat.Error(409, "Following files already exist: …", nil)`), and the
  Go test asserts the 409.
- **Why** — the task prompt specifies the 409 envelope explicitly; the PHP
  200 is an accident of the missing return, and re-storing the files a
  second time is not a behaviour worth reproducing.

## 31. The write endpoints' validation failures answer 422, not the redirect-back 302 (task 101705)

- **PHP** — the FormRequest validation failures (excluded extensions,
  missing `target` or `file`, over-size files) redirect back (302) for the
  non-JSON test client; `FilesApiUploadTest` asserts the 302 for the
  excluded extensions and the missing fields.
- **Go** — the API group has no session, so every validation failure
  answers the 422 `{"message":…, "errors":{…}}` envelope (deviation 25
  covers the same shift for the read endpoints).
- **Why** — the Go port has one JSON API surface; the redirect-back branch
  has no counterpart.

## 32. The directory-traversal target answers 500 in both ports (task 101705)

- **PHP** — `target=../../` answers 500
  (`FilesApiUploadTest::testSingleFileDirectoryTraversalUpload`); the
  inventory records the exact cause as undocumented.
- **Go** — the same target answers 500 as well: the Go disk's path
  cleaning rejects the `..` segment and the error propagates as a 500.
- **Why** — the statuses match; the entry records the shared 500 and the
  Go cause for completeness, as deviation 24 does for the 405.

## 33. An invalid content type answers 400, the PHP 302 (task 101705)

- **PHP** — `FilesApiUploadTest::testSingleFileUploadInvalidContentType`
  sends a multipart body with an `application/json` Content-Type and
  asserts the 302 redirect-back (Laravel parses the empty input, the
  validation fails).
- **Go** — the framework parses the body as JSON because the Content-Type
  says so; the multipart body is not valid JSON, so the framework answers
  the 400 it answers for an unparseable JSON body, before validation runs.
- **Why** — the file never binds in either port; the failure surfaces one
  layer earlier in Go (body parsing) than in PHP (validation).

## 34. A wmv upload answers 422, the PHP 200 (task 101705)

- **PHP** — `wmv` is in `files.mimes`, and
  `FilesApiUploadTest::testAllowedFileExtensions` asserts the 200 for it.
- **Go** — the `mimes` rule is content-based (it reads the extension the
  mimetype detector reports, not the file name), and the detector reports
  `.asf` for ASF content — the `x-ms-wmv` alias is MIME-only, not an
  extension — so a wmv upload fails the rule and answers the 422. The Go
  test records the wmv entry as this exception.
- **Why** — the Go mimetype library cannot separate wmv from asf by
  content; accepting wmv would mean trusting the file name, which the
  content-based rule deliberately does not do.

## 35. The S3 delete tests run against an in-memory httptest fake (task 101705)

- **PHP** — `FilesApiDeleteS3Test` runs against the real S3 disk driver
  configured with the test AWS credentials.
- **Go** — the tests point the tenant's S3 disk at an in-memory httptest
  server (`filesS3Store` in `handlers_test.go`) through `AWS_ENDPOINT`,
  with `AWS_USE_PATH_STYLE_ENDPOINT`; the fake serves the object PUT,
  HEAD, DELETE and the ListObjectsV2 XML the delete path uses.
- **Why** — no S3-compatible service is reachable from the test run; the
  fake covers exactly the operations the delete path performs, so the
  handler and service logic under test is the real one.

## 36. The write endpoints' Swagger operationIds are not ported (task 101705)

- **PHP** — `FileApiSwagger` annotates the three write endpoints with the
  operationIds `admin.file.upload.post`, `admin.file.move.post` and
  `admin.file.delete.delete`.
- **Go** — the port has no OpenAPI layer yet; the operationIds are
  recorded here for a future OpenAPI task, as deviation 23 commits for the
  read endpoints.

## 37. The service's move and delete carry the File suffix (task 101705)

- **PHP** — the service methods are `move` and `delete`.
- **Go** — the service functions carry the `File` suffix (`MoveFile`,
  `DeleteFile`), as deviation 27 records for `FindByNameEntries`: Go
  forbids two package-level functions with the same name and the package
  already carries other `Move`/`Delete` names.
- **Why** — naming only; the service behaviour is unchanged.

## 38. The three write endpoints carry no jobs, listeners or dispatches (task 101705)

The `upload`, `move` and `delete` endpoints dispatch no PHP job, queued
listener or `afterResponse` hook, so the durable/in-process classification
of notes §7 has nothing to record for them (as with the read endpoints,
deviation 29). The files package's `EventServiceProvider` listens to
events of other packages (account confirmed, tutor and author assignment)
to create directories; those listeners belong to the packages that fire
the events, not to the file endpoints.

## 39. The seven listeners are in-process (task 101706)

The PHP `EventServiceProvider`
(`api/packages/files/src/Providers/EventServiceProvider.php`) registers
seven closure listeners with plain `Event::listen`; each is a synchronous
closure, a fast database update, no `tries`/`backoff`. All seven are
**in-process** (notes §7): the Go port registers them with
`laravel.ListenAtDispatch`, no queue. `ListenAtDispatch` is the
counterpart of the PHP synchronous closure — the `access_to_directories`
write takes part in the dispatching transaction instead of waiting for the
commit (task 101799). A plain `laravel.Listen` would defer the write to
after the commit; the SCIM user create dispatches `AccountConfirmed`
inside its transaction and then answers the resource, so a deferred write
would leave the answered `meta.lastModified`/`version` one update behind
the row a later GET reads, and the If-Match precondition would answer the
412. One line per listener:

- `AccountConfirmed` closure listener — in-process — synchronous PHP
  closure, one `access_to_directories` update, no external effect.
- `CourseTutorAssigned` closure listener — in-process — synchronous PHP
  closure, one `access_to_directories` update, no external effect.
- `CourseTutorUnassigned` closure listener — in-process — synchronous PHP
  closure, one `access_to_directories` update, no external effect.
- `WebinarTrainerAssigned` closure listener — in-process — synchronous PHP
  closure, one `access_to_directories` update, no external effect.
- `WebinarTrainerUnassigned` closure listener — in-process — synchronous PHP
  closure, one `access_to_directories` update, no external effect.
- `StationaryEventAuthorAssigned` closure listener — in-process —
  synchronous PHP closure, one `access_to_directories` update, no external
  effect.
- `StationaryEventAuthorUnassigned` closure listener — in-process —
  synchronous PHP closure, one `access_to_directories` update, no external
  effect.

## 40. The six listeners whose events are not ported yet (task 101706)

Only the `AccountConfirmed` listener registers today (`api-go/files/
listeners.go`); its event lives in `api-go/auth`. The six listeners whose
events belong to packages that are not ported yet stay as commented stubs
in `listeners.go`, naming the event and the directory path; their tests
land with the packages that provide the events:

- `Ulams\Courses\Events\CourseTutorAssigned` (add `course/<courseId>`) and
  `Ulams\Courses\Events\CourseTutorUnassigned` (remove `course/<courseId>`)
  — not yet ported; the courses package provides the events.
- `Ulams\Webinar\Events\WebinarTrainerAssigned` (add `webinar/<webinarId>`)
  and `Ulams\Webinar\Events\WebinarTrainerUnassigned` (remove
  `webinar/<webinarId>`) — not yet ported; the webinar package provides
  the events.
- `Ulams\StationaryEvents\Events\StationaryEventAuthorAssigned` (add
  `stationary-events/<id>`) and
  `Ulams\StationaryEvents\Events\StationaryEventAuthorUnassigned` (remove
  `stationary-events/<id>`) — not yet ported; the stationary-events
  package provides the events.

## 41. The files → app/auth import exception (task 101706)

- **Go** — the files package's `AccountConfirmed` listener imports
  `app/auth` for the `AccountConfirmed` event type, an exception to the
  default import rule (port/CONTRACTS.md lists it).
- **Why** — the event type lives in the auth package and auth imports no
  files code, so no cycle; the identity package already imports
  `app/auth` the same way. The PHP listener imports
  `Ulams\Auth\Events\AccountConfirmed` directly, so the import mirrors
  the PHP dependency graph.