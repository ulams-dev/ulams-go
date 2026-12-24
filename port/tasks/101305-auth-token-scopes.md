needs: 101304
gate: port/gates/go.sh auth
mode: yolo
commit: feat(auth): port the token scope vocabulary, the scope data, the token context and usage
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the `auth` package's scoped-token infrastructure: the TokenScopes
vocabulary, the route→scope data, the TokenContext resolver, the TokenUsage
counters, the IssuedToken value object and the EnforceKey rate-limiter key.
Read `port/LARAVEL-GO-NOTES.md` §8 (rate limiting, config) first. The
inventory's "Support classes" section describes each class.

## PHP to read (line counts verified with `wc -l`)

- Support/TokenScopes.php (191), Support/TokenContext.php (56),
  Support/TokenUsage.php (80), Support/IssuedToken.php (17),
  Support/EnforceKey.php (12)
- resources/token-scopes.php (268) — DATA, not logic: ~150
  `[pattern, area, options?]` entries mapping route patterns to scope areas
  (courses, users, enrolments, settings, events, certificates, commerce,
  reports, lti, builder, living-course, learner, tokens, webhooks, platform,
  identity, scim + the pseudo-areas public/none); first match wins, unmapped
  routes are denied for scoped tokens.
- tests/Unit/EnforceKeyMicroTest.php (72), tests/Unit/IssuedTokenQwenTest.php
  (49)

About 685 lines in total. The Passport token issuing is `api-go/passport`
(task 000070); the api_token_meta / api_token_usage_daily models are task
101301.

## What to build

- `api-go/auth/token_scopes.go`: TokenScopes — the scope vocabulary
  (`<area>:read|write`, `*`), the presets (read-only, author, admin, learner,
  ci), normalize, allows, covers, hasPlatformScope, isPlatformHost (config
  `ulams_tenancy.platform_hosts`), maxDays (365/30), requirement(uri, method)
  against the scope data (first match wins; GET/HEAD/OPTIONS = read unless the
  entry says otherwise), passportScopes, auditsReads (users, reports).
- `api-go/auth/token_scopes_data.go`: GENERATED — do not type it by hand.
  Write a small script (a PHP one-liner that dumps
  api/packages/auth/resources/token-scopes.php as JSON, then a Go generator,
  or a direct emitter) that turns the ~150 entries into a Go table; commit the
  generated file and note the generator in the task's deviations. The
  `ulams:tokens:export-scopes` command (task 101309) regenerates the JSON for
  the CLI from this data.
- `api-go/auth/token_context.go`: TokenContext — resolve the scoped token
  behind a request from the Passport access token + the api_token_meta row;
  cache it in a request attribute (the framework request-attribute pattern).
- `api-go/auth/token_usage.go`: TokenUsage — record(tokenId, status,
  rateLimited) daily counters (upsert with a race fallback) and summary(meta,
  days) (max 90 days) including the rate-limit window from the
  `ulams-token:<id>` limiter.
- `api-go/auth/issued_token.go`: IssuedToken — the value object (secret, the
  Passport token, the ApiTokenMeta row).
- `api-go/auth/enforce_key.go`: EnforceKey — the rate-limiter key
  `ulams-token:<tokenId>`.

## Go files to create or change

- api-go/auth/token_scopes.go, api-go/auth/token_scopes_data.go (generated),
  api-go/auth/token_context.go, api-go/auth/token_usage.go,
  api-go/auth/issued_token.go, api-go/auth/enforce_key.go
- port/packages/auth/deviations.md — append (the generator, the scope data)

## Tests

Port tests/Unit/EnforceKeyMicroTest.php (72, 6 methods) and
tests/Unit/IssuedTokenQwenTest.php (49, 3 methods) as Go tests. Add: the
TokenScopes normalize/allows/covers/requirement behaviour against the scope
data (a few representative routes per area, the first-match-wins rule, the
unmapped-route denial, the platform-host rule, the max-days rule); the
TokenUsage counters upsert and the summary window. The two-tenant check — the
usage counters of tenant a are invisible to tenant b.

## Deviations to record

- The scope data is generated from resources/token-scopes.php by a script, not
  typed; name the script.
- The framework has no request-attribute cache; TokenContext caches however
  the framework allows (record).