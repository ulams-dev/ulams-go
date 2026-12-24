needs: 101332
gate: port/gates/go.sh auth
mode: yolo
commit: feat(auth): port the device login public handlers (code, token)
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the `auth` package's RFC 8628 device login public handlers (ADR 0075).
Read `port/LARAVEL-GO-NOTES.md` §3 and §12 first.

## Routes (from the inventory)

- POST `api/auth/device/code` — DeviceAuthController@code,
  throttle:ulams-device-code, public. Starts a device authorization, returns
  the device_code + user_code + verification URI.
- POST `api/auth/device/token` — DeviceAuthController@token,
  throttle:ulams-device-token, public. Polls for the token (the RFC 8628 token
  poll).

## PHP to read (line counts verified with `wc -l`)

- Http/Controllers/DeviceAuthController.php (123) — read only the code and
  token method ranges.
- Http/Requests/Device/DeviceCodeRequest.php (31), DeviceTokenRequest.php (24)
- Http/Controllers/Swagger/DeviceAuthSwagger.php (108)

About 290 lines in total. The DeviceAuthorizationService is task 101306; the
models are task 101301.

## JSON shapes

The device code response: the device_code, the user_code, the verification_uri,
the expires_in, the interval. The token response: the access token or the
authorization_pending / error. Match the PHP field names and the RFC 8628
shape.

## What to build

- `api-go/auth/handlers_device_public.go`: the two handlers as
  `func(r *web.Request) *web.Response`; the input structs with `Rules()`; the
  responses through the compat envelopes (the RFC 8628 error shape for
  authorization_pending). Register the routes in `api-go/auth/routes.go` with
  the throttle limiters.

## Go files to create or change

- api-go/auth/handlers_device_public.go, api-go/auth/routes.go (append)
- port/packages/auth/deviations.md — append

## Tests

Go feature tests: code (the device_code + user_code, the expiry), token
(pending → authorization_pending, approved → the token, denied → the error,
the expiry). Plus the two-tenant isolation test — the device authorizations of
tenant a are invisible to tenant b. The full 1:1 port of
tests/API/DeviceLoginApiTest.php (291 lines, 18 methods) happens in task
101339.

## Deviations to record

- The RFC 8628 error shape and the throttle limiters.