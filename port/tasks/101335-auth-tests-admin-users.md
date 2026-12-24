needs: 101334
gate: port/gates/go.sh auth
mode: yolo
commit: test(auth): port the admin user API tests 1:1
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the `auth` package's admin user API tests 1:1 and put the shared test
base in place. Read `port/LARAVEL-GO-NOTES.md` §10 first.

## PHP to read (line counts verified with `wc -l`)

- tests/TestCase.php (51) — the package test base: seeds
  AuthPermissionSeeder, registers the Passport/Categories/ModelFields
  providers, sets `passport.client_uuids = true`, trusted origins.
- tests/Models/Client.php (11) — the Passport client model override (string
  id).
- tests/API/Admin/UserApiTest.php (1374, 37 methods) — admin user CRUD,
  filters, avatar, settings and interests endpoints.

About 1440 lines in total. The handlers are tasks 101319-101322; the
permission seeder and policies are task 101309.

## What to build

- The shared Go test base for the auth package (if the handler tasks left
  gaps): the auth test harness that seeds the auth permissions, configures
  the Passport-equivalent client settings (string ids, trusted origins) and
  provides the event/notification/upload fakes the core test base already
  offers. Keep it in the api-go auth test support file the handler tasks
  started.
- `api-go/auth/tests_admin_users_test.go`: the 1:1 port of UserApiTest —
  every one of the 37 test methods gets a Go test with the same name
  (Go-idiomatic suffix aside) and the same assertions: create, update,
  delete, the list filters, the avatar upload, the settings and interests
  endpoints, the permission gates.

## Tests

All 37 UserApiTest methods ported. Where a method cannot be ported 1:1
(e.g. an uploaded-file fake detail), record the deviation in
`port/packages/auth/deviations.md` instead of silently dropping it. Keep
the two-tenant isolation coverage.

## Deviations to record

- Any test method that diverges, and the test-base differences (Mockery
  mocks vs Go fakes, `travel()` vs the Go clock helper).