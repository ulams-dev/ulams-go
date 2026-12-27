needs: 101426
gate: port/gates/go.sh identity
mode: yolo
commit: test(identity): port the SCIM discovery/auth, isolation, filter and patch tests
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the `identity` package's SCIM discovery/auth, SCIM isolation, filter
parser and PATCH applier tests. Use the harness from task 101422.

## PHP to read (line counts verified with `wc -l`)

- tests/Feature/ScimDiscoveryAndAuthTest.php (283, 16 methods)
- tests/Feature/ScimIsolationTest.php (149, 5 methods)
- tests/Unit/ScimFilterParserTest.php (139, 8 methods)
- tests/Unit/ScimPatchApplierTest.php (213, 18 methods)

About 784 lines. The SCIM base and middleware are task 101415; the discovery
handlers are task 101416; the filter/patch are task 101408.

## What to port

- ScimDiscoveryAndAuthTest (16) — SCIM discovery documents, error format, 401
  with challenge, token kind enforcement, cross-tenant tokens, revoked/deleted
  provider, per-token rate limit, admin token create/list/revoke, service user,
  max two active, 365-day cap, permissions. Go:
  api-go/identity/scim_discovery_auth_test.go.
- ScimIsolationTest (5) — every SCIM route exercised, no credential → no
  access, wrong token kind refused, a token reaches only its own provider's
  resources, service user hidden from the admin user list. Go:
  api-go/identity/scim_isolation_test.go.
- ScimFilterParserTest (8) — RFC 7644 filter grammar, precedence, parentheses,
  not, invalid filters, length/depth caps, fuzz. Go:
  api-go/identity/scim_filter_parser_test.go.
- ScimPatchApplierTest (18) — PATCH operations: replace, case-insensitive op,
  pathless, read-only keys, sub-attribute/value paths, remove, enterprise URN,
  members add/remove (Okta/Entra styles), ordering, malformed. Go:
  api-go/identity/scim_patch_applier_test.go.

## Tests

The files above. The ScimIsolationTest is the two-tenant isolation test for the
SCIM surface. All IdP HTTP is faked in memory by the harness.

## Deviations to record

- The per-token rate limit test uses the framework rate limiter; the timing is
  asserted with a tolerance.