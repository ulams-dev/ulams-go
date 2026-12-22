needs: 101115
gate: port/gates/go.sh tenancy
mode: yolo
commit: feat(tenancy): port the platform tenant write endpoints
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the write side of the platform tenant API: create (202 + queued
operation), the env patch and the delete (confirm + queued operation), with
the conflict bodies and the operation resource.

## Already ported — do not recreate

- The route group skeleton, `EnsurePlatformApi`, the throttle and the
  `platform_admin` gate: task 101115.
- `TenantProvisioner`, `TenantLifecycle`, `TenantDerivations`, the jobs:
  tasks 101104, 101108.
- The operations model: task 101101. The compat envelopes: task 000090.

## PHP to read (line counts verified with `wc -l`)

- `api/packages/tenancy/src/Http/Controllers/PlatformTenantController.php`
  (151) — ONLY the `store`, `env` and `destroy` methods
- `api/packages/tenancy/src/Http/Requests/CreatePlatformTenantRequest.php` (34)
- `api/packages/tenancy/src/Http/Requests/SetPlatformTenantEnvRequest.php` (43)
- `api/packages/tenancy/src/Http/Requests/DeletePlatformTenantRequest.php` (18)
- `api/packages/tenancy/src/Http/Resources/TenantOperationResource.php` (34)

About 280 lines in total.

## Routes (from the inventory)

| Method | Path | Handler | Notes |
|---|---|---|---|
| POST | api/platform/tenants | store | 202 + operation + queued ProvisionTenantJob; conflict 409 `code: operation_in_progress` |
| PATCH | api/platform/tenants/{slug}/env | env | allow-listed inheritable keys |
| DELETE | api/platform/tenants/{slug} | destroy | `confirm` must equal the slug; derived children → 409 `code: has_derived_tenants`; 202 + queued DeleteTenantJob |

The 409 conflict bodies are raw
`response()->json(['success'=>false,'message','code','data'])` (the
inventory Unknowns) — read the controller for the exact bodies and match
them (`compat.Error` with the extra `code` key, or a hand-built body; record
the choice).

## JSON shape

`TenantOperationResource` (read the PHP file): the operation fields — id,
kind, tenant_slug, status, steps (the `{name,status,startedAt,finishedAt,
error}` list), input, error, requested_by, started_at, finished_at,
timestamps. Match the field names exactly. The store response carries the
operation (202) and the message 'Tenant creation queued'; the delete answers
'Tenant deletion queued'; the env patch 'Tenant settings updated' (the
inventory's translation list).

## Go files to create or change

- `api-go/tenancy/handlers_platform.go` — Store, Env, Destroy and the
  operation response struct (extend the task 101115 file)
- `api-go/tenancy/routes.go` — register the three routes in the platform
  group
- `api-go/tenancy/platform_tenant_write_test.go`

## Tests

Go feature tests: create queues the job and the operation (202,
`queuetest.AssertPushed`, the operation row queued), the validation
refusals (422), the conflict when an active operation exists (409 + code),
the resume path (a failed operation is replaced), the env patch (the
allow-list refuses unknown keys, the overrides are encrypted at rest), the
delete confirm (a wrong confirm is refused, derived children refuse with
409 + code unless --with-derived semantics apply — read the PHP), the
delete job queued (202), and running the job records the steps onto the
operation (`client.Attempt`). The platform analogue of the isolation test:
tenant-host requests answer 404. Every test uses a timeout.

## Deviations to record (append to port/packages/tenancy/deviations.md)

- The 409 conflict body shape (the extra `code` key) and how you render it.
- The job dispatch routing (long_job connection) if the test queue differs.