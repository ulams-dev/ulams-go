# Review: api-go/identity (task 101499)

Review of the whole `identity` package port against the PHP source
(`api/packages/identity`), the inventory (`port/packages/identity/inventory.md`)
and the deviations file (`port/packages/identity/deviations.md`). This is the
last task of the package.

## 1. Routes

Every route in the inventory's route table exists in `api-go/identity/routes.go`
with the same path, verb, middleware, throttle and permission:

- **Public sign-in group** (`throttle:ulams-identity`, per IP): the four
  `SsoController` routes (`/identity/providers`, `/identity/sso/{slug}/start`,
  `/identity/oidc/{slug}/callback`, `/identity/sso/exchange`) and the four
  `SamlController` routes (`/identity/saml/{slug}/metadata`,
  `/identity/saml/{slug}/acs`, GET+POST `/identity/saml/{slug}/slo`). The
  throttle is `auth.TenantThrottle{Bucket: "ulams-identity"}` with the config's
  `PublicRateLimit` (30/min), the house counterpart of the PHP named limiter
  (deviation 25/36).
- **Authenticated sign-out**: POST `/identity/saml/{slug}/logout` behind
  `passport.Auth` and the same throttle (deviation 26).
- **Admin group** (`auth:api`, `throttle:ulams-identity-admin`): the seven
  provider routes behind `identity_provider_manage`, the three SCIM token
  routes behind `identity_scim_manage`, the two audit routes behind
  `identity_audit_read`. The three permission groups carry the same throttle
  (`AdminRateLimit`, 60/min). The permission check rides on
  `permissions.Require` middleware instead of the controller's `can()` call —
  the generic 403 body is a recorded deviation (27, 29).
- **SCIM group** (`ScimAuthenticate`, `auth:api`): all nineteen routes — the
  five discovery endpoints, the seven Users endpoints and the seven Groups
  endpoints — in the PHP routes.php order. The static `.search` routes win over
  the `{id}` parameter by specificity (deviations 31-35).
- **The `config('ulams_identity.enabled')` guard**: `Package.Register`
  registers the public sign-in group (`routes`) and the SCIM group
  (`scimRoutes`) only when the config carries the enabled value; the admin
  group stays registered whatever the config carries, the PHP split
  (deviations 25, 27, 31). Verified in `api-go/identity/package.go`.

The acs/slo origin exemption rides on the core package's
`ulams.core.security.origin_exempt` list (`api-go/core/config.go:56-57`), the
same config reference the PHP routes rely on (deviation 26). The SCIM token
scopes entry (`api/scim/*` → `scim` area) exists in the auth package's token
scopes map (`api-go/auth/token_scopes_data.go:57`).

## 2. Migrations and models

All five PHP migrations have Go counterparts in
`api-go/identity/migrations/migrations.go` under the same names, with the same
tables, columns, types, nullability, defaults, unique constraints and indexes:

1. `identity_providers` + `identity_links` (2026_10_26_100000) — including
   the `(provider_id, subject)` and `(provider_id, user_id)` uniques and the
   cascading foreign keys.
2. `identity_audit` + `identity_audit_head` (2026_10_26_100100) — including
   the seeded head row and the PostgreSQL-only `identity_audit_immutable()`
   function and the `identity_audit_no_change` / `identity_audit_no_truncate`
   triggers, guarded on the Postgres dialect (deviation 2).
3. The SAML columns, `saml_replays` and `identity_sessions`
   (2026_10_28_100000) — including the `(provider_id, id_hash)` unique, the
   `token_id` unique and the two composite indexes.
4. `scim_user_id` (unique) and `identity_external_ids` (2026_11_02_100000) —
   including the three named uniques.
5. `scim_group_roles` (2026_11_03_100000).

Every migration guards on the table's (or column's) absence, so it is a no-op
against a database the PHP application already migrated.

The six models in `api-go/identity/models.go` map every column the inventory
names:

- `IdentityProvider` — the three hidden columns (`oidc_client_secret`,
  `saml_sp_key`, `saml_sp_next_key`) carry `json:"-"` (the PHP `$hidden`);
  the three secrets are `crypt.Encrypted[string]` (the PHP encrypted cast);
  the five array columns are `db.JSON[...]` (the PHP array cast); the three
  booleans are `bool`; the two datetimes are `*time.Time`; the `links`
  relation carries `foreign_key=provider_id` (deviation 6); `OwnsDomainOf`
  is the case-insensitive domain match.
- `IdentityLink`, `IdentityAudit`, `IdentitySession`, `ExternalId`,
  `SamlReplay` — every column mapped, nullable columns as pointers, the
  constants (`jit`/`email_trust`/`scim`, `user`/`group`) carried. `ExternalId`
  carries `deleted_at` as a plain pointer (the manual tombstone, not the
  SoftDeletes trait, as in PHP). `identity_audit_head` has no model, as in PHP.

The permission seeder (`seeder.go`) find-or-creates the admin role and the
three permissions on the api guard and grants all three to admin, the
`IdentityPermissionSeeder` port; it is registered as `identity:permissions`
(deviation 6).

## 3. Services

Every service in the inventory's Services section has a Go counterpart:

| PHP service | Go file |
|---|---|
| IdentityAuditLog | `audit.go` |
| AccountResolver | `account_resolver.go` |
| SsoLoginService | `sso_login_service.go` |
| ProviderService | `provider_service.go` |
| Oidc\OidcClient | `oidc_client.go` |
| Saml\SamlService | `saml_service.go` |
| Saml\SamlLogout | `saml_logout.go` |
| Saml\IdpMetadata | `idp_metadata.go` |
| Saml\SpKeyGenerator | `sp_key_generator.go` |
| Saml\SamlXml | `saml_xml.go` |
| Saml\SamlContext | `saml_context.go` |
| Saml\SamlAssertion | `saml_assertion.go` |
| Scim\ScimError | `scim_error.go` |
| Scim\Schemas | `scim_schemas.go` |
| Scim\ScimDirectory | `scim_directory.go` |
| Scim\UserMapper | `user_mapper.go` |
| Scim\GroupMapper | `group_mapper.go` |
| Scim\ScimPresenter | `scim_presenter.go` |
| Scim\FilterParser | `scim_filter_parser.go` |
| Scim\FilterCompiler | `scim_filter_compiler.go` |
| Scim\PatchApplier | `scim_patch_applier.go` |
| Scim\UserProvisioner | `user_provisioner.go` |
| Scim\GroupProvisioner | `group_provisioner.go` |
| Scim\GroupRoleMapper | `group_role_mapper.go` |
| Scim\ScimTokenService | `scim_token_service.go` |
| Support\Pkce | `pkce.go` |
| Support\Users | `users.go` |

The exceptions (`exceptions.go`), the event (`events.go`), the
ScimAuthenticate middleware (`middleware_scim_authenticate.go`) and the two
commands (`commands.go`: `identity:refresh-metadata`, `identity:prune`) are
ported too.

**Durable or in-process classification** (deviations 3, 18, 19, 36) is
complete: the package queues no jobs in PHP and none in Go — there is no
`jobs.go` and no queued listener. `AccountConfirmed` and
`SamlMetadataNeedsAttention` are dispatched synchronously with
`event.Dispatch` (in-process). The two commands are scheduled tasks
(`app.Commands` + `app.Schedule`, `DailyAt` + `WithoutOverlapping`, wrapped in
`tenancy.Each` so every tenant is visited), not queue jobs.

## 4. Third-party libraries

`port/DEPENDENCIES.md` records both choices with their licences:

- `github.com/golang-jwt/jwt/v5` v5.4.0 (MIT) — the OIDC ID-token validation
  (the PHP side uses `firebase/php-jwt` ^7.0). **Gap found and fixed by this
  review**: the entry listed only `api-go/passport` as user; it now records
  the identity OIDC use as well.
- `github.com/crewjam/saml` v0.6.5 (BSD-3-Clause) — the SAML service provider
  (the PHP side uses `onelogin/php-saml` ^4.3, LGPL-2.1, bundling
  `robrichards/xmlseclibs`). The transitive dependencies (`beevik/etree`,
  `goxmldsig`) are recorded with their licences.

## 5. Contracts usage

- `contracts.ModelFields` is used for the enterprise-attribute mirroring
  (`user_provisioner.go` `mirrorFields`): `contracts.Use[contracts.ModelFields]`
  with the `contracts.MissingError` guard answering "the academy defines no
  fields" while no package provides the contract; the ported tests provide a
  fake through `contracts.Provide` (deviation 24). Correct.
- The `identity | app/auth` import exception is recorded in
  `port/CONTRACTS.md` (the exceptions table, the identity row) and in
  deviations.md deviation 1. Correct.

## 6. Import boundary

Every `api-go/identity` source file imports only the allowed set: the
framework (`go.laravel.com/...`), the standard library, `app/compat`,
`app/tenancy`, `app/passport`, `app/permissions`, `app/contracts`, `app/core`,
`app/models` and `app/auth` (the exception). The third-party imports
(`crewjam/saml` and its transitive `etree`/`goxmldsig`, `golang-jwt/jwt/v5`)
are the recorded dependencies. `github.com/google/uuid` appears only in test
files and in `identity/testing` (test support); the source models use the
standard-library `uuid` (deviation 6). Test-only imports (`app/tests`,
`app/tenancy/tenancytest`, `app/identity/testing`) stay inside the package's
own tree. No other `api-go` package is imported. Clean.

## 7. Test coverage

Every PHPUnit test file in the inventory's Tests table has a Go counterpart,
and the test counts match the inventory exactly:

| PHP file (tests) | Go file | Go tests |
|---|---|---|
| OidcLoginTest (20) | oidc_login_test.go | 20 |
| IdTokenValidationTest (27) | id_token_validation_test.go | 27 |
| DiscoveryTest (10) | discovery_test.go | 10 |
| StateTest (6) | state_test.go | 6 |
| AccountLinkingTest (18) | account_linking_test.go | 18 |
| IsolationTest (12) | isolation_test.go | 12 |
| ProviderAdminApiTest (14) | provider_admin_api_test.go | 14 |
| SamlAdminApiTest (18) | saml_admin_api_test.go | 18 |
| SamlLoginTest (1) | saml_login_test.go | 1 |
| SamlStartAndMetadataTest (12) | saml_start_metadata_test.go | 12 |
| SamlResponseValidationTest (67) | saml_response_validation_test.go | 67 |
| SamlLogoutTest (18) | saml_logout_test.go | 18 |
| SamlMetadataRefreshTest (14) | saml_metadata_refresh_test.go | 14 |
| ScimDiscoveryAndAuthTest (16) | scim_discovery_auth_test.go | 16 |
| ScimUsersTest (38) | scim_users_test.go | 38 |
| ScimGroupsTest (20) | scim_groups_test.go | 20 |
| ScimIsolationTest (5) | scim_isolation_test.go | 5 |
| AuditLogTest (7) | audit_log_test.go | 7 |
| PkceTest (2) | pkce_test.go | 2 |
| OidcExceptionQwenTest (3) | exceptions_test.go | 3 (+1 SamlException extra) |
| SsoRefusedExceptionQwenTest (5) | sso_refused_exception_test.go | 5 |
| SamlAssertionQwenTest (5) | saml_assertion_test.go | 5 |
| SamlSettingsTest (9) | saml_settings_test.go | 9 |
| ScimFilterParserTest (8) | scim_filter_parser_test.go | 8 |
| ScimPatchApplierTest (18) | scim_patch_applier_test.go | 18 |

Total: 374 Go tests against the PHP 373 — the one extra is
`TestSamlExceptionCarriesTheReason`, an addition, not a gap. The wiring tests
(`wiring_test.go`: config defaults, the two rate limiters, the schedule
entries, the prune command) cover the wiring beyond the PHP test files.

**The two-tenant isolation tests pass**: the twelve `TestIsolation*` tests
(IsolationTest) and the five `TestScim*` isolation tests (ScimIsolationTest)
were run by name and all pass (`ok app/identity 59.581s`).

## 8. Gaps found and fixed by this review

1. **DEPENDENCIES.md did not record the identity OIDC use of golang-jwt.**
   The entry listed only `api-go/passport`. Fixed: the entry now names
   `api-go/identity` and the OIDC ID-token validation.
2. **deviations.md "Not yet ported" was stale.** It listed the full PHPUnit
   port (tasks 101423-101429) and the SCIM handlers as not yet ported, while
   deviations 37-43 record them as ported and every test file exists. Fixed:
   the section now states that everything the inventory names is ported and
   keeps only the OpenAPI annotations as deferred work.

No larger gaps were found; no follow-up task file is needed.

## 9. Deviations and parity notes

All deliberate differences are recorded in `deviations.md` (43 entries). The
ones a reviewer should know:

- **Throttles** — the PHP named rate limiters become `auth.TenantThrottle`
  middleware (per tenant and IP/user), the same limits (deviations 25, 27, 36).
- **Permission checks** — the controller `can()` checks with specific
  messages become `permissions.Require` middleware with the generic 403
  (deviations 27, 29).
- **SCIM errors** — `application/scim+json` documents via the `web.Responder`
  interface, never the compat envelope (deviation 30).
- **The audit trigger tests run only on PostgreSQL** (deviation 43), as the
  triggers are PostgreSQL-only.
- **Claimed/JIT account passwords** — the Go schema declares
  `users.password` NOT NULL, so a claimed account gets an unusable random hash
  and a JIT user an empty string where PHP stores null (deviations 38, 43).
- **The Go OIDC client checks the `iat` claim**, the PHP client does not
  (deviation 38).
- **The sign-in responses carry `Cache-Control: no-store`**, the PHP tests
  assert `no-store, private` (deviation 38).
- **The audit hash normalises integer-valued floats** for self-consistency of
  the Go chain (deviation 9).

Parity (not deviations): the compat envelopes, the 403/422 shapes, the
pagination meta keys, the SCIM document shapes, the status codes and the JSON
field names match the PHP throughout.

## 10. Gate

The gate (`port/gates/go.sh && port/gates/file.sh
port/packages/identity/review.md REVIEW-COMPLETE`) passes: the package builds,
vets and its full test suite passes, and this file carries the marker.

REVIEW-COMPLETE