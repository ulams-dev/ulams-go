needs: 101802
gate: port/gates/go.sh uploads
mode: yolo
commit: feat(uploads): port the hardened S3 adapter and the s3 driver extension
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the S3 hardening of the `uploads` package: the `ActiveContentSafeS3Adapter`
that sets `Content-Type` from the file extension and forces
`Content-Disposition: attachment` for active/unknown content types outside the
package prefixes, and the wiring that makes every `s3` disk use it. This is
file/media-processing infrastructure with its own test harness (a mock S3), so
it gets its own task under the size rules.

The package has **no models, no migrations, no tables, no events, no listeners,
no jobs, no commands and no schedule**. It has **no routes** and **no JSON
fields** in this task.

## PHP to read (line counts verified with `wc -l`)

- `api/packages/uploads/src/Storage/ActiveContentSafeS3Adapter.php` (93) —
  extends `League\Flysystem\AwsS3V3\AwsS3V3Adapter`;
  `configureHardening(attachmentExtensions, packagePrefixes)`;
  `harden(path, config)` (public, tested directly) sets `ContentType` from the
  extension and `Content-Disposition: attachment` for active/unknown types
  outside the package prefixes; overrides `write`/`writeStream`. Uses
  `league/mime-type-detection` for the extension → MIME mapping.
- `api/packages/uploads/src/UlamsUploadsServiceProvider.php` (70) — read
  `boot()` only (the `register()` wiring is task 101802): extends the `s3`
  filesystem driver with the hardened adapter, replicating
  `FilesystemManager::createS3Driver` and using the protected
  `formatS3Config`/`createFlysystem` helpers.
- `api/packages/uploads/tests/Unit/ActiveContentSafeS3AdapterTest.php` (82) —
  4 methods: SVG/HTML/unknown get `Content-Disposition: attachment` outside
  packages; `Content-Type` from the extension (png); package paths untouched; a
  real `Storage::disk('s3')` PutObject carries the hardened headers. Uses
  `Aws\MockHandler`.

About 245 lines in total.

## The Go storage layer (confirm before writing)

The Go framework builds disks with `storage.Build(ctx, config.S3Disk)` and
`storage.From(ctx)`/`storage.Use(name)`; the tenant disk comes from
`tenancy.Disk(ctx)` (see `api-go/tenancy/storage.go`). There is no PHP-style
driver-extension hook. **Confirm against the bundled framework docs** (run
`.agents/skills/writing-laravel-go-apps/scripts/docs-path.sh` and read the
storage section) how per-object metadata/headers are set on an S3 write, then
choose the Go equivalent of the hardened adapter:

- If the framework S3 disk supports a per-write metadata hook or a wrapper, use
  it.
- Otherwise provide a disk decorator in `api-go/uploads` (for example
  `HardenS3(disk *storage.Disk) *storage.Disk`) that intercepts the write and
  sets the hardened headers, and apply it wherever the tenant's S3 disk is
  built. Record the choice and the exact hook point in
  `port/packages/uploads/deviations.md`.

The hardening logic itself (extension → Content-Type map, the attachment
decision, the package-prefix exemption) is pure and must be testable directly,
the way the PHP `harden` method is.

## Go files to create or change

- `api-go/uploads/s3hardening.go` — the hardening logic: the extension →
  Content-Type map (the Go counterpart of `league/mime-type-detection`; reuse
  `github.com/gabriel-vasile/mimetype` from task 101802 or the framework's
  helper), the `attachment_extensions` and `package_prefixes` lists from the
  task 101802 config, and the decision function that answers the hardened
  headers for a path (attachment for active/unknown types outside the package
  prefixes, package paths untouched).
- The disk decorator or hook that applies the hardening on every S3 write, at
  the hook point you confirmed above. If the wiring touches
  `api-go/tenancy/storage.go` (where the tenant S3 disk is built), make the
  smallest change and record it.
- `api-go/uploads/s3hardening_test.go` — the ported test below (package
  `uploads_test`).

## Routes, tables, JSON

None in this task. No tables, no migrations, no JSON envelopes.

## Tests to port

Port `tests/Unit/ActiveContentSafeS3AdapterTest.php` (4 methods) into
`api-go/uploads/s3hardening_test.go`. Use a mock/fake S3 the way the Go code
already does — see the `fakeS3`/`fakeObjectStore` helpers in
`api-go/core/localcopy_test.go` and `api-go/tenancy/storage_isolation_test.go`
— and assert the PutObject carries the hardened headers. Cover, at minimum:
SVG/HTML/unknown get `Content-Disposition: attachment` outside the package
prefixes; `Content-Type` comes from the extension (png); package-prefixed paths
are untouched; and a real S3 write carries the hardened headers. **The test must
carry a timeout** so a hanging fake fails instead of stalling the loop.

## Deviations to record (append to port/packages/uploads/deviations.md)

- The Go storage layer has no PHP-style driver-extension hook; record the exact
  mechanism used (a framework metadata hook or a disk decorator) and where it is
  applied.
- The `league/mime-type-detection` dependency becomes `gabriel-vasile/mimetype`
  or the framework helper; note it in `port/DEPENDENCIES.md` if it is a new
  direct dependency.
- The `Aws\MockHandler` fake becomes the Go fake S3 helper.