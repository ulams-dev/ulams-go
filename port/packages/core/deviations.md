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