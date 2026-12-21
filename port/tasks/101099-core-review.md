needs: 101001 101002 101003 101004 101005 101006 101007
gate: port/gates/go.sh && port/gates/file.sh port/packages/core/review.md REVIEW-COMPLETE
mode: yolo
commit: docs(core): review the core port against the inventory
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Review the `core` port: compare `api-go/core/` with
`port/packages/core/inventory.md` route by route, list what is missing, and
write `port/packages/core/review.md`.

## What to check

- Every route the inventory names exists with the same path, verb, middleware
  and permission: GET `/api/core/packages` (auth:api), GET
  `/api/core/health-check` (public), POST `/api/csp-report` (throttle:60,1,
  public), GET `/api/admin/csp-reports` (auth:api + the admin role check),
  GET `/up` (the framework kernel answers it — the recorded decision).
- The tables: `users` carries every PHP column (first_name, last_name,
  email, phone, password, is_active, remember_token, password_reset_token,
  email_verified_at, path_avatar, gender, age, country, city, street,
  postcode, current_timezone, onboarding_completed); `user_settings` and
  `csp_reports` match their PHP migrations; the permission tables come from
  the permissions package.
- The JSON shapes: the csp report fields (id, directive, blocked_host,
  document_path, count, first_seen_at, last_seen_at), the health check
  (db_status, redis_status, cpu_usage, disk free/total/used/percentage), the
  packages map, the compat envelopes and their messages.
- The middleware: RequestId, EnforceTrustedOrigin (the origin matrix, the
  content origin, the exemptions, the switch-off), SetTimezoneForUser
  (saving current_timezone, skipping up and metrics), ProtectJsonResponses,
  Idempotency (replay, mismatch 409, tenant scoping) — and their order.
- The commands and schedule: `csp-reports:prune` (dailyAt 03:20, --days, the
  retention default 30), `ulams:heartbeat` (everyMinute, dispatching the
  durable QueueHeartbeatJob).
- The observability: MetricsRegistry, CoreMetrics, Heartbeat, PrometheusText,
  Propagation, ContextProcessor; the parked spatie health results.
- The morph registry: the alias rules, the user alias ("user"), the
  canonicalise-on-write and resolve-on-read behaviour.
- The BaseRepository: every method the inventory names, the criteria, the
  DTOs, the SchemaColumns memo.
- The contracts: the CONTRACTS.md exceptions row for `app/core`; the
  `contracts.Users` interface is untouched.
- The tests: every PHPUnit test method of the 21 test files (140 methods)
  has a Go counterpart or a recorded deviation; the two-tenant isolation
  tests cover the core endpoints.
- `port/packages/core/deviations.md` exists and records every deliberate
  difference in the format the skill describes (PHP / Go / Why), including
  the durable/in-process classification of QueueHeartbeatJob.

## What to write

`port/packages/core/review.md` (at least 20 lines): the route-by-route
comparison, the list of what is missing or divergent, and the confirmation
that deviations.md is complete. End the file with the line
`REVIEW-COMPLETE`.

Fix what the review finds inside `api-go/core/` (the gate builds, vets and
tests the package); record any remaining deliberate difference in
deviations.md. Do not change the PHP code.