# Inventory: api/packages/core

All paths relative to `api/packages/core`. Line counts from the package file listing (7,319 total; ≈4,285 src+database, ≈3,034 tests, 140 test methods in 21 test files).

## Summary

The core package is the foundation every other ULAMS package builds on. It owns the `users` table and `User` model, the Passport `api` auth guard, the Spatie roles/permissions tables and the seeded `student`/`tutor`/`admin` roles, and the `user_settings` and `csp_reports` tables. It provides the shared framework classes that all ~70 other packages extend or call: `UlamsBaseController` (envelope responses), `BaseRepository` plus the criteria/DTO system, the `MorphMap` polymorphic-alias registry with its `MorphType` cast, `SafeHttp` (SSRF-guarded Guzzle client), `EventStream` (SSE), `LocalCopy` (S3-to-tempfile helper) and `SchemaColumns` (memoised column listings). It also registers the global HTTP middleware (trusted-origin check, idempotency keys, request ids, JSON response protection, per-user timezone), the observability stack (Prometheus `MetricsRegistry`/`CoreMetrics`, scheduler/queue heartbeats, health-check service, CSP violation report collector) and the artisan commands `csp-reports:prune` and `ulams:heartbeat` with their schedule. There is no composer.json in the package (vendored source); dependencies come from `api/composer.json`.

## Routes

Registered in `src/routes.php` (loaded by `UlamsServiceProvider::boot`, `loadRoutesFrom`). Global middleware from `UlamsServiceProvider::boot` applies to every request: `RequestId` (prepend), `EnforceTrustedOrigin` (prepend), `SetTimezoneForUserMiddleware` (push), `ProtectJsonResponses` (push), and `Idempotency` attached to every route on `RouteMatched` (line 65).

| Method | Path | Controller@method | Middleware | Permission or policy checked |
|---|---|---|---|---|
| GET | api/core/packages | CoreController@packages | auth:api (+global) | none beyond authentication |
| GET | api/core/health-check | HealthCheckController@healthCheck | none (public) | none |
| POST | api/csp-report | CspReportController@store | throttle:60,1 (public) | none |
| GET | api/admin/csp-reports | CspReportController@index | auth:api (+global) | `hasRole('admin')` in `CspReportListRequest::authorize` (src/Http/Requests/CspReportListRequest.php:14) |
| GET | up | LivenessController (invokable) | none | none; touches no DB/cache/storage |

Not a core route but core-served: `GET /metrics` is registered by the tenancy package (`packages/tenancy/src/routes.php`, `MetricsController`) and renders core's `MetricsRegistry`; it checks `ulams.core.metrics.token` and `ulams.core.metrics.allowed_cidrs`. `SetTimezoneForUserMiddleware` skips `up` and `metrics` (src/Http/Middleware/SetTimezoneForUserMiddleware.php:15).

## Models

### User (src/Models/User.php)

Table `users`. Implements `MustVerifyEmail`, Passport `OAuthenticatable`. Traits: `Notifiable`, `HasRoles` (spatie/laravel-permission), `HasApiTokens` (laravel/passport), `HasFactory`.

Columns (from migrations `2019_02_18_000001_ulams_create_users_table.php`, `2021_09_17_000000_make_email_unique.php`, `2022_05_04_090525_add_column_timezone_in_users_table.php`):

- `id` bigint PK auto-increment
- `first_name` varchar NOT NULL
- `last_name` varchar NOT NULL
- `email` varchar(120) NULL, UNIQUE index `users_email_unique` (added 2021_09_17)
- `phone` varchar NULL
- `password` varchar(60) NULL
- `is_active` boolean DEFAULT true
- `remember_token` varchar(100) NULL
- `password_reset_token` varchar(32) NULL
- `email_verified_at` timestamp NULL
- `path_avatar` varchar NULL
- `gender` int NULL
- `age` int NULL
- `country`, `city`, `street`, `postcode` varchar NULL
- `created_at`, `updated_at` timestamps
- `current_timezone` varchar(50) NULL DEFAULT 'UTC' (added 2022_05_04)

`onboarding_completed` is cast to boolean on the model but no migration in `api/packages/*/database` or `api/database` adds it (see Unknowns).

- `$guarded = ['id']`; `$hidden = ['password', 'remember_token', 'password_reset_token']`; `$appends = ['avatar_url']`.
- Casts: `is_active` => boolean, `onboarding_completed` => boolean.
- Accessors: `getNameAttribute` ("first last"), `getEmailVerifiedAttribute` (hasVerifiedEmail), `getAvatarUrlAttribute` (`Storage::url(path_avatar)` or null).
- `guardName()` returns `'api'`. `getMorphClass()` returns `MorphMap::USER` (`'user'`) — every user class is stored under this one alias.
- Relations: via `HasRoles` only — morphToMany to `Spatie\Permission\Models\Role`/`Permission` (spatie/laravel-permission package), guard `api`. No relations declared in this package.
- No soft deletes, no scopes, no observers.

### CspReport (src/Models/CspReport.php)

Table `csp_reports` (migration `2026_10_09_200000_create_csp_reports_table.php`).

- `id` bigIncrements PK
- `directive` varchar(64) NOT NULL
- `blocked_host` varchar(255) NOT NULL
- `document_path` varchar(255) NOT NULL
- `count` bigint unsigned DEFAULT 0
- `first_seen_at` timestamp NOT NULL
- `last_seen_at` timestamp NOT NULL, indexed
- UNIQUE(`directive`, `blocked_host`, `document_path`)

`$timestamps = false`, `$guarded = ['id']`. Casts: `count` => integer, `first_seen_at`/`last_seen_at` => datetime. No relations, no soft deletes, no scopes, no observers.

### user_settings table

Created by migration `2021_02_01_181131_create_user_settings_table.php` (`user_id` unsignedBigInteger FK→users cascade, `key` varchar, `value` varchar NULL, PK(`key`,`user_id`)). No model for it exists in this package or in any `packages/*/src` (grep found no `user_settings` use in package source).

### Support model machinery (no table of its own)

- `src/Support/MorphMap.php` — static alias registry (alias ⇄ class) for all polymorphic `*_type` columns; `register`/`replace`/`aliasOf`/`aliasOrClass`/`classOf`/`canonical`/`queryValue`/`enforce`/`flush`; feeds `Relation::morphMap` and `Relation::enforceMorphMap`.
- `src/Models/Casts/MorphType.php` — cast: DB stores alias, attribute shows class name; assigning either stores the alias.
- `src/Models/MorphTypeBuilder.php` — Eloquent builder overriding `where`/`whereIn` to canonicalise values on MorphType-cast columns.
- `src/Models/Relations/MorphToAlias.php` — MorphTo whose eager-load dictionary uses the stored alias.
- `src/Models/Concerns/HasMorphAlias.php` — trait: `getMorphClass()` = nearest mapped ancestor's alias.
- `src/Models/Concerns/HasMorphTypeColumns.php` — trait for owners of polymorphic relations: casts `$morphTypeColumns`, swaps in `MorphTypeBuilder` and `MorphToAlias`.

## Migrations

In load order (`src/UlamsServiceProvider.php::loadMigrations`, skipped when `ulams.core.ignore_migrations`):

1. `2019_02_18_000001_ulams_create_users_table.php` — creates `users` (columns above).
2. `2020_12_08_055436_create_permission_tables.php` — creates `permissions`, `roles`, `model_has_permissions`, `model_has_roles`, `role_has_permissions` (table names from `config('permission.table_names')`, morph key from `config('permission.column_names')`), each guarded by `Schema::hasTable`; forgets the spatie permission cache key.
3. `2021_02_01_181131_create_user_settings_table.php` — creates `user_settings`.
4. `2021_03_11_000001_seed_roles.php` — data migration: runs `RoleTableSeeder` (permissions `access dashboard`, `user manage`; roles `student`, `tutor`, `admin` on guard `api`); down truncates `Role`.
5. `2021_03_11_000002_install_passport.php` — `Artisan::call('passport:keys')` plus two `passport:client` calls (personal access + password grant clients, provider from `config('auth.providers')`).
6. `2021_09_17_000000_make_email_unique.php` — unique index `users_email_unique` on `users.email`.
7. `2022_05_04_090525_add_column_timezone_in_users_table.php` — adds `users.current_timezone` varchar(50) NULL default 'UTC'. (Plain `Migration`, not `UlamsMigration`.)
8. `2026_10_09_200000_create_csp_reports_table.php` — creates `csp_reports` (anonymous class, guards on `Schema::hasTable`).

All `UlamsMigration`-based migrations use `src/Migrations/UlamsMigration.php`: `create()` drops a pre-existing empty table first and throws when a table with data exists (unless `ulams.core.ignore_migrations`).

## Services

Container bindings (`UlamsServiceProvider::$bindings`, lines 30–33):

- `Ulams\Core\Services\Contracts\HealthCheckServiceContract` ⇒ `HealthCheckService`
- `Ulams\Core\Services\Contracts\CspReportServiceContract` ⇒ `CspReportService`

### CspReportService (src/Services/CspReportService.php, implements CspReportServiceContract)

- `record(array $payload): int` — parses both CSP wire formats (`application/csp-report` and Reporting-API batches), normalises up to `MAX_PER_REQUEST` (20) violations to directive/blocked_host/document_path, aggregates per unique row with `insertOrIgnore` + `increment` inside a transaction; returns recorded count.
- `list(?int $perPage): LengthAwarePaginator` — newest-first paginated rows, per_page clamped 1..100 (default 25).
- `prune(int $days): int` — deletes rows whose `last_seen_at` is older than N days.

### HealthCheckService (src/Services/HealthCheckService.php, implements HealthCheckServiceContract)

- `getHealthData(): array` — `db_status` (PDO connect), `redis_status` (Redis ping), `cpu_usage` (`sys_getloadavg()[0]`), `disk` (free/total/used/percentage of `/`). Each part catches its own exception and returns a message.

### Other public classes other code calls (not behind contracts)

- `UlamsBaseController` (src/Http/Controllers/UlamsBaseController.php) — extended by all package controllers: `sendResponse`, `sendError`, `sendSuccess`, `sendResponseForResource` (201 when `wasRecentlyCreated`, paginator meta envelope), `sendResponseWithMeta`.
- `BaseRepository` (src/Repositories/BaseRepository.php, abstract, implements `BaseRepositoryContract` + `UserableRepositoryContract`) — extended by every package repository: `makeModel`, `paginate`, `allQuery` (searchable-field filtering, morph-aware via `MorphMap::queryValue`), `applyPagination(Dto)`, `all`, `allPaginated`, `allWithOrder`, `allInUserContext(Query)`, `allIn`, `create`, `createAsUser`, `createUsingModel`, `searchByCriteria`, `queryWithAppliedCriteria`, `applyCriteria`, `remove`, `getEmptyColumns` (via `SchemaColumns`), `find`, `update`, `updateUsingDto`, `updateAsUser`, `delete`, `deleteAsUser`, `patch` (updateOrCreate by DTO identifier), `deleteWhere`, `count`, `countByCriteria`, `likeParam` (ILIKE on pgsql). Abstract: `getFieldsSearchable()`, `model()`.
- `Ulams\Core\Support\MorphMap` — see Models section; called by every package provider.
- `Ulams\Core\Http\SafeHttp` — `client(?callable, array $options): GuzzleHttp\Client` (SSRF guard: https-only, public-address pinning via CURLOPT_RESOLVE, redirect host lock, byte cap), `check(string $url, array $options): ?string`, `isPublic(string $address): bool`, `hostOf`, `useResolver` (test hook). Throws `UnsafeUrlException` or a caller-supplied exception type.
- `Ulams\Core\Http\Sse\EventStream::response(...): StreamedResponse` — append-only SSE loop with marker short-circuit, `Last-Event-ID` resume, ping every 10 s, max-seconds cap.
- `Ulams\Core\Storage\LocalCopy::with($disk, $path, Closure, ?$extension)` / `isLocal` — local path for path-only libraries; streams non-local disks to a temp file removed in `finally`.
- `Ulams\Core\Support\SchemaColumns::listing/has/flush` — per-database memoised column listings.
- `Ulams\Core\Support\FfmpegTemporaryFiles::clean()` — swallows errors when the ffmpeg provider is absent.
- `Ulams\Core\Observability\*` — `MetricsRegistry` (register/collect/render), `CoreMetrics` (queue sizes/ages, failed jobs, heartbeats, pg connections, spatie health results), `Heartbeat` (beat/age in cache), `PrometheusText::render`, `Propagation::headers()` (X-Request-Id for outbound service calls), `ContextProcessor` (monolog log processor), `Metric::gauge`.
- `Ulams\Core\Dtos\*` — `PaginationDto` (skip/limit from request, `config('paginate.default.limit')`), `OrderDto`, `PeriodDto`, `CriteriaDto`; contracts `DtoContract`, `CompareDtoContract`, `InstantiateFromRequest`.
- `Ulams\Core\Repositories\Criteria\*` — `Criterion` (abstract) + primitives (`Date`, `DoesntHas`, `Equal` (morph-aware), `Has`, `In`, `IsNull`, `Like`, `Model`, `NotNull`, `Where`, `WhereNotInOrIsNull`) + `FileTag`, `FileType`, `Period`, `Role`, `User`, `UserSearch` criteria.
- `Ulams\Core\Enums\BasicEnum` (abstract, extends `BenSampo\Enum\Enum`: `getAssoc`, `getDetails`, `isValidName/Value`, `getName`, `getValue`), `StatusEnum` (0/1), `UserRole` (student/tutor/admin).
- `Ulams\Core\Migrations\UlamsMigration` — base class for package migrations.
- `Ulams\Core\Repositories\Traits\Activationable` — `getActive()` (is_active = true).
- `Ulams\Core\Providers\Injectable` — deprecated trait (`injectContract`).

## Events, listeners, jobs, commands, schedule

Listeners (registered in `UlamsServiceProvider::boot`):

| Event | Action | Durable or in-process |
|---|---|---|
| `RouteMatched` (line 65) | attaches `Idempotency` middleware to the matched route | in-process — routing-time bookkeeping, no side effect to lose |
| `MigrationsEnded`, `SchemaLoaded` (line 84) | `SchemaColumns::flush()` | in-process — clears a per-process memo cache |

Jobs:

| Job | Dispatched by | Durable or in-process |
|---|---|---|
| `QueueHeartbeatJob` (src/Observability/QueueHeartbeatJob.php, ShouldQueue, `$tries = 1`, `$timeout = 30`) | `HeartbeatCommand::handle` (src/Observability/HeartbeatCommand.php:20) | durable — declares `$tries`, and the rules make anything with `tries` always durable; its effect (a cache heartbeat proving a worker runs) is also cheap to lose, so in-process would be defensible — recorded per the literal rule |

No `afterResponse` dispatches, no other queued listeners, no domain events dispatched by this package.

Artisan commands (registered in `UlamsServiceProvider::boot`, console only):

- `csp-reports:prune` (`Console\PruneCspReportsCommand`) — deletes CSP rows not seen for `--days` or `ulams.core.csp.retention_days` (default 30).
- `ulams:heartbeat` (`Observability\HeartbeatCommand`) — writes the scheduler heartbeat and dispatches `QueueHeartbeatJob`.

Schedule (`UlamsServiceProvider::boot`, via `callAfterResolving(Schedule::class)`):

- `csp-reports:prune` — `dailyAt('03:20')`
- `ulams:heartbeat` — `everyMinute()`
- `health:check` — `everyMinute()` (command from spatie/laravel-health, not defined here)

## Cross-package dependencies

Uses of other packages from this package:

| Other package | Classes used | For what | Kind |
|---|---|---|---|
| model-fields (`Ulams\ModelFields`) | `ModelFieldsServiceProvider` | conditionally registered by the core provider when not already registered (src/UlamsServiceProvider.php:51–53) | hard call (guarded by `class_exists`) |
| uploads | config `ulams_uploads.content_origin` | `EnforceTrustedOrigin::isContentOrigin` | config read only |
| scorm | config `scorm.content_origin` | same | config read only |
| tenancy | config `ulams_tenancy.tenant_slug` | `ContextProcessor` log field | config read only |

Packages that use THIS package: effectively all of them (grep `Ulams\Core` file counts): auth (75 files), cart (73), courses (68), templates-email (65), topic-type-gift (56), compliance (54), dictionaries (48), questionnaire (46), templates (43), consultations (41), payments (34), consultation-access (31), reports (30), webinar (28), topic-type-project (28), templates-pdf (28), course-access (28), tasks (27), assign-without-account (25), bulk-notifications (22), bookmarks_notes (21), … down to entitlements (2), tutor (1), shopping-cart (1), laravel-scorm (1). Typical uses: extending `UlamsBaseController`/`BaseRepository`, `MorphMap::register`, `User` model, DTOs/criteria/enums, `SafeHttp`, `EventStream`, `LocalCopy`, `SchemaColumns`, `Heartbeat`, `MetricsRegistry` (tenancy's `MetricsController` serves `GET /metrics` with it).

## Third-party libraries

- `laravel/passport` — `HasApiTokens`, `OAuthenticatable`, the `passport` auth-guard driver, `passport:keys`/`passport:client` in the install migration.
- `spatie/laravel-permission` — `HasRoles` on User, `Role`/`Permission` models, `PermissionRegistrar`, the permission tables migration.
- `bensampo/laravel-enum` — `BenSampo\Enum\Enum` base class of `BasicEnum`.
- `spatie/laravel-health` — `ResultStore::latestResults()` in `CoreMetrics`; the scheduled `health:check` command.
- `protone-media/laravel-ffmpeg` — `FFMpeg::cleanupTemporaryFiles()` in `FfmpegTemporaryFiles`.
- `guzzlehttp/guzzle` — HTTP client and handler stack in `SafeHttp`.
- `monolog` — `ProcessorInterface`/`LogRecord` in `ContextProcessor`.
- `league/flysystem` — `LocalFilesystemAdapter` detection in `LocalCopy::isLocal`.
- `composer/InstalledVersions` — installed-package listing in `CoreController::packages`.
- `nesbot/carbon` — dates in `PeriodDto`/`PeriodCriterion` (ships with Laravel).
- Test-only: `orchestra/testbench`, `fakerphp/faker` (factories), `mockery` (via tests).

## Config, settings, permissions, translations

Config file `src/config.php`, merged as `ulams.core`, publishable to `config/ulams/core.php` (tag `ulams`; migrations publish to `database/migrations` under the same tag):

- `ulams.core.ignore_migrations` (bool, default false) — skip loading package migrations.
- `ulams.core.security.origin_check` (env `ORIGIN_CHECK`, default true).
- `ulams.core.security.admin_url` (env `ADMIN_URL`); `ulams.core.security.trusted_origins` (env `TRUSTED_ORIGINS`, comma list); `ulams.core.security.trust_localhost_outside_production` (true); `ulams.core.security.origin_exempt` (fixed list of route patterns: csp-report, scorm track, liascript, cmi5 fetch, trax xapi, lti endpoints, saml acs/slo, payment callbacks/webhooks).
- `ulams.core.csp.retention_days` (env `CSP_REPORT_RETENTION_DAYS`, default 30).
- `ulams.core.metrics.allowed_cidrs` (env `METRICS_ALLOWED_CIDRS`, default loopback+private ranges), `ulams.core.metrics.token` (env `METRICS_TOKEN`), `ulams.core.metrics.queues` (env `METRICS_QUEUES`, default `default,broadcast,video,builder,queue-long-job`).

The provider also prepends an `api` guard (`driver: passport`, `provider: users`) to `auth.guards` (src/UlamsServiceProvider.php:105–113).

Other config keys read: `auth.providers.users.model`, `app.frontend_url`, `app.url`, `app.name`, `permission.table_names`, `permission.column_names`, `permission.cache.store`, `permission.cache.key`, `paginate.default.limit`, `queue.default`, `queue.connections.*`, `queue.failed.table`, `queue.failed.driver` (test).

Permissions seeded (guard `api`, `RoleTableSeeder`): `access dashboard`, `user manage`. Roles: `student` (none), `tutor` (`access dashboard`), `admin` (both). Role names from `Ulams\Core\Enums\UserRole`.

No language files in the package. `__('CSP reports retrieved successfully')` (CspReportController.php:49) has no entry in `api/resources/lang` (checked `en` etc.), so the key itself is the message.

## Tests

Orchestra Testbench, sqlite in-memory (`tests/TestCase.php` registers `PermissionServiceProvider`, `UlamsServiceProvider`, `PassportServiceProvider`). 21 test files, 140 test methods:

| File | Tests | Covers |
|---|---|---|
| tests/Api/CoreControllerTest.php | 2 | packages endpoint; timezone middleware saving `current_timezone` |
| tests/Api/CriteriaApiTest.php | 8 | criteria API through a mock ExampleEntity package (pagination, date/like/in/isNull/equals/period criteria, PeriodDto) |
| tests/Api/HealthCheckTest.php | 1 | /api/core/health-check structure; asserts db_status OK (needs a database; tolerates a Redis failure) |
| tests/Enums/BasicEnumTest.php | 3 | StatusEnum/UserRole enum helpers |
| tests/Features/BaseControllerTest.php | 7 | envelope responses, resource/paginator envelopes, 201 on recent create |
| tests/Features/BaseRepositoryTest.php | 41 | every BaseRepository method via the mock ExampleEntity repository |
| tests/Features/CspReportTest.php | 12 | collector endpoints: both wire formats, aggregation, truncation, 20-violation cap, content-type/size checks, throttle, origin exemption, admin-only list, prune |
| tests/Features/EnforceTrustedOriginTest.php | 11 | origin allow/deny matrix, content origin, localhost rule, Sec-Fetch-Site, `Origin: null`, exemptions, switch-off |
| tests/Features/EventStreamTest.php | 5 | SSE headers, preamble/ids, Last-Event-ID resume, final row, time cap + ping |
| tests/Features/FailedJobsTest.php | 2 | app `config/queue.php` uses `database-uuids` failer; a failed job records its uuid (reads `api/config/queue.php`, outside the package) |
| tests/Features/FfmpegTemporaryFilesTest.php | 1 | clean() does not throw without the ffmpeg provider |
| tests/Features/IdempotencyTest.php | 8 | replay, mismatch, per-user/route scoping, 409 concurrency, non-stored statuses, key limits, upload content hashing |
| tests/Features/LocalCopyTest.php | 7 | local pass-through, S3 temp copy + cleanup (uses `tests/Mocks/FakeS3.php`, no real S3), missing objects, forced extension |
| tests/Features/MorphMapTest.php | 10 | alias registry rules, enforcement, user alias, DB-stores-alias behaviour, relation resolution |
| tests/Features/PrometheusTextTest.php | 2 | text rendering, escaping, special floats |
| tests/Features/ProtectJsonResponsesTest.php | 2 | CORP/nosniff on JSON, files keep their policy |
| tests/Features/RequestIdTest.php | 2 | echo valid id, replace invalid with ULID |
| tests/Features/RoleTableSeederTest.php | 2 | seeder creates permissions/roles |
| tests/Features/RuntimeDependenciesTest.php | 2 | guard script: no factory/Mockery usage in src |
| tests/Features/UlamsMigrationTest.php | 2 | UlamsMigration::create, duplicate-table handling |
| tests/Http/SafeHttpTest.php | 10 | private-range refusal, https/host lists, address pinning, redirect rules, byte cap, custom exception (uses a resolver closure, no network) |

Helpers: `tests/ApiTestTrait.php`, `tests/Concerns/ForeignTenantToken.php`, `tests/Concerns/ParsesPrometheusText.php`, `tests/CreatesUsers.php`. `tests/Mocks/` contains a miniature ExampleEntity package (migration, model, factory, repository, service, controller, provider, routes, TestCase) and `FakeS3.php` used by the tests above. External services: only a database (sqlite in-memory); Redis is exercised but failures are tolerated; S3 is faked.

## Proposed task split

Line counts from the package listing; each task ≤ 1,500 lines of PHP.

1. **migrations+models** (~1,067 lines): `src/Support/MorphMap.php` (152), `src/Migrations/UlamsMigration.php` (34), all 8 files in `database/migrations/` (386), `src/Models/User.php` (89), `src/Models/CspReport.php` (27), `src/Models/MorphTypeBuilder.php` (66), `src/Models/Relations/MorphToAlias.php` (41), `src/Models/Casts/MorphType.php` (25), `src/Models/Concerns/HasMorphAlias.php` (17), `src/Models/Concerns/HasMorphTypeColumns.php` (37), `database/factories/UserFactory.php` (27), `src/Seeders/RoleTableSeeder.php` (38), `src/Enums/BasicEnum.php` (109), `src/Enums/StatusEnum.php` (9), `src/Enums/UserRole.php` (10). Depends on: nothing (foundation).
2. **services** (~1,305 lines): `src/Repositories/BaseRepository.php` (411), `src/Repositories/Contracts/*` (91), `src/Repositories/Criteria/*` incl. Primitives (301), `src/Repositories/Traits/Activationable.php` (13), `src/Dtos/*` incl. Contracts (264), `src/Services/CspReportService.php` (136), `src/Services/HealthCheckService.php` (66), `src/Services/Contracts/*` (29). Depends on: task 1 (MorphMap, enums, User).
3. **handlers+routes** (~974 lines): `src/Http/Controllers/CoreController.php` (76), `CspReportController.php` (51), `HealthCheckController.php` (19), `LivenessController.php` (13), `UlamsBaseController.php` (78), `Swagger/*` (117), `src/Http/Middleware/*` (339), `src/Http/Requests/CspReportListRequest.php` (22), `src/Http/Resources/*` (43), `src/routes.php` (23), `src/Http/SafeHttp.php` (193), `src/Http/UnsafeUrlException.php` (10), `src/Http/Sse/EventStream.php` (110). Depends on: tasks 1–2.
4. **jobs+listeners+commands** (~813 lines): `src/UlamsServiceProvider.php` (120), `src/config.php` (76), `src/Observability/*` (435: CoreMetrics 139, MetricsRegistry 48, PrometheusText 68, ContextProcessor 49, Heartbeat 41, HeartbeatCommand 24, QueueHeartbeatJob 25, Metric 24, Propagation 17), `src/Console/PruneCspReportsCommand.php` (21), `src/Support/SchemaColumns.php` (38), `src/Support/FfmpegTemporaryFiles.php` (24), `src/Storage/LocalCopy.php` (83), `src/Providers/Injectable.php` (16). Depends on: tasks 1–3 (provider wires everything).
5. **tests (harness + api + mocks)** (~1,152 lines): `tests/TestCase.php` (33), `tests/ApiTestTrait.php` (45), `tests/Concerns/*` (93), `tests/CreatesUsers.php` (39), `tests/Api/*` (235), `tests/Enums/BasicEnumTest.php` (47), `tests/Http/SafeHttpTest.php` (160), `tests/Mocks/*` (539). Depends on: tasks 1–4.
6. **tests (features A: repository/controller/morph)** (~1,022 lines): `tests/Features/BaseRepositoryTest.php` (545), `BaseControllerTest.php` (139), `MorphMapTest.php` (194), `UlamsMigrationTest.php` (53), `RoleTableSeederTest.php` (42), `RuntimeDependenciesTest.php` (49). Depends on: task 5 (mocks).
7. **tests (features B: http/observability)** (~797 lines): `tests/Features/CspReportTest.php` (177), `EnforceTrustedOriginTest.php` (122), `IdempotencyTest.php` (134), `EventStreamTest.php` (96), `LocalCopyTest.php` (114), `PrometheusTextTest.php` (46), `ProtectJsonResponsesTest.php` (28), `RequestIdTest.php` (26), `FailedJobsTest.php` (35), `FfmpegTemporaryFilesTest.php` (19). Depends on: task 5.

## Unknowns

- `User::$casts` includes `onboarding_completed` => boolean, but no migration in `api/packages/*/database` or `api/database` adds that column; where it is created (manual/tenant schema or another mechanism) is not visible in this repo.
- The `user_settings` table is created here but no package source reads or writes it; its consumer (if any) was not found.
- `HealthCheckService::getRedisStatus` assumes a Redis connection exists; whether the Go port needs the same probe (and how Redis is configured per tenant) is not covered by anything in this package.
- `tests/Features/FailedJobsTest.php` asserts against `api/config/queue.php` (outside the package); the Go equivalent of that app-level config check is not specified here.
- The exact set of `ulams.core.security.origin_exempt` patterns that other packages actually rely on was not verified beyond the config file itself.

INVENTORY-COMPLETE