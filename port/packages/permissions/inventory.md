# Inventory: api/packages/permissions

## Summary

The package is the admin REST API for managing spatie/laravel-permission roles on the `api`
guard: list roles (with a `name` LIKE filter and `order_by`/`order` sorting), read one role as
the full list of all `api`-guard permissions each flagged with an `assigned` boolean, create a
role (find-or-create, name slugified with `Str::slug`), delete a role (the `admin` role is
protected with 403) and replace a role's permission list (`syncPermissions`). Five routes under
`/api/admin/roles` (`src/routes.php:7-11`), all behind `auth:api` (Passport); authorization is
not done by the registered policy but by `Gate::check()` of six `permission_role_*` permissions
inside each FormRequest's `authorize()`. `PermissionRoleChanged` / `PermissionRoleRemoved`
events are dispatched synchronously on create/update/delete (`PermissionsAdminApiController.php:54`,
`PermissionsService.php:60,72`) but no listener for them exists anywhere in `api/`. The package
owns no tables and no migrations; it ships one seeder (`PermissionTableSeeder`) that creates the
`admin` role and the six permissions on guard `api`. Tests: 20 feature tests in 5 files
(`tests/Api/Roles{Create,Read,List,Update,Delete}Test.php`) plus a shared `tests/TestCase.php`.

## Routes

All routes: `src/routes.php`, group prefix `api/admin/roles`, middleware `['auth:api']`.
Controller: `PermissionsAdminApiController` (`src/Http/Controllers/PermissionsAdminApiController.php`).
Permission checked in each FormRequest's `authorize()` via `Gate::check()`.

| Method | Path | Controller@method | Middleware | Permission checked |
|--------|------|-------------------|------------|--------------------|
| GET | /api/admin/roles | PermissionsAdminApiController@index (l.32) | auth:api | `permission_role_list` (RoleListingRequest:16) |
| GET | /api/admin/roles/{name} | PermissionsAdminApiController@show (l.41) | auth:api | `permission_role_read` (RoleReadRequest:16) |
| POST | /api/admin/roles | PermissionsAdminApiController@create (l.51) | auth:api | `permission_role_create` (RoleCreateRequest:16) |
| DELETE | /api/admin/roles/{name} | PermissionsAdminApiController@delete (l.58) | auth:api | `permission_role_delete` (RoleDeleteRequest:16) |
| PATCH | /api/admin/roles/{name} | PermissionsAdminApiController@update (l.70) | auth:api | `permission_role_update` (RoleUpdateRequest:16) |

`PermissionsPolicy` (`src/Policies/PermissionsPolicy.php`) is registered for `UserAdmin` in
`AuthServiceProvider.php:12-14` but is never invoked in the request flow (authorization happens
in the FormRequests); its six methods (`administrate`, `list`, `read`, `create`, `update`,
`delete`) each just `return $user->can(<permission>)`.

Error behavior (from controller + `UlamsBaseController`): `show`/`update`/`delete` catch
`Exception` and answer `sendError($e->getMessage())` with default code 404; `delete` catches
`AdminRoleException` first and answers 403. Validation failures: 422. Unauthenticated: 401.

## Models

The package defines one model, `UserAdmin` (`src/Models/UserAdmin.php`, 9 lines): an empty
subclass of `Ulams\Auth\Models\User` (package `auth`), which extends `Ulams\Core\Models\User`
(package `core`). `Ulams\Core\Models\User` uses `Spatie\Permission\Traits\HasRoles`,
`Laravel\Passport\HasApiTokens`, `Notifiable`, `HasFactory`, implements `MustVerifyEmail` and
`OAuthenticatable` (`packages/core/src/Models/User.php:5-24`); the `auth` User adds traits
`HasGroups`, `HasOnboardingStatus`, `UserHasSettings`, `HasInterests`, `ModelFields` and
`SoftDeletes` (`packages/auth/src/Models/User.php:5-41`).

Table `users` (created by `packages/core/database/migrations/2019_02_18_000001_ulams_create_users_table.php`):
`id` (bigint pk), `first_name` string, `last_name` string, `email` string(120) nullable (made
unique by migration `2021_09_17_000000_make_email_unique.php`), `phone` string nullable,
`password` string(60) nullable, `is_active` boolean default true, `remember_token` string(100)
nullable, `password_reset_token` string(32) nullable, `email_verified_at` timestamp nullable,
`path_avatar` string nullable, `gender` integer nullable, `age` integer nullable, `country`
string nullable, `city` string nullable, `street` string nullable, `postcode` string nullable,
timestamps; `timezone` column added by migration `2022_05_04_090525_add_column_timezone_in_users_table.php`.

The real domain data lives in spatie/laravel-permission models (third-party, guard `api`):

- `Spatie\Permission\Models\Role` — table `roles`: `id` bigIncrements, `name` string,
  `guard_name` string, timestamps. Relations via HasRoles: belongsToMany `Permission`
  (`role_has_permissions`), morphToMany on users (`model_has_roles`).
- `Spatie\Permission\Models\Permission` — table `permissions`: `id` bigIncrements, `name`
  string, `guard_name` string, timestamps.
- Pivot tables `model_has_permissions` (`permission_id` FK cascade, `model_type` string,
  `model_morph_key` unsigned bigint, composite pk) and `role_has_permissions`
  (`permission_id`, `role_id`, both FK cascade, composite pk).

No casts, no scopes, no observers, no soft deletes on the spatie models. Note:
`PermissionsService::rolePermissions` (`src/Services/PermissionsService.php:35-45`) sets a
dynamic `assigned` attribute on each `Permission` model instance (not a column); there is an
unreachable second `return $permission;` at line 45 (dead code).

## Migrations

The package itself contains **no migrations**. Tables are created by `core` package migrations
(`packages/core/database/migrations/`), in order:

1. `2019_02_18_000001_ulams_create_users_table.php` — table `users` (columns above).
2. `2020_12_08_055436_create_permission_tables.php` — creates `permissions`, `roles`,
   `model_has_permissions`, `model_has_roles`, `role_has_permissions` (table/column names read
   from `config('permission.table_names')` / `config('permission.column_names')`; spatie
   defaults; `api/config/permission.php` is not published). Also forgets the spatie cache key.
3. `2021_03_11_000001_seed_roles.php` — data migration: runs `Ulams\Core\Seeders\RoleTableSeeder`,
   which creates roles `student`, `tutor`, `admin` on guard `api` and gives permissions
   (`packages/core/src/Seeders/RoleTableSeeder.php:26-31`). This is why the tests find
   `tutor`/`student`/`admin` roles.

## Services

`PermissionsService` (`src/Services/PermissionsService.php`, 86 lines) implements
`PermissionsServiceContract` (`src/Services/Contracts/PermissionsServiceContract.php`, 25 lines)
and is bound as a singleton in `UlamsPermissionsServiceProvider::$singletons`
(`src/UlamsPermissionsServiceProvider.php:17-19`). No other code outside the package resolves
the contract (grep over `api/`).

Public methods:

- `listRoles(OrderDto $orderDto, RoleFilterCriteriaDto $criteriaDto): LengthAwarePaginator` —
  queries `Role::query()`, applies criteria (a `LikeCriterion` on `name`: `LIKE %value%`),
  orders by `order_by`/`order` (default `asc`), paginates (default page size).
- `rolePermissions(string $name): Collection` — `Role::where(name, guard_name='api')->firstOrFail()`,
  loads `$role->permissions`, fetches all `api`-guard permissions, sets dynamic `assigned`
  attribute on each and returns the collection.
- `createRole(string $name): \Spatie\Permission\Contracts\Role` —
  `Role::findOrCreate(Str::slug($name), 'api')`.
- `deleteRole(string $name): bool` — throws `AdminRoleException("Admin role cannot be deleted")`
  if `$name === 'admin'`; else `firstOrFail` on name+guard `api`, clones the role, deletes it,
  dispatches `PermissionRoleRemoved(auth()->user(), $roleEvent)`, returns true.
- `updateRolePermissions(string $name, array $permissions): Collection` — throws
  `AdminRoleException(__("Admin role cannot be updated"))` if `$name === 'admin'`; else
  `createRole($name)` (find-or-create: PATCH on a missing role CREATES it),
  `$role->syncPermissions($permissions)` (throws if a permission name does not exist for guard
  `api`), dispatches `PermissionRoleChanged`, returns `rolePermissions($name)`.

Private: `applyCriteria(Builder, array): Builder` — applies each `Criterion` to the query.

Supporting classes (all in this package):

- `RoleFilterCriteriaDto` (`src/Dtos/RoleFilterCriteriaDto.php`, 23 lines) — extends
  `Ulams\Core\Dtos\CriteriaDto`, implements `InstantiateFromRequest`; builds one
  `LikeCriterion('name', …)` if the request has `name`.
- `PermissionsPermissionsEnum` (`src/Enums/PermissionsPermissionsEnum.php`, 15 lines) — extends
  `Ulams\Core\Enums\BasicEnum`; six constants (see Config section).
- `AdminRoleException` (`src/Exceptions/AdminRoleException.php`, 10 lines) — plain `Exception`.
- `UlamsPermissionsServiceProvider` (32 lines) — singleton binding, registers
  `AuthServiceProvider`, loads `routes.php`, loads translations from `resources/lang` under
  namespace `permission`.
- `AuthServiceProvider` (20 lines) — registers `PermissionsPolicy` for `UserAdmin`.
- `PermissionTableSeeder` (`database/seeders/PermissionTableSeeder.php`, 37 lines) — see Config.

Resources (`src/Http/Resources/`): `RoleResource` (id, name, guard_name),
`PermissionResource` (id, name, guard_name, assigned boolval). Both take the model in the
constructor and store it in a dynamic property.

Requests (`src/Http/Requests/`): `RoleListingRequest` (rules: `name` sometimes nullable string,
`order_by` sometimes string in:name,id, `order` sometimes string in:ASC,DESC),
`RoleCreateRequest` (`name` required string), `RoleUpdateRequest` (`permissions.*` string),
`RoleReadRequest` / `RoleDeleteRequest` (no rules). All `authorize()` via `Gate::check`.

Swagger contract: `src/Http/Controllers/Contracts/PermissionsAdminApiContract.php` (298 lines) —
`@OA` annotations only (schemas `Role`, `Permission`; operationIds `admin.roles.get`,
`roles.create`, `roles.update`, `roles.delete`, `admin.roles.by-name.get`; tag "Admin
Permissions"; security passport). No runtime behavior.

## Events, listeners, jobs, commands, schedule

- Events: `Permission` (abstract base, `src/Events/Permission.php`, 31 lines; traits
  `Dispatchable`, `SerializesModels`; constructor takes `Authenticatable $user` and
  `Spatie\Permission\Contracts\Role $role`; getters `getUser()`, `getRole()`; note: `$role` is
  never declared as a property — dynamic property), `PermissionRoleChanged` (7 lines) and
  `PermissionRoleRemoved` (7 lines), both empty subclasses.
- Dispatched synchronously with `event()`: `PermissionRoleChanged` in
  `PermissionsAdminApiController::create` (l.54) and `PermissionsService::updateRolePermissions`
  (l.72); `PermissionRoleRemoved` in `PermissionsService::deleteRole` (l.60).
- Listeners: **none**. Grep for `PermissionRoleChanged|PermissionRoleRemoved` over all `*.php`
  in `api/` finds only the package's own files and tests (`Event::assertDispatched`). No
  EventServiceProvider maps them.
- Jobs: none. Queued listeners (`ShouldQueue`): none. `afterResponse` dispatches: none.
  Artisan commands: none. Scheduled tasks: none.

| Item | Kind | Durable or in-process | Reason |
|------|------|----------------------|--------|
| `PermissionRoleChanged` | event, sync dispatch | in-process | no listeners registered anywhere; pure fan-out, nothing to lose on crash |
| `PermissionRoleRemoved` | event, sync dispatch | in-process | same: no listeners; effectively a no-op |

## Cross-package dependencies

| Other package | Classes used | For what | Kind of use |
|---------------|--------------|----------|-------------|
| `core` | `Ulams\Core\Dtos\OrderDto` | read `order_by`/`order` query params in `index` | hard call |
| `core` | `Ulams\Core\Dtos\CriteriaDto`, `Dtos\Contracts\InstantiateFromRequest` | base class/interface of `RoleFilterCriteriaDto` | hard inheritance |
| `core` | `Repositories\Criteria\Criterion`, `Criteria\Primitives\LikeCriterion` | `name` LIKE filter in `listRoles` | hard call |
| `core` | `Enums\BasicEnum` | base of `PermissionsPermissionsEnum` | hard inheritance |
| `core` | `Http\Controllers\UlamsBaseController` | base controller: `sendResponse`, `sendError` (default 404), `sendResponseForResource` envelopes | hard inheritance |
| `core` | `Models\User` | grandparent of `UserAdmin`; carries `HasRoles`, Passport tokens | hard inheritance |
| `core` | `Migrations\UlamsMigration`, migrations `create_users`, `create_permission_tables`, `seed_roles` | the tables this package operates on | schema (read-only dependency) |
| `core` | `Tests\TestCase` | base of the package's test TestCase (Orchestra Testbench) | test base |
| `auth` | `Models\User` | parent of `UserAdmin` | hard inheritance |
| `templates` | `Models\Template`, `Repository\TemplateRepository` | imported in `tests/Api/RolesDeleteTest.php:6-7` but never used (unused imports) | unused import only |

Note: `tests/Api/RolesListTest.php:5` imports `Ulams\Permissions\Models\Template`, a class that
does not exist anywhere (the real `Template` model is `Ulams\Templates\Models\Template`); unused.

Packages that use THIS package (grep `Ulams\Permissions` over `api/`):

- `api/config/app.php:211` — registers `UlamsPermissionsServiceProvider`.
- `api/database/seeds/PermissionsSeeder.php:43` — calls `PermissionTableSeeder` as part of the
  global seed.
- No other package references any `Ulams\Permissions` class; `PermissionsServiceContract` is
  consumed only inside this package.

## Third-party libraries

- `spatie/laravel-permission` (`^6.3` in `api/composer.json:79`, locked 6.25.0 in
  `api/composer.lock`) — the entire domain: `Role`, `Permission` models,
  `Spatie\Permission\Contracts\Role`, `PermissionRegistrar` (cache reset in seeder),
  `HasRoles` trait (via core's User), `findOrCreate`, `syncPermissions`, `givePermissionTo`,
  permission gate used by `Gate::check`. This is the library the Go port must replace with
  first-class models/queries.
- `laravel/passport` — the `api` guard (`auth:api` middleware) and `HasApiTokens` on the user
  (via core); tests register `PassportServiceProvider`.
- `orchestra/testbench` — test harness (via `Ulams\Core\Tests\TestCase`).
- `illuminate/support` `Str::slug` — role name slugification.

## Config, settings, permissions, translations

- No config file in the package. Spatie config keys consumed by the core migration:
  `permission.table_names`, `permission.column_names`, `permission.cache.store`,
  `permission.cache.key` (vendor defaults; `api/config/permission.php` not published).
- Settings: none registered.
- Permission names (`PermissionsPermissionsEnum`): `permission_role_manage`,
  `permission_role_list`, `permission_role_read`, `permission_role_create`,
  `permission_role_update`, `permission_role_delete`. Guard: `api`.
- `PermissionTableSeeder` (`database/seeders/PermissionTableSeeder.php`): forgets cached
  permissions, `Role::findOrCreate('admin', 'api')`, `Permission::findOrCreate` for each of the
  six permissions, `$admin->givePermissionTo($permissions)`. Carries a `@todo remove neccesity
  of using 'web' guard` comment.
- Translations: `resources/lang/en/permissions.php` and `resources/lang/pl/permissions.php`
  (11 lines each) map the six permission names to labels ("Manage role"/"Zarządzaj rolami", …).
  Loaded under namespace `permission` (`loadTranslationsFrom(..., 'permission')`). Nothing in
  the package reads them: `PermissionsService.php:67` uses `__("Admin role cannot be updated")`
  without a namespace, so the lang files are effectively unused at runtime.

## Tests

Base: `tests/TestCase.php` (62 lines, no test methods) — extends `Ulams\Core\Tests\TestCase`
(Orchestra Testbench; sqlite `:memory:` default; users model = core `User`), uses
`DatabaseTransactions`, seeds `PermissionTableSeeder` in `setUp`, registers
`UlamsPermissionsServiceProvider`, `PassportServiceProvider`, spatie
`PermissionServiceProvider`, `AuthServiceProvider`; helpers `authenticateAsAdmin()` (creates a
user, assigns role `admin`) and `findPermissionByName()`. Roles `tutor`/`student`/`admin` exist
in the test DB via the core `seed_roles` migration. No external services needed (DB only).

| File | Test methods | Coverage |
|------|--------------|----------|
| `tests/Api/RolesCreateTest.php` (73) | 4 | admin creates role → 200, name slugified, `PermissionRoleChanged` dispatched with user+role; tutor (no `permission_role_create`) → 403; missing `name` → 422; guest → 401 |
| `tests/Api/RolesReadTest.php` (55) | 3 | admin reads role → 200 with ALL api permissions, `assigned` true for granted / false otherwise; guest → 401; missing role → 404 |
| `tests/Api/RolesListTest.php` (107) | 3 | admin lists → 200 `{success,data,message}` containing created role; `name=tut` filter → 1 result `tutor`; sorting by `name` and `id`, ASC/DESC; guest → 401 |
| `tests/Api/RolesUpdateTest.php` (122) | 5 | admin PATCH permissions → 200 + `PermissionRoleChanged`; unknown permission name → 404 ("There is no permission named `permission_out` for guard `api`."); role `admin` → 404 with message `Admin role cannot be updated`; guest → 401; missing role → 404 |
| `tests/Api/RolesDeleteTest.php` (82) | 5 | admin deletes role → 200, role gone, `PermissionRoleRemoved` dispatched; delete of nonexistent role → 404 and event NOT dispatched; missing role → 404; role `admin` → 403; guest → 401 |

Total: 20 test methods. All need a database (Testbench sqlite in-memory + core migrations);
none need external services.

## Proposed task split

Base number 1015 (plan task `101500-plan-permissions.md` exists). Go code goes to
`api-go/permissions/` (Go package `permissions`). All tasks implicitly need the ported `core`
(response envelope, auth guard/middleware, users/roles/permissions tables, `Str::slug`
equivalent) and `auth` (user model) — expressed via `needs:` on the earlier package tasks below.

1. **101501 — migrations+models** (`needs: 101001` core models, `101301` auth models).
   Files to read: `src/Models/UserAdmin.php` (9), `packages/core/database/migrations/2020_12_08_055436_create_permission_tables.php` (115), `packages/core/database/migrations/2021_03_11_000001_seed_roles.php` (26), `packages/core/src/Seeders/RoleTableSeeder.php` (~40).
   Build: Go models/queries for `roles`, `permissions`, `model_has_roles`,
   `model_has_permissions`, `role_has_permissions` (tables already created by the core port —
   verify, add migration only if missing), `UserAdmin` as an alias/query scope over the users
   model. Depends on: none inside the package.
2. **101502 — services** (`needs: 101501`).
   Files to read: `src/Services/PermissionsService.php` (86), `src/Services/Contracts/PermissionsServiceContract.php` (25), `src/Dtos/RoleFilterCriteriaDto.php` (23), `src/Enums/PermissionsPermissionsEnum.php` (15), `src/Exceptions/AdminRoleException.php` (10).
   Build: role list (LIKE filter, order_by/order, pagination), rolePermissions (all api
   permissions + `assigned`), createRole (slug + find-or-create), deleteRole (admin guard,
   clone-before-delete), updateRolePermissions (admin guard, find-or-create role, sync
   permissions, error messages). Depends on: 101501.
3. **101503 — handlers+routes, read/create** (`needs: 101502`).
   Files to read: `src/routes.php` (12), `src/Http/Controllers/PermissionsAdminApiController.php` (79), `src/Http/Requests/RoleListingRequest.php` (32), `RoleReadRequest.php` (28), `RoleCreateRequest.php` (30), `src/Http/Resources/RoleResource.php` (24), `PermissionResource.php` (26), `src/Http/Controllers/Contracts/PermissionsAdminApiContract.php` (298, Swagger shapes only).
   Build: GET /api/admin/roles (index), GET /api/admin/roles/{name} (show), POST
   /api/admin/roles (create) with `permission_role_list/read/create` gate checks, response
   envelopes and events. 3 routes. Depends on: 101502.
4. **101504 — handlers+routes, update/delete** (`needs: 101503`).
   Files to read: `src/Http/Requests/RoleUpdateRequest.php` (30), `RoleDeleteRequest.php` (28),
   controller l.58-79 (delete, update).
   Build: DELETE /api/admin/roles/{name} (403 on `admin`, 404 on missing) and PATCH
   /api/admin/roles/{name} (sync permissions, 404 on unknown permission, 404+message on
   `admin`), with `permission_role_delete/update` gate checks and events. 2 routes.
   Depends on: 101503.
5. **101505 — seeders** (`needs: 101501`).
   Files to read: `database/seeders/PermissionTableSeeder.php` (37),
   `api/database/seeds/PermissionsSeeder.php` (usage context, l.43).
   Build: seed `admin` role + six `permission_role_*` permissions on guard `api`, grant them to
   admin, reset permission cache. Depends on: 101501.
6. **101506 — jobs+listeners+commands** (`needs: 101503`).
   Files to read: `src/Events/Permission.php` (31), `PermissionRoleChanged.php` (7),
   `PermissionRoleRemoved.php` (7).
   Build: no jobs, commands or schedule exist. Port the two events only if the platform needs
   them; record in `port/packages/permissions/deviations.md` that both events are in-process
   no-ops (no listeners in PHP). Also record the `PermissionsPolicy` decision (registered but
   never enforced; authorization lives in the request gate checks). Depends on: 101503.
7. **101507 — tests, create/read/list** (`needs: 101505`).
   Files to port: `tests/TestCase.php` (62), `tests/Api/RolesCreateTest.php` (73),
   `tests/Api/RolesReadTest.php` (55), `tests/Api/RolesListTest.php` (107) — 10 test methods.
   Depends on: 101503, 101505.
8. **101508 — tests, update/delete** (`needs: 101507`).
   Files to port: `tests/Api/RolesUpdateTest.php` (122), `tests/Api/RolesDeleteTest.php` (82) —
   10 test methods. Depends on: 101504, 101507.
9. **101599 — review** (`needs: 101501-101508`), per `port/TASK-FORMAT.md`.

## Unknowns

- The `Permission` event base assigns `$this->role` without declaring the property
  (`src/Events/Permission.php:24`); it works as a dynamic property (deprecated in PHP 8.2+).
  Whether any external consumer relies on serialization of `$role` could not be determined
  (no listeners exist).
- Spatie v6 behavior details (`findOrCreate`, `syncPermissions` error messages, `assignRole`
  auto-creating roles) were not verified against `vendor/` (not installed / excluded); error
  strings are taken from the tests' expectations.
- `resources/lang/{en,pl}/permissions.php` are loaded under namespace `permission` but no code
  in the package reads them; whether the admin frontend reads them via another route was not
  checked (out of scope: PHP package only).
- `tests/TestCase.php` calls `$app->useEnvironmentPath(__DIR__ . '/..')` but the package root
  contains no `.env` file; the effective test DB configuration comes from the core TestCase /
  Testbench defaults (sqlite `:memory:` per its comment), not verified by running the suite.

INVENTORY-COMPLETE