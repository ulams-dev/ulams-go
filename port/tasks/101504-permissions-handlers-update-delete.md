needs: 101503
gate: port/gates/go.sh permissions
mode: yolo
commit: feat(permissions): port the roles admin update and delete handlers
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the last two `/api/admin/roles` routes — delete and update — with their
FormRequest validation, permission checks, error mapping and events. The
service functions come from task 101502; the handlers file, routes file and
test helpers come from 101503.

## Routes (PHP `src/routes.php`: prefix `api/admin/roles`, middleware `auth:api`)

| Method | Path | Permission (Gate::check in the FormRequest) |
|--------|------|---------------------------------------------|
| DELETE | /api/admin/roles/{name} | `permission_role_delete` |
| PATCH | /api/admin/roles/{name} | `permission_role_update` |

Same middleware pattern as 101503: `passport.Auth` +
`permissions.Require("<permission>")`; the member parameter is `name`.

## JSON shapes and error behaviour (the controller l.58-79)

- delete success: `{"success": true, "data": true, "message": "role deleted
  successfully"}` — `compat.OK(true, ...)`; the PHP `sendResponse($deleted)`
  puts the boolean `true` under data. Dispatch `PermissionRoleRemoved`
  (user + the deleted role's data) — only on success: the PHPUnit test
  asserts the event is NOT dispatched when the role is missing.
- delete of "admin": 403 `{"success": false, "message": "Admin role cannot
  be deleted"}` — `compat.Error(403, ...)` (the PHP catches
  AdminRoleException first and answers 403).
- delete of a missing role: 404 `{"success": false, "message": ...}` —
  `compat.Error(404, ...)`.
- update success: `{"success": true, "data": [{"id":..,"name":..,
  "guard_name":..,"assigned":..}], "message": "role permissions list updated
  successfully"}` — `compat.OK`. Dispatch `PermissionRoleChanged`.
- update of "admin": **404** `{"success": false, "message": "Admin role
  cannot be updated"}` — NOT 403: the PHP update catches the
  AdminRoleException as a generic Exception and answers sendError's default
  404. The PHPUnit test asserts the fragment
  `{"success": false, "message": "Admin role cannot be updated"}`.
- update with an unknown permission name: 404 with the spatie message
  "There is no permission named `<name>` for guard `api`." (the service
  error from 101502; the tests assert the status only).
- update of a missing role: the service creates the role first
  (find-or-create) and the sync then fails on the unknown permissions →
  404; the role stays created (PHP quirk — reproduce it; the PHPUnit
  testAdminMissingRole relies on this flow).
- Validation failures: 422. Unauthenticated: 401.

## Validation (the FormRequests)

- update (body): `permissions.*` string (an array of strings; each element
  must be a string).
- delete: no rules.

## PHP to read (line counts verified with `wc -l`)

- `api/packages/permissions/src/Http/Requests/RoleUpdateRequest.php` (30)
- `api/packages/permissions/src/Http/Requests/RoleDeleteRequest.php` (28)
- `api/packages/permissions/src/Http/Controllers/PermissionsAdminApiController.php` l.58-79 (22)

About 80 lines in total.

## Go files to create or change

- `api-go/permissions/admin_handlers.go` — the `Delete` and `Update`
  handlers and the `RoleUpdate` input struct (the `permissions` field).
- `api-go/permissions/admin_routes.go` — register the two routes.
- `api-go/permissions/admin_handlers_test.go` — the tests below.

## Tests

Feature tests over HTTP (the helpers from 101503):

- delete: an admin user holding `permission_role_delete` deletes an
  existing role → 200 with `data: true` and the message; the role is gone
  from the database; `PermissionRoleRemoved` dispatched (eventtest).
- delete of a nonexistent role → 404 and the event NOT dispatched.
- delete of "admin" → 403 with the message.
- update: an admin user holding `permission_role_update` PATCHes a role's
  permissions → 200 with the permission list and `assigned` flags;
  `PermissionRoleChanged` dispatched.
- update with an unknown permission name → 404.
- update of "admin" → 404 with the fragment
  `{"success": false, "message": "Admin role cannot be updated"}`.
- update of a missing role → 404.
- guest → 401 on both; a user without the permission → 403 on both.
- The two-tenant isolation test for these endpoints: a role deleted on
  tenant a still exists on tenant b, and a role whose permissions were
  replaced on a keeps its old list on b.

## Deviations to record (append to port/packages/permissions/deviations.md)

- The update of "admin" answers 404, not 403 (the PHP catch order above) —
  parity, but note it because it surprises.
- The PATCH-creates-the-role quirk (a missing role is created before the
  sync fails).