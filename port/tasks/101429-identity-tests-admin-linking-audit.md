needs: 101428
gate: port/gates/go.sh identity
mode: yolo
commit: test(identity): port the provider admin, isolation, account linking and audit tests
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the `identity` package's provider admin, tenant isolation, account
linking, audit log and SsoRefusedException tests. Use the harness from task
101422.

## PHP to read (line counts verified with `wc -l`)

- tests/Feature/ProviderAdminApiTest.php (227, 14 methods)
- tests/Feature/IsolationTest.php (198, 12 methods)
- tests/Feature/AccountLinkingTest.php (252, 18 methods)
- tests/Feature/AuditLogTest.php (134, 7 methods)
- tests/Unit/SsoRefusedExceptionQwenTest.php (54, 5 methods)

About 865 lines. The provider admin handlers are tasks 101412-101413; the
account resolver is task 101406; the audit log is task 101402.

## What to port

- ProviderAdminApiTest (14) — admin provider CRUD: secret write-only/encrypted,
  slug fixed, validation, max providers, http issuer guard, enable checks,
  audit of changes, audit list/verify, no secret in logs. Go:
  api-go/identity/provider_admin_api_test.go.
- IsolationTest (12) — tenant isolation: 401/403 on admin endpoints, permission
  separation, cross-tenant ids, host-bound states/codes, SAML host isolation.
  Go: api-go/identity/isolation_test.go.
- AccountLinkingTest (18) — e-mail linking rules: trust, domain, verified
  address, privileged accounts, claim drops password/tokens, inactive/deleted
  refusal, JIT, name cleaning, default roles, audit of refusals. Go:
  api-go/identity/account_linking_test.go.
- AuditLogTest (7) — audit chain verifies, unknown actions refused,
  edited/removed/truncated rows break the chain, DB triggers refuse UPDATE/
  DELETE, hash independent of key order. Go: api-go/identity/audit_log_test.go.
- SsoRefusedExceptionQwenTest (5) — the SsoRefusedException constructor. Go:
  api-go/identity/sso_refused_exception_test.go.

## Tests

The files above. The IsolationTest is the package-wide two-tenant isolation
test. The AuditLogTest exercises the PostgreSQL triggers, so it runs on the
PostgreSQL test database.

## Deviations to record

- The audit trigger tests (UPDATE/DELETE refusal) run only on PostgreSQL.