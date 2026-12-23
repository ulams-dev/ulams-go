# Deviations: api-go/tenancy

Deliberate differences between the Go port (`api-go/tenancy/`) and the PHP
package (`api/packages/tenancy/`). Each entry names the PHP behaviour, the Go
behaviour, and why. Written for task 000030 (tenant registry and host
resolver); later tenancy tasks append to this file.

## 1. The host is lower-cased

- **PHP** — `RejectUnknownHost::hostOf`
  (`src/Http/Middleware/RejectUnknownHost.php`) strips the port with
  `preg_replace('/:\d+$/', '', $host)` but does **not** lower-case: "Not
  normalised on purpose: the env file lookup is case-sensitive too." The host
  is matched against `.env.<host>` file names and `config('domain.domains')`.
- **Go** — `ResolveHost` (`tenancy/middleware.go`) lower-cases the host in
  `normalizeHost`.
- **Why** — the Go port matches the host against the platform database's
  `tenants` table (`api_host`, `front_host`, `admin_host`), whose values are
  stored lower-cased. There is no case-sensitive env-file lookup to preserve.

## 2. No `app()->domain()` shortcut

- **PHP** — `hostOf` first returns `(string) $app->domain()` when the
  application has a `domain` method and is not running unit tests; the
  header parsing is only the fallback.
- **Go** — `ResolveHost` always parses `X-Forwarded-Host` (first value), then
  `Host`.
- **Why** — the Go port does not use `gecche/laravel-multidomain`, so there is
  no current-domain accessor. Host resolution is derived from the request
  headers alone.

## 3. "Known host" is the tenants table, not an env file

- **PHP** — `RejectUnknownHost::isKnown` is
  `in_array($host, platform_hosts, true) || $this->domains->isRegistered($host)`.
  `MultidomainRegistry::isRegistered`
  (`src/Services/MultidomainRegistry.php`) is true only when the host is in
  `config('domain.domains')` **and** `is_file(envFilePath)` — the `.env.<host>`
  file provisioning writes.
- **Go** — `Identify` (`tenancy/middleware.go`) passes a host that is a
  platform host or that `Registry.Lookup` resolves to a tenant whose `status`
  column is `active` (`Tenant.Active`).
- **Why** — the Go port replaces the laravel-multidomain env-file registry with
  the platform database's `tenants` table. "Provisioned and serving" is the
  `status` column, not the presence of a file. An inactive tenant (status
  `provisioning` or `failed`) gets the same 404 as an unknown host, matching
  the PHP behaviour where a host without an env file is rejected.

## 4. Resolved tenants are cached in memory

- **PHP** — no in-memory cache. `isRegistered` reads `config('domain.domains')`
  and stats the env file on every request.
- **Go** — `Registry` (`tenancy/registry.go`) caches each resolved tenant for
  `cacheTTL` (60 seconds); `Forget(host)` drops it early. A host no tenant owns
  is **not** cached, so a tenant provisioned under it is found on the next
  request.
- **Why** — the Go port reads the platform database instead of files, so it
  caches the answer briefly to avoid a query per request. This is the only
  stateful addition; it is process-local and safe for concurrent use.

## 5. The migration guards on the table, not on the process role

- **PHP** — `create_tenants_table`
  (`database/migrations/2026_10_08_000000_create_tenants_table.php`) returns
  early when `!TenantContext::isPlatform()` (i.e. `TENANT_SLUG` is set, the
  process serves a tenant) or when `tenants` already exists. The table lives in
  the platform database only.
- **Go** — `createTenantsTable` (`tenancy/migrations/migrations.go`) returns
  early when `schema.HasTable("tenants")`.
- **Why** — the Go application does not yet distinguish a platform process from
  a tenant process; task 000040 introduces per-tenant database connections. The
  `HasTable` guard keeps the migration idempotent until that distinction exists.

## 6. The `/up` liveness check is mostly redundant

- **PHP** — the middleware answers `if ($request->is('up')) return $next($request);`
  because the health route runs through the full middleware stack.
- **Go** — the framework answers GET/HEAD `/up` from the kernel
  (`web.Kernel.isHealthCheck`) **before** the handler pipeline, so `Identify`
  never sees a normal health probe. `Identify` still skips `r.URL.Path == "/up"`
  defensively; it only takes effect for non-GET/HEAD requests to `/up`.
- **Why** — the framework's health handling bypasses the middleware pipeline, so
  the explicit skip is a no-op for the common case but harmless and keeps the
  intent visible.

## 7. Proxy trust is set on the kernel

- **PHP** — a separate `TrustProxies` middleware (core, not tenancy) trusts the
  load balancer so `X-Forwarded-*` headers are honoured.
- **Go** — `bootstrap/app.go` sets `m.Proxies = []string{"*"}`. The Go kernel
  then keeps the forwarded headers and, when `X-Forwarded-Host` is a valid host,
  applies its first value to `r.Host`.
- **Why** — this matches the PHP trust-the-proxy behaviour. `ResolveHost` still
  reads `X-Forwarded-Host` directly so host resolution does not depend on the
  kernel having applied it.

## 8. Tenant pools are kept across requests

- **PHP** — every request is a fresh PHP-FPM process that reads the tenant's
  `.env.<host>` file (`TenantNaming::envFile` writes `DB_DATABASE`,
  `DB_USERNAME`, `DB_PASSWORD`; `DB_HOST`/`DB_PORT` come from the platform
  environment). The database connection lives and dies with the request; there is
  no pooling across requests.
- **Go** — `Pools` (`tenancy/pools.go`) keeps one connection pool per tenant for
  the process lifetime: opened lazily on first use (`db.Open`), `MaxConnections`
  5 per tenant, reused across requests, closed by a background reaper after 15
  minutes idle, and `Close()` shuts every pool down.
- **Why** — the Go server is long-lived, so reconnecting per request would be
  wasteful; the pool map is mutex-guarded and the idle reaper keeps the total
  connection count bounded however many tenants exist. The framework does not
  close registered services at shutdown, so `Close()` is called by tests
  (`tenancytest`) and process exit reclaims the rest.

## 9. The tenant URL is built from the platform DATABASE_URL

- **PHP** — provisioning writes the tenant's credentials into its env file; the
  host and port are inherited from the platform environment.
- **Go** — `Pools.tenantURL` takes the platform `DATABASE_URL`'s scheme, host
  and query options and combines them with the tenant's `db_name`, `db_user`
  and `db_password` (decrypted from the `tenants` row).
- **Why** — the same effective configuration without env files: the Go port has
  no per-tenant environment, only the platform database's `tenants` table.

## 10. The tenants table exists in every database

- **PHP** — `create_tenants_table` returns early when `TENANT_SLUG` is set, so
  the table lives in the platform database only.
- **Go** — one process serves all tenants and migrations run per database, so
  the `HasTable` guard (deviation 5) also creates an empty `tenants` table in
  tenant databases.
- **Why** — the Go port has no platform/tenant process distinction. The
  registry and `tenancy.Each` read the table through the platform connection;
  code holding a tenant-bound request context should use `tenancy.From(ctx)`
  for the tenant's identity instead of querying the table.

## 11. Run and Each replace the per-tenant process fan-out

- **PHP** — background work fans out through processes: `WorkOnceCommand` and
  `ScheduleLoopCommand` run one tenant per process with `TENANT_SLUG` set, and
  commands like `ulams:upgrade` iterate tenants and spawn per-tenant runs.
- **Go** — `tenancy.Run(ctx, tenant, fn)` binds a context to one tenant inside
  the single process; `tenancy.Each(ctx, fn)` visits every active tenant in
  turn, continues after an error in one tenant and returns the errors joined,
  labelled with the tenant slug.
- **Why** — one long-lived process needs no subprocess fan-out; `Run` and
  `Each` are the in-process equivalents. Task 000050 adds the queue middleware
  that carries the tenant id through job dispatch.

## 12. Tenant-aware jobs are opt-in middleware, not per-tenant processes

- **PHP** — background work fans out through processes: `WorkOnceCommand` and
  `ScheduleLoopCommand` run one tenant per process with `TENANT_SLUG` set, so every
  job that runs in a tenant process is automatically bound to that tenant's database.
- **Go** — one process serves all tenants. A job becomes tenant-aware by adding
  `tenancy.Bind` to its `Middleware()` method. The `Identify` middleware and
  `tenancy.Run` store the tenant id in the context as a hidden value
  (`tenancy.TenantIDKey`); the queue's payload carries the hidden values of the
  dispatching context into the job, and `Bind` reads them, loads the tenant from the
  platform database, and runs the handler on the tenant's database. A job dispatched
  without a tenant runs on the platform connection.
- **Why** — the Go framework's job middleware is per job type (a `Middleware()` method);
  there is no global job middleware, and a job's context is rebuilt by the worker, so
  the tenant cannot travel as a plain context value. Hidden context values are the
  framework's native way to carry dispatch-time context into a job.

## 13. The tenant cache is the platform cache store with a key prefix

- **PHP** — each tenant's env file sets `CACHE_PREFIX=<redis_prefix>cache`
  (`TenantNaming::envValues`), so the tenant's cache keys are prefixed within the
  shared store; the prefix comes from the tenant's `redis_prefix` column.
- **Go** — `tenancy.Cache(ctx)` returns the application's cache store with every key
  prefixed `tenant:<id>:` behind the application's own `CACHE_PREFIX`. The tenant's
  `redis_prefix` column is not used for cache isolation.
- **Why** — the Go port has one process and one cache configuration; prefixing keys
  with the tenant id gives the same isolation as the PHP prefix. A platform context
  gets the unprefixed default cache.

## 14. The tenant disk is built on demand, with a local fallback

- **PHP** — the tenant's env file sets `FILESYSTEM_DRIVER=s3`, `AWS_BUCKET=<bucket>`,
  `AWS_URL=<the bucket's public URL>`, and optionally the tenant's own
  `AWS_ACCESS_KEY_ID`/`AWS_SECRET_ACCESS_KEY` from its `storage_key`/`storage_secret`
  columns; without a key pair the platform keys apply (`TenantNaming::envValues`).
- **Go** — `tenancy.Disk(ctx)` builds an on-demand S3 disk: the platform's `s3` disk
  configuration with the tenant's bucket, and the tenant's key pair when the tenant row
  holds one. The endpoint, region, path style and public URL stay the platform's; there
  is no per-tenant `bucket_public_url` pattern yet. When the platform has no S3 disk or
  the tenant names no bucket, the tenant gets a local directory beneath
  `storage/app/tenants/<slug>`.
- **Why** — the Go port has no per-tenant env files, so the disk is built from the
  tenant row and the platform configuration at call time. The local fallback is what
  the tests use, because the test environment configures no S3 bucket.

## 15. The scheduler fans out in-process; one queue connection for now

- **PHP** — `ScheduleLoopCommand` runs the scheduler of one domain per process and
  claims each minute with a cache lock so replicas do not tick twice; jobs route over
  several connections (`queue.long_job.connection`, the builder and long-job
  connections of ADR 0083).
- **Go** — `tenancy.Schedule(fn)` runs `fn` once per active tenant in the single
  process through `tenancy.Each`; there is no per-minute lock yet, because one
  scheduler process serves all tenants. Jobs go over the framework's default
  `database` connection, whose `jobs` table lives in the platform database.
- **Why** — one long-lived process needs no per-domain fan-out. The builder and
  long-job connections belong to the provisioning task, which ports the jobs that
  need them.

## 16. Scope of the registry tables port

- **PHP** — the tenancy package's registry spans five tables: `tenants` plus
  `tenant_upgrade_steps`, `tenant_operations`, `tenant_templates` and
  `tenant_derivations`.
- **Go** — the `tenants` table, the `Tenant` model and `TenantContext` were
  already ported by tasks 000030–000050 (deviations 1–15 above). Task
  101101 adds the four remaining registry tables, their models, the
  `StorageCredentials` value type and the `Tenant` step-recording methods
  (`StorageCredentials`, `HasCompleted`, `MarkCompleted`, `Forget`).
- **Why** — one task per concern; the earlier tasks built the tenant registry
  and the host resolver first.

## 17. The migration guards replace the isPlatform check

- **PHP** — the four migrations return early when
  `!TenantContext::isPlatform()`, so the tables live in the platform database
  only.
- **Go** — each migration guards on its table's absence (`schema.HasTable`),
  the established pattern of deviations 5 and 10; the tables are therefore
  also created (empty) in tenant databases.
- **Why** — deviations 5 and 10 already cover the platform/tenant process
  distinction; the new migrations follow the same guard instead of
  duplicating it.

## 18. The operation id is the framework's ULID

- **PHP** — `TenantOperation::start` stores
  `strtolower((string) Str::ulid())` in the 26-character string primary key.
- **Go** — the `TenantOperation.ID` field carries the `db:",ulid"` tag; the
  framework generates a 26-character lowercase ULID (`str.ULID`) on create.
- **Why** — the framework's native key generator produces exactly the PHP
  shape (26 lowercase Crockford base-32 characters, time-ordered), so no
  third-party generator is needed and none is recorded in
  `port/DEPENDENCIES.md`.

## 19. Empty operation input is stored as an empty object

- **PHP** — `TenantOperation::start` defaults `$input` to `[]`, so an
  operation without input stores the JSON array `[]`.
- **Go** — `StartOperation` takes `map[string]any` and stores `{}` for nil
  input.
- **Why** — the Go callers build the input as a map (the PHP controller
  builds `array_filter([...])`, also a map); an empty map is the natural
  empty value. The column is nullable and the platform API (a later task)
  shapes the response.

## 20. Step timestamps are RFC 3339

- **PHP** — `markCompleted`, `recordStep`, `markSucceeded` and `markFailed`
  stamp `now()->toIso8601String()` (Carbon's `Y-m-d\TH:i:sP`, e.g.
  `2026-12-22T10:00:00+00:00`).
- **Go** — the methods stamp `date.Now(ctx).Format(time.RFC3339)` (e.g.
  `2026-12-22T10:00:00Z`).
- **Why** — both are ISO-8601/RFC 3339 and parse to the same instant; only
  the offset spelling differs (`Z` vs `+00:00`). `date.Now` reads the
  application's clock, so tests can move it.

## 21. StorageCredentials redaction covers Go's serialisation paths

- **PHP** — `StorageCredentials` redacts the secret in `__debugInfo`,
  `jsonSerialize`, `__toString` and `__serialize` (native serialization).
- **Go** — `StorageCredentials` redacts it in `String()` (and therefore fmt's
  `%v`), `GoString()` (`%#v`) and `MarshalJSON`.
- **Why** — Go has no native object serialization; `MarshalJSON` is the
  counterpart of `jsonSerialize`/`__serialize`, and `String`/`GoString` cover
  the debug paths. The secret leaves the type only through `Secret()`.

## 22. The naming layer reads the environment directly until task 101119

- **PHP** — `TenantNaming` reads `config('ulams_tenancy.*')`; the config
  file (`src/config.php`) reads the environment through `env()` with the PHP
  defaults.
- **Go** — `tenancy/naming.go` reads the process environment directly
  (`os.LookupEnv`) with the same defaults: `TENANCY_SCHEME` http,
  `{slug}.localhost`, `{slug}.app.localhost`, `{slug}.admin.localhost`,
  `{slug}.content.localhost`, `{slug}.ulams.app`, `ulams_{slug}`,
  `ulams-{slug}`, `ulams_{slug}_`, `http://storage.localhost`, null and
  `secret`. The functions take a `context.Context` they do not read yet.
- **Why** — the full config merge is task 101119; until then the naming
  functions read the environment directly (the framework exports the `.env`
  variables into the process environment at startup). The context parameter
  lets 101119 switch the source to the package `Config` without touching the
  call sites. Tests set the variables with `t.Setenv`.
  (Task 101119 replaced this — see deviation 81: the naming functions read
  the package `Config` service, falling back to a fresh environment read for
  a bare context.)

## 23. TENANCY_PORT=0 is rejected, not ignored

- **PHP** — `config('ulams_tenancy.port')` reads `env('TENANCY_PORT') ?:
  null`. Laravel's `env()` parses numeric strings into numbers, so
  `TENANCY_PORT=0` becomes int 0 and the `?:` turns it back into null: the
  port is ignored. A config value of 0 (which the unit test sets directly)
  fails the 1–65535 range check instead.
- **Go** — `Origin` parses `TENANCY_PORT` with `strconv.Atoi`; `"0"` fails
  the range check and `Origin` answers `TENANCY_PORT must be between 1 and
  65535.`. An unset or empty variable means no port, the `?: null` parity.
- **Why** — the ported unit test
  (`testDefaultPortsRemainCanonicalAndInvalidPortsAreRejected`) expects port
  0 to be rejected; the Go port reads the environment directly, so 0 arrives
  as a value and is rejected. The PHP env path that silently ignores `"0"`
  is the only reachable difference.

## 24. NewTenantAttributes returns a typed struct

- **PHP** — `TenantNaming::newTenantAttributes` returns an array of
  attributes.
- **Go** — `tenancy.NewTenantAttributes` returns a `TenantAttributes` struct
  with the same fields; the secrets are plain — the `Tenant` model's
  encrypted casts encrypt them on save, the way the PHP model's encrypted
  casts do. `Steps` is an empty map, the PHP `[]`.
- **Why** — Go has no mixed-type array; the struct is the typed counterpart
  and the provisioning task builds the `Tenant` row from it.

## 25. StorageOwnership.HandOver is a no-op for non-root processes

- **PHP** — `StorageOwnership::handOver` applies the Passport key modes,
  then, when the process is root, chowns the tenant storage directory and
  every item inside it to the owner of `storage_path()` (skipping when the
  owner is root or unreadable).
- **Go** — `tenancy.HandOverStorage` applies the key modes whenever the
  directory exists; the chown runs only when `os.Geteuid() == 0` and is a
  no-op otherwise. `os.Chown` sets owner and group in one call, the PHP
  chown+chgrp pair; the per-item chown errors stay suppressed, the PHP `@`.
- **Why** — a Go process usually is not root; the root check is kept so the
  hand-over behaves like the PHP one when it runs as root.

## 26. ApplyPassportKeyPermissions surfaces chmod errors

- **PHP** — `PassportKeyPermissions::apply` suppresses the chmod errors with
  `@chmod`.
- **Go** — `tenancy.ApplyPassportKeyPermissions` returns a chmod error;
  missing files are skipped, the `is_file` parity.
- **Why** — a failed chmod means Passport refuses the key file; surfacing
  the error lets the caller (provisioning, the storage hand-over) react
  instead of failing later on an unreadable key.

## 27. The five service contracts are Go interfaces in the tenancy package

- **PHP** — `src/Services/Contracts/` declares six container contracts the
  provisioner and the infrastructure services are written against
  (BucketProvisionerContract, CommerceChannelProvisionerContract,
  DatabaseProvisionerContract, DomainRegistryContract,
  StorageIdentityProvisionerContract, TenantCommandRunnerContract).
- **Go** — five of them stay inside the package as the exported interfaces
  `BucketProvisioner`, `DatabaseProvisioner`, `DomainRegistry`,
  `StorageIdentityProvisioner` and `TenantCommandRunner`
  (`tenancy/contracts.go`), each method taking `ctx context.Context` first.
  The demo, policy-lifecycle and course-builder packages read the command
  runner with `tenancy.CommandRunnerFrom(ctx)` — `app/tenancy` is a shared
  package, so no contracts entry is needed. The default
  `TenantCommandRunner` the package registers is a stub answering a
  not-wired-yet error until task 101105 replaces it with the in-process
  runner.
- **Why** — Go has no container; the interfaces are the contracts. The six
  PHP contracts split five-to-one: only the commerce channel contract is
  implemented outside the package (by commerce-sylius), so only it crosses
  the boundary into `app/contracts`.

## 28. contracts.CommerceChannelProvisioner carries plain data

- **PHP** — `CommerceChannelProvisionerContract::ensure(Tenant $tenant,
  string $webhookUrl, string $webhookSecret)` and
  `disable(Tenant $tenant)` take the `Tenant` model.
- **Go** — `contracts.CommerceChannelProvisioner` takes the tenant slug and
  the URLs (`Ensure(ctx, tenantSlug, webhookURL, webhookSecret string)`,
  `Disable(ctx, tenantSlug string)`); the provider copies the fields it
  needs. The tenancy package registers the null implementation as the
  default (task 101105); the commerce-sylius package's second `Provide`
  replaces it, the way the PHP container's last binding wins.
- **Why** — the contracts rule (port/CONTRACTS.md): no model in a contract,
  because `app/contracts` imports nothing from other `api-go` packages and
  so cannot name `tenancy.Tenant`.

## 29. The Redis purger scans the two connections and answers zero without Redis

- **PHP** — `RedisKeyPurger::purge` connects with a raw client (no platform
  key prefix), selects the default and the cache database of the default
  connection (`array_unique`), and throws when the server is unreachable —
  the phpredis/Predis connect throws. It answers 0 only when the configured
  client is unknown or the phpredis extension is missing.
- **Go** — `tenancy.PurgeRedisKeys` SCANs and DELs the framework's `default`
  and `cache` Redis connections (each carries its own configured database,
  and the framework's clients carry no application key prefix, so the tenant
  prefix matches as-is). It pings each connection first and skips the one
  that does not answer, so a deployment without a Redis server gets
  `(0, nil)` instead of an error.
- **Why** — the framework's Redis clients are per-connection with their own
  databases, so there is no SELECT to do; and deleting a tenant must not
  fail over a cache that was never there. The PHP "unknown client → 0"
  branch extends to "unreachable server → 0". When both connections point
  at the same database the second pass finds nothing, the same effect the
  PHP `array_unique` has.

## 30. The template, derivation and purger services are package-level functions

- **PHP** — the `TenantTemplates`, `TenantDerivations` and `RedisKeyPurger`
  service classes with instance methods.
- **Go** — `FindTemplate`/`SaveTemplate`/`DeleteTemplate`
  (`tenancy/templates.go`), `RegisterDerivation`/`ActiveDerivationsOf`/
  `MarkDerivationDeleted` (`tenancy/derivations.go`) and
  `PurgeRedisKeys` (`tenancy/redis_purger.go`). The derivation quota reads
  `TENANCY_MAX_DERIVED_PER_PARENT` from the environment with the PHP default
  5, the way naming.go reads the environment until task 101119 consolidates
  the config (deviation 22).
- **Why** — Go has no service classes; the package-level functions are the
  established pattern of this package (naming.go, operation.go), and the
  names carry the resource so they read at the package level.

## 31. The provisioning steps run in-process on tenant-bound contexts

- **PHP** — `TenantProvisioner::runStep` shells every step out to a child
  `php artisan <command> --domain=<host>` process through the
  `TenantCommandRunnerContract`, so each step boots a fresh process carrying
  the tenant's `.env`.
- **Go** — the steps run in-process (`tenancy/provisioner.go`). `Provision`
  runs on the platform context, where the tenant row lives; the steps that
  touch the tenant database (`migrate`, `passport_client`, `permissions`,
  `lti_keys`, `demo`) wrap their work in `tenancy.Run`, so their queries land
  on the tenant's pool. The `lti_keys` and `demo` steps delegate to the
  commands other packages register with `TenantCommands.Register`; a step is
  skipped without recording while the package that owns its command is not
  ported.
- **Why** — one long-lived process needs no per-tenant child process.
  Deviation 11 already establishes `Run`/`Each` as the in-process replacement
  for the process fan-out; this extends it to the provisioning steps.

## 32. The migrate step drives db.Migrator on the tenant pool

- **PHP** — the `migrate` step runs `php artisan migrate --domain=<host>`; the
  child process boots with the tenant's `.env`, so the migrator runs against
  the tenant's database.
- **Go** — the framework's migrate command only serves config-declared
  connections, and a tenant pool is a dynamic connection that is not in the
  config. The step therefore drives
  `db.Migrator{DB: db.From(ctx), Migrations: tenantMigrations}.Migrate(ctx)`
  directly on the tenant-bound context. `bootstrap.Options` records the
  migration list with `SetTenantMigrations(laravel.Migrations(options))` — the
  same list `laraveltest.RefreshDatabase` runs on the platform database, so
  every tenant database gets the same schema.
- **Why** — the migrate command's `--database=<name>` flag only names
  connections the config declares; the tenant pool is opened per tenant at
  runtime. Driving `db.Migrator` directly on the tenant-bound context is the
  way to run the application's migrations on a tenant pool.

## 33. The passport_keys step generates the RSA key pair itself

- **PHP** — the `passport_keys` step runs `php artisan passport:keys --force`
  and reads the files back; the Passport package generates the key pair.
- **Go** — the passport package (`api-go/passport`) only parses a key pair
  (`jwt.ParseRSAPrivateKeyFromPEM`, `jwt.ParseRSAPublicKeyFromPEM`); it
  exposes no generation. The step generates an RSA 2048 pair itself and encodes
  it the way Passport 13 stores it: the private key as a PKCS#1 PEM ("RSA
  PRIVATE KEY", which `jwt.ParseRSAPrivateKeyFromPEM` reads) and the public key
  as a SubjectPublicKeyInfo PEM ("PUBLIC KEY"), written with the key-permission
  modes of task 101102.
- **Why** — the passport package does not expose key-pair generation, so the
  step generates the pair; the encoding matches what the passport package
  parses back.

## 34. The H5P export is called through a declared interface before task 101107

- **PHP** — the provisioner calls `H5PServiceConfigExporter` (the H5P package's
  service) to write a tenant's H5P configuration after provisioning and to
  remove it when the tenant is deleted.
- **Go** — task 101107 builds the exporter. The provisioner declares the
  `H5PConfigExporter` interface (`ExportTenant`, `Remove`) in
  `tenancy/provisioner.go` and calls it through `optionalService`; with no
  implementation installed the call is skipped.
- **Why** — the exporter does not exist yet. Declaring the interface now and
  calling it through an optional service lets the provisioner work before task
  101107 lands; the call site is one optional service that task fills in.

## 35. Cross-package step calls use contracts and a local model to avoid import cycles

- **PHP** — the `permissions` step calls the permissions package's sync and the
  `passport_client` step runs the passport package's `passport:client
  --personal`; the container resolves the services, so no import constraint
  applies.
- **Go** — Go forbids import cycles, and both `permissions` and `passport`
  import `tenancy`, so `tenancy` cannot import them back. The `permissions`
  step calls `contracts.PermissionsSync`, an interface in `app/contracts` that
  the permissions package provides; the `passport_client` step inserts the
  client row through a local `oauthClient` model that mirrors `passport.Client`
  (table `oauth_clients`).
- **Why** — the import-cycle rule (port/CONTRACTS.md) forces the contracts
  interface and the local model; the local model mirrors the passport package's
  client fields, so the inserted row matches what `passport:client --personal`
  creates.

## 36. The command runner is in-process, not a child `php artisan` process

- **PHP** — `ProcessTenantCommandRunner`
  (`src/Services/ProcessTenantCommandRunner.php`) spawns
  `php <basePath>/artisan <arguments> --no-interaction --domain=<host>` in a
  child process with a 900 s timeout and a scrubbed environment: every key of
  `.env` and `.env.<host>` plus `$_ENV` is unset, keeping only
  PATH/HOME/USER/HOSTNAME/TMPDIR/LANG/TERM, so the child boots with the
  tenant's env file and nothing the platform process inherited. A failing
  command throws a `RuntimeException` carrying the exit code and the combined
  output.
- **Go** — `inProcessCommandRunner` (`tenancy/command_runner.go`) resolves
  the tenant by host with the registry, binds it with `tenancy.Run` and calls
  the named command on the application with `laravel.App.Call` — the
  `Artisan::call` equivalent. The application is reached with
  `laravel.ServicesOf[*laravel.App]`: `app/services.New` registers the
  application itself as a service, so package code reads it from the context
  it carries; there is no global container. A failing command answers an
  error carrying the combined output, the PHP `RuntimeException`.
- **Why** — one long-lived process needs no child process (deviation 11 and
  31 establish `Run`/`Each` as the in-process replacement for the process
  fan-out). The env scrubbing has no in-process counterpart: one process
  shares one environment, and a tenant's values come from its row's
  `env_overrides`, not from a child process's env. The 900 s timeout has no
  counterpart either: the command runs on the caller's context, which the
  caller bounds.

## 37. The domain registry is the tenants table, not the multidomain env files

- **PHP** — `MultidomainRegistry`
  (`src/Services/MultidomainRegistry.php`) wraps the laravel-multidomain
  `domain:add`/`domain:remove` commands: it writes a `.env.<host>` file per
  domain, keeps a per-host storage directory
  (`storage/<host with underscores>`), answers registration from the domain
  list plus the env file, and drops the cached config/routes/events of the
  domain.
- **Go** — `tenantsDomainRegistry` (`tenancy/domain_registry.go`):
  `IsRegistered` is the registry resolving the host to an active tenant
  (deviation 3); `StoragePath` is the tenant's storage directory
  `storage/app/tenants/<slug>`, the `tenancy.Disk` local fallback root
  (deviation 14), keyed by the tenant slug instead of the host; `Add` records
  the env values on the tenant's `env_overrides` column and creates the
  storage directory — there is no `.env.<host>` file to write; `Remove` is
  the inverse. The cached-bootstrap drop has no counterpart: the Go port
  caches nothing per host.
- **Why** — deviations 3 and 9 already establish the tenants table as the
  replacement for the per-host env files; this extends them to the
  `DomainRegistryContract`. The PHP `storagePath` keys the directory by the
  host with underscores; the Go port keys it by the tenant slug, the same
  directory `tenancy.Disk` falls back to, so one tenant has one storage
  directory.

## 38. The pgsql_admin connection is registered from the DB_ADMIN_* environment

- **PHP** — `config/database.php` declares the `pgsql_admin` connection with
  `host`/`port`/`database`/`username`/`password` from
  `env('DB_ADMIN_*', env('DB_*', <php default>))`; the provisioner reaches it
  with `config('ulams_tenancy.admin_connection', 'pgsql_admin')`.
- **Go** — the tenancy package's `Register` registers the named connection
  `TENANCY_ADMIN_CONNECTION` (default `pgsql_admin`) in
  `cfg.Database.Connections` with the URL `adminConnectionURL`
  (`tenancy/database_provisioner.go`) builds from the same env names: every
  `DB_ADMIN_*` setting falls back to its `DB_*` counterpart and then to the
  PHP default (`127.0.0.1`, `5432`, `postgres`, `default`, `secret`). The
  Postgres provisioner reaches it with `db.Connection(ctx, "pgsql_admin")`.
  The connection name and the env names are the PHP ones; only the URL
  assembly differs, because the Go framework takes a connection URL, not
  driver settings.
- **Why** — the task keeps the PHP env names so an existing deployment's
  `DB_ADMIN_*` variables configure the Go port unchanged. The Go
  application's own database is configured with `DATABASE_URL`, not the
  `DB_*` names; the admin connection is the one place the PHP names still
  apply. The implementation selection reads `TENANCY_DATABASE_PROVISIONER`
  from the environment in `Register` with the PHP default `admin`, the
  pattern deviation 22 establishes until task 101119 consolidates the
  config; `SelectDatabaseProvisioner` is the exported selection helper task
  101119 calls to replace the service.

## 39. The null provisioners are services; the commerce null is a read-time fallback

- **PHP** — the container binds `NullCommerceChannelProvisioner` and
  `NullStorageIdentityProvisioner` as the defaults; a configured provider
  replaces the binding.
- **Go** — the tenancy package's `Register` registers both as application
  services (task 101119 replaces them per config). The storage identity
  provisioner is read with `optionalService`, so the null is simply the
  registered default. The commerce provisioner is read through
  `contracts.Use`, which a provider package replaces with its own `Provide`;
  the null is therefore registered as a service the provisioner falls back
  to when no package provided the contract
  (`commerceProvisioner`, `tenancy/provisioner.go`). A test fake that
  Provides the contract always wins, the way the PHP container's last binding
  does.
- **Why** — `contracts.Provide` is last-wins, so a null Provided by the
  tenancy package would replace a fake a test provides after it; the service
  fallback keeps the fake winning regardless of package order while the null
  stays the default when no provider is installed.

## 40. The object store is reached through aws-sdk-go-v2

- **PHP** — `S3BucketProvisioner` and `SeaweedFsIdentityProvisioner` talk to
  the store through `aws/aws-sdk-php` (`Aws\S3\S3Client`, `Aws\Iam\IamClient`).
- **Go** — `tenancy/s3_provisioner.go` and `tenancy/seaweedfs_identity.go`
  use `github.com/aws/aws-sdk-go-v2` (`service/s3`, `service/iam`,
  Apache-2.0, recorded in `port/DEPENDENCIES.md`). The framework signs S3
  requests itself for file disks, but its signer is internal to
  `go.laravel.com` (`internal/aws`) and exposes no bucket-level operations
  (HeadBucket, CreateBucket, PutBucketPolicy, DeleteBucket, ListObjectsV2,
  DeleteObjects) nor the SeaweedFS embedded IAM, so it is not reusable from
  app code and the calls are not hand-rolled. The Go SDK's static credentials
  provider rejects an empty key pair, which the PHP SDK accepts and signs
  with; `s3Credentials` answers an empty pair as configured so an
  unconfigured store still gets signed requests.
- **Why** — the task's library candidate; the SDK covers every operation the
  two provisioners need, parses the store's error codes the way
  `aws/aws-sdk-php` does, and its ListObjectsV2 paginator plus batched
  DeleteObjects reproduce the PHP SDK's `deleteMatchingObjects`.

## 41. The object-store tests fake the store at the HTTP level

- **PHP** — the unit tests fake the SDK itself: a `MockHandler` records the
  command names and answers queued `Result`s, so no HTTP is involved.
- **Go** — `s3_provisioner_test.go` and `seaweedfs_identity_test.go` point
  the real SDK clients at an `httptest` server that speaks the minimal S3 XML
  and IAM query-protocol XML: the fake records every request as the command
  name (or the action plus its form arguments) the PHP handler records and
  answers the queued responses in order. The port introduces no interface
  seam: the provisioners hold the concrete SDK clients.
- **Why** — the httptest fake walks the real signing, protocol serialisation
  and error-deserialisation path while recording the same command sequences
  the PHP assertions check. The credentials-redaction test of the PHP file is
  already ported: `TestStorageCredentialsRedactTheSecret` (models_test.go,
  task 101101) covers the StorageCredentials serialisation and
  `TestSeaweedFsIdentityCredentialsDoNotShowTheSecret` covers the credentials
  the provisioner issues.

## 42. The H5P exporter parses dotenv files with a hand-written parser

- **PHP** — `H5PServiceConfigExporter::filter` parses an env file with
  `Dotenv::parse` (vlucas/phpdotenv) and intersects the result with the
  service's `KEYS` list.
- **Go** — `H5PEnvFilter` (`tenancy/h5p_export.go`) parses with the small
  hand-written `parseDotenv`: `KEY=VALUE` lines, an optional `export `
  prefix, blank lines and `#` comments, single-quoted (literal) and
  double-quoted values with the `\n \r \t \" \\ \$` escapes, inline ` #`
  comments on unquoted values, later keys replacing earlier ones in place.
- **Why** — Go has no phpdotenv equivalent. The parser covers the subset the
  H5P service's own parser documents (`api/h5p/src/tenancy/dotenv.ts`),
  which is the subset the PHP unit test exercises. Two differences from
  vlucas/phpdotenv: no `${VAR}` interpolation — an exported file carries the
  reference as-is and the H5P service expands it from the exported keys —
  and no multi-line quoted values, which the exporter's own output never
  carries.

## 43. The command's platform-only guard reads the context's tenant

- **PHP** — `ExportH5PServiceConfigCommand` refuses a tenant context with
  `TenantContext::isPlatform()` (the `ulams_tenancy.tenant_slug` config,
  `TENANT_SLUG` in the environment of the `--domain` child process).
- **Go** — `ExportH5PConfigCommand`
  (`tenancy/export_h5p_config_command.go`) refuses when `tenancy.From(ctx)`
  reports a tenant and exits with status 1, the PHP `FAILURE`. This is the
  first ported command with the guard; the Parity note below already maps
  `isPlatform()` to `From`'s false result.
- **Why** — the Go port has no per-tenant process: the in-process command
  runner binds a tenant with `tenancy.Run` before it reaches a command, so a
  context carrying a tenant is exactly the PHP `--domain` case, and a
  context without one is the platform.

## 44. The command iterates the tenants table instead of tenancy.Each

- **PHP** — the command iterates `Tenant::query()->orderBy('slug')->get()`
  behind a `Schema::hasTable` guard and skips the tenants whose `env` step
  is not done.
- **Go** — the command runs the same query on the platform context; the
  `HasTable` guard has no counterpart because the tenants table exists in
  every database (deviation 10). The task suggested `tenancy.Each`, but Each
  visits only the active tenants while PHP exports every tenant whose env
  step is done whatever its status, and Each binds each tenant's database
  pool while the domain registry's storage-path lookup reads the platform
  database's tenants table — a tenant-bound context would resolve it against
  the tenant database's empty copy (deviation 10).
- **Why** — the PHP filter is `hasCompleted('env')`, not the status column,
  and the export needs the platform connection for the registry lookup; the
  direct loop on the platform context reproduces both.

## 45. The per-tenant export reads `.env.<host>` files the Go port does not write

- **PHP** — the multidomain registry writes a `.env.<host>` file per domain
  (deviation 37), so the exporter always finds the tenant's env file.
- **Go** — the domain registry stores the env values on the tenant row, so
  `<envDir>/.env.<host>` does not exist unless the deployment provides it.
  The exporter answers the PHP `Env file ... does not exist` error for a
  missing file: `ulams:h5p:export-config` reports it per tenant and carries
  on, and the provisioner fails the tenant's provisioning at the export.
- **Why** — the exporter is the faithful port of the PHP file-based
  exporter; the platform `.env` exists at the application base path, and a
  deployment that sets `H5P_SERVICE_CONFIG_DIR` provides the tenant files
  beside it. The exporter is registered unconditionally, the PHP container
  singleton: every method is a no-op without `H5P_SERVICE_CONFIG_DIR`, so
  the provisioner's optional-service call is a no-op in development.

## 46. The two tenant jobs are durable

- **PHP** — `Ulams\Tenancy\Jobs\ProvisionTenantJob` and
  `Ulams\Tenancy\Jobs\DeleteTenantJob` each declare `$tries = 1` and
  `$timeout = 1800` and route to the long-job connection/queue
  (`queue.long_job.*`, ADR 0083).
- **Go** — both are registered as durable queued jobs (`app.Jobs`) in
  `tenancy/jobs.go` with `queue.Options{Tries: 1, Timeout: 1800s,
  Queue: "long_job"}` and dispatched on the `long_job` connection.
- **Why** — the durable-or-in-process rule (port/LARAVEL-GO-NOTES.md section
  7) makes anything that declares `tries` always durable; `$tries = 1` is a
  literal `tries`. One line per job:
  - `ProvisionTenantJob` — durable — its effects (database, bucket, env
    files, child processes) must survive a restart and a crash mid-provision
    must not lose the operation.
  - `DeleteTenantJob` — durable — drop database, delete bucket objects,
    remove the env file and purge Redis must survive a restart.

  Both are PLATFORM jobs that visit one tenant: they carry the operation id,
  resolve the tenant from the operation's tenant slug on the platform
  database and run the provisioner or the lifecycle, which binds the tenant
  with `tenancy.Run` for the steps that touch the tenant's database
  (deviation 31). They use no `tenancy.Bind` middleware: the dispatching
  context is the platform, so there is no tenant id in the job's payload.

## 47. The long_job queue connection is a fixed name

- **PHP** — `config('queue.long_job.connection')` resolves at runtime from
  `LONG_JOB_QUEUE_CONNECTION`, `LONG_JOB_CONNECTION` or
  `<QUEUE_CONNECTION>-long-job` (`api/config/queue.php`).
- **Go** — the package `Register` registers one fixed `long_job` connection
  (the database driver on the platform database) in
  `cfg.Queue.Connections["long_job"]`; the jobs dispatch onto it with
  `queue.OnConnection(tenancy.LongJobConnection)`. The concrete connection
  the PHP `QUEUE_CONNECTION` resolves at runtime is recorded as an Unknown
  (inventory): the Go port does not read `LONG_JOB_QUEUE_CONNECTION` or
  derive `<QUEUE_CONNECTION>-long-job`.
- **Why** — the framework's `queue.Options` carries no connection field, so
  the connection is chosen at dispatch time with `queue.OnConnection`; one
  fixed name keeps the jobs and the registered connection in step. A
  deployment that needs a different backend sets the `long_job` connection's
  driver in its own config.

## 48. The default upgrade steps are registered flush-then-register

- **PHP** — `DefaultUpgradeSteps::register` runs once from the service
  provider and appends the ten default steps to the process-wide registry.
- **Go** — `tenancy.RegisterDefaultUpgradeSteps` flushes the registry first
  and then registers the ten default steps in order, and the package
  `Register` calls it on every application build.
- **Why** — the Go API is one long-lived process whose `Register` can run
  more than once; flush-then-register is idempotent, so the result is always
  exactly the ten defaults in order. A once guard would also be idempotent,
  but flushing keeps the registry resettable for tests (`tenancy.Flush`) and
  cannot accumulate duplicates if `Register` runs twice.

## 49. The registered-command check probes the command with --help

- **PHP** — `UpgradeCommand` checks a step's `requiresCommand` against
  `array_keys(Artisan::all())`: a command of a package that is not installed
  is absent and the step is skipped.
- **Go** — `tenancy.CommandRegistered` probes the command with `--help`
  through `app.Call`: a registered command answers its help and no error, an
  unregistered one answers the unknown-command error.
- **Why** — the framework keeps the application's commands private and
  exposes no listing API, so the `--help` probe is the only way to answer
  "is this command registered". The upgrade command (task 101109) uses it to
  skip the steps whose commands come from packages that are not ported yet
  (lti, cmi5, meetings, auth); those steps are registered but skip at run
  time and are not recorded, so they run on the first upgrade that has the
  command.

## 50. The tokens() conversion is ported but in-process execution does not need it

- **PHP** — `UpgradeCommand::tokens` converts an `Artisan::call`-style
  argument array (`['--force' => true, '--class' => 'PermissionsSeeder',
  0 => 'positional']`) into command line tokens, because the steps hand
  those arrays to the child `php artisan` process.
- **Go** — `tenancy.Tokens([]UpgradeArgument)` is the faithful conversion
  (a positional argument becomes its value, a true option its bare name,
  false and nil are dropped, a slice repeats `key=value`). The in-process
  execution path does not use it: the registry's `Command` helper takes
  command line tokens directly (`[]string`) and the in-process command
  runner hands them to `app.Call` unchanged.
- **Why** — the Go framework's `app.Call` takes command line tokens, not an
  `Artisan::call` array, so the conversion has nothing to do at run time.
  `Tokens` is ported for parity and for a ported package that registers a
  step from a PHP `Artisan::call`-style argument array.

## 51. The per-target report is plain text and its status lines go to stderr

- **PHP** — `UpgradeCommand` prints each target name in bold
  (`<bold>{$target}</bold>` through SymfonyStyle) and its `$this->info`,
  `$this->warn` and `$this->error` calls all write to the command's output,
  which the artisan test reads as one stream.
- **Go** — `UpgradeCommand` prints the target name as a plain line
  (`c.Line`) and the framework's `console.Info`/`Warn`/`Error` write to
  stderr while `c.Line` writes to stdout.
- **Why** — the Go console carries no bold markup, and the framework routes
  Info/Warn/Error to stderr and Line to stdout. The report's content, order
  and the exit codes match the PHP command; only the styling and the stream
  placement differ. The ported tests assert accordingly
  (`AssertOutputContains` for report lines, `AssertErrorOutputContains` for
  the warnings and errors).

## 52. The permissions step's `db:seed --class=PermissionsSeeder` fails until the seeder is ported

- **PHP** — the default `permissions` step runs
  `db:seed --class=PermissionsSeeder --force`; Laravel's `db:seed` takes a
  `--class` option.
- **Go** — the framework's `db:seed` takes the seeder as a positional
  argument (`db:seed PermissionsSeeder --force`) and declares only
  `--force` and `--database`, so `--class=PermissionsSeeder` is an unknown
  flag. The registry (task 101108) registers the PHP form and
  `PermissionsSeeder` is not ported yet.
- **Why** — the registry mirrors the PHP registration verbatim; the step
  fails against the real runner (an unknown-flag usage error) until the
  permissions package ports the seeder and the step switches to the
  positional form. The ported tests use a fake command runner that records
  the call without executing it, mirroring the PHP tests, so the difference
  does not surface there.

## 53. The upgrade's migrate step runs the framework's migrate on the platform connection

- **PHP** — the `migrate` step runs `php artisan migrate --domain=<host>`;
  the child process boots with the tenant's `.env`, so the migrator runs
  against the tenant's database.
- **Go** — the step runs `migrate --force` through the tenant command
  runner, but the framework's `migrate` command resolves its target with
  `migrationTarget("")`, which is the application's default connection
  (`a.db`), not the tenant-bound pool. The step therefore migrates the
  platform database.
- **Why** — the framework's migrate command serves only config-declared
  connections and does not read the tenant binding, the same root cause as
  deviation 32, where the provisioner's migrate step drives `db.Migrator`
  directly on the tenant pool. Until the command runner or the migrate
  command learns the tenant pool, the upgrade's migrate step migrates the
  platform database.

## 54. The cron-style commands are thin wrappers over the framework's built-ins

- **PHP** — `ScheduleLoopCommand` runs the scheduler of one domain in its own
  long-lived process (workers.sh starts one per domain and restarts it when it
  exits), and `WorkOnceCommand` boots the domain's Laravel once per minute for
  both the scheduler tick and the queue drain.
- **Go** — the Go API is one long-lived process that already runs the scheduler
  and the queue worker pool (`serve.go`). `ulams:tenant:schedule-loop` keeps the
  per-minute cache lock — the replica guard, the point of the command: two
  replicas must not tick the same minute twice — and runs the framework
  scheduler's due entries once per tick (`schedule:run`); tenant-bound entries
  fan out per tenant with `tenancy.Schedule`. `ulams:tenant:work-once` runs the
  framework's `queue:work --stop-when-empty` with the given queues and
  connection, plus the optional `--schedule` tick. This extends deviation 15:
  the per-domain process model is replaced by the single-process scheduler plus
  the per-minute lock.
- **Why** — the framework's built-in `queue:work` and `schedule:run` already do
  what the PHP commands compose; the commands serve cron-style hosts and
  multi-replica deployments, where the lock — not the process model — prevents
  a minute from being ticked twice.

## 55. The --memory and --timeout flags have no worker-level counterpart

- **PHP** — `WorkOnceCommand` passes `--memory=256` and `--timeout=60` to
  `queue:work`: the worker exits with 12 when it exceeds its memory limit, and
  a single job may run for at most the timeout.
- **Go** — the framework's `queue:work` has neither flag: a job's timeout comes
  from the job's `JobOptions` (`queue.Options{Timeout: ...}`), and the Go worker
  does not enforce a memory limit. The flags are accepted for command-line
  parity and ignored.
- **Why** — the Go worker's resource story is the process's: the queue worker
  pool runs inside the one long-lived process, and per-job timeouts are a job
  property, not a worker property.

## 56. The signal trapping maps to context cancellation

- **PHP** — `ScheduleLoopCommand` traps SIGTERM, SIGINT and SIGQUIT (with
  ext-pcntl) and sets `$stopping`, which ends the sleep and the loop.
- **Go** — the framework cancels the command's context on SIGINT and SIGTERM
  (notes §9); the loop ends when the context ends. SIGQUIT has no counterpart:
  the process exits on it.
- **Why** — the framework delivers the signals the loop needs as context
  cancellation; trapping them separately would only duplicate it.

## 57. The create command's step lines are plain text

- **PHP** — `CreateTenantCommand::handle` prints each provisioning step with
  colour tags: `"  <comment>skip</comment>  {$step} (already done)"` and
  `"  <info>run</info>   {$step}"`.
- **Go** — `CreateTenantCommand.Run` prints the same text without colour:
  `c.Line("  skip  " + step + " (already done)")` and
  `c.Line("  run   " + step)`.
- **Why** — the Go console writes plain text; the colour tags are a terminal
  formatting detail. The text content and the column alignment (`skip` and
  `run` padded to the same width) match the PHP lines, so the step output is
  recognisably identical.

## 58. The repeatable --redo=* option is a string slice

- **PHP** — the signature's `{--redo=*}` is an array option; `handle` reads it
  with `(array) $this->option('redo')`.
- **Go** — `CreateTenantCommand.Flags` binds `--redo` to a `stringSliceFlag`
  (`flag.Var`), which appends each occurrence; `Run` passes the slice to
  `Prepare` as the redo steps.
- **Why** — the Go flag package has no native repeatable option, so a
  `stringSliceFlag` collects the repeated `--redo=step` values into a slice,
  the established pattern (`UpgradeCommand`'s `--tenant` and `--force-step`).
  Verified: `--redo=demo` and `--redo=passport_keys` re-run the named step and
  skip the rest.

## 59. The create-command test's database step creates a real database

- **PHP** — `CreateTenantCommandTest` mocks `DatabaseProvisionerContract`,
  because every step, `migrate` included, runs through its
  `FakeTenantCommandRunner`; no real database is touched.
- **Go** — the test's database step wraps the real `PostgresDatabaseProvisioner`
  in a recording fake (`createDatabase` in
  `tenancy/create_tenant_command_test.go`), so it both records the call and
  creates the tenant's role and database.
- **Why** — the Go `migrate` step is native (deviation 32) and connects to the
  tenant's database, so the test's database step must create the role and
  database for the `migrate`, `passport_client` and `permissions` steps to
  reach. The recording wrapper keeps the PHP test's call assertions; the admin
  connection points at the test PostgreSQL through `adminEnv`.

## 60. ulams:db:recreate-views runs on the tenant-bound context and is a no-op until the webinar packages are ported

- **PHP** — `RecreateViewsCommand::handle`
  (`src/Console/RecreateViewsCommand.php`) runs for a tenant with `--domain`,
  guards on the `webinars` and `stationary_events` tables and their columns,
  and recreates the `searchable_events` view with the current
  `\App\Models\Webinar` / `\App\Models\StationaryEvent` class names. On a MySQL
  connection it escapes the backslashes (`\\`) because the backslash is the
  escape character inside MySQL string literals.
- **Go** — `RecreateViewsCommand` (`tenancy/recreate_views_command.go`) runs on
  the tenant-bound context it is given (no platform guard). The class names stay
  PHP class-name strings — data embedded in the view SQL, not Go imports, since
  the webinar and stationary-events packages are not ported. The MySQL escaping
  branch is kept but keyed on `db.From(ctx).Dialect() == db.MySQL`; the Go
  application registers only the PostgreSQL driver
  (`bootstrap/app.go`), so the branch is dormant and the names are embedded
  as-is. The guard on the missing tables is what makes the command a no-op
  today: the test and platform databases have no `webinars` or
  `stationary_events` tables until those packages are ported.
- **Why** — one long-lived process has no `--domain` child process; the command
  runs on whatever context it is given, the tenant's for a tenant-bound run.
  The class names are the view's data, and the missing-tables guard is the
  established pattern for a dependency that is not ported yet (deviation 31's
  skipped steps). The Go test creates probe `webinars`/`stationary_events`
  tables to prove the view is created with the current class names once the
  tables exist.

## 61. set-env prints the override key names sorted

- **PHP** — `SetTenantEnvCommand::handle`
  (`src/Console/SetTenantEnvCommand.php`) prints
  `implode(', ', array_keys($overrides))`; `array_keys` of the stored array is
  the insertion order (the existing overrides first, then the newly set ones).
- **Go** — `SetTenantEnvCommand.Run`
  (`tenancy/set_tenant_env_command.go`) collects the keys of the
  `env_overrides` map and sorts them before printing.
- **Why** — the Go `env_overrides` is a `map[string]string`, which has no
  insertion order; sorting makes the output deterministic. The key names are
  the same set the PHP prints, in a stable order; only the order can differ.
  The values are never printed, the PHP rule.

## 62. The list command carries a platform guard the PHP one lacks

- **PHP** — `ListTenantsCommand::handle`
  (`src/Console/ListTenantsCommand.php`) has no `TenantContext::isPlatform`
  check; on a tenant process `Tenant::query()` would hit the tenant database's
  `tenants` table, which the migration does not create there (deviation 5), so
  the command fails on the missing table.
- **Go** — `ListTenantsCommand.Run`
  (`tenancy/list_tenants_command.go`) refuses a tenant context with the same
  "Run tenant commands on the platform, without --domain." line the other
  tenant commands use.
- **Why** — the Go `tenants` table exists in every database (deviation 10), so
  a tenant-bound run would silently list an empty table instead of failing. The
  guard makes the tenant-bound run answer the same refusal as the other tenant
  commands and keeps the platform-only intent the inventory records explicit.

## 63. The sync-env test asserts the rebuilt env and keys, not a recorded migrate call

- **PHP** — `CreateTenantCommandTest::testSyncEnvRebuildsEnvFileAndKeysOfProvisionedTenants`
  asserts the migrate step ran through the command runner
  (`$this->runner->commands() === ['migrate']`) and that the restored
  `oauth-public.key` carries the mock domain's contents.
- **Go** — `TestSyncEnvRebuildsEnvFileAndKeysOfProvisionedTenants`
  (`tenancy/tenant_commands_test.go`) asserts the env file was rewritten
  (`DB_DATABASE=ulams_acme`) and that both Passport key files were restored
  from the tenant row (non-empty), with no recorded migrate call.
- **Why** — the Go `migrate` step is native and drives `db.Migrator` on the
  tenant pool (deviation 32), so it never reaches the command runner the PHP
  test records; the rebuilt env file and the restored keys are the observable
  effect of `sync-env --migrate` in the Go port. The key contents are the real
  generated RSA public key PEM, not a mock string.

## 64. The template and derivation error messages are lower-cased

- **PHP** — `TenantTemplates::save`
  (`src/Services/TenantTemplates.php`) and `TenantDerivations::register`
  (`src/Services/TenantDerivations.php`) throw `InvalidArgumentException`
  with messages that start with a capital letter: "Invalid template slug
  ...", "The template name is 1 to 100 characters ...", "Invalid theme ...",
  "Invalid accent ...", "Demo users are 0 to 50.", "Template settings are
  KEY=value ...", "The parent tenant '...' does not exist.", "This reference
  already has the tenant '...'.", "The tenant '...' was created for another
  purpose.", "The purpose is 2 to 32 lowercase letters, digits and
  underscores, starting with a letter.", "The reference is 1 to 128
  characters." and "'...' already has N tenants created from it; the limit is
  M (TENANCY_MAX_DERIVED_PER_PARENT).". The `ulams:tenant:template` and
  `ulams:tenant:create` commands print them as-is.
- **Go** — `SaveTemplate` (`tenancy/templates.go`) and `RegisterDerivation`
  (`tenancy/derivations.go`) carry the same messages with a lower-cased
  first letter, and the two commands print them as-is.
- **Why** — the task 101103 service port lower-cased the first letter of the
  messages that start with a word; the wording, the quota numbers and the
  `(TENANCY_MAX_DERIVED_PER_PARENT)` hint are identical, only the case of the
  first letter differs. The messages starting with a quote or a dash
  ("'...' was itself created for another tenant ...", "--purpose and
  --reference go with --derived-from.") match the PHP exactly.

## 65. The template table's Settings column lists the keys sorted

- **PHP** — `TemplateCommand::handle`
  (`src/Console/TemplateCommand.php`) prints
  `implode(', ', array_keys((array) $template->env_overrides))`; `array_keys`
  of the stored array is its insertion order.
- **Go** — `TemplateCommand.Run` (`tenancy/template_command.go`) collects the
  keys of the `env_overrides` map and sorts them before joining, the pattern
  of deviation 61.
- **Why** — the Go `env_overrides` is a `map[string]string`, which has no
  insertion order; sorting makes the table deterministic. The key names are
  the same set the PHP prints, in a stable order; only the order can differ.

## 66. The seed-demo command reads and writes settings through contracts.Settings

- **PHP** — `SeedTenantDemoCommand::handle`
  (`src/Console/SeedTenantDemoCommand.php`) reads and writes the public
  settings through `Ulams\Settings\Models\Setting`:
  `Setting::query()->where([...])->exists()` and
  `Setting::query()->updateOrCreate([...], [...])`.
- **Go** — `SeedTenantDemoCommand.Run` (`tenancy/seed_demo_command.go`) reads
  and writes them through the `contracts.Settings` interface (`Has`, `Put`)
  obtained with `contracts.Use`. The settings package is not ported yet, so
  `contracts.Use` answers the missing-provider error until the settings task
  provides the provider.
- **Why** — the tenancy package cannot import the settings package's `Setting`
  model (the package is not ported and the import would cycle back through
  tenancy); `contracts.Settings` is the stand-in the settings task implements.

## 67. The demo names come from a built-in list, not Faker

- **PHP** — `SeedTenantDemoCommand::handle` creates `Faker\Factory::create()`
  and `seedUser` fills `first_name` and `last_name` from `$faker->firstName()`
  and `$faker->lastName()`.
- **Go** — `SeedTenantDemoCommand` draws the demo names from the built-in
  `demoFirstNames` and `demoLastNames` lists (ten names each) with `math/rand`
  (`demoName`).
- **Why** — Go has no faker dependency; the built-in list stands in. The names
  are drawn at random but from a fixed set, so they differ from the PHP
  faker's random realistic names.

## 68. The Go users table carries a name column the PHP one does not

- **PHP** — `SeedTenantDemoCommand::seedUser` forceFills `email`,
  `first_name`, `last_name`, `password`, `is_active` and `email_verified_at`;
  the PHP users table has no `name` column.
- **Go** — the Go users table carries a `name` column; `seedUser` writes
  `name` as the demo first and last name joined.
- **Why** — the Go users table schema carries a `name` column (the users
  package's schema); the demo seeder fills it so the account carries a display
  name.

## 69. The platform API's middleware is injected through package variables

- **PHP** — the platform routes (`src/routes.php`) attach `EnsurePlatformApi`,
  `auth:api` and `throttle:ulams-platform` directly; the tenancy package names
  the middleware it needs without an import cycle.
- **Go** — the tenancy package cannot import `app/passport` or
  `app/permissions`: passport reaches tenancy through models
  (`models.User.AvatarURL` resolves the tenant disk), and the permissions
  package imports tenancy for its `permissions:sync` command. The platform
  route group therefore names `passport.Auth`, `permissions.Require` and
  `permissions.Define` through package variables (`tenancy.PlatformAuth`,
  `tenancy.PlatformRequire`, `tenancy.DefinePermission`) that the permissions
  package — which imports both — installs in its `init`
  (`permissions/platform.go`), which runs before any package Register and
  before the route functions.
- **Why** — Go forbids the import cycle the PHP package does not have. The
  init runs before the tenancy Register reads `DefinePermission` and before
  the router builds the platform group, so the values are in place. Breaking
  the models→tenancy and permissions→tenancy edges with contracts instead
  would touch the shared models and permissions packages for one package's
  routes.

## 70. The platform throttle is a framework throttle with a bucket

- **PHP** — `RateLimiter::for('ulams-platform', ...)` is a named limiter:
  `Limit::perMinute(60)->by('platform:' . ($request->user('api')?->getAuthIdentifier() ?? $request->ip()))`.
- **Go** — the platform group carries
  `middleware.ThrottlePerMinute(60).WithBucket("ulams-platform")`, placed
  after `passport.Auth`. The framework's throttle counts by the authenticated
  user's id (`auth.ID`) when a request guard authenticated one and by the IP
  otherwise — the same keying the PHP limiter uses — and the bucket isolates
  the counter the way the PHP named limiter does, so the platform routes do
  not share a counter with another 60/min throttle (core's csp-report).
- **Why** — the framework's throttle reproduces the PHP limiter's 60/min per
  user-or-IP behaviour. The counter key's format differs (the framework's
  `throttle|bucket:...|user:...` versus the PHP `platform:<id>`), but the
  keying and the limit match.

## 71. The platform tenant is synthesized from the storage key files

- **PHP** — `TenantContext::isPlatform()` reads the process's `tenant_slug`
  config; the platform is the process that carries no tenant. The platform API
  authenticates with the platform's own Passport key pair.
- **Go** — the port has no platform/tenant process distinction (deviations 5
  and 10). `EnsurePlatformApi` resolves the platform from the request's host
  (`Package.isPlatformHost`) and binds a synthesized platform tenant — slug
  "platform", the Passport key pair read from `storage/oauth-private.key` and
  `storage/oauth-public.key` — into the request's context, so `passport.Auth`
  verifies the bearer token against the platform's public key. The platform is
  not a row of the tenants table (its slug is reserved) and no database pool is
  bound: platform requests keep the default connection, the platform database.
- **Why** — the Go passport package verifies a token against the tenant its
  context carries, so the platform API needs a tenant in the context. The
  synthesized tenant carries the platform's key pair; a missing key file leaves
  the key nil and the platform answers 401 like a PHP installation without
  Passport keys.

## 72. The 409 conflict bodies carry a `code` key the error renderer lacks

- **PHP** — `PlatformTenantController::conflict()` builds the
  operation_in_progress 409 by hand as a JSON response with a `code` key
  (`{"success": false, "message": ..., "code": "operation_in_progress",
  "data": {"operation": ...}}`), and `destroy` builds the has_derived_tenants
  409 the same way (`"code": "has_derived_tenants"`, `"data": {"derived":
  [...]}`). The package's standard error renderer emits only
  success/message/data — no `code` key.
- **Go** — the two conflict bodies are raw structs (`operationConflict`,
  `derivedConflict` in `tenancy/handlers_platform.go`) with a `Code` field,
  rendered through `web.JSON` so the struct's field order keeps the PHP key
  order (success, message, code, data). The "already exists" 409, which PHP
  builds without a `code` key, goes through `compat.Error` like the other plain
  errors.
- **Why** — the framework's `compat.Error` has no `code` field, so the extra
  key the PHP conflict bodies carry needs a raw struct; a Go map would marshal
  the keys alphabetically instead of in the PHP order, so the struct keeps the
  order explicit.

## 73. The write tests assert the job queue, not the recorded connection

- **PHP** — `ProvisionTenantJob` and `DeleteTenantJob` dispatch on the
  `long_job` connection (`queue.long_job.connection`).
- **Go** — the dispatch helpers route with
  `queue.OnConnection(tenancy.LongJobConnection)` (`tenancy/jobs.go`), but the
  framework's queue in testing mode (`q.shared.testing`) overrides the
  connection to the default, so `queuetest` records the default connection
  rather than `long_job`. The write-side feature tests
  (`tenancy/platform_tenant_write_test.go`) therefore assert the pushed job's
  queue name (`long_job`) and payload (operation id, user count) and leave the
  recorded connection unasserted; the `long_job` routing itself is proved by
  the job's registered connection in `tenancy/jobs_test.go`.
- **Why** — asserting the recorded connection would assert testing-mode noise
  (the default connection) rather than the production routing; the queue name
  and the registered connection carry the same fact without the noise.

## 74. The template response's env_override_keys are sorted

- **PHP** — `TenantTemplateResource::toArray` answers
  `array_keys((array) ($t->env_overrides ?? []))`, the insertion order of
  the stored JSON object.
- **Go** — `newTemplateResponse`
  (`tenancy/handlers_templates.go`) collects the keys of the
  `env_overrides` map and sorts them, the pattern of deviations 61 and 65.
- **Why** — the Go `env_overrides` is a `map[string]string`, which has no
  insertion order; sorting makes the answer deterministic. The key names are
  the same set the PHP answers, in a stable order; only the order can differ.

## 75. A non-string template setting fails the JSON bind

- **PHP** — `SavePlatformTemplateRequest::rules`'s env closure refuses a
  non-string value with `is_string($item)`, answering the 422 with the
  "Template settings are KEY=value with one of: ..." message.
- **Go** — the `env` field of `SavePlatformTemplate`
  (`tenancy/handlers_templates.go`) is a `map[string]string`, so a
  non-string value fails the JSON bind; the bind error answers the same 422
  but with the bind's message, not the closure's.
- **Why** — the typed field is the framework's native way to bind the
  settings; the allow-list and the empty-value checks stay in the
  `templateEnvRule` validation rule and in the service's `templateEnv`.

## 76. The metrics collector is registered unconditionally; the route gates the host

- **PHP** — `UlamsTenancyServiceProvider::boot` registers the `TenantMetrics`
  collector only when `TenantContext::isPlatform()` holds, so the collector
  exists on the platform process only.
- **Go** — `Package::Register` calls `RegisterMetricsCollector("tenancy",
  p.CollectTenantMetrics)` on every application, because the Go process
  serves every host. The `/metrics` handler gates the host itself:
  `Package::Metrics` answers the plain-text 404 for a request that is not on
  a platform host.
- **Why** — the Go binary serves all hosts in one process; there is no
  per-host process to register the collector on. The collector is therefore
  always registered and the route decides whether to answer.

## 77. The metrics gate and collector settings are read from the environment

- **PHP** — `MetricsController::allowed` and `TenantMetrics` read
  `config('ulams.core.metrics.token')`, `.allowed_cidrs` and `.queues`, the
  core package's config (`ulams.core.metrics`, from `METRICS_TOKEN`,
  `METRICS_ALLOWED_CIDRS` and `METRICS_QUEUES`).
- **Go** — `readMetricsSettings` reads the same three environment variables
  at registration, because the tenancy package cannot import core (core
  imports tenancy, so the import would be a cycle). The defaults match
  `core/config.go`.
- **Why** — the import cycle forbids tenancy from naming `core.Config`; the
  settings are read from the environment the config file reads, with the
  same values and defaults.

## 78. The CIDR check uses the standard net package, not Symfony IpUtils

- **PHP** — `MetricsController::allowed` matches the client IP with
  `IpUtils::checkIp($ip, $cidrs)`.
- **Go** — `Package::metricsAllowed` parses each configured CIDR with
  `net.ParseCIDR` and matches with `network.Contains`; a configured plain
  address is matched exactly with `net.ParseIP`, the IpUtils behaviour for a
  bare address.
- **Why** — the standard library's `net` package answers the same question;
  the two agree on the CIDR semantics and on the exact match of a bare
  address.

## 79. The tenant Redis prefix is prepended to the keys, not set on the connection

- **PHP** — `TenantMetrics::tenantQueues` builds a `RedisManager` per tenant
  with `options.prefix` set to the tenant's `redis_prefix`, and reads
  `queues:<name>`, `queues:<name>:delayed` and `queues:<name>:reserved`
  through it.
- **Go** — `queueSize` reads the same three keys through the default Redis
  client with the tenant's `RedisPrefix` prepended to every key.
- **Why** — the framework's Redis client carries no connection prefix
  option; prepending the prefix to the key reaches the same keys the PHP
  prefixed connection reads.

## 80. Without a Redis queue the scrape answers the tenant gauge only

- **PHP** — `TenantMetrics::__invoke` adds the `ulams_tenant_queue_size`
  family only when the default queue connection's driver is `redis`; a
  deployment whose queue runs elsewhere answers the `ulams_tenants` gauge
  only.
- **Go** — `CollectTenantMetrics` makes the same decision through
  `redisQueue`, which reads the framework's queue config. The queue-gauge
  test skips when no Redis answers at `127.0.0.1:6379`, the reason recorded
  in the skip message.
- **Why** — the behaviour matches the PHP; the skip only reflects that the
  test environment carries no Redis server (port/compose.yml runs postgres
  alone).

## 81. The config consolidation: every ulams_tenancy key is read in Register

- **PHP** — `UlamsTenancyServiceProvider::register` merges
  `src/config.php` into the `ulams_tenancy` config key
  (`mergeConfigFrom`); the config file reads the environment through `env()`
  with the PHP defaults, and the application publishes it
  (`php artisan vendor:publish`). Code reads `config('ulams_tenancy.*')`.
- **Go** — the port has no config files and no publish step. Every
  `ulams_tenancy` key is a field of the package `Config`
  (`tenancy/config.go`), read from the environment once in `Register`
  through `readConfig` — the single key→env→default map of the package — and
  registered as a service; `ConfigFrom(ctx)` reads it back. The naming
  functions (`tenancy/naming.go`), the derived quota (`tenancy/derivations.go`)
  and the provisioner wiring (`tenancy/tenancy.go`) read through the same
  `Config`, replacing the direct environment reads deviation 22 recorded.
  `namingConfig` falls back to a fresh `readConfig` of the process
  environment when the context carries no application, so the unit tests
  keep setting the variables with `t.Setenv`.
- **Why** — Laravel Go has no `mergeConfigFrom` counterpart; the environment
  is the only configuration source. The consolidation keeps the PHP
  key→env→default map in one place (config.go) instead of spread over the
  call sites, and the service registration gives the package code one typed
  read path. The `php_binary` default is `"php"` rather than PHP's
  `PHP_BINARY ?: 'php'` (deviation 83).

## 82. The provisioner wiring replaces the null defaults of tasks 101105/101106

- **PHP** — `UlamsTenancyServiceProvider::register` binds the container
  singletons per config: `DatabaseProvisionerContract` per
  `ulams_tenancy.database_provisioner` ('manual' →
  `ManualDatabaseProvisioner`, else `PostgresDatabaseProvisioner`),
  `BucketProvisionerContract` from the `ulams_tenancy.s3` block
  (`S3BucketProvisioner::fromConfig`), `StorageIdentityProvisionerContract`
  per `ulams_tenancy.storage_identity.driver` ('none' → null, 'seaweedfs' →
  `SeaweedFsIdentityProvisioner::fromConfig`, else the
  `InvalidArgumentException`), `TenantCommandRunnerContract` →
  `ProcessTenantCommandRunner` and the null commerce provisioner.
- **Go** — `Register` wires the same selections from the package `Config`:
  `SelectDatabaseProvisioner` per `database_provisioner`,
  `NewS3BucketProvisionerFromConfig` from the `s3` block,
  `selectStorageIdentityProvisioner` per `storage_identity.driver` and the
  in-process command runner. The null storage identity provisioner is the
  'none' default of the selection, no longer registered unconditionally; the
  null commerce provisioner stays the default the commerce-sylius package's
  `contracts.Provide` replaces. The `fromConfig` constructors
  (`NewS3BucketProvisionerFromConfig`,
  `NewSeaweedFsIdentityProvisionerFromConfig`) take the config blocks; the
  `S3FromConfig`/`SeaweedFsIdentityFromConfig` context wrappers read the
  registered `Config`.
- **Why** — the PHP singletons are the wiring the task consolidates; the Go
  registrations are the same selections made at `Register` time. One
  difference: an unknown `storage_identity.driver` fails the application
  build with the PHP message ("TENANCY_S3_IDENTITY_DRIVER must be seaweedfs
  or none, got '…'."), where PHP throws when the container first resolves
  the contract — the Go port fails fast on the typo instead.

## 83. php_binary and process_timeout have no counterpart

- **PHP** — `ulams_tenancy.php_binary` (`TENANCY_PHP_BINARY`, default
  `PHP_BINARY ?: 'php'`) and `ulams_tenancy.process_timeout`
  (`TENANCY_PROCESS_TIMEOUT`, default 900) configure the
  `ProcessTenantCommandRunner`, which spawns `php artisan … --domain=<host>`
  child processes.
- **Go** — the in-process command runner (task 101105) spawns no process, so
  the two settings have no counterpart: `Config` carries them (the task
  consolidates every key) but nothing reads them.
- **Why** — deviation 31 already establishes the in-process runner as the
  replacement for the process fan-out; the two settings only configure the
  child processes that fan-out needed.

## 84. The scoped-token gate lives on the platform route group

- **PHP** — the auth package's `EnforceTokenScopes` middleware (ADR 0074,
  global) enforces the token scopes from the token-scopes map entry
  `['api/platform*', 'platform']`: GET/HEAD need `platform:read`, every
  other verb `platform:write`, `*` passes. Only tokens with an
  `api_token_meta` row are affected; login, LTI and demo tokens pass.
- **Go** — the auth package is not ported yet, so the platform route group
  carries the `PlatformScopes` middleware (`tenancy/middleware_scopes.go`,
  task 101120) instead: it re-verifies the request's bearer token through
  `tenancy.PlatformScopeVerify` — the permissions package installs
  `passport.Verify` into it, the way it installs `passport.Auth` into
  `PlatformAuth` — and enforces the same `platform:read|write` rule. A token
  whose scope list is empty passes: the Go port has no `api_token_meta`
  table, so the empty scope list is the login-token signal.
- **Why** — the same 403 body
  (`{"success": false, "message": "This token lacks the platform:write
  scope.", "error": "scope_missing", "required": ["platform:write"]}`) and
  the same allow rule (`TokenScopes::allows`: `*` or `platform:write` passes
  both levels, `platform:read` the read level only). The re-verification
  costs one JWT parse and one token-row read per platform request, which the
  low-traffic, throttled platform API accepts — the same reasoning as
  EnsurePlatformApi reading the key files on every call. The full
  EnforceTokenScopes middleware (every area, the resource limits and the
  per-token rate limit) comes with the auth package, which will replace or
  subsume this one.

## 85. The meta endpoint has no Go counterpart yet

- **PHP** — `GET /api/meta` (the auth package's `MetaController`) reports
  `data.features.platformApi` = `config('ulams_tenancy.platform_api')` &&
  platform host; `PlatformApiTest` reads the flag.
- **Go** — the auth package is not ported, so `/api/meta` does not exist.
  The ported test (`TestMetaAdvertisesTheApiOnlyWhenOnOnThePlatform`)
  asserts the flag's two inputs over the platform routes' gate instead: the
  routes answer on a platform host with the API on, and answer the 404 when
  the API is off or the request arrives at a tenant host.
- **Why** — the flag is derived from exactly those two inputs, and the gate
  tests already prove both halves; the endpoint itself comes with the auth
  package.

## 86. The platform tests authenticate with bearer tokens, not actingAs

- **PHP** — `PlatformApiTest` and `PlatformTemplateApiTest` authenticate
  with `actingAs($user, 'api')` (the guard resolves the session user) and
  mint scoped tokens through
  `PersonalAccessTokenServiceContract::issue`.
- **Go** — the tests authenticate with Passport bearer tokens: the platform
  administrator lives in the platform database and the tokens are issued
  through the passport package (`passport.Issue` on
  `tenancy.PlatformContext`, signed with the platform's storage key pair,
  the rows landing in the platform database). The "needs a login" 401 is
  asserted with a request that carries no token.
- **Why** — the Go platform routes authenticate with `passport.Auth`; there
  is no session guard to act as. The assertions are the same: 401 without a
  login, 403 without the `platform_admin` permission, and the scoped-token
  refusals of deviation 84.

## 87. The TenantIsolationTest coverage is the tenancy-level subset

- **PHP** — `tests/Integration/TenantIsolationTest.php` provisions two real
  tenants and, on top of the tenancy-level isolation, exercises the
  per-feature isolation of packages that are not ported yet:
  `testDataAndTokensDoNotCrossTenants` (the token half: cross-tenant 401s
  from per-tenant Passport keys, and the login),
  `testLearnerInsightsDoNotCrossTenants`,
  `testIdentityProvidersAndSignInStateDoNotCrossTenants` (OIDC),
  `testSamlProvidersAndTheirEndpointsDoNotCrossTenants`,
  `testScimTokensAndTheUsersTheyProvisionDoNotCrossTenants`,
  `testSocialLoginStateAndCodesDoNotCrossTenants`,
  `testLtiKeySetsAndRegistrationsDoNotCrossTenants`,
  `testLayoutTopicsDoNotCrossTenants`,
  `testLiaScriptSourcesDoNotCrossTenants`,
  `testInteractivePackagesDoNotCrossTenants`,
  `testCourseBuilderSessionsDoNotCrossTenants` and
  `testCourseAsCodeEndpointsDoNotCrossTenants`.
- **Go** — task 101121 ports the tenancy-level subset the Go stack supports
  (`tenancy/isolation_test.go`): tenants are served on their own hosts and an
  unknown host 404s (the RejectUnknownHost parity); data written on one
  tenant's database is invisible to the other (the per-tenant pools); the
  tenant's identity (slug, hosts, status) comes from its own row; the
  platform API sees all tenants but answers only on platform hosts; and the
  provisioning writes (env overrides, storage credentials, passport keys)
  stay on the tenant's row and never leak into another tenant's context. The
  data half of `testDataAndTokensDoNotCrossTenants` is ported; its token half
  and every other per-feature test are deferred.
- **Why** — the features the remaining PHP tests exercise live in packages
  that are not ported yet: the auth package (tokens, login, `/api/profile/me`),
  learner insights, the identity providers (OIDC, SAML, SCIM), social login,
  LTI, the layout topic type, LiaScript, the interactive packages, the course
  builder and the course-as-code endpoints. Each comes with the task that
  ports its package.

## 88. The StorageIsolationTest runs against a fake object store

- **PHP** — `tests/Integration/StorageIsolationTest.php` runs the real
  provisioning commands against a real SeaweedFS (`S3_COMPAT=1`) and proves
  the keys that land in each tenant's env file work on that tenant's bucket
  and are refused on the other's (list, write and delete 403; a public-read
  file is readable by name), that without a public-read policy another tenant
  cannot even read a file, that public read still shows files to anyone, that
  rotation and pruning change which keys work, that deleting a tenant removes
  its identity and keys, and that the keys never appear in the command output.
- **Go** — task 101121 ports it against a fake S3 store (the seam task
  101106's provisioner tests use) and the local-disk fallback
  (`tenancy/storage_isolation_test.go`). The keys-work-on-own-bucket property
  becomes "the tenant disk resolves to the tenant's bucket and signs with the
  tenant's own credentials — never the platform's — and the store refuses the
  other tenant's keys with the 403 the bucket policy answers"; the local
  fallback proves each tenant's disk is a directory of its own beneath
  `storage/app/tenants`. What could not be proved without a real store: the
  real bucket-policy enforcement (the public-read ACL, anonymous reads, the
  bulk-delete refusal), the effect of key rotation and pruning on the store,
  and the removal of the SeaweedFS IAM identity when a tenant is deleted.
- **Why** — the test environment has no real object store
  (`port/compose.yml` provides PostgreSQL only). The fake store proves the
  resolution and refusal properties; the policy, ACL, rotation and identity
  behaviours need a real SeaweedFS, the PHP test's `S3_COMPAT=1` setup.

## 89. The RedisKeyPurgerTest skips: the test environment has no Redis

- **PHP** — `tests/Integration/RedisKeyPurgerTest.php` runs against the test
  environment's Redis and loops over the phpredis and predis clients: only the
  keys with the tenant prefix go, the others stay.
- **Go** — task 101121 ports it as `TestPurgesOnlyTheTenantPrefix`
  (`tenancy/redis_purger_integration_test.go`). The test environment has no
  Redis: `port/compose.yml` provides PostgreSQL only and the committed test
  environment (`app/tests`) sets no `REDIS_URL`, so the framework default
  `redis://127.0.0.1:6379` has nothing listening. The test pings and skips
  with that reason, the way the PHP test marks itself skipped when no Redis is
  reachable. The "with either client" (phpredis/predis) half has no
  counterpart: the Go port has a single Redis client implementation.
- **Why** — there is no Redis server to run against, so the test skips and the
  skip records the reason. The purger's behaviour itself is covered by the
  unit-level tests in `tenancy/redis_purger_test.go`, which also skip when no
  Redis is reachable.

## Parity (not deviations)

These were checked and match the PHP package:

- The 404 body `{"success": false, "message": "Unknown host."}` and status 404.
- The `platform_hosts` default `api.localhost,localhost,127.0.0.1,caddy,api`
  and the comma-split/lower-case/trim helper (PHP `config.php` `$list`, Go
  `hostList`).
- `enforce_known_hosts` (`TENANCY_ENFORCE_HOSTS`, on unless `false`).
- The tenant statuses `provisioning`, `active`, `failed`.
- The `tenants` columns and their order, including the columns added by the
  later PHP migrations (`demo`, `env_overrides`, `storage_key`,
  `storage_secret`, `commerce_channel`, `commerce_webhook_secret`).
- The encrypted columns (AES-256-CBC, base64 JSON payload with `iv`, `value`,
  `mac`, `tag`), compatible with Laravel's `encrypt()`; the framework `crypt`
  package decrypts them on load and encrypts them on write.
- Global middleware registration (PHP `$kernel->prependMiddleware`, Go
  `m.Global.Append`).
- `TenantContext::slug()`/`isPlatform()` (`src/Support/TenantContext.php`)
  against `tenancy.From(ctx)`: verified, no gap, no new code. The Go port
  has no per-tenant process; `From` reports the tenant of the context (the
  `Identify` middleware stores it, `tenancy.Run` and the queue's `Bind`
  bind it for jobs and commands) and no tenant on platform hosts, which
  pass through the middleware without a context tenant. `slug()` is
  `tenant.Slug` when `From` reports a tenant, `isPlatform()` is `From`'s
  false result — the same values the PHP process reads from `TENANT_SLUG`.
- The dotenv quoting: `EnvValue` matches `TenantNaming::envValue` — the
  plain-token character set `[A-Za-z0-9_.:/@+=,-]`, the sequential `\`, `"`
  and `$` escaping and the double-quote wrapping.
- The H5P internal token: `H5P_INTERNAL_TOKEN` is the hex-encoded
  HMAC-SHA256 of `ulams-h5p-internal-token` keyed with the tenant's app
  key, the same 64-character lowercase hex digest as the PHP
  `hash_hmac('sha256', ...)`.
- `Str::random(40)`: `strRandom` reproduces Laravel's generation exactly —
  base64 of random bytes with `/`, `+` and `=` removed, truncated to the
  length, repeated until it is reached.
- The legacy `ANTROPHIC_API_KEY` fallback: `InheritedValues` reads
  `ANTHROPIC_API_KEY` and falls back to `ANTROPHIC_API_KEY` only when the
  former is unset, the PHP `env('ANTHROPIC_API_KEY',
  env('ANTROPHIC_API_KEY'))`.
- The `+` operator precedence of `envValues`: the inherited values win over
  the storage keys, the storage keys over the commerce keys, and all of
  them over the fixed list.
- The `ulams:tenant:list --hosts` output: one API host per line for the active
  tenants only, the PHP `where('status', STATUS_ACTIVE)->each(line(api_host))`.
  The table form carries the same columns (slug, name, theme, demo on/off,
  status, api, front, admin, steps `done/total`) the PHP table builds.
- The `RejectUnknownHost` middleware (`src/Http/Middleware/RejectUnknownHost.php`)
  against the Go `Identify` middleware (`tenancy/middleware.go`): verified for
  task 101118, no gap, no new code. Both skip enforcement when
  `TENANCY_ENFORCE_HOSTS` is `false`, exempt the `/up` liveness path, resolve
  the host from `X-Forwarded-Host` then `Host` with the port stripped
  (`ResolveHost` matches `hostOf`; the lower-casing is deviation 1), treat a
  host as known when it is a platform host or resolves to an active tenant
  (the known-host source is deviation 3), and answer the 404 JSON
  `{"success": false, "message": "Unknown host."}`. `Identify` is global — PHP
  prepends `RejectUnknownHost` to the kernel — so an unknown host answers its
  404 before any route handler, including the `/metrics` handler.

## Not yet ported (later tasks)

Task 000030 ported the tenant registry, host resolution and the `Identify`
middleware; task 000040 added the per-tenant connection pools, the middleware's
connection binding, `tenancy.Run`/`tenancy.Each` and the `tenancytest` helper;
task 000050 added the tenant-aware queue middleware (`tenancy.Bind` and the
hidden tenant id the queue carries), the `tenancy.Schedule` scheduler helper,
`tenancy.Cache` and `tenancy.Disk`; task 101101 added the four remaining
registry tables (`tenant_upgrade_steps`, `tenant_operations`,
`tenant_templates`, `tenant_derivations`), their models, the
`StorageCredentials` value type and the `Tenant` step-recording methods;
task 101102 added the naming and support layer (`TenantNaming` as
package-level functions in `tenancy/naming.go`, the `Tenant` URL methods,
`ApplyPassportKeyPermissions` and `HandOverStorage`); task 101103 added the
five service contracts (`tenancy/contracts.go`),
`contracts.CommerceChannelProvisioner`, the `TenantTemplates` service
(`tenancy/templates.go`), the `TenantDerivations` service
(`tenancy/derivations.go`) and the `RedisKeyPurger`
(`tenancy/redis_purger.go`); task 101104 added the provisioner
(`TenantProvisioner` as `tenancy/provisioner.go`: the eleven steps,
`SyncRuntime`, `Deprovision`, the commerce channel and the storage-key
rotation) and the lifecycle (`TenantLifecycle` as `tenancy/lifecycle.go`:
`Prepare`, `ApplyEnv`, `Delete`); task 101105 added the infrastructure side
of the services: the two database provisioners
(`PostgresDatabaseProvisioner` and `ManualDatabaseProvisioner` as
`tenancy/database_provisioner.go`, with the `SelectDatabaseProvisioner`
selection helper and the `pgsql_admin` named connection), the in-process
tenant command runner (`tenancy/command_runner.go`), the domain registry
(`tenantsDomainRegistry` as `tenancy/domain_registry.go`) and the two null
provisioners (`tenancy/nulls.go`); task 101106 added the object-store side of
the infrastructure: the S3 bucket provisioner (`S3BucketProvisioner` as
`tenancy/s3_provisioner.go`) and the SeaweedFS embedded-IAM identity
provisioner (`SeaweedFsIdentityProvisioner` as `tenancy/seaweedfs_identity.go`,
with the exported constructors task 101119 wires the driver choice to); task
101107 added the H5P config exporter (`H5PServiceConfigExporter` as
`tenancy/h5p_export.go`, registered as the application service the
provisioner's `H5PConfigExporter` optional service resolves) and the
`ulams:h5p:export-config` command (`tenancy/export_h5p_config_command.go`);
task 101108 added the two queued jobs (`ProvisionTenantJob` and
`DeleteTenantJob` as `tenancy/jobs.go`, durable, on the `long_job`
connection) and the upgrade registry (`UpgradeSteps`, `UpgradeStep`,
`UpgradeContext` and `DefaultUpgradeSteps` as `tenancy/upgrade.go`, with the
`CommandRegistered` check task 101109's `ulams:upgrade` command uses); task
101109 added the `ulams:upgrade` command (`tenancy/upgrade_command.go`: the
per-target upgrade runner with the `--tenant`, `--platform-only`,
`--force-step` and `--dry-run` flags, the per-target report and the `Tokens`
conversion); task 101110 added the two cron-style commands
(`ScheduleLoopCommand` and `WorkOnceCommand` as
`tenancy/schedule_loop_command.go` and `tenancy/work_once_command.go`: the
long-lived per-minute scheduler with the per-minute replica lock and the
queue drainer with the optional scheduler tick, deviations 54 to 56); task
101111 added the `ulams:tenant:create` command
(`tenancy/create_tenant_command.go`: the platform-only operator command that
registers the derivation, runs `Prepare`, `Provision` with the console step
reporter, the `StorageOwnership` hand-over and the URL/demo-account table,
deviations 57 to 59); task 101112 added the five remaining tenant lifecycle
commands (`DeleteTenantCommand`, `ListTenantsCommand`, `SyncTenantEnvCommand`,
`SetTenantEnvCommand` and `RecreateViewsCommand` as
`tenancy/delete_tenant_command.go`, `tenancy/list_tenants_command.go`,
`tenancy/sync_tenant_env_command.go`, `tenancy/set_tenant_env_command.go` and
`tenancy/recreate_views_command.go`: the deletion, the listing, the per-tenant
env rebuild with the storage-key rotation and prune, the env override editor
and the searchable-events view recreation, deviations 60 to 63); task 101113
added the `ulams:tenant:template` command (`tenancy/template_command.go`: the
platform-only create/change/remove command over the `TenantTemplates` service
with the `--name`, `--theme`, `--accent`, `--demo`, `--users`, `--set=*` and
`--delete` options and the template table, deviations 64 and 65) and its test
coverage of the template and derivation services
(`tenancy/template_command_test.go`, the port of
`tests/Feature/TenantTemplateTest.php` and
`tests/Feature/DerivedTenantTest.php`); task 101115 added the platform API's
read side (`tenancy/middleware_platform.go`, `tenancy/routes.go` and
`tenancy/handlers_platform.go`: the `EnsurePlatformApi` middleware, the
platform route group behind `passport.Auth` and the 60/min throttle, the
`platform_admin` authorization and the Index, Show and Derived tenant read
endpoints, deviations 69 to 71, with the feature tests in
`tenancy/platform_tenants_test.go`); task 101116 added the platform API's
write side (`tenancy/handlers_platform.go` and `tenancy/routes.go`: the
Store, Env and Destroy tenant endpoints behind the same platform middleware
chain, the raw 409 conflict bodies and the queued provisioning/deletion jobs,
deviations 72 and 73, with the feature tests in
`tenancy/platform_tenant_write_test.go`); task 101117 added the platform API's
template endpoints (`tenancy/handlers_templates.go` and `tenancy/routes.go`:
the Index, Show, Store and Destroy template endpoints behind the same
platform middleware chain, the 200-vs-201 on update-vs-create, the
`TenantTemplateResource` response shape with the sorted env_override_keys,
the template slug route constraint, deviations 74 and 75, with the feature
tests in `tenancy/platform_templates_test.go`); task 101118 added the platform
API's operation endpoints and the Prometheus scrape endpoint
(`tenancy/handlers_operations.go`, `tenancy/metrics.go`, `tenancy/routes.go`
and `core/package.go`: the Index and Show operation endpoints behind the same
platform middleware chain, the bare `GET /metrics` route with the
platform-host and scraper gate — the CIDR/token check, the
forwarded-header refusal and the plain-text 404 — and the tenant gauges the
tenancy collector registers through the `RegisterMetricsCollector` hook,
deviations 76 to 80, with the feature tests in `tenancy/operations_test.go`
and `tenancy/metrics_test.go`); task 101119 consolidated the configuration
(`tenancy/config.go`: the package `Config` reads every `ulams_tenancy` key
from the environment in `Register`, and the naming layer, the derived quota
and the provisioner wiring read through it, replacing the direct environment
reads of tasks 101102 and 101105, deviations 81 to 83, with the tests in
`tenancy/config_test.go` and `tenancy/config_internal_test.go`); task 101120
completed the platform API's test coverage (`tenancy/platform_api_test.go`
and `tenancy/platform_template_api_test.go`: the ports of the remaining
`PlatformApiTest` and `PlatformTemplateApiTest` cases — the API-off 404s,
the permission refusals, the creation's full field set, the failed-tenant
resume, the scoped tokens and the meta advertisement, the template routes'
gates, the tenant created from a template for a purpose and the quota,
reference and unknown-template refusals) and added the platform
scoped-token gate (`tenancy/middleware_scopes.go`: the `PlatformScopes`
middleware on the platform route group, deviations 84 to 86). With task
101118 the PHP package's HTTP surface and observability are fully ported;
what remains unported is the Swagger operationIds below.

`PlatformTenantSwagger`
(`src/Http/Controllers/Swagger/PlatformTenantSwagger.php`),
`PlatformTemplateSwagger`
(`src/Http/Controllers/Swagger/PlatformTemplateSwagger.php`) and
`PlatformOperationSwagger`
(`src/Http/Controllers/Swagger/PlatformOperationSwagger.php`): the port has no
OpenAPI layer yet, so the platform tenant, template and operation endpoints'
Swagger operationIds are not ported; they come with the OpenAPI task. The
template operationIds are `platform.templates.get`,
`platform.templates.by-slug.get`, `platform.templates.post` and
`platform.templates.by-slug.delete`; the operation operationIds are
`platform.operations.get` and `platform.operations.by-id.get`.