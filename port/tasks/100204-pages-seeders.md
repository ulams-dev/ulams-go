needs: 100203
gate: port/gates/go.sh pages
mode: yolo
commit: feat(pages): port the pages permission seeder
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the seeders of the `pages` package: the permission seeder that creates
the five `page_*` permissions and grants them to the admin role, and the
demo-data seeder.

## PHP to read (line counts verified with `wc -l`)

- `api/packages/pages/database/seeders/PermissionTableSeeder.php` (31)
- `api/packages/pages/database/seeders/DatabaseSeeder.php` (21)
- `api/packages/pages/resources/lang/en/permissions.php` (10)
- `api/packages/pages/resources/lang/pl/permissions.php` (10)

72 lines in total.

## What the PHP does

- `PermissionTableSeeder` — forgets the Spatie permission cache,
  `Role::findOrCreate('admin', 'api')`, `Permission::findOrCreate` for the
  five `page_*` permissions on the `api` guard, then grants all five to the
  admin role (the only role that receives them).
- `DatabaseSeeder` — demo data: creates 10 pages via `Page::factory()`,
  each with a nested user factory instance.
- The permission labels live in the `page` translation namespace
  (`resources/lang/{en,pl}/permissions.php`); `lang:convert` already merged
  them into the flat `permissions.*` keys (`permissions.page_list` and
  friends are in `api-go/lang/en.json` and `pl.json`). The pages package
  never reads them itself.

## Go files to create or change

- `api-go/pages/seeders.go` — the seeders, registered with `app.Seeders` in
  `Register` (the framework docs, `seeding.md`, and `packages.md`
  "Seeders"), following `api-go/tags/seeders.go`:
  - `pages:permissions` — the PermissionTableSeeder port: find-or-create the
    `admin` role and the five permissions on the `api` guard (the
    `permissions` package's `Role`, `Permission`, `RoleHasPermission` models
    and `Guard` constant — `app/permissions` is a shared package the pages
    package may import), then insert the `role_has_permissions` rows
    granting all five permissions to the admin role. Idempotent: running it
    twice changes nothing, the way `findOrCreate` does. The Spatie
    `PermissionRegistrar::forgetCachedPermissions()` call has no Go
    counterpart — the permissions package manages its own cache (the tags
    seeder needed none).
  - `pages:demo` — the DatabaseSeeder port (10 pages, each with a user):
    decide and record. The users table exists and `app/models` carries
    `models.User` (the example package imports it), so the seeder can be
    implemented — or deferred under "Not yet ported" in deviations.md the
    way the tags demo seeder was. Decide and record.
- `api-go/pages/seeders_test.go` — the tests below.

## Tests

The pages PHPUnit tests do not target the seeder directly
(`tests/TestCase.php` seeds `PermissionTableSeeder` in `setUp`, and
`authenticateAsAdmin()` grants the permissions to the user directly, not
through the role). Write a seeder test: run the `pages:permissions` seeder
(call its run function inside `tenancy.Run`, the way
`api-go/tags/seeders_test.go` does), then assert the five permission rows,
the admin role row and the five `role_has_permissions` rows exist, and that
running it twice changes nothing.

## Deviations to record (append to port/packages/pages/deviations.md)

- The `pages:demo` decision (implemented or deferred, with the reason).
- The permission labels (`resources/lang/{en,pl}/permissions.php`) are not
  read by the pages package; they reach the admin UI through the converted
  language files (`permissions.page_list` etc., already in
  `api-go/lang/*.json`).
- The Spatie `PermissionRegistrar::forgetCachedPermissions()` call is not
  ported; the permissions package manages its own cache.