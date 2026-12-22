needs: 101114
gate: port/gates/go.sh tenancy
mode: yolo
commit: feat(tenancy): port the platform tenant read endpoints
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the read side of the platform API: the route group skeleton, the
`EnsurePlatformApi` middleware, the `platform_admin` authorization, the
throttle and the three tenant read endpoints.

## Already ported — do not recreate

- The `tenants`, `tenant_derivations` models and the registry: tasks
  101101, 000030.
- The compat envelopes (`compat.OK`/`compat.Error`), `passport.Auth` and
  `permissions.Require`: tasks 000090, 000070, 000080.
- The `Identify` middleware and host resolution: task 000030 (the platform
  host check is its counterpart — reuse `isPlatformHost` or the registry).

## PHP to read (line counts verified with `wc -l`)

- `api/packages/tenancy/src/routes.php` (31)
- `api/packages/tenancy/src/Http/Middleware/EnsurePlatformApi.php` (25)
- `api/packages/tenancy/src/Http/Requests/PlatformRequest.php` (21)
- `api/packages/tenancy/src/Http/Requests/ListPlatformRequest.php` (8)
- `api/packages/tenancy/src/Http/Resources/TenantResource.php` (37)
- `api/packages/tenancy/src/Http/Controllers/PlatformTenantController.php`
  (151) — ONLY the `index`, `show` and `derived` methods
- `api/packages/tenancy/src/UlamsTenancyServiceProvider.php` (127) — ONLY
  the `throttle:ulams-platform` registration in `boot()` (line ~104)

About 263 lines in total.

## Routes (from the inventory)

Platform group: prefix `api/platform` (the Go API group already adds `/api`,
so `Prefix("platform")`), middleware `[EnsurePlatformApi, passport.Auth,
throttle ulams-platform]`:

| Method | Path | Handler | Permission |
|---|---|---|---|
| GET | api/platform/tenants | index | platform_admin |
| GET | api/platform/tenants/{slug} (slug `[a-z0-9]{2,30}`) | show | platform_admin |
| GET | api/platform/tenants/{slug}/derived | derived | platform_admin |

`EnsurePlatformApi` answers 404 BEFORE auth unless
`ulams_tenancy.platform_api` (`TENANCY_PLATFORM_API`, default false) is true
and the request is on a platform host. `throttle:ulams-platform` = 60
requests/minute per authenticated user id or IP — implement with the
framework's `rate.Attempt`/`middleware.ThrottlePerMinute` keyed on the user
id or the IP; record the shape you chose. The permission is
`platform_admin` (`permissions.Require("platform_admin")`; the PHP
`PlatformRequest::authorize` requires a logged-in user holding
`Ulams\Auth\Enums\AuthPermissionsEnum::PLATFORM_ADMIN` — the auth package is
not ported, the name is a constant).

## JSON shape

`TenantResource` (read the PHP file): the tenant fields WITHOUT the secrets
(encrypted columns and `env_overrides` hidden) plus `env_override_keys` (the
keys of the overrides, not the values). Match the PHP field names exactly;
the response is a struct shaped in the handler (the skill: no resource
layer). The `derived` endpoint answers the tenant's derived children
(`tenant_derivations` rows, ACTIVE status) — read the PHP method for the
exact shape.

## Go files to create or change

- `api-go/tenancy/middleware_platform.go` — the `EnsurePlatformApi`
  middleware (404 `{"success": false, "message": ...}` — read the PHP for
  the body)
- `api-go/tenancy/routes.go` — the platform group skeleton (prefix +
  middleware chain; the write endpoints and templates come in tasks
  101116–101117)
- `api-go/tenancy/handlers_platform.go` — Index, Show, Derived and the
  tenant response struct
- `api-go/tenancy/package.go` or `tenancy.go` — register the routes and the
  throttle in `Register` (idempotent)
- `api-go/tenancy/platform_tenants_test.go`

## Tests

Go feature tests over HTTP on the platform host (`client.GetJSON` etc. with
the platform host, or `apiRequest` with the host set): the list (all
tenants, no secrets, `env_override_keys`), show (one tenant, 404 for an
unknown slug), derived (the ACTIVE children). The platform analogue of the
two-tenant isolation test: the same requests on a TENANT host answer 404
(EnsurePlatformApi), and with `TENANCY_PLATFORM_API` unset the platform
routes answer 404 even on the platform host. A 401 without a token and a
403 without `platform_admin`. Every test uses a timeout.

## Deviations to record (append to port/packages/tenancy/deviations.md)

- The throttle implementation (user id or IP key, 60/min).
- The 404 body of EnsurePlatformApi if it differs from the PHP.
- The Swagger operationIds (the port has no OpenAPI layer yet) — record them
  under "Not yet ported" once per package (PlatformTenantSwagger).