needs: 101415
gate: port/gates/go.sh identity
mode: yolo
commit: feat(identity): port the SCIM discovery handlers
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the `identity` package's SCIM discovery handlers. Read
`port/LARAVEL-GO-NOTES.md` §3 (handlers) first.

## Routes (from the inventory; same paths, verbs, middleware)

SCIM group, middleware `ScimAuthenticate`, `auth:api`, skipped when
`config('ulams_identity.enabled')` is false:

- GET `api/scim/v2/ServiceProviderConfig` — ScimDiscoveryController@config.
- GET `api/scim/v2/ResourceTypes` — ScimDiscoveryController@resourceTypes.
- GET `api/scim/v2/ResourceTypes/{id}` — ScimDiscoveryController@resourceType.
- GET `api/scim/v2/Schemas` — ScimDiscoveryController@schemas.
- GET `api/scim/v2/Schemas/{id}` — ScimDiscoveryController@schema (the id is a
  URN, so the route matches `.*`).

Five routes; all trivial discovery documents. This exceeds the four-route
rule; the inventory notes it as a deviation and keeps them in one task.

## PHP to read (line counts verified with `wc -l`)

- src/Http/Controllers/Scim/ScimDiscoveryController.php (61)
- src/Http/Controllers/Scim/ScimSpec.php (143) — the `@OA` shapes.

About 204 lines. The SCIM schemas and controller base are tasks 101407 and
101415.

## JSON shapes

- ServiceProviderConfig, ResourceTypes, ResourceTypes/{id}, Schemas,
  Schemas/{id}: the RFC 7643/7644 discovery documents built by the Schemas
  service. Match the PHP field names exactly (read the spec).

## What to build

- api-go/identity/handlers_scim_discovery.go: the five handlers as
  `func(r *web.Request) *web.Response`, returning the SCIM documents as
  `application/scim+json` through the SCIM controller base. Register the
  routes in api-go/identity/routes.go with the ScimAuthenticate and auth:api
  middleware.

## Tests

Go feature tests (package identity_test) covering the main behaviour: each
discovery document renders with the right URNs and links, and a request without
a SCIM token is refused in the SCIM error format. Plus the two-tenant isolation
test — the discovery documents of tenant a name tenant a's base URL. The full
1:1 port of tests/Feature/ScimDiscoveryAndAuthTest.php happens in task 101427;
this task covers these routes' main behaviour.

## Deviations to record

- Five routes in one task, noted as a deviation from the four-route rule.
- The Schemas/{id} route matches a URN (`.*`), not an id.