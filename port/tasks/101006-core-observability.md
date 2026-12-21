needs: 101005
gate: port/gates/go.sh core
mode: yolo
commit: feat(core): port the provider wiring, observability, commands, schedule and LocalCopy
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the core service provider's wiring, the observability stack, the artisan
commands and their schedule, and the LocalCopy storage helper. This task
completes the package: the provider's `boot` becomes the core `Register`.

## PHP to read (line counts verified with `wc -l`)

- `api/packages/core/src/UlamsServiceProvider.php` (120)
- `api/packages/core/src/Observability/CoreMetrics.php` (139)
- `api/packages/core/src/Observability/MetricsRegistry.php` (48)
- `api/packages/core/src/Observability/PrometheusText.php` (68)
- `api/packages/core/src/Observability/ContextProcessor.php` (49)
- `api/packages/core/src/Observability/Heartbeat.php` (41)
- `api/packages/core/src/Observability/HeartbeatCommand.php` (24)
- `api/packages/core/src/Observability/QueueHeartbeatJob.php` (25)
- `api/packages/core/src/Observability/Metric.php` (24)
- `api/packages/core/src/Observability/Propagation.php` (17)
- `api/packages/core/src/Console/PruneCspReportsCommand.php` (21)
- `api/packages/core/src/Support/FfmpegTemporaryFiles.php` (24)
- `api/packages/core/src/Storage/LocalCopy.php` (83)
- `api/packages/core/src/Providers/Injectable.php` (16)
- `api/packages/core/tests/Features/PrometheusTextTest.php` (46)
- `api/packages/core/tests/Features/FfmpegTemporaryFilesTest.php` (19)
- `api/packages/core/tests/Features/LocalCopyTest.php` (114)
- `api/packages/core/tests/Features/FailedJobsTest.php` (35)

About 913 lines in total.

## The provider wiring (the decision of this task)

`UlamsServiceProvider::boot` becomes the core `Register`:

- The global middleware order (task 101004): RequestId and
  EnforceTrustedOrigin first, SetTimezoneForUser and ProtectJsonResponses
  after; Idempotency attaches at registration.
- The container bindings (`HealthCheckServiceContract`,
  `CspReportServiceContract`): the Go services are exported package-level
  types/functions; no `api-go/contracts` interface unless another package
  needs one — record the decision.
- The listeners: `RouteMatched` → Idempotency (done at registration in task
  101004); `MigrationsEnded`/`SchemaLoaded` → `SchemaColumns::flush`
  (in-process — a per-process memo clear; wire it to the Go migrator or the
  package's Register; record).
- The commands: `ulams:heartbeat`, `csp-reports:prune` in `commands.All`.
- The schedule: `csp-reports:prune` dailyAt 03:20; `ulams:heartbeat`
  everyMinute; `health:check` everyMinute — the spatie/laravel-health command
  is not ported (the health package does not exist yet): park the schedule
  entry, record it.
- The model-fields conditional registration (lines 51–53, guarded by
  `class_exists`): a bootstrap wiring concern; skip, record.
- The auth guard prepend: passport (done).

## Durable or in-process (notes section 7)

- `QueueHeartbeatJob`: **durable** — it declares `$tries = 1`, and the rule
  makes anything with `tries` always durable. Port it as a queued job with the
  `tenancy.Bind` middleware (the tenant id travels in the job); record the
  decision in deviations.md.
- The `MigrationsEnded`/`SchemaLoaded` listeners: **in-process** (a memo-cache
  clear).
- The `RouteMatched` listener: **in-process** (routing bookkeeping; replaced
  by registration-time attachment).

## Observability

- `MetricsRegistry` (register/collect/render), `CoreMetrics` (the queue
  sizes/ages from the jobs table, the failed jobs, the heartbeats, the pg
  connections; the spatie health results — `ResultStore::latestResults()` —
  park: no maintained Go library and the health package is not ported;
  record), `Heartbeat` (the cache beat/age), `PrometheusText` (the render),
  `ContextProcessor` (the monolog processor → the framework's logging, notes
  section 8), `Propagation` (the X-Request-Id for outbound service calls),
  `Metric` (the gauge).
- `GET /metrics` is tenancy's route (not yet ported): the tenancy task
  renders this registry — it imports `app/core` (the CONTRACTS.md exceptions
  row from task 101001) or consumes a contracts interface; record the
  decision here for the tenancy task.

## LocalCopy and Ffmpeg

- `LocalCopy`: the local-path helper for path-only libraries — the Go
  counterpart uses `tenancy.Disk(ctx)`; the local detection replaces the
  `LocalFilesystemAdapter` check; a non-local disk streams to a temp file
  removed in `finally`. `LocalCopyTest` uses `FakeS3` — the Go tests use the
  framework's fake disk (`laraveltest.FakeDisk`) or the tenancy local
  fallback.
- `FfmpegTemporaryFiles`: `clean()` swallows the errors when the ffmpeg
  provider is absent — `protone-media/laravel-ffmpeg` has no Go counterpart;
  the Go port is a no-op that records; park, record.

## Commands

- `csp-reports:prune` — deletes CSP rows not seen for `--days` or
  `ulams.core.csp.retention_days` (default 30).
- `ulams:heartbeat` — writes the scheduler heartbeat and dispatches
  `QueueHeartbeatJob`.

## FailedJobsTest

It asserts the app `config/queue.php` uses the `database-uuids` failer (a
file outside the package). The Go counterpart: check the framework's queue
configuration and port the assertion that applies (a failed job records its
uuid); record what differs.

## Go files to create

- `api-go/core/observability.go`, `api-go/core/commands.go`,
  `api-go/core/jobs.go`, `api-go/core/localcopy.go`, `api-go/core/ffmpeg.go`.
- `api-go/core/package.go` — the full `Register` (middleware order,
  commands, schedule, the SchemaColumns flush).
- Tests: `prometheustext_test.go`, `localcopy_test.go`, `ffmpeg_test.go`,
  `failedjobs_test.go`, `commands_test.go`.

## Deviations to record (append to port/packages/core/deviations.md)

- `QueueHeartbeatJob`: durable (the literal rule — it declares `$tries`).
- The spatie health results and the `health:check` schedule entry: parked.
- `FfmpegTemporaryFiles`: parked (no ffmpeg provider in Go).
- The `Injectable` trait (deprecated): skipped.
- The model-fields conditional registration: skipped (bootstrap wiring).
- The container bindings: exported Go services, no contracts interface.
- The monolog processor → the framework's logging.