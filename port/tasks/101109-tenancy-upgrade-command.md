needs: 101108
gate: port/gates/go.sh tenancy
mode: yolo
commit: feat(tenancy): port the ulams:upgrade command
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the `ulams:upgrade` command: the per-target upgrade runner over the
registry built in task 101108.

## Already ported — do not recreate

- The upgrade registry (`UpgradeSteps`, `UpgradeStep`, `UpgradeContext`,
  `DefaultUpgradeSteps`): task 101108.
- The `TenantUpgradeStep` model: task 101101.
- The command framework (`laravel.Command`, `Arguments()`, `Flags()`,
  `console.Console`): notes §9; the `permissions:sync` command
  (`api-go/permissions/command.go`) is the pattern for a command that takes
  an optional tenant slug and fans out with `tenancy.Run`/`Each`.

## PHP to read (line counts verified with `wc -l`)

- `api/packages/tenancy/src/Console/UpgradeCommand.php` (206)
- `api/packages/tenancy/tests/Feature/UpgradeCommandTest.php` (212)

About 418 lines in total.

## What the command does (from the inventory)

`ulams:upgrade {--tenant=* --platform-only --force-step=* --dry-run}` —
runs `UpgradeSteps::forScope` per target: the platform in-process, each
tenant through the tenant command runner with the `UpgradeCommand::tokens()`
argument conversion; one-off steps are recorded in `tenant_upgrade_steps`
(updateOrCreate); steps whose `requiresCommand` is not registered are
skipped and NOT recorded; inactive tenants are skipped; prints a per-target
report. Platform only (refuse on a tenant context).

## Go files to create or change

- `api-go/tenancy/upgrade_command.go` — the `Upgrade` command: `Name()`
  returns `ulams:upgrade`, the flags `--tenant` (string slice),
  `--platform-only`, `--force-step` (string slice), `--dry-run`. The
  per-target execution binds the tenant with `tenancy.Run` and invokes the
  step callbacks / commands in-process (task 101105's command runner or the
  registry's in-process `Artisan` — reuse what exists, do not build a second
  mechanism). The `tokens()` argument conversion ports as-is (read the PHP
  method; it converts `--key=value` tokens for the child process — in-process
  it may be a pass-through; record what you do).
- `api-go/tenancy/upgrade_command_test.go`

## Tests

Port `tests/Feature/UpgradeCommandTest.php` (11 tests: default steps per
tenant, one-off steps once, --force-step, failure isolation between tenants,
--dry-run, missing-command skip, platform target recorded, inactive tenants
skipped, unknown tenant/step errors, platform-only guard, tokens()
conversion) with `client.Command("ulams:upgrade")`. The requiresCommand steps
of unported packages (lti, cmi5, meetings, auth) are not registered in the
test app — register probe commands in the test to prove both the run and the
skip paths.

## Deviations to record (append to port/packages/tenancy/deviations.md)

- The `tokens()` conversion under in-process execution.
- Any difference in the per-target report output.