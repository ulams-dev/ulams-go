# Inventory: api/packages/uploads

Namespace `Ulams\Uploads`, autoloaded from `api/composer.json` (`"Ulams\\Uploads\\": "packages/uploads/src"`, line 291; tests at line 420). Provider `Ulams\Uploads\UlamsUploadsServiceProvider` registered in `api/config/app.php:229`. No per-package composer.json. 995 source lines, 638 test lines.

## Summary

The package is the shared upload-hardening layer for every path that accepts third-party files (SCORM, cmi5, LiaScript, interactive packages, course imports, course-builder sources). `UploadGuard` checks a file against a per-kind policy (`ulams_uploads.policies`): size limit, allowed extensions, MIME type sniffed from content with finfo (never the client header), a virus scan (`VirusScannerContract`: `NullScanner` by default, `ClamdScanner` streaming clamd `INSTREAM` over TCP when `UPLOADS_SCANNER=clamd`), and for zips the `ZipInspector` (zip-slip, absolute paths, backslashes, drive letters, control chars, symlinks, duplicates, entry count, per-entry and total uncompressed size, compression ratio). `SafeExtractor` extracts entry by entry to any disk or local directory, counting real bytes so a lying central directory cannot pass, and removes what it wrote on failure. `SafeUpload` wraps the guard as a Laravel validation rule used by other packages' FormRequests. It also replaces the `s3` filesystem driver with `ActiveContentSafeS3Adapter` (Content-Type from extension; `Content-Disposition: attachment` for SVG/HTML/XML/unknown outside package prefixes) and serves package files to the per-tenant content origin via `GET /api/content/{path}` (`ContentFileController`), gated by an `X-Ulams-Content-Origin: 1` proxy header. 995 source lines, 638 test lines.

## Routes

| Method | Path | Controller@method | Middleware | Permission or policy checked |
|---|---|---|---|---|
| GET | `api/content/{path}` (where path `.*`, name `ulams.content-file`) | `Ulams\Uploads\Http\ContentFileController@show` (`src/routes.php:7`) | none | none (no auth, no policy). In-controller checks (`src/Http/ContentFileController.php:46-100`): `X-Ulams-Content-Origin` header must equal `1` and a content origin must be configured (`ulams_uploads.content_origin` or fallback `scorm.content_origin`, else 404); path normalised by `ZipInspector::normalise` (rejects control chars/backslash/`..`/absolute → 404); first segment must be a key of `ulams_uploads.content_disks`; optional `ContentHeaderProvider` for the prefix may return null → 404; file must exist on the disk. |

## Models

None. The package has no Eloquent models and no `database/` directory.

## Migrations

None. No tables are created or altered.

## Services

Public classes other code calls (all under `src/`):

- `Ulams\Uploads\UploadGuard` (`src/UploadGuard.php`, singleton):
  - `check(UploadedFile|string $file, string $kind, ?string $originalName = null): void` — validates size, extension, finfo-sniffed MIME, virus scan, and (for `.zip` with a `zip` profile) zip inspection against `ulams_uploads.policies.<kind>`; throws `UploadRejected` (reasons `too_large`, `wrong_type`, `infected`, `scan_failed`, plus inspector reasons).
  - `limitsFor(string $kind): ZipLimits` — builds zip limits for a kind's `zip` profile (used by scorm, cmi5, courses-import-export services).
  - No contract implemented. Constructor takes `VirusScannerContract` and `ZipInspector`.
- `Ulams\Uploads\Rules\SafeUpload` (`src/Rules/SafeUpload.php`): implements `Illuminate\Contracts\Validation\ValidationRule`; `validate()` resolves `UploadGuard` from the container and fails validation with the rejection message. Constructed with a kind string (`'scorm'`, `'cmi5'`, `'interactive'`, `'course-import'`).
- `Ulams\Uploads\Scanning\VirusScannerContract` (`src/Scanning/VirusScannerContract.php`): interface, `scan(string $path): void`, throws `UploadRejected` (`infected` / `scan_failed`).
  - `NullScanner` (`src/Scanning/NullScanner.php`): accepts everything; default binding.
  - `ClamdScanner` (`src/Scanning/ClamdScanner.php`): streams the file to clamd with `zINSTREAM\0`, chunks as 4-byte big-endian length + data, zero-length terminator; expects `stream: OK` or `stream: <sig> FOUND`; fail-closed (default) or fail-open per config; injectable connect closure for tests.
- `Ulams\Uploads\Zip\ZipInspector` (`src/Zip/ZipInspector.php`, singleton):
  - `inspect(string $zipPath, ZipLimits $limits): ZipEntry[]` — opens the zip read-only and inspects.
  - `inspectOpen(ZipArchive $zip, ZipLimits $limits): ZipEntry[]` — inspects an already-open archive (used by `SafeExtractor`).
  - `static normalise(string $name): string` — normalises a path or throws `UploadRejected` (`invalid_name`, `zip_slip`, `absolute_path`); also used by `ContentFileController`.
- `Ulams\Uploads\Zip\SafeExtractor` (`src/Zip/SafeExtractor.php`, singleton):
  - `extractToDisk(string $zipPath, Filesystem $disk, string $prefix, ?ZipLimits $limits = null): string[]` — writes entries under `prefix/`, counting real bytes per entry and total; cleans up written files on any failure; returns written paths.
  - `extractToDirectory(string $zipPath, string $directory, ?ZipLimits $limits = null): string[]` — same into a local directory (builds a local disk).
- `Ulams\Uploads\Zip\ZipLimits` (`src/Zip/ZipLimits.php`): value object (`maxEntries`, `maxUncompressed`, `maxEntrySize`, `maxRatio`, `stripLeadingSlash`); `static fromConfig(string $profile = 'package'): self` reads `ulams_uploads.zip.<profile>`.
- `Ulams\Uploads\Zip\ZipEntry` (`src/Zip/ZipEntry.php`): final value object (`index`, `name`, `path`, `isDirectory`, `size`, `compressedSize`).
- `Ulams\Uploads\Http\ContentHeaderProvider` (`src/Http/ContentHeaderProvider.php`): interface `headersFor(string $path): ?array` — headers to add, or null when the file must not be served. Implemented by `Ulams\Interactive\Services\InteractiveCsp` and `Ulams\CodeExercises\Services\RunnerHeaders`; registered per prefix in `ulams_uploads.content_headers`.
- `Ulams\Uploads\Storage\ActiveContentSafeS3Adapter` (`src/Storage/ActiveContentSafeS3Adapter.php`): extends `League\Flysystem\AwsS3V3\AwsS3V3Adapter`; `configureHardening(array $attachmentExtensions, array $packagePrefixes): static`; `harden(string $path, Config $config): Config` (public, tested directly); overrides `write`/`writeStream`. Sets `ContentType` from extension and `ContentDisposition: attachment` for active/unknown types outside package prefixes.
- `Ulams\Uploads\Exceptions\UploadRejected` (`src/Exceptions/UploadRejected.php`): extends `RuntimeException`, public readonly `string $reason` (stable machine code) plus author-safe message. Reasons: `invalid_archive`, `zip_slip`, `absolute_path`, `invalid_name`, `symlink`, `duplicate_entry`, `too_many_entries`, `zip_bomb`, `too_large`, `wrong_type`, `infected`, `scan_failed`, `storage_error`.
- `Ulams\Uploads\UlamsUploadsServiceProvider` (`src/UlamsUploadsServiceProvider.php`): `register()` merges config as `ulams_uploads` and binds singletons (`VirusScannerContract` → Null/Clamd by config, `ZipInspector`, `SafeExtractor`, `UploadGuard`); `boot()` loads routes and extends the `s3` filesystem driver with the hardened adapter (replicates `FilesystemManager::createS3Driver`, uses protected `formatS3Config`/`createFlysystem` helpers).

## Events, listeners, jobs, commands, schedule

None. The package dispatches no events, defines no listeners (queued or otherwise), no jobs, no artisan commands and no scheduled tasks. Nothing is queued and there are no `afterResponse` dispatches, so the durable/in-process decision table is empty.

## Cross-package dependencies

| Other package | Classes/config used | For what | Kind of use |
|---|---|---|---|
| interactive | `Ulams\Interactive\Services\InteractiveCsp` | sets response headers (CSP) for `interactive/*` files on the content origin | hard call at runtime, resolved from the class-string in `ulams_uploads.content_headers` (`src/config.php:107`), invoked via `app($provider)->headersFor()` (`ContentFileController.php:60-64`); implements `Ulams\Uploads\Http\ContentHeaderProvider` |
| code-exercises | `Ulams\CodeExercises\Services\RunnerHeaders` | sets response headers for `runtime/*` files | hard call at runtime, same mechanism (`src/config.php:108`) |
| scorm | config keys `scorm.content_origin`, `scorm.disk` | content-origin fallback and disk for `scorm/` prefix | config reference only (`ContentFileController.php:53,66,99`, `src/config.php:96`) |
| cmi5 | config key `ulams_cmi5.disk` | disk for `cmi5/` prefix | config reference only (`src/config.php:97`) |
| liascript | config key `ulams_liascript.disk` | disk for `liascript/` prefix | config reference only (`src/config.php:98`) |
| interactive | config key `ulams_interactive.disk` | disk for `interactive/` prefix | config reference only (`src/config.php:99`) |
| code-exercises | config key `ulams_code_exercises.runtime_disk` | disk for `runtime/` prefix | config reference only (`src/config.php:101`) |

Packages that use THIS package (from a repo-wide grep for `Ulams\Uploads`):

| Package | Uses | Kind of use |
|---|---|---|
| scorm | `UploadGuard::limitsFor('scorm')`, `ZipInspector::inspect`, `SafeExtractor`, `SafeUpload('scorm')` in `ScormCreateRequest`, `ZipFixtures` (tests), registers the provider | hard calls, validation rule, test fixture, provider |
| cmi5 | `UploadGuard`, `ZipInspector`, `ZipLimits`, `SafeExtractor`, `SafeUpload('cmi5')`, catches `UploadRejected` in tests, registers the provider | hard calls, validation rule, provider |
| courses-import-export | `UploadGuard::limitsFor('course-import')`, `SafeExtractor`, `SafeUpload('course-import')`, registers the provider | hard calls, validation rule, provider |
| interactive | `UploadGuard`, `ZipInspector`, `ZipEntry`, `SafeExtractor`, `SafeUpload('interactive')`, `InteractiveCsp implements ContentHeaderProvider`, `ZipFixtures` (tests), registers the provider | hard calls, interface implementation, validation rule, provider |
| liascript | `UploadGuard`, `SafeExtractor`, catches `UploadRejected`, `ZipFixtures` (tests), registers the provider | hard calls, provider |
| course-builder | `UploadGuard` (constructor-injected in `SourceIngestor`), `ZipInspector`, `ZipLimits`, catches `UploadRejected`, registers the provider | hard calls, provider |
| code-exercises | `RunnerHeaders implements ContentHeaderProvider`, registers the provider | interface implementation, provider |
| policy-lifecycle | catches/`@throws` `UploadRejected` | exception type only |
| living-course | catches `UploadRejected` | exception type only |
| adapt | `ZipFixtures` (tests) | test fixture only |

## Third-party libraries

- `aws/aws-sdk-php` (`Aws\S3\S3Client`, `Aws\MockHandler` in tests): S3 client for the extended `s3` driver; mock handler for the adapter test.
- `league/flysystem-aws-s3-v3` (`AwsS3V3Adapter`, `PortableVisibilityConverter`, `Visibility`, `Config`): base adapter the hardened adapter extends; visibility conversion.
- `league/mime-type-detection` (`ExtensionMimeTypeDetector`): extension → MIME type in `ActiveContentSafeS3Adapter::harden`.
- `symfony/mime` (`MimeTypes::getDefault()->getMimeTypes()`): extension → MIME fallback in `ContentFileController`.
- PHP extensions: `ext-zip` (`ZipArchive`, incl. `getExternalAttributesIndex` for symlink detection), `ext-fileinfo` (`finfo`), `ext-sockets`-free TCP via `stream_socket_client`/`stream_socket_pair` (built-in).
- `orchestra/testbench`: test harness (`tests/TestCase.php`).

## Config, settings, permissions, translations

Config key: `ulams_uploads` (merged from `src/config.php`, `UlamsUploadsServiceProvider::CONFIG_KEY`).

Environment variables (all via `env()` in `src/config.php`):

| Env var | Default | Meaning |
|---|---|---|
| `UPLOADS_SCORM_MAX_MB` | 512 | max size for scorm uploads |
| `UPLOADS_CMI5_MAX_MB` | 512 | max size for cmi5 uploads |
| `UPLOADS_LIASCRIPT_MAX_MB` | 128 | max size for liascript uploads |
| `UPLOADS_INTERACTIVE_MAX_MB` | 50 | max size for interactive uploads |
| `UPLOADS_COURSE_IMPORT_MAX_MB` | 1024 | max size for course-import uploads |
| `UPLOADS_ZIP_MAX_ENTRIES` | 5000 | zip entry limit, `package` profile |
| `UPLOADS_ZIP_MAX_UNCOMPRESSED_MB` | 2048 | total uncompressed limit, `package` profile |
| `UPLOADS_ZIP_MAX_ENTRY_MB` | 1024 | per-entry limit, both profiles |
| `UPLOADS_ZIP_MAX_RATIO` | 200 | compression ratio limit, both profiles |
| `UPLOADS_COURSE_IMPORT_MAX_ENTRIES` | 10000 | entry limit, `course-import` profile |
| `UPLOADS_COURSE_IMPORT_MAX_UNCOMPRESSED_MB` | 4096 | total limit, `course-import` profile |
| `UPLOADS_SCANNER` | `null` | `null` or `clamd` |
| `UPLOADS_CLAMD_HOST` | `clamav` | clamd host |
| `UPLOADS_CLAMD_PORT` | 3310 | clamd port |
| `UPLOADS_CLAMD_TIMEOUT` | 60 | clamd timeout seconds |
| `UPLOADS_CLAMD_FAIL_CLOSED` | true | reject when clamd unreachable |
| `CONTENT_ORIGIN` | none | tenant content origin URL |

Policy kinds: `scorm`, `cmi5`, `liascript`, `interactive`, `course-import` (extensions, mimes, max_size, zip profile). Zip profiles: `package`, `course-import` (the latter with `strip_leading_slash: true`). Fixed lists: `attachment_extensions` (svg, svgz, html, htm, xhtml, xht, xml, xsl), `package_prefixes` (scorm/, cmi5/, adapt/, liascript/, interactive/, h5p/), `content_disks` (scorm, cmi5, liascript, interactive, runtime), `content_headers` (interactive → InteractiveCsp, runtime → RunnerHeaders).

Settings: none registered (no settings seeder). Permissions: none — no permission enum, no policies, no permission middleware on the route. Translations: none — no `lang/` directory; error messages are hardcoded English in the package.

## Tests

All tests extend `tests/TestCase.php` (Orchestra Testbench, registers the provider, cleans zip fixtures) and use the `tests/ZipFixtures.php` trait, which builds hostile/benign zips at test time (no binary fixtures) and is reused by the scorm, cmi5, interactive, liascript, adapt and course-builder test suites.

| File | Test methods | Covers | External services |
|---|---|---|---|
| `tests/Feature/ContentFileTest.php` (56) | 3 | serves package files to the content origin with correct Content-Type/COOP/CORP/nosniff headers and streamed body; 404 without the proxy header or without a configured content origin; only configured prefixes served, no `../` or `%2e%2e` traversal, 404 for missing files | none (`Storage::fake`) |
| `tests/Unit/ActiveContentSafeS3AdapterTest.php` (82) | 4 | SVG/HTML/unknown get `Content-Disposition: attachment` outside packages; Content-Type from extension (png); package paths untouched; a real `Storage::disk('s3')` PutObject carries the hardened headers | none (`Aws\MockHandler`) |
| `tests/Unit/ClamdScannerTest.php` (78) | 4 | exact INSTREAM wire bytes (`zINSTREAM\0`, length-prefixed chunks, zero terminator); infected reply → `UploadRejected('infected')` with signature; unreachable clamd → `scan_failed` (fail closed); fail-open passes | none (`stream_socket_pair` fake clamd) |
| `tests/Unit/SafeExtractorTest.php` (88) | 5 | extracts entries under a prefix in order; zip-slip rejected and nothing written; real bytes counted when the central directory lies (forged 5-byte entries) → `zip_bomb` and cleanup of already-written files; extraction to a local directory; symlink entries rejected | none (`Storage::fake`, temp dirs) |
| `tests/Unit/UploadGuardTest.php` (95) | 7 | valid SCORM zip accepted; wrong extension → `wrong_type`; HTML content named `.zip` → `wrong_type`; over size limit → `too_large`; zip-slip entry → `zip_slip`; scanner runs before inspection (fake scanner throws `infected`); `SafeUpload` rule reports the reason ("symbolic link") | none |
| `tests/Unit/ZipInspectorTest.php` (122) | 9 methods (10 executions: `hostileNames` DataProvider with 5 cases) | valid package accepted and paths normalised (`./assets/./app.js` → `assets/app.js`, directories kept); hostile names (zip-slip ×2, absolute path, drive letter, backslash); legacy course-import leading slash accepted only with the `course-import` profile; symlinks; too many entries; compression ratio; total uncompressed size; duplicate normalised paths; non-zip file → `invalid_archive` | none |

No test needs a running server or external service; clamd and S3 are faked.

## Proposed task split

Package base `1018` (per `port/tasks/101800-plan-uploads.md`); Go code in `api-go/uploads/` (Go package `uploads`). No migrations+models task (no models, no migrations) and no jobs+listeners+commands task (none exist). Tests are ported in the same task as the code they cover, per the commit rule.

1. **101801 — services: zip inspection and extraction** (file processing, own task per size rules).
   PHP to read: `src/Exceptions/UploadRejected.php` (17), `src/Zip/ZipEntry.php` (20), `src/Zip/ZipLimits.php` (30), `src/Zip/ZipInspector.php` (150), `src/Zip/SafeExtractor.php` (120), `tests/ZipFixtures.php` (95), `tests/Unit/ZipInspectorTest.php` (122), `tests/Unit/SafeExtractorTest.php` (88) = 642 lines.
   Builds: `api-go/uploads` zip package (limits, entry, inspector with `Normalise`, safe extractor with byte counting and cleanup) and the Go zip-fixture helper; ports both unit test files. Needs a Go zip library decision recorded in `port/DEPENDENCIES.md`.
   Depends on: nothing (core).

2. **101802 — services: upload guard, validation rule, config and container wiring.**
   PHP to read: `src/UploadGuard.php` (90), `src/Rules/SafeUpload.php` (35), `src/Scanning/VirusScannerContract.php` (15), `src/Scanning/NullScanner.php` (13), `src/config.php` (112), `src/UlamsUploadsServiceProvider.php` (70, `register()` only), `tests/TestCase.php` (22), `tests/Unit/UploadGuardTest.php` (95) = 452 lines.
   Builds: guard (size/extension/finfo MIME/scan/zip-policy checks with the exact reason codes and messages), the validation-rule equivalent, config loading for `ulams_uploads` (policies, zip profiles, scanner, clamd, attachment extensions, package prefixes, content origin/disks/headers), scanner binding (Null default, Clamd when configured — the Clamd implementation arrives in 101803). Ports `UploadGuardTest`.
   Depends on: 101801.

3. **101803 — infrastructure: clamd INSTREAM client** (outbound TCP client, own task).
   PHP to read: `src/Scanning/ClamdScanner.php` (106), `tests/Unit/ClamdScannerTest.php` (78) = 184 lines.
   Builds: the clamd scanner (length-prefixed chunk protocol, `stream: OK` / `FOUND` parsing, fail-closed/fail-open, log warnings) with a socket-pair test harness mirroring the PHP test; test needs a timeout.
   Depends on: 101802.

4. **101804 — infrastructure: hardened S3 adapter and `s3` driver extension.**
   PHP to read: `src/Storage/ActiveContentSafeS3Adapter.php` (93), `src/UlamsUploadsServiceProvider.php` (70, `boot()` only), `tests/Unit/ActiveContentSafeS3AdapterTest.php` (82) = 245 lines.
   Builds: the hardening logic (extension-based Content-Type, attachment for active/unknown types, package-prefix exemption) wired into the Go storage layer's S3 driver; ports the adapter test including the PutObject header assertions (mock S3).
   Depends on: 101802.

5. **101805 — handlers+routes: content file serving** (1 route).
   PHP to read: `src/Http/ContentFileController.php` (100), `src/Http/ContentHeaderProvider.php` (17), `src/routes.php` (7), `tests/Feature/ContentFileTest.php` (56) = 180 lines.
   Builds: `GET api/content/{path}` handler (content-origin header gate, path normalisation via the zip package, prefix → disk resolution, optional header provider hook, the exact response headers incl. `Cache-Control` for `/_player/`, local-file vs streamed responses) and the `ContentHeaderProvider` interface for other packages; ports `ContentFileTest`.
   Depends on: 101801, 101802.

## Unknowns

- Where `scorm.content_origin` is defined (the scorm package's config) and whether it is still set in any environment; the controller only uses it as a fallback.
- How the Go storage layer exposes driver extension (the PHP provider calls the protected `FilesystemManager::formatS3Config`/`createFlysystem` helpers and reads `filesystems.disks.<disk>.driver` and `stream_reads`); the Go equivalent must be confirmed during 101804.
- The content-origin proxy itself (`docker/conf/Caddyfile`, `api/docs/content-origin.md`) was not read; the inventory only records what the controller expects (`X-Ulams-Content-Origin: 1`).
- `ZipArchive::getExternalAttributesIndex` symlink detection depends on the Go zip library exposing external attributes; not verified against any candidate library.

INVENTORY-COMPLETE