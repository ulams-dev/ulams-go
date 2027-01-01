# Deviations: api-go/permissions

The permissions admin API's data layer is already ported: the shared
`app/permissions` package is the Go port of spatie/laravel-permission and
already carries the five tables, their migrations and their models. Task
101501 verified the data layer against the PHP reference and records the
decisions below. Later tasks append to this file.

## Verification: column-level parity (task 101501)

`api/packages/core/database/migrations/2020_12_08_055436_create_permission_tables.php`
was compared column by column against `api-go/permissions/migrations/migrations.go`
and `api-go/permissions/models.go`. No mismatch; nothing was renamed.

- `permissions` and `roles`: `id` bigIncrements (Go `table.ID()`, a bigint
  primary key), `name` string, `guard_name` string, timestamps — both sides.
- `model_has_permissions` and `model_has_roles`: `permission_id`/`role_id`
  unsigned bigint with a cascading foreign key, `model_type` string, the morph
  key column unsigned bigint, an index on (morph key, `model_type`), and the
  composite primary key (permission_id/role_id, morph key, `model_type`) —
  both sides.
- The PHP migration reads the morph key column name from
  `config('permission.column_names')['model_morph_key']`;
  `api/config/permission.php` is not published, so the spatie default applies,
  and the locked spatie/laravel-permission 6.25.0 default is `model_id`. The
  Go migration and models hardcode `model_id`, the column a PHP-migrated
  database actually carries.
- `role_has_permissions`: `permission_id` and `role_id` unsigned bigint, both
  foreign keys cascade on delete, composite primary key (permission_id,
  role_id) — both sides. The cascade on `role_id` is present
  (`table.Foreign("role_id").References("roles").CascadeOnDelete()`), so the
  Go `DeleteRole` service (task 101502) relies on the database to remove the
  pivot rows exactly where PHP's `$role->delete()` does.
- The models map every column the admin API touches: roles and permissions
  (`id`, `name`, `guard_name`, `created_at`, `updated_at`), the pivots
  (`role_id`, `permission_id`, `model_id`, `model_type`). The pivot models map
  their first composite-key column onto the framework's required `ID` field
  (`db:"role_id"` / `db:"permission_id"`); deletes and updates go through
  query-builder conditions, never through the key alone.
- The Go migrations name the pivot indexes and composite primary keys
  automatically instead of the PHP names
  (`model_has_permissions_model_id_model_type_index`,
  `model_has_permissions_permission_model_type_primary`, …). Index and
  constraint names carry no behaviour, and every migration guards on the
  table's absence, so a PHP-migrated database keeps its PHP names untouched.

## 1. The spatie library is replaced by a first-class package

- **PHP** — spatie/laravel-permission v6 provides the Role/Permission models,
  `findOrCreate`, `syncPermissions`, `givePermissionTo` and the permission
  gate.
- **Go** — the first-class `app/permissions` package (already ported)
  replaces the library; no third-party Go library is needed and
  `port/DEPENDENCIES.md` gains no entry.
- **Why** — the skill's rule: the library's logic is replaced by
  first-class models/queries.

## 2. UserAdmin has no Go counterpart

- **PHP** — `UserAdmin` (`api/packages/permissions/src/Models/UserAdmin.php`)
  is an empty subclass of the auth `User`.
- **Go** — `models.User` is used directly; no subclass.
- **Why** — the Go user model already carries the roles relation
  (`models.User.Roles`, morph_to_many over `model_has_roles`).

## 3. The resources hide the timestamp columns

- **PHP** — `RoleResource` answers id, name, guard_name;
  `PermissionResource` answers id, name, guard_name and an `assigned` boolean
  (a dynamic attribute set by `PermissionsService::rolePermissions`, not a
  column).
- **Go** — the handler tasks 101503/101504 produce these fields with response
  view structs. The `Role` and `Permission` models' json tags also carry
  `created_at`/`updated_at`, which the PHP resources hide: the handler tasks
  must not serialize the models directly.
- **Why** — keeps the JSON contract identical to PHP.

## 4. Str::slug maps to the framework's str.Slug

- **PHP** — `PermissionsService::createRole` slugifies the role name with
  `Str::slug` (illuminate/support).
- **Go** — `str.Slug` from `go.laravel.com/str`, part of the framework module
  `go.laravel.com` that api-go already depends on; no new dependency entry in
  `port/DEPENDENCIES.md`.
- **Why** — the framework already ships the helper; identity, core and auth
  already import it.

## Note for later tasks: the import graph

`app/permissions` imports `app/models` (it already does) and may import
`app/compat`, `app/tenancy`, `app/passport`, `app/contracts`, the framework
and the standard library. It must NOT import `app/core`: core imports
`app/permissions` (its seeder), so a permissions → core import would cycle.
The admin service (task 101502) therefore reads the `name`, `order_by` and
`order` query parameters directly and uses `app/compat` helpers
(`compat.Order`, `compat.Paginated`) plus plain query builders instead of
core's `OrderDto`, `CriteriaDto` and `LikeCriterion`. No `contracts`
interface is needed by this package: it calls no other ported package.

## 5. The admin service (task 101502)

- **`AdminRoleException` → Go sentinel errors.** PHP's
  `Ulams\Permissions\Exceptions\AdminRoleException` becomes the sentinels
  `permissions.ErrAdminRoleDeleted` ("Admin role cannot be deleted") and
  `permissions.ErrAdminRoleUpdated` ("Admin role cannot be updated"). The
  handler tasks map them onto the statuses the PHP controller answers: 403
  for the delete (its `catch (AdminRoleException)` first) and 404 for the
  update (its generic `catch (Exception)` answers sendError's default 404).
- **The events are dispatched from the handlers, not the service.** PHP
  dispatches `PermissionRoleChanged` in the create controller and in the
  update service, and `PermissionRoleRemoved` in the delete service. The Go
  service functions (`CreateRole`, `UpdateRolePermissions`, `DeleteRole`)
  return the data and the handler tasks (101503/101504) dispatch both events
  with `event.Dispatch` and `models.CurrentUser`. Same events, same payloads
  (`PermissionRoleChanged{User, Role}` / `PermissionRoleRemoved{User, Role}`,
  the Go counterparts of the PHP base event's user and role properties), same
  timing within the request.
- **The events are in-process.** No listener subscribes to either event
  anywhere in the PHP application, so the dispatches are fast notifications
  whose loss on a crash costs nothing: `laravel.Listen` kind, no queue.
- **core's `OrderDto`, `CriteriaDto` and `LikeCriterion` are not used.**
  `app/permissions` cannot import `app/core` (cycle: core imports
  app/permissions). The service takes the parsed filter (`nameFilter *string`)
  and the parsed order (`orderBy`, `order` — the handler validates and parses
  them with `compat.Order`) and applies them with the framework's query
  builder: `WhereLike("name", "%"+value+"%", false)` for the contains filter
  (the `LikeCriterion` semantics, case-insensitive like core's port) and
  `OrderBy`/`OrderByDesc` for the order, applied only for the "name" and "id"
  columns the PHP `RoleListingRequest` allows.
- **The dead second `return $permission;` is skipped.**
  `PermissionsService::rolePermissions` carries an unreachable
  `return $permission;` after the mapped return
  (api/packages/permissions/src/Services/PermissionsService.php:45); the Go
  port has the single return.
- **The unknown-permission error is a typed error.** Spatie's
  `PermissionDoesNotExist` ("There is no permission named `<name>` for guard
  `<guard>`.") becomes `permissions.PermissionDoesNotExistError`, which
  carries the message and `StatusCode() 404`, the status the PHP controller's
  generic catch answers (sendError's default). The handler tasks answer the
  sendError envelope with the same message and 404.
- **`ListRoles` answers page 1.** PHP's `paginate()` reads the page number
  from the request's `page` parameter; the task's service signature
  (`ListRoles(ctx, nameFilter, orderBy, order)`) carries no page parameter,
  so the service paginates with `pagination.Page{Number: 1, Size:
  compat.DefaultPerPage}` — the default page size 15 the PHP `paginate()`
  uses. The PHP feature tests never request a page beyond the first.
- **The sync runs in one transaction.** `UpdateRolePermissions` deletes the
  role's `role_has_permissions` rows and inserts one per resolved permission
  inside `db.Transaction`, so a failed insert cannot leave the role without
  its permissions. PHP's `syncPermissions` gives and revokes without an
  explicit transaction around the pair; the outcome the API answers is the
  same.
- **The six permission-name constants** (`PermissionRoleManage`,
  `PermissionRoleList`, `PermissionRoleRead`, `PermissionRoleCreate`,
  `PermissionRoleUpdate`, `PermissionRoleDelete`, the port of
  `PermissionsPermissionsEnum`) are declared in `admin_service.go`; the
  handler tasks pass them to `permissions.Require` and the package declares
  them with `Define` when its routes land.

## 6. The admin API handlers (task 101503)

Task 101503 ports three of the five `/api/admin/roles` routes — index, show
and create — with their FormRequest validation, permission checks, response
envelopes and the `PermissionRoleChanged` event. The decisions below are
deliberate differences from the PHP application.

- **The create endpoint answers 200, not 201, for a newly created role.**
  - **PHP** — `RoleResource::__construct`
    (api/packages/permissions/src/Http/Resources/RoleResource.php) never
    calls the parent constructor, so `sendResponseForResource` sees a null
    `$resource->resource`, never `wasRecentlyCreated`, and always answers
    200. The PHPUnit test (`RolesCreateTest::testAdminCanCreateRole`)
    asserts 200.
  - **Go** — `Create` answers `compat.OK(view, "role created successfully")`
    with the default 200 status; the example package's 201 pattern does not
    apply here.
  - **Why** — parity with the PHP quirk.

- **The 404 message for a missing role is the Go error text.**
  - **PHP** — `PermissionsAdminApiController@show` catches the exception the
    role lookup raises and answers `sendError($e->getMessage())`: Laravel's
    "No query results for model [Spatie\Permission\Models\Role] …".
  - **Go** — `Show` answers `compat.Error(404, err.Error(), nil)` with the
    framework's `*db.NotFoundError` text.
  - **Why** — the PHPUnit test (`RolesReadTest::testAdminMissingRole`)
    asserts the status only; the sendError envelope shape
    (`{"success": false, "message": ...}`) is kept.

- **The six permission names are declared with `Define`, not a seeder.**
  - **PHP** — `PermissionTableSeeder`
    (api/packages/permissions/database/seeders/PermissionTableSeeder.php)
    seeds the six `permission_role_*` names with `Permission::findOrCreate`
    and grants them all to the admin role.
  - **Go** — `Package.Register` declares the six constants of
    `admin_service.go` with `Define`, so `permissions:sync` inserts the
    missing ones into the tenant databases. The seeder's admin-role grant
    has no Go seeder yet; the task's tests grant the permissions directly
    with `GivePermission`, the house pattern.
  - **Why** — the task decision: no seeder dependency; the section 5 note
    anticipated the declaration when the routes land.

## 7. The delete and update handlers (task 101504)

Task 101504 ports the last two `/api/admin/roles` routes — delete and
update — with their FormRequest validation, permission checks, error mapping
and events. The decisions below are deliberate differences from the PHP
application, or parity worth flagging.

- **The update of the "admin" role answers 404, not 403.**
  - **PHP** — `PermissionsAdminApiController@delete` catches
    `AdminRoleException` first and answers `sendError($e->getMessage(), 403)`,
    but `@update` catches it as a generic `Exception` and answers
    `sendError($e->getMessage())` — sendError's default status 404. The
    PHPUnit test (`RolesUpdateTest::testAdminThrowUpdateRole`) asserts the
    fragment `{"success": false, "message": "Admin role cannot be updated"}`
    with a 404.
  - **Go** — `Update` answers `compat.Error(404, err.Error(), nil)` for every
    service error, `ErrAdminRoleUpdated` included; `Delete` answers 403 for
    `ErrAdminRoleDeleted` and 404 for everything else, the PHP catch order.
  - **Why** — parity with the PHP catch order; noted because the asymmetry
    (403 on delete, 404 on update of the same "admin" role) surprises.

- **The PATCH-creates-the-role quirk is reproduced.**
  - **PHP** — `PermissionsService::updateRolePermissions` runs
    `Role::findOrCreate` before `syncPermissions`, so a PATCH on a missing
    role creates the role and the sync then fails on the unknown permissions
    (404) — the role stays created. `RolesUpdateTest::testAdminMissingRole`
    relies on this flow.
  - **Go** — `UpdateRolePermissions` (task 101502) runs `CreateRole` first
    the same way; the handler test asserts the role row survives the 404.
  - **Why** — parity; the quirk is observable through the API.

- **The update handler reads the role back for the event.** PHP dispatches
  `PermissionRoleChanged` inside the service, which holds the `$role` model;
  the Go service (`UpdateRolePermissions`) returns the permission views
  only, so the handler re-reads the role by name and guard after a successful
  sync and dispatches the event with it. The role exists at that point — the
  find-or-create created it — and the re-read carries the same data the PHP
  event would.

- **The events are dispatched in-process from the handlers.** No PHP job,
  queued listener or `afterResponse` dispatch is involved in these routes:
  PHP's `event()` helper runs the (empty) listeners synchronously within the
  request, and the Go handlers dispatch with `event.Dispatch` at the same
  point — after the write, before the response. Both events are in-process
  (section 5); a dispatch a crash loses costs nothing.

- **The delete answer carries the boolean `true` under data.** The PHP
  `sendResponse($deleted)` puts the boolean `true` under data; the Go
  handler answers `compat.OK(true, "role deleted successfully")`, the same
  shape.

### Not yet ported

- **The Swagger operationIds.** The port has no OpenAPI layer yet. The
  `@OA` annotations of `PermissionsAdminApiContract`
  (api/packages/permissions/src/Http/Controllers/Contracts/PermissionsAdminApiContract.php)
  carry the operationIds `admin.roles.get` (GET /api/admin/roles),
  `admin.roles.by-name.get` (GET /api/admin/roles/{name}) and `roles.create`
  (POST /api/admin/roles) for the routes task 101503 ports, and
  `roles.update` (PATCH) and `roles.delete` (DELETE) for the routes task
  101504 ports. A future OpenAPI task must carry all five.

## 8. The PermissionTableSeeder (task 101505)

Task 101505 ports `PermissionTableSeeder`
(api/packages/permissions/database/seeders/PermissionTableSeeder.php) as
`permissions.SeedPermissionTable` (api-go/permissions/seeders.go), registered
as the seeder `permissions:permission-table`. It find-or-creates the admin
role and the six `permission_role_*` permissions on the api guard and grants
all six to the admin role; every write is a find-or-create, so running it
twice changes nothing. This supersedes the section 6 note "the seeder's
admin-role grant has no Go seeder yet". The seeder carries no job, queued
listener or `afterResponse` dispatch: it runs synchronously, like its PHP
counterpart.

- **The spatie permission cache forget is skipped.**
  - **PHP** — the seeder calls
    `app()[PermissionRegistrar::class]->forgetCachedPermissions()` before
    seeding.
  - **Go** — the port skips it: the permissions package invalidates its
    per-user cache on assignment, and the seeder runs against an empty
    cache. The same note `api-go/core/seeders.go` carries for the core
    seeder.
  - **Why** — the cache the PHP call clears does not exist in the Go port.

- **The `@todo remove neccesity of using 'web' guard` comment is resolved.**
  The PHP seeder carries the comment above the class; the Go port has a
  single guard constant (`permissions.Guard`, "api") and every row the
  seeder writes carries it, so the comment's intent is fulfilled and the
  port records no todo.

- **The six names are declared with `Define`, and the grant stays in the
  seeder.**
  - **PHP** — the global seed
    (api/database/seeds/PermissionsSeeder.php l.43) runs the seeder as part
    of the application seed; its `Permission::findOrCreate` loop inserts
    the six names into the application database.
  - **Go** — `Package.Register` declares the six constants with
    `Define` (already the case since task 101503), so the
    `permissions:sync` command — the Go counterpart of the global seed's
    find-or-create loop — inserts them into every tenant database. The
    grant to the admin role stays in `SeedPermissionTable`, the way the
    PHP seeder's `$apiAdmin->givePermissionTo($permissions)` stays in the
    seeder.
  - **Why** — the tenant-per-database layout splits the PHP global seed in
    two: the name declarations sync to every tenant, the admin-role grant
    seeds each tenant database.

- **The grant helpers are local, not core's.** `app/permissions` cannot
  import `app/core` (core imports permissions — cycle), so
  `SeedPermissionTable` implements the find-or-create and the
  `role_has_permissions` attach locally with `model.FirstOrCreate`, copying
  the shape of `api-go/core/seeders.go` without importing it.

## 9. The remaining package pieces (task 101506)

The last pieces of the package — the two events, the policy, the service
providers and the translation files. The package has no jobs, no queued
listeners, no artisan commands and no scheduled tasks (the inventory
confirms); this task writes no Go code.

- **The two events are in-process; the structs are ported, no listeners.**
  - **PHP** — `PermissionRoleChanged` and `PermissionRoleRemoved` extend the
    abstract base event `Ulams\Permissions\Events\Permission`
    (api/packages/permissions/src/Events/Permission.php), which carries the
    authenticated user and the role behind `getUser()`/`getRole()`. All three
    dispatches are synchronous `event()` calls: the create controller
    (PermissionsAdminApiController.php:54), the update service
    (PermissionsService.php:72) and the delete service
    (PermissionsService.php:60). No listener for either event exists anywhere
    in `api/`.
  - **Go** — the two event structs live in `api-go/permissions/events.go`
    (task 101502) with the same two fields, and the handler tasks
    (101503/101504) dispatch them with `event.Dispatch` at the same points
    within the request (sections 5 and 7). No listeners are registered.
  - **Why** — classification per `port/LARAVEL-GO-NOTES.md` §7 "Durable or
    in-process": with no listener, the dispatch is pure fan-out and nothing
    is lost on a crash, so the events are in-process, not queued. The
    structs stay ported so the ported PHPUnit event assertions remain
    portable.
  - **Note on the PHP base event's dynamic property.** The base event
    declares `private Authenticatable $user` but assigns `$this->role`
    without declaring it — a dynamic property (deprecated as of PHP 8.2),
    which `getRole()` reads back. The Go structs declare both fields
    explicitly; the dynamic-property quirk carries no behaviour.

- **The PermissionsPolicy is never enforced; it is not ported.**
  - **PHP** — `PermissionsPolicy`
    (api/packages/permissions/src/Policies/PermissionsPolicy.php) maps the
    six `UserAdmin` methods (administrate, list, read, create, update,
    delete) to the six `permission_role_*` permissions via
    `$user->can(...)`, and `AuthServiceProvider.php:12-14` registers it for
    `UserAdmin`. It is never invoked in the request flow: the routes carry no
    policy middleware and the authorization happens in the FormRequests'
    `Gate::check()` calls.
  - **Go** — the routes use `permissions.Require` route middleware
    (tasks 101503/101504), which checks the same six permission names. The
    policy has no Go counterpart.
  - **Why** — porting a policy nothing calls would add code with no
    observable behaviour; the `Gate::check()` semantics are kept by the
    middleware.

- **The service providers have no Go counterpart.**
  - **PHP** — `UlamsPermissionsServiceProvider` binds
    `PermissionsServiceContract` to `PermissionsService` as a singleton,
    registers `AuthServiceProvider` (the policy), loads `routes.php` and
    loads the translations under the namespace `permission`.
    `AuthServiceProvider` registers the policy only.
  - **Go** — the Go app has no container bindings: the service functions
    live in the package (task 101502), the routes register in
    `Package.Register` (tasks 101503/101504) and the seeder registers in
    `Package.Register` (task 101505). The policy registration is moot (the
    policy is not ported).
  - **Why** — Laravel Go resolves services by construction, not by container
    binding; each provider's work already landed with its task.

- **The translation files are not ported.**
  - **PHP** — `resources/lang/en/permissions.php` and
    `resources/lang/pl/permissions.php` map the six `permission_role_*`
    names to human-readable labels ("Manage role" / "Zarządzaj rolami",
    "Role list" / "Lista ról", …) and are loaded under the namespace
    `permission` by `UlamsPermissionsServiceProvider::boot`. Nothing reads
    them at runtime: the only user-facing string,
    `PermissionsService.php:67`, uses `__("Admin role cannot be updated")`
    without the namespace, and the error strings are hardcoded in the Go
    port (`ErrAdminRoleUpdated`, section 5).
  - **Go** — no translation files; the labels the namespace would serve are
    not part of any API answer.
  - **Why** — dead weight: the namespace is loaded but never read, and the
    hardcoded strings the Go port carries are the ones the API actually
    answers.

- **Jobs, queued listeners, commands and the schedule: none.** The package
  contains no job, no queued listener, no artisan command and no scheduled
  task; there is nothing to classify and nothing to port.

## 10. The roles feature tests (task 101507)

Task 101507 ports the PHPUnit feature tests for the roles create, read and
list endpoints — the ten test methods of `RolesCreateTest` (4),
`RolesReadTest` (3) and `RolesListTest` (3)
(api/packages/permissions/tests/Api/) — as Go feature tests. Nine of the
ten methods landed with task 101503 in `admin_handlers_test.go`
(`TestAdminCanListReadAndCreateRoles` ports testAdminCanCreateRole,
testAdminCanReadExistingByName and testAdminCanList;
`TestRolesGuestsAreUnauthorized` ports the three guest cases;
`TestRolesUsersWithoutThePermissionGet403` ports testTutorCantCreateRole;
`TestRoleCreateValidatesItsInput` ports testAdminCannotCreateRoleWithoutName;
`TestShowOfAMissingRoleAnswersTheSendError404` ports testAdminMissingRole).
This task adds the missing HTTP-level port of
`RolesListTest::testFilterAndSortList` as `TestRoleListFiltersAndSorts`. The
two-tenant isolation tests already exist (task 101503,
`TestRolesAreInvisibleAcrossTenants`) and stay as they are; the inventory
count of 10 test methods is verified against the three PHP files.

- **The PHP test's role-deletion step has no counterpart.**
  - **PHP** — `RolesListTest::testFilterAndSortList` deletes every role
    except tutor, student and admin first
    (`Role::query()->whereNotIn('name', [...])->delete()`), because the
    shared PHP test database carries roles other tests and seeders leave
    behind.
  - **Go** — the tenant database starts empty per test (RefreshDatabase,
    one transaction per test), so the test seeds the three roles with
    `core.SeedRoles` and the end state matches the PHP delete's result;
    there is nothing to delete.
  - **Why** — the per-tenant database layout removes the shared-database
    pollution the PHP delete exists for. The assertion set is identical:
    the `name=tut` filter answers exactly one result ("tutor") and the four
    order assertions hold.

- **The id order comes from the core seeder's creation order.**
  - **PHP** — the test database's student, tutor and admin roles carry the
    ids the core `RoleTableSeeder` created them with (student lowest, admin
    highest); the test asserts the id ASC/DESC orders against that.
  - **Go** — `core.SeedRoles` (api-go/core/seeders.go) find-or-creates the
    three roles in the order student, tutor and admin, the same order, so
    the id ASC/DESC assertions hold against the same names. The permissions
    test package imports `app/core` the way the identity, auth, tags and
    bookmarks_notes test packages do; core imports permissions, not the
    test package, so there is no cycle.
  - **Why** — parity; the creation order is the port of the PHP seeder's.

- **The 404 message of a missing role stays the Go error text.** Already
  recorded in section 6; the PHP test asserts the status only, and the Go
  test (`TestShowOfAMissingRoleAnswersTheSendError404`) asserts the status
  and the sendError envelope shape, not the exact message text.

## 11. The roles update and delete feature tests (task 101508)

Task 101508 ports the PHPUnit feature tests for the roles update and delete
endpoints — the ten test methods of `RolesUpdateTest` (5) and
`RolesDeleteTest` (5) (api/packages/permissions/tests/Api/) — as Go feature
tests. The inventory count of 10 test methods is verified against the two
PHP files. Nine of the ten methods already landed with task 101504 in
`admin_handlers_test.go` (`TestAdminCanUpdateRolePermissions` ports
testAdminCanUpdateExistingByName;
`TestUpdateWithAnUnknownPermissionAnswers404` ports
testAdminCannotUpdateMissingRole; `TestUpdateOfTheAdminRoleAnswers404`
ports testAdminThrowUpdateRole;
`TestUpdateOfAMissingRoleCreatesItAndAnswers404` ports testAdminMissingRole;
`TestAdminCanDeleteRole` ports testAdminCanDeleteExistingRole;
`TestDeleteOfTheAdminRoleAnswers403` ports testAdminCannotDeleteAdminRole;
`TestRolesGuestsAreUnauthorized` ports the two guest cases). This task
extends `TestAdminCanUpdateRolePermissions` with the direct database-state
assertion the task names and records the test-shape deviations below. The
two-tenant isolation test (`TestRoleDeleteAndUpdateAreScopedToTenants`,
task 101504) already covers these endpoints and stays as it is.

- **The stale-object quirk of the update test is not ported; the meaningful
  assertions are.**
  - **PHP** — `RolesUpdateTest::testAdminCanUpdateExistingByName` fetches
    the two permission views before the PATCH (`$per1`, `$per2`), asserts
    both `assigned === false`, PATCHes, and then asserts the same two
    objects again — the objects fetched before the patch, so the post-patch
    assertions are stale and trivially true.
  - **Go** — `TestAdminCanUpdateRolePermissions` asserts the pre-update
    answer (both permissions present, both unassigned — the PHP
    findPermissionByName fails on a missing permission, so the Go test
    requires both present), the 200 answer with the updated permission list
    (both assigned), the `PermissionRoleChanged` event, and the database
    state after the sync: the role's `role_has_permissions` rows are
    exactly permission_in and permission_out.
  - **Why** — the stale assertions carry no information; the post-patch
    response and the database state prove the sync ran.

- **The two near-identical missing-role delete tests are merged.**
  - **PHP** — `RolesDeleteTest` carries `testAdminCanNotDeleteRole` (404 +
    `Event::assertNotDispatched`) and `testAdminCannotDeleteMissingRole`
    (404 only) for the same case: a delete of a role that does not exist.
  - **Go** — `TestAdminCanDeleteRole` covers both in its second half: the
    delete of `lorem-ipsum-test-missing` answers the sendError 404 and the
    `PermissionRoleRemoved` event is not dispatched for it.
  - **Why** — the two PHP tests assert the same status for the same
    request; the Go test keeps the stronger assertion set (404 + no event).

- **The guest cases are merged into `TestRolesGuestsAreUnauthorized`.**
  - **PHP** — `RolesUpdateTest::testGuestCannotUpdateRole` and
    `RolesDeleteTest::testGuestCannotDeleteExistingRole` each send one
    unauthenticated request and assert 401.
  - **Go** — `TestRolesGuestsAreUnauthorized` (task 101503) sends the
    unauthenticated PATCH and DELETE and asserts 401 on both, the way it
    already does for the index, show and create routes (section 10).
  - **Why** — one test per guard behaviour across the five routes, the
    shape the earlier guest merge already uses.