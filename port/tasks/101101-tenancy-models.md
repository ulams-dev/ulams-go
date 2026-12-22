needs: 000030 000040 000050 000090 000100
gate: port/gates/go.sh tenancy
mode: yolo
commit: feat(tenancy): port the tenancy registry models and migrations
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the data layer of the `tenancy` package: the four registry tables that
do not exist yet, their models, the `StorageCredentials` value type and the
step-recording methods of the `Tenant` model. All of it lives in the platform
database; every migration is a no-op on tenant hosts in PHP, and the Go port's
`HasTable` guard is the established equivalent (deviations 5 and 10).

## Already ported — do not recreate

- The `tenants` table and the `Tenant` model: tasks 000030–000050 built
  `api-go/tenancy/migrations/migrations.go` (`createTenantsTable`, every
  column of the PHP schema including `demo`, `env_overrides`, `storage_key`,
  `storage_secret`, `commerce_channel`, `commerce_webhook_secret`) and
  `api-go/tenancy/tenant.go` (the `Tenant` model with the encrypted casts and
  the status constants). The PHP migrations 2026_10_08/09/10/13/29 (210 lines
  together) are NOT read; the parity list in
  `port/packages/tenancy/deviations.md` confirms the columns.
- The `Identify` middleware, host resolution and the tenant registry
  (the `RejectUnknownHost` parity): task 000030. Not read.
- `TenantContext` (`slug()`/`isPlatform()`): `tenancy.From(ctx)` already
  answers it; task 101102 records the parity, no code here.

## PHP to read (line counts verified with `wc -l`)

- `api/packages/tenancy/database/migrations/2026_10_11_000000_create_tenant_upgrade_steps_table.php` (38)
- `api/packages/tenancy/database/migrations/2026_10_12_000000_create_tenant_operations_table.php` (44)
- `api/packages/tenancy/database/migrations/2026_10_27_000000_create_tenant_templates_and_derivations.php` (61)
- `api/packages/tenancy/src/Models/TenantOperation.php` (127)
- `api/packages/tenancy/src/Models/TenantTemplate.php` (29)
- `api/packages/tenancy/src/Models/TenantDerivation.php` (31)
- `api/packages/tenancy/src/Models/TenantUpgradeStep.php` (27)
- `api/packages/tenancy/src/Models/Tenant.php` (138) — read only the methods
  `storageCredentials`, `hasCompleted`, `markCompleted`, `forget` (the column
  list and casts are already ported in `api-go/tenancy/tenant.go`)
- `api/packages/tenancy/src/Storage/StorageCredentials.php` (53)
- `api/packages/tenancy/tests/Unit/TenantModelTest.php` (53)

About 601 lines in total.

## Tables (platform database only)

- `tenant_upgrade_steps` — `id` bigIncrements; `target` string(191)
  ('platform' or a tenant slug); `step` string(191); `since` string(64)
  nullable; `ran_at` timestamp default current. No `updated_at`
  (`$timestamps=false`). Unique (`target`, `step`).
- `tenant_operations` — `id` string(26) PK (ULID, `$incrementing=false`,
  `$keyType='string'`); `kind` string(16) ('create'|'delete'); `tenant_slug`
  string(64) indexed; `status` string(16) indexed ('queued'|'running'|
  'succeeded'|'failed'); `steps` json nullable (list of
  `{name,status,startedAt,finishedAt,error}`); `input` json nullable; `error`
  text nullable; `requested_by` unsigned bigint nullable; `started_at`/
  `finished_at` timestamps nullable; `created_at`/`updated_at`.
- `tenant_templates` — `id` bigIncrements; `slug` string(40) unique; `name`
  string(100); `theme` string(40) nullable; `accent` string(7) nullable;
  `demo` boolean default false; `users` unsigned smallint default 0;
  `env_overrides` text nullable (encrypted JSON); `created_at`/`updated_at`.
- `tenant_derivations` — `id` bigIncrements; `tenant_slug` string(30) unique;
  `parent_slug` string(30) indexed; `template_slug` string(40) nullable;
  `purpose` string(32); `reference` string(128); `requested_by` string(190)
  nullable; `status` string(12) default 'active' ('active'|'deleted');
  `deleted_at` timestamp nullable — a MANUAL column, not the SoftDeletes
  trait; `created_at`/`updated_at`. Unique (`parent_slug`, `purpose`,
  `reference`).

## Models and value types

- `api-go/tenancy/operation.go` — the `TenantOperation` model: string ULID id
  (generate with the framework's ULID/UUID helper if it has one, else record
  the generator you chose in `port/DEPENDENCIES.md`), the kind/status
  constants (`KindCreate`/`KindDelete`, `StatusQueued`/`Running`/`Succeeded`/
  `Failed`, `ActiveStatuses`), the `steps`/`input` JSON casts and the
  `Start`, `IsActive`, `MarkRunning`, `RecordStep`, `MarkSucceeded`,
  `MarkFailed` methods with the PHP semantics: 'running' closes the previous
  running step and opens this one, 'done' closes it, 'skipped' marks it;
  `MarkSucceeded` turns running into succeeded and pending into skipped;
  `MarkFailed` truncates the step error to 1000 and the operation error to
  2000 characters.
- `api-go/tenancy/template.go` — the `TenantTemplate` model; `env_overrides`
  encrypted (`crypt.Encrypted[map[string]string]`, the existing `tenant.go`
  pattern), `demo` boolean, `users` integer.
- `api-go/tenancy/derivation.go` — the `TenantDerivation` model with the
  ACTIVE/DELETED constants and the manual `deleted_at` pointer field.
- `api-go/tenancy/upgrade_step.go` — the `TenantUpgradeStep` model with the
  `Platform` constant ("platform"), no timestamps.
- `api-go/tenancy/storage_credentials.go` — the `StorageCredentials` value
  type: public `AccessKey`, the secret held so that only `Secret()` reveals
  it, and every serialisation path (String, JSON, debug) redacts the secret
  the way the PHP `__debugInfo`/`jsonSerialize`/`__toString`/`__serialize` do.
- Extend `api-go/tenancy/tenant.go` with the PHP methods:
  `StorageCredentials()` (from the storage_key/secret columns, nil when
  absent), `HasCompleted(step)`, `MarkCompleted(step)` (writes an ISO-8601
  timestamp into `steps` and saves) and `Forget(steps...)` (removes step keys
  without saving). The URL methods (`apiUrl`/`frontUrl`/`adminUrl`) come with
  `TenantNaming` in task 101102 — leave them out here.

## Go files to create or change

- `api-go/tenancy/migrations/migrations.go` — append the three migrations
  (names sort after `2026_12_20_000000_create_tenants_table`; guard each on
  the table's absence).
- `api-go/tenancy/operation.go`, `template.go`, `derivation.go`,
  `upgrade_step.go`, `storage_credentials.go`
- `api-go/tenancy/tenant.go` — extend with the four methods
- `api-go/tenancy/models_test.go` — port `tests/Unit/TenantModelTest.php`
  (3 tests): secrets encrypted at rest and hidden from serialisation, steps
  recorded by `MarkCompleted`/`Forget`.

## Tests

Port `tests/Unit/TenantModelTest.php` (53). Plus Go tests: the operations
model's step state machine (RecordStep running/done/skipped, MarkSucceeded,
MarkFailed truncation), the ULID id is a 26-character string, the templates
and derivations models round-trip their encrypted/nullable columns, and the
upgrade step model has no updated_at.

## Deviations to record (append to port/packages/tenancy/deviations.md)

- The `tenants` table, the `Tenant` model and `TenantContext` were already
  ported by tasks 000030–000050; this task adds the four remaining registry
  tables only.
- The PHP migrations' `TenantContext::isPlatform()` guard has no Go
  counterpart; the `HasTable` guard is the established pattern (deviations 5
  and 10 already cover it — reference them, do not duplicate).
- Whatever ULID generator you choose for `tenant_operations.id`.