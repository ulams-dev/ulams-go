needs: 101501
gate: port/gates/go.sh permissions
mode: yolo
commit: feat(permissions): port the PermissionsService and its events
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the `PermissionsService` of the `permissions` admin API — the queries
and writes behind the five `/api/admin/roles` routes — plus the two events
it dispatches and the six permission-name constants. No routes in this task;
the handlers come in 101503/101504.

## Tables (tenant database, guard "api")

`roles`, `permissions`, `role_has_permissions` (the models and migrations
already exist in `api-go/permissions/`). No JSON fields in this task; the
service answers view structs the handler tasks serialize.

## PHP to read (line counts verified with `wc -l`)

- `api/packages/permissions/src/Services/PermissionsService.php` (86)
- `api/packages/permissions/src/Services/Contracts/PermissionsServiceContract.php` (25)
- `api/packages/permissions/src/Dtos/RoleFilterCriteriaDto.php` (23)
- `api/packages/permissions/src/Enums/PermissionsPermissionsEnum.php` (15)
- `api/packages/permissions/src/Exceptions/AdminRoleException.php` (10)
- `api/packages/permissions/src/Events/Permission.php` (31)
- `api/packages/permissions/src/Events/PermissionRoleChanged.php` (7)
- `api/packages/permissions/src/Events/PermissionRoleRemoved.php` (7)

About 204 lines in total.

## Go files to create

- `api-go/permissions/admin_service.go` — the service functions, the six
  permission-name constants and the admin-role errors.
- `api-go/permissions/events.go` — the two event types.
- `api-go/permissions/admin_service_test.go` — direct service tests.

## Build

- Permission-name constants (the `PermissionsPermissionsEnum` port):
  `PermissionRoleManage` = "permission_role_manage",
  `PermissionRoleList` = "permission_role_list",
  `PermissionRoleRead` = "permission_role_read",
  `PermissionRoleCreate` = "permission_role_create",
  `PermissionRoleUpdate` = "permission_role_update",
  `PermissionRoleDelete` = "permission_role_delete". Guard: `permissions.Guard`
  ("api").
- Admin-role errors instead of `AdminRoleException`: sentinel errors
  `ErrAdminRoleDeleted` ("Admin role cannot be deleted") and
  `ErrAdminRoleUpdated` ("Admin role cannot be updated"). The handlers map
  them to 403 (delete) and 404 (update) — PHP's delete catches
  AdminRoleException first and answers 403, its update catches it as a
  generic Exception and answers 404.
- View structs (the `RoleResource`/`PermissionResource` JSON contract):
  `RoleView{ID int64 `json:"id"`; Name string `json:"name"`; GuardName
  string `json:"guard_name"`}` and `RolePermissionView{ID int64
  `json:"id"`; Name string `json:"name"`; GuardName string
  `json:"guard_name"`; Assigned bool `json:"assigned"`}`. The `Role` model
  carries created_at/updated_at json tags the resources hide, so handlers
  serialize the views, never the model.
- `ListRoles(ctx, nameFilter *string, orderBy, order string)
  (*pagination.Paginator[Role], error)` — the `listRoles` port: query roles;
  when nameFilter is non-nil apply a contains condition on `name`
  (`LIKE %value%`, the `LikeCriterion` semantics — app/core is not
  importable from app/permissions, so use the framework's like condition on
  the query builder; check the bundled docs for the exact helper); order by
  orderBy only when it is "name" or "id", direction order ("ASC"/"DESC",
  default asc — the handler validates and parses with `compat.Order`);
  paginate with the default page size (`compat.DefaultPerPage` = 15, the
  PHP `paginate()` default). The handler maps the items to `RoleView`.
- `RolePermissions(ctx, name) ([]RolePermissionView, error)` — the
  `rolePermissions` port: find the role by name + guard "api" and answer a
  `*db.NotFoundError` (404) when missing; collect the role's permission
  names through `role_has_permissions`; fetch every permission of guard
  "api"; map each to a `RolePermissionView` with `Assigned` true when the
  role holds it. The PHP sets a dynamic `assigned` attribute; the Go view
  field is the port. The unreachable second `return $permission;`
  (PermissionsService.php:45) is dead code — skip it.
- `CreateRole(ctx, name) (Role, bool, error)` — the `createRole` port:
  slugify with `str.Slug` (go.laravel.com/str — the `Str::slug`
  counterpart) and find-or-create on name + guard "api"
  (`model.FirstOrCreate`, the pattern in `api-go/core/seeders.go`); the bool
  reports whether the role was newly created (the PHP
  `wasRecentlyCreated` signal; note the create endpoint answers 200 either
  way — see 101503).
- `DeleteRole(ctx, name) (Role, error)` — the `deleteRole` port: name
  "admin" → `ErrAdminRoleDeleted`; find by name + guard, 404 when missing;
  copy the role's data before deleting (the PHP clones the role for the
  event); delete the role row — the `role_has_permissions` FK cascade
  removes the pivot rows (confirmed in 101501); return the copy.
- `UpdateRolePermissions(ctx, name, permissionNames []string)
  ([]RolePermissionView, error)` — the `updateRolePermissions` port: name
  "admin" → `ErrAdminRoleUpdated`; `CreateRole` first (find-or-create: a
  PATCH on a missing role CREATES the role — PHP quirk, reproduce it);
  resolve every requested name against the permissions of guard "api" and
  answer an error carrying the spatie message
  "There is no permission named `<name>` for guard `api`." when one does not
  exist (the handler answers 404 with it); sync: delete all
  `role_has_permissions` rows of the role, then insert one per resolved
  permission; return `RolePermissions(ctx, name)`.
- Events (`events.go`): `PermissionRoleChanged{User *models.User; Role
  Role}` and `PermissionRoleRemoved{User *models.User; Role Role}`. The PHP
  base event stores the user and the role (a dynamic property) with
  `getUser()`/`getRole()` getters; the Go structs carry the same two fields.
  The handlers (101503/101504) dispatch them with
  `event.Dispatch(r, ...)` and `models.CurrentUser(r)` — PHP dispatches
  create in the controller and update/delete in the service; centralising
  the dispatch in the handlers is behaviour-identical (record it).

## Tests

`admin_service_test.go` — direct service tests over a provisioned tenant
(the example §2.7 helpers: copy `setupTenant`/`createUser`/`issueToken`-style
helpers into the package's tests, `tests.New(t)` +
`tenancytest.TwoTenants`):

- ListRoles: the name filter matches contains ("tut" finds "tutor");
  ordering by name and id, ASC/DESC; pagination meta.
- RolePermissions: assigned true for a granted permission, false otherwise;
  a missing role answers a not-found error.
- CreateRole: "lkdfsj lfds lkjfsd lkjsl87923 dfs" slugifies to
  "lkdfsj-lfds-lkjfsd-lkjsl87923-dfs"; calling it twice returns the same
  role, the second call reports not-newly-created.
- DeleteRole: "admin" answers ErrAdminRoleDeleted; a missing role answers
  not-found; deleting removes the role and its role_has_permissions rows.
- UpdateRolePermissions: "admin" answers ErrAdminRoleUpdated; an unknown
  permission name answers the spatie error message; syncing replaces the
  role's permission list; a missing role is created first (the role exists
  after the failed sync).

## Deviations to record (append to port/packages/permissions/deviations.md)

- `AdminRoleException` → Go sentinel errors; the status mapping (403 delete,
  404 update) matches PHP.
- The events are dispatched from the handlers instead of the controller
  (create) and the service (update/delete); same events, same payloads,
  same timing within the request.
- `OrderDto`/`CriteriaDto`/`LikeCriterion` (app/core) are not used: app/
  permissions cannot import app/core (cycle); the service takes the parsed
  filter and order and applies them with query builders and `app/compat`.
- The dead second `return $permission;` is skipped.