needs: 101104
gate: port/gates/go.sh tenancy
mode: yolo
commit: feat(tenancy): port the database provisioners, command runner, domain registry and null provisioners
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the infrastructure side of the tenancy services: the two database
provisioners, the tenant command runner, the domain registry and the two null
provisioners.

## Already ported — do not recreate

- The contract interfaces: task 101103 (`api-go/tenancy/contracts.go`,
  `contracts.CommerceChannelProvisioner`).
- `tenancy.Run`/`Each`, the registry, the pools and the tenant URL building:
  tasks 000030–000050 (deviations 8, 9 and 11 describe them).
- The `Identify` middleware and host resolution: task 000030.

## PHP to read (line counts verified with `wc -l`)

- `api/packages/tenancy/src/Services/PostgresDatabaseProvisioner.php` (65)
- `api/packages/tenancy/src/Services/ManualDatabaseProvisioner.php` (44)
- `api/packages/tenancy/src/Services/ProcessTenantCommandRunner.php` (70)
- `api/packages/tenancy/src/Services/MultidomainRegistry.php` (81)
- `api/packages/tenancy/src/Services/NullCommerceChannelProvisioner.php` (24)
- `api/packages/tenancy/src/Services/NullStorageIdentityProvisioner.php` (31)
- `api/packages/tenancy/tests/Feature/ManualDatabaseProvisionerTest.php` (46)
- `api/packages/tenancy/tests/Feature/PostgresDatabaseProvisionerTest.php` (71)
- `api/packages/tenancy/tests/Unit/ProcessTenantCommandRunnerTest.php` (75)
- `api/config/database.php` — only the `pgsql_admin` connection block

About 507 lines in total.

## The database provisioners

- `api-go/tenancy/database_provisioner.go` — both implementations of
  `DatabaseProvisioner`:
  - The Postgres one runs on the named connection `pgsql_admin`
    (`ulams_tenancy.admin_connection`, default `pgsql_admin`): register the
    named connection from the environment in the package `Register`
    (`cfg.Database.Connections["pgsql_admin"]`, the env names the PHP
    `database.php` block uses) and reach it with `db.Connection(ctx,
    "pgsql_admin")`. `Ensure` — the identifier regex
    `/^[a-z_][a-z0-9_]{0,62}$/`, CREATE/ALTER ROLE with a quoted password,
    CREATE DATABASE when missing, REVOKE ALL FROM PUBLIC. `Drop` —
    pg_terminate_backend, DROP DATABASE/ROLE IF EXISTS.
  - The manual one opens the tenant database (`db.Open` with the tenant URL,
    the pools' `tenantURL` pattern) and runs `SELECT 1`; the error message
    never contains the password. `Drop` is a no-op (the operator owns the
    database).
  - The config key `ulams_tenancy.database_provisioner` ('admin'|'manual')
    selects the implementation; task 101119 wires it — here register both as
    services and export the selection helper.

## The tenant command runner

- `api-go/tenancy/command_runner.go` — the Go `TenantCommandRunner`. PHP
  spawns `php <binary> artisan <args> --no-interaction --domain=<host>` with
  a scrubbed environment and a 900 s timeout. The Go port runs commands
  IN-PROCESS in one long-lived process: resolve the tenant by host, bind it
  with `tenancy.Run` and invoke the named command on the application
  (`laravel.App.Call(ctx, console, name, args...)` is the `Artisan::call`
  equivalent — `api-go/serve.go` already uses it; find how package code
  reaches the `*laravel.App`, e.g. by registering it as a service in
  `Register`, and record the mechanism). The failure path throws with the
  command output, as PHP does. The env scrubbing (PHP unsets every key of
  `.env`/`.env.<host>` plus `$_ENV`, keeping PATH/HOME/USER/HOSTNAME/TMPDIR/
  LANG/TERM) has no in-process counterpart — record that.

## The domain registry

- `api-go/tenancy/domain_registry.go` — the Go `DomainRegistry`, backed by
  the platform database's `tenants` table instead of gecche/laravel-
  multidomain's env files (deviations 3 and 9 already establish this):
  `IsRegistered` = the registry resolves the host to an active tenant;
  `StoragePath` = the tenant's storage directory (the `tenancy.Disk` local
  fallback path `storage/app/tenants/<slug>`); `Add` records the env values
  on the tenant (`env_overrides`) and creates the storage directory — there
  is no `.env.<host>` file to write; `Remove` is the inverse. Record the
  deviation.

## The null provisioners

- `api-go/tenancy/nulls.go` — `NullCommerceChannelProvisioner` (implements
  `contracts.CommerceChannelProvisioner`: `Enabled` false, `Ensure` throws
  the logic error, `Disable` no-op) and `NullStorageIdentityProvisioner`
  (every method returns nil / no-op). Register both in the package
  `Register` as the defaults; task 101119 replaces them per config.

## Go files to create or change

- `api-go/tenancy/database_provisioner.go`, `command_runner.go`,
  `domain_registry.go`, `nulls.go`
- `api-go/tenancy/tenancy.go` — register the named `pgsql_admin` connection
  and the default implementations in `Register`
- `api-go/tenancy/database_provisioner_test.go`,
  `command_runner_test.go`, `domain_registry_test.go`

## Tests

Port `tests/Feature/ManualDatabaseProvisionerTest.php` (4) and
`tests/Feature/PostgresDatabaseProvisionerTest.php` (2) against the test
PostgreSQL (the `pgsql_admin` connection points at it; the test user needs
CREATEROLE/CREATEDB — check `port/compose.yml`). Port
`tests/Unit/ProcessTenantCommandRunnerTest.php` (3) adapted to the
in-process runner: the command runs for the tenant, the failure throws with
the output (use the framework's `processtest` fake if you chose a child
process, otherwise a registered probe command). Plus Go tests: the domain
registry resolves registered hosts and refuses unknown ones; the null
provisioners behave as PHP's. Every test that needs a running service uses a
timeout.

## Deviations to record (append to port/packages/tenancy/deviations.md)

- The command runner is in-process, not a child `php artisan` process; the
  env scrubbing has no counterpart.
- The domain registry is the tenants table, not the multidomain env files
  (extends deviations 3 and 9).
- The `pgsql_admin` connection registration and its env names.