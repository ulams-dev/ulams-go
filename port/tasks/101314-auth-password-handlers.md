needs: 101313
gate: port/gates/go.sh auth
mode: yolo
commit: feat(auth): port the password and e-mail verification handlers
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the `auth` package's password reset and e-mail verification handlers.
Read `port/LARAVEL-GO-NOTES.md` §3 (handlers) and §12 (compat envelopes)
first. The inventory's route table names the routes.

## Routes (from the inventory)

- POST `api/auth/password/forgot` — AuthApiController@forgotPassword, guest
  only. Sends the reset e-mail (the ForgotPassword event → CreatePasswordResetToken).
- POST `api/auth/password/reset` — AuthApiController@resetPassword, public.
  Resets the password with the e-mail + token (AuthService.resetPassword).
- GET `api/auth/email/verify/{id}/{hash}` — AuthApiController@verifyEmail,
  public (a signed URL id/hash). Verifies the e-mail (AccountConfirmed).
- POST `api/auth/email/resend` — AuthApiController@resendEmailVerification,
  auth:api, throttle:6,1. Resends the verification e-mail.

## PHP to read (line counts verified with `wc -l`)

- Http/Controllers/AuthApiController.php (205) — read only the method ranges
  of forgotPassword, resetPassword, verifyEmail and
  resendEmailVerification.
- Http/Requests/ForgotPasswordRequest.php (31), ResetPasswordRequest.php (32),
  ResendVerificationEmailRequest.php (24)
- Http/Controllers/Swagger/AuthSwagger.php (334) — read only the four
  operations for the request/response shapes.

About 660 lines in total. The auth service is task 101303; the listeners
(the reset-token and verification mail) are task 101311; the wiring is task
101312.

## What to build

- `api-go/auth/handlers_password.go`: the four handlers as
  `func(r *web.Request) *web.Response`; the input structs
  (ForgotPasswordRequest, ResetPasswordRequest,
  ResendVerificationEmailRequest) with `Rules()`; the signed-URL verification
  (the framework's signed-route or a manual HMAC check — record which); the
  responses through the compat envelopes with the PHP messages and status
  codes. Register the routes in `api-go/auth/routes.go`.

## Go files to create or change

- api-go/auth/handlers_password.go, api-go/auth/routes.go (append)
- port/packages/auth/deviations.md — append

## Tests

Go feature tests covering the main behaviour: forgot (a valid e-mail queues
the reset mail — mailtest; an unknown e-mail still answers the same to equalise
timing), reset (a valid token resets, an expired/invalid token fails), verify
(a valid signed URL verifies, a bad signature fails), resend (the throttle and
the queued mail). Plus the two-tenant isolation test — the reset tokens and
verification states of tenant a are invisible to tenant b. The full 1:1 port
of tests/API/AuthApiTest.php happens in task 101337.

## Deviations to record

- The signed-URL mechanism for email/verify.
- The timing equalisation on forgot.