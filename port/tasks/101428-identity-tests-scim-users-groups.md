needs: 101427
gate: port/gates/go.sh identity
mode: yolo
commit: test(identity): port the SCIM users and groups tests
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the `identity` package's SCIM users and groups feature tests — the two
largest SCIM test files. Use the harness from task 101422.

## PHP to read (line counts verified with `wc -l`)

- tests/Feature/ScimUsersTest.php (639, 38 methods)
- tests/Feature/ScimGroupsTest.php (367, 20 methods)

About 1006 lines. The provisioners are task 101409; the SCIM users handlers are
tasks 101417-101418; the SCIM groups handlers are tasks 101419-101420.

## What to port

- ScimUsersTest (38) — SCIM users: create, default role, e-mail fallback,
  active=false (Entra string), uniqueness, adoption rules, invalid bodies, size
  limits, get/conditional-get, visibility, pagination, filters,
  attributes/excludedAttributes, search, PUT, If-Match, PATCH (Entra quirks,
  pathless, remove), deactivation revokes sessions/tokens, delete/anonymise,
  admins protected, enterprise attributes, manager, sign-in with/without
  provisioning. Go: api-go/identity/scim_users_test.go.
- ScimGroupsTest (20) — SCIM groups: create, display name uniqueness, members,
  visibility, search, PUT/PATCH, If-Match, failing patch, delete keeps people,
  deprovision leaves groups, role mapping (grant/revoke/rename/resync/admin
  never mapped). Go: api-go/identity/scim_groups_test.go.

## Tests

The files above. All IdP HTTP is faked in memory by the harness, so no test
needs an external service. The tests that need servers or streams use timeouts.

## Deviations to record

- The enterprise-attribute tests use the contracts.ModelFields fake until the
  model-fields package is ported.