needs: 101411
gate: port/gates/go.sh identity
mode: yolo
commit: feat(identity): port the provider admin handlers — index, store, show, update
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the first four of the `identity` package's admin provider handlers. Read
`port/LARAVEL-GO-NOTES.md` §3 (handlers) and §12 (compat envelopes) first;
copy `api-go/example/` and the `api-go/settings/` handler patterns.

## Routes (from the inventory; same paths, verbs, middleware, permissions)

Admin group, middleware `auth:api`, `throttle:ulams-identity-admin` (per
user), permission `identity_provider_manage` checked inside the controller
(`$request->user()->can(...)`, AccessDeniedHttpException on failure):

- GET `api/admin/identity/providers` — ProviderController@index. The provider
  list.
- POST `api/admin/identity/providers` — ProviderController@store. Creates a
  provider (OIDC or SAML).
- GET `api/admin/identity/providers/{provider}` — ProviderController@show. One
  provider.
- PUT `api/admin/identity/providers/{provider}` — ProviderController@update.
  Updates a provider.

## PHP to read (line counts verified with `wc -l`)

- src/Http/Controllers/Admin/ProviderController.php (375) — read the index,
  store, show and update actions and their `@OA` blocks.

About 375 lines (the whole controller; this task ports four of its seven
actions). The provider service is task 101405; the SAML core is task 101404.

## JSON shapes

- The provider representation: id, slug, name, protocol, enabled, email_domains,
  trust_email, jit_enabled, default_role, the oidc/saml config, the secret
  hint (the secret itself is write-only and hidden), the SCIM user id, the
  timestamps. Match the PHP field names exactly (read the controller and its
  `@OA` blocks).

## What to build

- api-go/identity/handlers_provider_admin.go: the four handlers as
  `func(r *web.Request) *web.Response`; the permission check via
  permissions.Require (identity_provider_manage); the input structs with
  `Rules()` validation; the responses through the compat envelopes. Register
  the routes in api-go/identity/routes.go with the middleware and throttle the
  inventory names.

## Tests

Go feature tests (package identity_test) covering the main behaviour: the
provider list, creating an OIDC and a SAML provider, showing one, updating one,
the secret write-only/encrypted, the slug fixed, the validation errors, the
max-providers limit, and the permission denial. Plus the two-tenant isolation
test — a provider created in tenant a is invisible to tenant b, and tenant b's
admin token does not work on tenant a. The full 1:1 port of
tests/Feature/ProviderAdminApiTest.php happens in task 101429; this task
covers these routes' main behaviour.

## Deviations to record

- The permission is checked inside the controller (no Laravel policies), mapped
  to permissions.Require.