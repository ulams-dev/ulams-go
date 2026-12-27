needs: 101409
gate: port/gates/go.sh identity
mode: yolo
commit: feat(identity): port the SSO handlers — providers, start, callback, exchange
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the `identity` package's public sign-in handlers. Read
`port/LARAVEL-GO-NOTES.md` §3 (handlers) and §12 (compat envelopes) first;
copy `api-go/example/` and the `api-go/settings/` handler patterns. The
inventory's route table and "Routes" section name the routes and JSON shapes.

## Routes (from the inventory; same paths, verbs, middleware)

Public sign-in group, middleware `throttle:ulams-identity` (per IP), skipped
when `config('ulams_identity.enabled')` is false:

- GET `api/identity/providers` — SsoController@providers. The login page's
  provider list: both protocols on the page, no secrets.
- GET `api/identity/sso/{slug}/start` — SsoController@start. Starts the OIDC
  or SAML sign-in, returns the redirect URL (or a one-time code for SAML).
- GET `api/identity/oidc/{slug}/callback` — SsoController@callback. Finishes
  the OIDC callback, returns the browser URL.
- POST `api/identity/sso/exchange` — SsoController@exchange. Redeems the
  one-time code for a Passport token; returns the login token.

## PHP to read (line counts verified with `wc -l`)

- src/Http/Controllers/SsoController.php (134)
- The `@OA` blocks in SsoController for the request/response shapes.

About 134 lines. The SSO login service is task 101406; the exceptions are
task 101402.

## JSON shapes

- providers: the list of enabled providers (slug, name, protocol), no secrets.
- start/callback: the redirect URL or a one-time code.
- exchange: the login token (the auth LoginResource shape: the access token,
  its expiry, the user).

Match the PHP field names exactly (read the controller and the auth
LoginResource).

## What to build

- api-go/identity/handlers_sso.go: the four handlers as
  `func(r *web.Request) *web.Response`; the responses through the compat
  envelopes (compat.OK / compat.Error) with the PHP messages and status codes.
  The SsoRefusedException reasons map to the PHP error messages ("Unknown
  sign-in provider.", "The login attempt is invalid or has expired. Start
  again.", "The login code is invalid or has expired. Start again.", "Login
  successful"). Register the routes in api-go/identity/routes.go with the
  middleware and throttle the inventory names.

## Tests

Go feature tests (package identity_test) covering the main behaviour: the
provider list, the OIDC start (PKCE, state, nonce), the callback, the code
exchange, and the refusals (unknown provider, expired state). Plus the
two-tenant isolation test — a provider and a login state created in tenant a
are invisible to tenant b, and tenant b's code does not work on tenant a. The
full 1:1 port of tests/Feature/OidcLoginTest.php happens in task 101423; this
task covers these routes' main behaviour.

## Deviations to record

- The English sentence keys render as-is (the package has no translations
  directory).
- The `identity.http_handler` test seam is a SafeHttp fake.