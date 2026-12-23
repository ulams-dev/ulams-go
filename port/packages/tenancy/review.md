# Review: api-go/tenancy against port/packages/tenancy/inventory.md

Task 101199-tenancy-review. The Go port of the tenancy package was reviewed
route by route, table by table, command by command and test by test against
the inventory. The gate `port/gates/go.sh` (full suite, no argument) passes
with exit 0. No gaps were found that need a fix or a follow-up task; every
deliberate difference is recorded in `deviations.md` (89 entries).

## Routes

All thirteen platform routes of `src/routes.php` exist in
`api-go/tenancy/routes.go` with the same paths, verbs and middleware chain:

| Inventory route | Go registration | Verdict |
|---|---|---|
| GET api/platform/tenants | `platform.Get("/tenants", Index)` | ok |
| POST api/platform/tenants | `platform.Post("/tenants", Store)` | ok |
| GET api/platform/tenants/{slug} | `platform.Get("/tenants/{slug}", Show)` | ok |
| PATCH api/platform/tenants/{slug}/env | `platform.Patch("/tenants/{slug}/env", Env)` | ok |
| DELETE api/platform/tenants/{slug} | `platform.Delete("/tenants/{slug}", Destroy)` | ok |
| GET api/platform/tenants/{slug}/derived | `platform.Get("/tenants/{slug}/derived", Derived)` | ok |
| GET api/platform/templates | `platform.Get("/templates", TemplatesIndex)` | ok |
| POST api/platform/templates | `platform.Post("/templates", TemplatesStore)` | ok |
| GET api/platform/templates/{slug} | `platform.Get("/templates/{slug}", …)` | ok |
| DELETE api/platform/templates/{slug} | `platform.Delete("/templates/{slug}", …)` | ok |
| GET api/platform/operations | `platform.Get("/operations", OperationsIndex)` | ok |
| GET api/platform/operations/{id} | `platform.Get("/operations/{id}", …)` | ok |
| GET metrics (no middleware) | `app.Bare` route `/metrics`, handler gates host + scraper | ok |

- Middleware chain: `EnsurePlatformApi` (JSON 404 unless
  `TENANCY_PLATFORM_API` and a platform host, `middleware_platform.go`),
  `PlatformAuth` (the permissions package installs `passport.Auth` into it,
  `api-go/permissions/platform.go`, deviation 69), `PlatformScopes`
  (deviation 84), the `ulams-platform` throttle — 60 requests/minute keyed
  on the user id or IP, `middleware.ThrottlePerMinute(60).WithBucket("ulams-platform")`,
  `config.go` — and `PlatformRequire("platform_admin")` last, after the
  throttle, the PHP `PlatformRequest::authorize` order. Matches.
- Route parameter constraints: the group's `Where("slug", "[a-z0-9]{2,30}")`,
  the template routes' own `Where("slug", "[a-z][a-z0-9-]{1,38}")`
  (`TemplateSlugPattern`, `templates.go`) and the operation route's
  `Where("id", "[0-9a-z]{26}")` all match the PHP `where()` patterns.
- JSON shapes: `TenantResource` (slug, name, theme, accent, demo, status,
  urls{api,front,admin}, steps, env_override_keys, last_error, created_at,
  updated_at — no secrets) and `TenantTemplateResource` (slug, name, theme,
  accent, demo, users, env_override_keys, created_at, updated_at) match the
  PHP resources field for field. The 202 bodies carry
  `{operation, tenant}` / `{operation}` with the `TenantOperationResource`
  shape (id, kind, status, tenant, steps, error, requested_by, created_at,
  started_at, finished_at). The 409 conflict bodies are the raw
  `response()->json` bodies with their `code` keys: `operation_in_progress`
  and `has_derived_tenants` (with `data.derived`), matching
  `PlatformTenantController::conflict` and the destroy branch; the plain
  "already exists" 409 carries no `code`, the PHP `sendError` parity. The
  metrics endpoint answers the plain-text 404 `Not found.` with
  `text/plain`, the `MetricsController` parity. Templates answer 201 on
  create and 200 on change, the PHP parity.

## Tables

`api-go/tenancy/migrations/migrations.go` creates the five registry tables
with the PHP column names, types, lengths, nullability, defaults, indexes
and unique keys:

- `tenants` — all columns of the PHP final state, including the later
  additions (demo, env_overrides, storage_key/secret, commerce_channel,
  commerce_webhook_secret) in the PHP column order; encrypted casts and
  hidden fields on the `Tenant` model (deviations 1–15, 24–26). The parity
  list of tasks 000030–000050 still holds; deviation 22's environment-read
  note was superseded by deviation 81 and the naming functions read the
  package `Config` (`namingConfig`, `config.go`) as claimed.
- `tenant_upgrade_steps` — target(191), step(191), since(64) nullable,
  ran_at default current, unique(target, step), no timestamps
  (`$timestamps=false` parity).
- `tenant_operations` — string(26) ULID primary key, kind(16),
  tenant_slug(64) indexed, status(16) indexed, steps/input JSON nullable,
  error text nullable, requested_by unsigned bigint nullable,
  started_at/finished_at nullable, timestamps.
- `tenant_templates` — slug(40) unique, name(100), theme(40), accent(7),
  demo default false, users unsigned smallint default 0, env_overrides
  text nullable, timestamps.
- `tenant_derivations` — tenant_slug(30) unique, parent_slug(30) indexed,
  template_slug(40) nullable, purpose(32), reference(128),
  requested_by(190) nullable, status(12) default 'active', deleted_at
  nullable, timestamps, unique(parent_slug, purpose, reference).

All migrations guard on the table's absence (deviations 5, 10, 17), the
established pattern replacing the PHP `isPlatform()` guard.

## Commands

All fourteen commands of the provider's registration list
(`UlamsTenancyServiceProvider.php:110-125`) exist with the PHP names and
are registered in `Package.Register` (`tenancy.go`):
`ulams:tenant:create`, `ulams:tenant:delete`, `ulams:tenant:list`,
`ulams:tenant:sync-env`, `ulams:tenant:set-env`, `ulams:tenant:template`,
`ulams:tenant:ensure-buckets`, `ulams:tenant:commerce-channel`,
`ulams:tenant:seed-demo`, `ulams:h5p:export-config`,
`ulams:tenant:schedule-loop`, `ulams:tenant:work-once`, `ulams:upgrade`,
`ulams:db:recreate-views`. The schedule-loop lock key
`ulams:schedule-tick:<slug|platform>:<YmdHi>` matches the PHP format.

## Jobs, upgrade registry, metrics, config

- Both jobs (`jobs.go`) are durable: `queue.Options{Tries: 1,
  Timeout: 1800s, Queue: "long_job"}`, dispatched on the registered
  `long_job` connection, the PHP `routeToLongQueue` parity (deviations 46,
  47). They are platform jobs that visit one tenant: they carry the
  operation id, resolve the tenant from the operation's slug and bind it
  with `tenancy.Run` for the tenant-database steps — recorded in deviation
  46, which is why they carry no `tenancy.Bind`.
- The upgrade registry (`upgrade.go`) registers the ten default steps in
  the PHP order with the same scopes, once flags, `since` values and
  requiresCommand flags, verified against
  `DefaultUpgradeSteps.php`: sync_env (platform), h5p_export_config
  (platform), migrate (both), permissions (both), commerce_channel
  (platform), lti_keys (both, requiresCommand), cmi5_move_to_bucket (once,
  0.2, requiresCommand), meetings_purge_frames (custom callback, once, 0.2,
  requiresCommand), disarm_legacy_social_passwords (once, 0.3,
  requiresCommand), recreate_views (once, 0.2). Flush-then-register is
  deviation 48; the `--help` probe for requiresCommand is deviation 49.
- The metrics collector (`metrics.go`) renders the `ulams_tenants` gauge
  (counts by status: active, provisioning, failed) and the
  `ulams_tenant_queue_size` gauge (per active tenant per configured queue,
  llen of `queues:<name>` plus zcard of `:delayed` and `:reserved` through
  the tenant's redis prefix), the `TenantMetrics` parity; the Redis-only
  gate is deviation 80, the unconditional registration with the route
  gating the host is deviation 76, the CIDR check with `net` is deviation
  78.
- The config (`config.go`) carries every `ulams_tenancy` key of
  `src/config.php` with its environment variable, fallback chain and PHP
  default, read once at registration (deviation 81).

## Tests

288 test functions in `api-go/tenancy` cover the 27 PHP test files. Every
PHP feature/unit test has a Go counterpart: CreateTenantCommandTest →
`create_tenant_command_test.go`; PlatformApiTest → `platform_api_test.go`;
UpgradeCommandTest → `upgrade_command_test.go` (11 tests, one per PHP
test); StorageIdentityTest → `provisioner_test.go` +
`seaweedfs_identity_test.go` + `storage_isolation_test.go`;
CommerceChannelTest → `commerce_channel_command_test.go` +
`provisioner_test.go`; DerivedTenantTest → `derivations_test.go` +
`template_command_test.go`; TenantTemplateTest → `template_command_test.go`
+ `templates_test.go`; PlatformTemplateApiTest →
`platform_template_api_test.go`; ScheduleLoopCommandTest →
`schedule_loop_command_test.go` (6); WorkOnceCommandTest →
`work_once_command_test.go`; RejectUnknownHostTest → `tenancy_test.go` +
`host_test.go`; SeedTenantDemoCommandTest → `seed_demo_command_test.go` (4);
Manual/PostgresDatabaseProvisionerTest → `database_provisioner_test.go`;
TenantIsolationTest → `isolation_test.go` (tenancy-level subset, deviation
87); StorageIsolationTest → `storage_isolation_test.go` (fake store,
deviation 88); RedisKeyPurgerTest → `redis_purger_test.go` +
`redis_purger_integration_test.go` (skipped without Redis, deviation 89);
TenantNamingTest → `naming_test.go`; SeaweedFsIdentityProvisionerTest →
`seaweedfs_identity_test.go` (11); H5PServiceConfigExporterTest →
`h5p_export_test.go` (8); S3BucketProvisionerTest →
`s3_provisioner_test.go`; ProcessTenantCommandRunnerTest →
`command_runner_test.go`; TenantModelTest → `models_test.go`;
PassportKeyPermissionsTest → `key_permissions_test.go`. The two-tenant
isolation proof exists (`isolation_test.go`,
`TestTenantDataIsInvisibleAcrossTenants`). `InitKeysScriptTest` and
`RootFilePermissionsTest` test repository shell scripts, not package PHP,
and are not ported by the inventory's decision. The `/api/meta` endpoint
waits for the auth package (deviation 85); the ported test asserts the
flag's two inputs over the platform gate instead.

## deviations.md and DEPENDENCIES.md

`port/packages/tenancy/deviations.md` exists with 89 entries and records
every deliberate difference the tasks noted: the in-process command runner
(36), the tenants-table domain registry (37, 3), the contracts.Settings
stand-in (66), the aws-sdk-go-v2 dependency (40, 41), the durable-job
decisions (46, 47), the deferred isolation coverage (87, 88, 89), the
config consolidation (81, 22), the platform tenant synthesis (71), the
409 `code` bodies (72), the throttle bucket (70), the scoped-token gate
(84) and the rest. `port/DEPENDENCIES.md` carries the
`github.com/aws/aws-sdk-go-v2` row the infra task added, with its licence
and the PHP counterpart.

## Gate

`port/gates/go.sh` (no argument, the full suite) exits 0: every package
compiles and its tests pass, `app/tenancy` included.

## Gaps and follow-ups

None. The port matches the inventory on routes, tables, commands, jobs,
the upgrade registry, the metrics collector, the config keys and the test
coverage; the remaining differences are the recorded deviations above. No
follow-up task files are needed.

REVIEW-COMPLETE