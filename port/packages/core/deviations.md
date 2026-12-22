# Deviations: api-go/core

The core package ports the shared machinery every package repository builds
on: the query DTOs (`api/packages/core/src/Dtos`), the criteria system
(`src/Repositories/Criteria`), the repository contracts
(`src/Repositories/Contracts`) and the Activationable trait
(`src/Repositories/Traits`). The entries below are the deliberate
differences between the PHP code and the Go port. Later tasks append to this
file.

## 1. Carbon becomes time.Time

- **PHP** — `PeriodDto` and `PeriodCriterion` hold Carbon instances; the
  constructors call `startOfDay()`/`endOfDay()` on them, and the PHP
  application's timezone is UTC (`api/config/app.php`).
- **Go** — the port holds `time.Time` values (`core.PeriodDto`,
  `core.NewPeriodCriterion`). The framework has no Carbon and no date
  mutation library; `startOfDay`/`endOfDay` in `dtos.go` reproduce the two
  Carbon calls the ported code uses, in the value's own location, and
  `parsePeriodTime` parses the layouts Carbon's constructor accepts (a bare
  date, a datetime, RFC 3339) in UTC.
- **Why** — Carbon has no Go counterpart (port/LARAVEL-GO-NOTES.md). One
  deliberate behaviour difference: the PHP `Carbon` constructor throws on an
  unparseable value, which surfaces as a 500; the Go
  `PeriodFromRequest` keeps the boundary nil instead, so a malformed
  `from`/`to` parameter filters nothing rather than erroring.

## 2. The abstract Criterion class becomes a Go interface

- **PHP** — `Ulams\Core\Repositories\Criteria\Criterion` is an abstract
  class; every criterion extends it and overrides `apply(Builder $query)`.
  The domain criteria (`FileTagCriterion`, `FileTypeCriterion`) extend the
  primitives (`EqualCriterion`, `InCriterion`) and default their column.
- **Go** — `core.Criterion[T any]` is an interface with one method,
  `Apply(*model.Builder[T]) *model.Builder[T]`; each criterion is a concrete
  type (`core.EqualCriterion[T]`, `core.PeriodCriterion[T]`, …) and the
  domain criteria embed the primitive the way the PHP classes extend it
  (`FileTagCriterion` embeds `EqualCriterion[T]`, defaulting the column to
  `file_tag`).
- **Why** — Go has no inheritance; an interface with per-criterion types is
  the native way to express "a criterion applies a where clause". The
  generic parameter `T` names the model type the query runs against, the
  way the PHP builder is typed by the repository's model. Two smaller
  consequences: `ModelCriterion` takes the primary key value the caller
  reads off the model (the framework has no universal model interface that
  exposes the key, where PHP calls `$value->getKey()`), and
  `UserCriterion`/`UserableRepositoryContract` take the app's
  `models.User` whose `ID` field carries the key, where PHP takes any
  `Authenticatable`.

## 3. The paginate.default.limit config key becomes a constant

- **PHP** — `PaginationDto::instantiateFromRequest` reads
  `config('paginate.default.limit', 10)` (and `config('paginate.default.limit',
  0)` for the skip fallback). No `config/paginate.php` exists anywhere under
  `api/`, so the inline fallback always applies: 10 for the limit.
- **Go** — `core.DefaultLimit = 10`, a constant in `dtos.go`. The
  framework's config package (`go.laravel.com/config`) is a typed struct
  built from environment variables; it has no generic
  `config('dotted.key', default)` lookup, and no environment variable feeds
  this value.
- **Why** — the PHP key resolves to its inline fallback in every deployment
  of this application, so a constant is the faithful counterpart. The
  packages' own `PageDto` keeps its own fallback (15) the same way.

## 4. The repository and DTO contracts are core-internal interfaces

- **PHP** — `Repositories\Contracts\BaseRepositoryContract`,
  `UserableRepositoryContract`, `ActivationContract` and the `Dtos\Contracts`
  interfaces live in the core package itself; every package's repositories
  and DTOs implement them by importing `Ulams\Core`.
- **Go** — the contracts are interfaces in `api-go/core`
  (`repository_contracts.go`, `dtos.go`), generic over the model type
  `[T any]`; the ported packages reach them by importing `app/core`, the
  CONTRACTS.md exceptions row added by task 101001. They are not
  `api-go/contracts` entries.
- **Why** — the PHP contracts are core-internal too; the Go port keeps that
  boundary. The generic parameter replaces PHP's untyped Eloquent models:
  the PHP `BaseRepository` is generic over the model it returns, and the Go
  contract is generic over `T` the same way. Every method that touches the
  database takes `context.Context` first so the tenant's database flows
  through; the pure builder methods (`AllQuery`, `ApplyCriteria`,
  `QueryWithAppliedCriteria`, `ApplyPaginationDto`,
  `AllInUserContextQuery`, `GetFieldsSearchable`) take no context, the way
  the PHP methods take no connection.

## 5. WhereNotInOrIsNullCriterion compares with nil for the null leg

- **PHP** — the criterion groups `orWhereNotIn($key, $values)` and
  `orWhereNull($key)`.
- **Go** — the framework's query builder has no `OrWhereNull`; the port
  writes `OrWhere(col, "=", nil)`, which the builder translates to `IS NULL`
  (`go.laravel.com/db` read path).
- **Why** — the native way to express the same SQL with the builder the
  framework provides.

## 6. The Swagger annotations are not ported

- **PHP** — `HealthCheckSwagger.php` and `CspReportControllerSwagger.php`,
  and the `@OA` annotations on `CoreController::packages`, carry the OpenAPI
  annotations for the core endpoints.
- **Go** — the port has no OpenAPI layer yet, so the handlers carry no
  annotations. The operationIds are recorded here for a future OpenAPI task:
  `core.packages.get` (GET /api/core/packages), `csp-report.post` (POST
  /api/csp-report), `admin.csp-reports.get` (GET /api/admin/csp-reports) and
  `health-check.get` (the health check).
- **Why** — the port has no OpenAPI layer to attach the annotations to (the
  tags precedent). Recording the operationIds keeps them available when that
  task lands.

## 7. UlamsBaseController becomes the compat envelopes

- **PHP** — the core controllers extend `UlamsBaseController`, which wraps
  every answer in the API's success and error envelope.
- **Go** — the handlers answer through the compat envelopes (`compat.OK`,
  `compat.Error`, `compat.Paginated`); the base controller has no
  counterpart.
- **Why** — the compat package is the port's counterpart of the base
  controller's envelope; the parity is verified by the compat tests and the
  handler tests here.

## 8. LivenessController becomes the framework's /up

- **PHP** — `LivenessController` answers the liveness probe.
- **Go** — the framework's health endpoint (`Options.Health = "/up"`) answers
  it; the port registers no liveness controller.
- **Why** — the framework answers GET /up with 200 on any host before
  middleware runs, which is the liveness probe's job.

## 9. Guzzle becomes net/http

- **PHP** — `Http/SafeHttp.php` builds its outbound requests with
  `GuzzleHttp\Client`.
- **Go** — the port uses `net/http`, the standard library; no new dependency.
- **Why** — net/http is the native HTTP client and covers the guard's needs;
  the port avoids adding a Guzzle-like dependency.

## 10. The redis probe's Go counterpart

- **PHP** — the health check probes redis and lets a failure surface as an
  error in the answer.
- **Go** — the port probes redis with `redis.From(ctx).Ping(ctx).Result()`,
  bounded by a 5-second context timeout (`redisProbeTimeout`) and a recover,
  so an unreachable redis degrades the answer (`Connection failed: ...`)
  instead of blocking the request.
- **Why** — the Go redis client's pool retries dials until the context's
  deadline; without the bound a health check against an unreachable redis
  blocks for the pool's full retry window (over 30s in tests). The bound keeps
  the health check answering.

## 11. The packages registry becomes a package registry, not composer's InstalledVersions

- **PHP** — `CoreController::packages` fills the list from composer's
  `InstalledVersions` and the vendored `packages/versions.json` manifest.
- **Go** — the Go binary has no composer, so the core package records its own
  entry (`RegisterPackage(PackageName, PackageVersion)`) and later ported
  packages add theirs the same way.
- **Why** — the Go binary has no composer InstalledVersions; the package
  registry is the native counterpart.

## 12. The core artisan commands run once per process and visit every tenant

- **PHP** — `csp-reports:prune` and `ulams:heartbeat` run inside each
  domain's scheduler loop, so Laravel schedules them once per tenant and each
  run touches that tenant's database and cache.
- **Go** — the Go API is one long-lived process with one scheduler
  (`port/LARAVEL-GO-NOTES.md`). `PruneCspReportsCommand` visits every active
  tenant itself with `tenancy.Each` and sums the deleted rows;
  `HeartbeatCommand` beats the scheduler heartbeat and dispatches
  `QueueHeartbeatJob` once, so the heartbeat it proves (the scheduler and the
  queue worker pool) is process-level.
- **Why** — there is one scheduler process, not one per domain. `tenancy.Each`
  is the established precedent (`permissions:sync`) for a command that must
  act on every tenant. The `csp_reports` rows and the heartbeat cache are
  per-tenant, so visiting every tenant reproduces the PHP per-domain runs.

## 13. QueueHeartbeatJob is a durable job

- **PHP** — `QueueHeartbeatJob` declares `$tries = 1` and `$timeout = 30`; the
  scheduler's `ulams:heartbeat` command dispatches it every minute.
- **Go** — `core.QueueHeartbeatJob` is registered as a queued job
  (`app.Jobs`) with `queue.Options{Tries: 1, Timeout: 30s}` and the
  `tenancy.Bind` middleware, so the tenant id travels in the job and a
  dispatch without a tenant (the scheduler's) runs on the platform.
- **Why** — the durable-or-in-process rule (port/LARAVEL-GO-NOTES.md section
  7) makes anything that declares `tries` always durable; `$tries = 1` is a
  literal `tries`, so the job is durable. It is a queued job, not an in-process
  dispatch.

## 14. The spatie health results and the health:check schedule entry are parked

- **PHP** — `CoreMetrics` adds the spatie/laravel-health results
  (`ResultStore::latestResults()`) to the scrape, and the provider schedules
  `health:check` every minute.
- **Go** — both are parked: `CollectCoreMetrics` does not add the health
  results, and the `health:check` schedule entry is not registered.
- **Why** — spatie/laravel-health has no maintained Go counterpart and the
  health package is not ported yet. The rest of the core collector (queue
  sizes and ages, failed jobs, heartbeats, database connections) ports now;
  the health results join when the health package lands.

## 15. FfmpegTemporaryFiles is parked

- **PHP** — `FfmpegTemporaryFiles::clean()` calls
  `Ffmpeg::cleanupTemporaryFiles()` in `finally` blocks and swallows the
  errors, because the provider may not be registered.
- **Go** — `core.CleanFfmpegTemporaryFiles()` is a no-op; the cleanup sites
  call it and it does nothing.
- **Why** — `protone-media/laravel-ffmpeg` has no Go counterpart, so there is
  no ffmpeg provider and no temporary folders to clean. The function stays as
  the no-op the cleanup sites call, and the PHP's `Log::warning` on a failing
  cleanup has nothing to report.

## 16. The Injectable trait and the model-fields conditional registration are skipped

- **PHP** — `Providers/Injectable.php` is a deprecated trait; the provider
  conditionally registers model fields behind `class_exists`
  (`UlamsServiceProvider.php` lines 51–53).
- **Go** — both are skipped: the trait has no counterpart, and the model-fields
  registration is a bootstrap wiring concern the core `Register` does not
  carry.
- **Why** — the trait is deprecated and unused by the ported code; the
  conditional model-fields registration belongs to the application bootstrap,
  not the package's `Register`.

## 17. The container bindings are exported Go services

- **PHP** — `UlamsServiceProvider::register` binds
  `HealthCheckServiceContract` and `CspReportServiceContract` (and the
  `MetricsRegistry` singleton) in the container.
- **Go** — the services are exported package-level types and functions
  (`core.HealthCheckService`, `core.PruneCspReports`, …) and the metrics
  registry is registered as a service value (`app.Services(registry)`, read
  with `core.MetricsFrom`). No `api-go/contracts` interface is added.
- **Why** — the Go services are reached by importing `app/core` (the
  CONTRACTS.md exceptions row), the way the other core services are; no other
  package needs a contracts interface for them yet.

## 18. The monolog ContextProcessor becomes the framework's logging

- **PHP** — `Observability/ContextProcessor.php` is a monolog processor that
  adds `request_id`, `tenant`, `host`, `route` and `user_id` to every log
  line.
- **Go** — there is no separate processor: the framework's logging carries the
  request id (the `RequestId` middleware puts it in the log context) and the
  tenant slug (the tenancy middleware), so the fields land on the log lines
  through `log/slog` context values.
- **Why** — the framework's structured logging (port/LARAVEL-GO-NOTES.md
  section 8) already binds the request and tenant to the context every log
  call carries; a monolog-style processor has nothing left to add.

## 19. The SchemaColumns memo flush happens at registration

- **PHP** — the provider listens for `MigrationsEnded` and `SchemaLoaded` and
  flushes the `SchemaColumns` memo, so a schema change in the process does not
  leave a stale column listing.
- **Go** — `core.Register` calls `SchemaColumnsFlush()` at registration
  instead of wiring an event listener.
- **Why** — the Go framework has no migration events and the migrator has no
  completion hook. A process that migrates in place (the test harness) or
  restarts never reads a stale listing, because the memo is cleared when the
  package registers. The listener is in-process (a memo-cache clear), so this
  is the faithful counterpart.

## 20. The global middleware order and the RouteMatched listener

- **PHP** — `UlamsServiceProvider::boot` prepends `EnforceTrustedOrigin` and
  `RequestId`, pushes `SetTimezoneForUser` and `ProtectJsonResponses`, and
  attaches `Idempotency` on the `RouteMatched` event.
- **Go** — `RequestId` and `EnforceTrustedOrigin` are prepended ahead of the
  framework defaults, and `SetTimezoneForUser`, `ProtectJsonResponses` and
  `Idempotency` are appended after them on the global stack. The `RouteMatched`
  listener that attaches `Idempotency` in PHP is replaced by the
  registration-time attachment.
- **Why** — the Go global middleware stack is the counterpart of the PHP
  middleware pipeline; prepend/keep the PHP order. The `RouteMatched` listener
  is in-process routing bookkeeping, replaced by attaching `Idempotency` when
  the package registers.

## 21. LocalCopy becomes a generic function over the tenant's disk

- **PHP** — `LocalCopy::with($disk, $path, $callback, $extension)` hands a
  local file path to a path-only library; it detects a local disk with the
  `LocalFilesystemAdapter` check and streams a non-local object to a temp file
  removed in `finally`.
- **Go** — `core.LocalCopy[T any]` is a generic function that takes the disk
  from `tenancy.Disk(ctx)` (the tenant's S3 bucket or local directory);
  `core.LocalCopyOnDisk` takes an explicit disk. The local detection asks the
  disk for a path and reads the `errors.ErrUnsupported` answer of a non-local
  disk. A non-local object is streamed to a temp file removed after the
  callback, also when it errors.
- **Why** — Go has no PHP-style optional `$disk` argument, so the disk comes
  from the tenant context (the port's rule: always use the context for
  storage). The generic parameter replaces the PHP callback's untyped return.
  One smaller difference: the PHP distinguishes a null extension (derive from
  the object) from an empty one (none); the Go port treats an empty string as
  "derive".

## 22. GET /metrics is the tenancy package's route

- **PHP** — the metrics endpoint is served by the application; the core
  provider fills the `MetricsRegistry` singleton the controller renders.
- **Go** — the core package installs the registry as a service
  (`app.Services(registry)`, read with `core.MetricsFrom`); the `GET /metrics`
  route is the tenancy package's, not yet ported. The tenancy task renders the
  registry this package installs — it imports `app/core` (the CONTRACTS.md
  exceptions row from task 101001) or consumes a contracts interface.
- **Why** — the route lives with tenancy (the metrics are per-tenant); the
  core package owns the registry and the collectors, tenancy owns the route.

## 23. The failed-jobs test asserts the framework's UUID job id

- **PHP** — `FailedJobsTest` asserts the app `config/queue.php` uses the
  `database-uuids` failer (`failed_jobs.uuid` is NOT NULL) and that a failed
  job is recorded under its uuid.
- **Go** — the framework's queue config records failed jobs in the
  `failed_jobs` table on the default database, and assigns every job a UUIDv7
  (`queue.NewID`) stored in the `job_id` column. The ported test asserts the
  config (table `failed_jobs`, not discarded, default connection) and that a
  job that fails for good is recorded under its UUID `job_id`.
- **Why** — the Go framework has no `database-uuids` failer switch; the
  `job_id` column is the counterpart of the PHP `uuid` column, and the
  UUIDv7 the framework assigns is the counterpart of the PHP `Str::uuid()`.

## 24. RuntimeDependenciesTest becomes an import-boundary test

- **PHP** — the test runs `scripts/check-runtime-deps.php`, a guard that
  walks the runtime sources and fails when one calls `Model::factory()`,
  references Mockery or reaches outside the allowed package set; the test
  asserts the guard exits 0 on the repository and exits 1 with the offending
  `file:line` findings on a planted bad file.
- **Go** — the guard is an import-boundary test
  (`api-go/core/imports_test.go`): every non-test source file under
  `api-go/core` imports only the framework (`go.laravel.com`), the standard
  library, `app/compat`, `app/tenancy`, `app/passport`, `app/permissions`,
  `app/contracts`, `app/models` and core's own subpackages (`app/core/...`,
  which count as the package itself — `package.go` imports
  `app/core/migrations`). The planted-bad-file test writes a file importing
  `app/tests` and `app/bootstrap` beside an allowed `context` and asserts the
  scanner flags exactly the two offending imports and leaves the allowed one
  alone.
- **Why** — Go's import graph is the dependency boundary the PHP guard
  emulates with call/reference scans; the allowed set is the port's, and
  core's subpackages belong to the package. The `app/` check precedes
  `build.IsStandardImportPath` because a dotless first segment reads as
  standard to it.

## 25. BaseControllerTest asserts the compat envelopes and the core handlers

- **PHP** — the test drives a test controller calling
  `UlamsBaseController::sendResponse`, `sendError`, `sendSuccess`,
  `sendResponseForResource` and `sendResponseWithMeta`: `sendResponse`
  carries the data at any status with `success` derived from the 2xx range,
  `sendResponseForResource` answers 201 for a recently created model, and
  the user resource appends `avatar_url` and `email_verified` through
  `$appends`.
- **Go** — there is no `UlamsBaseController` type; the envelopes are the
  compat helpers (task 101005), so the ported test pins `compat.OK`
  (success true, data, 2xx use), `compat.Error` (success false, no data,
  non-2xx use) and `compat.Paginated` (the sendResponseWithMeta shape) and
  proves the envelope reaches the wire through the core health-check
  handler. The 201-on-create is signalled through `compat.StatusCreated`,
  which the creating handler sets. The Go `models.User` serializes the
  columns; `avatar_url` and `email_verified` are methods (`AvatarURL`,
  `EmailVerified`), not serialized keys.
- **Why** — the PHP `sendResponse` carries data at any status; the Go port
  splits that into OK/Error and no ported handler answers data at a
  non-2xx, so the 400-with-data case has no Go counterpart to assert.

## 26. The ExampleEntity mock's gt_created_at double-read is kept

- **PHP** — `ExampleEntitySearchDto` builds the date criterion with
  `$request->get($request->get('gt_created_at'))`: the value is looked up as
  a parameter name, the lookup answers null and `Carbon(null)` is now, so
  the criterion's value is the current time whatever the parameter carries.
  `CriteriaApiTest::testDateCriterion` passes because the five entities
  created five days ahead match `created_at > now`.
- **Go** — the fixture keeps the quirk: the criterion's value is
  `date.Now(r)` whatever the parameter carries.
- **Why** — fixing the double-read would break the PHP test's data and
  assertion: rows created at the parameter's own date would no longer match
  `>`. The port reproduces the behaviour the test proves, quirk included.

## 27. The ExampleEntity mock becomes test fixtures in the core package

- **PHP** — the mock is a package (`tests/Mocks/ExampleEntity`) with a
  service provider, routes, controller, DTOs, repository, service,
  migration and factory; the test case registers the provider and runs the
  migration in `getEnvironmentSetUp`.
- **Go** — the mock is test fixtures in
  `api-go/core/criteria_api_test.go`: the model, the table created on the
  tenant database by the test setup (mirroring `getEnvironmentSetUp`), the
  repository over `core.BaseRepository`, the service, the search criteria
  and the two handlers, registered on the test app through a `laraveltest`
  option. The fixture's paginate reads the first page; the PHP resolves the
  page from the request, but the tests never page past the first.
- **Why** — the test-only package's migrations are not part of the tenant
  provisioning (`tenancytest` uses the bootstrap migrations), so the
  fixture creates the table itself, the way the PHP test case does.

## 28. The Idempotency cache key is scoped by path on a tenant cache

- **PHP** — `Idempotency` is attached on the `RouteMatched` event, so it runs
  after routing and scopes its cache key by the matched route's URI, the
  host, the user, the method and the `Idempotency-Key`.
- **Go** — `Idempotency` is a global middleware, so it runs before routing
  and has no matched route. It scopes the key by the request path
  (`r.URL.Path`), the host, the user, the method and the key
  (`idempotencyBase`), and stores the response on the tenant-scoped cache
  (`tenancy.Cache(ctx)`) so a key never replays across tenants.
- **Why** — the global stack is the counterpart of the PHP pipeline and the
  Go middleware cannot see the matched route, so the path stands in for the
  route URI. The tenant-scoped cache is the port's rule (the context carries
  the tenant's cache), and it is the faithful counterpart of the PHP key's
  host component: two tenants on different hosts never share a key.

## 29. The framework's TrustHosts is replaced with a wildcard

- **PHP** — the application carries no `TrustHosts` middleware; the tenancy
  `Identify` middleware resolves the tenant from the request host, and an
  unknown host is not rejected by a host check.
- **Go** — the framework adds `middleware.TrustHosts{}` to the global stack
  by default, which in production trusts only `APP_URL`'s host and its
  subdomains and answers `400 Bad Request` for every other host. The core
  package replaces it with `middleware.TrustHosts{Hosts: []string{"*"}}`
  (`core.Register`'s `app.Middleware` callback), so every host is trusted
  the way PHP trusts every host.
- **Why** — this is a multi-tenant application that serves a dynamic set of
  tenant hosts (the tenant table's hosts, `*.localhost` in development), so
  a host check that trusts only `APP_URL` would reject tenant requests in
  production. The wildcard matches the PHP behaviour; the tenancy `Identify`
  middleware remains the authority on which host reaches which tenant.

## 30. The collector's throttle is the framework's token bucket, not PHP's fixed window

- **PHP** — the CSP collector's route carries `throttle:60,1`, Laravel's
  fixed-window rate limiter: 60 requests per one-minute window, the window
  resetting at its boundary. `CspReportTest::test_the_collector_is_rate_limited_per_ip`
  sends 62 requests and asserts 60 answers 204 and the last answers 429,
  deterministically whatever the wall clock does.
- **Go** — the port registers the route with the framework's
  `middleware.ThrottlePerMinute(60)`, a token bucket: a capacity of 60 that
  gives one attempt back per second. A fast burst drains the bucket and is
  refused over the limit, but a burst slower than the refill lets every
  request through. The ported test freezes the test client's clock
  (`client.Freeze()`) so the bucket cannot refill mid-burst and asserts the
  same 60-then-429 the PHP fixed window gives.
- **Why** — the framework's throttle middleware is a token bucket and has no
  fixed-window counterpart; the token bucket is the native rate limiter and
  caps the collector at 60 per minute the same way. The clock freeze removes
  the wall-clock nondeterminism the steady refill would otherwise bring into
  the test, so the ported assertion is as deterministic as the PHP one.