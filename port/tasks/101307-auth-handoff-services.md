needs: 101306
gate: port/gates/go.sh auth
mode: yolo
commit: feat(auth): port the login hand-off service, the return-url policy and the auth exceptions
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the `auth` package's login hand-off service, the return-URL policy, the
small repositories and the package's exceptions. Read
`port/LARAVEL-GO-NOTES.md` §8 (config, crypt) first. The inventory's "Services"
and "Support classes" sections describe the behaviour.

## PHP to read (line counts verified with `wc -l`)

- Services/LoginHandoffService.php (207)
- Repositories/PreUserRepository.php (33), Repositories/SocialAccountRepository.php (33)
- Repositories/Contracts/PreUserRepositoryContract.php (11),
  SocialAccountRepositoryContract.php (11)
- Support/ReturnUrlPolicy.php (44), Rules/AllowedReturnUrl.php (22)
- Exceptions/AuthException.php (9), DeletionTokenExpiredException.php (20),
  InvalidReturnUrlException.php (14), LoginHandoffException.php (23),
  OnboardingNotCompleted.php (13), TokenExpiredException.php (13),
  UserNotFoundException.php (15)
- tests/Unit/LoginHandoffExceptionQwenTest.php (53),
  tests/Unit/InvalidReturnUrlExceptionQwenTest.php (42)

About 460 lines in total. The login_handoff_states / login_handoff_codes /
pre_users / social_accounts models are task 101301; the core
EnforceTrustedOrigin middleware is task 101004.

## What to build

- `api-go/auth/login_handoff_service.go`: LoginHandoffService — startState
  (protocol, provider, host, returnTo, challenge, data) stores a state row
  (TTL 600 s) and returns an HMAC-signed `nonce.exp.signature` state string
  (the HMAC key derived from APP_KEY); consumeState verifies
  signature/expiry/provider/host and burns the row (LoginHandoffException
  reasons: malformed, bad_signature, expired, replayed, wrong_provider,
  wrong_host, unknown, bad_verifier); issueCode mints a one-time code (TTL
  60 s, payload encrypted); redeemCode is the PKCE-style single-use
  redemption; prune deletes states/codes expired more than a day ago. The
  constants STATE_TTL_SECONDS 600, CODE_TTL_SECONDS 60, the challenge/verifier
  patterns (RFC 7636 style). Use `crypt` for the encrypted payload and the
  HMAC (notes §8).
- `api-go/auth/pre_user_repository.go`, `api-go/auth/social_account_repository.go`:
  findByToken / findByProviderAndProviderId over `core.BaseRepository`.
- `api-go/auth/return_url_policy.go`: ReturnUrlPolicy — the origin allow-list
  via the core EnforceTrustedOrigin (app.frontend_url, admin_url, app_url,
  trusted_origins); rejects control chars/backslashes; default() =
  FRONTEND_URL + /authentication. `api-go/auth/rules.go` (append): the
  AllowedReturnUrl validation rule.
- `api-go/auth/errors.go`: the seven exceptions as Go error types carrying the
  status codes and messages the PHP ones render (UserNotFoundException 422,
  the others as the PHP handler renders them); map them to the compat error
  envelopes in the handlers.

## Go files to create or change

- api-go/auth/login_handoff_service.go, api-go/auth/pre_user_repository.go,
  api-go/auth/social_account_repository.go,
  api-go/auth/return_url_policy.go, api-go/auth/errors.go
- api-go/auth/rules.go (append AllowedReturnUrl)
- port/packages/auth/deviations.md — append

## Tests

Port tests/Unit/LoginHandoffExceptionQwenTest.php (53, 6 methods) and
tests/Unit/InvalidReturnUrlExceptionQwenTest.php (42, 5 methods) as Go tests.
Add: the hand-off state round-trip (start → consume, the signature/expiry/
replay/provider/host rejections), the code issue/redeem (single use, the
verifier mismatch), prune; the return-URL allow-list (an allowed origin, a
rejected one, control chars, the default). The two-tenant check — the hand-off
states of tenant a are invisible to tenant b.

## Deviations to record

- The exceptions become Go error types; their HTTP rendering is the handlers'
  job (compat envelopes).
- The HMAC key derivation from APP_KEY and the encrypted payload use the
  framework crypt package.