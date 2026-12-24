needs: 101314
gate: port/gates/go.sh auth
mode: yolo
commit: feat(auth): port the socialite outbound HTTP client (infrastructure)
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the `auth` package's outbound social-login HTTP client — the Go
counterpart of the `laravel/socialite` driver calls
(`Socialite::driver('google'|'facebook')->stateless()->user()`). This is
infrastructure (an outbound HTTP client with its own test harness), so it is
its own task per the size rules. Read `port/LARAVEL-GO-NOTES.md` §8 (storage,
config) and the testing section (httpclienttest) first.

## PHP to read

The Socialite logic is in the vendor package, not in
`api/packages/auth`. Read only how the auth package uses it:

- Services/SocialAccountService.php (321) — the handleCallback method's
  `Socialite::driver($provider)->stateless()->user()` call and the provider
  user fields it reads (provider id, email, verified, name). Re-read the
  handleCallback range only (the service is task 101308).
- config.php (36) — the `services.google.*` / `services.facebook.*` keys
  (client_id, client_secret, redirect) and `ulams_auth.social_login`.

About 360 lines in total (the Socialite vendor itself is not read).

## Third-party dependency

laravel/socialite → name the Go candidate and record it in
`port/DEPENDENCIES.md` with its licence, or park the feature in
`port/packages/auth/deviations.md` if no maintained library is acceptable:

- `golang.org/x/oauth2` (BSD-3-Clause) for the OAuth2 authorization-code
  exchange, plus the standard library `net/http` for the provider user fetch
  (Google's userinfo endpoint, Facebook's graph API); or
- plain `net/http` for the whole flow if the code exchange is simple enough.

Decide, record the choice and the licence in port/DEPENDENCIES.md.

## What to build

- `api-go/auth/socialite_client.go`: the implementation of the socialite
  client interface (task 101308) — the authorization URL for a provider
  (google, facebook), the code→token exchange, and the provider user fetch
  returning the ProviderUser struct (provider id, email, verified, name). The
  client reads the `services.google.*` / `services.facebook.*` config. It uses
  the context's HTTP client (the framework's, so the tests can fake it with
  httpclienttest) — never a global client.

## Go files to create or change

- api-go/auth/socialite_client.go
- port/DEPENDENCIES.md — the oauth2 (or net/http) row
- port/packages/auth/deviations.md — append

## Tests

Go tests (package auth_test) with httpclienttest: the authorization URL for
google and facebook carries the right client_id, redirect and state; the code
exchange posts the right form and returns the token; the user fetch parses the
Google and Facebook responses into the ProviderUser (the verified email, the
provider id); a provider error surfaces as the LoginHandoffException or the
service error. The two-tenant check — the socialite config and the hand-off
states of tenant a are invisible to tenant b.

## Deviations to record

- The Go socialite library choice and its licence.
- Any difference between the Go provider user fetch and the Socialite one.