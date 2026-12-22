needs: 101118
gate: port/gates/go.sh tenancy
mode: yolo
commit: feat(tenancy): port the tenancy provider, config and wiring
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the service provider and the config file: consolidate every
`ulams_tenancy` setting into the package `Config`, wire the provisioners
per config, and make the package registration complete (commands, jobs,
routes, the upgrade defaults, the metrics collector, the rate limiter).

## Already ported — do not recreate

- The package skeleton, the registry, the pools, the `Identify` middleware
  and the partial `Config` (EnforceKnownHosts, PlatformHosts): tasks
  000030–000050.
- Every component the earlier tasks registered: the routes (101115–101118),
  the commands (101109–101114), the jobs and the upgrade defaults (101108),
  the null provisioners and the named `pgsql_admin` connection (101105),
  the metrics collector (101118). This task CONSOLIDATES and WIRES; it does
  not re-register what exists.

## PHP to read (line counts verified with `wc -l`)

- `api/packages/tenancy/src/UlamsTenancyServiceProvider.php` (127)
- `api/packages/tenancy/src/config.php` (147)

About 274 lines in total.

## The config (from the inventory)

Every `ulams_tenancy` key with its env var and default moves into the
package `Config` struct, read in `Register` from `app.Env()`: tenant_slug,
enforce_known_hosts, platform_command_host, new_sites, platform_hosts, the
naming patterns (scheme, port, api_host, front_host, admin_host,
content_host, email_domain, database, bucket, redis_prefix,
storage_public_url, bucket_public_url), inherited_env, derived.max_per_parent,
demo_password, the s3 block (endpoint, region, key, secret,
use_path_style_endpoint, public_read_policy), storage_identity (driver,
endpoint), admin_connection, database_provisioner, scheduler_lock,
platform_api, php_binary, process_timeout, h5p_service_config_dir. The
tasks that read the environment directly (101102 naming, 101105 provisioners)
switch to the `Config` here; record the consolidation.

## The wiring (from the inventory)

- The provisioner singletons per config: `database_provisioner`
  ('admin' → PostgresDatabaseProvisioner, 'manual' → ManualDatabaseProvisioner),
  `storage_identity.driver` ('none' → null, 'seaweedfs' →
  SeaweedFsIdentityProvisioner), the bucket provisioner from the s3 block,
  the command runner (task 101105's in-process runner), the commerce
  provisioner (the null default; commerce-sylius replaces it later).
- The rate limiter `ulams-platform` (60/min per authenticated user id or IP)
  — the task 101115 middleware uses it; consolidate its configuration here.
- `DefaultUpgradeSteps` registration and the metrics registration: verify
  they happen exactly once (the tasks registered them; make the wiring the
  single place if it is not).
- The command registration: all thirteen commands listed in the provider
  (`src/UlamsTenancyServiceProvider.php:110-125`).
- `platform_api` gating: the `EnsurePlatformApi` middleware reads the config
  value here.

## Go files to create or change

- `api-go/tenancy/tenancy.go` — the extended `Config` and the wiring in
  `Register` (idempotent)
- `api-go/tenancy/config.go` — the config struct and its env reading, if it
  no longer fits in tenancy.go
- `api-go/tenancy/config_test.go`

## Tests

Go tests: every config key reads its env var with the PHP default (table
test); the wiring selects the provisioners per config (the manual database
provisioner when `TENANCY_DATABASE_PROVISIONER=manual`, the seaweedfs
identity when `TENANCY_S3_IDENTITY_DRIVER=seaweedfs`, the nulls otherwise);
the platform API gate follows `TENANCY_PLATFORM_API`; the registration is
idempotent (calling `Register` twice produces the same registrations — the
existing package tests cover the middleware; extend them).

## Deviations to record (append to port/packages/tenancy/deviations.md)

- The config consolidation: the Go port has no config files; every key is
  read from the environment in `Register` (the PHP publishable config has no
  counterpart — record the key→env map location).
- The provisioner wiring replaces the null defaults registered by tasks
  101105/101106.
- `php_binary` and `process_timeout` have no counterpart under in-process
  execution (deviation from task 101105) — record.