needs: 101336
gate: port/gates/go.sh auth
mode: yolo
commit: test(auth): port the auth and profile API tests
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the `auth` package's public auth and profile API tests 1:1. Read
`port/LARAVEL-GO-NOTES.md` §10 first.

## PHP to read (line counts verified with `wc -l`)

- tests/API/AuthApiTest.php (768, 26 methods) — register, login, logout,
  refresh, password forgot/reset, e-mail verification, registerable groups.
- tests/API/ProfileApiTest.php (499, 26 methods) — profile me/update/
  auth-data/password/interests/settings/avatar/delete plus the deletion
  flow (uses `travel()` and `UploadedFile::fake()`).

About 1270 lines in total. The handlers are tasks 101313-101318 and
101325-101327; the test base is task 101335.

## What to build

- `api-go/auth/tests_auth_test.go`: the 1:1 port of AuthApiTest — all 26
  methods: the registration flow (including the registerable-group enrolment
  and the pre-user confirmation), login/logout, the token refresh, the
  password forgot/reset flows, the e-mail verification, the rate limits.
- `api-go/auth/tests_profile_test.go`: the 1:1 port of ProfileApiTest — all
  26 methods: me, update, auth-data, password change, interests, settings,
  the avatar upload (the Go upload fake for `UploadedFile::fake()`), and the
  self-deletion flow with the clock helper for `travel()` (the token
  revocation and the anonymisation after the deletion window).

## Tests

Every test method of the two files ported with the same assertions. Record
divergences in `port/packages/auth/deviations.md`. Keep the two-tenant
isolation coverage for the profile endpoints.

## Deviations to record

- The `travel()`/clock translation and the upload fake translation; any
  divergent assertion.