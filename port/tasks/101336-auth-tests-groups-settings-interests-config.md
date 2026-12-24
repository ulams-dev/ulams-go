needs: 101335
gate: port/gates/go.sh auth
mode: yolo
commit: test(auth): port the group, settings, interests and config API tests
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the `auth` package's admin group, settings, interests and config API
tests 1:1. Read `port/LARAVEL-GO-NOTES.md` §10 first.

## PHP to read (line counts verified with `wc -l`)

- tests/API/Admin/UserGroupApiTest.php (550, 17 methods) — group CRUD,
  tree, members, permissions.
- tests/API/Admin/UserSettingsApiTest.php (167, 4 methods) — admin settings
  patch/put.
- tests/API/Admin/UserInterestsApiTest.php (134, 4 methods) — admin interest
  add/remove/update.
- tests/API/Admin/ConfigApiTest.php (235, 1 method) — the admin config
  endpoint interaction with the auth settings.

About 1090 lines in total. The handlers are tasks 101330-101332 and
101323-101324; the test base is task 101335.

## What to build

- `api-go/auth/tests_admin_groups_test.go`: the 1:1 port of UserGroupApiTest
  — all 17 methods: group create/update/delete, the tree, the member
  add/remove, the permission gates.
- `api-go/auth/tests_admin_settings_interests_test.go`: the 1:1 ports of
  UserSettingsApiTest (4 methods) and UserInterestsApiTest (4 methods).
- `api-go/auth/tests_admin_config_test.go`: the 1:1 port of ConfigApiTest.
  The inventory notes this file has 1 test method by count but 235 lines and
  its exact coverage was not read — read it carefully and port every
  assertion, not just one method.

## Tests

Every test method of the four files ported, with the same assertions. Record
divergences in `port/packages/auth/deviations.md`. Keep the two-tenant
isolation coverage for the group and settings endpoints.

## Deviations to record

- Any divergent assertion and the ConfigApiTest coverage note.