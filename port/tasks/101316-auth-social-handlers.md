needs: 101315
gate: port/gates/go.sh auth
mode: yolo
commit: feat(auth): port the social login handlers
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the `auth` package's social login handlers. Read
`port/LARAVEL-GO-NOTES.md` §3 (handlers) and §12 (compat envelopes) first.
The inventory's route table names the routes.

## Routes (from the inventory)

- GET `api/auth/social/{provider}` — AuthApiController@socialRedirect,
  throttle:ulams-social-login, public. Redirects to the provider.
- GET `api/auth/social/{provider}/callback` — AuthApiController@socialCallback,
  throttle:ulams-social-login, public. Handles the provider callback.
- POST `api/auth/social/exchange` — AuthApiController@socialExchange,
  throttle:ulams-social-exchange, public. Redeems the one-time code.
- POST `api/auth/social/complete/{token}` — AuthApiController@completeSocialData,
  public. Completes a pre-user's missing data.

## PHP to read (line counts verified with `wc -l`)

- Http/Controllers/AuthApiController.php (205) — read only the method ranges
  of socialRedirect, socialCallback, socialExchange and completeSocialData.
- Http/Requests/SocialAuthRequest.php (28), SocialCallbackRequest.php (21),
  SocialExchangeRequest.php (17), CompleteSocialDataRequest.php (22)

About 295 lines in total. The social account service and the socialite client
are tasks 101308 and 101315; the hand-off service is task 101307; the wiring
is task 101312.

## What to build

- `api-go/auth/handlers_social.go`: the four handlers as
  `func(r *web.Request) *web.Response`; the input structs
  (SocialAuthRequest, SocialCallbackRequest, SocialExchangeRequest,
  CompleteSocialDataRequest) with `Rules()`; the redirect responses (the
  framework's redirect or the compat envelope with the return URL); the
  responses through the compat envelopes with the PHP messages and status
  codes. Register the routes in `api-go/auth/routes.go` with the throttle
  limiters.

## Go files to create or change

- api-go/auth/handlers_social.go, api-go/auth/routes.go (append)
- port/packages/auth/deviations.md — append

## Tests

Go feature tests covering the main behaviour: the redirect (a valid provider,
an unknown provider), the callback (a new user, an existing social account,
the pre-user flow, the trusted-domain rule, a provider error), the exchange
(the one-time code, the verifier mismatch, the token when complete), the
complete (the pre-user data, the TokenExpiredException). Plus the two-tenant
isolation test — the social accounts, pre users and hand-off states of tenant
a are invisible to tenant b. The full 1:1 port of tests/API/SocialAuthApiTest.php
(657 lines, 43 methods) and tests/API/ReturnUrlValidationTest.php (244 lines,
12 methods) happens in task 101338.

## Deviations to record

- The redirect mechanism and the return-URL handling.
- The one-time code exchange shape.