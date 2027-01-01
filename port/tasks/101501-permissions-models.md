needs: 101001 101301
gate: port/gates/go.sh permissions
mode: yolo
commit: feat(permissions): confirm the roles data layer parity and record deviations
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Confirm the data layer of the `permissions` admin API and start
`port/packages/permissions/deviations.md`. Almost all of it is already
ported: the shared `app/permissions` package is the Go port of
spatie/laravel-permission and already carries the five tables, their
migrations and their models. This task verifies column-level parity against
the PHP migration, confirms the `UserAdmin` counterpart, and records the
data-layer decisions. No routes in this task.

## Tables (tenant database, guard "api")

- `roles` — id bigIncrements, name string, guard_name string, timestamps.
- `permissions` — id bigIncrements, name string, guard_name string,
  timestamps.
- `model_has_permissions` — permission_id FK cascade, model_type string,
  model_morph_key unsigned bigint, composite pk.
- `model_has_roles` — role_id FK cascade, model_type string, model_morph_key
  unsigned bigint, composite pk.
- `role_has_permissions` — permission_id FK cascade, role_id FK cascade,
  composite pk.

No JSON fields in this task; the resources (id, name, guard_name; plus
assigned for permissions) come with the handler tasks 101503/101504.

## PHP to read (line counts verified with `wc -l`)

- `api/packages/permissions/src/Models/UserAdmin.php` (9)
- `api/packages/core/database/migrations/2020_12_08_055436_create_permission_tables.php` (123)
- `api/packages/core/database/migrations/2021_03_11_000001_seed_roles.php` (31)
- `api/packages/core/src/Seeders/RoleTableSeeder.php` (38)

About 201 lines in total.

## Already ported — do not recreate

- `api-go/permissions/migrations/migrations.go` — the five tables above,
  each guarded on the table's absence, PHP column names, names sorting after
  the users table migration.
- `api-go/permissions/models.go` — the `Role`, `Permission`,
  `ModelHasRole`, `ModelHasPermission` and `RoleHasPermission` models.
- `api-go/permissions/permissions.go` — `Guard = "api"`, `ModelType = "user"`,
  `Define`/`Defined`, the `Require` middleware, `GivePermission`, `Assign`
  and the `permissions:sync` command.
- The `users` table: app-level migration under `api-go/database/migrations/`;
  `models.User` (app/models) is the Go counterpart of `UserAdmin` — the PHP
  `UserAdmin` is an empty subclass of the auth `User`, and the Go port has no
  subclass, so no separate model is needed.

## Work

1. Compare `2020_12_08_055436_create_permission_tables.php` column by column
   against `api-go/permissions/migrations/migrations.go` and
   `api-go/permissions/models.go`: column names, types, nullability, foreign
   keys with cascade on delete, composite primary keys. Fix any mismatch in
   the Go code; never rename a table or column.
2. Confirm the models map every column the admin API touches: roles and
   permissions (id, name, guard_name, timestamps), the pivots (role_id,
   permission_id, model_id, model_type). An unmapped column makes queries on
   it panic.
3. Confirm the FK cascade on `role_has_permissions.role_id`: PHP's
   `$role->delete()` relies on it to remove the pivot rows; the Go
   `DeleteRole` service (task 101502) deletes the role row and relies on the
   same cascade. If the Go migration lacks the cascade, add it.
4. Create `port/packages/permissions/deviations.md` and record:
   - **PHP** — spatie/laravel-permission v6 provides the Role/Permission
     models, `findOrCreate`, `syncPermissions`, `givePermissionTo` and the
     permission gate. **Go** — the first-class `app/permissions` package
     (already ported) replaces the library; no third-party Go library is
     needed and `port/DEPENDENCIES.md` gains no entry. **Why** — the skill's
     rule: the library's logic is replaced by first-class models/queries.
   - **PHP** — `UserAdmin` is an empty subclass of the auth `User`.
     **Go** — `models.User` is used directly; no subclass. **Why** — the Go
     user model already carries the roles relation.
   - The `RoleResource`/`PermissionResource` JSON fields (id, name,
     guard_name; plus assigned for permissions) are produced by response
     view structs the handler tasks add; the `Role` model's json tags also
     carry created_at/updated_at, which the resources hide — note it so the
     handler tasks do not serialize the model directly.
   - `Str::slug` maps to `str.Slug` from `go.laravel.com/str` (framework,
     already a dependency; no new dependency entry).

## Tests

No new tests in this task; the gate builds, vets and runs the existing
`permissions` package tests.

## Import rule note for later tasks

`app/permissions` imports `app/models` (it already does) and may import
`app/compat`, `app/tenancy`, `app/passport`, `app/contracts`, the framework
and the standard library. It must NOT import `app/core`: core imports
`app/permissions` (its seeder), so a permissions → core import would cycle.
The admin service (task 101502) therefore reads the `name`, `order_by` and
`order` query parameters directly and uses `app/compat` helpers
(`compat.Order`, `compat.Paginated`) plus plain query builders instead of
core's `OrderDto`, `CriteriaDto` and `LikeCriterion`. No `contracts`
interface is needed by this package: it calls no other ported package.