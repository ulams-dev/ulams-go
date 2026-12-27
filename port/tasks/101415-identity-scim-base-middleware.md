needs: 101414
gate: port/gates/go.sh identity
mode: yolo
commit: feat(identity): port the SCIM controller base and the ScimAuthenticate middleware
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the `identity` package's SCIM controller base and the ScimAuthenticate
middleware. This is infrastructure with no routes of its own; it gets its own
task. Read `port/LARAVEL-GO-NOTES.md` §3 (handlers, middleware) first.

## PHP to read (line counts verified with `wc -l`)

- src/Http/Controllers/Scim/ScimController.php (258)
- src/Http/Middleware/ScimAuthenticate.php (61)

About 319 lines. The SCIM error type and mappers are task 101407; the audit
log is task 101402.

## What to build

- api-go/identity/scim_controller.go: the SCIM controller base — the shared
  request handling (body size limit `scim.max_body_bytes`, the SCIM error
  rendering as `application/scim+json`, the pagination and filter helpers, the
  base URL derivation).
- api-go/identity/middleware_scim_authenticate.go: the ScimAuthenticate
  middleware — accepts only a Passport token of kind `scim` bound to one
  provider (found via `identity_providers.scim_user_id`), answers failures in
  the SCIM error format with `Content-Type: application/scim+json`, and
  rate-limits per token (`ulams_identity.scim.rate_limit` per minute). Sets the
  request attribute `ulams.scim.provider`.

## Contracts

The middleware resolves the token through the auth package's TokenContext
(app/auth import exception) and checks the token kind `scim`. No new contracts
interface.

## Tests

Go tests (package identity_test) covering the middleware: a SCIM token of the
right kind and provider passes and sets the provider attribute; a wrong token
kind, a revoked token, a token of another provider and a missing credential are
refused in the SCIM error format with the 401 challenge. The feature tests
(ScimDiscoveryAndAuthTest, ScimIsolationTest) are ported in task 101427.

## Deviations to record

- The per-token rate limit uses the framework rate limiter keyed by the token,
  matching the PHP `ulams_identity.scim.rate_limit`.
- The SCIM error responses use `application/scim+json`, not the compat
  envelope.