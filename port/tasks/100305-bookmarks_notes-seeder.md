needs: 100304
gate: port/gates/go.sh bookmarksnotes
mode: yolo
commit: feat(bookmarks_notes): port the bookmarks permission seeder
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the seeder of the `bookmarks_notes` package: the permission seeder
that creates the eight permissions and grants them to the admin and student
roles. The package has no events, listeners, jobs, commands or schedule;
this is the only remaining non-HTTP code.

## PHP to read (line counts verified with `wc -l`)

- `api/packages/bookmarks_notes/database/seeders/BookmarkPermissionSeeder.php` (24)

24 lines in total.

## What the PHP does

`BookmarkPermissionSeeder` — `Role::findOrCreate('admin'|'student', 'api')`,
`Permission::findOrCreate` for `bookmark_create`, `bookmark_update`,
`bookmark_delete`, `bookmark_list`, `bookmark_create-own`,
`bookmark_update-own`, `bookmark_delete-own`, `bookmark_list-own`, then
grants the first four to the `admin` role and the last four to the `student`
role. The seeder is called from
`api/database/seeds/PermissionsSeeder.php:107`.

## Go files to create or change

- `api-go/bookmarksnotes/seeders.go` — the seeder, registered with
  `app.Seeders` in `Register` (the framework docs, `seeding.md`, and
  `packages.md` "Seeders"):
  - `bookmarksnotes:permissions` — the BookmarkPermissionSeeder port:
    find-or-create the `admin` and `student` roles and the eight permissions
    on the `api` guard (the `permissions` package's `Role`, `Permission`,
    `RoleHasPermission` models and `Guard` constant — `app/permissions` is a
    shared package the bookmarks package may import), then insert the
    `role_has_permissions` rows granting the four admin permissions to the
    `admin` role and the four `-own` permissions to the `student` role.
    Idempotent: running it twice changes nothing, the way `findOrCreate`
    does.
- `api-go/bookmarksnotes/seeders_test.go` — the tests below.

## Tests

Port the seeder behaviour: run the `bookmarksnotes:permissions` seeder (the
testing docs' seeding section, or call its run function inside
`tenancy.Run`), then assert the eight permission rows, the two role rows and
the eight `role_has_permissions` rows exist, and that running it twice
changes nothing.

The PHP package's API tests seed the permissions in `setUp` (every test file
calls `BookmarkPermissionSeeder`); the Go tests grant the permissions
directly via `permissions.GivePermission` in the setup helpers (the tags and
pages packages do the same). No API test needs to be ported here — the
handler tasks (100303, 100304) already ported all 45 test methods.

## Deviations to record (append to port/packages/bookmarks_notes/deviations.md)

- The seeder is registered as `bookmarksnotes:permissions` (the Go package
  name prefix); the PHP seeder is called from the root
  `PermissionsSeeder`. The Go application's seeder wiring calls the package
  seeders; the root seeder is not ported.
- The `student` role is created by the seeder (parity — the PHP seeder
  creates it with `findOrCreate`).