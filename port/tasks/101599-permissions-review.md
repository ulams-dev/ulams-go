needs: 101501 101502 101503 101504 101505 101506 101507 101508
gate: port/gates/go.sh && port/gates/file.sh port/packages/permissions/review.md REVIEW-COMPLETE
mode: yolo
commit: docs(permissions): review the ported permissions package
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Review task for the `permissions` package: compare `api-go/permissions/`
with `port/packages/permissions/inventory.md` route by route, model by
model and test by test, list what is missing, fix small gaps yourself, and
write `port/packages/permissions/review.md`.

## What to check

- All five routes exist with the same path, verb, middleware and permission
  check as the inventory's route table: GET /api/admin/roles
  (`permission_role_list`), GET /api/admin/roles/{name}
  (`permission_role_read`), POST /api/admin/roles
  (`permission_role_create`), DELETE /api/admin/roles/{name}
  (`permission_role_delete`), PATCH /api/admin/roles/{name}
  (`permission_role_update`), all behind passport auth (PHP `auth:api`).
- The JSON envelopes and field names: index `{success, data:[{id,name,
  guard_name}], meta, message:"roles list retrieved successfully"}`; show
  and update `{success, data:[{id,name,guard_name,assigned}], message}`
  with the messages "role permissions list retrieved successfully" /
  "role permissions list updated successfully"; create `{success, data:
  {id,name,guard_name}, message:"role created successfully"}` at status
  200 (the RoleResource quirk); delete `{success, data:true, message:"role
  deleted successfully"}`.
- The error behaviour: delete of "admin" → 403 "Admin role cannot be
  deleted"; update of "admin" → 404 "Admin role cannot be updated"; unknown
  permission on update → 404 with the spatie message; missing role on
  show/delete/update → 404; validation → 422; guest → 401; missing
  permission → 403.
- The seeder: the admin role and the six `permission_role_*` permissions on
  guard "api", the grant to admin, idempotency, and the six names declared
  with `permissions.Define`.
- The events: `PermissionRoleChanged` / `PermissionRoleRemoved` defined and
  dispatched on create/update/delete; no listeners (the PHP has none).
- The tests: the 20 PHPUnit test methods ported, plus a two-tenant
  isolation test for every endpoint.
- `port/packages/permissions/deviations.md` exists and records every
  deliberate difference (the spatie replacement, the UserAdmin → models.User
  parity, the create-200 quirk, the events in-process classification, the
  policy decision, the translations decision, the Swagger operationIds
  under "Not yet ported").

## What to do

- Fix small gaps yourself (about 150 lines of Go in total).
- For larger gaps, write follow-up task files
  `port/tasks/10159N-permissions-<slug>.md` (N from 0 to 8, the same format
  and size rules as the other task files, `needs:` 101599), list them in
  `review.md`, and still end with `REVIEW-COMPLETE`.
- Write `port/packages/permissions/review.md`: the route-by-route and
  test-by-test comparison, what is missing, what you fixed, the follow-up
  tasks, and end the file with the line `REVIEW-COMPLETE`.
- Run the gate: `port/gates/go.sh && port/gates/file.sh
  port/packages/permissions/review.md REVIEW-COMPLETE`.