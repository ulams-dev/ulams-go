needs: 101106
gate: port/gates/go.sh tenancy
mode: yolo
commit: feat(tenancy): port the H5P service config exporter and its command
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the `H5PServiceConfigExporter` (the atomic `.env` export for the
separate Node H5P service) and the `ulams:h5p:export-config` command that
drives it.

## Already ported — do not recreate

- `TenantNaming` (the env value map, `Origin`), the key-permission and
  ownership helpers: tasks 101101–101102.
- The provisioner's call site for the export: task 101104 declared it — wire
  the real exporter into it here.
- The framework's `process` package and `storage` disks: not needed here;
  the exporter writes plain files.

## PHP to read (line counts verified with `wc -l`)

- `api/packages/tenancy/src/Services/H5PServiceConfigExporter.php` (197)
- `api/packages/tenancy/src/Console/ExportH5PServiceConfigCommand.php` (58)
- `api/packages/tenancy/tests/Unit/H5PServiceConfigExporterTest.php` (157)

About 412 lines in total.

## What the exporter does (from the inventory)

- `KEYS` — the 17 env keys the H5P service reads: APP_URL, FRONTEND_URL,
  ADMIN_URL, TENANT_SLUG, DB_HOST, DB_PORT, DB_DATABASE, DB_USERNAME,
  DB_PASSWORD, AWS_ENDPOINT, AWS_DEFAULT_REGION, AWS_ACCESS_KEY_ID,
  AWS_SECRET_ACCESS_KEY, AWS_BUCKET, AWS_USE_PATH_STYLE_ENDPOINT,
  PASSPORT_PUBLIC_KEY, H5P_INTERNAL_TOKEN.
- `Enabled()` — false without `H5P_SERVICE_CONFIG_DIR`
  (`ulams_tenancy.h5p_service_config_dir`); every export is a no-op then.
- `ExportPlatform()`, `ExportTenant(ctx, host, storagePath)`, `Remove(host)`.
- `filter(contents)` — parses a dotenv file and intersects it with `KEYS`.
  PHP uses `Dotenv::parse` (vlucas/phpdotenv); Go has no equivalent library
  — write the small parser (KEY=VALUE, quotes, comments, export prefix) by
  hand and record it.
- Writes `.env`, `.env.<host>`, `keys/oauth-public.key` and
  `keys/<host_underscored>/oauth-public.key` atomically (temp file + rename,
  mode 0640) and hands the root over to the storage owner
  (`StorageOwnership`, task 101102). Host traversal in the file name is
  rejected.

## The command

- `ulams:h5p:export-config` — `ExportPlatform` + every provisioned tenant
  (`tenancy.Each`). Platform only: refuse on a tenant context the way the
  PHP command does (check how the other platform commands guard; record).

## Go files to create or change

- `api-go/tenancy/h5p_export.go` — the exporter as package-level functions
  or a small struct resolved from the application (the provisioner's call
  site from task 101104 must use it)
- `api-go/tenancy/export_h5p_config_command.go` — the command
- `api-go/tenancy/h5p_export_test.go`

## Tests

Port `tests/Unit/H5PServiceConfigExporterTest.php` (6: exports only the
service's keys, remove deletes the files, root hand-over, disabled without
the directory, host traversal rejected, the command exports platform +
tenants) against temp directories. Plus a Go test: the dotenv filter keeps
the 17 keys and drops everything else, and the atomic write leaves no temp
file behind on failure.

## Deviations to record (append to port/packages/tenancy/deviations.md)

- The hand-written dotenv parser instead of vlucas/phpdotenv.
- The platform-only guard mechanism of the command.