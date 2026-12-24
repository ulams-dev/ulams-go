needs: 101337
gate: port/gates/go.sh auth
mode: yolo
commit: test(auth): port the social auth and return URL tests
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the `auth` package's social login and return-URL tests 1:1. Read
`port/LARAVEL-GO-NOTES.md` §10 first.

## PHP to read (line counts verified with `wc -l`)

- tests/API/SocialAuthApiTest.php (657, 43 methods) — the social login
  redirect/callback/exchange/complete flows, the trusted-domain linking and
  the pre-user flow (Mockery-mocked SocialiteManager, `travel()`).
- tests/API/ReturnUrlValidationTest.php (244, 12 methods) — the return-URL
  allow-list on all redirect logins.

About 900 lines in total. The handlers are tasks 101316 and 101338's
service/handler tasks 101307-101308 and 101315; the test base is task
101335.

## What to build

- `api-go/auth/tests_social_test.go`: the 1:1 port of SocialAuthApiTest —
  all 43 methods against the Go Socialite-interface fake (the Go counterpart
  of the Mockery SocialiteManager mock): the redirect, the callback with the
  one-time-code hand-off, the exchange and complete flows, the trusted-domain
  account linking, the pre-user flow, the token expiry via the clock helper.
- `api-go/auth/tests_return_url_test.go`: the 1:1 port of
  ReturnUrlValidationTest — all 12 methods: the allow-list acceptance and
  rejection on every redirect login entry point.

## Tests

Every test method of the two files ported with the same assertions. Record
divergences in `port/packages/auth/deviations.md`. Keep the two-tenant
isolation coverage for the social accounts.

## Deviations to record

- The Mockery-to-Go-fake translation for Socialite and any divergent
  assertion.