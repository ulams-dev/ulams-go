# Inventory: `api/packages/files` (namespace `Ulams\Files`)

## Summary

The `files` package provides an admin file-management API on top of Laravel's filesystem
abstraction (the default disk, `local` or `s3`): list a directory, search files by name
(recursively), upload multiple files, move and delete files or directories, with per-user
access filtering. Per-user access is stored in the `users.access_to_directories` JSON column
(added by this package's only migration) and maintained by seven synchronous event listeners
registered for events from the `auth`, `courses`, `webinar` and `stationary-events` packages
(account confirmed, course tutor assigned/unassigned, webinar trainer assigned/unassigned,
stationary event author assigned/unassigned). Five permissions (`file_list`,
`file_list_self`, `file_create`, `file_delete`, `file_update`) on guard `api` are checked in
FormRequest `authorize()` methods; a seeder grants all five to the `admin` and `tutor` roles.
The package has no Eloquent models of its own, no jobs, no artisan commands and no scheduled
tasks. Source: ~1,564 lines of PHP in `src/`, `database/` and `resources/` (26 files);
tests: 956 lines in 10 files with 41 test methods.

## Routes

All routes are registered in `src/routes.php` (14 lines) inside a group with prefix `api` and
middleware `auth:api` (Laravel Passport API guard), inner prefix `admin/file`. Loaded by
`UlamsFilesServiceProvider::boot()` via `loadRoutesFrom`. Permissions are checked in the
FormRequest `authorize()` methods, not in route middleware.

| Method | Path | Controller@method | Middleware | Permission or policy checked |
|--------|------|-------------------|------------|------------------------------|
| GET | `/api/admin/file/list` | `FileApiController@list` | `auth:api` | `file_list` OR `file_list_self` (`FileListingRequest::authorize`, src/Http/Requests/FileListingRequest.php:17) |
| GET | `/api/admin/file/find` | `FileApiController@findByName` | `auth:api` | `file_list` OR `file_list_self` (`FileFindByNameRequest::authorize`, src/Http/Requests/FileFindByNameRequest.php:17) |
| POST | `/api/admin/file/upload` | `FileApiController@upload` | `auth:api` | `file_create` (`FileUploadRequest::authorize`, src/Http/Requests/FileUploadRequest.php:17) |
| POST | `/api/admin/file/move` | `FileApiController@move` | `auth:api` | `file_update` (`FileMoveRequest::authorize`, src/Http/Requests/FileMoveRequest.php:17) |
| DELETE | `/api/admin/file/delete` | `FileApiController@delete` | `auth:api` | `file_delete` (`FileDeleteRequest::authorize`, src/Http/Requests/FileDeleteRequest.php:17) |

Swagger annotations in `src/Http/Controllers/Swagger/FileApiSwagger.php` (377 lines,
annotations only, no runtime behaviour): operationIds `admin.file.list.get`,
`admin.file.find.get`, `admin.file.upload.post`, `admin.file.move.post`,
`admin.file.delete.delete`, tag `Files`, security `{"passport": {}}`.

Response envelope comes from `Ulams\Core\Http\Controllers\UlamsBaseController`
(api/packages/core/src/Http/Controllers/UlamsBaseController.php:21-37):
`sendResponse($data, $message, $code)` → `{"success": bool, "message": string, "data": $data}`;
`sendError($error, $code)` → same with `data` omitted.

Controller behaviour (src/Http/Controllers/FileApiController.php, 98 lines):

- `upload` (l.33-46): reads `target` and `file` (array); calls `service->findAll($target, $files)`;
  if any already exist responds 409 with `"Following files already exist: <paths joined by ', '>"`;
  otherwise `service->putAll` and responds 200 with the result array and message
  `'files uploaded successfully'`.
- `list` (l.48-63): `service->listInfo(directory)`; manual pagination
  `{current_page, per_page, last_page: ceil(count/perPage), total, data}`; message
  `'file list fetched successfully'`.
- `move` (l.65-70): `service->move(source, destination)`; message `'file moved successfully'`.
- `delete` (l.72-77): `service->delete(url)`; message `'file deleted successfully'`.
- `findByName` (l.79-97): like `list` but `service->findByName(directory, name)`; message
  `'file list fetched successfully'`.

## Models

The package defines **no Eloquent models**.

- The only table touched is `users` (owned by core), column `access_to_directories` (json,
  nullable), added by this package's migration. `FileService` reads it via
  `$user->access_to_directories` and writes it through
  `Ulams\Auth\Repositories\Contracts\UserRepositoryContract::update(['access_to_directories' => json], $user->getKey())`
  (src/Http/Services/FileService.php:213-222). The `User` type is `Ulams\Core\Models\User`
  (used in `FileServiceContract` and `FileService`).
- No casts, soft deletes, scopes or observers in this package.

## Migrations

In order (only one):

1. `database/migrations/2022_04_05_120000_add_access_to_directories_to_users_table.php` (22 lines):
   alters `users` — adds `$table->json('access_to_directories')->nullable()`; `down()` drops the
   column.

Loaded by `UlamsFilesServiceProvider::boot()` via `loadMigrationsFrom(__DIR__ . '/../database/migrations')`.

## Services

### `Ulams\Files\Http\Services\FileService` (src/Http/Services/FileService.php, 267 lines)

Implements `Ulams\Files\Http\Services\Contracts\FileServiceContract`
(src/Http/Services/Contracts/FileServiceContract.php, 25 lines). Bound as a **singleton**
(`FileServiceContract::class => FileService::class`, src/UlamsFilesServiceProvider.php:15-17).
Constructor injects `Illuminate\Filesystem\FilesystemManager` and
`Ulams\Auth\Repositories\Contracts\UserRepositoryContract`; uses `$manager->disk()` — the
**default** disk (`filesystems.default`, env `FILESYSTEM_DRIVER`, default `local`;
api/config/filesystems.php:16). Note: the provider contains a commented-out block
(src/UlamsFilesServiceProvider.php:20-28) that would have registered a dedicated `files` disk —
it is inactive.

Public methods:

- `findAll(string $directory, array $list): array` — for each uploaded file, compute the
  slugified target path and return the subset that already exists on the disk (duplicate check).
- `putAll(string $directory, array $list): array` — store each file with
  `disk->putFileAs($directory, $file, cleanFilename, 'public')`; throws `PutAllException` on
  `false`; returns `[{name: <storage path>, created_at: RFC3339 now, mime: disk mimeType,
  url: disk url}]`. Note `name` is the full storage path, not the basename.
- `listInfo(string $directory): Collection` — bounds-check (`isOfBounds`, throws
  `DirectoryOutsideOfRootException` on `..` escape), list top-level contents
  (`listContents($dir, false)`), filter by user access, map to
  `{name, url, created_at, mime, isDir}`, sort directories first, reindex.
- `findByName(string $directory, string $name): Collection` — same but recursive
  (`listContents($dir, true)`) and filtered additionally by `Str::contains` of the basename
  against `$name`, `Str::slug($name)` and the slugified `$name` with extension.
- `delete(string $url): bool` — strips the disk URL prefix if present, bounds-checks, then
  `deleteDirectory` if `directoryExists`, else `delete` if `exists`, else throws
  `CannotDeleteFile`; `..` escape throws `DirectoryOutsideOfRootException`.
- `move(string $sourceUrl, string $destinationUrl): bool` — `disk->move(urlToPath(src),
  urlToPath(dst))`; throws `MoveException` on `false` or Flysystem
  `FileNotFoundException`.
- `addUserAccessToDirectory(User $user, string $directoryName): array` — append the directory
  to the user's `access_to_directories` JSON (deduplicated via `array_unique`) and save through
  the user repository; returns the new list.
- `removeUserAccessToDirectory(User $user, string $directoryName): array` — remove one entry,
  save, return the new list.

Private helpers: `cleanFilename`/`cleanFilenameString` (slug of filename + original extension),
`urlToPath`, `getUserAccessToDirectories` (json_decode of the column),
`saveUserAccessToDirectory` (repository update), `checkUserAccessToFile` (user with
`file_list` permission sees everything; otherwise directories matching any entry of
`access_to_directories` via `allDirectories` intersection, files via `Str::contains` on the
path), `isOfBounds` (collapses `/./` and `x/../`, throws `\LogicException` if `../` remains),
`metadataToArray` (name/url/created_at/mime/isDir; `mime` is `'directory'` for dirs).

### `Ulams\Files\Helpers\FileHelper` (src/Helpers/FileHelper.php, 32 lines)

Static helper used by **other packages** (see Cross-package dependencies):

- `getFilePath($fileOrString, string $destinationPath = '/'): ?string` — if an `UploadedFile`,
  `storePubliclyAs` with slugified name + original extension and return the path; if a string
  that exists on the default `Storage`, return it; else `null`.
- `getMimesRule(): ?string` — `'mimes:' . config('files.mimes')` or `null`.

### `Ulams\Files\Rules\FileOrStringRule` (src/Rules/FileOrStringRule.php, 67 lines)

Custom validation rule (`Illuminate\Contracts\Validation\Rule`) used by other packages:
constructor takes `array $fileRules` and optional `?string $pathPrefix`. `passes()` accepts an
`UploadedFile` validated against `$fileRules` (via a nested `Validator::make`), or a string
that exists on `Storage` and (if `$pathPrefix` set) starts with it; failure messages
`'File not exist'` / `'Path must start with :pathPrefix'` (translated via `__()`).

### Exceptions (all implement `Ulams\Files\Http\Exceptions\Contracts\Renderable`, src/Http/Exceptions/Contracts/Renderable.php, 12 lines)

- `CannotDeleteFile` (25 lines) — `Failed to delete the file "<name>"` → HTTP **400** `{"message": ...}`.
- `DirectoryOutsideOfRootException` (22 lines, extends `\LogicException`) — `Directory "<dir>" is outside of allowed root` → HTTP **405** `{"message": ...}`.
- `MoveException` (33 lines) — `Cannot move file <src> to <dst>` → HTTP **422** `{"message": ...}`.
- `PutAllException` (32 lines) — `Cannot put file <name> to <dir>` → HTTP **422** `{"message": ...}`.
- `Handler` (src/Http/Exceptions/Handler.php, 60 lines) — extends the framework exception
  handler; `render()` returns `$exception->render()` for any `Renderable`; `report()` forwards
  to `sentry` when bound; `register()` maps `AccessDeniedHttpException` to 403
  `{"error": message}`. **Bound app-wide**: `UlamsFilesServiceProvider::boot()` does
  `$this->app->bind(ExceptionHandler::class, Handler::class)` (src/UlamsFilesServiceProvider.php:36-38),
  i.e. this package replaces the application's exception handler when its provider is registered.

### Enums

- `Ulams\Files\Enums\FilePermissionsEnum` (src/Enums/FilePermissionsEnum.php, 14 lines, extends
  `Ulams\Core\Enums\BasicEnum`): `FILE_LIST='file_list'`, `FILE_LIST_SELF='file_list_self'`,
  `FILE_CREATE='file_create'`, `FILE_DELETE='file_delete'`, `FILE_UPDATE='file_update'`.
- `Ulams\Files\Enums\DirectoryNamesEnum` (src/Enums/DirectoryNamesEnum.php, 13 lines, extends
  `Ulams\Core\Enums\BasicEnum`): `AVATARS='avatars'`, `COURSE='course'`,
  `WEBINAR='webinar'`, `STATIONARY_EVENT='stationary-events'`.

### Provider wiring (src/UlamsFilesServiceProvider.php, 50 lines)

`register()`: singleton binding; registers `Ulams\Auth\UlamsAuthServiceProvider` and
`Ulams\Files\Providers\EventServiceProvider`. `boot()`: binds the exception `Handler`;
publishes `database/seeders` under tag `files-seeders`; loads routes; loads migrations;
`mergeConfigFrom(config/files.php, 'files')`; `loadTranslationsFrom(resources/lang, 'file')`.

## Events, listeners, jobs, commands, schedule

No jobs, no artisan commands, no scheduled tasks, no `afterResponse` dispatches, no
`ShouldQueue` listeners in this package.

`src/Providers/EventServiceProvider.php` (85 lines) registers seven **synchronous** closure
listeners in `boot()` (plain `Event::listen`, no queue). Each calls
`app(FileServiceContract::class)->addUserAccessToDirectory(...)` or
`removeUserAccessToDirectory(...)` with a directory path built from
`DirectoryNamesEnum` + `DIRECTORY_SEPARATOR` + the entity id:

| Event (package) | Listener action | Directory path | Durable or in-process |
|-----------------|-----------------|----------------|------------------------|
| `Ulams\Auth\Events\AccountConfirmed` (auth) | add | `avatars/<userId>` | In-process — synchronous closure in PHP, fast DB update, no tries/backoff |
| `Ulams\Courses\Events\CourseTutorAssigned` (courses) | add | `course/<courseId>` | In-process — same reason |
| `Ulams\Courses\Events\CourseTutorUnassigned` (courses) | remove | `course/<courseId>` | In-process — same reason |
| `Ulams\Webinar\Events\WebinarTrainerAssigned` (webinar) | add | `webinar/<webinarId>` | In-process — same reason |
| `Ulams\Webinar\Events\WebinarTrainerUnassigned` (webinar) | remove | `webinar/<webinarId>` | In-process — same reason |
| `Ulams\StationaryEvents\Events\StationaryEventAuthorAssigned` (stationary-events) | add | `stationary-events/<id>` | In-process — same reason |
| `Ulams\StationaryEvents\Events\StationaryEventAuthorUnassigned` (stationary-events) | remove | `stationary-events/<id>` | In-process — same reason |

The event classes are plain (none implement `ShouldQueue`; bases are
`Illuminate\Auth\Events\Verified`, `Ulams\Courses\Events\Course`,
`Ulams\Webinar\Events\Webinar`, `Ulams\StationaryEvents\Events\StationaryEvent`). They are
dispatched synchronously with `event(new X(...))` from: auth `UserService`/`SocialAccountService`/
`AuthApiController`/`RegisterApiController`, identity `AccountResolver`, courses
`CourseRepository`, webinar `WebinarWithTrainersStrategy`, stationary-events
`StationaryEventService`.

## Cross-package dependencies

| Other package | Classes used | For what | Kind of use |
|---------------|--------------|----------|-------------|
| `auth` (`Ulams\Auth`) | `UlamsAuthServiceProvider` | registered by `UlamsFilesServiceProvider::register()` | hard call |
| `auth` | `Repositories\Contracts\UserRepositoryContract` | `FileService` constructor; saves `access_to_directories` | hard call |
| `auth` | `Events\AccountConfirmed` | listened to (avatar directory grant) | event |
| `core` (`Ulams\Core`) | `Http\Controllers\UlamsBaseController` | base class of `FileApiController` (`sendResponse`/`sendError`) | inheritance |
| `core` | `Models\User` | type hint in contract/service; reads `access_to_directories` | model |
| `core` | `Enums\BasicEnum` | base class of both enums | inheritance |
| `core` | `Tests\TestCase`, `Tests\Mocks\FakeS3`, `Tests\CreatesUsers` | test base class, in-memory S3 fake, user factory helper | test only |
| `courses` (`Ulams\Courses`) | `Events\CourseTutorAssigned`, `Events\CourseTutorUnassigned` | listened to (course directory grant/revoke) | event |
| `webinar` (`Ulams\Webinar`) | `Events\WebinarTrainerAssigned`, `Events\WebinarTrainerUnassigned` | listened to (webinar directory grant/revoke) | event |
| `stationary-events` (`Ulams\StationaryEvents`) | `Events\StationaryEventAuthorAssigned`, `Events\StationaryEventAuthorUnassigned` | listened to (stationary event directory grant/revoke) | event |

Packages that use **this** package (grep of `Ulams\Files` in `api/packages`, excluding the
package itself):

| Package | Uses | Kind |
|---------|------|------|
| `topic-types` | `Helpers\FileHelper` (src/Models/TopicContent/AbstractTopicFileContent.php) | hard call |
| `courses` | `Helpers\FileHelper` (CourseRepository, TopicRepository, TopicResourceRepository), `Rules\FileOrStringRule` (TopicRepository, Rules/TopicResourceRule, Http/Requests/UpdateCourseAPIRequest); tests register `UlamsFilesServiceProvider` | hard call |
| `categories` | `Helpers\FileHelper` (CategoryService), `Rules\FileOrStringRule` (CategoryUpdateRequest) | hard call |
| `stationary-events` | `Helpers\FileHelper` (StationaryEventService), `Rules\FileOrStringRule` (UpdateStationaryEventRequest) | hard call |
| `webinar` | `Helpers\FileHelper` (WebinarService), `Rules\FileOrStringRule` (UpdateWebinarRequest) | hard call |
| `auth` | `Helpers\FileHelper` (UserService), `Rules\FileOrStringRule` (Http/Requests/Admin/UserAvatarUploadRequest) | hard call |
| `cart` | `Helpers\FileHelper` (ProductService), `Rules\FileOrStringRule` (Rules/PosterRule) | hard call |
| `consultations` | `Helpers\FileHelper` (ConsultationService), `Rules\FileOrStringRule` (UpdateConsultationRequest) | hard call |

The events this package listens to are dispatched by `auth`, `courses`, `webinar`,
`stationary-events` and `identity` (see Events section).

## Third-party libraries

- `spatie/laravel-permission` (^6.3, api/composer.json:79): `Permission`, `Role` models and
  `PermissionRegistrar` in `database/seeders/PermissionTableSeeder.php`; `$user->can(..., 'api')`
  guard used by all requests and by `FileService::checkUserAccessToFile`.
- `laravel/passport` (^13.9, api/composer.json:57): the `auth:api` route guard;
  `PassportServiceProvider` in tests.
- `league/flysystem` (via Illuminate Filesystem): `FilesystemManager`/`FilesystemAdapter` for
  all disk operations; `League\Flysystem\FileExistsException`/`FileNotFoundException` caught in
  `FileService::move`.
- `league/flysystem-aws-s3-v3` (^3.0, api/composer.json:60) + AWS SDK: the `s3` disk driver;
  exercised by tests through `Ulams\Core\Tests\Mocks\FakeS3` (in-memory AWS SDK client, no
  network).
- `sentry/sentry-laravel` (^4.29, api/composer.json:75): `Handler::report()` forwards
  exceptions to `app('sentry')` when bound.

## Config, settings, permissions, translations

Config (merged under key `files` by the provider; src/config/files.php, 7 lines):

- `files.mimes` — env `FILES_MIMES`, default
  `avi,mov,mp3,mp4,wmv,pdf,doc,docx,ppt,png,jpg,jpeg,gif,webp,svg,xlsx,zip`. Used by
  `FileHelper::getMimesRule()` → upload validation `mimes:` rule.
- `files.max_size_kb` — env `FILES_MAX_SIZE_MB` (default 512) × 1024. Used by
  `FileUploadRequest` rule `max:` on each uploaded file.

Indirect: `filesystems.default` (env `FILESYSTEM_DRIVER`, default `local`) — the disk
`FileService` and `FileHelper` operate on.

Permissions (guard `api`, created by `database/seeders/PermissionTableSeeder.php`, 33 lines):
`file_list`, `file_list_self`, `file_create`, `file_delete`, `file_update`. The seeder
`findOrCreate`s roles `admin` and `tutor` on guard `api`, creates the five permissions, and
gives all five to both roles. `DatabaseSeeder` (18 lines) just calls `PermissionTableSeeder`.
Seeders are publishable under tag `files-seeders`.

Translations: `resources/lang/en/permissions.php` and `resources/lang/pl/permissions.php`
(10 lines each) — permission key → human label (en: "File list", "File self list", "Create
file", "Delete file", "Update file"; pl equivalents). Loaded under translation namespace
`file` (`loadTranslationsFrom(..., 'file')`); no code in this package reads them by that
namespace.

## Tests

Base: `tests/TestCase.php` (109 lines) extends `Ulams\Core\Tests\TestCase`, uses
`DatabaseTransactions`, seeds `PermissionTableSeeder`, `Storage::fake()` on the default disk,
creates a `User::factory()` user with all five file permissions and `Auth::setUser`. Helpers:
`storedAt()` (reads `filemtime` of the stored file), `getWithQuery`/`deleteWithQuery`
(`actingAs(..., 'api')`). Providers registered: files, core, Passport, Spatie Permission,
Ulams Auth. **All tests need a database; none need external services** — S3 is faked in memory
by `Ulams\Core\Tests\Mocks\FakeS3` (no network).

| Test file | Test methods | Covers |
|-----------|--------------|--------|
| `tests/Api/FilesApiListTest.php` (205) | 7 | `GET /api/admin/file/list`: main directory listing, listing a given directory, recursive listing, invalid directory (out of bounds), invalid `perPage`/`page`, `file_list_self` user filtered by `access_to_directories` |
| `tests/Api/FilesApiFindByNameTest.php` (168) | 6 | `GET /api/admin/file/find`: exact and contains matching, invalid directory/perPage/page, access-to-directories filtering |
| `tests/Api/FilesApiUploadTest.php` (181) | 9 | `POST /api/admin/file/upload`: single upload, size limit rejection, invalid content type, missing `target`/`file`, duplicate upload (409), directory-traversal target (asserts 500), data-provider over every allowed extension from `config('files.mimes')` (asserts 200) and over excluded extensions `html,php,css,java,h5p,m3u8,heic` (asserts 302) |
| `tests/Api/FilesApiMoveTest.php` (71) | 6 | `POST /api/admin/file/move`: move within root, from root, to root, missing file, missing source, missing destination |
| `tests/Api/FilesApiDeleteTest.php` (47) | 5 | `DELETE /api/admin/file/delete`: delete file from main directory, from subdirectory, directory with files, non-existent file, out of bounds |
| `tests/Api/FilesApiDeleteS3Test.php` (49) | 3 | delete through the S3 disk driver with `FakeS3` (ADR 0041): delete file, delete directory prefix with nested files, non-existent → 400 |
| `tests/Services/FileServiceTest.php` (57) | 2 | `FileService::addUserAccessToDirectory` (append + dedupe) and `removeUserAccessToDirectory`, via the `users.access_to_directories` column |
| `tests/Helpers/FileHelperTest.php` (33) | 1 | `FileHelper::getFilePath` |
| `tests/Rules/FileOrStringRuleTest.php` (36) | 2 | `FileOrStringRule` file branch and path-prefix branch |

Total: 41 test methods in 9 files (+ TestCase).

## Proposed task split

The package base number is not yet assigned (no `port/tasks/<base>00-plan-files.md` exists);
`<BASE>` below is the 4-digit base the orchestrator assigns. Go package directory:
`api-go/files/`. Gates: `port/gates/go.sh files` for code tasks; review task ends with
`REVIEW-COMPLETE`.

1. **`<BASE>01` — migrations+models.** Files to read:
   `database/migrations/2022_04_05_120000_add_access_to_directories_to_users_table.php` (22),
   `database/seeders/DatabaseSeeder.php` (18),
   `database/seeders/PermissionTableSeeder.php` (33). Total 73 PHP lines.
   Build: migration adding `access_to_directories` json nullable to `users`; seeder creating
   the five `file_*` permissions and granting them to `admin`/`tutor` on guard `api`.
   Depends on: core (users table), permissions module.
2. **`<BASE>02` — services.** Files to read:
   `src/Http/Services/Contracts/FileServiceContract.php` (25),
   `src/Http/Services/FileService.php` (267),
   `src/Http/Exceptions/CannotDeleteFile.php` (25), `DirectoryOutsideOfRootException.php` (22),
   `MoveException.php` (33), `PutAllException.php` (32), `Contracts/Renderable.php` (12),
   `Handler.php` (60), `src/UlamsFilesServiceProvider.php` (50). Total 526 PHP lines.
   Build: `FileService` against the default storage disk (list/find/upload/move/delete,
   bounds check, per-user access filtering, `access_to_directories` read/write through the
   user repository); the four error types with their status codes (400/405/422/422) and the
   `AccessDeniedHttpException` → 403 `{"error": ...}` mapping; singleton registration.
   Depends on: `<BASE>01`, auth user repository, core.
3. **`<BASE>03` — helpers, rules, enums, config.** Files to read:
   `src/Helpers/FileHelper.php` (32), `src/Rules/FileOrStringRule.php` (67),
   `src/Enums/FilePermissionsEnum.php` (14), `src/Enums/DirectoryNamesEnum.php` (13),
   `src/config/files.php` (7). Total 133 PHP lines.
   Build: `GetFilePath`/`GetMimesRule` helpers, the file-or-string validation rule, permission
   and directory-name constants, `files.mimes`/`files.max_size_kb` config. Needed by other
   packages (topic-types, courses, categories, stationary-events, webinar, auth, cart,
   consultations). Depends on: nothing inside this package.
4. **`<BASE>04` — handlers+routes (read).** Files to read:
   `src/routes.php` (14), `src/Http/Controllers/FileApiController.php` (98),
   `src/Http/Requests/FileListingRequest.php` (54), `FileFindByNameRequest.php` (59),
   `src/Http/Controllers/Swagger/FileApiSwagger.php` (377, shapes only). Total 602 PHP lines.
   Routes: `GET /api/admin/file/list`, `GET /api/admin/file/find` (2 routes, one controller).
   Query params `directory`, `name`, `page` (default 1), `perPage` (default 50); paginated
   envelope `{current_page, per_page, last_page, total, data}` with entries
   `{name, url, created_at, mime, isDir}`. Depends on: `<BASE>02`, `<BASE>03`, auth guard.
5. **`<BASE>05` — handlers+routes (write).** Files to read:
   `src/Http/Controllers/FileApiController.php` (98),
   `src/Http/Requests/FileUploadRequest.php` (35), `FileMoveRequest.php` (48),
   `FileDeleteRequest.php` (42), `src/Http/Controllers/Swagger/FileApiSwagger.php` (377,
   shapes only). Total 600 PHP lines.
   Routes: `POST /api/admin/file/upload` (multipart, `target` + `file[]`, mimes + max-size
   validation, 409 on duplicates), `POST /api/admin/file/move` (`source_url`,
   `destination_url`), `DELETE /api/admin/file/delete` (`url`). Depends on: `<BASE>02`,
   `<BASE>03`, auth guard.
6. **`<BASE>06` — jobs+listeners+commands.** Files to read:
   `src/Providers/EventServiceProvider.php` (85). Total 85 PHP lines.
   Build: seven in-process listeners (account confirmed, course tutor assigned/unassigned,
   webinar trainer assigned/unassigned, stationary event author assigned/unassigned) that
   add/remove `access_to_directories` entries. No jobs, commands or schedule exist.
   Depends on: `<BASE>02`; the seven events must exist in the Go ports of auth, courses,
   webinar, stationary-events (check their port status before wiring).
7. **`<BASE>07` — tests (API read + S3).** Files to read:
   `tests/TestCase.php` (109), `tests/Api/FilesApiListTest.php` (205),
   `tests/Api/FilesApiFindByNameTest.php` (168), `tests/Api/FilesApiDeleteTest.php` (47),
   `tests/Api/FilesApiDeleteS3Test.php` (49). Total 578 PHP lines, 21 test methods.
   Build the Go test harness (fake storage, in-memory S3 fake equivalent, seeded user with
   permissions) and port these tests. Depends on: `<BASE>01`, `<BASE>02`, `<BASE>04`,
   `<BASE>05`.
8. **`<BASE>08` — tests (API write).** Files to read:
   `tests/Api/FilesApiUploadTest.php` (181), `tests/Api/FilesApiMoveTest.php` (71).
   Total 252 PHP lines, 15 test methods. Depends on: `<BASE>07` (harness), `<BASE>05`.
9. **`<BASE>09` — tests (unit).** Files to read:
   `tests/Services/FileServiceTest.php` (57), `tests/Helpers/FileHelperTest.php` (33),
   `tests/Rules/FileOrStringRuleTest.php` (36). Total 126 PHP lines, 5 test methods.
   Depends on: `<BASE>02`, `<BASE>03`.
10. **`<BASE>99` — review.** Compare the Go package with this inventory route by route;
    write `port/packages/files/review.md` ending with `REVIEW-COMPLETE`; ensure
    `deviations.md` exists (record the in-process listener decisions from the Events table).
    Depends on: all above.

## Unknowns

- The package's task base number is not assigned yet (no plan file exists for `files`);
  `<BASE>` above is a placeholder.
- Whether the seven listened-to events (auth `AccountConfirmed`, courses
  `CourseTutorAssigned/Unassigned`, webinar `WebinarTrainerAssigned/Unassigned`,
  stationary-events `StationaryEventAuthorAssigned/Unassigned`) are already ported to Go —
  not checked here; task `<BASE>06` must verify before wiring listeners.
- The production value of `FILESYSTEM_DRIVER` (default disk) is not in the repository; the
  code default is `local`. The provider's commented-out `files` disk registration is inactive.
- `FilesApiUploadTest` asserts HTTP 302 for excluded extensions and 500 for a
  directory-traversal `target`; the exact reason (validation redirect vs exception) is not
  documented in the test — the Go port should reproduce the asserted statuses.
- `FileService::putAll` returns `name` = full storage path (not basename); whether clients
  rely on that is not determinable from this package.

INVENTORY-COMPLETE