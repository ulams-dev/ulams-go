needs: 101004
gate: port/gates/go.sh core
mode: yolo
commit: feat(core): port the core controllers, services, routes, SafeHttp and EventStream
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the core HTTP layer: the four endpoints, their services, the routes, the
SSRF-guarded HTTP client and the SSE stream.

## Routes (from the inventory, `src/routes.php`)

| Method | Path | Handler | Middleware | Permission |
| --- | --- | --- | --- | --- |
| GET | `/api/core/packages` | CoreController@packages | `auth:api` | none beyond authentication |
| GET | `/api/core/health-check` | HealthCheckController@healthCheck | none (public) | none |
| POST | `/api/csp-report` | CspReportController@store | `throttle:60,1` (public) | none |
| GET | `/api/admin/csp-reports` | CspReportController@index | `auth:api` | `hasRole('admin')` (`CspReportListRequest::authorize`) |
| GET | `/up` | LivenessController | none | none; touches no DB/cache/storage |

`GET /up` is already answered by the framework kernel before the handler
pipeline (`port/packages/tenancy/deviations.md` #6): verify `/up` answers 200
without touching the database, do not register a second route, and record the
decision. The `api` guard is `passport.Auth`; the admin role check uses
`permissions.HasRole` (the permissions package) — route middleware or a
handler check, matching the PHP order (the FormRequest's authorize runs
before its rules).

## PHP to read (line counts verified with `wc -l`)

- `api/packages/core/src/Http/Controllers/CoreController.php` (76)
- `api/packages/core/src/Http/Controllers/CspReportController.php` (51)
- `api/packages/core/src/Http/Controllers/HealthCheckController.php` (19)
- `api/packages/core/src/Http/Controllers/LivenessController.php` (13)
- `api/packages/core/src/Http/Controllers/UlamsBaseController.php` (78)
- `api/packages/core/src/Http/Requests/CspReportListRequest.php` (22)
- `api/packages/core/src/Http/Resources/Status.php` (21)
- `api/packages/core/src/Http/Resources/CspReportResource.php` (22)
- `api/packages/core/src/routes.php` (23)
- `api/packages/core/src/Services/CspReportService.php` (136)
- `api/packages/core/src/Services/HealthCheckService.php` (66)
- `api/packages/core/src/Services/Contracts/CspReportServiceContract.php` (21)
- `api/packages/core/src/Services/Contracts/HealthCheckServiceContract.php` (8)
- `api/packages/core/src/Http/SafeHttp.php` (193)
- `api/packages/core/src/Http/UnsafeUrlException.php` (10)
- `api/packages/core/src/Http/Sse/EventStream.php` (110)
- `api/packages/core/tests/Features/CspReportTest.php` (177)
- `api/packages/core/tests/Api/HealthCheckTest.php` (37)
- `api/packages/core/tests/Api/CoreControllerTest.php` (48)
- `api/packages/core/tests/Http/SafeHttpTest.php` (160)
- `api/packages/core/tests/Features/EventStreamTest.php` (96)

About 1,387 lines in total.

## JSON shapes (from the inventory and the resources)

- CspReport rows (`CspReportResource`): `id`, `directive`, `blocked_host`,
  `document_path`, `count`, `first_seen_at`, `last_seen_at` (the two
  timestamps ISO-8601).
- The health check (`HealthCheckService::getHealthData`): `db_status`,
  `redis_status`, `cpu_usage`, `disk` (free/total/used/percentage of `/`);
  each part catches its own error and answers a message. The `Status`
  resource wraps a value as `{"status": ...}`.
- The packages list (`CoreController::packages`): a map of package name →
  version (`sendResponse` envelope). PHP lists the composer `ulams/*`
  packages plus the vendored `packages/versions.json` manifest; the Go
  counterpart enumerates the registered packages — read the test for the
  exact expected shape.
- The envelopes (`UlamsBaseController`): `sendResponse`, `sendError`,
  `sendSuccess`, `sendResponseForResource` (201 when the model was recently
  created, the paginator meta envelope), `sendResponseWithMeta` — the compat
  package already provides them (`compat.OK`, `compat.Error`,
  `compat.Paginated`); read UlamsBaseController to match the messages.
- The CSP collector answers the recorded count; read the controller for the
  exact message and the `__('CSP reports retrieved successfully')` key (no
  translation entry exists, the key is the message).

## Services

- `CspReportService`: `record` (parses both CSP wire formats —
  `application/csp-report` and Reporting-API batches — normalises up to
  `MAX_PER_REQUEST` (20) violations, aggregates per unique row with
  insert-or-ignore plus increment inside a transaction, returns the recorded
  count), `list` (newest-first, per_page clamped 1..100, default 25),
  `prune` (deletes rows whose last_seen_at is older than N days).
- `HealthCheckService`: `getHealthData`. The redis probe: use the framework's
  cache/redis connection if one is configured, otherwise answer the message
  the PHP answers on failure; record what the Go health check answers.

## SafeHttp and EventStream

- `SafeHttp`: the SSRF guard — https-only, public-address pinning (the
  CURLOPT_RESOLVE counterpart: a custom `DialContext` that pins the resolved
  addresses), the redirect host lock, the byte cap; throws
  `UnsafeUrlException` or a caller-supplied exception type. Go stdlib
  `net/http`; no new dependency. `SafeHttpTest` uses a resolver closure (no
  network) — port it with `httptest` and the pinning hook.
- `EventStream`: the append-only SSE loop — the marker short-circuit, the
  `Last-Event-ID` resume, the ping every 10 s, the max-seconds cap. Read the
  framework docs for the streamed responses; `EventStreamTest` covers the
  headers, the preamble/ids, the resume, the final row and the time cap.

## Go files to create

- `api-go/core/handlers.go` — the handlers and their input structs
  (the CspReportListRequest rules).
- `api-go/core/service.go` — CspReportService and HealthCheckService.
- `api-go/core/routes.go` — the route registration; `package.go` Register
  adds `app.API(routes)`.
- `api-go/core/safehttp.go`, `api-go/core/sse.go`.
- Tests: `handlers_test.go`, `service_test.go`, `safehttp_test.go`,
  `sse_test.go`, `isolation_test.go`.

## Tests

Port `CspReportTest` (12: both wire formats, aggregation, truncation, the
20-violation cap, the content-type/size checks, the throttle, the origin
exemption, the admin-only list, prune), `HealthCheckTest` (1),
`CoreControllerTest` (2: the packages endpoint; the timezone middleware
saving `current_timezone` — the middleware is task 101004), `SafeHttpTest`
(10) and `EventStreamTest` (5). Plus the two-tenant isolation test for the
endpoints: a csp_report stored on tenant a is invisible to tenant b (the
admin list is empty on b), and the health-check and packages answers are
per-tenant.

## Deviations to record (append to port/packages/core/deviations.md)

- The Swagger annotations (`HealthCheckSwagger.php` 48,
  `CspReportControllerSwagger.php` 69) are not ported: the port has no
  OpenAPI layer yet (the tags precedent). Record the operationIds
  (`core.packages.get`, the csp-report and health-check operations) for a
  future OpenAPI task.
- `UlamsBaseController` is replaced by the compat envelopes; the parity is
  verified by the compat tests and the handler tests here.
- `LivenessController` is replaced by the framework's `/up`.
- Guzzle → `net/http` (no new dependency).
- The redis probe's Go counterpart.