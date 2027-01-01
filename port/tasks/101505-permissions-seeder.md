needs: 101501
gate: port/gates/go.sh permissions
mode: yolo
commit: feat(permissions): port the PermissionTableSeeder
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the `PermissionTableSeeder` of the `permissions` package: it creates
the `admin` role and the six `permission_role_*` permissions on guard "api"
and grants all six to the admin role. Also declare the six names with
`permissions.Define` so the `permissions:sync` command inserts them into
tenant databases.

## What the PHP does

`PermissionTableSeeder::run()`: forgets the spatie permission cache;
`Role::findOrCreate('admin', 'api')`; `Permission::findOrCreate` for each of
`permission_role_manage`, `permission_role_list`, `permission_role_read`,
`permission_role_create`, `permission_role_update`, `permission_role_delete`;
`$admin->givePermissionTo($permissions)`. The global seed
(`api/database/seeds/PermissionsSeeder.php` l.43) runs it as part of the
application seed. It carries a `@todo remove neccesity of using 'web' guard`
comment.

## PHP to read (line counts verified with `wc -l`)

- `api/packages/permissions/database/seeders/PermissionTableSeeder.php` (37)
- `api/database/seeds/PermissionsSeeder.php` (151) — read only l.1-60, the
  usage context; the rest is unrelated seeding
- `api/packages/core/src/Seeders/RoleTableSeeder.php` (38) — already ported
  as `api-go/core/seeders.go` (`SeedRoles`); read it as the pattern for
  find-or-create and grants

About 135 lines in total.

## Go files to create or change

- `api-go/permissions/seeders.go` — `SeedPermissionTable(ctx context.Context)
  error` and the seeder list, following the `api-go/core/seeders.go` shape:
  - find-or-create the `admin` role (guard `permissions.Guard`) with
    `model.FirstOrCreate`;
  - find-or-create the six permissions (the constants from 101502) with
    `model.FirstOrCreate`;
  - grant all six to the admin role: `model.FirstOrCreate` the
    `role_has_permissions` rows (the `grantPermissions` pattern in
    `api-go/core/seeders.go`). Note: app/permissions cannot import app/core
    (core imports permissions — cycle), so implement the helpers locally;
    copy the shape, not the import.
  - Every write is a find-or-create, so running the seeder twice changes
    nothing.
- `api-go/permissions/permissions.go` — extend `Package.Register`:
  register the seeder with the registrar the way core does (the
  `laravel.Seeder` list pattern from `api-go/core/seeders.go` and its
  Register), and call `permissions.Define` for the six names so
  `permissions:sync` inserts them into tenant databases. Register stays
  idempotent.
- `api-go/permissions/seeders_test.go` — the tests below.

## Tables

`roles`, `permissions`, `role_has_permissions` (tenant database, guard
"api"). No routes, no JSON fields.

## Tests

- Run `SeedPermissionTable` on a provisioned tenant: the `admin` role
  exists on guard "api", the six permissions exist on guard "api", and the
  admin role holds all six (query `role_has_permissions`).
- Run it twice: no duplicates, the same rows (idempotent).
- The seeder is registered: `client.Command`-style check or a direct call —
  follow how `api-go/core/seeders_test.go` tests the core seeder.

## Deviations to record (append to port/packages/permissions/deviations.md)

- The PHP seeder forgets the spatie permission cache
  (`PermissionRegistrar::forgetCachedPermissions`); the Go permissions
  package invalidates its per-user cache on assignment and the seeder runs
  against an empty cache, so the port skips it (the same note
  `api-go/core/seeders.go` carries for the core seeder).
- The `@todo remove neccesity of using 'web' guard` comment: the Go port
  has a single guard constant ("api"); record the comment's intent as
  resolved.
- The six names go through `permissions.Define` so `permissions:sync` (the
  Go counterpart of the global seed's `Permission::findOrCreate` loop)
  inserts them into tenant databases; the grant to the admin role stays in
  the seeder.