needs: 101401
gate: port/gates/go.sh identity
mode: yolo
commit: feat(identity): port the audit log, the package exceptions, PKCE and the Users support
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the `identity` package's hash-chained audit log, its three exception
types, the PKCE support class and the Users support helper. Read
`port/LARAVEL-GO-NOTES.md` §7 (durable vs in-process) first.

## PHP to read (line counts verified with `wc -l`)

- src/Services/IdentityAuditLog.php (152)
- src/Exceptions/OidcException.php (37), SamlException.php (50),
  SsoRefusedException.php (23)
- src/Support/Pkce.php (23), src/Support/Users.php (30)

About 315 lines in total. The models are task 101401.

## What to build

- `IdentityAuditLog` → api-go/identity/audit.go: `record(action, context)`
  appends one hash-chained row inside a transaction and locks the head row
  (`identity_audit_head`, lockForUpdate); `verify()` recomputes the chain and
  compares the head; `hashOf(prev, row)` is sha256 of prev_hash + canonical
  JSON of the row fields. Constants ACTIONS (26 action codes) and ACTORS
  (user, scim, hris, system, idp). `record` validates the action against
  ACTIONS.
- The three exceptions → api-go/identity/exceptions.go: OidcException (19
  reason constants, discovery_failed … subject_mismatch), SamlException (30
  reason constants, too_large … certificate_weak), SsoRefusedException (reason
  link_required/email_required/email_unverified/account_unavailable/
  signup_disabled + detail). Each carries a `reason` code and maps to an HTTP
  status in the handlers.
- `Pkce` → api-go/identity/pkce.go: `verifier()`, `challenge(string)`,
  `base64Url(string)` (RFC 7636 S256).
- `Users` → api-go/identity/users.go: `model()` (the configured
  auth.providers.users.model, default the auth User), `withTrashed()`,
  `find(id)`.

## Durable or in-process

All of this is in-process (fast DB writes and pure functions); nothing is
queued. Record the classification in port/packages/identity/deviations.md.

## Contracts

No new contracts interface. `Users.find` reads the auth User model directly
(the app/auth import exception from task 101401).

## Tests

Port tests/Unit/PkceTest.php (2) and tests/Unit/OidcExceptionQwenTest.php (3)
and tests/Unit/SsoRefusedExceptionQwenTest.php (5) — the unit tests of what
this task builds. Plus an audit-chain test: record several rows, verify the
chain, and confirm an edited row breaks it (the trigger-level refusal is
covered in task 101429).

## Deviations to record

- The audit head row is locked with the database row lock (lockForUpdate),
  matching the PHP; note the PostgreSQL trigger dependency.