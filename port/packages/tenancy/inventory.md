# Inventory: api/packages/tenancy (Ulams\Tenancy)

## Summary

The tenancy package is the multi-tenant foundation of the ULAMS API: it keeps a registry of provisioned tenants in the platform database (`tenants`, `tenant_operations`, `tenant_templates`, `tenant_derivations`, `tenant_upgrade_steps` tables; every migration is a no-op on tenant hosts) and provisions each tenant end to end — PostgreSQL role and database, S3/MinIO bucket, optional per-tenant object-store identity (SeaweedFS IAM), a per-host `.env.<host>` file through gecche/laravel-multidomain, migrations and Passport keys via a child `php artisan --domain=` process, permissions seeding, an optional commerce channel, LTI keys and demo users (src/Services/TenantProvisioner.php:26-38, 137-183). Tenant templates and "derived tenants" (a department academy created by a parent tenant, one per parent/purpose/reference, with a quota) are managed through `TenantTemplates` and `TenantDerivations`. A platform HTTP API (`/api/platform/*`, off unless `TENANCY_PLATFORM_API=true` and on a platform host) manages tenants, templates and pollable create/delete operations over two queued jobs. `ulams:upgrade` runs a registry of one-off and idempotent upgrade steps per target (platform and each tenant), and `ulams:tenant:schedule-loop` / `ulams:tenant:work-once` drive the scheduler and queue for cron-style hosts. Prometheus metrics (`ulams_tenants`, `ulams_tenant_queue_size`) are registered on the platform host only.

Size: 9,530 lines of PHP in 113 files (given); tests ≈ 4,226 lines in 27 test files plus 3 mocks and a TestCase.

## Routes

All from `src/routes.php` (31 lines). Platform group: prefix `api/platform`, middleware `[EnsurePlatformApi, auth:api, throttle:ulams-platform]`. `EnsurePlatformApi` answers 404 (before auth) unless `ulams_tenancy.platform_api` is true and `TenantContext::isPlatform()`. `throttle:ulams-platform` = 60 requests/minute per authenticated user id or IP, registered in `UlamsTenancyServiceProvider::boot()` (src/UlamsTenancyServiceProvider.php:104). Permission: every platform request extends `PlatformRequest`, whose `authorize()` requires a logged-in user with `platform_admin` (`Ulams\Auth\Enums\AuthPermissionsEnum::PLATFORM_ADMIN`, src/Http/Requests/PlatformRequest.php:16-19). No policies are used.

| Method | Path | Controller@method | Middleware | Permission/policy |
|---|---|---|---|---|
| GET | api/platform/tenants | PlatformTenantController@index | EnsurePlatformApi, auth:api, throttle:ulams-platform | platform_admin (ListPlatformRequest) |
| POST | api/platform/tenants | PlatformTenantController@store | same | platform_admin (CreatePlatformTenantRequest) |
| GET | api/platform/tenants/{slug} (slug `[a-z0-9]{2,30}`) | PlatformTenantController@show | same | platform_admin |
| PATCH | api/platform/tenants/{slug}/env | PlatformTenantController@env | same | platform_admin (SetPlatformTenantEnvRequest) |
| DELETE | api/platform/tenants/{slug} | PlatformTenantController@destroy | same | platform_admin (DeletePlatformTenantRequest: `confirm` must equal slug) |
| GET | api/platform/tenants/{slug}/derived | PlatformTenantController@derived | same | platform_admin |
| GET | api/platform/templates | PlatformTemplateController@index | same | platform_admin |
| POST | api/platform/templates | PlatformTemplateController@store | same | platform_admin (SavePlatformTemplateRequest) |
| GET | api/platform/templates/{slug} (slug `[a-z][a-z0-9-]{1,38}`) | PlatformTemplateController@show | same | platform_admin |
| DELETE | api/platform/templates/{slug} | PlatformTemplateController@destroy | same | platform_admin |
| GET | api/platform/operations | PlatformOperationController@index | same | platform_admin |
| GET | api/platform/operations/{id} (id `[0-9a-z]{26}`) | PlatformOperationController@show | same | platform_admin |
| GET | metrics | MetricsController@__invoke | none | platform host AND (client IP in `ulams.core.metrics.allowed_cidrs` OR `Authorization: Bearer <METRICS_TOKEN>`); requests with CF-Connecting-IP/X-Forwarded-For must use the token; everyone else gets a plain-text 404 |

Controllers extend `Ulams\Core\Http\Controllers\UlamsBaseController` (`sendResponse`/`sendError` envelope `{success, message, data}`). Swagger interfaces (annotations only, no logic): `src/Http/Controllers/Swagger/PlatformTenantSwagger.php` (105), `PlatformTemplateSwagger.php` (62), `PlatformOperationSwagger.php` (25).

`RejectUnknownHost` (src/Http/Middleware/RejectUnknownHost.php, 63 lines) is prepended to the global HTTP kernel by the provider: unless `ulams_tenancy.enforce_known_hosts` is false, any host that is neither in `ulams_tenancy.platform_hosts` nor registered in the domain registry (and is not the `up` liveness path) gets a JSON 404. Host resolution: `app()->domain()` when available, else X-Forwarded-Host then Host, port stripped.

## Models

All models live in the platform database only. No model declares Eloquent relations, scopes, observers or soft-delete traits (TenantDerivation has a manual `deleted_at` column + `status`, not the SoftDeletes trait).

### Tenant (src/Models/Tenant.php, 138 lines) — table `tenants`

Columns (from migrations, final state): `id` bigint PK autoincrement; `slug` string unique; `name` string; `theme` string nullable; `accent` string(16) nullable; `demo` boolean default false; `api_host` string unique; `front_host` string; `admin_host` string; `db_name` string; `db_user` string; `db_password` text; `app_key` text; `passport_private_key` text nullable; `passport_public_key` text nullable; `bucket` string; `storage_key` text nullable; `storage_secret` text nullable; `redis_prefix` string; `status` string default 'provisioning'; `steps` json nullable; `last_error` text nullable; `commerce_channel` string(64) nullable; `commerce_webhook_secret` text nullable; `env_overrides` text nullable; `created_at`/`updated_at`.

Constants: `STATUS_PROVISIONING='provisioning'`, `STATUS_ACTIVE='active'`, `STATUS_FAILED='failed'`.

Casts: `db_password`, `app_key`, `passport_private_key`, `passport_public_key`, `storage_key`, `storage_secret`, `commerce_webhook_secret` → `encrypted`; `env_overrides` → `encrypted:array`; `steps` → `array`; `demo` → `boolean`. Hidden: all encrypted columns plus `env_overrides`.

Methods: `storageCredentials(): ?StorageCredentials` (from storage_key/secret), `hasCompleted(string $step)`, `markCompleted(string $step)` (writes ISO-8601 timestamp into `steps` and saves), `forget(string ...$steps)` (removes step keys, no save), `apiUrl()/frontUrl()/adminUrl()` (via `TenantNaming::origin`).

### TenantOperation (src/Models/TenantOperation.php, 127 lines) — table `tenant_operations`

String primary key (ULID, `$incrementing=false`, `$keyType='string'`). Columns: `id` string(26) PK; `kind` string(16) ('create'|'delete'); `tenant_slug` string(64) indexed; `status` string(16) indexed ('queued'|'running'|'succeeded'|'failed'); `steps` json nullable (list of `{name,status,startedAt,finishedAt,error}`); `input` json nullable; `error` text nullable; `requested_by` unsigned bigint nullable; `started_at`/`finished_at` timestamps nullable; `created_at`/`updated_at`.

Casts: `steps`, `input` → array; `started_at`, `finished_at` → datetime. Constants: CREATE/DELETE, QUEUED/RUNNING/SUCCEEDED/FAILED, `ACTIVE=[queued,running]`.

Methods: `start(kind, slug, steps, userId, input)` (static, creates with ULID id and pending steps), `isActive()`, `markRunning()`, `recordStep(name, state)` ('running' closes the previous running step and opens this one; 'done' closes it; 'skipped' marks it), `markSucceeded()` (running→succeeded, pending→skipped), `markFailed(message)` (running→failed with error truncated to 1000; operation error truncated to 2000).

### TenantTemplate (src/Models/TenantTemplate.php, 29 lines) — table `tenant_templates`

Columns: `id` bigint PK; `slug` string(40) unique; `name` string(100); `theme` string(40) nullable; `accent` string(7) nullable; `demo` boolean default false; `users` unsigned smallint default 0; `env_overrides` text nullable; timestamps. Casts: `demo` boolean, `users` integer, `env_overrides` encrypted:array. Hidden: `env_overrides`.

### TenantDerivation (src/Models/TenantDerivation.php, 31 lines) — table `tenant_derivations`

Columns: `id` bigint PK; `tenant_slug` string(30) unique; `parent_slug` string(30) indexed; `template_slug` string(40) nullable; `purpose` string(32); `reference` string(128); `requested_by` string(190) nullable; `status` string(12) default 'active' ('active'|'deleted'); `deleted_at` timestamp nullable; timestamps. Cast: `deleted_at` datetime. Constants ACTIVE/DELETED. Unique key `(parent_slug, purpose, reference)`.

### TenantUpgradeStep (src/Models/TenantUpgradeStep.php, 27 lines) — table `tenant_upgrade_steps`

Columns: `id` bigint PK; `target` string(191) ('platform' or a tenant slug); `step` string(191); `since` string(64) nullable; `ran_at` timestamp default current. `$timestamps=false`. Cast: `ran_at` datetime. Constant `PLATFORM='platform'`. Unique `(target, step)`.

## Migrations

All in `database/migrations/`, all guarded by `TenantContext::isPlatform()` (no-op on tenant databases) and by `Schema::hasTable/hasColumn` checks. Order:

1. `2026_10_08_000000_create_tenants_table.php` (52) — creates `tenants` (see Tenant above, without demo/env_overrides/storage_*/commerce_*).
2. `2026_10_09_000000_add_demo_to_tenants_table.php` (35) — adds `tenants.demo` boolean default false.
3. `2026_10_10_000000_add_env_overrides_to_tenants_table.php` (35) — adds `tenants.env_overrides` text nullable (encrypted JSON).
4. `2026_10_11_000000_create_tenant_upgrade_steps_table.php` (38) — creates `tenant_upgrade_steps`.
5. `2026_10_12_000000_create_tenant_operations_table.php` (44) — creates `tenant_operations`.
6. `2026_10_13_000000_add_storage_credentials_to_tenants_table.php` (44) — adds `tenants.storage_key`, `tenants.storage_secret` text nullable.
7. `2026_10_27_000000_create_tenant_templates_and_derivations.php` (61) — creates `tenant_templates` and `tenant_derivations`.
8. `2026_10_29_000000_add_commerce_channel_to_tenants_table.php` (44) — adds `tenants.commerce_channel` string(64) nullable and `tenants.commerce_webhook_secret` text nullable.

## Services

### Contracts (src/Services/Contracts/)

- `BucketProvisionerContract` (16): `ensure(string $bucket)` (create + anonymous read-only policy), `delete(string $bucket)` (all objects + bucket, missing ignored).
- `CommerceChannelProvisionerContract` (25): `enabled(): bool`, `ensure(Tenant, string $webhookUrl, string $webhookSecret): string` (idempotent channel creation, returns channel code), `disable(Tenant)` (off sale, orders kept). Implemented by commerce-sylius; null implementation by default.
- `DatabaseProvisionerContract` (17): `ensure(database, user, password)` (idempotent role+db), `drop(database, user)`.
- `DomainRegistryContract` (30): `add(host, values)` (writes `.env.<host>`, registers host, creates storage dirs), `remove(host)`, `isRegistered(host)`, `storagePath(host)`.
- `StorageIdentityProvisionerContract` (38): `ensure(slug, bucket, ?current): ?StorageCredentials`, `rotate(slug, bucket): ?StorageCredentials`, `prune(slug, keep)`, `revoke(slug)`. Null return = driver manages no identities.
- `TenantCommandRunnerContract` (17): `run(host, arguments): string` (child `php artisan … --domain=<host>`, throws RuntimeException on failure).

### Concrete services

- `TenantProvisioner` (src/Services/TenantProvisioner.php, 319): `STEPS = [database, bucket, storage_identity, env, migrate, passport_keys, passport_client, permissions, commerce_channel, lti_keys, demo]`. `provision(Tenant, int $users=5, ?Closure $report)` — runs unfinished steps in order, records each on the tenant (`markCompleted`), reports ('skipped'|'running'|'done'), sets status failed+last_error and rethrows on failure, exports H5P config, sets status active. `commerce_channel` is skipped without recording when the commerce provisioner is disabled. `syncRuntime(Tenant, bool $migrate=false)` — rebuilds env file, Passport keys, H5P export, optional migrate for an already-provisioned tenant. `deprovision(Tenant, ?Closure $report)` — disables commerce channel (best effort), drops database, revokes storage identity, deletes bucket, removes env file + H5P export. `commerceEnabled()`, `ensureCommerceChannel(Tenant): string` (creates/repairs channel + webhook secret `whsec_`+random, records step, rewrites env), `rotateStorageKey(Tenant): bool`, `pruneStorageKeys(Tenant): bool`. Private: step dispatch (`migrate`→`migrate --force`, `passport_client`→`passport:client --personal`, `permissions`→`db:seed --class=PermissionsSeeder`, `lti_keys`→`ulams:lti:rotate-keys --init`, `demo`→`ulams:tenant:seed-demo …`), passport key generation/restore (files `oauth-private.key`/`oauth-public.key` in the tenant storage dir, modes via PassportKeyPermissions).
- `TenantLifecycle` (159): `DELETE_STEPS = [database, bucket, env, redis]`. `prepare(slug, options{name,theme,accent,demo,db_password,template}, redo[])` — validates slug/options, applies template starting point for new tenants, creates or updates the registry row, forgets steps that must rerun (env/demo on display changes, `--redo` steps), throws InvalidArgumentException. `applyEnv(Tenant, set[], unset[])` — allow-listed inheritable keys, saves encrypted overrides, syncs runtime. `delete(Tenant, ?report, bool $withDerived=false)` — deletes derived children first (or refuses), deprovisions, purges Redis keys by prefix, deletes upgrade-step rows and the tenant row, marks derivation deleted.
- `TenantTemplates` (96): `SLUG_PATTERN = '/^[a-z][a-z0-9-]{1,38}$/'`. `find(slug)`, `save(slug, attributes{name,theme,accent,demo,users,env})` (validates, creates or updates; default name = humanised slug), `delete(slug): bool`.
- `TenantDerivations` (77): `PURPOSE_PATTERN = '/^[a-z][a-z0-9_]{1,31}$/'`. `register(slug, parentSlug, purpose, reference, template, requestedBy)` — validates purpose/reference, parent must exist and not itself be derived, one tenant per (parent,purpose,reference) (same reference resumes), slug must not serve another purpose, quota `ulams_tenancy.derived.max_per_parent` (default 5), replaces deleted rows, creates ACTIVE row. `activeOf(parentSlug)` collection. `markDeleted(slug)` (status→deleted + deleted_at).
- `H5PServiceConfigExporter` (197): `KEYS` = the 17 env keys the H5P service reads (APP_URL, FRONTEND_URL, ADMIN_URL, TENANT_SLUG, DB_HOST, DB_PORT, DB_DATABASE, DB_USERNAME, DB_PASSWORD, AWS_ENDPOINT, AWS_DEFAULT_REGION, AWS_ACCESS_KEY_ID, AWS_SECRET_ACCESS_KEY, AWS_BUCKET, AWS_USE_PATH_STYLE_ENDPOINT, PASSPORT_PUBLIC_KEY, H5P_INTERNAL_TOKEN). `enabled()`, `exportPlatform()`, `exportTenant(host, storagePath)`, `remove(host)`, static `filter(contents): array` (Dotenv::parse + intersect KEYS). Writes `.env`, `.env.<host>`, `keys/oauth-public.key`, `keys/<host_underscored>/oauth-public.key` atomically (temp+rename, mode 0640), root hand-over to the storage owner. No-op without `H5P_SERVICE_CONFIG_DIR`.
- `PostgresDatabaseProvisioner` (65): implements DatabaseProvisionerContract on connection `ulams_tenancy.admin_connection` (default `pgsql_admin`). `ensure` — identifier regex `/^[a-z_][a-z0-9_]{0,62}$/`, CREATE/ALTER ROLE with quoted password, CREATE DATABASE if missing, REVOKE ALL FROM PUBLIC. `drop` — pg_terminate_backend, DROP DATABASE/ROLE IF EXISTS.
- `ManualDatabaseProvisioner` (44): implements DatabaseProvisionerContract; `ensure` opens a PDO to the tenant database and runs `SELECT 1` (error message never contains the password); `drop` is a no-op (operator owns the database).
- `S3BucketProvisioner` (83): implements BucketProvisionerContract with `Aws\S3\S3Client`; `fromConfig(array)`; `ensure` (createBucket if headBucket 404, putBucketPolicy public-read unless disabled), `delete` (deleteMatchingObjects + deleteBucket, missing ignored), static `publicReadPolicy(bucket)` (s3:GetObject for `*`).
- `SeaweedFsIdentityProvisioner` (185): implements StorageIdentityProvisionerContract with `Aws\Iam\IamClient` (SeaweedFS embedded IAM). `USER_PREFIX='ulams-'`, `ACTIONS` (11 s3 actions, no bucket policy). `fromConfig`, static `userName(slug)`, static `policy(bucket)`. `ensure` (create user if missing, PutUserPolicy 'bucket', keep a known current key else issue new + prune), `rotate` (issue additional key), `prune` (delete all keys except keep), `revoke` (delete keys, policy, user; NoSuchEntity ignored). Errors rethrown as RuntimeException with action + AWS error code only (never the response body, which holds the secret).
- `MultidomainRegistry` (81): implements DomainRegistryContract by calling gecche/laravel-multidomain's `domain:add` / `domain:remove` artisan commands in-process, then `forgetCachedBootstrap(host)` (deletes `bootstrap/cache/{config,routes,events}-<sanitized>.php`). `isRegistered` checks `config('domain.domains')` + existence of `.env.<host>`. `storagePath` via `app()->exactDomainStoragePath()` or `storage/<host_underscored>`.
- `ProcessTenantCommandRunner` (70): implements TenantCommandRunnerContract with `Symfony\Component\Process\Process`: `php <binary> <basePath>/artisan <args> --no-interaction --domain=<host>`, timeout `ulams_tenancy.process_timeout` (900). `scrubbedEnvironment(host)` unsets every key defined in `.env` or `.env.<host>` (Dotenv::parse) plus all of `$_ENV`, keeping PATH/HOME/USER/HOSTNAME/TMPDIR/LANG/TERM.
- `NullCommerceChannelProvisioner` (24): `enabled()=false`, `ensure` throws LogicException, `disable` no-op.
- `NullStorageIdentityProvisioner` (31): all methods return null / no-op.

### Support and value objects

- `TenantNaming` (src/Support/TenantNaming.php, 192): `SLUG_PATTERN='/^[a-z][a-z0-9]{1,29}$/'`, `RESERVED_SLUGS` (18 names: api, app, admin, www, storage, minio, ws, metrics, platform, default, test, postgres, docs, files, content, status, mail, cdn, assets). Static: `origin(host)` (scheme+host+optional non-default port), `assertValidSlug`, `inheritableKeys()` (keys of `ulams_tenancy.inherited_env`), `inheritedValues(Tenant)` (platform defaults overlaid with tenant overrides), `pattern(key, slug)` (`{slug}` substitution), `newTenantAttributes(slug)` (full attribute set incl. `Str::random(40)` db_password, `base64:`+random app_key), `emailDomain`, `adminEmail`, `envValues(Tenant)` (the full `.env.<host>` value map: inherited + AWS keys + COMMERCE_CHANNEL/SECRET + APP_NAME/APP_URL/APP_KEY/TENANT_SLUG/FRONTEND_URL/ADMIN_URL/DEMO_MODE/H5P_INTERNAL_TOKEN (HMAC of app_key)/CONTENT_ORIGIN/DB_*/FILESYSTEM_DRIVER=s3/AWS_BUCKET/AWS_URL/REDIS_PREFIX/CACHE_PREFIX/HORIZON_PREFIX/MAIL_*/INITIAL_USER_*), `bucketPublicUrl(Tenant)`, `envValue(value)` (dotenv quoting).
- `RedisKeyPurger` (82): `purge(prefix): int` — SCAN+DEL over databases (redis.default and redis.cache.database) with phpredis or Predis, without the platform key prefix.
- `StorageOwnership` (42): `handOver(directory)` — when root, chowns the tenant storage dir recursively to the owner of `storage_path()` and applies PassportKeyPermissions.
- `TenantContext` (19): `slug()` (config `ulams_tenancy.tenant_slug`), `isPlatform()` (slug null).
- `PassportKeyPermissions` (33): `apply(directory)` — chmod `oauth-private.key` 0600, `oauth-public.key` 0640 (Passport 13 / league/oauth2-server 9 accepted modes).
- `StorageCredentials` (src/Storage/StorageCredentials.php, 53): final value object; public readonly `accessKey`, secret held in a closure (`#[\SensitiveParameter]`); `secret()` the only reveal; `__debugInfo`/`jsonSerialize`/`__toString`/`__serialize` all redact the secret.

### Upgrade registry (src/Upgrade/)

- `UpgradeSteps` (87): static registry. `register(name, callback, since, once=true, scope=BOTH, requiresCommand)`, `command(name, command, arguments, …)` (wraps a single artisan command), `all()`, `forScope(bool $platform)`, `flush()`. Scopes: BOTH/PLATFORM/TENANT.
- `UpgradeStep` (21): DTO (name, callback, since, once, scope, requiresCommand).
- `UpgradeContext` (37): `target`, `host`, `isPlatform()`, `artisan(command, arguments)` (in-process Artisan::call for the platform, child process for a tenant; non-zero exit throws).
- `DefaultUpgradeSteps::register()` (37), called from the provider's `register()`: `sync_env` (ulams:tenant:sync-env, every upgrade, platform), `h5p_export_config` (ulams:h5p:export-config, every upgrade, platform), `migrate` (migrate --force, every upgrade, both), `permissions` (db:seed PermissionsSeeder, every upgrade, both), `commerce_channel` (ulams:tenant:commerce-channel, every upgrade, platform), `lti_keys` (ulams:lti:rotate-keys --init, every upgrade, requiresCommand), `cmi5_move_to_bucket` (cmi5:move-to-bucket, once, since 0.2, requiresCommand), `meetings_purge_frames` (meetings:purge-frames dry-run then real, once, since 0.2, requiresCommand), `disarm_legacy_social_passwords` (ulams:auth:disarm-legacy-social-passwords, once, since 0.3, requiresCommand), `recreate_views` (ulams:db:recreate-views, once, since 0.2).

### Observability

- `TenantMetrics` (src/Observability/TenantMetrics.php, 49): `__invoke(): list<Metric>` — gauge `ulams_tenants` (count by status) and, with a Redis queue driver, `ulams_tenant_queue_size` per active tenant (llen + zcard of `queues:<name>`, `:delayed`, `:reserved` through a connection prefixed with the tenant's redis_prefix; queue names from `Ulams\Core\Observability\CoreMetrics::queues()`). Registered as `tenancy` in `Ulams\Core\Observability\MetricsRegistry` on the platform host only (provider boot, line 101-103).

## Events, listeners, jobs, commands, schedule

No events, no listeners (no `ShouldQueue` listener, no `Event::listen`), no `afterResponse` dispatches anywhere in the package.

### Jobs

| Job | Dispatched by | Queue | Durable or in-process |
|---|---|---|---|
| `ProvisionTenantJob` (src/Jobs/ProvisionTenantJob.php, 68) — `ShouldQueue`, `tries=1`, `timeout=1800`, routed to `queue.long_job.connection`/`queue.long_job.queue` (config/queue.php `long_job`, ADR 0083). Runs TenantProvisioner::provision with a step reporter onto the TenantOperation; on failure marks the operation failed (tenant keeps last_error); `finally` StorageOwnership::handOver. | PlatformTenantController@store (`ProvisionTenantJob::dispatch($operation->id, $users)`, synchronous dispatch, HTTP answers 202) | long-job connection/queue | **Durable** — has `tries`/`timeout`, and its effects (database, bucket, env files, child processes) must survive a restart; a crash mid-provision must not lose the operation. |
| `DeleteTenantJob` (src/Jobs/DeleteTenantJob.php, 60) — `ShouldQueue`, `tries=1`, `timeout=1800`, same long-job routing. Runs TenantLifecycle::delete with a step reporter onto the operation. | PlatformTenantController@destroy (`DeleteTenantJob::dispatch($operation->id)`) | long-job connection/queue | **Durable** — same reasons: external effects (drop database, delete bucket objects, remove env file, purge Redis) that may not be lost. |

### Artisan commands (all registered in the provider, src/UlamsTenancyServiceProvider.php:110-125)

| Command | File (lines) | What it does |
|---|---|---|
| `ulams:tenant:create {slug} {--name --theme --accent --users --template --derived-from --purpose --reference --requested-by --demo --db-password --redo=*}` | Console/CreateTenantCommand.php (121) | Registers the derivation when `--derived-from`, `TenantLifecycle::prepare`, `TenantProvisioner::provision` with console step output, StorageOwnership hand-over, prints URLs and demo accounts. Platform only. |
| `ulams:tenant:delete {slug} {--force --with-derived}` | Console/DeleteTenantCommand.php (48) | `TenantLifecycle::delete` (requires --force). Platform only. |
| `ulams:tenant:list {--hosts}` | Console/ListTenantsCommand.php (42) | Table of tenants (slug, name, theme, demo, status, hosts, step count) or just API hosts of active tenants. |
| `ulams:tenant:sync-env {--migrate --rotate-storage-keys --prune-storage-keys --tenant=*}` | Console/SyncTenantEnvCommand.php (68) | H5P platform export + per tenant: optional key rotation, `syncRuntime` (env file, keys, optional migrate), ownership hand-over, optional prune. Platform only. |
| `ulams:tenant:set-env {slug} {--set=* --unset=*}` | Console/SetTenantEnvCommand.php (52) | `TenantLifecycle::applyEnv`; prints override key names only. Platform only. |
| `ulams:tenant:template {slug} {--name --theme --accent --demo --users --set=* --delete}` | Console/TemplateCommand.php (60) | `TenantTemplates::save/delete`. Platform only. |
| `ulams:tenant:ensure-buckets` | Console/EnsureTenantBucketsCommand.php (44) | `BucketProvisionerContract::ensure` for the platform bucket (`filesystems.disks.s3.bucket`) and every tenant bucket. Platform only. |
| `ulams:tenant:commerce-channel {slug?}` | Console/CommerceChannelCommand.php (55) | `TenantProvisioner::ensureCommerceChannel` for one or all active tenants; no-op without a commerce provider. Platform only. |
| `ulams:tenant:seed-demo {--users=5 --name --theme --accent --language --front-url --email-domain}` | Console/SeedTenantDemoCommand.php (116) | Tenant-side (runs with --domain): creates admin/tutor/student users (spatie roles via `Ulams\Core\Enums\UserRole`, faker names, password from INITIAL_USER_PASSWORD or `ulams_tenancy.demo_password`) and public settings (global.companyName, global.language, global.frontURL, theme.theme, theme.accent) through `Ulams\Settings\Models\Setting`. Hidden command. |
| `ulams:h5p:export-config` | Console/ExportH5PServiceConfigCommand.php (58) | `H5PServiceConfigExporter::exportPlatform` + every provisioned tenant. Platform only. |
| `ulams:tenant:schedule-loop {--max-time=3600 --once --lock}` | Console/ScheduleLoopCommand.php (119) | Long-lived scheduler for one domain: sleeps to the minute boundary, claims the minute with a 90 s cache lock `ulams:schedule-tick:<slug|platform>:<YmdHi>` (not released; skipped when `ulams_tenancy.scheduler_lock` is false or the store has no locks), then runs a fresh `ScheduleRunCommand`. Traps SIGTERM/SIGINT/SIGQUIT. |
| `ulams:tenant:work-once {--queue=default,broadcast,video --connection --timeout=60 --max-time=50 --memory=256 --schedule}` | Console/WorkOnceCommand.php (55) | Cron replacement: optional `ulams:tenant:schedule-loop --once`, then `queue:work --stop-when-empty --sleep=1 …`. |
| `ulams:upgrade {--tenant=* --platform-only --force-step=* --dry-run}` | Console/UpgradeCommand.php (206) | Runs `UpgradeSteps::forScope` per target (platform in-process via Artisan::call, tenants via TenantCommandRunnerContract with `UpgradeCommand::tokens()` argument conversion); one-off steps recorded in `tenant_upgrade_steps` (updateOrCreate); steps whose `requiresCommand` is not registered are skipped and not recorded; inactive tenants skipped; prints a per-target report. Platform only. |
| `ulams:db:recreate-views` | Console/RecreateViewsCommand.php (62) | Recreates the `searchable_events` SQL view over `webinars`/`stationary_events` with current `\App\Models\Webinar` / `\App\Models\StationaryEvent` class names (MySQL backslash escaping); no-op when the tables/columns are missing. Runs for a tenant with --domain. |

### Schedule

The package registers no scheduled events itself. `ScheduleLoopCommand` executes the framework scheduler (events of all packages) once per minute per domain with the replica lock above; `WorkOnceCommand --schedule` is the cron variant. The LTI key rotation ("rotated monthly by the scheduler", TenantProvisioner.php:156 comment) is an event of another package.

## Cross-package dependencies

### This package uses

| Package / library | Classes used | For what | Kind |
|---|---|---|---|
| core (`Ulams\Core`) | `Http\Controllers\UlamsBaseController` | sendResponse/sendError envelope of all platform controllers | hard call (inheritance) |
| core | `Observability\MetricsRegistry`, `Observability\PrometheusText`, `Observability\Metric`, `Observability\CoreMetrics` | register/serve/render metrics; queue names for tenant queue gauges | hard call |
| core | `Enums\UserRole` (ADMIN/TUTOR/STUDENT) | demo user roles in SeedTenantDemoCommand | hard call (constants) |
| auth (`Ulams\Auth`) | `Enums\AuthPermissionsEnum::PLATFORM_ADMIN` ('platform_admin', api/packages/auth/src/Enums/AuthPermissionsEnum.php:45) | permission check in PlatformRequest::authorize | hard call (constant) |
| auth | `PermissionsSeeder` (db:seed --class) via child artisan process | permissions step | artisan command call |
| settings (`Ulams\Settings`) | `Models\Setting`, `Support\DefaultLanguage` (GROUP/KEY/VALUES) | demo settings seeding | hard call (model writes) |
| app | `\App\Models\Webinar`, `\App\Models\StationaryEvent` | class names embedded in the searchable_events view SQL | type hint only (class-name strings) |
| gecche/laravel-multidomain | artisan `domain:add`/`domain:remove`, `config('domain.domains')`, `app()->domain()`, `app()->exactDomainStoragePath()`, `domain_sanitized()` | env files, host registration, storage paths, host resolution | hard call |
| lti (via artisan) | `ulams:lti:rotate-keys --init` | lti_keys provisioning/upgrade step | artisan command call |
| auth (via artisan) | `ulams:auth:disarm-legacy-social-passwords` | upgrade step (requiresCommand) | artisan command call |
| cmi5 (via artisan) | `cmi5:move-to-bucket` | upgrade step (requiresCommand) | artisan command call |
| meetings/webinar (via artisan) | `meetings:purge-frames` | upgrade step (requiresCommand) | artisan command call |
| laravel/passport (via artisan) | `passport:keys --force`, `passport:client --personal` | passport_keys / passport_client steps | artisan command call |

### Packages that use THIS package (found by grep of `Ulams\Tenancy` outside the package)

| Package | Uses | Kind |
|---|---|---|
| api app | `config/app.php:223` registers `UlamsTenancyServiceProvider` | hard (registration) |
| commerce-sylius | `SyliusChannelProvisioner` implements `CommerceChannelProvisionerContract`, uses `Tenant` model + `TenantNaming`; its provider rebinds the contract singleton | hard call + contract implementation |
| demo | `ResetDemoCommand` uses `TenantCommandRunnerContract`, `RedisKeyPurger`, `TenantContext`; tests use `UlamsTenancyServiceProvider`, `Tests\TestCase`, `Mocks\FakeTenantCommandRunner`, `ProcessTenantCommandRunner` | hard call |
| policy-lifecycle | `DepartmentAcademy` uses `TenantCommandRunnerContract`, `TenantContext`, `TenantNaming` | hard call |
| course-builder | `Site\NewSite` uses `Tenant` model, `TenantCommandRunnerContract`, `TenantNaming` | hard call + model |
| authoring-metrics | provider registers an upgrade step via `Upgrade\UpgradeSteps` | hard call |
| api/tests | `tests/Integrations/QueueRetryAfterConfigTest` (both jobs), `tests/S3Compat/S3CompatibilityTest` (`SeaweedFsIdentityProvisioner`, `StorageCredentials`) | test-only |

## Third-party libraries

- `aws/aws-sdk-php` (transitive via `league/flysystem-aws-s3-v3`; present in composer.lock): `Aws\S3\S3Client` (bucket create/delete/list/policy) in S3BucketProvisioner; `Aws\Iam\IamClient` (CreateUser/CreateAccessKey/PutUserPolicy/DeleteAccessKey/ListAccessKeys/DeleteUser/…) in SeaweedFsIdentityProvisioner.
- `predis/predis` (direct in api/composer.json): `Predis\Client` fallback in RedisKeyPurger when `database.redis.client=predis`.
- `vlucas/phpdotenv` (transitive via laravel/framework): `Dotenv::parse` in ProcessTenantCommandRunner (env scrubbing) and H5PServiceConfigExporter (env filtering).
- `fakerphp/faker` (direct): `Faker\Factory` for demo user first/last names in SeedTenantDemoCommand.
- `spatie/laravel-permission` (direct): `Spatie\Permission\Models\Role::findOrCreate`, `$user->assignRole` in SeedTenantDemoCommand.
- `gecche/laravel-multidomain` (direct): domain registry behind MultidomainRegistry (artisan commands + config + app helpers).
- Symfony components (bundled with Laravel): `Process` (child artisan), `IpUtils` (metrics CIDR check), `NotFoundHttpException`, `ArrayInput`/`NullOutput` (schedule loop).
- league/oauth2-server / laravel/passport: referenced through artisan commands and the key-file mode requirement (Passport 13 refuses modes other than 400/440/600/640/660).

## Config, settings, permissions, translations

Config file `src/config.php` (147 lines), merged as `ulams_tenancy` (publishable). Keys and env vars:

- `tenant_slug` (TENANT_SLUG; null = platform), `enforce_known_hosts` (TENANCY_ENFORCE_HOSTS, default true), `platform_command_host` (TENANCY_PLATFORM_HOST, default api.localhost), `new_sites` (TENANCY_NEW_SITES, default false), `platform_hosts` (TENANCY_PLATFORM_HOSTS, default `api.localhost,localhost,127.0.0.1,caddy,api`).
- Naming patterns with `{slug}`: `scheme` (TENANCY_SCHEME, http), `port` (TENANCY_PORT, null), `api_host` (`{slug}.localhost`), `front_host` (`{slug}.app.localhost`), `admin_host` (`{slug}.admin.localhost`), `content_host` (`{slug}.content.localhost`), `email_domain` (`{slug}.ulams.app`), `database` (`ulams_{slug}`), `bucket` (`ulams-{slug}`), `redis_prefix` (`ulams_{slug}_`), `storage_public_url` (http://storage.localhost), `bucket_public_url` (null).
- `inherited_env` (platform settings tenants may override): ANTHROPIC_API_KEY (legacy ANTROPHIC_API_KEY), ANTHROPIC_BASE_URL, AI_DRIVER, AI_MODEL_DEFAULT/LIGHT/PREMIUM and their _LABEL, COMMERCE_CURRENCY, COMMERCE_LOCALE.
- `derived.max_per_parent` (TENANCY_MAX_DERIVED_PER_PARENT, 5), `demo_password` (TENANT_DEMO_PASSWORD, 'secret').
- `s3`: endpoint (TENANCY_S3_ENDPOINT/AWS_ENDPOINT), region, key, secret, use_path_style_endpoint (AWS_USE_PATH_STYLE_ENDPOINT, true), public_read_policy (TENANCY_S3_PUBLIC_READ_POLICY, true).
- `storage_identity`: driver (TENANCY_S3_IDENTITY_DRIVER, 'none'|'seaweedfs'), endpoint (TENANCY_S3_IAM_ENDPOINT).
- `admin_connection` (TENANCY_ADMIN_CONNECTION, 'pgsql_admin'), `database_provisioner` (TENANCY_DATABASE_PROVISIONER, 'admin'|'manual'), `scheduler_lock` (TENANCY_SCHEDULER_LOCK, true), `platform_api` (TENANCY_PLATFORM_API, false), `php_binary` (TENANCY_PHP_BINARY), `process_timeout` (TENANCY_PROCESS_TIMEOUT, 900), `h5p_service_config_dir` (H5P_SERVICE_CONFIG_DIR, null).

Other config read: `ulams.core.metrics.token` / `ulams.core.metrics.allowed_cidrs` (core package; METRICS_TOKEN, METRICS_ALLOWED_CIDRS), `queue.long_job.connection`/`queue.long_job.queue` and `queue.connections.*.driver` (api/config/queue.php), `database.connections.pgsql_admin`, `database.redis.*`, `filesystems.disks.s3.bucket`, `domain.domains` (multidomain), `auth.providers.users.model`.

Settings written (SeedTenantDemoCommand, via `Ulams\Settings\Models\Setting` updateOrCreate with type=text, public=true, enumerable=true, sort=0): `global.companyName`, `global.language` (DefaultLanguage::GROUP/KEY; values en/pl/zh), `global.frontURL`, `theme.theme`, `theme.accent`.

Permission: `platform_admin` (auth package enum) gates every platform API request. Roles `admin`, `tutor`, `student` (core UserRole) assigned to demo users.

Translations: no `lang/` directory in the package; controller messages use `__('…')` with English literals ('Tenants', 'Tenant', 'Tenant creation queued', 'Tenant settings updated', 'Tenant deletion queued', 'Derived tenants', 'Tenant templates', 'Tenant template', 'Tenant template updated/created/removed', 'Tenant operations', 'Tenant operation').

## Tests

`tests/TestCase.php` (53): extends `Ulams\Core\Tests\TestCase`, DatabaseTransactions, runs all 8 package migrations in setUp, registers Passport/Spatie Permission/Auth/Settings/Tenancy providers, user model `Ulams\Auth\Models\User`, `ulams_tenancy.tenant_slug=null`. Mocks: `FakeCommerceChannelProvisioner` (43), `FakeStorageIdentityProvisioner` (63), `FakeTenantCommandRunner` (45).

| File (lines) | Tests | Covers | External services |
|---|---|---|---|
| tests/Feature/CreateTenantCommandTest.php (370) | 18 | full provisioning order, --db-password rules, resume after failure, theme/demo env rewriting, --redo, Passport key reuse, invalid input, platform-only guard, sync-env, set-env encryption, delete --force, list | none (mocked runner/identity/commerce; test DB) |
| tests/Feature/PlatformApiTest.php (329) | 15 | 404 when API off / tenant host, login + platform_admin, secrets never exposed, create queues job+operation (202), validation/conflict/resume, job runs and records steps, failed step kept, delete confirm, delete job, delete failure, env allow-list, operations list/show, scoped token needs platform scope, meta advertises API | none (test DB) |
| tests/Feature/UpgradeCommandTest.php (212) | 11 | default steps per tenant, one-off steps once, --force-step, failure isolation between tenants, --dry-run, missing-command skip, platform target recorded, inactive tenants skipped, unknown tenant/step errors, platform-only guard, tokens() conversion | none |
| tests/Feature/StorageIdentityTest.php (262) | 13 | per-tenant keys in env file, encrypted at rest/hidden, idempotent ensure, sync-env rebuild, rotation keeps old key until prune, --tenant limit, pre-existing tenant gets key via rotation flag, revoke before bucket delete, none-driver keeps platform keys, driver chosen by config, API never shows keys, ensure-buckets coverage + failure | none (fake identity provisioner) |
| tests/Feature/CommerceChannelTest.php (177) | 9 | channel after permissions step, code+secret reach tenant env, per-tenant secret, skip-without-provider (not recorded), rerun keeps secret, unknown tenant error, provider failure marks failed and resumes at channel, delete disables channel even when provider down, secret never in arrays/JSON, upgrade step registered platform-scoped every time | none (fake provisioner) |
| tests/Feature/DerivedTenantTest.php (155) | 8 | derivation recorded with requester, same reference resumes, one tenant per reference / one purpose per tenant, quota, derived tenant cannot be parent, refused option leaves no record, parent with children not deleted unless --with-derived, delete keeps record and frees quota/reference | none |
| tests/Feature/TenantTemplateTest.php (148) | 8 | template command CRUD, invalid templates, new tenant starts from template (options win), --users beats template, template never changes existing tenant, unknown template stops early, later template change leaves tenants alone, settings encrypted at rest | none |
| tests/Feature/PlatformTemplateApiTest.php (147) | 7 | 404 when off/tenant host, login + platform_admin, template CRUD without exposing settings, invalid templates, tenant created from template for a purpose is recorded, quota/reference/unknown-template refusals, parent with derived tenants not deleted via API | none |
| tests/Feature/ScheduleLoopCommandTest.php (110) | 6 | one tick runs due events in-process, only one replica per minute (cache lock), tenants do not share a lock, lock can be turned off, not-due events skipped, --once --lock ticks once | cache store (test) |
| tests/Feature/WorkOnceCommandTest.php (91) | 4 | drains queue and exits, only given queues, empty queue not an error, scheduler tick only with --schedule | queue (test driver) |
| tests/Feature/RejectUnknownHostTest.php (74) | 7 | unknown host 404, platform hosts pass, registered tenant host passes, registered host without env file 404, subdomain 404, X-Forwarded-Host decides, can be disabled | none |
| tests/Feature/SeedTenantDemoCommandTest.php (84) | 4 | demo users + public settings created, default language seeded/kept, unknown language refused, platform refused | none |
| tests/Feature/ManualDatabaseProvisionerTest.php (46) | 4 | default provisioner creates databases, manual mode selected by config, unreachable database fails without leaking the password, drop leaves database alone | PostgreSQL (pgsql_admin, CREATEROLE/CREATEDB) |
| tests/Feature/PostgresDatabaseProvisionerTest.php (71) | 2 | role+database created idempotently and dropped, unsafe identifiers rejected | PostgreSQL |
| tests/Integration/TenantIsolationTest.php (498) | 13 | tenants served on their own hosts; data, tokens, learner insights, identity providers, SAML, SCIM, social login, LTI keys, layout topics, LiaScript, interactive packages, course-builder sessions, course-as-code endpoints do not cross tenants | heaviest: multi-domain (several hosts + env files), PostgreSQL, full app stack |
| tests/Integration/StorageIsolationTest.php (268) | 6 | tenant keys work on own bucket and are refused on others, no public-read policy blocks reads, public read still open, rotation/pruning change which keys work, delete removes identity+keys, keys never in command output | object store (S3/SeaweedFS) |
| tests/Integration/RedisKeyPurgerTest.php (38) | 1 | purges only the prefix with both clients (phpredis and predis) | Redis |
| tests/Unit/TenantNamingTest.php (160) | 13 | port handling, resource-name derivation, demo slug length limit, unique secrets, env-value isolation, content-origin forms, bucket public URL pattern/fallback, H5P internal token, invalid slugs, dotenv quoting | none |
| tests/Unit/SeaweedFsIdentityProvisionerTest.php (195) | 11 | ensure creates identity/policy/key, policy grants bucket only, keeps known key, re-issues unknown key + prunes, rotate adds key, prune deletes others, revoke removes all, missing identity ignored, API failure message shape, credentials redaction, user name derivation | none (fake IamClient) |
| tests/Unit/H5PServiceConfigExporterTest.php (157) | 6 | exports only the service's keys, remove deletes files, root hand-over, disabled without directory, host traversal rejected, command exports platform + tenants | none (temp dirs) |
| tests/Unit/S3BucketProvisionerTest.php (121) | 6 | create with policy, no policy when store has none, config turns policy off, existing bucket not recreated, delete ignores missing, delete empties+removes | none (fake S3 client) |
| tests/Unit/ProcessTenantCommandRunnerTest.php (75) | 3 | runs artisan for the tenant without inheriting platform env, scrubs keys of both env files, failure throws with output | none (child php process) |
| tests/Unit/TenantModelTest.php (53) | 3 | secrets encrypted at rest, hidden from serialisation, steps recorded | none |
| tests/Unit/InitKeysScriptTest.php (98) | 5 | `api/init-keys.sh` (repository file, outside the package): missing Passport keys never regenerate APP_KEY, env APP_KEY counts as set, empty APP_KEY generated once, nothing runs when both keys exist, domain judges its own env file | shell |
| tests/Unit/PassportKeyPermissionsTest.php (46) | 2 | key files get Passport-accepted modes, missing files skipped | none |
| tests/Unit/RootFilePermissionsTest.php (37) | 2 | repository root files (supervisord/artisan umask; init.sh, init_multidomains.sh setgid after chown) — outside the package | shell |

Outside the package: `api/tests/S3Compat/S3CompatibilityTest.php` exercises SeaweedFsIdentityProvisioner + StorageCredentials against a real SeaweedFS; `api/tests/Integrations/QueueRetryAfterConfigTest.php` checks the two jobs' queue routing.

## Proposed task split

Package base `1011` (see `port/tasks/101100-plan-tenancy.md`). Go package directory: `api-go/tenancy/`. Line counts are PHP lines from the package listing.

1. **101101 — migrations+models** (`needs:` none). Files: the 8 migrations (353), `src/Models/Tenant.php` (138), `TenantOperation.php` (127), `TenantTemplate.php` (29), `TenantDerivation.php` (31), `TenantUpgradeStep.php` (27), `src/Storage/StorageCredentials.php` (53), `src/Support/TenantContext.php` (19), `src/Support/TenantNaming.php` (192), `src/Support/PassportKeyPermissions.php` (33), `src/Support/StorageOwnership.php` (42). Total 1,044. Go: the 5 tables (platform-DB-only migrations), the 5 models with encrypted casts and hidden fields, StorageCredentials value type, TenantNaming (slug validation, resource-name patterns, envValues map), TenantContext, key-permission and ownership helpers. Port tests: `tests/Unit/TenantModelTest.php` (53), `tests/Unit/TenantNamingTest.php` (160), `tests/Unit/PassportKeyPermissionsTest.php` (46).
2. **101102 — services: contracts, provisioner, lifecycle, templates, derivations** (`needs:` 101101). Files: `src/Services/Contracts/*` (143), `src/Services/TenantProvisioner.php` (319), `TenantLifecycle.php` (159), `TenantTemplates.php` (96), `TenantDerivations.php` (77), `src/Support/RedisKeyPurger.php` (82). Total 876. Go: the 6 contracts, TenantProvisioner (STEPS, provision/syncRuntime/deprovision, commerce channel, storage-key rotation), TenantLifecycle (prepare/applyEnv/delete), TenantTemplates, TenantDerivations, RedisKeyPurger.
3. **101103 — services: infrastructure (object store, IAM, child process, multidomain, database provisioners, H5P export)** (`needs:` 101101). Files: `src/Services/S3BucketProvisioner.php` (83), `SeaweedFsIdentityProvisioner.php` (185), `ProcessTenantCommandRunner.php` (70), `MultidomainRegistry.php` (81), `PostgresDatabaseProvisioner.php` (65), `ManualDatabaseProvisioner.php` (44), `NullCommerceChannelProvisioner.php` (24), `NullStorageIdentityProvisioner.php` (31), `H5PServiceConfigExporter.php` (197). Total 780. Go: AWS SDK S3/IAM clients, child-process artisan runner with env scrubbing, multidomain registry (env files + cached-bootstrap invalidation), both database provisioners, null provisioners, atomic H5P config export. Port tests: `tests/Unit/S3BucketProvisionerTest.php` (121), `tests/Unit/SeaweedFsIdentityProvisionerTest.php` (195), `tests/Unit/ProcessTenantCommandRunnerTest.php` (75), `tests/Unit/H5PServiceConfigExporterTest.php` (157), `tests/Feature/ManualDatabaseProvisionerTest.php` (46), `tests/Feature/PostgresDatabaseProvisionerTest.php` (71).
4. **101104 — jobs, upgrade registry, scheduler commands** (`needs:` 101102, 101103). Files: `src/Jobs/ProvisionTenantJob.php` (68), `DeleteTenantJob.php` (60), `src/Upgrade/UpgradeSteps.php` (87), `UpgradeStep.php` (21), `UpgradeContext.php` (37), `DefaultUpgradeSteps.php` (37), `src/Console/UpgradeCommand.php` (206), `ScheduleLoopCommand.php` (119), `WorkOnceCommand.php` (55). Total 690. Go: both durable jobs (long-job queue routing, tries=1, timeout 1800), the upgrade registry + ulams:upgrade, schedule-loop with the per-minute cache lock, work-once. Port tests: `tests/Feature/UpgradeCommandTest.php` (212), `tests/Feature/ScheduleLoopCommandTest.php` (110), `tests/Feature/WorkOnceCommandTest.php` (91).
5. **101105 — tenant artisan commands** (`needs:` 101102, 101103). Files: `src/Console/CreateTenantCommand.php` (121), `DeleteTenantCommand.php` (48), `ListTenantsCommand.php` (42), `SyncTenantEnvCommand.php` (68), `SetTenantEnvCommand.php` (52), `SeedTenantDemoCommand.php` (116), `EnsureTenantBucketsCommand.php` (44), `CommerceChannelCommand.php` (55), `ExportH5PServiceConfigCommand.php` (58), `TemplateCommand.php` (60), `RecreateViewsCommand.php` (62). Total 726. Go: the 11 remaining commands (all platform-only except seed-demo and recreate-views). Port tests: `tests/Feature/CreateTenantCommandTest.php` (370), `TenantTemplateTest.php` (148), `DerivedTenantTest.php` (155), `SeedTenantDemoCommandTest.php` (84), `CommerceChannelTest.php` (177).
6. **101106 — handlers+routes: platform tenants (read)** (`needs:` 101102). Files: `src/Http/Controllers/PlatformTenantController.php` index/show/derived (part of 151), `src/Http/Requests/ListPlatformRequest.php` (8), `PlatformRequest.php` (21), `src/Http/Resources/TenantResource.php` (37), `src/Http/Middleware/EnsurePlatformApi.php` (25), `src/routes.php` group skeleton (31). ~280. Go: the route group with EnsurePlatformApi + auth + throttle:ulams-platform, platform_admin authorization, GET tenants, GET tenants/{slug}, GET tenants/{slug}/derived, TenantResource JSON shape (no secrets, env_override_keys only).
7. **101107 — handlers+routes: platform tenants (write)** (`needs:` 101104, 101106). Files: PlatformTenantController store/env/destroy (part of 151), `CreatePlatformTenantRequest.php` (34), `SetPlatformTenantEnvRequest.php` (43), `DeletePlatformTenantRequest.php` (18), `TenantOperationResource.php` (34). ~280. Go: POST tenants (202 + operation + queued ProvisionTenantJob, derivation registration, conflict 409), PATCH tenants/{slug}/env, DELETE tenants/{slug} (confirm=slug, derived-children 409, queued DeleteTenantJob), TenantOperationResource JSON shape.
8. **101108 — handlers+routes: templates** (`needs:` 101102). Files: `src/Http/Controllers/PlatformTemplateController.php` (61), `SavePlatformTemplateRequest.php` (31), `TenantTemplateResource.php` (33), `Swagger/PlatformTemplateSwagger.php` (62, reference only). ~190. Go: GET/POST/GET/{slug}/DELETE templates (4 routes), 200-vs-201 on update-vs-create, TenantTemplateResource shape.
9. **101109 — handlers+routes: operations + metrics + RejectUnknownHost** (`needs:` 101101). Files: `src/Http/Controllers/PlatformOperationController.php` (31), `MetricsController.php` (52), `src/Observability/TenantMetrics.php` (49), `src/Http/Middleware/RejectUnknownHost.php` (63). ~200. Go: GET operations, GET operations/{id} (2 routes), GET /metrics (platform host + CIDR/bearer-token gate, plain-text 404), the tenant metrics gauges, the global RejectUnknownHost middleware. Port tests: `tests/Feature/RejectUnknownHostTest.php` (74).
10. **101110 — provider, config, wiring** (`needs:` 101104–101109). Files: `src/UlamsTenancyServiceProvider.php` (127), `src/config.php` (147). Total 274. Go: service registration (singletons per config: database/bucket/identity/command-runner provisioners, H5P exporter), config merge/publish, rate limiter `ulams-platform` (60/min), DefaultUpgradeSteps registration, metrics registration on the platform host, command registration.
11. **101111 — tests: API** (`needs:` 101106–101110). Files: `tests/Feature/PlatformApiTest.php` (329), `tests/Feature/PlatformTemplateApiTest.php` (147). Total 476. Go feature tests for both API surfaces incl. the 404-when-off behaviour, permission gate, secrets never exposed, operation polling.
12. **101112 — tests: isolation** (`needs:` 101101–101110). Files: `tests/Integration/TenantIsolationTest.php` (498), `tests/Integration/StorageIsolationTest.php` (268), `tests/Integration/RedisKeyPurgerTest.php` (38). Total 804. Go integration tests (multi-host, object store, Redis); needs a timeout per test. If the Go side exceeds ~600 lines, split TenantIsolationTest into its own task.
13. **101199 — review** (`needs:` all). Per TASK-FORMAT.

Not ported as package code: `tests/Unit/InitKeysScriptTest.php` and `tests/Unit/RootFilePermissionsTest.php` test repository shell scripts (`api/init-keys.sh`, supervisord/init scripts), not package PHP.

## Unknowns

- The exact JSON envelope of `UlamsBaseController::sendResponse/sendError` (core package) was not read; controllers also build raw `response()->json(['success'=>false,'message','code','data'])` bodies for 409 conflicts (`code: operation_in_progress`, `has_derived_tenants`).
- `Swagger/PlatformTenantSwagger.php` (105 lines) was only sampled (annotations mirror the other two interfaces); it may carry additional response schemas.
- Which package provides `ulams:lti:rotate-keys`, `meetings:purge-frames` and the `webinars`/`stationary_events` tables was not verified (only the command names matter for the upgrade registry).
- `tests/Unit/InitKeysScriptTest.php` and `RootFilePermissionsTest.php` internals were not read beyond their targets; their coverage notes come from test-method names.
- The `queue.long_job` connection names resolve at runtime from `QUEUE_CONNECTION` (api/config/queue.php:37-39); the concrete connection used in production depends on the deployment env.
- `TenantMetrics` queue names come from `Ulams\Core\Observability\CoreMetrics::queues()` (core package), whose list was not read.

INVENTORY-COMPLETE