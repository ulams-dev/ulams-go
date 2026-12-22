needs: 101107
gate: port/gates/go.sh tenancy
mode: yolo
commit: feat(tenancy): port the tenant jobs and the upgrade registry
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the two queued jobs (`ProvisionTenantJob`, `DeleteTenantJob`) and the
upgrade registry (`UpgradeSteps`, `UpgradeStep`, `UpgradeContext`,
`DefaultUpgradeSteps`). The `ulams:upgrade` command itself is task 101109.

## Already ported — do not recreate

- The provisioner and lifecycle: task 101104. The operations model and the
  upgrade-step model: task 101101.
- The queue framework: `queue.Dispatch`, `queue.OnConnection`, `queue.OnQueue`,
  the job `JobOptions()` method and the `Middleware()` method (notes §7).
- `tenancy.Run`/`Each` and the tenant-carrying queue middleware: tasks
  000030–000050 (deviations 11 and 12).

## PHP to read (line counts verified with `wc -l`)

- `api/packages/tenancy/src/Jobs/ProvisionTenantJob.php` (68)
- `api/packages/tenancy/src/Jobs/DeleteTenantJob.php` (60)
- `api/packages/tenancy/src/Upgrade/UpgradeSteps.php` (87)
- `api/packages/tenancy/src/Upgrade/UpgradeStep.php` (21)
- `api/packages/tenancy/src/Upgrade/UpgradeContext.php` (37)
- `api/packages/tenancy/src/Upgrade/DefaultUpgradeSteps.php` (37)

About 310 lines in total. No PHPUnit test file belongs to the jobs or the
registry alone; UpgradeCommandTest is ported by task 101109.

## Durable or in-process (notes §7) — record both in deviations.md

- `ProvisionTenantJob` — **durable**: `tries=1`, `timeout=1800`, routed to
  the long-job connection/queue (`queue.long_job.*`, ADR 0083); its effects
  (database, bucket, env files, child processes) must survive a restart and a
  crash mid-provision must not lose the operation.
- `DeleteTenantJob` — **durable**: same reasons (drop database, delete
  bucket objects, remove env file, purge Redis).

## The jobs

- `api-go/tenancy/jobs.go` — both jobs as structs with exported data fields
  (the operation id, the user id for provision) and
  `Handle(ctx context.Context) error`:
  - `ProvisionTenantJob` loads the `TenantOperation`, resolves the tenant,
    runs `TenantProvisioner.Provision` with a step reporter that records onto
    the operation (`RecordStep`), marks the operation failed on error (the
    tenant keeps `last_error`), and hands the storage root over in a finally
    block (`StorageOwnership`).
  - `DeleteTenantJob` runs `TenantLifecycle.Delete` with the same reporter
    pattern.
  - These are PLATFORM jobs that visit one tenant: they carry the tenant id
    (or resolve it from the operation's tenant slug) and bind it with
    `tenancy.Run` — the notes §7 platform-job pattern. Do NOT use
    `tenancy.Bind` (the dispatching context is the platform).
  - `JobOptions()`: `Tries(1)`, `Timeout(1800 * time.Second)`,
    `Queue("long_job")`, connection `long_job`. Register the `long_job`
    queue connection in the package `Register`
    (`Registrar.QueueConnection` or `cfg.Queue.Connections["long_job"]`, the
    database driver on the platform database — read the framework docs
    `queues.md` "Defining your own connections"); record the concrete
    connection the PHP `QUEUE_CONNECTION` resolves at runtime as an unknown.

## The upgrade registry

- `api-go/tenancy/upgrade.go` — the port of `UpgradeSteps` (a
  process-wide registry: `Register(name, callback, since, once, scope,
  requiresCommand)`, `Command(name, command, arguments, ...)` wrapping a
  single command, `All()`, `ForScope(isPlatform)`, `Flush()`; scopes BOTH/
  PLATFORM/TENANT), `UpgradeStep` (the DTO) and `UpgradeContext` (target,
  host, `IsPlatform()`, `Artisan(command, arguments)` — in-process for the
  platform, tenant-bound for a tenant; a non-zero exit throws). The
  `DefaultUpgradeSteps.Register()` call registers the ten default steps
  (`sync_env`, `h5p_export_config`, `migrate`, `permissions`,
  `commerce_channel`, `lti_keys`, `cmi5_move_to_bucket`,
  `meetings_purge_frames`, `disarm_legacy_social_passwords`,
  `recreate_views`) with their since/once/scope/requiresCommand flags. The
  steps whose commands come from unported packages (lti, cmi5, meetings,
  auth) are registered but skip at run time when the command is not
  registered — the registry must expose "is the command registered" for that
  check (task 101109 uses it). Register the defaults from the package
  `Register` (idempotent: flush-then-register or a once guard — record).

## Go files to create or change

- `api-go/tenancy/jobs.go`, `api-go/tenancy/upgrade.go`
- `api-go/tenancy/tenancy.go` — register the jobs and the `long_job` queue
  connection in `Register`
- `api-go/tenancy/jobs_test.go`, `api-go/tenancy/upgrade_test.go`

## Tests

Go tests: the jobs run the provisioner/lifecycle with a step reporter that
lands on the operation (`client.Attempt(jobs.ProvisionTenantJob{...})` with
fakes for the contracts), the failure path marks the operation failed, the
job options carry tries=1/timeout/queue; the registry — scopes, once vs
every, the command wrapper, `ForScope`, the default steps' flags, and the
registered-command check answering false for an unported package's command.

## Deviations to record (append to port/packages/tenancy/deviations.md)

- The two durable-job decisions (PHP class, durable, reason) — one line each
  per notes §7.
- The `long_job` connection registration and the runtime-resolved PHP
  connection (inventory Unknowns).
- The registry's once-guard for idempotent registration.