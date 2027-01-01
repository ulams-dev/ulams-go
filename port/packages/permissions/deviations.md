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