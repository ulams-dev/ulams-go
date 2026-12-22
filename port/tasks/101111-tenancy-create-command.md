needs: 101110
gate: port/gates/go.sh tenancy
mode: yolo
commit: feat(tenancy): port the ulams:tenant:create command
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the `ulams:tenant:create` command — the operator-facing end of the
provisioning pipeline.

## Already ported — do not recreate

- `TenantLifecycle.Prepare`, `TenantProvisioner.Provision`,
  `TenantDerivations.Register`, `TenantNaming`, `StorageOwnership`: tasks
  101102–101104.
- The command framework and the tenant-slug argument pattern: notes §9 and
  `api-go/permissions/command.go`.

## PHP to read (line counts verified with `wc -l`)

- `api/packages/tenancy/src/Console/CreateTenantCommand.php` (121)
- `api/packages/tenancy/tests/Feature/CreateTenantCommandTest.php` (370) —
  port ONLY the create-command tests in this task (provisioning order,
  --db-password rules, resume after failure, theme/demo env rewriting,
  --redo, Passport key reuse, invalid input, platform-only guard); the
  sync-env/set-env/delete/list tests belong to task 101112

About 491 lines in total (the test file is read once; the split is by test
method).

## What the command does (from the inventory)

`ulams:tenant:create {slug} {--name --theme --accent --users --template
--derived-from --purpose --reference --requested-by --demo --db-password
--redo=*}` — registers the derivation when `--derived-from`, runs
`TenantLifecycle::prepare`, `TenantProvisioner::provision` with console step
output, the `StorageOwnership` hand-over, prints the URLs and the demo
accounts. Platform only.

## Go files to create or change

- `api-go/tenancy/create_tenant_command.go` — the `CreateTenant` command
  with the PHP arguments and flags (`Arguments() []laravel.Argument`,
  `Flags(*flag.FlagSet)`), the console step output (a reporter that prints
  each step's running/done/skipped state), the platform-only guard and the
  URL/demo-account output.
- `api-go/tenancy/create_tenant_command_test.go`

## Tests

Port the create-command tests of `tests/Feature/CreateTenantCommandTest.php`
with `client.Command("ulams:tenant:create")` and fake contract
implementations (the pattern of task 101104's tests): the full provisioning
order, the --db-password rules, resume after a failure, the theme/demo env
rewriting, --redo, the Passport key reuse, the invalid-input refusals and
the platform-only guard. Every test uses a timeout; provisioning in tests
runs against the test PostgreSQL and the local disk fallback (deviation 14).

## Deviations to record (append to port/packages/tenancy/deviations.md)

- The console output format if it differs from PHP's step lines.
- Any flag whose value the Go flag package cannot express the same way
  (repeated `--redo=*` maps to a string slice — verify).