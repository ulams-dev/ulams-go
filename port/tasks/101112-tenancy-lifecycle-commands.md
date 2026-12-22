needs: 101111
gate: port/gates/go.sh tenancy
mode: yolo
commit: feat(tenancy): port the tenant delete, list, sync-env, set-env and recreate-views commands
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the five remaining tenant lifecycle commands: `ulams:tenant:delete`,
`ulams:tenant:list`, `ulams:tenant:sync-env`, `ulams:tenant:set-env` and
`ulams:db:recreate-views`.

## Already ported — do not recreate

- `TenantLifecycle.Delete`/`ApplyEnv`, `TenantProvisioner.SyncRuntime`/
  `RotateStorageKey`/`PruneStorageKeys`, the H5P export: tasks 101104,
  101107.
- The command framework and the platform-only guard pattern: notes §9 and
  task 101111.

## PHP to read (line counts verified with `wc -l`)

- `api/packages/tenancy/src/Console/DeleteTenantCommand.php` (48)
- `api/packages/tenancy/src/Console/ListTenantsCommand.php` (42)
- `api/packages/tenancy/src/Console/SyncTenantEnvCommand.php` (68)
- `api/packages/tenancy/src/Console/SetTenantEnvCommand.php` (52)
- `api/packages/tenancy/src/Console/RecreateViewsCommand.php` (62)
- `api/packages/tenancy/tests/Feature/CreateTenantCommandTest.php` (370) —
  ONLY the sync-env/set-env/delete/list test methods (the file was read in
  task 101111; re-read only the ranges of those tests)

About 392 lines in total.

## What the commands do (from the inventory)

- `ulams:tenant:delete {slug} {--force --with-derived}` —
  `TenantLifecycle::delete`; requires --force. Platform only.
- `ulams:tenant:list {--hosts}` — a table of tenants (slug, name, theme,
  demo, status, hosts, step count) or just the API hosts of active tenants.
  Platform only.
- `ulams:tenant:sync-env {--migrate --rotate-storage-keys
  --prune-storage-keys --tenant=*}` — the H5P platform export + per tenant:
  optional key rotation, `SyncRuntime` (env file, keys, optional migrate),
  the ownership hand-over, optional prune. Platform only.
- `ulams:tenant:set-env {slug} {--set=* --unset=*}` —
  `TenantLifecycle::applyEnv`; prints the override key NAMES only (never the
  values). Platform only.
- `ulams:db:recreate-views` — recreates the `searchable_events` SQL view
  over `webinars`/`stationary_events` with the current
  `\App\Models\Webinar`/`\App\Models\StationaryEvent` class names (the
  MySQL backslash escaping); a no-op when the tables/columns are missing.
  Runs for a tenant with --domain — in Go it runs on the tenant-bound
  context; the webinar/stationary-events packages are not ported, so the
  guard on the missing tables is what makes it safe here. Record that.

## Go files to create or change

- `api-go/tenancy/delete_tenant_command.go`, `list_tenants_command.go`,
  `sync_tenant_env_command.go`, `set_tenant_env_command.go`,
  `recreate_views_command.go`
- `api-go/tenancy/tenant_commands_test.go`

## Tests

Port the sync-env/set-env/delete/list tests of
`tests/Feature/CreateTenantCommandTest.php` with `client.Command(...)`:
sync-env (migrate, rotation, prune, --tenant limit), set-env (the allow-list
and the key-names-only output, the encryption at rest), delete --force
(including --with-derived) and list (both forms). Plus a Go test:
recreate-views is a no-op when the webinar tables are missing and creates
the view when they exist (create probe tables in the test). Every test uses
a timeout.

## Deviations to record (append to port/packages/tenancy/deviations.md)

- `ulams:db:recreate-views` runs on the tenant-bound context; the class
  names embedded in the view SQL stay PHP class-name strings (data, not
  imports); the command is a no-op until the webinar/stationary-events
  packages are ported.
- The `--hosts` output format if it differs from the PHP table.