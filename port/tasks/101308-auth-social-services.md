needs: 101307
gate: port/gates/go.sh auth
mode: yolo
commit: feat(auth): port the social account service behind a socialite client interface
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the `auth` package's SocialAccountService. The outbound Socialite HTTP
call sits behind a small interface defined here; the real client is task
101313 (infrastructure), so this task's tests fake the interface. Read
`port/LARAVEL-GO-NOTES.md` §7 and §8 first. The inventory's "Services" section
describes the methods.

## PHP to read (line counts verified with `wc -l`)

- Services/SocialAccountService.php (321),
  Services/Contracts/SocialAccountServiceContract.php (39)
- Events/AccountRegistered.php (22) — the struct exists from task 101303.

About 380 lines in total. The LoginHandoffService, the repositories, the
ReturnUrlPolicy, the exceptions and the user/auth services are tasks 101307
and 101303; the models are task 101301.

## What to build

- `api-go/auth/socialite.go`: the socialite client interface — the outbound
  calls SocialAccountService needs from a provider: the authorization URL for
  a provider, the user fetch from a callback (provider id, email, verified,
  name) after exchanging the code. A small struct for the provider user
  (ProviderUser). The real Google/Facebook implementation is task 101313.
- `api-go/auth/social_account_service.go`: SocialAccountService —
  startLogin(provider, host, returnUrl, challenge) validates the return URL
  against the ReturnUrlPolicy and starts a hand-off state (protocol social);
  handleCallback(provider, state, host, providerError) consumes the state,
  calls the socialite client, finds or creates the user (the pre-user flow
  fills missing data), links the SocialAccount, fires AccountRegistered /
  AccountConfirmed, returns the return URL with a one-time code or error;
  exchange(code, verifier, host) redeems the one-time code (PKCE-style) and
  returns {complete, pre_user_token?, token?}, minting a Passport token
  (10-minute expiration constant) when complete; completeData(token, email,
  returnUrl) completes a pre-user's missing data (TokenExpiredException).
  Every function takes context.Context. The trusted-domain linking rule
  (config `ulams_auth.social_login.trusted_domains`) is honoured.

## Go files to create or change

- api-go/auth/socialite.go, api-go/auth/social_account_service.go
- port/packages/auth/deviations.md — append

## Tests

Go tests (package auth_test) with a fake socialite client: startLogin (the
state is started, a bad return URL is rejected), handleCallback (a new user is
created and linked, an existing social account is reused, the pre-user flow
fills missing data, the trusted-domain rule), exchange (the one-time code, the
verifier mismatch, the token minted when complete), completeData (the
TokenExpiredException). The two-tenant check — the social accounts and pre
users of tenant a are invisible to tenant b. The PHPUnit tests of this service
(tests/API/SocialAuthApiTest.php, 657 lines, 43 methods) are ported with the
social handler and test tasks (101314, 101336).

## Deviations to record

- The Socialite outbound HTTP is behind an interface (task 101313 implements
  it); the tests fake it.
- The 10-minute token expiration constant for the social exchange.