needs: 101112
gate: port/gates/go.sh tenancy
mode: yolo
commit: feat(tenancy): port the ulams:tenant:template command
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the `ulams:tenant:template` command and the PHPUnit coverage of the
template and derivation services that ships with it.

## Already ported — do not recreate

- `TenantTemplates` (Find/Save/Delete) and `TenantDerivations` (Register/
  ActiveOf/MarkDeleted): task 101103.
- `TenantLifecycle.Prepare` (the template starting point): task 101104.
- The command framework and the platform-only guard: notes §9, task 101111.

## PHP to read (line counts verified with `wc -l`)

- `api/packages/tenancy/src/Console/TemplateCommand.php` (60)
- `api/packages/tenancy/tests/Feature/TenantTemplateTest.php` (148)
- `api/packages/tenancy/tests/Feature/DerivedTenantTest.php` (155)

About 363 lines in total.

## What the command does (from the inventory)

`ulams:tenant:template {slug} {--name --theme --accent --demo --users
--set=* --delete}` — `TenantTemplates::save/delete`. Platform only.

## Go files to create or change

- `api-go/tenancy/template_command.go` — the `Template` command with the PHP
  arguments and flags, the platform-only guard and the save/delete output.
- `api-go/tenancy/template_command_test.go` — port
  `tests/Feature/TenantTemplateTest.php` (8 tests: the template command
  CRUD, invalid templates, a new tenant starts from a template (options
  win), --users beats the template, a template never changes an existing
  tenant, an unknown template stops early, a later template change leaves
  tenants alone, the settings encrypted at rest) and
  `tests/Feature/DerivedTenantTest.php` (8 tests: the derivation recorded
  with the requester, the same reference resumes, one tenant per reference /
  one purpose per tenant, the quota, a derived tenant cannot be a parent, a
  refused option leaves no record, a parent with children is not deleted
  unless --with-derived, delete keeps the record and frees the quota and
  reference). The derivation tests drive `ulams:tenant:create
  --derived-from` (task 101111) and `ulams:tenant:delete --with-derived`
  (task 101112).

## Tests

The two ported files above, with `client.Command(...)` and fake contract
implementations. Every test uses a timeout.

## Deviations to record (append to port/packages/tenancy/deviations.md)

- Any difference in the command output or the quota error messages.