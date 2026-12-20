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

## Not yet ported (later tasks)

Task 000030 ported the tenant registry, host resolution and the `Identify`
middleware; task 000040 added the per-tenant connection pools, the middleware's
connection binding, `tenancy.Run`/`tenancy.Each` and the `tenancytest` helper.
The rest of the PHP package is out of scope so far: the tenant-aware queue,
scheduler, cache and storage helpers (task 000050), provisioning
(`TenantProvisioner`, `PostgresDatabaseProvisioner`, `S3BucketProvisioner`,
storage identities), the console commands, the platform API (`/api/platform/*`),
templates, derivations, operations, upgrade steps, metrics and the H5P config
exporter.