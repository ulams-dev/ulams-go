needs: 101116
gate: port/gates/go.sh tenancy
mode: yolo
commit: feat(tenancy): port the platform template endpoints
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the platform template API: the four template routes over the
`TenantTemplates` service.

## Already ported — do not recreate

- The route group skeleton, `EnsurePlatformApi`, the throttle and the
  `platform_admin` gate: task 101115.
- `TenantTemplates` (Find/Save/Delete) and the template model: tasks 101103,
  101101.
- The compat envelopes and the validation rules: tasks 000090, notes §3.

## PHP to read (line counts verified with `wc -l`)

- `api/packages/tenancy/src/Http/Controllers/PlatformTemplateController.php` (61)
- `api/packages/tenancy/src/Http/Requests/SavePlatformTemplateRequest.php` (31)
- `api/packages/tenancy/src/Http/Resources/TenantTemplateResource.php` (33)
- `api/packages/tenancy/src/Http/Controllers/Swagger/PlatformTemplateSwagger.php` (62) — reference only, for the operationIds

About 187 lines in total.

## Routes (from the inventory)

| Method | Path | Handler | Notes |
|---|---|---|---|
| GET | api/platform/templates | index | 'Tenant templates' |
| POST | api/platform/templates | store | 201 on create, 200 on update ('Tenant template created/updated') |
| GET | api/platform/templates/{slug} (slug `[a-z][a-z0-9-]{1,38}`) | show | 'Tenant template' |
| DELETE | api/platform/templates/{slug} | destroy | 'Tenant template removed' |

All behind the platform group middleware (EnsurePlatformApi, passport.Auth,
throttle) and `platform_admin`.

## JSON shape

`TenantTemplateResource` (read the PHP file): the template fields — id,
slug, name, theme, accent, demo, users, and the env override KEYS
(`env_overrides` is hidden/encrypted; the resource decides what it exposes —
match it exactly). The messages come from the inventory's translation list.

## Go files to create or change

- `api-go/tenancy/handlers_templates.go` — Index, Store, Show, Destroy and
  the template response struct; the input struct replaces
  `SavePlatformTemplateRequest` (json tags + `Rules()`)
- `api-go/tenancy/routes.go` — register the four routes in the platform
  group
- `api-go/tenancy/platform_templates_test.go`

## Tests

Go feature tests: the CRUD cycle (create 201, update 200, list, show,
delete), the invalid-template refusals (422), the settings never exposed
(the encrypted env_overrides absent from every response), the slug pattern
refusals, and the platform analogue of the isolation test (tenant-host
requests answer 404). Every test uses a timeout.

## Deviations to record (append to port/packages/tenancy/deviations.md)

- The Swagger operationIds of PlatformTemplateSwagger under "Not yet
  ported" (once per package — check whether task 101115 already recorded
  them; if so, extend that entry).