# Review: api-go/core (task 101099)

Review of the core port against `port/packages/core/inventory.md`, route by
route, then the tables, JSON shapes, middleware, commands, observability,
morph registry, BaseRepository, contracts, tests and deviations.md.

## Route-by-route comparison

The PHP routes (`api/packages/core/src/routes.php`) and their Go
counterparts (`api-go/core/routes.go`, registered on the API group through
`app.API`):

| PHP route | PHP middleware | Go route | Go middleware | Verdict |
|---|---|---|---|---|
| GET `api/core/packages` | `auth:api` (+global) | GET `/api/core/packages` | `passport.Auth` (+global) | matches |
| GET `api/core/health-check` | none (public) | GET `/api/core/health-check` | none (+global) | matches |
| POST `api/csp-report` | `throttle:60,1` (public) | POST `/api/csp-report` | `middleware.ThrottlePerMinute(60)` (public) | matches — the framework's `ThrottlePerMinute(60)` is 60 requests per minute, the `throttle:60,1` counterpart |
| GET `api/admin/csp-reports` | `auth:api` (+global) | GET `/api/admin/csp-reports` | `passport.Auth` (+global); the `hasRole('admin')` check of `CspReportListRequest::authorize` runs in the handler before the rules, keeping the PHP 403-before-422 order | matches |
| GET `up` | none | not registered | the framework kernel answers `/up` (`Options.Health`) before the handler pipeline | matches — the recorded decision (deviations.md #8, tenancy deviations #6) |

`GET /metrics` is the tenancy package's route (not yet ported); core owns the
`MetricsRegistry` it renders (deviations.md #22).

## Tables

- `users`: `api-go/models/user.go` carries every PHP column — first_name,
  last_name, email (nullable), phone, password, is_active (db default),
  remember_token, password_reset_token, email_verified_at, path_avatar,
  gender, age, country, city, street, postcode, created_at/updated_at,
  current_timezone (db default 'UTC'), onboarding_completed — plus the
  soft-delete column and the `roles` morph-to-many relation. The PHP
  accessors (name, email_verified, avatar_url) are methods
  (`FullName`, `EmailVerified`, `AvatarURL`); their JSON exposure is the
  consuming resources' job (deviations.md).
- `user_settings`: `core/migrations` creates it with the PHP columns
  (user_id FK cascade, key, value nullable, PK(key,user_id)).
- `csp_reports`: the migration matches the PHP one (directive, blocked_host,
  document_path, count default 0, first_seen_at, last_seen_at, the unique
  triple); the `CspReport` model has `$timestamps = false`'s shape — no
  created_at/updated_at.
- The permission tables (permissions, roles, model_has_permissions,
  model_has_roles, role_has_permissions) come from the permissions package's
  migrations; core declares the two seeded permissions
  (`access dashboard`, `user manage`) with `permissions.Define` and the
  RoleTableSeeder counterpart creates the student/tutor/admin roles.

## JSON shapes

- CSP report rows: id, directive, blocked_host, document_path, count,
  first_seen_at, last_seen_at — the model's json tags match the PHP resource.
- Health check: db_status, redis_status, cpu_usage, disk
  (free_space, total_space, used_space, percentage_usage, status) — the PHP
  `HealthCheckService::getHealthData` keys, including the failure messages
  ("Connection failed: …", "Failed to get CPU usage: …",
  "Failed to get disk space: …").
- The packages map: `compat.OK(PackageVersions(), "")` — the
  name → version map `CoreController::packages` builds (deviations.md #11
  records the registry-for-composer difference).
- The compat envelopes (`compat.OK`, `compat.Error`, `compat.Paginated`) are
  the `UlamsBaseController` counterparts (deviations.md #7); the
  `__('CSP reports retrieved successfully')` message is the key itself, as
  in PHP (no translation entry).

## Middleware

All five PHP global middleware have Go counterparts in `core/middleware.go`,
registered in `core.Register`'s `app.Middleware` callback in the PHP order
(prepend RequestId and EnforceTrustedOrigin ahead of the framework defaults,
append SetTimezoneForUser, ProtectJsonResponses and Idempotency; the
RouteMatched-attached Idempotency becomes a global append — deviations.md
#20):

- RequestId: echoes a valid id, replaces an invalid or missing one with a
  ULID.
- EnforceTrustedOrigin: the origin matrix (own apps + trusted origins,
  content origins never trusted, the localhost rule outside production,
  `Origin: null` refused, Sec-Fetch-Site fallback, the exempt route list,
  the `ORIGIN_CHECK` switch-off).
- SetTimezoneForUser: saves `current_timezone` from the
  Current-Timezone header; skips `up` and `metrics`.
- ProtectJsonResponses: CORP `same-origin` + nosniff on JSON; files keep
  their policy.
- Idempotency: replay with `Idempotent-Replayed: true`, body mismatch 422
  `idempotency_mismatch`, concurrent duplicate 409 `idempotency_in_progress`,
  the not-stored statuses (401/403/429), the 1 MB cap, upload content
  hashing, and the tenant-scoped cache key (deviations.md #28). The status
  codes match the PHP middleware exactly (mismatch 422, in-progress 409).

## Commands and schedule

- `csp-reports:prune`: registered, scheduled `DailyAt("03:20")`, the
  `--days` flag, the retention default 30 (`CSP_REPORT_RETENTION_DAYS`), and
  the per-tenant visit through `tenancy.Each` (deviations.md #12).
- `ulams:heartbeat`: registered, scheduled `EveryMinute()`, beats the
  scheduler heartbeat and dispatches `QueueHeartbeatJob`.
- `QueueHeartbeatJob` is durable: `queue.Options{Tries: 1, Timeout: 30s}`
  and the `tenancy.Bind` middleware (deviations.md #13 records the
  durable/in-process classification per the literal `$tries` rule).
- The `health:check` schedule entry is parked (deviations.md #14).

## Observability

MetricsRegistry (register/collect/render, failed collectors tolerated),
CoreMetrics (queue sizes/ages, failed jobs, heartbeats, pg connections),
Heartbeat (beat/age in cache), PrometheusText (render, escaping, special
floats), Propagation (X-Request-Id outbound headers) and the ContextProcessor
(the framework's logging carries the fields — deviations.md #18) are all in
`core/observability.go`. The spatie health results are parked
(deviations.md #14).

## Morph registry

`core/morph.go` carries the alias rules (lower-case word pattern, no reuse
across classes, re-registering the same pair allowed, duplicate guard), the
user alias (`User = "user"`, registered and enforced in `Register`),
canonicalise-on-write (`Canonical`) and resolve-on-read (`ClassOf`,
`AliasOf`, `AliasOrClass`), and the query canonicalisation (`QueryValue`,
the MorphTypeBuilder counterpart). The PHP MorphType cast, MorphTypeBuilder
and MorphToAlias behaviours are proven by the morph tests
(TestTheDatabaseStoresTheAliasWhileQueriesKeepUsingClassNames,
TestTheRelationResolvesTheStoredAliasInBothDirections).

## BaseRepository

`core/repository.go` carries every method the inventory names:
GetFieldsSearchable, MakeModel, Paginate, AllQuery, ApplyPagination(+Dto),
All, AllPaginated, AllWithOrder, AllInUserContext(+Query), AllIn, Create,
CreateAsUser, CreateUsingModel, SearchByCriteria,
QueryWithAppliedCriteria, ApplyCriteria, Remove, GetEmptyColumns, Find,
Update, UpdateUsingDto, UpdateAsUser, Delete, DeleteAsUser, Patch,
DeleteWhere, Count, CountByCriteria, LikeParam. The criteria system
(criteria.go), the DTOs (dtos.go) and the SchemaColumns memo
(schema_columns.go, flushed at registration — deviations.md #19) are in
place.

## Contracts

`port/CONTRACTS.md` carries the exceptions row for `app/core` (it imports
`app/models` for the BaseRepository's user context). The `contracts.Users`
interface is untouched (no change under `api-go/contracts`).

## Tests

The PHP suite has 136 test methods in 21 files (the inventory's 140 counts
BaseRepositoryTest at 41; the file carries 37). The Go suite has 156 test
functions in `api-go/core`. Every PHP method maps to a Go test or a recorded
deviation:

- CoreControllerTest (2) → TestPackages, TestSetTimezoneForUsers.
- CriteriaApiTest (8) → the eight Test*Criterion/TestPagination/TestPeriodDto
  tests over the ExampleEntity fixture (deviations.md #26, #27).
- HealthCheckTest (1) → TestHealthCheck.
- BasicEnumTest (3) → TestStatusEnum, TestUserRole, and testStatus →
  TestStatusResource (added by this review — the port was intended but
  missing; see below).
- BaseControllerTest (7) → the compat envelope tests (deviations.md #25).
- BaseRepositoryTest (37) → the 37 TestBaseRepository* tests.
- CspReportTest (12) → the twelve collector tests.
- EnforceTrustedOriginTest (11) → the eleven origin tests.
- EventStreamTest (5) → the five SSE tests.
- FailedJobsTest (2) → the two queue-config/uuid tests (deviations.md #23).
- FfmpegTemporaryFilesTest (1) → TestCleanupDoesNotThrowWhenTheFfmpegProviderIsMissing
  (deviations.md #15).
- IdempotencyTest (8) → the eight idempotency tests, plus
  TestIdempotencyKeysAreScopedPerTenant for the tenant scoping.
- LocalCopyTest (7) → the seven local-copy tests, including
  testAMissingLocalFileThrows → TestAMissingLocalFileThrows (added by this
  review — see below).
- MorphMapTest (10) → the ten morph tests.
- PrometheusTextTest (2), ProtectJsonResponsesTest (2), RequestIdTest (2),
  RoleTableSeederTest (2) → all ported.
- RuntimeDependenciesTest (2) → the import-boundary tests
  (deviations.md #24).
- UlamsMigrationTest (2) → TestCreate, TestDuplicateTable in
  `core/migrations/ulams_test.go`.
- SafeHttpTest (10) → the ten SSRF tests.

Two-tenant isolation: TestHealthCheckAndPackagesAnswerPerTenant,
TestCspReportsAreInvisibleAcrossTenants, TestSeedRolesIsIsolatedPerTenant,
TestBaseRepositoryTwoTenantIsolation and
TestIdempotencyKeysAreScopedPerTenant cover the core endpoints (packages,
health-check, csp-reports, the repository and the idempotency keys).

## What the review found and fixed

1. `BasicEnumTest::testStatus` (the `Status` JsonResource,
   `src/Http/Resources/Status.php`) had no Go counterpart even though
   `enums_test.go` said it "is ported with the handlers". Fixed: added
   `core.StatusResource` (the `{"status": …}` envelope, withoutWrapping) to
   `handlers.go` and `TestStatusResource` to `handlers_test.go`.
2. `LocalCopyTest::testAMissingLocalFileThrows` (a missing object on a local
   disk) had no Go test — only the S3 missing-object test existed. Fixed:
   added `TestAMissingLocalFileThrows` to `localcopy_test.go`.
3. `TestIdempotencyKeysAreScopedPerUserAndRoute` (middleware_test.go) called
   `setupTenant` twice for the same tenant; the second call rotates the
   Passport key pair, so the first user's token no longer verified and the
   request answered 401. Fixed: the second user is created and issued a token
   against the tenant the first `setupTenant` returned, keeping one key pair.
4. `TestIdempotencyKeysAreScopedPerTenant` (middleware_test.go) sent tenant
   B's token through `postJSON`, which hardcodes host A, so it was verified
   against tenant A's key and answered 401. Fixed: the second request is
   built with `apiRequest` against `tenancytest.HostB`, carrying tenant B's
   token — which is also what the test's tenant-scoping claim needs.
5. `TestTheCollectorIsRateLimitedPerIP` (handlers_test.go) passed alone but
   failed under full-suite load: the framework's throttle is a token bucket
   that gives one attempt back per second, so a burst slower than the refill
   let all 62 requests through. Fixed: the test freezes the client's clock
   (`client.Freeze()`) so the bucket is deterministic and the 60-then-429
   assertion holds under any load (deviations.md #30).

The gate (`port/gates/go.sh`) builds, vets and tests every package; items 3–5
were the three failures it reported and they are fixed. The previous
attempt's working-tree changes (the exported `IdempotencyTTL`, the TrustHosts
wildcard replacement, the CONTRACTS.md exceptions row, deviations #28–29 and
the new middleware_test.go/repository_test.go) are complete and consistent.

## deviations.md

`port/packages/core/deviations.md` exists with 30 entries in the PHP / Go /
Why format. It records every deliberate difference found by this review,
including the durable/in-process classification of QueueHeartbeatJob (#13),
the middleware order and the RouteMatched replacement (#20), the parked
spatie health results (#14), the per-tenant command visits (#12), the
idempotency path scoping on a tenant cache (#28), the TrustHosts wildcard
(#29) and the token-bucket throttle with the frozen-clock test (#30). It is
complete.

REVIEW-COMPLETE