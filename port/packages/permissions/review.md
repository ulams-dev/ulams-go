# Review: api-go/permissions (task 101599)

Compared `api-go/permissions/` against `port/packages/permissions/inventory.md`
route by route, model by model and test by test, and against the PHP
reference (`api/packages/permissions/`). Verification ran the package build,
vet and full test suite: `go build ./...`, `go vet ./permissions/` and
`go test -count=1 ./permissions/...` — all pass (`ok app/permissions
132.207s`). The package is registered in `bootstrap/app.go`
(`Packages: [... permissions.New() ...]`).

## Route-by-route comparison

The PHP routes (`src/routes.php:7-11`, group prefix `api/admin/roles`,
middleware `auth:api`) against `api-go/permissions/admin_routes.go`. The Go
API group carries the `/api` prefix, so the Go paths register as
`/admin/roles[...]` under it.

| PHP route | Permission (FormRequest authorize) | Go route | Go middleware | Verdict |
|-----------|-----------------------------------|----------|---------------|---------|
| GET /api/admin/roles | `permission_role_list` (RoleListingRequest:16) | GET /api/admin/roles → Index | passport.Auth + Require(PermissionRoleList) | match |
| GET /api/admin/roles/{name} | `permission_role_read` (RoleReadRequest:16) | GET /api/admin/roles/{name} → Show | passport.Auth + Require(PermissionRoleRead) | match |
| POST /api/admin/roles | `permission_role_create` (RoleCreateRequest:16) | POST /api/admin/roles → Create | passport.Auth + Require(PermissionRoleCreate) | match |
| DELETE /api/admin/roles/{name} | `permission_role_delete` (RoleDeleteRequest:16) | DELETE /api/admin/roles/{name} → Delete | passport.Auth + Require(PermissionRoleDelete) | match |
| PATCH /api/admin/roles/{name} | `permission_role_update` (RoleUpdateRequest:16) | PATCH /api/admin/roles/{name} → Update | passport.Auth + Require(PermissionRoleUpdate) | match |

`passport.Auth` is the Go counterpart of `auth:api` (Passport bearer tokens);
`permissions.Require` answers the denied check with the 403
`{"error": "This action is unauthorized."}` the PHP Gate denial renders. The
PHP routes carry no route names; neither do the Go routes. The member
parameter is `{name}` on both sides, read with `r.PathValue("name")`.

## JSON envelopes and field names

Checked against `PermissionsAdminApiController` and the two resources
(`RoleResource`: id, name, guard_name; `PermissionResource`: id, name,
guard_name, assigned):

- Index: `compat.Paginated` over `RoleView{id,name,guard_name}` —
  `{success, data:[{id,name,guard_name}], meta, message:"roles list retrieved
  successfully"}`. Match. The model's `created_at`/`updated_at` json tags are
  hidden behind the view struct (deviations §3).
- Show: `compat.OK` over `[]RolePermissionView{id,name,guard_name,assigned}` —
  message "role permissions list retrieved successfully". Match.
- Create: `compat.OK` over `RoleView` — message "role created successfully",
  status 200, never 201 (the RoleResource quirk: the resource never calls the
  parent constructor, so `sendResponseForResource` always answers 200; the
  PHPUnit test asserts 200). Match (deviations §6).
- Update: `compat.OK` over the permission views — message "role permissions
  list updated successfully". Match.
- Delete: `compat.OK(true, ...)` — `{success, data:true, message:"role
  deleted successfully"}`, the PHP `sendResponse($deleted)` shape. Match.

## Error behaviour

Checked against the controller's catch blocks and `UlamsBaseController`:

- Delete of "admin" → 403 "Admin role cannot be deleted"
  (`ErrAdminRoleDeleted`, caught first in the PHP delete). Match; asserted by
  `TestDeleteOfTheAdminRoleAnswers403`.
- Update of "admin" → 404 "Admin role cannot be updated"
  (`ErrAdminRoleUpdated`; the PHP update catches it as a generic Exception, so
  sendError's default 404, not 403). Match; asserted by
  `TestUpdateOfTheAdminRoleAnswers404`.
- Unknown permission on update → 404 with the spatie message "There is no
  permission named `permission_out` for guard `api`."
  (`PermissionDoesNotExistError`). Match; asserted by
  `TestUpdateWithAnUnknownPermissionAnswers404`.
- Missing role on show/delete → 404 sendError envelope (`compat.Error`).
  Match; asserted by `TestShowOfAMissingRoleAnswersTheSendError404` and the
  second half of `TestAdminCanDeleteRole`. The exact 404 message text is the
  Go error text (deviations §6); the PHP tests assert the status only.
- Missing role on update → the find-or-create quirk: the role is created, the
  sync then fails on the unknown permissions, the answer is 404 and the role
  stays created. Match; asserted by
  `TestUpdateOfAMissingRoleCreatesItAndAnswers404`.
- Validation → 422 (create without name; the index query parameters
  order_by/order are checked against the FormRequest's `in:` rules with the
  Laravel messages before the query is read). Match; asserted by
  `TestRoleCreateValidatesItsInput`.
- Guest → 401 on all five routes. Match; asserted by
  `TestRolesGuestsAreUnauthorized`.
- Missing permission → 403 on all five routes. Match; asserted by
  `TestRolesUsersWithoutThePermissionGet403`.

## Model-by-model comparison

The package defines one model, `UserAdmin` (an empty subclass of the auth
User); the domain data lives in the spatie models. The Go side
(`api-go/permissions/models.go`, `migrations/migrations.go`):

- `Role` (roles: id, name, guard_name, timestamps) — match.
- `Permission` (permissions: id, name, guard_name, timestamps) — match.
- `ModelHasRole` (model_has_roles: role_id FK cascade, model_type, model_id,
  composite pk) — match.
- `ModelHasPermission` (model_has_permissions: permission_id FK cascade,
  model_type, model_id, composite pk) — match.
- `RoleHasPermission` (role_has_permissions: permission_id + role_id, both FK
  cascade, composite pk) — match. The cascade on role_id is what lets
  `DeleteRole` rely on the database to remove the pivot rows where PHP's
  `$role->delete()` does.
- The morph key column: the PHP migration reads
  `config('permission.column_names')['model_morph_key']`; `api/config/permission.php`
  is not published, so the spatie default applies. Verified against the
  locked spatie/laravel-permission 6.25.0 config
  (config/permission.php on the 6.25.0 tag): the default is `'model_id'`.
  The Go migration and models hardcode `model_id`, the column a PHP-migrated
  database carries (deviations, "Verification: column-level parity").
- `UserAdmin` → `models.User` used directly; the Go user model already
  carries the roles relation (deviations §2).
- The pivot models map their first composite-key column onto the framework's
  required ID field (`db:"role_id"` / `db:"permission_id"`); deletes and
  updates go through query-builder conditions, never the key alone.

## Seeder comparison

`PermissionTableSeeder` against `permissions.SeedPermissionTable`
(`seeders.go`, registered as `permissions:permission-table`):

- Creates the admin role and the six `permission_role_*` permissions on the
  guard "api" with find-or-create, then grants all six to the admin role —
  match.
- Idempotent: every write is a find-or-create — match; asserted by
  `TestSeedPermissionTableIsIdempotent`.
- The six names are declared with `permissions.Define` in `Package.Register`,
  so `permissions:sync` inserts them into the tenant databases (deviations
  §8).
- The spatie cache forget is skipped (deviations §8): the Go port has no
  spatie cache to clear.

## Events comparison

`PermissionRoleChanged` / `PermissionRoleRemoved` (`events.go`) carry the
same two fields as the PHP base event's `getUser()`/`getRole()`. Dispatched
with `event.Dispatch` at the same points within the request: create
(controller), update (handler, after the sync) and delete (handler, after the
delete, only on success — the PHP `RolesDeleteTest` asserts the event is NOT
dispatched for a missing role). No listeners are registered, matching PHP.
Both events are classified in-process per LARAVEL-GO-NOTES §7 (deviations
§5/§7/§9): with no listener the dispatch is pure fan-out.

## Test-by-test comparison

The 20 PHPUnit test methods against the Go tests in
`admin_handlers_test.go` (all pass):

| PHP test | Go test | Verdict |
|----------|---------|---------|
| RolesCreateTest::testAdminCanCreateRole | TestAdminCanListReadAndCreateRoles (create: 200, slugified name, event with user+role) | ported |
| RolesCreateTest::testTutorCantCreateRole | TestRolesUsersWithoutThePermissionGet403 (create) | ported |
| RolesCreateTest::testAdminCannotCreateRoleWithoutName | TestRoleCreateValidatesItsInput | ported |
| RolesCreateTest::testGuestCannotCreateRole | TestRolesGuestsAreUnauthorized | ported |
| RolesReadTest::testAdminCanReadExistingByName | TestAdminCanListReadAndCreateRoles (show: all guard permissions, assigned flags) | ported |
| RolesReadTest::testGuestCannotReadRole | TestRolesGuestsAreUnauthorized | ported |
| RolesReadTest::testAdminMissingRole | TestShowOfAMissingRoleAnswersTheSendError404 | ported |
| RolesListTest::testAdminCanList | TestAdminCanListReadAndCreateRoles (list: envelope, created role present) | ported |
| RolesListTest::testFilterAndSortList | TestRoleListFiltersAndSorts (name filter + four order assertions) | ported |
| RolesListTest::testGuestCannotListRole | TestRolesGuestsAreUnauthorized | ported |
| RolesUpdateTest::testAdminCanUpdateExistingByName | TestAdminCanUpdateRolePermissions (200, assigned flags, event, database state) | ported |
| RolesUpdateTest::testAdminCannotUpdateMissingRole | TestUpdateWithAnUnknownPermissionAnswers404 | ported |
| RolesUpdateTest::testAdminThrowUpdateRole | TestUpdateOfTheAdminRoleAnswers404 | ported |
| RolesUpdateTest::testGuestCannotUpdateRole | TestRolesGuestsAreUnauthorized | ported |
| RolesUpdateTest::testAdminMissingRole | TestUpdateOfAMissingRoleCreatesItAndAnswers404 | ported |
| RolesDeleteTest::testAdminCanDeleteExistingRole | TestAdminCanDeleteRole (200, data:true, role gone, event) | ported |
| RolesDeleteTest::testAdminCanNotDeleteRole | TestAdminCanDeleteRole (404 + event not dispatched) | ported |
| RolesDeleteTest::testAdminCannotDeleteMissingRole | TestAdminCanDeleteRole (same case, merged — deviations §11) | ported |
| RolesDeleteTest::testAdminCannotDeleteAdminRole | TestDeleteOfTheAdminRoleAnswers403 | ported |
| RolesDeleteTest::testGuestCannotDeleteExistingRole | TestRolesGuestsAreUnauthorized | ported |

Two-tenant isolation: `TestRolesAreInvisibleAcrossTenants` covers index,
show and create (a role created on tenant a is absent from tenant b's list
and answers 404 on b's host); `TestRoleDeleteAndUpdateAreScopedToTenants`
covers update and delete (a role deleted on a still exists on b; a role
synced on a keeps its old list on b). All five endpoints are covered.

Service-level tests (`admin_service_test.go`) additionally prove the filter,
order, pagination, slugification, the admin guards, the cascade and the
sync transaction, and carry their own tenant-isolation test
(`TestAdminServiceIsolatesTenants`).

## What is missing

Nothing. Every route, envelope, error behaviour, the seeder, the events and
all 20 PHPUnit test methods are ported; `deviations.md` exists and records
every deliberate difference the task names: the spatie replacement (§1), the
UserAdmin → models.User parity (§2), the create-200 quirk (§6), the events
in-process classification (§5/§7/§9), the policy decision (§9: registered but
never enforced in PHP, not ported), the translations decision (§9: the
namespace is loaded but never read, not ported) and the Swagger
operationIds under "Not yet ported" (§7, all five for a future OpenAPI task).

## What I fixed

Nothing. The review found no gap between the Go package and the inventory;
the only verification work was re-confirming the `model_id` morph key column
against the locked spatie/laravel-permission 6.25.0 config (the deviations
file's claim, which holds) and running the package build, vet and tests.

## Follow-up tasks

None. No gap is large enough to need a `10159N` follow-up task file.

REVIEW-COMPLETE