needs: 101503 101505
gate: port/gates/go.sh permissions
mode: yolo
commit: test(permissions): port the roles create, read and list tests
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the PHPUnit feature tests for the roles create, read and list
endpoints — 10 test methods — as Go feature tests. The handlers come from
101503; the seeder from 101505. The two-tenant isolation tests for these
endpoints already exist in 101503 — extend them only if you find a gap, do
not duplicate them.

## PHP to read (line counts verified with `wc -l`)

- `api/packages/permissions/tests/TestCase.php` (62) — the test base:
  seeds `PermissionTableSeeder` in setUp; helpers `authenticateAsAdmin()`
  (creates a user, assigns the `admin` role) and `findPermissionByName()`
- `api/packages/permissions/tests/Api/RolesCreateTest.php` (73)
- `api/packages/permissions/tests/Api/RolesReadTest.php` (55)
- `api/packages/permissions/tests/Api/RolesListTest.php` (107)

About 297 lines in total.

## Go test files

- `api-go/permissions/admin_handlers_test.go` — extend with the ported
  tests (or a new `roles_test.go` in the same package; keep the helpers
  from 101503 reusable).

## Test setup

The PHP tests authenticate an admin user whose `admin` role carries the six
`permission_role_*` permissions (the seeder runs in setUp). The Go
equivalent, following the house pattern: `tests.New(t)` +
`tenancytest.TwoTenants(t, client)`, the example §2.7 helpers, and either
run `SeedPermissionTable` (101505) inside the tenant context and assign the
`admin` role to the user, or grant the six permissions directly with
`permissions.GivePermission`. The roles/permissions tables come from the
permissions package migrations under `RefreshDatabase`. The tutor user (the
403 case) is a user with no `permission_role_create`.

## Test methods to port

The inventory counts 10 test methods across the three files; verify the
count and names against the files. The bullets below summarise what each
file asserts.

RolesCreateTest (4):
- admin creates a role → 200, `data.name` equals the slugified input
  ("lkdfsj lfds lkjfsd lkjsl87923 dfs" → "lkdfsj-lfds-lkjfsd-lkjsl87923-dfs"),
  `PermissionRoleChanged` dispatched with the user and the role
  (`eventtest.New(client)` + `AssertDispatched`, the pattern in
  `api-go/settings/handlers_admin_config_test.go`).
- tutor (no `permission_role_create`) → 403.
- missing `name` → 422.
- guest → 401.

RolesReadTest (3):
- admin reads a role → 200 with ALL api-guard permissions, `assigned` true
  for the granted ones and false otherwise (create the test permissions
  with the seeder or `model.FirstOrCreate` and grant one to the role first).
- guest → 401.
- missing role → 404.

RolesListTest (3):
- admin lists → 200 with the `{success, data, meta, message}` envelope
  containing a created role.
- `name=tut` filter → exactly 1 result, "tutor" (the test database holds
  the student/tutor/admin roles — run the core `SeedRoles` seeder or create
  them in the test).
- sorting by `name` and by `id`, ASC and DESC.
- guest → 401.

## Deviations to record (append to port/packages/permissions/deviations.md)

- Any assertion the Go port cannot make identically (for example the exact
  404 message text of a missing role), with the reason.