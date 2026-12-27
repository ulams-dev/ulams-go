needs: 101410
gate: port/gates/go.sh identity
mode: yolo
commit: feat(identity): port the SAML handlers — metadata, ACS, SLO, logout
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the `identity` package's SAML handlers. Read
`port/LARAVEL-GO-NOTES.md` §3 (handlers) and §12 (compat envelopes) first;
copy `api-go/example/` and the `api-go/settings/` handler patterns.

## Routes (from the inventory; same paths, verbs, middleware)

Public sign-in group, middleware `throttle:ulams-identity`, skipped when
`config('ulams_identity.enabled')` is false:

- GET `api/identity/saml/{slug}/metadata` — SamlController@metadata. The SP
  metadata document (application/xml).
- POST `api/identity/saml/{slug}/acs` — SamlController@acs. The assertion
  consumer service; the IdP posts here.
- GET,POST `api/identity/saml/{slug}/slo` — SamlController@slo. Single logout
  endpoint (IdP-initiated LogoutRequest or LogoutResponse).

Authenticated sign-out group, middleware `auth:api`, `throttle:ulams-identity`:

- POST `api/identity/saml/{slug}/logout` — SamlController@logout. Starts the
  SP-initiated single logout; needs the user's token.

`api/identity/saml/*/acs` and `*/slo` are listed in the core package's
`ulams.core.security.origin_exempt` so the IdP's cross-origin browser POST
passes the trusted-origin middleware.

## PHP to read (line counts verified with `wc -l`)

- src/Http/Controllers/SamlController.php (181)
- The `@OA` blocks in SamlController for the request/response shapes.

About 181 lines. The SAML core is task 101404; SamlLogout is task 101405; the
SSO login service is task 101406.

## JSON shapes

- metadata: the SP metadata document (XML, not a compat envelope).
- acs/slo/logout: the redirect URL or a one-time code; the logout answer is a
  signed LogoutResponse or a redirect.

Match the PHP field names exactly (read the controller).

## What to build

- api-go/identity/handlers_saml.go: the four handlers as
  `func(r *web.Request) *web.Response`; the metadata handler returns
  application/xml; the ACS/SLO/logout handlers return the redirect URL or a
  one-time code through the compat envelopes. Register the routes in
  api-go/identity/routes.go with the middleware and throttle the inventory
  names, and add the acs/slo paths to the origin_exempt config.

## Tests

Go feature tests (package identity_test) covering the main behaviour: the SP
metadata document, the ACS (a signed assertion creates a student and hands the
browser a one-time code), the SLO endpoint, and the logout. Plus the two-tenant
isolation test — a SAML provider and its sessions in tenant a are invisible to
tenant b, and the SAML host isolation holds. The full 1:1 port of
tests/Feature/SamlLoginTest.php and SamlStartAndMetadataTest.php happens in
task 101424; this task covers these routes' main behaviour.

## Deviations to record

- The metadata handler returns XML, not the compat envelope.
- The acs/slo origin exemption is a core config reference, not a route
  middleware change.