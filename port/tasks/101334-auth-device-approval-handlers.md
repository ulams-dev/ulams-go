needs: 101333
gate: port/gates/go.sh auth
mode: yolo
commit: feat(auth): port the device login approval handlers (show, approve, deny)
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the `auth` package's RFC 8628 device login approval handlers. Read
`port/LARAVEL-GO-NOTES.md` §3 and §12 first.

## Routes (from the inventory)

- GET `api/auth/device/requests/{user_code}` — DeviceAuthController@show,
  auth:api, throttle:ulams-device-approve, DeviceAuthorizationPolicy@view
  (isPending). Shows the pending device request.
- POST `api/auth/device/requests/{user_code}/approve` —
  DeviceAuthController@approve, auth:api, throttle:ulams-device-approve,
  DeviceAuthorizationPolicy@approve. Approves (mints a scoped token for the
  approver).
- POST `api/auth/device/requests/{user_code}/deny` — DeviceAuthController@deny,
  auth:api, throttle:ulams-device-approve, DeviceAuthorizationPolicy@deny.

## PHP to read (line counts verified with `wc -l`)

- Http/Controllers/DeviceAuthController.php (123) — read only the show,
  approve and deny method ranges.
- Http/Requests/Device/DeviceRequestInRouteRequest.php (31),
  ApproveDeviceRequestRequest.php (23), DenyDeviceRequestRequest.php (11),
  ShowDeviceRequestRequest.php (11)

About 230 lines in total. The DeviceAuthorizationService is task 101306; the
policies are task 101309.

## What to build

- `api-go/auth/handlers_device_approval.go`: the three handlers as
  `func(r *web.Request) *web.Response`; the input structs with `Rules()`; the
  policy checks (the isPending gate, the approve/deny permissions); the
  responses through the compat envelopes. Register the routes in
  `api-go/auth/routes.go` with the throttle limiter.

## Go files to create or change

- api-go/auth/handlers_device_approval.go, api-go/auth/routes.go (append)
- port/packages/auth/deviations.md — append

## Tests

Go feature tests: show (a pending request, a non-pending one is rejected),
approve (the token is minted for the approver, the approved scopes), deny (the
request is denied). Plus the two-tenant isolation test — the device requests of
tenant a are invisible to tenant b. The full 1:1 port of
tests/API/DeviceLoginApiTest.php happens in task 101339.

## Deviations to record

- The isPending gate and the approved-scopes intersection.