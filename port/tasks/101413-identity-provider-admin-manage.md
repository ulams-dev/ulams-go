needs: 101412
gate: port/gates/go.sh identity
mode: yolo
commit: feat(identity): port the provider admin handlers — destroy, refresh metadata, rotate SP keys
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the remaining three of the `identity` package's admin provider handlers.
Read `port/LARAVEL-GO-NOTES.md` §3 (handlers) and §12 (compat envelopes)
first.

## Routes (from the inventory; same paths, verbs, middleware, permissions)

Admin group, middleware `auth:api`, `throttle:ulams-identity-admin`, permission
`identity_provider_manage` checked inside the controller:

- DELETE `api/admin/identity/providers/{provider}` — ProviderController@destroy.
  Deletes a provider (revokes SCIM tokens, links cascade).
- POST `api/admin/identity/providers/{provider}/metadata/refresh` —
  ProviderController@refreshMetadata. Re-fetches the IdP metadata and applies
  the refresh policy.
- POST `api/admin/identity/providers/{provider}/sp-keys/rotate` —
  ProviderController@rotateSpKeys. The two-step SP key rotation (`prepare`,
  `promote`).

## PHP to read (line counts verified with `wc -l`)

- src/Http/Controllers/Admin/ProviderController.php (375) — read the destroy,
  refreshMetadata and rotateSpKeys actions and their `@OA` blocks.

About 375 lines (the whole controller; this task ports three of its seven
actions). The provider service is task 101405.

## JSON shapes

- destroy: a confirmation envelope.
- refreshMetadata: `{status, added, removed, reason}`.
- rotateSpKeys: `{fingerprint, step}`.

Match the PHP field names exactly (read the controller and its `@OA` blocks).

## What to build

- api-go/identity/handlers_provider_admin.go (append): the three handlers as
  `func(r *web.Request) *web.Response`; the permission check via
  permissions.Require (identity_provider_manage); the responses through the
  compat envelopes. Register the routes in api-go/identity/routes.go with the
  middleware and throttle the inventory names.

## Tests

Go feature tests (package identity_test) covering the main behaviour: deleting
a provider, the metadata refresh policy (unchanged, new cert added, unpublished
cert removed while one stays, changed entity id needs an administrator), and
the SP key rotation prepare/promote. Plus the two-tenant isolation test — the
refresh and rotation of a provider in tenant a do not touch tenant b. The full
1:1 port of tests/Feature/SamlAdminApiTest.php and SamlMetadataRefreshTest.php
happens in task 101426; this task covers these routes' main behaviour.

## Deviations to record

- The refreshMetadata and rotateSpKeys actions dispatch SamlMetadataNeedsAttention
  (in-process); the event has no listener yet.