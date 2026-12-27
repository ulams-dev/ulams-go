needs: 101413
gate: port/gates/go.sh identity
mode: yolo
commit: feat(identity): port the SCIM token and audit admin handlers
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the `identity` package's SCIM token admin handlers and the audit admin
handlers. Read `port/LARAVEL-GO-NOTES.md` §3 (handlers) and §12 (compat
envelopes) first.

## Routes (from the inventory; same paths, verbs, middleware, permissions)

Admin group, middleware `auth:api`, `throttle:ulams-identity-admin`:

- GET `api/admin/identity/providers/{provider}/scim-tokens` —
  ScimTokenController@index. Permission `identity_scim_manage`.
- POST `api/admin/identity/providers/{provider}/scim-tokens` —
  ScimTokenController@store. Permission `identity_scim_manage`.
- DELETE `api/admin/identity/providers/{provider}/scim-tokens/{token}` —
  ScimTokenController@destroy. Permission `identity_scim_manage`.
- GET `api/admin/identity/audit` — AuditController@index. Permission
  `identity_audit_read`.
- GET `api/admin/identity/audit/verify` — AuditController@verify. Permission
  `identity_audit_read`.

Five routes across two controllers; the inventory groups them in one task
(noting the deviation from the four-route rule).

## PHP to read (line counts verified with `wc -l`)

- src/Http/Controllers/Admin/ScimTokenController.php (77)
- src/Http/Controllers/Admin/ScimTokenSpec.php (31) — the `@OA` shapes.
- src/Http/Controllers/Admin/AuditController.php (98)

About 206 lines. The SCIM token service is task 101409; the audit log is task
101402.

## JSON shapes

- scim-tokens: the token list (id, name, the token value on create, the
  expiry, the revoked flag); match the auth ApiTokenResource/
  ApiTokenCreatedResource shapes.
- audit: the audit rows (actor, action, subject, data, ip, created_at, hash)
  and the verify result `{ok, checked, broken_id, reason}`.

Match the PHP field names exactly (read the controllers and the spec).

## What to build

- api-go/identity/handlers_scim_token_admin.go and
  api-go/identity/handlers_audit_admin.go: the five handlers as
  `func(r *web.Request) *web.Response`; the permission checks via
  permissions.Require (identity_scim_manage, identity_audit_read); the
  responses through the compat envelopes. Register the routes in
  api-go/identity/routes.go with the middleware and throttle the inventory
  names.

## Tests

Go feature tests (package identity_test) covering the main behaviour: creating,
listing and revoking a SCIM token (max two active, the 365-day cap), the audit
list and the audit verify. Plus the two-tenant isolation test — a SCIM token
and the audit rows of tenant a are invisible to tenant b. The full 1:1 port of
tests/Feature/ScimDiscoveryAndAuthTest.php and AuditLogTest.php happens in
tasks 101427 and 101429; this task covers these routes' main behaviour.

## Deviations to record

- Five routes in one task (two controllers), noted as a deviation from the
  four-route rule.