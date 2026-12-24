needs: 101305
gate: port/gates/go.sh auth
mode: yolo
commit: feat(auth): port the personal access token and device authorization services
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the `auth` package's two token services: PersonalAccessTokenService (the
scoped CLI/agent tokens, ADR 0074) and DeviceAuthorizationService (the RFC 8628
device login, ADR 0075). Read `port/LARAVEL-GO-NOTES.md` §4 (transactions) and
§8 (rate limiting) first. The inventory's "Services" section describes each
method.

## PHP to read (line counts verified with `wc -l`)

- Services/PersonalAccessTokenService.php (132),
  Services/Contracts/PersonalAccessTokenServiceContract.php (44)
- Services/DeviceAuthorizationService.php (224),
  Services/Contracts/DeviceAuthorizationServiceContract.php (43)

About 445 lines in total. The TokenScopes vocabulary, TokenContext, IssuedToken
and the models are tasks 101305 and 101301; `passport.Issue` is task 000070.

## What to build

- `api-go/auth/personal_access_token_service.go`: issue(user, name, scopes,
  expiresInDays, kind, agentName, createdVia, rateLimitPerMinute,
  callerScopes, resourceIds) IssuedToken — validate scopes via TokenScopes,
  kind/createdVia, the lifetime (1..365 days, 30 on platform hosts), no scope
  escalation vs the caller, the max `ulams_auth.max_tokens_per_user` (50)
  active tokens; in a DB transaction create the Passport token (set
  `passport.PersonalAccessTokensExpireIn` to the requested lifetime before
  calling `passport.Issue`, the way the passport package documents) + the
  api_token_meta row; the secret is prefixed `ulams_pat_`. listFor,
  paginateAll, find, revoke (sets the Passport token revoked), setRateLimit.
- `api-go/auth/device_authorization_service.go`: start(clientName, scopes,
  agentName, ip, userAgent) — a pending device authorization, returns
  device_code + user_code; findPendingByUserCode (normalise case/dash);
  approve(authorization, approver, scopes, expiresInDays) — mint a scoped
  token for the approver with approved ∩ requested scopes, store it encrypted
  in the row; deny; poll(deviceCode) — one RFC 8628 token poll (pending →
  authorization_pending-style error; approved → return the access token once,
  clear the encrypted column, status consumed); prune() — revoke
  approved-but-uncollected tokens, expire stale rows, delete old rows, return
  {revoked, deleted}.

## Go files to create or change

- api-go/auth/personal_access_token_service.go,
  api-go/auth/device_authorization_service.go
- port/packages/auth/deviations.md — append

## Tests

Go tests (package auth_test), direct service calls: issue a scoped token (the
secret prefix, the meta row, the scope validation, the escalation rejection,
the max-tokens limit, the lifetime clamp); list/revoke/update/rate-limit; the
device flow start → poll (pending) → approve → poll (consumed, the token
returned once) → deny; prune revokes/expires/deletes. The two-tenant check —
the tokens and device authorizations of tenant a are invisible to tenant b.
The PHPUnit tests of these services are ported with the handler and test tasks
(101336).

## Deviations to record

- The Passport token expiry is set through the passport package's
  PersonalAccessTokensExpireIn variable (a process-wide variable — note the
  concurrency implication and how the port serialises or scopes it).
- The device authorization's encrypted access token uses crypt.Encrypted.