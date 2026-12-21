# Deviations: api-go/passport

Deliberate differences between the Go port (`api-go/passport/`) and the PHP
side (Laravel Passport v13, `laravel/passport` v13.9.0 in `api/`). Each entry
names the PHP behaviour, the Go behaviour, and why. Written for task
000060-auth-guarda (the data layer); later passport tasks append to this file.

## 1. The `users` table is the Laravel default schema, not the ulams schema

- **PHP** — the tenant databases' `users` table is created by
  `api/packages/core/database/migrations/2019_02_18_000001_ulams_create_users_table.php`
  (`first_name`, `last_name`, nullable `email`, `phone`, `is_active`,
  `password_reset_token`, profile columns, ...).
- **Go** — the scaffold's `users` table
  (`api-go/database/migrations/0001_01_01_000000_create_users_table.go`) is
  the Laravel default schema (`name`, `email`, `password`, `remember_token`),
  and `models.User` matches it. The passport package creates no second users
  model; the bearer-token guard (task 000060-auth-guardc) loads a user by id
  only.
- **Why** — the identity package ports the ulams users schema in a later task.
  Until then the passport data layer works against the scaffold schema; the
  oauth tables carry no foreign key to `users` in either codebase, so nothing
  else depends on the difference.

## 2. Client ids are generated as UUID v7, not v4

- **PHP** — Passport generates client ids with `Str::uuid()` (version 4) when
  it creates a client.
- **Go** — `passport.Client.ID` is a `uuid.UUID`; the framework generates a
  time-ordered version 7 UUID when the field is left zero on `model.Create`.
- **Why** — the framework's built-in key generation; the column type (`uuid`)
  and the stored format are unchanged, and version 7 keeps client ids
  time-ordered like the rest of the port's tables.

The entries below come with task 000070-auth-issue (issuance, revocation and
the password check).

## 3. The access token id is 80 hex characters, not the 40 the task text names

- **Task text** — "40 hex character id".
- **PHP** — `league/oauth2-server` v9.4.1's `AbstractGrant::issueAccessToken`
  sets the identifier with `generateUniqueIdentifier()`, whose default length
  is 40 bytes: `bin2hex(random_bytes(40))`, an 80-character hex string. The
  ulams test suite agrees (`ScopedTokensApiTest` uses an 80-character string
  as a well-formed but missing token id).
- **Go** — `passport.newTokenID` produces `bin2hex(random_bytes(40))`, 80 hex
  characters, matching PHP. The task text read `$length = 40` as the output
  length; the output is twice the byte count.
- **Why** — the PHP code is the reference; both lengths fit the `string(100)`
  id column and neither verifier inspects the length, so matching PHP costs
  nothing.

## 4. The token lifetime is a duration variable, not an absolute date

- **PHP** — `Passport::personalAccessTokensExpireIn($date)` takes an absolute
  `DateTime`, stores the `DateInterval` from now to it, and the grant adds
  that interval to a fresh "now" at issuance. The ulams application sets it
  before every issuance: five minutes for a login token (one month for
  remember-me) in `AuthService::createTokenForUser`, or the requested number
  of days in `PersonalAccessTokenService::issue`. The Passport default when
  nothing is set is one year (`DateInterval('P1Y')`).
- **Go** — `passport.PersonalAccessTokensExpireIn` is a `time.Duration`
  variable defaulting to one year; `Issue` computes `expires_at` and the JWT
  `exp` claim as `date.Now(ctx)` plus it. Callers set it before `Issue`, the
  way the PHP application sets the static.
- **Why** — a duration is the Go shape of the value PHP stores; the absolute
  date only ever served to derive the interval. One year is 365×24h rather
  than a calendar year, a difference of at most one day per year.

## 5. Issue stores the scopes it is given; Passport's scope filtering is not replicated

- **PHP** — the authorization server runs the scopes through
  `ScopeRepository::finalizeScopes`: `*` survives the personal_access grant,
  every scope must be registered with `Passport::hasScope` (the ulams
  provider registers `TokenScopes::passportScopes()`), and the client's own
  scope list narrows them further (always empty for the personal access
  client, so no narrowing happens in practice).
- **Go** — `passport.Issue` stores the scopes it receives as a JSON array and
  puts them in the JWT `scopes` claim unchanged.
- **Why** — the scope vocabulary and its validation live in the ulams auth
  package (`TokenScopes::normalize` runs before `createToken` in PHP); the
  later auth task ports that validation, so the passport package stays a
  faithful Passport layer rather than a second scope registry.

## 6. Issuance and revocation dispatch no events

- **PHP** — `AccessTokenRepository` dispatches `AccessTokenCreated` after the
  insert and `AccessTokenRevoked` after a revocation that changed a row.
- **Go** — `Issue`, `Revoke` and `RevokeAll` write the row only.
- **Why** — no Go listener consumes those events yet; the later auth task
  adds them if a ported listener needs them.

## 7. CheckPassword verifies bcrypt hashes only

- **PHP** — `Hash::check` verifies whatever hash driver the application
  configures; ulams configures the bcrypt driver (`config/hashing.php`), and
  `UserFactory` stores `Hash::make("secret")`, a `$2y$` bcrypt hash at ten
  rounds.
- **Go** — `passport.CheckPassword` delegates to the framework's `hash.Check`,
  which verifies `$2y$`, `$2a$` and `$2b$` bcrypt hashes (treating `$2y$` as
  `$2a$`, the same algorithm) and rejects anything else, including the
  argon2 drivers Laravel also offers and the legacy `$2x$` prefix.
- **Why** — the application configures bcrypt, and the framework's hash
  package is bcrypt-only; an argon2 hash would need a second implementation
  no ulams data carries.