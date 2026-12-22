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

## 12. The csp-reports:prune artisan command is not ported

- **PHP** — the `csp-reports:prune` artisan command deletes reports not seen
  for N days.
- **Go** — the command is not ported yet; the service function it calls
  (`core.PruneCspReports`) is proved directly in the tests.
- **Why** — the artisan command layer ports in a later task; the service
  function is the command's body and is proved here.