needs: 100103
gate: port/gates/go.sh tags
mode: yolo
commit: feat(tags): port the tags permission seeder
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the seeders of the `tags` package: the permission seeder that creates
the four permissions and grants them to the admin and tutor roles, and the
demo-data seeder.

## PHP to read (line counts verified with `wc -l`)

- `api/packages/tags/database/seeders/TagsPermissionSeeder.php` (32)
- `api/packages/tags/database/seeders/TagsSeeder.php` (47)
- `api/packages/tags/resources/lang/en/permissions.php` (9)
- `api/packages/tags/resources/lang/pl/permissions.php` (9)

About 100 lines in total.

## What the PHP does

- `TagsPermissionSeeder` — `Role::findOrCreate('admin'|'tutor', 'api')`,
  `Permission::findOrCreate` for `tags_create`, `tags_list`, `tags_update`,
  `tags_delete`, then grants all four to both roles. The `student` role gets
  none of them.
- `TagsSeeder` — demo data: creates a `Course` (factory) and five tags
  ('Bestseller', 'Nowości', 'Promocje', 'Najlepsze hity', 'Na czasie') with
  `morphable_type` = the Course class (stored as the `course` alias).
  Guarded on the courses package being installed.
- The permission labels live in the `tags` translation namespace
  (`resources/lang/{en,pl}/permissions.php`); `lang:convert` already merges
  them into the flat `permissions.*` keys (compat deviation 3). The tags
  package never reads them itself.

## Go files to create or change

- `api-go/tags/seeders.go` — the seeders, registered with `app.Seeders` in
  `Register` (the framework docs, `seeding.md`, and `packages.md` "Seeders"):
  - `tags:permissions` — the TagsPermissionSeeder port: find-or-create the
    `admin` and `tutor` roles and the four permissions on the `api` guard
    (the `permissions` package's `Role`, `Permission`, `RoleHasPermission`
    models and `Guard` constant — `app/permissions` is a shared package the
    tags package may import), then insert the `role_has_permissions` rows
    granting all four permissions to both roles. Idempotent: running it twice
    changes nothing, the way `findOrCreate` does.
  - `tags:demo` — the TagsSeeder port, deferred: the courses package is not
    ported yet, so the seeder cannot create its Course. Record it in
    deviations.md under "Not yet ported" and register the seeder only once
    the courses package exists — or register it now as a no-op that prints a
    clear message. Decide and record.
- `api-go/tags/seeders_test.go` — the tests below.

## Tests

Port the two PHPUnit tests that depend on the seeder's role grants
(`api/packages/tags/tests/API/TagsApiTest.php`, 174 lines — the two methods
named below; the other seven were ported in task 100103):

- `testAdminRoutesRequirePermissions` → a student user (no permissions)
  answers 403 on all four admin routes, and the database keeps the
  pre-existing tag.
- `testTutorCanListTagsInAdmin` → a user holding the `tutor` role answers 200
  on `GET /api/admin/tags/unique` — the permission reaches the user through
  the role (the permissions package resolves `role_has_permissions`).

Plus a seeder test: run the `tags:permissions` seeder (the testing docs'
seeding section, or call its run function inside `tenancy.Run`), then assert
the four permission rows, the two role rows and the eight
`role_has_permissions` rows exist, and that running it twice changes nothing.

## Deviations to record (append to port/packages/tags/deviations.md)

- `TagsSeeder` (demo data) is not ported until the courses package exists:
  it creates a `Course` the tags package cannot reach without importing the
  courses package.
- The permission labels (`resources/lang/{en,pl}/permissions.php`) are not
  read by the tags package; they reach the admin UI through the converted
  language files (`permissions.tags_create` etc.).