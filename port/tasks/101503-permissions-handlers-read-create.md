needs: 101502
gate: port/gates/go.sh permissions
mode: yolo
commit: feat(permissions): port the roles admin index, show and create handlers
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port three of the five `/api/admin/roles` routes — index, show and create —
with their FormRequest validation, permission checks, response envelopes and
events. The service functions come from task 101502.

## Routes (PHP `src/routes.php`: prefix `api/admin/roles`, middleware `auth:api`)

| Method | Path | Permission (Gate::check in the FormRequest) |
|--------|------|---------------------------------------------|
| GET | /api/admin/roles | `permission_role_list` |
| GET | /api/admin/roles/{name} | `permission_role_read` |
| POST | /api/admin/roles | `permission_role_create` |

In Go the `auth:api` guard is `passport.Auth` and the Gate check is
`permissions.Require("<permission>")` route middleware (the Require
middleware answers the 403 "This action is unauthorized." the PHP
AuthorizationException renders). The package's `Register` registers the
routes with `app.API(routes)` — the `/api` prefix is added by the API group;
register the member parameter as `name` so the handlers read it from the
path. Register must stay idempotent.

## JSON shapes (the envelopes UlamsBaseController builds)

- index: `{"success": true, "data": [{"id":..,"name":..,"guard_name":..}],
  "meta": {...}, "message": "roles list retrieved successfully"}` —
  `compat.Paginated`. The data items carry exactly the RoleResource fields
  (id, name, guard_name — no timestamps): map the `Role` rows to `RoleView`.
- show: `{"success": true, "data": [{"id":..,"name":..,"guard_name":..,
  "assigned": true|false}], "message": "role permissions list retrieved
  successfully"}` — `compat.OK`. A missing role: `{"success": false,
  "message": ...}` with 404 — `compat.Error(404, msg, nil)` (the PHP
  sendError envelope; the exact ModelNotFoundException text is not asserted
  by the tests, any clear message is fine — record it).
- create: `{"success": true, "data": {"id":..,"name":..,"guard_name":..},
  "message": "role created successfully"}` — status **200**, never 201.
  PHP quirk: `RoleResource::__construct` never calls the parent constructor,
  so `sendResponseForResource` sees a null `$resource->resource`, never
  `wasRecentlyCreated`, and always answers 200; the PHPUnit test asserts
  200. The example package's 201 pattern does NOT apply here. Dispatch
  `PermissionRoleChanged{User: models.CurrentUser(r), Role: role}` after
  the create.
- Validation failures: 422 `{"message":..., "errors":{...}}` (the framework
  renders them; `web.Fail` on a failed `r.Validate`).

## Validation (the FormRequests)

- index (query parameters, not a body): `name` sometimes nullable string;
  `order_by` sometimes string in `name,id`; `order` sometimes string in
  `ASC,DESC`. Use `r.Query[T]()` with an input struct (the pattern in
  `api-go/auth/handlers_admin_tokens.go`, including its comment on the
  framework's lenient handling of optional fields); order parsing for the
  service via `compat.Order(r, []string{"name","id"}, ...)`.
- create (body): `name` required string.

## PHP to read (line counts verified with `wc -l`)

- `api/packages/permissions/src/routes.php` (12)
- `api/packages/permissions/src/Http/Controllers/PermissionsAdminApiController.php` (79) — index l.32-39, show l.41-49, create l.51-56
- `api/packages/permissions/src/Http/Requests/RoleListingRequest.php` (32)
- `api/packages/permissions/src/Http/Requests/RoleReadRequest.php` (28)
- `api/packages/permissions/src/Http/Requests/RoleCreateRequest.php` (30)
- `api/packages/permissions/src/Http/Resources/RoleResource.php` (24)
- `api/packages/permissions/src/Http/Resources/PermissionResource.php` (26)
- `api/packages/permissions/src/Http/Controllers/Contracts/PermissionsAdminApiContract.php` (298) — Swagger `@OA` annotations only; skim it for the operationIds (`admin.roles.get`, `admin.roles.by-name.get`, `roles.create`) and record them under "Not yet ported" (the port has no OpenAPI layer).

About 529 lines in total.

## Go files to create or change

- `api-go/permissions/admin_handlers.go` — the `Index`, `Show`, `Create`
  handlers and their input structs (named after the FormRequests:
  `RoleListing`, `RoleCreate`; `RoleRead` has no rules). The `RoleView` and
  `RolePermissionView` structs come from 101502.
- `api-go/permissions/admin_routes.go` — the routes function; extend
  `Package.Register` in `permissions.go` to register it.
- `api-go/permissions/admin_handlers_test.go` — the tests below.

## Tests

Feature tests over HTTP (the example §2.7/§2.8 pattern; copy the helpers
into the package's tests):

- An admin user holding `permission_role_list`/`read`/`create` (grant them
  directly with `permissions.GivePermission` — the house pattern; no seeder
  dependency) gets 200 on all three routes with the envelopes above;
  `data.name` of a created role is slugified.
- Guest (no token) → 401 on all three.
- A user without the permission → 403 on all three.
- Create without `name` → 422.
- Show of a missing role → 404 with the sendError envelope.
- The two-tenant isolation test for these endpoints: a role created on
  tenant a is invisible on tenant b (the list on b does not contain it; the
  show on b's host answers 404).

## Deviations to record (append to port/packages/permissions/deviations.md)

- The create endpoint answers 200, not 201, for a newly created role (the
  PHP RoleResource quirk above; the PHPUnit test asserts 200).
- The 404 message for a missing role is the Go error text, not Laravel's
  "No query results for model [...]" (the tests assert the status only).
- The Swagger operationIds are not ported (no OpenAPI layer yet).