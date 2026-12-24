needs: 101309
gate: port/gates/go.sh auth
mode: yolo
commit: feat(auth): port the auth middleware (token scopes, agent audit, registration, token prefix)
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the `auth` package's middleware. Read `port/LARAVEL-GO-NOTES.md` §2
(middleware) and §7 (the RecordAgentAudit terminate hook is in-process) first.
The inventory's "Http\Middleware" section and the route table describe each.

## PHP to read (line counts verified with `wc -l`)

- Http/Middleware/EnforceTokenScopes.php (115), RecordAgentAudit.php (96),
  OnboardingCompleted.php (43), RegistrationEnabled.php (20),
  StripTokenPrefix.php (37)

About 310 lines in total. The TokenContext, TokenScopes, TokenUsage and the
EnforceKey are task 101305; the policies are task 101309; the config is task
101309.

## What to build

- `api-go/auth/middleware.go` (one file or one file per middleware):
  - StripTokenPrefix — global, prepended to the kernel: strips the `ulams_pat_`
    prefix from the Bearer token; converts an HTTP Basic password to a bearer
    on `api/reporting/odata*`. A `web.Middleware`.
  - EnforceTokenScopes — the scope/resource/rate-limit enforcement for scoped
    tokens, fail closed: resolves the TokenContext, checks the token's scopes
    against the route's required scope (TokenScopes.requirement), the resource
    limits and the per-token rate limit (the `ulams-token:<id>` limiter). A
    `web.Middleware`.
  - RecordAgentAudit — the terminate hook: writes the agent_audit_log row +
    the usage counters (TokenUsage.record) + the last-used touch. In-process
    (notes §7); it runs after the response. Use the framework's response-hook
    or middleware-after pattern; record how.
  - RegistrationEnabled — guest-only guard for register: the setting
    `ulams_auth.registration` must be `enabled` else 403. A `web.Middleware`.
  - OnboardingCompleted — currently unwired (commented out in the app kernel);
    port it but leave it unwired, and record the product decision (whether any
    Go route should enforce it).

## Go files to create or change

- api-go/auth/middleware.go (or middleware_scopes.go, middleware_audit.go, …)
- port/packages/auth/deviations.md — append

## Tests

Go tests (package auth_test): StripTokenPrefix strips the prefix and converts
Basic on the odata path; EnforceTokenScopes allows a covered scope, denies an
uncovered one (fail closed), enforces the resource limit and the per-token
rate limit; RecordAgentAudit writes the audit row + the usage counters after
the response; RegistrationEnabled answers 403 when the setting is disabled.
The two-tenant check — the audit rows and usage counters of tenant a are
invisible to tenant b.

## Deviations to record

- The middleware are web.Middleware; the global prepend and the per-route
  attachment happen in the provider wiring (task 101312).
- RecordAgentAudit is in-process (the PHP terminate hook); the framework's
  after-response mechanism is used.
- OnboardingCompleted stays unwired (the PHP kernel has it commented out).