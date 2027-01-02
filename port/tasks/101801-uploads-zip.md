needs: 000100
gate: port/gates/go.sh uploads
mode: yolo
commit: feat(uploads): port the zip inspector, safe extractor and the contracts zip types
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the zip-hardening core of the `uploads` package: the zip limits value
object, the zip entry value object, the `UploadRejected` error, the zip
inspector (path normalisation + every hostile-archive check) and the safe
extractor (entry-by-entry extraction with real-byte counting and cleanup).
This is the foundation every later uploads task builds on.

The package has **no Eloquent models, no migrations, no tables, no events, no
listeners, no jobs, no commands and no schedule**. It has **no routes** in this
task and **no JSON fields** (the only route, `GET /api/content/{path}`, arrives
in task 101805 and answers a file, not JSON). This task is pure file processing
plus the cross-package data types.

## PHP to read (line counts verified with `wc -l`)

- `api/packages/uploads/src/Exceptions/UploadRejected.php` (17) — the error:
  extends RuntimeException, public readonly `string $reason` (a stable machine
  code) plus an author-safe message. Reasons: `invalid_archive`, `zip_slip`,
  `absolute_path`, `invalid_name`, `symlink`, `duplicate_entry`,
  `too_many_entries`, `zip_bomb`, `too_large`, `wrong_type`, `infected`,
  `scan_failed`, `storage_error`.
- `api/packages/uploads/src/Zip/ZipEntry.php` (20) — final value object:
  `index`, `name`, `path`, `isDirectory`, `size`, `compressedSize`.
- `api/packages/uploads/src/Zip/ZipLimits.php` (30) — value object:
  `maxEntries`, `maxUncompressed`, `maxEntrySize`, `maxRatio`,
  `stripLeadingSlash`; `static fromConfig(string $profile)` reads
  `ulams_uploads.zip.<profile>` (the config loader arrives in task 101802 —
  here build the limits from explicit values; the config-driven constructor is
  added there).
- `api/packages/uploads/src/Zip/ZipInspector.php` (150) — `inspect(zipPath,
  limits)` opens the zip read-only and inspects; `inspectOpen(zip, limits)`
  inspects an already-open archive; `static normalise(name)` normalises a path
  or throws `UploadRejected` (`invalid_name`, `zip_slip`, `absolute_path`).
  Checks: zip-slip, absolute paths, backslashes, drive letters, control chars,
  symlinks, duplicate normalised paths, entry count, per-entry and total
  uncompressed size, compression ratio. The `course-import` profile strips a
  leading `/` from every entry.
- `api/packages/uploads/src/Zip/SafeExtractor.php` (120) — `extractToDisk(zip,
  disk, prefix, limits)` writes entries under `prefix/`, counting real bytes
  per entry and total (a lying central directory cannot pass); cleans up the
  files it wrote on any failure; returns the written paths.
  `extractToDirectory(zip, directory, limits)` does the same into a local
  directory.
- `api/packages/uploads/tests/ZipFixtures.php` (95) — a trait that builds
  hostile and benign zips at test time (no binary fixtures); reused by the
  scorm, cmi5, interactive, liascript, adapt and course-builder test suites.
- `api/packages/uploads/tests/Unit/ZipInspectorTest.php` (122) — 9 methods
  (10 executions: the `hostileNames` DataProvider has 5 cases).
- `api/packages/uploads/tests/Unit/SafeExtractorTest.php` (88) — 5 methods.

About 642 lines in total.

## Go zip library decision (record it)

Use the Go standard library `archive/zip` — no third-party zip dependency. It
exposes `zip.FileHeader` with `Mode()` (the symlink bit, `os.ModeSymlink`, is
the Go counterpart of PHP's `getExternalAttributesIndex` symlink check),
`UncompressedSize64`, `CompressedSize64` and `FileInfo()`. Confirm the exact
field/method names against the bundled framework docs and the standard library
before writing; do not write the API from memory. If `archive/zip` turns out to
hide something the inspector needs (for example external attributes), record the
gap and the workaround in `port/packages/uploads/deviations.md`.

## Go files to create or change

- `api-go/contracts/contracts.go` — add the cross-package data types the zip
  service speaks, following the existing `UserRef`/`PageRef` pattern (exported
  fields, plain types, documented):
  - `ZipLimits` struct: `MaxEntries int64`, `MaxUncompressed int64`,
    `MaxEntrySize int64`, `MaxRatio int`, `StripLeadingSlash bool`.
  - `ZipEntry` struct: `Index int`, `Name string`, `Path string`,
    `IsDirectory bool`, `Size int64`, `CompressedSize int64`.
  - `UploadRejected` error type: implements `error`, carries `Reason string`
    (the stable machine code) and a human `Message string`; the PHP
    `policy-lifecycle` and `living-course` packages catch this type, so it must
    live in `contracts` (a ported package may not import `app/uploads`). Provide
    a constructor and an `errors.As`-friendly shape.
  Do NOT add the `Uploads` interface yet — task 101802 adds it together with
  the guard and the `contracts.Provide` call.
- `api-go/uploads/package.go` — the package skeleton: `type Package struct{}`,
  `func New() *Package`, `func (p *Package) Register(app *laravel.Registrar)
  error` (idempotent; registers nothing yet — later tasks add config, the
  contract provider and routes). Copy the `api-go/example/package.go` shape.
- `api-go/bootstrap/app.go` — add `uploads.New()` to `Options.Packages`
  (bootstrap is wiring, not a ported package, so editing it is allowed).
- `api-go/uploads/zip.go` — `Normalise(name string) (string, error)` (the PHP
  `ZipInspector::normalise`: rejects control chars, backslashes, `..`, absolute
  paths; answers `contracts.UploadRejected` with `invalid_name`/`zip_slip`/
  `absolute_path`) and the `ZipLimits` construction helper. Keep the reason
  codes exactly as the PHP.
- `api-go/uploads/inspector.go` — `Inspect(ctx, zipPath string, limits
  contracts.ZipLimits) ([]contracts.ZipEntry, error)` and `InspectOpen` for an
  already-open archive. Every check the PHP makes, with the same reason codes.
- `api-go/uploads/extractor.go` — `ExtractToDisk(ctx, zipPath string, disk
  *storage.Disk, prefix string, limits *contracts.ZipLimits) ([]string, error)`
  and `ExtractToDirectory(ctx, zipPath, directory string, limits
  *contracts.ZipLimits) ([]string, error)`. Count real bytes per entry and
  total; on any failure remove the files already written; return the written
  paths. Use the framework disk type (`*storage.Disk`, the return of
  `tenancy.Disk`/`storage.Build`) — confirm against the framework docs.
- `api-go/tests/zipfixtures.go` — the Go counterpart of
  `tests/ZipFixtures.php`, in the shared `app/tests` package (not a ported
  package, so every package's tests may import it). Exported builders for the
  hostile and benign zips the PHP trait builds, including the forged
  5-byte-entry zip whose central directory lies about the size (build the zip
  bytes so the central directory reports a smaller size than the data actually
  holds). The uploads tests and the later scorm/cmi5/interactive/liascript/
  adapt/course-builder tests all use these.
- `api-go/uploads/inspector_test.go` and `api-go/uploads/extractor_test.go` —
  the ported tests below (package `uploads_test`).

## Routes, tables, JSON

None in this task. No tables, no migrations, no JSON envelopes.

## Tests to port

Port `tests/Unit/ZipInspectorTest.php` (9 methods, 10 executions) and
`tests/Unit/SafeExtractorTest.php` (5 methods) into
`api-go/uploads/inspector_test.go` and `api-go/uploads/extractor_test.go`.
Cover, at minimum, what the PHP covers: a valid package accepted and paths
normalised (`./assets/./app.js` → `assets/app.js`, directories kept); the
hostile names (zip-slip ×2, absolute path, drive letter, backslash); the legacy
course-import leading slash accepted only with the `course-import` profile;
symlinks; too many entries; compression ratio; total uncompressed size;
duplicate normalised paths; a non-zip file → `invalid_archive`; extraction under
a prefix in order; zip-slip rejected and nothing written; the lying central
directory → `zip_bomb` with cleanup of already-written files; extraction to a
local directory; symlink entries rejected. Use `app/tests` for the fixtures.
Every test that opens a file or a socket must carry a timeout so a hang fails
instead of stalling the loop.

## Deviations to record (append to port/packages/uploads/deviations.md)

- The Go zip library choice (`archive/zip`, standard library) and how symlink
  detection maps to `FileHeader.Mode()`.
- `ZipLimits::fromConfig` is deferred to task 101802 (the config loader lives
  there); this task builds limits from explicit values.
- The `contracts.Uploads` interface is deferred to task 101802.
- Any `archive/zip` limitation and its workaround.