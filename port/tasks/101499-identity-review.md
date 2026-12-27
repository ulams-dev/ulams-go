needs: 101401 101402 101403 101404 101405 101406 101407 101408 101409 101410 101411 101412 101413 101414 101415 101416 101417 101418 101419 101420 101421 101422 101423 101424 101425 101426 101427 101428 101429
gate: port/gates/go.sh && port/gates/file.sh port/packages/identity/review.md REVIEW-COMPLETE
mode: yolo
commit: chore(identity): complete the identity package review
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Review the whole `identity` package port against the PHP source and the
inventory. This is the last task of the package.

## What to check

- Every route in the inventory's route table exists in
  api-go/identity/routes.go with the same path, verb, middleware, throttle and
  permission; the `config('ulams_identity.enabled')` guard skips the public
  sign-in and SCIM groups.
- Every table and column in the inventory's Models section exists in the
  migrations, with the right casts, hidden fields, unique constraints and the
  PostgreSQL audit triggers.
- Every service in the inventory's Services section has a Go counterpart with
  the same behaviour; the durable/in-process classification in
  port/packages/identity/deviations.md is complete (no queued jobs;
  AccountConfirmed and SamlMetadataNeedsAttention synchronous; the two
  scheduled commands).
- The third-party library choices are recorded in port/DEPENDENCIES.md
  (golang-jwt/jwt/v5 for OIDC; the SAML library or the in-house stdlib
  implementation) with their licences.
- The contracts usage is correct: contracts.ModelFields for the enterprise
  attributes; the app/auth import exception row in port/CONTRACTS.md.
- The import boundary: every api-go/identity source file imports only the
  allowed set (the framework, the standard library, app/compat, app/tenancy,
  app/passport, app/permissions, app/contracts, app/core, app/models, app/auth
  per the exception) and nothing else from api-go.
- The test coverage: every PHPUnit test file in the inventory's Tests table has
  a Go counterpart; the two-tenant isolation tests (IsolationTest,
  ScimIsolationTest) pass.

## What to write

- port/packages/identity/review.md — the review report. List every gap, every
  deviation and every parity note. End with the line `REVIEW-COMPLETE` when
  the package is ported and the gate passes.
- Fix the small gaps yourself (about 150 lines); for larger gaps, write a
  follow-up task file `port/tasks/10149Na-identity-<slug>.md` (N is the first
  free digit) and reference it from the review.

## Gate

`port/gates/go.sh && port/gates/file.sh port/packages/identity/review.md REVIEW-COMPLETE`
must exit 0.