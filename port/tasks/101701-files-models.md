needs: 1010 1011 1013 1015
gate: port/gates/go.sh files
mode: yolo
commit: feat(files): port the access_to_directories migration, model field and permission seeder
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the data layer of the `files` package: the one migration that adds the
`access_to_directories` column to the `users` table, the `models.User` field
that maps it, and the permission seeder that creates the five `file_*`
permissions on guard "api" and grants all five to the `admin` and `tutor`
roles. Declare the five names with `permissions.Define` so
`permissions:sync` inserts them into tenant databases.

The package has no Eloquent models of its own; the only table it touches is
`users` (owned by core). There are no jobs, commands or scheduled tasks.

## PHP to read (line counts verified with `wc -l`)

- `api/packages/files/database/migrations/2022_04_05_120000_add_access_to_directories_to_users_table.php` (22) — `$table->json('access_to_directories')->nullable()`; `down()` drops the column.
- `api/packages/files/database/seeders/DatabaseSeeder.php` (18) — calls `PermissionTableSeeder`.
- `api/packages/files/database/seeders/PermissionTableSeeder.php` (33) — `findOrCreate`s the `admin` and `tutor` roles on guard "api", creates the five permissions, gives all five to both roles.

About 73 lines in total. Pattern files (read, do not port):

- `api-go/auth/migrations/migrations.go` l.222-236 — `addDeleteUserTokenColumnToUsersTable`: the guarded column-add on `users` (`schema.HasColumns` guard, `table.LongText(...).Nullable()`), the shape this migration follows.
- `api-go/core/seeders.go` — `SeedRoles` and its `grantPermissions` helper: the find-or-create, idempotent seeder shape.
- `api-go/permissions/seeders.go` (from task 101505) — the permissions-package seeder; note it implements the grant helpers locally because app/permissions cannot import app/core. The files package may import `app/permissions` and `app/models` (shared), so copy the shape, not the import restriction.

## Tables

`users` (tenant database): add the `access_to_directories` column — json,
nullable. No new table. The column stores a JSON array of directory paths the
user may access (for example `["avatars/1", "course/5"]`); PHP reads it with
`json_decode` and writes it back through the user repository.

## Go files to create or change

- `api-go/files/migrations/migrations.go` — `All []db.Migration` with one
  migration named
  `2022_04_05_120000_add_access_to_directories_to_users_table`. Guard on
  `schema.HasColumns(ctx, "users", "access_to_directories")`; when absent,
  add `table.JSON("access_to_directories").Nullable()` (the helper exists —
  see `api-go/auth/migrations/migrations.go` l.311). Forward-only, no `down`.
  The name sorts after the users-table migrations, so the column lands after
  `users` exists.
- `api-go/models/user.go` — add the `AccessToDirectories` field to
  `models.User`, nullable (a pointer; the Go type for a json column follows
  how the framework maps json — check the framework docs and the auth
  package's json columns before choosing). This is the shared app model: the
  files migration adds the column and this field maps it, the way the auth
  package's `DeleteUserToken` field maps its column (task 101303). Give it a
  `json` tag only if a response exposes it; the file endpoints do not return
  it, so `json:"-"` is likely correct — record the choice.
- `api-go/files/seeders.go` — `SeedFilePermissions(ctx context.Context)
  error`: find-or-create the five permissions (`file_list`,
  `file_list_self`, `file_create`, `file_delete`, `file_update`) on guard
  "api", find-or-create the `admin` and `tutor` roles, and grant all five to
  both roles. Every write is a find-or-create, so running it twice changes
  nothing. Follow the `api-go/core/seeders.go` shape.
- `api-go/files/package.go` — `type Package struct{}`, `func New()
  *Package`, and `func (p *Package) Register(app *laravel.Registrar) error`:
  register the migration (`app.Migrations(migrations.All...)`), call
  `permissions.Define` for the five names, and register the seeder the way
  core does (the `laravel.Seeder` list pattern from `api-go/core/seeders.go`).
  Register stays idempotent. The orchestrator lists the package in
  `Options.Packages` in `bootstrap/app.go`; if that is not done here, note it.
- `api-go/files/seeders_test.go` — the tests below.

## Permissions

The five permission names, guard "api": `file_list`, `file_list_self`,
`file_create`, `file_delete`, `file_update`. They go through
`permissions.Define` so `permissions:sync` inserts them into tenant
databases; the grant to the `admin` and `tutor` roles stays in the seeder.

## Tests

- Run `SeedFilePermissions` on a provisioned tenant: the five permissions
  exist on guard "api", the `admin` and `tutor` roles exist, and both roles
  hold all five permissions (query `role_has_permissions`).
- Run it twice: no duplicates, the same rows (idempotent).
- The migration adds the column: after `RefreshDatabase`, the `users` table
  carries `access_to_directories` (a `model.Query[models.User]` round-trip
  or a schema check).

## Deviations to record (append to port/packages/files/deviations.md)

- The PHP seeder forgets the spatie permission cache
  (`PermissionRegistrar::forgetCachedPermissions`); the Go permissions
  package invalidates its per-user cache on assignment, so the port skips it
  (the same note `api-go/core/seeders.go` carries).
- The PHP `DatabaseSeeder` only calls `PermissionTableSeeder`; the Go port
  registers the seeder directly, with no wrapper.
- The `json:"-"` / pointer choice for `models.User.AccessToDirectories`, if
  a client could tell.