needs: 101504 101507
gate: port/gates/go.sh permissions
mode: yolo
commit: test(permissions): port the roles update and delete tests
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the PHPUnit feature tests for the roles update and delete endpoints as
Go feature tests. The handlers come from 101504; the test helpers and setup
from 101507. The two-tenant isolation tests for these endpoints already
exist in 101504 — extend them only if you find a gap, do not duplicate them.

## PHP to read (line counts verified with `wc -l`)

- `api/packages/permissions/tests/Api/RolesUpdateTest.php` (122)
- `api/packages/permissions/tests/Api/RolesDeleteTest.php` (82)

About 204 lines in total.

## Go test files

- `api-go/permissions/admin_handlers_test.go` — extend with the ported
  tests (or a new `roles_test.go` in the same package; reuse the helpers
  from 101507).

## Test methods to port

The inventory counts 10 test methods across the two files; verify the count
and names against the files. The bullets below summarise what each file
asserts.

RolesUpdateTest (5):
- admin PATCHes an existing role's permissions → 200 and
  `PermissionRoleChanged` dispatched with the user and the role. Note the
  PHP test's quirk: its post-patch `assigned` assertions reuse the objects
  fetched BEFORE the patch (stale, trivially true) — port the meaningful
  assertion (200 + the event + the database state after the sync) and
  record the quirk.
- update with an unknown permission name → 404 (the test's comment quotes
  "There is no permission named `permission_out` for guard `api`.").
- update of the `admin` role → 404 with the fragment
  `{"success": false, "message": "Admin role cannot be updated"}`.
- guest → 401.
- update of a missing role → 404 (the service creates the role first, then
  the sync fails on the unknown permissions — the role stays created;
  assert the 404 and, if the framework lets you, the created role).

RolesDeleteTest (5):
- admin deletes an existing role → 200, the role is gone from the database,
  `PermissionRoleRemoved` dispatched (eventtest).
- delete of a nonexistent role → 404 and the event NOT dispatched
  (`AssertNotDispatched` or the eventtest equivalent — check the
  eventtest API in the bundled docs).
- delete of a missing role → 404 (the file has two near-identical tests for
  this case, `testAdminCanNotDeleteRole` and
  `testAdminCannotDeleteMissingRole`; port both or merge them and record
  it).
- delete of the `admin` role → 403.
- guest → 401.

## Deviations to record (append to port/packages/permissions/deviations.md)

- The stale-object quirk in the update test, if you port it differently.
- Any assertion the Go port cannot make identically, with the reason.