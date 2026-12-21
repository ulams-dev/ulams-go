needs: 101003
gate: port/gates/go.sh core
mode: yolo
commit: feat(core): port the global middleware and the core config
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the global HTTP middleware the core provider applies to every request
and the `ulams.core` config.

## Middleware (from the inventory)

The provider applies to every request: `RequestId` (prepend),
`EnforceTrustedOrigin` (prepend), `SetTimezoneForUserMiddleware` (push),
`ProtectJsonResponses` (push), and `Idempotency` attached to every route on
`RouteMatched` (UlamsServiceProvider line 65).
`SetTimezoneForUserMiddleware` skips `up` and `metrics`.

## PHP to read (line counts verified with `wc -l`)

- `api/packages/core/src/Http/Middleware/RequestId.php` (41)
- `api/packages/core/src/Http/Middleware/EnforceTrustedOrigin.php` (119)
- `api/packages/core/src/Http/Middleware/SetTimezoneForUserMiddleware.php` (29)
- `api/packages/core/src/Http/Middleware/ProtectJsonResponses.php` (32)
- `api/packages/core/src/Http/Middleware/Idempotency.php` (118)
- `api/packages/core/src/config.php` (76)
- `api/packages/core/tests/Features/EnforceTrustedOriginTest.php` (122)
- `api/packages/core/tests/Features/IdempotencyTest.php` (134)
- `api/packages/core/tests/Features/RequestIdTest.php` (26)
- `api/packages/core/tests/Features/ProtectJsonResponsesTest.php` (28)

About 725 lines in total.

## The config keys (ulams.core, from the inventory)

- `ignore_migrations` (bool, default false) — skip loading package migrations.
- `security.origin_check` (env `ORIGIN_CHECK`, default true).
- `security.admin_url` (env `ADMIN_URL`).
- `security.trusted_origins` (env `TRUSTED_ORIGINS`, comma list).
- `security.trust_localhost_outside_production` (true).
- `security.origin_exempt` (fixed list of route patterns: csp-report, scorm
  track, liascript, cmi5 fetch, trax xapi, lti endpoints, saml acs/slo,
  payment callbacks/webhooks).
- `csp.retention_days` (env `CSP_REPORT_RETENTION_DAYS`, default 30).
- `metrics.allowed_cidrs` (env `METRICS_ALLOWED_CIDRS`, default loopback and
  private ranges), `metrics.token` (env `METRICS_TOKEN`), `metrics.queues`
  (env `METRICS_QUEUES`, default `default,broadcast,video,builder,queue-long-job`).

`EnforceTrustedOrigin` reads `config('ulams_uploads.content_origin') ?:
config('scorm.content_origin')` — config reads only, no package imports.

## Go files to create

- `api-go/core/middleware.go` — the five middleware. The Go kernel's global
  middleware list: read `port/LARAVEL-GO-NOTES.md` section 2 and how
  `api-go/tenancy` installs its `Identify` middleware (`m.Global.Append`);
  the PHP prepend/push order maps to the global list order.
- `api-go/core/config.go` — the `ulams.core` config defaults (the framework's
  config package; read notes section 8 "Config and environment").
- The Idempotency store: the PHP uses `Cache` (get/put/lock); the Go uses the
  framework's cache and `cache.Lock` (notes section 8), on the tenant-scoped
  cache (`tenancy.Cache`) so a key never replays across tenants; record it.
- The `RouteMatched` listener (provider line 65) has no Go counterpart:
  Idempotency attaches at route registration as global middleware; record it.

## Tests

Port `EnforceTrustedOriginTest` (11 methods: the origin allow/deny matrix,
content origin, the localhost rule, Sec-Fetch-Site, `Origin: null`, the
exemptions, the switch-off), `IdempotencyTest` (8: replay, mismatch,
per-user/route scoping, the 409 concurrency, non-stored statuses, key limits,
upload content hashing), `RequestIdTest` (2: echo a valid id, replace an
invalid one with a ULID) and `ProtectJsonResponsesTest` (2: CORP/nosniff on
JSON, files keep their policy). Plus a two-tenant check: the idempotency
store is tenant-scoped — a replayed key on tenant b does not see tenant a's
stored response.

## Deviations to record (append to port/packages/core/deviations.md)

- The `RouteMatched` listener → registration-time attachment.
- The middleware order mapping (PHP prepend/push → the Go global list).
- The idempotency store on the tenant-scoped cache.
- Any config key whose Go counterpart differs (record the Go key names).