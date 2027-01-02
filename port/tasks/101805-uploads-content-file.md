needs: 101801 101802
gate: port/gates/go.sh uploads
mode: yolo
commit: feat(uploads): port the content file route and the content header provider contract
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the one route of the `uploads` package: `GET /api/content/{path}`, the
`ContentFileController@show` handler that serves package files (SCORM, cmi5,
LiaScript, interactive, code-exercise runtime) to the per-tenant content origin,
gated by the `X-Ulams-Content-Origin: 1` proxy header. This is the package's
only endpoint, so it carries the two-tenant isolation test.

## The route (from the inventory)

| Method | Path | Controller@method | Middleware | Permission |
|---|---|---|---|---|
| GET | `api/content/{path}` (path `.*`, name `ulams.content-file`) | `ContentFileController@show` | none | none (no auth, no policy) |

There are **no tables, no migrations and no JSON fields**: the route answers a
file (or a 404), not a JSON envelope. The tenant is resolved from the host by
the global tenancy middleware, so the route adds no middleware.

## PHP to read (line counts verified with `wc -l`)

- `api/packages/uploads/src/Http/ContentFileController.php` (100) — the
  handler. In-controller checks: the `X-Ulams-Content-Origin` header must equal
  `1` and a content origin must be configured (`ulams_uploads.content_origin`
  or the fallback `scorm.content_origin`, else 404); the path is normalised by
  `ZipInspector::normalise` (rejects control chars/backslash/`..`/absolute →
  404); the first segment must be a key of `ulams_uploads.content_disks`; an
  optional `ContentHeaderProvider` for the prefix may return null → 404; the
  file must exist on the disk. Response headers: `Content-Type` from the
  controller's `TYPES` map with an extension fallback, `X-Content-Type-Options:
  nosniff`, `Cross-Origin-Opener-Policy: same-origin`,
  `Cross-Origin-Resource-Policy: cross-origin`, and `Cache-Control` (`no-cache`
  for `/_player/`, else `public, max-age=3600`). A local disk serves the file
  directly; a remote disk streams it with `Content-Length`.
- `api/packages/uploads/src/Http/ContentHeaderProvider.php` (17) — the
  interface `headersFor(string $path): ?array`: headers to add, or null when
  the file must not be served. Implemented by `Ulams\Interactive\Services\
  InteractiveCsp` and `Ulams\CodeExercises\Services\RunnerHeaders`, registered
  per prefix in `ulams_uploads.content_headers`.
- `api/packages/uploads/src/routes.php` (7) — the route registration.
- `api/packages/uploads/tests/Feature/ContentFileTest.php` (56) — 3 methods.

About 180 lines in total.

## The disk mapping (already resolved — use it)

`ulams_uploads.content_disks` maps a prefix to a PHP config key; the controller
reads that key and falls back to the default disk when it is empty. The Go port
reads the same environment variables directly (the referenced packages are not
ported yet), recording the mapping in `deviations.md`:

| Prefix | PHP config key | Go env var (default) |
|---|---|---|
| `scorm` | `scorm.disk` | `SCORM_DISK` (`local`) |
| `cmi5` | `ulams_cmi5.disk` | `CMI5_DISK`, fallback `SCORM_DISK` (`local`) |
| `liascript` | `ulams_liascript.disk` | `LIASCRIPT_DISK` (empty → default disk) |
| `interactive` | `ulams_interactive.disk` | `INTERACTIVE_DISK` (empty → default disk) |
| `runtime` | `ulams_code_exercises.runtime_disk` | hardcoded disk name `code-exercises-runtime` |

The content origin: `ulams_uploads.content_origin` and the `scorm.content_origin`
fallback both read `CONTENT_ORIGIN`, so the Go port reads `CONTENT_ORIGIN` once
(the fallback is redundant); record this simplification.

## Go files to create or change

- `api-go/contracts/contracts.go` — add the `ContentHeaderProvider` interface,
  the Go counterpart of
  `Ulams\Uploads\Http\ContentHeaderProvider`, for the interactive and
  code-exercises packages to provide and the uploads handler to call:
  `HeadersFor(ctx context.Context, path string) (map[string]string, bool,
  error)` — the headers to add, or `false` when the file must not be served.
  Document it. **Known limitation to record:** the contracts registry holds one
  implementation per interface type, so when both interactive and
  code-exercises are ported the second `Provide` replaces the first; the
  handler tolerates a missing provider (`contracts.Use` answers a
  `*MissingError`, which the handler treats as "no extra headers", the Go
  counterpart of the PHP `class_exists` guard). Note that a future task may
  extend contracts with a keyed registry if both providers must coexist.
- `api-go/uploads/handlers.go` — the `Show` handler `func(r *web.Request)
  *web.Response`: the content-origin header gate, path normalisation via task
  101801's `Normalise` (a rejection → 404), prefix → disk resolution via the
  mapping above, the optional `ContentHeaderProvider` hook via
  `contracts.Use[contracts.ContentHeaderProvider]` (a `MissingError` or a
  `false` answer → 404), the file-existence check, and the exact response
  headers including the `Cache-Control` rule for `/_player/`. A local disk
  serves the file directly; a remote disk streams it with `Content-Length`. Use
  the framework's file/stream response helpers (`web.Download`,
  `web.DiskDownload`, or the equivalents the docs show) — confirm against the
  docs, do not write from memory.
- `api-go/uploads/routes.go` — register `GET /api/content/{path}` (path `.*`,
  route name `ulams.content-file`), no middleware. Chain `Prefix`/`Name` the way
  the example package does; confirm the wildcard-path route syntax against the
  framework docs and the example.
- `api-go/uploads/package.go` — register the route in `Register`
  (`app.API(routes)` or the framework's route registration), idempotently.
- `api-go/uploads/handlers_test.go` — the ported feature test plus the
  two-tenant isolation test (package `uploads_test`).

## Routes, tables, JSON

The one route above. No tables, no migrations, no JSON fields.

## Tests to port

Port `tests/Feature/ContentFileTest.php` (3 methods) into
`api-go/uploads/handlers_test.go`: the route serves a package file to the
content origin with the correct `Content-Type`/COOP/CORP/nosniff headers and
the streamed body; 404 without the proxy header or without a configured content
origin; only the configured prefixes are served, no `../` or `%2e%2e`
traversal, and 404 for a missing file. Use `laraveltest.FakeDisk` (or the
framework's fake disk) and the `app/tests` helpers.

**Two-tenant isolation test (required for this endpoint):** data of tenant A is
invisible to tenant B. Request tenant A's content file with tenant A's host and
the `X-Ulams-Content-Origin: 1` header → 200 with A's bytes; request the same
path with tenant B's host → 404 (B's disk does not hold it), and B's own file
serves only on B's host. Use `tenancytest.TwoTenants` and the `apiRequest`
helper shape from the example package. **Every test must carry a timeout** so a
hang fails instead of stalling the loop.

## Deviations to record (append to port/packages/uploads/deviations.md)

- The `scorm.content_origin` fallback collapses to reading `CONTENT_ORIGIN`
  once (both PHP keys read the same env var).
- The prefix → disk mapping above, read from env vars directly because the
  referenced packages are not ported yet.
- The single-slot `ContentHeaderProvider` contract limitation and the
  missing-provider tolerance.
- The framework file/stream response helpers used for the local vs remote disk
  answers.