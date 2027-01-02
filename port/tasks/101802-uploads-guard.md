needs: 101801
gate: port/gates/go.sh uploads
mode: yolo
commit: feat(uploads): port the upload guard, the config, the scanner binding and the contracts provider
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the upload guard of the `uploads` package: the `UploadGuard` service that
checks a file against a per-kind policy (size limit, allowed extensions, MIME
type sniffed from the content, a virus scan, and for zips the zip inspection),
the `SafeUpload` validation-rule equivalent, the `ulams_uploads` config, the
virus-scanner contract with its `NullScanner` default, and the container wiring
(the package `Register` plus the `contracts.Uploads` provider). This builds on
the zip inspector and safe extractor from task 101801.

The package has **no models, no migrations, no tables, no events, no listeners,
no jobs, no commands and no schedule**. It has **no routes** in this task and
**no JSON fields** (the guard answers `void`/an error, not a response).

## PHP to read (line counts verified with `wc -l`)

- `api/packages/uploads/src/UploadGuard.php` (90) — the singleton guard.
  `check(UploadedFile|string $file, string $kind, ?string $originalName =
  null): void` validates size, extension, finfo-sniffed MIME, virus scan and
  (for a `.zip` with a `zip` profile) zip inspection against
  `ulams_uploads.policies.<kind>`; throws `UploadRejected` (reasons
  `too_large`, `wrong_type`, `infected`, `scan_failed`, plus inspector reasons).
  `limitsFor(string $kind): ZipLimits` builds the zip limits for a kind's `zip`
  profile (used by the scorm, cmi5 and courses-import-export services). The
  constructor takes a `VirusScannerContract` and a `ZipInspector`.
- `api/packages/uploads/src/Rules/SafeUpload.php` (35) — implements
  `Illuminate\Contracts\Validation\ValidationRule`; `validate()` resolves
  `UploadGuard` from the container and fails validation with the rejection
  message. Constructed with a kind string (`'scorm'`, `'cmi5'`,
  `'interactive'`, `'course-import'`).
- `api/packages/uploads/src/Scanning/VirusScannerContract.php` (15) —
  interface, `scan(string $path): void`, throws `UploadRejected` (`infected` /
  `scan_failed`).
- `api/packages/uploads/src/Scanning/NullScanner.php` (13) — accepts
  everything; the default binding.
- `api/packages/uploads/src/config.php` (112) — the whole `ulams_uploads`
  config. The per-kind extension and MIME lists and the fixed lists
  (`attachment_extensions`, `package_prefixes`, `content_disks`,
  `content_headers`) are hardcoded; only the numeric limits, the scanner and
  the clamd settings and `content_origin` read `env()`. See the env table below.
- `api/packages/uploads/src/UlamsUploadsServiceProvider.php` (70) — read
  `register()` only (the `boot()` S3-driver extension is task 101804): merges
  the config as `ulams_uploads` and binds the singletons (`VirusScannerContract`
  → Null or Clamd by config, `ZipInspector`, `SafeExtractor`, `UploadGuard`).
- `api/packages/uploads/tests/TestCase.php` (22) — the Orchestra Testbench
  harness that registers the provider; the Go counterpart is `app/tests`.
- `api/packages/uploads/tests/Unit/UploadGuardTest.php` (95) — 7 methods.

About 452 lines in total.

## Environment variables (from src/config.php)

`UPLOADS_SCORM_MAX_MB` (512), `UPLOADS_CMI5_MAX_MB` (512),
`UPLOADS_LIASCRIPT_MAX_MB` (128), `UPLOADS_INTERACTIVE_MAX_MB` (50),
`UPLOADS_COURSE_IMPORT_MAX_MB` (1024), `UPLOADS_ZIP_MAX_ENTRIES` (5000),
`UPLOADS_ZIP_MAX_UNCOMPRESSED_MB` (2048), `UPLOADS_ZIP_MAX_ENTRY_MB` (1024),
`UPLOADS_ZIP_MAX_RATIO` (200), `UPLOADS_COURSE_IMPORT_MAX_ENTRIES` (10000),
`UPLOADS_COURSE_IMPORT_MAX_UNCOMPRESSED_MB` (4096), `UPLOADS_SCANNER` (`null`),
`UPLOADS_CLAMD_HOST` (`clamav`), `UPLOADS_CLAMD_PORT` (3310),
`UPLOADS_CLAMD_TIMEOUT` (60), `UPLOADS_CLAMD_FAIL_CLOSED` (true),
`CONTENT_ORIGIN` (none). The PHP multiplies the `_MB` values by 1024×1024 to
store bytes; do the same.

## Go files to create or change

- `api-go/uploads/config.go` — the `ulams_uploads` config, read from the
  process environment the way `api-go/files/config.go` does (`os.LookupEnv` +
  the PHP defaults; the application exports its `.env` at startup). Expose
  typed accessors for: the per-kind policies (extensions, mimes, max_size in
  bytes, zip profile — the extension/MIME lists are Go constants matching the
  PHP, the max_size reads the env var), the zip profiles (`package`,
  `course-import`, the latter with `StripLeadingSlash: true`), the scanner
  selection and clamd settings, `attachment_extensions`, `package_prefixes`,
  `content_origin`, `content_disks` and `content_headers`. Add the
  `ZipLimits`-from-config constructor deferred from task 101801
  (`LimitsForProfile(profile)` reading the `package`/`course-import` profile).
- `api-go/uploads/scanner.go` — the `VirusScanner` interface (`Scan(ctx, path
  string) error`, answering `contracts.UploadRejected` with `infected` /
  `scan_failed`) and the `NullScanner` (accepts everything). Add the scanner
  selection the PHP `register()` does: `NullScanner` by default, `ClamdScanner`
  when `UPLOADS_SCANNER=clamd`. The Clamd implementation arrives in task 101803;
  until then the selection answers `NullScanner` and the clamd branch is a
  clearly-marked TODO that task 101803 fills in (so this task compiles and its
  gate passes on its own).
- `api-go/uploads/guard.go` — the guard. `Check(ctx, file, kind, originalName
  string) error` (the file is a `*web.Upload` or a path — confirm the framework
  upload type against the docs and the `contracts.Files` interface, which takes
  `*web.Upload`): size limit, extension, MIME sniffed from the content (never
  the client header), virus scan, and for a `.zip` with a `zip` profile the zip
  inspection via task 101801's `Inspect`. Same reason codes and messages as the
  PHP. `LimitsFor(ctx, kind) (contracts.ZipLimits, error)` builds the limits for
  a kind's `zip` profile. MIME sniffing: use `github.com/gabriel-vasile/
  mimetype` (already an indirect dependency of the framework — record it as a
  direct dependency in `port/DEPENDENCIES.md` with its MIT licence, or park the
  sniffing in `port/packages/uploads/deviations.md` if the framework already
  exposes a content-sniffing helper you should use instead).
- `api-go/uploads/rules.go` — the `SafeUpload` validation-rule equivalent. The
  consumer packages (scorm, cmi5, courses-import-export) cannot import
  `app/uploads`, so the rule is the `contracts.Uploads.Check` call: each
  consumer writes a small validation rule that calls it. Document this in the
  file and in `deviations.md`. If the validation-and-input skill shows a shared
  rule helper, use it.
- `api-go/contracts/contracts.go` — add the `Uploads` interface, named after
  the providing package, carrying only the methods a cross-package caller needs
  (every method takes `ctx context.Context` first), following the existing
  `Files`/`Pages` pattern:
  - `Check(ctx, file *web.Upload, kind, originalName string) error`
  - `LimitsFor(ctx, kind string) (ZipLimits, error)`
  - `Inspect(ctx, zipPath string, limits ZipLimits) ([]ZipEntry, error)`
  - `ExtractToDisk(ctx, zipPath string, disk *storage.Disk, prefix string,
    limits *ZipLimits) ([]string, error)`
  - `ExtractToDirectory(ctx, zipPath, directory string, limits *ZipLimits)
    ([]string, error)`
  Document each method and the error it answers when the check fails
  (`contracts.UploadRejected`). Confirm the framework upload and disk types
  against the docs before writing the signatures.
- `api-go/uploads/service.go` — the `uploadsService` type that implements
  `contracts.Uploads` by delegating to the guard (task 101801's zip functions
  for the zip methods).
- `api-go/uploads/package.go` — complete `Register`: load the config, bind the
  scanner, and call `contracts.Provide[contracts.Uploads](app, uploadsService{})`
  (name the interface explicitly). Keep `Register` idempotent.

## Routes, tables, JSON

None in this task. No tables, no migrations, no JSON envelopes.

## Tests to port

Port `tests/Unit/UploadGuardTest.php` (7 methods) into
`api-go/uploads/guard_test.go` (package `uploads_test`): a valid SCORM zip
accepted; a wrong extension → `wrong_type`; HTML content named `.zip` →
`wrong_type`; over the size limit → `too_large`; a zip-slip entry → `zip_slip`;
the scanner runs before inspection (a fake scanner throws `infected`); and the
`SafeUpload` rule reports the reason ("symbolic link"). Use `app/tests` for the
fixtures and a fake scanner for the ordering test. Every test that opens a file
or a socket must carry a timeout.

## Deviations to record (append to port/packages/uploads/deviations.md)

- The PHP `SafeUpload` validation rule becomes a `contracts.Uploads.Check` call
  inside each consumer's own validation rule; the uploads package exposes no
  rule object because a consumer cannot import `app/uploads`.
- The MIME-sniffing library choice (`gabriel-vasile/mimetype`, MIT) and its
  `port/DEPENDENCIES.md` entry, or the framework helper used instead.
- The clamd branch of the scanner selection is a TODO until task 101803.
- Any difference between the PHP `check` signature (`UploadedFile|string`) and
  the Go `*web.Upload`/path handling.