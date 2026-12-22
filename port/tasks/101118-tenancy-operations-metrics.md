needs: 101117 101099
gate: port/gates/go.sh tenancy
mode: yolo
commit: feat(tenancy): port the platform operation and metrics endpoints
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the platform operations API (the two pollable operation endpoints),
the `GET /metrics` endpoint with its host/CIDR/token gate and the tenant
Prometheus gauges.

## Already ported — do not recreate

- The route group skeleton, `EnsurePlatformApi`, the throttle and the
  `platform_admin` gate: task 101115.
- The operations model and the operation resource shape: tasks 101101,
  101116.
- The core observability stack: task 101006 — `core.NewMetricsRegistry`,
  `MetricsFrom(ctx)`, `core.Gauge`, `core.MetricQueues(ctx)` (the
  `CoreMetrics::queues()` counterpart), `core.RenderPrometheusText`; the
  core package installs the registry and notes that GET /metrics is the
  tenancy package's route, not yet ported (`api-go/core/package.go` ~line
  109).
- `RejectUnknownHost`: task 000030 (deviations 1–3). Verify the parity
  against `src/Http/Middleware/RejectUnknownHost.php` (63) and record it; no
  new code unless the verification finds a gap.

## PHP to read (line counts verified with `wc -l`)

- `api/packages/tenancy/src/Http/Controllers/PlatformOperationController.php` (31)
- `api/packages/tenancy/src/Http/Controllers/MetricsController.php` (52)
- `api/packages/tenancy/src/Observability/TenantMetrics.php` (49)
- `api/packages/tenancy/src/Http/Middleware/RejectUnknownHost.php` (63) — parity check only

About 195 lines in total.

## Routes (from the inventory)

| Method | Path | Handler | Notes |
|---|---|---|---|
| GET | api/platform/operations | index | 'Tenant operations' |
| GET | api/platform/operations/{id} (id `[0-9a-z]{26}`) | show | 'Tenant operation' |
| GET | metrics | MetricsController | no auth; platform host AND (client IP in `ulams.core.metrics.allowed_cidrs` OR `Authorization: Bearer <METRICS_TOKEN>`); requests carrying CF-Connecting-IP/X-Forwarded-For must use the token; everyone else gets a plain-text 404 |

The metrics gate reads `ulams.core.metrics.token` /
`ulams.core.metrics.allowed_cidrs` (env `METRICS_TOKEN`,
`METRICS_ALLOWED_CIDRS`). The CIDR check: PHP uses Symfony IpUtils; Go uses
the standard `net` package (parse the CIDRs, match the client IP) — record
it. The plain-text 404 is `text/plain`, not the JSON envelope.

## TenantMetrics

- `api-go/tenancy/metrics.go` — the tenant gauges: `ulams_tenants` (count by
  status) and, with a Redis queue driver, `ulams_tenant_queue_size` per
  active tenant (llen + zcard of `queues:<name>`, `:delayed`, `:reserved`
  through a connection prefixed with the tenant's `redis_prefix`; the queue
  names from `core.MetricQueues(ctx)`). Register a "tenancy" collector with
  the core `MetricsRegistry` (`core.MetricsFrom(ctx).Register("tenancy",
  ...)`) — PHP registers it on the platform host only; in Go the single
  process registers it always and the /metrics route gates the host. Record
  the difference. The Redis reads use the framework's `redis` package
  (go-redis/v9, already in the tree); a deployment without Redis answers the
  tenant gauge only — record that.

## Go files to create or change

- `api-go/tenancy/handlers_operations.go` — Index, Show
- `api-go/tenancy/metrics.go` — the collector + the `GET /metrics` handler
  (a bare route, `Registrar.Bare`, no auth middleware) with the gate
- `api-go/tenancy/routes.go` — register the routes
- `api-go/tenancy/operations_test.go`, `api-go/tenancy/metrics_test.go`

## Tests

Go feature tests: the operations list and show (the id pattern, 404 for an
unknown id), the metrics gate (an allowed CIDR passes, the bearer token
passes, a forwarded header without the token is refused, an unknown host
gets the plain-text 404), the gauges render (`ulams_tenants` counts by
status; the queue gauge when the test Redis is configured, skipped with a
recorded reason when not). Every test uses a timeout.

## Deviations to record (append to port/packages/tenancy/deviations.md)

- The metrics collector is registered unconditionally; the route gates the
  host (the Go process serves all hosts).
- The CIDR check via the standard `net` package.
- The queue gauge without Redis.
- The RejectUnknownHost parity result.