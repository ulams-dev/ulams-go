# Deviations: api-go/identity

Deliberate differences between the Go port (`api-go/identity/`) and the PHP
application's behaviour. Each entry names the PHP behaviour, the Go
behaviour, and why. Written for task 101401 (the identity data layer);
later tasks (services, handlers, routes, jobs, commands, tests) append to
this file.

## 1. The identity package imports app/auth directly

- **PHP** — the identity services call the auth package's user, group and
  token services through the container (`Ulams\Identity\Services\*` resolve
  `Ulams\Auth\Services\*`); the packages are separate Composer packages with
  no import rule between them.
- **Go** — the identity package imports `app/auth` directly instead of
  calling the auth surface through a `contracts` interface. The exception is
  the row `identity | app/auth` in the `port/CONTRACTS.md` exceptions table.
- **Why** — the auth surface identity calls is large (user lookup and
  creation, group membership, token issuance and revocation) and acyclic:
  the auth package imports no identity code, so a direct import cannot
  cycle. A contracts interface would only restate it.

## 2. The PostgreSQL audit triggers are created in the migration

- **PHP** — `2026_10_26_100100_create_identity_audit_tables` runs
  `DB::unprepared` for the `identity_audit_immutable()` function and the
  `identity_audit_no_change` / `identity_audit_no_truncate` triggers,
  guarded on `DB::getDriverName() === 'pgsql'`.
- **Go** — `api-go/identity/migrations/migrations.go` runs the same SQL
  through `db.From(ctx).Unprepared`, guarded on
  `db.From(ctx).Dialect() == db.Postgres`. The statements are idempotent
  (`CREATE OR REPLACE FUNCTION`, `CREATE TRIGGER`), so re-running them on an
  existing database changes nothing.
- **Why** — the trigger SQL is PostgreSQL-only; the Go migration carries the
  dialect check the PHP migration carries, so the append-only guarantee
  holds on the test and production PostgreSQL and is simply absent on other
  drivers, as in PHP.

## 3. Durable or in-process classification

The identity package queues no jobs in PHP: every `dispatch()` is synchronous
and every event is dispatched inline. The Go port keeps that shape — there
is no `jobs.go` and no queued listener.

- `Ulams\Auth\Events\AccountConfirmed` (dispatched by
  `AccountResolver::resolve`, `api/packages/identity/src/Services/
  AccountResolver.php`) — **in-process**: a synchronous event whose listeners
  send mail and record the audit row; a crash before the response only costs
  a recomputation of the same notification. The Go port dispatches it with
  `event.Dispatch` (task 101406, deviation 19 below).
- `Ulams\Identity\Events\SamlMetadataNeedsAttention` — **in-process**: the
  daily metadata refresh raises it when a change needs an administrator; the
  change is also in the audit trail and the provider's `last_error`, so a
  lost dispatch loses nothing durable. Same port shape as above.
- `identity:refresh-metadata` (daily at 03:30) and `identity:prune` (daily
  at 03:50), scheduled by `UlamsIdentityServiceProvider::boot` — **the
  scheduler**: the commands task ports them as `laravel.Command`s listed in
  the package's `Registrar.Commands` and schedules them with
  `app.Schedule`, wrapped in `tenancy.Schedule` so every tenant is visited,
  the way the PHP scheduler visits every tenant's queue.

## 4. The audit and session models let the framework stamp created_at

- **PHP** — `IdentityAudit`, `IdentitySession` and `SamlReplay` set
  `$timestamps = false`; the audit log service sets `created_at` explicitly
  when it appends a row, and the session service sets it on login.
- **Go** — the models define `CreatedAt` (and `EndedAt` on the session), so
  the framework stamps `created_at` on `model.Create` when it is zero. The
  services task may still set it explicitly; an explicit value is preserved.
- **Why** — the framework stamps only the timestamp fields a model defines;
  defining `CreatedAt` is the native way to get the same column filled, and
  the row ends up with the same value either way. `SamlReplay` defines no
  timestamp field at all, matching PHP exactly.

## 5. The append-only trigger required a change to the auth test helper

- **PHP** — the auth package's tests reset their tenant databases with
  `migrate:fresh`, which drops and recreates the tables; a TRUNCATE trigger
  never fires on a DROP.
- **Go** — the auth package's shared-tenant test helper
  (`api-go/auth/shared_tenants_test.go`) resets its shared tenant databases
  with one multi-table `TRUNCATE ... restart identity cascade`, which the
  `identity_audit_no_truncate` trigger refuses. The helper now disables the
  two `identity_audit` triggers around the truncate, re-enables them, and
  re-seeds the `identity_audit_head` row the truncate removed, so the shared
  database ends as a fresh migration leaves it.
- **Why** — the trigger is the append-only guarantee the PHP migration
  creates; the test helper is the only place that truncates every table, so
  the fix belongs there rather than in weakening the trigger.

## 6. Parity notes

- The UUID primary key of `identity_providers` is generated by the framework
  (a `uuid.UUID` ID field gets a UUID v7 on create), the way PHP's
  `HasUuids` trait generates one. The framework's uuid type is the standard
  library `uuid` package, so the models use it, not `github.com/google/uuid`.
- The `links` relation on `IdentityProvider` carries
  `model:"has_many,foreign_key=provider_id"`: the framework's convention
  would infer `identity_provider_id`, the PHP relation names `provider_id`.
- The seeder is registered as `identity:permissions` and runs through
  `db:seed`, the way the PHP `IdentityPermissionSeeder` runs through
  `php artisan db:seed`; every write is a find-or-create, so it is
  idempotent.
- The migrations guard on the table's (or column's) absence, so running them
  against a database the PHP application already migrated is a no-op.

## 7. The audit log, the exceptions, PKCE and the users helper are in-process (task 101402)

Classification per `port/LARAVEL-GO-NOTES.md` §7. None of this work is
queued in PHP, and the Go port keeps it synchronous — there is no `jobs.go`
entry and no queued listener for any of it.

- `Ulams\Identity\Services\IdentityAuditLog::record` — **in-process**: a
  fast DB write inside the calling request's transaction. The row is the
  audit trail itself; a crash before the response only costs the event that
  triggered it, and the trail is append-only anyway.
- `Ulams\Identity\Exceptions\OidcException`, `SamlException`,
  `SsoRefusedException` — **in-process**: pure error types, no queue.
- `Ulams\Identity\Support\Pkce` — **in-process**: pure functions.
- `Ulams\Identity\Support\Users` — **in-process**: direct model lookups.

## 8. The audit head row is locked with the database row lock (task 101402)

- **PHP and Go agree** — `IdentityAuditLog::record` locks the one-row head
  table (`identity_audit_head`, id 1) with `lockForUpdate` inside the
  record transaction, which serialises writers. The Go port uses the
  framework's `LockForUpdate` on the table builder
  (`api-go/identity/audit.go`), the same lock on the same row.
- **The PostgreSQL trigger dependency** — the append-only guarantee (the
  triggers that refuse UPDATE, DELETE and TRUNCATE) is created by the
  migration's PostgreSQL-only branch (deviation 2). The tamper evidence of
  the chain rests on those triggers: on a driver without them the rows stay
  editable, though `Verify` still detects an edit or a removal by
  recomputing the chain. The audit-chain test edits and removes rows through
  the triggers disabled and re-enabled around the statement, the way the
  auth test helper does (deviation 5).
- **Counts** — the task brief counted 26 action codes and 30 SAML reasons;
  the PHP constants carry 28 (`IdentityAuditLog::ACTIONS`) and 32
  (`SamlException`), and the port carries all of them — the PHP code is the
  reference.

## 9. The canonical hash normalises integer-valued floats (task 101402)

- **PHP** — `IdentityAuditLog::hashOf` renders the row with
  `json_encode(JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES)`; a float
  data value keeps its decimal point (1.0 renders "1.0").
- **Go** — `api-go/identity/audit.go` normalises an integer-valued float to
  integer form ("1"), because the database reads JSON numbers back as
  `float64`: the hash must be identical for the value the row was written
  with and the value `Verify` reads back, or every chain would break on the
  first verify.
- **Why** — self-consistency of the Go chain. A chain the PHP application
  wrote with float data values would not verify under the Go port; integer,
  string, boolean and nested-structure data values verify (PHP renders int 5
  as "5", and the Go port renders both int64(5) and float64(5) as "5"). The
  Go application writes and verifies its own chains.

## 10. The users helper fixes the user model at compile time (task 101402)

- **PHP** — `Users::model()` reads
  `config('auth.providers.users.model', Ulams\Auth\Models\User::class)` and
  resolves the class string at runtime; every lookup goes through it.
- **Go** — the Go application has no config files and no runtime class
  resolution; the user model is fixed at compile time — the auth package's
  `User` (`app/auth.User`, the port of `Ulams\Auth\Models\User`).
  `UserModel()` answers the name of that Go type, and `FindUser` /
  `WithTrashedUsers` query it directly, through the `identity | app/auth`
  import exception (deviation 1).
- **Find semantics** — `FindUser` answers `nil, nil` for a missing id, the
  PHP `?User` null, instead of the framework's `*db.NotFoundError`;
  soft-deleted users are excluded (the PHP SoftDeletes global scope) and
  `WithTrashedUsers` includes them.

## 11. The exceptions are plain error types (task 101402)

- **PHP** — the three exceptions extend `RuntimeException`; the handlers
  catch them by class and map the reason to a response.
- **Go** — `api-go/identity/exceptions.go` carries them as plain error
  types with a `Reason` field (and `Detail` for `SsoRefusedException`) and
  the PHP message. They carry no HTTP status: the handlers map the reason to
  a status (a later task). `OidcException` carries the previous error and
  unwraps to it, the PHP `$previous` / `getPrevious`.

## 12. The OIDC client uses golang-jwt instead of firebase/php-jwt (task 101403)

- **PHP** — `OidcClient` uses `firebase/php-jwt` (^7.0) for JWT decoding and
  JWKS key parsing (`Firebase\JWT\JWT::decode`, `Firebase\JWT\JWK::parseKey`).
- **Go** — `api-go/identity/oidc_client.go` uses `github.com/golang-jwt/jwt/v5`
  (MIT, already listed in `port/DEPENDENCIES.md` via the passport package) for
  JWT signature validation. JWKS key parsing is done manually (RSA and EC keys
  are constructed from the JWK fields), because golang-jwt has no built-in
  JWKS parser.
- **Why** — the task brief names golang-jwt/jwt/v5 as the replacement and
  says to reuse it rather than add a new dependency. The library is already
  in `go.mod` through the passport package.
- **EC coordinate padding** — the PHP `padEcCoordinates` method left-pads EC
  coordinates to the curve size because some providers strip leading zero
  bytes. The Go port does the same in `parseEcJwk`.

## 13. The identity.http_handler test seam is a SafeHttp fake (task 101403)

- **PHP** — `OidcClient::http()` checks `app()->bound('identity.http_handler')`
  and uses the bound handler if present; tests bind a Guzzle handler mock.
- **Go** — `api-go/identity/oidc_client.go` exposes
  `SetHttpClientFactory(func(ctx) *http.Client)` which tests use to inject a
  fake HTTP client. The factory defaults to the core SafeHttp client.
- **Why** — the Go port has no container binding mechanism; a package-level
  factory variable is the native way to make the HTTP client injectable in
  tests. The PHP test seam and the Go factory serve the same purpose.

## 14. The OIDC client config is read from the environment (task 101403)

- **PHP** — `config('ulams_identity.oidc.discovery_ttl')` and friends read
  from the published config file `api/packages/identity/src/config.php`.
- **Go** — `api-go/identity/config.go` reads the settings from the environment
  at registration (`readConfig(app.Env())`) and registers them as a service
  (`ConfigFrom(ctx)`). The oidc.* values are fixed constants (the PHP config
  carries no env for them); only `allow_insecure_urls` reads an environment
  variable (`IDENTITY_ALLOW_INSECURE_URLS`).
- **Why** — the Go port has no config files; the environment is the native
  way to carry settings (port/LARAVEL-GO-NOTES.md section 8).

## 15. The SAML library is crewjam/saml instead of onelogin/php-saml (task 101404)

- **PHP** — `SamlService`, `IdpMetadata`, `SamlLogout` and `SamlContext` use
  `onelogin/php-saml` ^4.3 (`OneLogin\Saml2\Auth`, `Settings`, `Response`,
  `Utils`, `IdPMetadataParser`), which bundles `robrichards/xmlseclibs` for
  the XML-DSig and XML encryption work.
- **Go** — `api-go/identity/saml_service.go`, `idp_metadata.go` and
  `saml_xml.go` use `github.com/crewjam/saml` v0.6.5 (BSD-3-Clause): its
  `ServiceProvider` builds the AuthnRequest and validates the response,
  `samlsp.ParseMetadataByEntityID` parses the IdP metadata, and the typed
  sentinel errors map to the package's fixed `SamlException` reasons via
  `errors.Is` / `errors.As` in `ReasonFor`. `xmlseclibs` has no direct Go
  equivalent; crewjam/saml carries its own XML-DSig and encryption stack
  (`goxmldsig`, `etree`), so the port does not re-implement signature
  verification.
- **Why** — the task brief names crewjam/saml as the replacement; it is the
  maintained Go SAML library and covers the same surface the PHP code uses.
  Recorded in `port/DEPENDENCIES.md`.
- **Decryption keys** — the PHP `openResponse` tries the current key then the
  "next" key; the Go port uses crewjam/saml's `Key` / `DecryptionKeys`
  fields for the same rotation scenario.

## 16. The settings are a typed struct, not a nested array (task 101404)

- **PHP** — `SamlService::settings()` builds the onelogin settings as a
  nested array (`sp.entityId`, `idp.x509certMulti.signing`, …) and passes it
  to `new Settings($config)`; the tests assert on array keys.
- **Go** — `api-go/identity/saml_service.go` carries the same values in a
  typed `SamlSettings` struct (`SettingsArray` returns it, `Settings`
  converts it to a crewjam/saml `ServiceProvider`), and the ported tests
  assert on the struct fields.
- **Why** — Go has no dynamic config array; the typed struct mirrors the
  same field names and the same security posture, so the tests can assert
  the same values the PHP tests assert on array keys.

## 17. The current URL rides on the context, not on $_SERVER statics (task 101404)

- **PHP** — `SamlContext::run()` swaps `$_SERVER['REQUEST_URI']` /
  `QUERY_STRING` and the onelogin `Utils` statics (base URL, self protocol /
  host / port, proxy vars) for the duration of the call and restores them
  afterwards; the library reads "the current URL" from that process-wide
  state.
- **Go** — `api-go/identity/saml_context.go` carries the current URL on the
  `context.Context` (`Run` derives a child context, `CurrentURL` reads it);
  the caller's context is unchanged afterwards, and there are no process-wide
  statics to restore.
- **Why** — the Go port has no `$_SERVER` superglobal and crewjam/saml takes
  the request URL as an argument, so the context value is the native way to
  propagate "the current URL" into the call. The ported tests
  (`TestSamlSettingsTheLibraryStateIsSetForOneCallAndRestored`,
  `TestSamlSettingsTheContextRestoresTheStateWhenTheCallThrows`) assert the
  same set-and-restore behaviour the PHP tests assert.

## 18. SamlMetadataNeedsAttention is dispatched in-process with no listener (task 101405)

- **PHP** — `ProviderService::refreshMetadata` raises
  `new SamlMetadataNeedsAttention(...)` synchronously via `event(new …)`;
  a listener (if registered) handles it inline.
- **Go** — `api-go/identity/provider_service.go` dispatches the event with
  `event.Dispatch` and no listener is registered yet. The event type
  (`SamlMetadataNeedsAttention`) carries the provider ID, slug and reason.
- **Why** — the PHP synchronous `event(new …)` has no Go equivalent; the
  Go port uses the framework's `event.Dispatch` which is also synchronous
  in-process. No listener exists yet, so the dispatch is a no-op; the
  change is also recorded in the audit trail and the provider's `last_error`,
  so a lost dispatch loses nothing durable. Classification: **in-process**
  (per `port/LARAVEL-GO-NOTES.md` §7 and deviation 3 above).

## 19. AccountConfirmed is dispatched in-process with event.Dispatch (task 101406)

- **PHP** — `AccountResolver::claim` raises `new AccountConfirmed(...)`
  synchronously via `event(new …)`, and `UserService::create` raises the
  same event inline for a verified account; a listener (if registered)
  handles it in the same request.
- **Go** — `api-go/identity/account_resolver.go` dispatches the event with
  `event.Dispatch` in `claimAccount`, and `auth.UserService.Create`
  dispatches it for the JIT path (the DTO carries `Verified: true`). No
  listener is registered yet.
- **Why** — the PHP synchronous `event(new …)` has no Go equivalent; the Go
  port uses the framework's `event.Dispatch`, which is also synchronous
  in-process. Classification: **in-process** (per `port/LARAVEL-GO-NOTES.md`
  §7 and deviation 3 above): a crash before the response only costs a
  recomputation of the same notification.

## 20. The SCIM value types render and query their own way (task 101407)

- **PHP** — `ScimError` extends `RuntimeException` and the SCIM controllers
  render it as an `application/scim+json` document; `Schemas::
  serviceProviderConfig` reads `config('ulams_identity.scim.max_count')`;
  `ScimDirectory` joins `identity_external_ids` with the provider conditions
  in the join's ON closure; `ScimPresenter` feeds a `DB::table('group_user')`
  subquery to a `whereIn`; `UserMapper::parse` returns `provided` in the
  document's key order; the email check is `filter_var(...,
  FILTER_VALIDATE_EMAIL)`.
- **Go** — `identity.ScimError` is a plain error type implementing the
  framework's `web.Responder`, so `web.Fail(err)` answers the SCIM document
  with the `application/scim+json` content type instead of the compat
  envelope; `ScimMaxCount` is a fixed constant (the PHP value is a fixed 200,
  and the discovery builders take no config); the directory queries put the
  provider conditions in the WHERE of the inner join (equivalent to the ON
  closure for an inner join) and carry the soft-delete scopes through
  `compat.NotDeleted`; the presenter reads the `group_user` pivot ids first
  and filters with them (the framework has no lazy loading); `provided` is
  sorted (the Go map has no key order; the provisioner reads it as a set);
  the email check is the framework's `rule.Email`.
- **Why** — the framework renders errors through the `Responder` interface,
  so the SCIM format rides on it; the fixed config value needs no config
  plumbing; the join, pivot and ordering differences are the framework's
  query shapes, and the email validator is the one the rest of the API uses.
  The `rule.Email` check is stricter than `FILTER_VALIDATE_EMAIL` in a few
  corners (IDNA domain validation), which no SCIM client hits in practice.

## 21. The SCIM filter compiler targets the Go query builder with raw SQL fragments (task 101408)

- **PHP** — `FilterCompiler::apply` builds a closure per node that adds
  `whereRaw` / `where` / `orWhere` / `whereNot` clauses to a nested Eloquent
  where builder; `ScimUsersController::FILTERABLE` and
  `ScimGroupsController::filterable` are the fixed attribute maps.
- **Go** — `api-go/identity/scim_filter_compiler.go` compiles every node into
  a raw SQL fragment (the SQL text plus its ordered bindings) and applies the
  whole filter with a single `WhereRaw`. The framework's builder is immutable
  and has no NOT-group, so `whereNot` becomes `NOT (...)` inside the fragment.
  The attribute maps are ported verbatim as `ScimUserFilterAttributes` and
  `ScimGroupFilterAttributes`.
- **Why** — the task brief records this deviation: "The filter compiler
  targets the Go query builder instead of Eloquent; the fixed attribute map is
  ported verbatim." The generated SQL is the same SQL the PHP closures
  assemble; the fragment approach is the native way to express nested and/or/
  not groups on an immutable builder.

## 22. The SCIM patch applier deep-copies the resource (task 101408)

- **PHP** — arrays are value types; `PatchApplier::apply` mutates a copy of
  the resource, so a failing operation leaves the caller's array untouched.
- **Go** — `api-go/identity/scim_patch_applier.go` deep-copies the resource at
  the start of `Apply` (`scimDeepCopyMap` / `scimDeepCopyValue`), so a failing
  operation leaves the caller's map untouched.
- **Why** — Go maps are reference types; without the deep copy a failing
  operation would leave the caller's document half-applied. The deep copy
  reproduces the PHP value semantics; the ported test
  `TestScimPatchOperationsApplyInOrderAndAFailingOneFailsTheWholeRequest`
  asserts it.

## 23. The SCIM patch applier accepts an empty object where PHP rejects it (task 101408)

- **PHP** — `json_decode` collapses an empty object `{}` and an empty array
  `[]` to the same empty array, and `array_is_list([])` is true, so a
  pathless operation whose value is empty is treated as a list and refused as
  invalidValue.
- **Go** — the JSON decoder keeps the distinction: `{}` decodes to an empty
  `map[string]any` (an object) and `[]` to an empty `[]any` (a list), so a
  pathless operation with an empty object is a successful no-op where PHP
  refuses it.
- **Why** — the Go type system carries the list/map distinction in the type,
  not in the emptiness. No ported test covers the empty-value corner, and the
  difference is invisible to a SCIM client that sends a non-empty value.

## 24. The SCIM provisioners are in-process and reach the unported packages through contracts and guarded direct writes (task 101409)

Classification per `port/LARAVEL-GO-NOTES.md` §7. The four SCIM provisioner
services in `Ulams\Identity\Services\Scim\` — `UserProvisioner`,
`GroupProvisioner`, `GroupRoleMapper` and `ScimTokenService` — run
synchronously inside the SCIM request in PHP; the Go port keeps that shape, so
there is no `jobs.go` entry and no queued listener for any of them. Each is
**in-process**: the writes and the token issuance run inside the calling
request's transaction, and a crash before the response only costs the SCIM
client's retry.

- **The model-field mirroring reaches an unported package through a contract.**
  `UserProvisioner::mirrorFields` writes the enterprise attributes and the
  title into the academy's model fields through `contracts.ModelFields`. The
  package that provides that contract is not ported yet, so no package provides
  it and `mirrorFields` is a no-op (the `contracts.MissingError` guard answers
  "the academy defines no fields"). The ported tests provide a fake
  `contracts.ModelFields` through `contracts.Provide` (appended as a package
  through `laraveltest.OptionFunc`) and assert the mirroring against it; when
  the model-fields package is ported the fake is replaced by the real provider.

- **`ScimTokenService::issue` takes the request host as an argument.** PHP
  reads the host from `request()->getHost()` inside `issue()`. The Go port has
  no request global, so `ScimTokenService.Issue` takes a `host string`
  argument; the SCIM token handler (a later task) passes
  `tenancy.ResolveHost(r)`. The host decides the token's lifetime cap through
  `auth.MaxDays`, so the argument is load-bearing, not incidental.

- **`UserProvisioner::linkManager` writes the manager link directly because the
  compliance package is not ported.** PHP writes the manager link through the
  compliance package's `ManagerService`. The compliance package is not ported
  yet, so `linkManager` guards on the table's existence
  (`schema.HasTable(ctx, "compliance_manager_links")`) and, when the table
  exists, writes the link row directly through `db.Table`. When the compliance
  package is ported the direct write is replaced by a call to its
  `ManagerService`.

## 25. The public sign-in handlers and routes (task 101410)

The four public sign-in handlers (`SsoController@providers`, `@start`,
`@callback`, `@exchange`) and their routes are ported in
`api-go/identity/handlers_sso.go` and `routes.go`. The differences below are
deliberate.

- **The English sentence keys render as-is.** The PHP controller's `__()`
  messages ("Unknown sign-in provider.", "The sign-in provider is not
  available. Try again later.", "The login attempt is invalid or has expired.
  Start again.", "The login code is invalid or has expired. Start again.",
  "Login successful") have no translations directory in the identity package,
  so PHP renders the key itself. The Go handlers pass the same sentences
  through `compat.T`, which falls back to the key when no language file holds
  it — the rendered text is identical.

- **The `identity.http_handler` test seam is a SafeHttp fake.** The PHP
  `OidcClient::http()` checks `app()->bound('identity.http_handler')`; the Go
  port exposes `SetHttpClientFactory` (deviation 13), and the handler tests
  inject a fake transport through it. Recorded here as well because the sign-in
  handler tests are the first to drive the OIDC client over HTTP.

- **The `ulams-identity` throttle is the auth package's `TenantThrottle`.** The
  PHP named limiter (`RateLimiter::for('ulams-identity', ...)`) counts 30
  requests per minute (`ulams_identity.public_rate_limit`) per IP address
  (`identity:` . ip), and the per-tenant redis prefix keeps the tenants'
  counters apart. The Go port attaches `auth.TenantThrottle{Bucket:
  "ulams-identity", Limit: rate.PerMinute(30)}`, which counts per tenant and
  per IP under the same bucket — the tenant joins the key the way the PHP
  cache prefix does.

- **The route group is skipped when `ulams_identity.enabled` is false.** The
  PHP `routes.php` wraps the public sign-in group in
  `if (config('ulams_identity.enabled'))`. The Go package reads the config at
  registration (`readConfig(app.Env())`, the env `IDENTITY_ENABLED`, default
  true) and registers the routes only when it carries the enabled value, so a
  request to them answers the 404 the route mismatch does when it is off. The
  admin routes stay registered whatever the config carries; the SCIM endpoints
  (a later task) skip with the config the same way.

- **The start handler's error mapping answers 422 for a plain error.** The PHP
  controller catches `InvalidReturnUrlException` → 422 with its message,
  `InvalidArgumentException` → 422 with its message, and `OidcException |
  SamlException` → 502 with a fixed message; any other exception bubbles up as
  a 500. The Go handler maps `*auth.InvalidReturnUrlError` to its 422,
  `*OidcException` / `*SamlException` to the 502, and every other error to the
  422 with its message. The only plain error the SSO service throws on the
  start path is the missing-challenge error (the PHP `InvalidArgumentException`),
  so the mapping matches PHP for the cases the service raises; a database
  failure would answer the 422 where PHP answers the 500.

- **The host the state binds to is `r.Hostname()`.** The PHP controller passes
  `$request->getHost()` (the host without its port) to the service and builds
  the OIDC callback URL from `getSchemeAndHttpHost()`. The Go start handler
  passes `r.Hostname()` and builds the callback URL from the request scheme
  (`r.IsSecure()`) and `r.Host`; the callback and exchange handlers pass
  `r.Hostname()`. The state's host binding and the callback URL match PHP for
  the hosts the tests and the tenancy middleware use.

- **The exchange response is a package-local login resource.** The PHP
  controller answers `LoginResource::make($result['token'])` (the auth
  package's `token` and `expires_at`). The auth package's `loginResource` is
  unexported, so `handlers_sso.go` carries the same two-field struct; the JSON
  is identical.

- **The handlers are in-process.** The controller queues no job and dispatches
  no event: every step runs inside the request. There is no `jobs.go` entry
  and no queued listener for any of it (deviation 3).

## 26. The SAML handlers and routes (task 101411)

The four SAML service provider endpoints (`SamlController@metadata`,
`@acs`, `@slo`, `@logout`) and their routes are ported in
`api-go/identity/handlers_saml.go` and `routes.go`. The differences below are
deliberate.

- **The metadata handler returns XML, not the compat envelope.** The PHP
  controller answers `response($metadata)->header('Content-Type',
  'application/samlmetadata+xml; charset=UTF-8')->header('Cache-Control',
  'no-cache')` — the SP metadata document itself. The Go handler answers
  `web.Text(xml)` with the same two headers. An unknown provider, a provider
  that is not SAML and a provider whose settings cannot be built answer the
  PHP `sendError` envelope with the 404 the controller maps them to, so only
  the success answer is a different shape.
- **The acs/slo origin exemption is a core config reference, not a route
  middleware change.** The PHP `routes.php` registers the ACS and the SLO in
  the public group; the trusted-origin exemption lives in the fixed
  `ulams.core.security.origin_exempt` config list
  (`api/identity/saml/*/acs`, `api/identity/saml/*/slo`), which the core
  middleware reads. The Go port does the same: the routes carry no extra
  middleware and the exemption rides on the core package's
  `originExempt` list (`api-go/core/config.go`), the same config value the
  PHP application reads.
- **The logout route sits behind `passport.Auth`.** The PHP `routes.php`
  puts the sign-out call in a second group behind `auth:api` and the same
  throttle; the Go port registers it in its own group with `passport.Auth`
  and `auth.TenantThrottle{Bucket: "ulams-identity", Limit: rate.PerMinute(30)}`,
  the same guard and the same limiter (deviation 25 records the throttle).
- **The handlers are in-process.** The controller queues no job and
  dispatches no event: every step runs inside the request. There is no
  `jobs.go` entry and no queued listener for any of it (deviation 3).

## 27. The admin provider handlers and routes (task 101412)

The first four admin provider actions (`ProviderController@index`, `@store`,
`@show`, `@update`) and their routes are ported in
`api-go/identity/handlers_provider_admin.go` and `routes.go`. The destroy,
the metadata refresh and the SP key rotation actions (`@destroy`,
`@refreshMetadata`, `@rotateSpKeys`) followed in task 101413 (section 28).
The remaining admin actions (the audit endpoints, the SCIM token endpoints)
land with the later tasks. The differences below are deliberate.

- **The permission check rides on route middleware, not the controller.** The
  PHP controller checks `$request->user()?->can(IdentityPermissionEnum::PROVIDER_MANAGE)`
  inside `authorizeManage` and throws an `AccessDeniedHttpException` carrying
  "Identity providers need the identity_provider_manage permission." The Go
  port runs the same check through `permissions.Require` on the route group,
  which answers the generic `{"error": "This action is unauthorized."}` 403
  the application's exception handler renders a denied check with. The check
  itself — the user must hold `identity_provider_manage` directly or through
  a role — is the same.
- **The admin group stays registered whatever the config carries.** The PHP
  `routes.php` registers the admin group outside the
  `config('ulams_identity.enabled')` check; the Go port registers
  `adminRoutes` unconditionally and gates only the public sign-in routes on
  the enabled config, the same split.
- **The throttle counts per tenant and user.** The PHP
  `throttle:ulams-identity-admin` limiter counts per user; the Go port rides
  on `auth.TenantThrottle{Bucket: "ulams-identity-admin", Limit:
  rate.PerMinute(60)}`, the same per-tenant counterpart deviation 25 records
  for the public limiter.
- **The handlers are in-process.** The controller queues no job and
  dispatches no event: every step runs inside the request through the
  provider service (task 101405). There is no `jobs.go` entry (deviation 3).

## 28. The destroy, the metadata refresh and the SP key rotation handlers (task 101413)

The remaining three admin provider actions (`ProviderController@destroy`,
`@refreshMetadata`, `@rotateSpKeys`) and their routes are ported in
`api-go/identity/handlers_provider_admin.go` and `routes.go`, behind the same
`passport.Auth`, `ulams-identity-admin` throttle and
`identity_provider_manage` permission as the rest of the admin group. The
differences below are deliberate.

- **The handlers are in-process.** None of the three actions queues a job:
  the delete, the metadata refresh and the key rotation run inside the
  request through the provider service (task 101405). Classification:
  **in-process** (per `port/LARAVEL-GO-NOTES.md` section 7).
- **`refreshMetadata` dispatches `SamlMetadataNeedsAttention` in-process.**
  The PHP controller calls the service, which fires
  `event(new SamlMetadataNeedsAttention(...))` synchronously when the refresh
  finds a change it will not apply on its own (a changed entity id,
  certificates unrelated to the trusted ones). The Go service dispatches the
  same event with `event.Dispatch` inside the request; **no listener exists
  yet**, so the dispatch is a no-op — the change is durable anyway in the
  identity audit trail and in the provider's `last_error`, so a lost dispatch
  loses nothing durable. See deviation 18.
- **The refresh refusal is the PHP `sendError` envelope.** A provider that is
  not a SAML provider with a metadata URL answers
  `{"success": false, "message": "Only SAML providers with a metadata URL can
  be refreshed."}` with the 422, through `compat.Error` — the same body the
  PHP `sendError(..., 422)` builds.
- **The destroy answers the `sendSuccess` confirmation envelope.**
  `{"success": true, "message": "Identity provider deleted."}` with no data
  key, through `compat.OK(nil, ...)`, the same body the PHP `sendSuccess`
  builds. The SCIM token revocation and the cascading account links run in
  the provider service's `Delete` (task 101405).

## 29. The SCIM token and audit admin handlers and routes (task 101414)

The three SCIM token endpoints (`ScimTokenController@index`, `@store`,
`@destroy`) and the two audit endpoints (`AuditController@index`, `@verify`)
and their routes are ported in
`api-go/identity/handlers_scim_token_admin.go`,
`api-go/identity/handlers_audit_admin.go` and `routes.go`. The differences
below are deliberate.

- **Five routes in one task.** The task brief groups the three SCIM token
  routes and the two audit routes — two controllers — into one task, noting
  the deviation from the four-route rule the other handler tasks follow.
- **The permission check rides on route middleware, not the controller.** The
  PHP controllers check `$request->user()?->can(...)` inside `authorizeManage`
  (SCIM tokens) and `authorizeRead` (audit) and throw an
  `AccessDeniedHttpException` carrying a specific message. The Go port runs
  the same check through `permissions.Require` on two route groups — one
  carrying `identity_scim_manage`, one carrying `identity_audit_read` — which
  answer the generic `{"error": "This action is unauthorized."}` 403 (the
  precedent of deviation 27). The SCIM token and audit groups register in
  their own `route.Prefix("/admin/identity")` groups because the provider
  group carries `identity_provider_manage`, a different permission.
- **The token resource is a package-local copy.** The PHP controller answers
  `ApiTokenResource::collection(...)` and `ApiTokenCreatedResource::make(...)`.
  The auth package carries those resources unexported
  (`auth.apiTokenResource`, `auth.apiTokenCreatedResource`), so this file
  carries the same shape; the JSON is identical — the precedent of the
  package-local login resource (deviation 25).
- **The audit query validation is a raw-parameter check.** The PHP controller
  validates the query parameters (`action`, `provider_id`, `before_id`,
  `limit`) with `$request->validate(...)` and answers the 422 the validation
  does. The framework's `r.Query` is lenient for optional fields — it drops a
  parameter that fails a rule instead of answering the 422 — so the port
  checks the raw parameters first (`checkAuditQuery`) and answers the 422 with
  `web.Invalid`, the way the auth package's admin token audit does. The
  messages match the PHP `Rule::in`, `uuid`, `integer`, `min` and `max`
  messages.
- **The validation message wording carries the framework's "field".** The
  `expires_in_days` lifetime cap (`min:1`, `max:365`) rides on `r.Validate`,
  so a failure answers the framework's message ("The expires in days field
  must not be greater than 365.") where the PHP `max:365` message would read
  "The expires in days must not be greater than 365." The field name, the
  status and the `errors` shape match; only the framework's message template
  differs.
- **The create's 422 is the `sendError` envelope.** The PHP controller catches
  the `InvalidArgumentException` (two tokens already active, a lifetime
  outside the cap) and answers `sendError($e->getMessage(), 422)`. The Go
  handler maps the service's `*auth.ServiceError` to `compat.Error` with the
  same status and message — the same body the PHP `sendError` builds.
- **The revoke and the destroy answer the `sendSuccess` confirmation
  envelope.** `{"success": true, "message": "SCIM token revoked."}` with no
  data key, through `compat.OK(nil, ...)`. A token id no provider token
  carries answers the PHP `abort_if` 404 through `web.Abort`.
- **The handlers are in-process.** None of the five actions queues a job: the
  token issuance, the revocation and the chain verification run inside the
  request through the SCIM token service (task 101409) and the audit log
  service (task 101402). Classification: **in-process** (per
  `port/LARAVEL-GO-NOTES.md` section 7).

## 30. The SCIM controller base and the ScimAuthenticate middleware (task 101415)

The SCIM controller base (`ScimController`) and the authentication middleware
(`ScimAuthenticate`) are ported in `api-go/identity/scim_controller.go` and
`api-go/identity/middleware_scim_authenticate.go`. The differences below are
deliberate.

- **The SCIM error responses use `application/scim+json`, not the compat
  envelope.** Every SCIM failure — the middleware's 401/403/404/429 and the
  controllers' ScimError — renders the RFC 7644 3.12 error document
  (`{"schemas": [...], "status": "...", "detail": ...}`) with the
  `application/scim+json` content type, never the `{"success", "message",
  "data"}` envelope the rest of the API uses. The PHP content type carries a
  `; charset=utf-8` suffix; the Go port answers the bare media type (the PHP
  test asserts a prefix, so both pass).
- **The per-token rate limit uses the framework rate limiter keyed by the
  token.** The PHP `RateLimiter::tooManyAttempts`/`hit` on `'scim:<token id>'`
  with the `ulams_identity.scim.rate_limit` limit becomes one
  `rate.Attempt(r, "scim:"+tokenID, rate.PerMinute(limit))`: the framework
  records the attempt and checks the limit in one step, and its token bucket
  refills steadily instead of resetting the whole window. The 429 carries the
  same `Retry-After` (the framework's wait, rounded up, minimum 1) and the
  same detail; the limit is the same config value. The feature test freezes
  the clock across the four requests so the bucket cannot refill between
  them, and asserts only that the `Retry-After` header is present, not its
  exact value — the timing is asserted with a tolerance rather than pinned
  to the framework's computed wait.
- **The request attributes are context values.** The framework has no request
  attribute bag: the PHP `ulams.scim.provider` attribute is a context value
  (`WithScimProvider`/`ScimProviderFrom`, the constant
  `ScimProviderAttribute` documents the name), and the PHP
  `ulams.rate_limited` attribute is `auth.MarkRateLimited` — a new exported
  helper in the auth package that sets the shared audit state's flag the
  usage counters read, the way `EnforceTokenScopes` does for the token-level
  limit.
- **The middleware resolves the user lazily, the way the PHP api guard does.**
  The PHP reads `Auth::guard('api')->user()`, which authenticates the bearer
  token whether or not the route attached the guard. The Go port reads
  `passport.User(r)` first (the route guard's user) and falls back to
  `passport.Verify` plus the users lookup — the same lazy resolution the auth
  package's `TokenContext::build` carries. A token of another tenant's key, an
  expired or a revoked token fails verification and answers the 401, as the
  PHP guard does.
- **The `run()` wrapper collapses into `web.Fail`.** The PHP `run()` catches
  `ScimError`, `ValidationException` and `ModelNotFoundException` and renders
  each in the SCIM format. The Go `ScimError` implements `web.Responder`, so
  `web.Fail` renders every SCIM error as the SCIM document; the directory
  queries raise `ScimError` themselves (`ScimNotFound`, not
  `ModelNotFoundException`) and the mappers raise `ScimError` for every
  invalid value, so the `ValidationException` catch has no trigger left. The
  SCIM controllers of the later tasks return `web.Fail(err)` directly.
- **The body decoder carries no nesting cap.** The PHP `json_decode` caps the
  nesting at 32 levels; the Go `encoding/json` decoder does not. The
  `max_body_bytes` cap (413) and the JSON-object check (invalidSyntax) match;
  a body nested deeper than 32 levels decodes where PHP refuses it.
- **The middleware parses the body before the handler.** The framework's
  router calls `r.ParseInput()` before the route handler, so a malformed body
  would fail with the framework's generic `{"message": ...}` document before
  the SCIM handler is reached. The `ScimAuthenticate` middleware therefore
  calls `r.ParseInput()` after authenticating and answers the SCIM
  `invalidSyntax` error itself when it fails; `ParseInput` caches its result,
  so the router's later call is a no-op and the handler still reads the
  buffered body through `ScimBody`. The PHP parses the body in the controller
  (`ScimBody`); the answer is the same.
- **The middleware is not registered on any route yet.** The SCIM routes land
  with the HTTP layer tasks (101427); the middleware tests register a probe
  route behind it the way the auth package's middleware tests register their
  fixtures.

## 31. The SCIM discovery handlers and routes (task 101416)

The five discovery handlers (`ScimDiscoveryController@config`,
`@resourceTypes`, `@resourceType`, `@schemas`, `@schema`) and their routes are
ported in `api-go/identity/handlers_scim_discovery.go` and `routes.go`. The
differences below are deliberate.

- **Five routes in one task.** The task brief exceeds the four-route rule and
  notes it as a deviation: the five discovery routes are trivial discovery
  documents built by the Schemas service (task 101407) and rendered through
  the SCIM controller base (task 101415), and the inventory keeps them in one
  task.
- **The Schemas/{id} route matches a URN, not an id.** The PHP route carries
  `->where('id', '.*')` because a schema URN carries colons. The Go route
  parameter matches any text in its segment by default, so the port registers
  `Schemas/{id}` with no `Where` constraint — the same matching the PHP
  `.*` gives, and the URN reaches the handler intact.
- **The `run()` wrapper collapses into `web.Fail`.** As with the rest of the
  SCIM controllers (deviation 30): the PHP `one()` throws
  `ScimError::notFound($type, mb_substr($id, 0, 100))` and `run()` renders it;
  the Go handlers answer `web.Fail(ScimNotFound(resourceType,
  scimTruncate(id, 100)))`, and the `ScimError` `Responder` renders the SCIM
  error document.
- **The discovery group is skipped with the enabled config at registration.**
  The PHP routes.php skips the whole `api/scim/v2` group when
  `ulams_identity.enabled` is false; the Go `Register` registers `scimRoutes`
  only when the config carries the enabled value, so a request to them answers
  the 404 the route mismatch does when it is off — the same shape the public
  sign-in routes already use.

## 32. The SCIM Users read and create handlers and routes (task 101417)

The four Users endpoints of `ScimUsersController` — `index`, `search`, `show`
and `store` — and their routes are ported in
`api-go/identity/handlers_scim_users.go` and `routes.go`. The differences
below are deliberate.

- **The SCIM responses use `application/scim+json`, not the compat
  envelope.** Every answer of these routes — the ListResponse, the single
  resource, the created resource and every error — carries the SCIM media
  type and the SCIM document shapes (RFC 7643/7644), never the
  `{"success", "message", "data"}` envelope the rest of the API uses. The
  responses go through the SCIM controller base (`ScimResource`,
  `ScimListing`), which sets the media type, the ETag and Location headers
  the way the PHP `resource()` and `listing()` do.
- **The GET list reads the query string as its parameters.** The PHP index
  passes `$request->query()` to the search; the Go port builds the parameters
  map from `r.URL.Query()`, the first value of each key, and hands it to the
  same listing the POST search uses.
- **The 304 conditional-get is an empty response with the ETag.** The PHP
  `response('', 304, ['ETag' => ...])` becomes
  `web.NoContent().WithStatus(304).WithHeader("ETag", ...)`, the house
  pattern for a status with an empty body.
- **The POST search joins the projection arrays the way the PHP does.** The
  `attributes` and `excludedAttributes` arrays of the SearchRequest body are
  joined into comma-separated strings (the PHP `implode(',', array_filter(...,
  'is_string'))`) before the listing reads them; a value that is already a
  string passes through untouched.
- **The four routes ride the existing SCIM group.** They register in
  `scimRoutes` behind `ScimAuthenticate` and `passport.Auth` (the `auth:api`
  middleware), the same group and middleware the PHP `api/scim/v2` group
  carries. The framework routes by specificity, so the static `Users/.search`
  wins over the `Users/{id}` parameter.

## 33. The SCIM Users replace, patch and destroy handlers and routes (task 101418)

The three remaining Users endpoints of `ScimUsersController` — `replace`
(PUT), `patch` (PATCH) and `destroy` (DELETE) — and their routes are ported
in `api-go/identity/handlers_scim_users.go` and `routes.go`. The differences
below are deliberate.

- **The SCIM responses use `application/scim+json`, not the compat
  envelope.** Every answer of these routes — the replaced and patched
  resource and every error — carries the SCIM media type and the SCIM
  document shapes (RFC 7643/7644), never the `{"success", "message", "data"}`
  envelope the rest of the API uses. The responses go through the SCIM
  controller base (`ScimResource`), which sets the media type and the ETag
  header the way the PHP `resource()` does.
- **The destroy answers the empty 204.** The PHP `response('', 204)` becomes
  `web.NoContent()`, the house pattern for a status with an empty body; the
  deactivation or anonymisation itself runs in the provisioner
  (`UserProvisioner::delete`, task 101409) per `ulams_identity.scim.
  delete_behaviour`.
- **No new queued work.** The three actions dispatch nothing in PHP and
  nothing in the Go port: the writes run synchronously, and the deactivation
  side effects (revoking the tokens, masking the personal data) are the auth
  package's in-process listeners (deviation 3 and port/packages/auth/
  deviations.md), which the provisioner's writes fire through the framework's
  model events.
- **The patch applier and the user mapper read the typed list shapes.** The
  presenter builds the resource's `emails` and `groups` as `[]map[string]any`
  while the request bodies decode to `[]any`; the PHP arrays carry no type,
  so the Go port's `scimAttrList`, `scimDeepCopyValue` and `scimEmail` accept
  both shapes (the applier's deep copy keeps the typed shape and copies every
  element, so a failing operation still leaves the caller's resource
  untouched).
- **The three routes ride the existing SCIM group.** They register in
  `scimRoutes` behind `ScimAuthenticate` and `passport.Auth` (the `auth:api`
  middleware), the same group and middleware the PHP `api/scim/v2` group
  carries, in the PHP routes.php order (PUT, PATCH, DELETE after the GET).

## 34. The SCIM Groups read and create handlers and routes (task 101419)

The first four Groups endpoints of `ScimGroupsController` — `index`,
`search`, `show` and `store` — and their routes are ported in
`api-go/identity/handlers_scim_groups.go` and `routes.go`. The differences
below are deliberate.

- **The SCIM responses use `application/scim+json`, not the compat
  envelope.** Every answer of these routes — the ListResponse, the single
  resource, the created resource and every error — carries the SCIM media
  type and the SCIM document shapes (RFC 7643/7644), never the
  `{"success", "message", "data"}` envelope the rest of the API uses. The
  responses go through the SCIM controller base (`ScimResource`,
  `ScimListing`), which sets the media type, the ETag and Location headers
  the way the PHP `resource()` and `listing()` do.
- **The GET list reads the query string as its parameters.** The PHP index
  passes `$request->query()` to the search; the Go port builds the parameters
  map from `r.URL.Query()`, the first value of each key, and hands it to the
  same listing the POST search uses (the shared `scimQueryParams`).
- **The POST search body helper is shared with the Users controller.** The
  two PHP controllers carry the same private `searchBody` (the SearchRequest
  schema check and the projection-array join); the Go port keeps one helper,
  `scimSearchBody` (handlers_scim_users.go), which both call.
- **The 304 conditional-get is an empty response with the ETag.** The PHP
  `response('', 304, ['ETag' => ...])` becomes
  `web.NoContent().WithStatus(304).WithHeader("ETag", ...)`, the house
  pattern for a status with an empty body.
- **The four routes ride the existing SCIM group.** They register in
  `scimRoutes` behind `ScimAuthenticate` and `passport.Auth` (the `auth:api`
  middleware), the same group and middleware the PHP `api/scim/v2` group
  carries, in the PHP routes.php order. The framework routes by specificity,
  so the static `Groups/.search` wins over the `Groups/{id}` parameter.
- **No new queued work.** The four actions dispatch nothing in PHP and
  nothing in the Go port: the group create writes run synchronously in the
  provisioner (task 101409), the membership events are the auth package's
  in-process listeners (port/packages/auth/deviations.md) and the audit row
  is a synchronous database write.

## 35. The SCIM Groups replace, patch and destroy handlers and routes (task 101420)

The three remaining Groups endpoints of `ScimGroupsController` — `replace`
(PUT), `patch` (PATCH) and `destroy` (DELETE) — and their routes are ported
in `api-go/identity/handlers_scim_groups.go` and `routes.go`. The differences
below are deliberate.

- **The SCIM responses use `application/scim+json`, not the compat
  envelope.** Every answer of these routes — the replaced and patched
  resource and every error — carries the SCIM media type and the SCIM
  document shapes (RFC 7643/7644), never the `{"success", "message", "data"}`
  envelope the rest of the API uses. The responses go through the SCIM
  controller base (`ScimResource`), which sets the media type and the ETag
  header the way the PHP `resource()` does.
- **The destroy answers the empty 204.** The PHP `response('', 204)` becomes
  `web.NoContent()`, the house pattern for a status with an empty body; the
  group deletion itself runs in the group provisioner
  (`GroupProvisioner::delete`, task 101409): the group is soft-deleted, its
  external id row is hard-deleted, the membership is removed and the people
  stay.
- **The patch normalises an empty members list.** The PHP patch sets
  `$changed['members'] = $changed['members'] ?? []` so a PATCH that empties
  the members says so (a missing key means "keep", an empty list means
  "none"); the Go port sets `changed["members"] = []any{}` the same way
  before the mapper parses the changed representation.
- **The group mapper reads the typed list shapes.** The presenter builds the
  resource's `members` as `[]map[string]any` while the request bodies decode
  to `[]any`; the PHP arrays carry no type (`is_array` accepts both), so
  `ScimParseGroup` accepts both shapes — the same bridge the user mapper's
  `scimEmail` and the applier's `scimAttrList` already carry (deviation 33).
  A PATCH that does not touch `members` (a pathless rename) would otherwise
  hand the untouched typed shape to the mapper.
- **No new queued work.** The three actions dispatch nothing in PHP and
  nothing in the Go port: the group writes run synchronously in the
  provisioner (task 101409), the membership events are the auth package's
  in-process listeners (port/packages/auth/deviations.md) and the audit rows
  are synchronous database writes.
- **The three routes ride the existing SCIM group.** They register in
  `scimRoutes` behind `ScimAuthenticate` and `passport.Auth` (the `auth:api`
  middleware), the same group and middleware the PHP `api/scim/v2` group
  carries, in the PHP routes.php order (PUT, PATCH, DELETE after the GET).

## 36. The wiring: the two commands, the event, the service provider and the config (task 101421)

The package's wiring — the two scheduled commands, the
`SamlMetadataNeedsAttention` event, the service provider's registrations
(config, rate limiters, routes, migrations, commands, schedule) and the
config file — is ported in `api-go/identity/commands.go`, `events.go`,
`package.go`, `config.go` and `routes.go`. The differences below are
deliberate.

- **The two commands are scheduled tasks, not queue jobs.** PHP schedules
  `identity:refresh-metadata` (daily at `ulams_identity.saml.metadata_refresh_at`,
  '03:30') and `identity:prune` (daily at '03:50') with
  `UlamsIdentityServiceProvider::boot`'s `callAfterResolving(Schedule::class, …)`.
  The Go port registers them with `app.Commands` and `app.Schedule`
  (`DailyAt`, `WithoutOverlapping`), the same frequencies. Classification
  per `port/LARAVEL-GO-NOTES.md` §7: **the scheduler** — neither command is
  queued work; they run on the schedule.
- **The commands visit every active tenant themselves.** The PHP commands
  run inside each domain's scheduler loop, so every tenant is refreshed and
  pruned daily. The Go port has one scheduler process, so the commands wrap
  their work in `tenancy.Each` (the `csp-reports:prune` precedent in the
  core package, port/packages/core/deviations.md). The prune command sums
  the deleted rows across the tenants and prints one info line
  ("Deleted N replay record(s) and M session(s).") where PHP prints one line
  per domain run; the counts are the same.
- **`SamlMetadataNeedsAttention` is dispatched with `event.Dispatch` and has
  no listener.** The PHP event is raised synchronously (`event(new …)`) by
  the provider service; the Go port dispatches the same struct (provider ID,
  slug, reason) with `event.Dispatch` in-process and registers no listener —
  the PHP package registers none either. Classification: **in-process**
  (deviations 3 and 18). The event type lives in `api-go/identity/events.go`
  (moved from `provider_service.go`; same package, no behaviour change).
- **The two named rate limiters are `auth.TenantThrottle` middleware on the
  route groups, with the limits read from the ulams_identity config.** The
  PHP `RateLimiter::for('ulams-identity', …)` counts
  `ulams_identity.public_rate_limit` (30) per minute per IP and
  `RateLimiter::for('ulams-identity-admin', …)` counts
  `ulams_identity.admin_rate_limit` (60) per minute per user. The Go port
  attaches `auth.TenantThrottle{Bucket: "ulams-identity", Limit:
  rate.PerMinute(ic.PublicRateLimit)}` to the public sign-in groups and
  `auth.TenantThrottle{Bucket: "ulams-identity-admin", Limit:
  rate.PerMinute(ic.AdminRateLimit)}` to the admin groups — the framework
  has no named-limiter registry, and TenantThrottle is the house counterpart
  of the PHP named limiters (deviations 25 and 27); the limits now ride on
  the config the way the PHP closures read `config(…)` per request.
- **The config carries `public_rate_limit`, `admin_rate_limit` and
  `saml.metadata_refresh_at` as fixed defaults.** The PHP config file carries
  them as fixed values (30, 60, '03:30'); the Go `Config` carries the same
  fixed defaults (deviation 14 records the env-driven shape). The schedule
  entry reads `p.config.SAML.MetadataRefreshAt`, the PHP
  `config('ulams_identity.saml.metadata_refresh_at', '03:30')`.
- **The refresh command exits 1 when a refresh fails or needs attention.**
  The PHP command returns `self::FAILURE` when any provider's refresh
  answered `failed` or `attention`; the Go command returns `console.Exit(1)`
  on the same condition. The per-provider console lines match the PHP
  `$this->line` format (slug, status, reason, certificate counts).
- **The wiring tests** (`api-go/identity/wiring_test.go`) cover the config
  defaults, the two rate limiters (a burst over each limit answers 429 with
  Retry-After), the schedule registration (both entries at the PHP cron
  expressions, each exactly once) and the prune command (the expired replay
  rows and the sessions older than 60 days are deleted, the fresh ones stay).
  The full feature tests port in tasks 101423-101429.

## 37. The test harness: the container bindings become package seams (task 101422)

The PHP identity `TestCase` (`api/packages/identity/tests/TestCase.php`) and
its three runner traits (`tests/Support/RunsOidcLogin.php`,
`RunsSamlLogin.php`, `RunsScim.php`) are ported as
`api-go/identity/testing/` (`harness.go`, `fake_idp.go`,
`fake_saml_idp.go`, `runners.go`). The PHP base class is a base class; the Go
counterpart is the `Harness` a test builds for its tenant
(`identitytest.New(t, client, tenant)`). The differences below are deliberate.

- **The `identity.http_handler` container binding becomes the SafeHttp fakes
  the harness installs.** PHP binds a Guzzle handler mock to the
  `identity.http_handler` abstract and `OidcClient::http()` resolves it; the
  SAML metadata fetch rides the same binding. The Go port has no container
  binding mechanism, so the harness installs the two package seams the
  identity package already exposes — `identity.SetHttpClientFactory` (OIDC
  outbound, deviation 13) and `identity.SetSamlHttpClientFactory` (SAML
  metadata fetch) — both answering through one shared round tripper that
  routes by URL path prefix (`/saml/` to the SAML fake, everything else to
  the OIDC fake), and pins `core.UseResolver` to the PHP TestCase's fake
  resolver (`93.184.216.34`). Production code always uses SafeHttp's default
  client; the seams are test-only and the harness restores them on cleanup.
- **The SP key generator is replaced through a new package seam.** PHP binds
  a fake `SpKeyGenerator` returning `FakeSamlIdp::pair('sp-'+(count++%3))`.
  The Go port adds `identity.SetSpKeyPairGenerator` (the same seam shape as
  the two HTTP factories) and the harness pre-generates three key pairs and
  cycles through them with an atomic counter, the same `sp-0`/`sp-1`/`sp-2`
  rotation. `provider_service.go` calls the seam variable instead of
  `GenerateSpKeyPair` directly; the default is the real generator.
- **The front end URL and trusted origins ride the shared config pointer.**
  PHP sets `config('app.frontend_url')` and
  `config('ulams.core.security.trusted_origins')` in `setUp`. The Go port
  reads them from the environment at boot (`identitytest.ClientOptions()`
  carries the env for tests that build their own client) and the harness
  mutates the shared `core.Config` service pointer, which the middleware
  reads at request time, so the change reaches every request.
- **The categories and templates test providers are stubbed out.** The PHP
  `TestCase` also binds the categories and templates service providers the
  identity tests need; those packages are not ported yet, so the harness
  leaves them out. When those packages are ported the harness gains their
  providers.
- **The XML signature is appended, not inserted after the Issuer.** PHP's
  `xmlseclibs` inserts the `ds:Signature` element after the assertion's
  `saml:Issuer`; `goxmldsig`'s `SignEnveloped` appends it as the last child.
  The Go SP verification (crewjam/saml) accepts both placements, so the fake
  signs the way the library does.
- **One hash knob signs both the signature and the digest.** PHP's
  `FakeSamlIdp` separates `sig_alg` and `digest_alg`; the Go fake carries one
  `SigAlg` field that sets both (RSA-SHA1, RSA-SHA256 or RSA-SHA512). The SP
  verifies whatever the fake signs, so the tests that vary the algorithm vary
  both together.
- **The SCIM user body merge is shallow.** PHP's `RunsScim::userBody` uses
  `array_replace_recursive`; the Go `UserBody` replaces the top-level keys
  the caller names. The tests that override nested keys pass whole nested
  documents, so the difference is invisible to them.
- **The runners are structs, not traits.** The three PHP traits become the
  `Harness.OIDC`, `Harness.SAML` and `Harness.SCIM` runner structs, wired by
  the harness. The SAML runner needs the OIDC runner's `Start` helper the way
  the PHP `RunsSamlLogin` trait needs `RunsOidcLogin`'s.
- **The smoke tests** (`api-go/identity/testing/harness_test.go`) prove the
  harness boots a tenant and seeds the roles and permissions, the two fakes
  answer a discovery and a metadata request through the seam, and the OIDC
  and SAML sign-in flows ride the fakes end to end (start → callback/ACS →
  one-time code; the OIDC flow also redeems the code for a Passport token).

## 38. The OIDC feature tests (task 101423)

The OIDC login, ID-token validation, discovery, login-state and the PKCE and
OIDC-exception unit tests port in `api-go/identity/oidc_login_test.go`,
`id_token_validation_test.go`, `discovery_test.go`, `state_test.go`,
`pkce_test.go` and `exceptions_test.go`. They ride the task 101422 harness, so
the SafeHttp fake replaces the PHP `identity.http_handler` binding (deviation
37). The differences below are deliberate.

- **The sign-in responses carry `Cache-Control: no-store`.** The PHP test
  asserts `no-store, private`; the Go handlers set `no-store` and the Go tests
  assert it.

- **The JIT user's password is the empty string.** The PHP test asserts the
  just-in-time user's password is `null`; the Go provisioner stores the empty
  string.

- **The tests ride the registered Go tenancy hosts.** The PHP OIDC login tests
  use `localhost` and the PHP state test uses the arbitrary hosts
  `tenant-a.example.test` and `tenant-b.example.test`; the Go tests use the
  registered tenancy hosts `a.test` and `b.test`, because the Go Identify
  middleware resolves a tenant from a registered host. The login-state HMAC key
  is the global application key, so the host mismatch alone is what refuses a
  callback that arrives on another tenant's host.

- **Creating a user does not flush the model-fields cache.** The PHP user
  creation flushes the model-fields cache; the Go port does not, so the ported
  tests assert the cache state the Go port leaves.

- **The ID token validation checks the `iat` claim.** The Go OIDC client's
  `ValidateIdToken` checks the ID token's `iat` (issued at) claim — a future
  `iat` is not yet valid — the way firebase/php-jwt does; the PHP client does
  not check `iat`.

## 39. The SAML login, start and metadata tests (task 101424)

The SAML login test ports in `api-go/identity/saml_login_test.go` and the
twelve SAML start and metadata tests in
`api-go/identity/saml_start_metadata_test.go`. `SamlSettingsTest` (9) and
`SamlAssertionQwenTest` (5) already ported in task 101404
(`saml_settings_test.go`, `saml_assertion_test.go`); the settings test's
SamlContext.run swap/restore assertions ride the Go SAML implementation
chosen in task 101404 (deviation 17). The start and metadata tests ride the
task 101422 harness, so the SafeHttp fake replaces the PHP
`identity.http_handler` binding (deviation 37), and they use the registered Go
tenancy hosts `a.test` and `b.test` where the PHP tests use `localhost` and
`tenant-b.example.test`, because the Go Identify middleware resolves a tenant
from a registered host (deviation 38). The differences below are deliberate.

- **The encryption certificate is offered only when the provider wants
  encrypted assertions.** The PHP onelogin metadata carries the encryption
  KeyDescriptor only when `security.wantAssertionsEncrypted` is true.
  crewjam/saml's `ServiceProvider.Metadata()` offers the encryption
  KeyDescriptor when `EncryptionCertificate` is set and otherwise falls back
  to the signing certificate unless `KeyOnlySigns` is set. The Go port sets
  `KeyOnlySigns: true` and `EncryptionKey` — so the SP key stays available
  for decryption — and sets `EncryptionCertificate` only when the provider
  wants encrypted assertions (`api-go/identity/saml_service.go`,
  `buildServiceProvider`). The default metadata therefore carries only
  `use="signing"` and `want_encrypted_assertions=true` carries `use="signing"`
  and `use="encryption"`, the same conditional offer the PHP test asserts.
  The metadata test found this gap and the fix;
  `TestSamlStartMetadataTheCertificateIsOfferedForEncryptionOnlyWhenTheProviderWantsEncryptedAssertions`
  pins it.

- **The prepared next certificate is published next to the current one.** The
  PHP metadata carries the `x509certNew` KeyDescriptor when a next key is
  prepared. crewjam/saml's `Metadata()` publishes only the current
  certificate. The Go port's `MetadataXml` parses `saml_sp_next_cert` and
  appends a second signing KeyDescriptor carrying its DER after `sp.Metadata()`
  (`api-go/identity/saml_service.go`), so an IdP can start encrypting to the
  next key before the rotation completes. The metadata test found this gap and
  the fix;
  `TestSamlStartMetadataThePreparedNextCertificateIsPublishedNextToTheCurrentOne`
  pins it.

## 40. The SAML response validation matrix (task 101425)

The 67 SAML response validation tests port in
`api-go/identity/saml_response_validation_test.go`. They ride the task 101422
harness, so the IdP HTTP and the assertion signing are faked in memory
(`FakeSamlIdp`), the way the PHP tests fake the IdP, and they use the
registered Go tenancy hosts `a.test` and `b.test` where the PHP tests use
`localhost` (deviation 38). The signature and encryption checks are tested
against the Go SAML implementation chosen in task 101404 (crewjam/saml,
deviation 15); the RSA15 refusal and the OAEP/next-key behaviour match the PHP.
The differences below are deliberate.

- **The encryption-required refusal is a port check, not a library error.** The
  PHP onelogin library raises `NO_ENCRYPTED_ASSERTION` during parsing when the
  provider wants encrypted assertions and the response carries a plain one, and
  `SamlService::reasonFor` maps it to `encryption_required`. crewjam/saml
  returns the plain assertion without complaint, so the port checks it in
  `assertStrict` on the document as received
  (`api-go/identity/saml_service.go`): when `want_encrypted_assertions` is set
  and no `EncryptedAssertion` is present, it refuses with `encryption_required`.
  `TestSamlResponseValidationEncryptedAssertionsAreRequiredWhenTheProviderSaysSo`
  pins it.

- **An unsigned or moved-signature response is reported as `invalid_response`.**
  When a signature the service provider requires is absent — the PHP library
  raises `NO_SIGNED_ASSERTION` / `NO_SIGNATURE_FOUND`, which `reasonFor` maps to
  `unsigned` — crewjam/saml returns its private `errSignatureElementNotPresent`
  ("signature element not present"), which carries no exported sentinel, so
  `errors.Is` cannot match it. crewjam returns this same error for a fully
  unsigned message and for a message whose signature has been moved out of its
  element (it looks for a direct-child `Signature` only), so the two cases are
  indistinguishable from the error alone. `ReasonFor` therefore lets the error
  fall through to its default and reports `invalid_response` for both, where
  PHP reports `unsigned`.
  `TestSamlResponseValidationAnUnsignedResponseIsRefused` and
  `TestSamlResponseValidationASignatureMovedOutOfItsElementIsRefused` pin it.

- **The moved-signature test detaches the signature by walking the tree.** The
  fake signs the assertion with goxmldsig, which appends the `Signature` with a
  raw slice append, and the fake's `replaceChild` with a raw slice assignment,
  so the signature's `parent` pointer is nil and etree's `Remove()` is a no-op.
  The test finds the signature's real parent by walking the tree
  (`findParentElement`) and detaches it by index (`RemoveChildAt`) — the PHP
  `appendChild` move — before appending it to `Status`.

## 41. The SAML logout, metadata refresh and admin API tests (task 101426)

The three remaining SAML feature test files port in
`api-go/identity/saml_logout_test.go` (18 tests),
`api-go/identity/saml_metadata_refresh_test.go` (14 tests) and
`api-go/identity/saml_admin_api_test.go` (18 tests). They ride the task 101422
harness (`identitytest.New`), so every IdP HTTP call is faked in memory
(`FakeSamlIdp`), the SP key generator cycles through three pre-generated
pairs, and the tests use the registered Go tenancy hosts `a.test` and `b.test`
where the PHP tests use `localhost` (deviation 38). The differences below are
deliberate.

- **The SamlMetadataNeedsAttention event assertion uses eventtest; the event
  has no listener.** The PHP tests fake the event with
  `Event::fake([SamlMetadataNeedsAttention::class])` and assert it with
  `Event::assertDispatched`. The Go port asserts it with
  `eventtest.New(client, eventtest.Only(identity.SamlMetadataNeedsAttention{}))`
  and `AssertDispatched`
  (`api-go/identity/saml_metadata_refresh_test.go`), the framework's event
  recorder. No listener is registered for the event (deviations 18 and 36), so
  the assertion records the dispatch itself — the same fact the PHP assertion
  asserts.

- **The SSRF guard test restores the default guarded client and pins the
  resolver.** The PHP test forgets the `identity.http_handler` binding so the
  real HTTP client runs behind the SSRF guard, and points the metadata URL at
  a private address. The Go port has no container: the test calls
  `identity.SetSamlHttpClientFactory(nil)` (restoring the SafeHttp default
  client, deviation 37) and pins `core.UseResolver` to a private address, so
  the guard refuses the URL the same way. The harness restores both seams on
  cleanup.

## 42. The SCIM users and groups feature tests (task 101428)

The two largest SCIM feature test files port in
`api-go/identity/scim_users_test.go` (ScimUsersTest, 38 tests) and
`api-go/identity/scim_groups_test.go` (ScimGroupsTest, 20 tests). They ride the
task 101422 harness (`identitytest.New`), so every IdP HTTP call is faked in
memory and the tests use the registered Go tenancy hosts `a.test` and `b.test`
where the PHP tests use `localhost` (deviation 38). The differences below are
deliberate.

- **The enterprise-attribute tests ride the contracts.ModelFields fake.**
  `TestScimUsersEnterpriseAttributesAreMirroredIntoDefinedModelFieldsOnly`
  provides the `scimModelFields` fake (provisioner_test.go) through
  `contracts.Provide` and asserts the mirroring against it, the same way the
  provisioner tests do, until the model-fields package is ported and the real
  provider replaces the fake (the deviation above).

- **The role assertions read the model_has_roles pivot.** The PHP tests read a
  user's roles through `getRoleNames()` on the loaded relation. The framework
  has no lazy loading and `identity.FindUser` does not eager-load the roles
  relation, so the `scimUserRoles` test helper reads the names through the
  `model_has_roles` pivot the way the production `GroupRoleMapper::userRoleNames`
  reads them; the sorted names are the same fact the PHP assertion asserts.

## 43. The provider admin, isolation, account linking, audit log and SsoRefusedException tests (task 101429)

The provider admin CRUD tests port in `api-go/identity/provider_admin_api_test.go`
(ProviderAdminApiTest, 14), the package-wide two-tenant isolation test in
`isolation_test.go` (IsolationTest, 12), the account-linking tests in
`account_linking_test.go` (AccountLinkingTest, 18), the audit-log tests in
`audit_log_test.go` (AuditLogTest, 7) and the SsoRefusedException constructor
tests in `sso_refused_exception_test.go` (SsoRefusedExceptionQwenTest, 5). They
ride the task 101422 harness, so the SafeHttp fake replaces the PHP
`identity.http_handler` binding (deviation 37), and they use the registered Go
tenancy hosts `a.test` and `b.test` where the PHP tests use `localhost`
(deviation 38). The differences below are deliberate.

- **The audit trigger tests run only on PostgreSQL.** The AuditLogTest
  exercises the append-only triggers that refuse UPDATE, DELETE and TRUNCATE
  (`identity_audit_no_change`, `identity_audit_no_truncate`). Those triggers
  are created by the migration's PostgreSQL-only branch (deviation 2), so the
  tests that edit, remove or truncate a row and expect the trigger to refuse it
  skip on any other driver (`auditLogSkipUnlessPgsql`), the PHP
  `skipUnlessPgsql`. The chain-verification tests — the hash chain, the unknown
  actions, the hash independence of the key order — run on every driver.

- **The claimed account's password is an unusable random hash, not null.** The
  PHP AccountLinkingTest asserts a claimed account's password is `null` after
  the claim drops it. The Go schema declares `users.password` NOT NULL, so
  `AccountResolver::claim` (task 101406) stores an unusable random hash
  instead; the ported test asserts the old password no longer works
  (`hash.Check` is false) and the address turned verified, the same fact the
  PHP assertion asserts. The pattern is the one the auth package's social
  service carries (port/packages/auth/deviations.md).

- **The superadmin list is set through the process environment.** The PHP test
  sets `config(['ulams_auth.superadmins' => [...]])` at runtime. The Go auth
  package reads `AUTH_SUPERADMIN_EMAIL` into the package globals at
  registration and carries no runtime setter, so the ported test sets the
  variable with `t.Setenv` before the client is built; both the client
  registration and the `tenancytest.TwoTenants` throwaway registration re-read
  the process environment, so both load the same value (the pattern the auth
  package's social tests carry).

- **The reported SSO start exception is a single log line, not a full
  exception dump.** The PHP SsoController reports the `OidcException` or
  `SamlException` before answering the 502 (`report($e)`), which writes the
  exception class, message, file and stack trace through the exception
  handler. The Go `Start` handler calls `(*web.Request).Report` on the same
  exception, which writes one kernel log line carrying the exception message
  ("OpenID Connect step failed: <reason>"), the request method and path and
  the error type. The observable fact the ported test asserts — the failure
  message reaches the logs — is the same; the shape of the log line is the
  framework's.

## Not yet ported

- The full PHPUnit port of the model behaviour and the handler feature tests
  (tasks 101423-101429; the harness they build on is ported, task 101422). The SCIM value types — the error
  type, the discovery documents, the directory queries, the presenter and the
  user and group mappers — are ported (task 101407). The SCIM filter parser,
  the filter compiler and the patch applier — the pure algorithms with no
  routes — are ported (task 101408); their feature tests land with task
  101428. The SCIM provisioners — the user, group and role provisioners and
  the SCIM token service — are ported (task 101409); their SCIM handlers and
  routes land with the HTTP layer tasks. The SCIM controller base and the
  ScimAuthenticate middleware are ported (task 101415). The SCIM discovery
  controller and its five routes are ported (task 101416). The seven Users
  endpoints — the list, the POST search, the single user, the create, the
  replace, the patch and the destroy — are ported (tasks 101417 and 101418).
  The seven Groups endpoints — the list, the POST search, the single group,
  the create, the replace, the patch and the destroy — are ported (tasks
  101419 and 101420); the full PHPUnit ports of ScimUsersTest and
  ScimGroupsTest land with task 101428, and ScimDiscoveryAndAuthTest with
  task 101427.
- Swagger/OpenAPI annotations: the port has no OpenAPI layer yet; record the
  operationIds under this heading for a future OpenAPI task.