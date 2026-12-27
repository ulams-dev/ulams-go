# Inventory: `api/packages/identity`

PHP namespace `Ulams\Identity`. Registered in `api/config/app.php:182` as `Ulams\Identity\UlamsIdentityServiceProvider::class`. Config key `ulams_identity` (published tag `ulams_identity.config`). No `composer.json` of its own; autoloaded from `api/composer.json`.

## Summary

The identity package gives every tenant single sign-on (Phase 6.3): OpenID Connect and SAML 2.0 login against per-tenant identity providers, with just-in-time account creation and strict e-mail linking (`src/Services/AccountResolver.php`, `src/Services/SsoLoginService.php`). It ships a SCIM 2.0 server (RFC 7643/7644) so an external directory (Entra ID, Okta, Keycloak) can provision users and groups through bearer tokens, map SCIM group membership to local roles, and deactivate or anonymise accounts (`src/Services/Scim/*`). SAML single logout works in both directions (`src/Services/Saml/SamlLogout.php`). Every meaningful change lands in a hash-chained, append-only audit trail that PostgreSQL triggers protect against UPDATE/DELETE/TRUNCATE (`src/Services/IdentityAuditLog.php`, migration `2026_10_26_100100`). The package registers two daily scheduled commands (`identity:refresh-metadata`, `identity:prune`) and two rate limiters. 60 source files (~7,900 lines) and 31 test files (~6,400 lines, 373 test methods); all outbound HTTP in tests is faked in memory, so no test needs an external service.

## Routes

All paths are relative to the API root. "Perm" is the permission checked inside the controller via `$request->user()->can(...)` (no Laravel policies are used; `AccessDeniedHttpException` on failure). Public and SCIM route groups are skipped entirely when `config('ulams_identity.enabled')` is false.

### Public sign-in (group middleware `throttle:ulams-identity`, per IP)

| Method | Path | Controller@method | Middleware | Perm |
|---|---|---|---|---|
| GET | api/identity/providers | SsoController@providers | throttle:ulams-identity | — |
| GET | api/identity/sso/{slug}/start | SsoController@start | throttle:ulams-identity | — |
| GET | api/identity/oidc/{slug}/callback | SsoController@callback | throttle:ulams-identity | — |
| POST | api/identity/sso/exchange | SsoController@exchange | throttle:ulams-identity | — |
| GET | api/identity/saml/{slug}/metadata | SamlController@metadata | throttle:ulams-identity | — |
| POST | api/identity/saml/{slug}/acs | SamlController@acs | throttle:ulams-identity | — |
| GET,POST | api/identity/saml/{slug}/slo | SamlController@slo | throttle:ulams-identity | — |

`api/identity/saml/*/acs` and `api/identity/saml/*/slo` are listed in the core package's `ulams.core.security.origin_exempt` (`api/packages/core/src/config.php:49-50`) so the IdP's cross-origin browser POST passes the trusted-origin middleware.

### Authenticated sign-out (group middleware `auth:api`, `throttle:ulams-identity`)

| Method | Path | Controller@method | Middleware | Perm |
|---|---|---|---|---|
| POST | api/identity/saml/{slug}/logout | SamlController@logout | auth:api, throttle:ulams-identity | — |

### Admin (group middleware `auth:api`, `throttle:ulams-identity-admin`, per user)

| Method | Path | Controller@method | Middleware | Perm |
|---|---|---|---|---|
| GET | api/admin/identity/providers | ProviderController@index | auth:api, throttle:ulams-identity-admin | identity_provider_manage |
| POST | api/admin/identity/providers | ProviderController@store | auth:api, throttle:ulams-identity-admin | identity_provider_manage |
| GET | api/admin/identity/providers/{provider} | ProviderController@show | auth:api, throttle:ulams-identity-admin | identity_provider_manage |
| PUT | api/admin/identity/providers/{provider} | ProviderController@update | auth:api, throttle:ulams-identity-admin | identity_provider_manage |
| DELETE | api/admin/identity/providers/{provider} | ProviderController@destroy | auth:api, throttle:ulams-identity-admin | identity_provider_manage |
| POST | api/admin/identity/providers/{provider}/metadata/refresh | ProviderController@refreshMetadata | auth:api, throttle:ulams-identity-admin | identity_provider_manage |
| POST | api/admin/identity/providers/{provider}/sp-keys/rotate | ProviderController@rotateSpKeys | auth:api, throttle:ulams-identity-admin | identity_provider_manage |
| GET | api/admin/identity/providers/{provider}/scim-tokens | ScimTokenController@index | auth:api, throttle:ulams-identity-admin | identity_scim_manage |
| POST | api/admin/identity/providers/{provider}/scim-tokens | ScimTokenController@store | auth:api, throttle:ulams-identity-admin | identity_scim_manage |
| DELETE | api/admin/identity/providers/{provider}/scim-tokens/{token} | ScimTokenController@destroy | auth:api, throttle:ulams-identity-admin | identity_scim_manage |
| GET | api/admin/identity/audit | AuditController@index | auth:api, throttle:ulams-identity-admin | identity_audit_read |
| GET | api/admin/identity/audit/verify | AuditController@verify | auth:api, throttle:ulams-identity-admin | identity_audit_read |

### SCIM 2.0 server (group middleware `ScimAuthenticate`, `auth:api`; per-token rate limit inside the middleware)

`ScimAuthenticate` (`src/Http/Middleware/ScimAuthenticate.php`) accepts only a Passport token of kind `scim` bound to one provider (found via `identity_providers.scim_user_id`), answers failures in the SCIM error format with `Content-Type: application/scim+json`, and rate-limits per token (`ulams_identity.scim.rate_limit` per minute).

| Method | Path | Controller@method | Middleware | Perm |
|---|---|---|---|---|
| GET | api/scim/v2/ServiceProviderConfig | ScimDiscoveryController@config | ScimAuthenticate, auth:api | — (SCIM token) |
| GET | api/scim/v2/ResourceTypes | ScimDiscoveryController@resourceTypes | ScimAuthenticate, auth:api | — |
| GET | api/scim/v2/ResourceTypes/{id} | ScimDiscoveryController@resourceType | ScimAuthenticate, auth:api | — |
| GET | api/scim/v2/Schemas | ScimDiscoveryController@schemas | ScimAuthenticate, auth:api | — |
| GET | api/scim/v2/Schemas/{id} | ScimDiscoveryController@schema | ScimAuthenticate, auth:api | — |
| GET | api/scim/v2/Users | ScimUsersController@index | ScimAuthenticate, auth:api | — |
| POST | api/scim/v2/Users | ScimUsersController@store | ScimAuthenticate, auth:api | — |
| POST | api/scim/v2/Users/.search | ScimUsersController@search | ScimAuthenticate, auth:api | — |
| GET | api/scim/v2/Users/{id} | ScimUsersController@show | ScimAuthenticate, auth:api | — |
| PUT | api/scim/v2/Users/{id} | ScimUsersController@replace | ScimAuthenticate, auth:api | — |
| PATCH | api/scim/v2/Users/{id} | ScimUsersController@patch | ScimAuthenticate, auth:api | — |
| DELETE | api/scim/v2/Users/{id} | ScimUsersController@destroy | ScimAuthenticate, auth:api | — |
| GET | api/scim/v2/Groups | ScimGroupsController@index | ScimAuthenticate, auth:api | — |
| POST | api/scim/v2/Groups | ScimGroupsController@store | ScimAuthenticate, auth:api | — |
| POST | api/scim/v2/Groups/.search | ScimGroupsController@search | ScimAuthenticate, auth:api | — |
| GET | api/scim/v2/Groups/{id} | ScimGroupsController@show | ScimAuthenticate, auth:api | — |
| PUT | api/scim/v2/Groups/{id} | ScimGroupsController@replace | ScimAuthenticate, auth:api | — |
| PATCH | api/scim/v2/Groups/{id} | ScimGroupsController@patch | ScimAuthenticate, auth:api | — |
| DELETE | api/scim/v2/Groups/{id} | ScimGroupsController@destroy | ScimAuthenticate, auth:api | — |

## Models

### IdentityProvider (`src/Models/IdentityProvider.php`)

Table `identity_providers`, UUID primary key (`HasUuids`). Constants `OIDC='oidc'`, `SAML='saml'`. `$guarded=[]`, `$hidden=['oidc_client_secret','saml_sp_key','saml_sp_next_key']`.

Columns (from migrations): `id` uuid PK; `slug` string(64) unique; `name` string(120); `protocol` string(16); `enabled` boolean default false; `email_domains` json nullable; `trust_email` boolean default false; `jit_enabled` boolean default true; `default_role` string(16) default 'student'; `oidc` json nullable; `oidc_client_secret` text nullable (encrypted); `oidc_secret_hint` string(8) nullable; `last_login_at` timestamp nullable; `last_error` string(255) nullable; `created_at`/`updated_at`; `saml` json nullable; `saml_idp_certs` json nullable; `saml_sp_key` text nullable (encrypted); `saml_sp_cert` text nullable; `saml_sp_next_key` text nullable (encrypted); `saml_sp_next_cert` text nullable; `metadata_refreshed_at` timestamp nullable; `scim_user_id` unsignedBigInteger nullable unique; `scim_group_roles` json nullable.

Casts: `enabled`,`trust_email`,`jit_enabled` boolean; `email_domains`,`oidc`,`saml`,`saml_idp_certs`,`scim_group_roles` array; `oidc_client_secret`,`saml_sp_key`,`saml_sp_next_key` encrypted; `metadata_refreshed_at`,`last_login_at` datetime.

Relations: `links()` HasMany → IdentityLink (this package), FK `provider_id`. No soft deletes, no scopes, no observers.

Method: `ownsDomainOf(string $email): bool` — whether the e-mail's domain is in `email_domains` (case-insensitive).

### IdentityLink (`src/Models/IdentityLink.php`)

Table `identity_links`. Constants `JIT='jit'`, `EMAIL_TRUST='email_trust'`, `SCIM='scim'`. `$guarded=[]`.

Columns: `id` bigIncrements; `provider_id` uuid FK→identity_providers cascadeOnDelete; `user_id` unsignedBigInteger FK→users cascadeOnDelete (users table lives in the auth package); `subject` string(255); `email_at_link` string(255) nullable; `linked_via` string(24); timestamps. Unique `(provider_id, subject)` and `(provider_id, user_id)`.

Relations: `provider()` BelongsTo → IdentityProvider (this package). No casts, no soft deletes, no scopes, no observers.

### IdentityAudit (`src/Models/IdentityAudit.php`)

Table `identity_audit`. `$timestamps=false`, `$guarded=[]`. Written only by `IdentityAuditLog`.

Columns: `id` bigIncrements; `actor` string(16); `actor_id` unsignedBigInteger nullable; `provider_id` uuid nullable index; `action` string(48) index; `subject_type` string(32) nullable; `subject_id` string(64) nullable; `data` json nullable; `ip` string(64) nullable; `user_agent` string(255) nullable; `request_id` string(64) nullable; `created_at` timestamp(6) index; `prev_hash` string(64); `hash` string(64).

Casts: `data` array, `created_at` datetime. No relations, no soft deletes, no scopes, no observers.

Companion table `identity_audit_head` (no Eloquent model; raw `DB::table` access): `id` unsignedSmallInteger PK, `last_id` unsignedBigInteger default 0, `last_hash` string(64) default 64 zeros; one row (id=1) serialises writers via `lockForUpdate`. PostgreSQL-only triggers `identity_audit_no_change` (BEFORE UPDATE OR DELETE) and `identity_audit_no_truncate` (BEFORE TRUNCATE) call `identity_audit_immutable()` which raises an exception, making the table append-only.

### IdentitySession (`src/Models/IdentitySession.php`)

Table `identity_sessions`. `$timestamps=false`, `$guarded=[]`. Maps a Passport token to the IdP session behind it (single logout).

Columns: `id` bigIncrements; `provider_id` uuid FK→identity_providers cascadeOnDelete; `user_id` unsignedBigInteger FK→users cascadeOnDelete; `token_id` string(100) unique; `name_id` string(512); `name_id_format` string(255) nullable; `session_index` string(255) nullable; `created_at` timestamp nullable; `ended_at` timestamp nullable; `logout_request_hash` string(64) nullable index; `logout_return_to` text nullable. Indexes `(provider_id, name_id)` and `(provider_id, session_index)`.

Casts: `created_at`,`ended_at` datetime. No relations, no soft deletes, no scopes, no observers.

### ExternalId (`src/Models/ExternalId.php`)

Table `identity_external_ids`. Constants `USER='user'`, `GROUP='group'`. `$guarded=[]`. The SCIM identity of one local user or group at one provider.

Columns: `id` bigIncrements; `provider_id` uuid FK→identity_providers cascadeOnDelete; `resource_type` string(8); `local_id` unsignedBigInteger; `external_id` string(255) nullable; `user_name` string(255) nullable; `user_name_key` string(255) nullable; `source` string(8) default 'scim'; `meta` json nullable; `deleted_at` timestamp nullable; timestamps. Unique: `(provider_id, resource_type, local_id)` named `identity_external_ids_local`, `(provider_id, resource_type, external_id)` named `identity_external_ids_external`, `(resource_type, user_name_key)` named `identity_external_ids_user_name`.

Casts: `meta` array, `deleted_at` datetime. Note: `deleted_at` is a plain timestamp column used as a manual tombstone — the model does **not** use the `SoftDeletes` trait; queries filter `whereNull('deleted_at')` explicitly.

Relations: `provider()` BelongsTo → IdentityProvider (this package). No scopes, no observers.

### SamlReplay (`src/Models/SamlReplay.php`)

Table `saml_replays`. `$timestamps=false`, `$guarded=[]`. One row per accepted assertion/logout-request id so a signed message cannot be replayed.

Columns: `id` bigIncrements; `provider_id` uuid FK→identity_providers cascadeOnDelete; `id_hash` string(64) (sha256 of the message id, never stored raw); `expires_at` timestamp index. Unique `(provider_id, id_hash)`.

Casts: `expires_at` datetime. No relations, no soft deletes, no scopes, no observers.

## Migrations

In order (all under `database/migrations/`):

1. `2026_10_26_100000_create_identity_providers_table.php` (60 lines) — creates `identity_providers` and `identity_links`.
2. `2026_10_26_100100_create_identity_audit_tables.php` (64 lines) — creates `identity_audit` and `identity_audit_head` (seeds the head row); on PostgreSQL creates the immutable trigger function and two triggers.
3. `2026_10_28_100000_add_saml_to_identity_providers.php` (69 lines) — alters `identity_providers` (adds `saml`, `saml_idp_certs`, `saml_sp_key`, `saml_sp_cert`, `saml_sp_next_key`, `saml_sp_next_cert`, `metadata_refreshed_at`); creates `saml_replays` and `identity_sessions`.
4. `2026_11_02_100000_create_scim_tables.php` (54 lines) — alters `identity_providers` (adds `scim_user_id` unsignedBigInteger nullable unique); creates `identity_external_ids`.
5. `2026_11_03_100000_add_scim_group_roles_to_identity_providers.php` (25 lines) — alters `identity_providers` (adds `scim_group_roles` json nullable).

Seeder: `database/seeders/IdentityPermissionSeeder.php` (20 lines) — `findOrCreate`s the three permissions (guard `api`) and gives them to the `admin` role.

## Services

Public classes other code calls. "Contract" lists implemented interfaces (none of these services implement a contract; they depend on auth-package contracts).

### `Services\IdentityAuditLog` (final, `src/Services/IdentityAuditLog.php`, 152 lines)
- `record(string $action, array $context = []): IdentityAudit` — appends one hash-chained row inside a transaction; locks the head row; validates `$action` against `ACTIONS`.
- `verify(): array{ok,checked,broken_id,reason}` — recomputes the whole chain and compares the head.
- `hashOf(string $prev, array $row): string` (static) — sha256 of prev_hash + canonical JSON of the row fields.
- Constants `ACTIONS` (26 action codes) and `ACTORS` (`user`,`scim`,`hris`,`system`,`idp`).

### `Services\AccountResolver` (`src/Services/AccountResolver.php`, 195 lines)
- `resolve(IdentityProvider $provider, string $subject, array $claims, int $attempt = 0): array{user,created,linked_via}` — turns a verified identity into a local user: existing link → that user; no link + no local account → JIT-create a student; no link + local account → link by e-mail only when the provider is trusted for the domain, the address is verified, and the account is not privileged; refuses inactive/deleted. Dispatches `AccountConfirmed` when claiming an unconfirmed account. Depends on `Ulams\Auth\Services\Contracts\UserServiceContract`.

### `Services\SsoLoginService` (`src/Services/SsoLoginService.php`, 357 lines)
- `provider(string $slug): ?IdentityProvider` — enabled provider by slug.
- `start(IdentityProvider, string $host, string $callbackUrl, ?string $returnTo, ?string $challenge): string` — OIDC: discovery, nonce+PKCE, login state, returns the authorization URL.
- `startSaml(IdentityProvider, SamlContext, ?string $returnTo, ?string $challenge): string` — SAML: signed AuthnRequest over redirect binding, state as RelayState.
- `handleCallback(string $slug, ?string $state, ?string $code, ?string $providerError, string $host): string` — finishes OIDC callback, returns the browser URL.
- `handleAcs(string $slug, SamlContext, ?string $relayState, ?string $samlResponse): string` — validates the SAML response, resolves the account, records SHA-1 acceptance.
- `exchange(string $code, string $verifier, string $host): array{token}` — redeems the one-time code for a Passport token; records the IdentitySession (SAML).
- Depends on `LoginHandoffService`, `ReturnUrlPolicy`, `OidcClient`, `SamlService`, `AccountResolver`, `IdentityAuditLog`, `AuthServiceContract` (all auth/core except the identity ones).

### `Services\ProviderService` (`src/Services/ProviderService.php`, 460 lines)
- `create(array $data): IdentityProvider` — enforces `max_providers`; for SAML imports metadata and generates the SP key pair before the transaction; audits.
- `update(IdentityProvider, array $data): IdentityProvider` — applies changes, re-imports SAML metadata when sent; audits.
- `delete(IdentityProvider): void` — revokes SCIM tokens, deletes (links cascade), audits.
- `refreshMetadata(IdentityProvider, bool $acceptChanges = false, string $actor = 'system'): array{status,added,removed,reason}` — fetches IdP metadata; adds new certificates, removes only unpublished ones while a trusted one stays; entity-id/cert-set changes need an administrator; dispatches `SamlMetadataNeedsAttention`.
- `rotateSpKeys(IdentityProvider, string $step): array{fingerprint,step}` — `prepare` generates and publishes the next pair; `promote` activates it; audits.

### `Services\Oidc\OidcClient` (`src/Services/Oidc/OidcClient.php`, 393 lines)
- `discover(IdentityProvider, bool $refresh = false): array` — cached, validated discovery document (issuer exact, https endpoints, PKCE S256).
- `authorizationUrl(IdentityProvider, string $redirectUri, string $state, string $nonce, string $codeVerifier): string`.
- `exchangeCode(IdentityProvider, string $code, string $redirectUri, string $codeVerifier): array` — token request (secret in header or body per `token_auth`).
- `validateIdToken(IdentityProvider, string $idToken, string $expectedNonce): array` — algorithm allow-list (RS/PS/ES, no none/HMAC), JWKS key fit, iss/aud/azp/exp/iat/nbf/nonce/sub checks.
- `mergeUserInfo(IdentityProvider, array $claims, ?string $accessToken): array` — optional userinfo, subject must match.
- Constant `ALGORITHMS`. All outbound calls go through `Ulams\Core\Http\SafeHttp` (SSRF guard); a test seam `identity.http_handler` can replace the HTTP handler.

### `Services\Saml\SamlService` (`src/Services/Saml/SamlService.php`, 428 lines)
- `spUrls(IdentityProvider, SamlContext): array` — entity/ACS/SLO/metadata URLs.
- `settingsArray(IdentityProvider, SamlContext, bool $nextKey = false, bool $spOnly = false): array` — onelogin/php-saml settings.
- `settings(IdentityProvider, SamlContext, bool $nextKey = false, bool $spOnly = false): Settings` — builds the library Settings, maps failures to fixed reasons.
- `assertConfigured(IdentityProvider): void` — refuses a SAML provider missing entity id, sso url, certificates or SP key pair.
- `metadataXml(IdentityProvider, SamlContext): string` — the SP metadata document.
- `beginLogin(IdentityProvider, SamlContext): array{id,redirect}` — prepares the AuthnRequest; the redirect closure signs and builds the URL.
- `validateResponse(IdentityProvider, SamlContext, ?string $encoded, string $requestId): SamlAssertion` — decodes, decrypts if needed, checks signature/algorithm/audience/destination/recipient/issuer/InResponseTo/freshness/replay.
- `remember(IdentityProvider, string $id, int $expiresAt): void` — stores a replay record.
- `pruneReplays(): int` — deletes expired replay records.
- `url(string $endpoint, array $parameters): string` (static), `reasonFor(?Throwable): string` (static).

### `Services\Saml\SamlLogout` (`src/Services/Saml/SamlLogout.php`, 351 lines)
- `initiate(IdentityProvider, SamlContext, string $tokenId, string $returnTo): ?string` — SP-initiated SLO: ends the local session, builds the signed LogoutRequest URL (null when the token is not from this provider or the IdP offers no SLO).
- `handle(IdentityProvider, SamlContext, Request $request): array{kind,redirect,revoked}` — SLO endpoint: IdP-initiated LogoutRequest (ends every token of the NameID/SessionIndex, answers with a signed LogoutResponse) or the IdP's LogoutResponse (redirects to the return URL). Verifies signatures, issuer, destination, freshness; a LogoutRequest is accepted once.

### `Services\Saml\IdpMetadata` (`src/Services/Saml/IdpMetadata.php`, 131 lines)
- `parse(string $xml, ?string $entityId = null): array` — reduces a metadata document to entity id, endpoints, name id format and certificates (via onelogin `IdPMetadataParser`).
- `fetch(string $url): string` — downloads metadata over SafeHttp (https, public addresses, size limit); honours the `identity.http_handler` test seam.
- `certificate(string $pemOrBody): array` (static) — stores a certificate: base64 body, sha256 fingerprint, validity; refuses weak (<2048-bit RSA) or broken ones.

### `Services\Saml\SpKeyGenerator` (`src/Services/Saml/SpKeyGenerator.php`, 32 lines)
- `generate(string $commonName): array{key,cert}` — openssl RSA key pair + self-signed certificate (size/validity from config).

### `Services\Saml\SamlXml` (final, `src/Services/Saml/SamlXml.php`, 217 lines) — static helpers
- `decode(?string $encoded, bool $inflate = false): string`, `assertNoDoctype(string $xml): void`, `load(string $xml): DOMDocument`, `xpath(DOMDocument): DOMXPath`, `assertAlgorithms(DOMDocument, bool $allowSha1): bool`, `assertEncryptionAlgorithms(DOMDocument): void`, `assertNoCommentsInValues(DOMDocument): void`, `fingerprint(string $pemOrBody): string`, `certBody(string $pem): string`.

### `Services\Saml\SamlContext` (final, `src/Services/Saml/SamlContext.php`, 93 lines)
- `fromRequest(Request): self` / `fromUrl(string): self` (static); `origin()`, `metadataUrl(string $slug)`, `acsUrl(string $slug)`, `sloUrl(string $slug)`, `path(string $slug, string $endpoint)`; `run(string $path, callable $call): mixed` — runs a library call that reads the current URL as if the request arrived at `$path` on this host (swaps `$_SERVER` and onelogin `Utils` state, restores after).

### `Services\Saml\SamlAssertion` (final, `src/Services/Saml/SamlAssertion.php`, 35 lines)
- `first(string ...$names): ?string` — first non-empty attribute value. Public readonly properties carry nameId, nameIdFormat, sessionIndex, attributes, usedSha1.

### `Services\Scim\ScimError` (final, `src/Services/Scim/ScimError.php`, 83 lines)
- Static constructors `invalidFilter`, `invalidSyntax`, `invalidPath`, `invalidValue`, `noTarget`, `mutability`, `uniqueness`, `tooMany`, `notFound`, `forbidden`, `preconditionFailed`; `toArray(): array`. Extends RuntimeException with `status`, `scimType`, `headers`.

### `Services\Scim\Schemas` (final, `src/Services/Scim/Schemas.php`, 147 lines)
- `serviceProviderConfig(string $base, ?string $docs): array`, `resourceTypes(string $base): array`, `schemas(string $base): array` (static). URN constants for User, Enterprise, Group, ListResponse, SearchRequest, ServiceProviderConfig, ResourceType, Schema.

### `Services\Scim\ScimDirectory` (final, `src/Services/Scim/ScimDirectory.php`, 71 lines)
- `users(IdentityProvider): Builder` / `groups(IdentityProvider): Builder` (static) — only the resources this provider provisioned (join on `identity_external_ids`, `deleted_at` null).
- `user(IdentityProvider, string $id): array{0:User,1:ExternalId}` / `group(...)` / `external(IdentityProvider, string $type, int $localId): ExternalId` (static) — 404 when not provisioned.

### `Services\Scim\UserMapper` (final, `src/Services/Scim/UserMapper.php`, 240 lines)
- `parse(array $doc, bool $requireSchema): array` / `toScim(User, ExternalId, string $base, array $groups = [], ?User $manager = null): array` / `version(array): string` / `sorted(array): array` / `string(mixed, string, int, bool = false): ?string` / `boolean(mixed, string): bool` (all static). Constants `ENTERPRISE_ATTRIBUTES`, `FIELD_MAP` (enterprise attribute → model field).

### `Services\Scim\GroupMapper` (final, `src/Services/Scim/GroupMapper.php`, 87 lines)
- `parse(array $doc, bool $requireSchema): array` / `toScim(Group, ExternalId, string $base, array $members): array` (static). Constant `MAX_MEMBERS = 10000`.

### `Services\Scim\ScimPresenter` (`src/Services/Scim/ScimPresenter.php`, 42 lines)
- `user(IdentityProvider, User, ExternalId, string $base): array` / `group(IdentityProvider, Group, ExternalId, string $base): array`.

### `Services\Scim\FilterParser` (final, `src/Services/Scim/FilterParser.php`, 231 lines)
- `parse(string $filter): array` — RFC 7644 filter parser; caps length (1000) and depth (16); operators eq/ne/co/sw/ew/gt/ge/lt/le; always throws `ScimError::invalidFilter` on bad input.

### `Services\Scim\FilterCompiler` (final, `src/Services/Scim/FilterCompiler.php`, 260 lines)
- `apply(Builder $query, array $node): void` — compiles a parsed filter node into Eloquent query constraints against a fixed attribute map.

### `Services\Scim\PatchApplier` (final, `src/Services/Scim/PatchApplier.php`, 439 lines)
- `apply(array $resource, array $body): array` — RFC 7644 PATCH operations (add/replace/remove, with/without path, schema URN prefixes, sub-attributes, value paths) plus Entra ID and Okta quirks; returns the changed representation, writes nothing.

### `Services\Scim\UserProvisioner` (`src/Services/Scim/UserProvisioner.php`, 318 lines)
- `create(IdentityProvider, array $in): array{0:User,1:ExternalId,2:string}` — creates, adopts (trusted provider) or revives a user; audits.
- `update(IdentityProvider, User, ExternalId, array $in): User` — applies SCIM changes through the auth domain services and model fields; audits.
- `delete(IdentityProvider, User, ExternalId): void` — deactivates (or anonymises per config), unlinks, keeps the learning record; audits.
- `assertManageable(User): void` — refuses administrators/superadministrators.
- Depends on `UserServiceContract`, `IdentityAuditLog`, `GroupProvisioner`, `ModelFields` facade.

### `Services\Scim\GroupProvisioner` (`src/Services/Scim/GroupProvisioner.php`, 188 lines)
- `create(IdentityProvider, array $in): array{0:Group,1:ExternalId}` — creates a managed group, resolves members; audits.
- `update(IdentityProvider, Group, ExternalId, array $in): Group` — renames/re-fills; audits.
- `delete(IdentityProvider, Group, ExternalId): void` — deletes the group, not the people; audits.
- `leaveAll(IdentityProvider, User): void` — removes a user from all groups of the provider (on deprovision).
- `visibleMembers(IdentityProvider, Group): array` — only members this provider provisioned.
- Depends on `UserGroupServiceContract`, `GroupRoleMapper`, `IdentityAuditLog`.

### `Services\Scim\GroupRoleMapper` (`src/Services/Scim/GroupRoleMapper.php`, 101 lines)
- `sync(IdentityProvider, User): void` — aligns the user's roles with the mapped groups they are in; only roles the mapping added are revoked; `admin` never mapped; audits grants/revocations.
- `resyncProvider(IdentityProvider): void` — re-syncs every provisioned user after a mapping change.
- Constant `MAPPABLE = [student, tutor]`. Depends on `IdentityAuditLog`, `Users`.

### `Services\Scim\ScimTokenService` (`src/Services/Scim/ScimTokenService.php`, 114 lines)
- `issue(IdentityProvider, string $name, int $days): IssuedToken` — Passport personal access token of kind `scim`, scope `scim:write`, held by the provider's passwordless service user; at most `MAX_ACTIVE = 2` active; max 365 days; audits.
- `list(IdentityProvider): Collection`, `find(IdentityProvider, string $tokenId): ?ApiTokenMeta`, `revoke(IdentityProvider, ApiTokenMeta): void`, `revokeAll(IdentityProvider): int`.
- Depends on `PersonalAccessTokenServiceContract`, `UserServiceContract`, `IdentityAuditLog`, `Users`.

### Support (`src/Support/`)
- `Pkce` (final) — `verifier()`, `challenge(string)`, `base64Url(string)` (static): RFC 7636 S256.
- `Users` (final) — `model(): string` (the configured `auth.providers.users.model`, default `Ulams\Auth\Models\User`), `withTrashed(): Builder`, `find(int|string $id): ?User` (static).

### Exceptions (`src/Exceptions/`)
- `OidcException` — RuntimeException with a `reason` code (19 constants: discovery_failed … subject_mismatch).
- `SamlException` — RuntimeException with a `reason` code (30 constants: too_large … certificate_weak).
- `SsoRefusedException` — RuntimeException with `reason` (link_required, email_required, email_unverified, account_unavailable, signup_disabled) and `detail`.

### Events (`src/Events/`)
- `SamlMetadataNeedsAttention` (final) — readonly `providerId`, `slug`, `reason`.

### Middleware (`src/Http/Middleware/ScimAuthenticate.php`)
- `handle(Request, Closure): Response` — described under Routes. Sets request attribute `ulams.scim.provider`.

## Events, listeners, jobs, commands, schedule

There are **no queued jobs, no `ShouldQueue` listeners and no `dispatch()->afterResponse()`** anywhere in the package (grep for `dispatch(|ShouldQueue|afterResponse|Bus::|Queue::` in `src/` returns nothing). All work is synchronous and in-process.

| What | Where | Listeners | Durable or in-process |
|---|---|---|---|
| `Ulams\Auth\Events\AccountConfirmed` dispatched via `event()` | `AccountResolver::claim()` (`src/Services/AccountResolver.php:142`) | `files` package `EventServiceProvider` (synchronous closure: adds the user's access to the `avatars/{id}` directory); `templates-email` package `AuthTemplatesServiceProvider` (registers an e-mail template) | In-process — synchronous `event()` dispatch inside the request; the listeners are plain synchronous closures/templates in other packages, nothing is queued |
| `Ulams\Identity\Events\SamlMetadataNeedsAttention` dispatched via `event()` | `ProviderService` (`src/Services/ProviderService.php:202,456`) | None registered anywhere in the codebase (only `Event::fake` in tests) | In-process — synchronous dispatch; no listener exists yet |

Artisan commands (registered in `UlamsIdentityServiceProvider::boot()`):

| Command | Class | Schedule | Durable or in-process |
|---|---|---|---|
| `identity:refresh-metadata {--provider=}` | `Console\RefreshMetadataCommand` (39 lines) | daily at `config('ulams_identity.saml.metadata_refresh_at', '03:30')`, `withoutOverlapping` | Scheduled task, not a queue job — in the Go port register it with the scheduler; it fetches IdP metadata over HTTP and writes certificates/audit rows |
| `identity:prune` | `Console\PruneIdentityCommand` (24 lines) | daily at `03:50`, `withoutOverlapping` | Scheduled task, not a queue job — deletes expired `saml_replays` rows and `identity_sessions` older than 60 days |

## Cross-package dependencies

### Packages this package uses

| Package | Classes used | For what | Kind of use |
|---|---|---|---|
| `auth` (`Ulams\Auth`) | `Models\User`, `Models\Group`, `Models\ApiTokenMeta`, `Models\LoginHandoffCode`, `Models\LoginHandoffState` | the local user/group/token models; FK targets of `identity_links.user_id` and `identity_sessions.user_id`; SCIM token metadata; login handoff rows | hard call (queries, relations, FK) |
| `auth` | `Dtos\UserSaveDto`, `Dtos\UserGroupDto` | create users / group memberships through the domain services | hard call (constructor args) |
| `auth` | `Services\Contracts\UserServiceContract`, `UserGroupServiceContract`, `PersonalAccessTokenServiceContract`, `AuthServiceContract` | create/update users and groups, issue/revoke tokens, create the login token | hard call (DI + method calls) |
| `auth` | `Services\LoginHandoffService`, `Support\ReturnUrlPolicy`, `Support\TokenContext`, `Support\IssuedToken` | signed single-use login state and one-time code; return-URL allow-list; token kind/scope resolution; issued-token value object | hard call |
| `auth` | `Events\AccountConfirmed` | dispatched when an unconfirmed account is claimed at sign-in | event |
| `auth` | `Http\Resources\LoginResource`, `ApiTokenResource`, `ApiTokenCreatedResource` | serialise the login token and SCIM token responses | hard call (response) |
| `auth` | `Exceptions\InvalidReturnUrlException`, `LoginHandoffException` | thrown/caught around return URLs and login state | hard call |
| `auth` | `UlamsAuthServiceProvider` | registered by the identity provider; `CONFIG_KEY` read for `superadmins` | hard call |
| `core` (`Ulams\Core`) | `Http\SafeHttp` | every outbound HTTP call (OIDC discovery/token/JWKS/userinfo, SAML metadata fetch) with the SSRF guard | hard call |
| `core` | `Enums\BasicEnum` | parent class of `IdentityPermissionEnum` | hard call (inheritance) |
| `core` | `Enums\UserRole` | role constants (admin, tutor, student) | hard call (constants) |
| `core` | `Http\Controllers\UlamsBaseController` | parent of the admin controllers (`sendResponse`/`sendError`) | hard call (inheritance) |
| `core` | config `ulams.core.security.origin_exempt` | exempts `api/identity/saml/*/acs` and `*/slo` from the trusted-origin middleware | config reference (defined in core, not in this package) |
| `model_fields` (`Ulams\ModelFields`) | `Facades\ModelFields` | mirrors SCIM enterprise attributes into matching model fields when provisioning users | hard call |
| `categories`, `templates` | service providers | only in `tests/TestCase.php` (test providers) | test-only |
| third-party | `Spatie\Permission\Models\Permission`, `Role` | permission seeder and tests | hard call |
| third-party | `Laravel\Passport\Passport` | tests set the client model; tokens are Passport tokens | hard call (tests) + runtime via auth package |

### Packages that use THIS package

No other package imports `Ulams\Identity\*` (grep across `api/packages/*/src` finds nothing). The package is wired only through `api/config/app.php:182`. Indirectly, the `files` and `templates-email` packages listen for `AccountConfirmed`, which this package dispatches.

## Third-party libraries

| Library | Used for | Where |
|---|---|---|
| `firebase/php-jwt` (^7.0) | JWT decode/verify of OIDC ID tokens, JWKS parsing (`JWK`) | `src/Services/Oidc/OidcClient.php`; tests |
| `onelogin/php-saml` (^4.3) | SAML 2.0: `Auth`, `AuthnRequest`, `LogoutRequest`, `LogoutResponse`, `Response`, `Settings`, `Constants`, `Utils`, `ValidationError`, `IdPMetadataParser` | `src/Services/Saml/SamlService.php`, `SamlLogout.php`, `IdpMetadata.php` |
| `robrichards/xmlseclibs` (indirect, via onelogin/php-saml) | `XMLSecurityDSig`, `XMLSecurityKey` — XML signature/digest work | `src/Services/Saml/SamlXml.php`, `SamlService.php`, `SamlLogout.php` |
| `spatie/laravel-permission` (^6.3) | `Permission`/`Role` models for the seeder and tests | `database/seeders/IdentityPermissionSeeder.php`; tests |
| `laravel/passport` (^13.9) | personal access tokens behind SCIM tokens and logins | via the auth package; `tests/TestCase.php` |
| `symfony/http-foundation`, `symfony/http-kernel` | `Response`, `AccessDeniedHttpException` | middleware and admin controllers (Laravel dependencies) |
| PHP extensions | `openssl` (key/cert generation and parsing), `DOMDocument`/ext-dom (SAML XML), `mbstring` (string handling) | `SpKeyGenerator`, `IdpMetadata`, `SamlXml`, `SamlLogout`, `AccountResolver`, `IdentityAuditLog` |

## Config, settings, permissions, translations

**Config key `ulams_identity`** (`src/config.php`, 64 lines; published as `ulams_identity.config`):

- `enabled` (env `IDENTITY_ENABLED`, default true) — switches the public sign-in and SCIM route groups off; admin routes stay.
- `max_providers` (env `IDENTITY_MAX_PROVIDERS`, default 10).
- `oidc.discovery_ttl` 86400, `oidc.jwks_ttl` 3600, `oidc.leeway` 60, `oidc.timeout` 10, `oidc.max_response_bytes` 1048576.
- `saml.max_age` (env `IDENTITY_SAML_MAX_AGE`, default 300), `saml.clock_skew` 180, `saml.max_body_bytes` 262144, `saml.timeout` 10, `saml.metadata_max_bytes` 2097152, `saml.sp_key_bits` 3072, `saml.sp_cert_years` 5, `saml.metadata_refresh_at` '03:30', `saml.slo_ttl` 600.
- `scim.rate_limit` (env `IDENTITY_SCIM_RATE`, default 600), `scim.delete_behaviour` (env `IDENTITY_SCIM_DELETE`, default 'deactivate'; alternative 'anonymise'), `scim.default_count` 100, `scim.max_count` 200, `scim.max_body_bytes` 1048576, `scim.docs_url` (env `ULAMS_DOCS_URL`).
- `allow_insecure_urls` (env `IDENTITY_ALLOW_INSECURE_URLS`, default false) — dev only, lifts the SSRF guard for provider URLs.
- `public_rate_limit` 30, `admin_rate_limit` 60.

**Rate limiters** (registered in the service provider): `ulams-identity` (per IP, `public_rate_limit`/min) and `ulams-identity-admin` (per user, `admin_rate_limit`/min).

**Permissions** (`src/Enums/IdentityPermissionEnum.php`, extends `Ulams\Core\Enums\BasicEnum`): `identity_provider_manage`, `identity_audit_read`, `identity_scim_manage`. `adminPermissions()` returns all three. Seeded by `IdentityPermissionSeeder` and given to the `admin` role (guard `api`).

**Settings**: no settings-package integration found in the package.

**Translations**: the package has no `resources/lang` directory. Controller messages use `__('…')` with English sentence keys ("Unknown sign-in provider.", "The sign-in provider is not available. Try again later.", "The login attempt is invalid or has expired. Start again.", "The login code is invalid or has expired. Start again.", "Login successful", "Logged out.", "The request is too large.", "The logout message is not valid."); no translation files exist for them in the package or `api/resources/lang`, so they render as the key.

## Tests

Base: `tests/TestCase.php` (181 lines) — extends the core package's TestCase, `DatabaseTransactions`, seeds auth + identity permissions, creates admin/student/tutor roles, flushes cache, pins `SafeHttp` to a fake resolver, binds `identity.http_handler` to `FakeIdp`/`FakeSamlIdp`, replaces `SpKeyGenerator` with pre-generated key pairs, sets `app.frontend_url` and trusted origins. **No test needs an external service** — all IdP HTTP is faked in memory.

Support files (no test methods): `tests/Support/FakeIdp.php` (209, in-memory OIDC IdP), `tests/Support/FakeSamlIdp.php` (313, in-memory SAML IdP), `tests/Support/RunsOidcLogin.php` (93), `tests/Support/RunsSamlLogin.php` (84), `tests/Support/RunsScim.php` (85).

| File | Tests | Covers |
|---|---|---|
| tests/Feature/OidcLoginTest.php | 20 | OIDC start (PKCE, state, nonce), callback, code exchange, token request auth styles, JIT creation, link reuse, userinfo, role defaults, error handling, no token in URLs/audit |
| tests/Feature/IdTokenValidationTest.php | 27 | ID token signature/audience/azp/issuer/exp/nbf/nonce/sub checks, alg allow-list (none/HMAC refused), EC keys, JWKS kid refetch and caching, token endpoint errors |
| tests/Feature/DiscoveryTest.php | 10 | OIDC discovery validation: issuer match, https endpoints, PKCE methods, caching |
| tests/Feature/StateTest.php | 6 | login state single-use, expiry, provider/host binding, forged states, encrypted verifier/nonce |
| tests/Feature/AccountLinkingTest.php | 18 | e-mail linking rules: trust, domain, verified address, privileged accounts, claim drops password/tokens, inactive/deleted refusal, JIT, name cleaning, default roles, audit of refusals |
| tests/Feature/IsolationTest.php | 12 | tenant isolation: 401/403 on admin endpoints, permission separation, cross-tenant ids, host-bound states/codes, SAML host isolation |
| tests/Feature/ProviderAdminApiTest.php | 14 | admin provider CRUD: secret write-only/encrypted, slug fixed, validation, max providers, http issuer guard, enable checks, audit of changes, audit list/verify, no secret in logs |
| tests/Feature/SamlAdminApiTest.php | 18 | SAML admin: create from metadata URL/upload/hand, keys encrypted and per-provider, invalid metadata, SSRF guard, weak certs, enable checks, SHA-1 opt-in audit, update, protocol fixed, key rotation prepare/promote, metadata refresh, permissions |
| tests/Feature/SamlLoginTest.php | 1 | SAML sign-in creates a student and hands the browser a one-time code |
| tests/Feature/SamlStartAndMetadataTest.php | 12 | SAML start (signed AuthnRequest, RelayState), refusals, disabled provider, missing certs, both protocols on the login page, SP metadata document, next cert published, encryption cert, entity id follows host, 404s |
| tests/Feature/SamlResponseValidationTest.php | 67 | the full SAML response validation matrix: signatures (response/assertion/both, tampering, embedded certs, moved/foreign signatures), algorithm allow-list and SHA-1 opt-in, audience/destination/recipient/issuer/InResponseTo, freshness and clock skew, replay, DOCTYPE/size/base64/XML errors, encrypted assertions (OAEP, next key, RSA15 refused), transient NameID, attribute mapping, e-mail linking rules, audit content |
| tests/Feature/SamlLogoutTest.php | 18 | single logout both directions: SP-initiated (token revoked, LogoutRequest signed, IdP answer), IdP-initiated (all tokens of the NameID/SessionIndex ended, signed LogoutResponse), signature/issuer/destination/freshness checks, replay, audit |
| tests/Feature/SamlMetadataRefreshTest.php | 14 | metadata refresh policy: unchanged, new cert added, signed-with-new-cert works, unpublished cert removed while one stays, unrelated certs added + admin told, changed entity id needs an administrator, event dispatched |
| tests/Feature/ScimDiscoveryAndAuthTest.php | 16 | SCIM discovery documents, error format, 401 with challenge, token kind enforcement, cross-tenant tokens, revoked/deleted provider, per-token rate limit, admin token create/list/revoke, service user, max two active, 365-day cap, permissions |
| tests/Feature/ScimUsersTest.php | 38 | SCIM users: create, default role, e-mail fallback, active=false (Entra string), uniqueness, adoption rules, invalid bodies, size limits, get/conditional-get, visibility, pagination, filters, attributes/excludedAttributes, search, PUT, If-Match, PATCH (Entra quirks, pathless, remove), deactivation revokes sessions/tokens, delete/anonymise, admins protected, enterprise attributes, manager, sign-in with/without provisioning |
| tests/Feature/ScimGroupsTest.php | 20 | SCIM groups: create, display name uniqueness, members, visibility, search, PUT/PATCH, If-Match, failing patch, delete keeps people, deprovision leaves groups, role mapping (grant/revoke/rename/resync/admin never mapped) |
| tests/Feature/ScimIsolationTest.php | 5 | every SCIM route exercised, no credential → no access, wrong token kind refused, a token reaches only its own provider's resources, service user hidden from the admin user list |
| tests/Feature/AuditLogTest.php | 7 | audit chain verifies, unknown actions refused, edited/removed/truncated rows break the chain, DB triggers refuse UPDATE/DELETE, hash independent of key order |
| tests/Unit/PkceTest.php | 2 | PKCE S256 challenge, verifier randomness/alphabet |
| tests/Unit/OidcExceptionQwenTest.php | 3 | OidcException constructor |
| tests/Unit/SsoRefusedExceptionQwenTest.php | 5 | SsoRefusedException constructor |
| tests/Unit/SamlAssertionQwenTest.php | 5 | SamlAssertion constructor and `first()` |
| tests/Unit/SamlSettingsTest.php | 9 | SAML settings posture, URL derivation, certificate trust, fixed failure reasons, library state swap/restore, decode size/encoding/DOCTYPE, deflate bomb, certificate parsing |
| tests/Unit/ScimFilterParserTest.php | 8 | RFC 7644 filter grammar, precedence, parentheses, not, invalid filters, length/depth caps, fuzz |
| tests/Unit/ScimPatchApplierTest.php | 18 | PATCH operations: replace, case-insensitive op, pathless, read-only keys, sub-attribute/value paths, remove, enterprise URN, members add/remove (Okta/Entra styles), ordering, malformed |

Total: 373 test methods (323 feature, 50 unit).

## Proposed task split

Go package name: `identity` (files under `api-go/identity/`). Line counts are PHP lines to read. Dependencies are task numbers.

| # | Type | Files (lines) | PHP lines | Depends on |
|---|---|---|---|---|
| 01 | migrations+models | 5 migrations (272), 6 models (225), IdentityPermissionSeeder (20), IdentityPermissionEnum (21) | 538 | auth package (users table FK) |
| 02 | services | IdentityAuditLog (152), OidcException (37), SamlException (50), SsoRefusedException (23), Pkce (23), Support/Users (30) | 315 | 01 |
| 03 | services | Oidc/OidcClient (393) — outbound HTTP client, infrastructure | 393 | 02 |
| 04 | services | Saml/SamlXml (217), Saml/SamlContext (93), Saml/SamlAssertion (35), Saml/SpKeyGenerator (32), Saml/IdpMetadata (131), Saml/SamlService (428) — crypto + XML, infrastructure | 936 | 02 |
| 05 | services | Saml/SamlLogout (351), ProviderService (460) | 811 | 02, 04 |
| 06 | services | SsoLoginService (357), AccountResolver (195) | 552 | 02, 03, 04 |
| 07 | services | Scim/ScimError (83), Scim/Schemas (147), Scim/ScimDirectory (71), Scim/ScimPresenter (42), Scim/UserMapper (240), Scim/GroupMapper (87) | 670 | 01 |
| 08 | services | Scim/FilterParser (231), Scim/FilterCompiler (260), Scim/PatchApplier (439) | 930 | 07 |
| 09 | services | Scim/UserProvisioner (318), Scim/GroupProvisioner (188), Scim/GroupRoleMapper (101), Scim/ScimTokenService (114) | 721 | 02, 07, 08 |
| 10 | handlers+routes | SsoController (134) — 4 routes | 134 | 06 |
| 11 | handlers+routes | SamlController (181) — 4 routes | 181 | 05, 06 |
| 12 | handlers+routes | Admin/ProviderController (375) — 4 routes (index, store, show, update) | 375 | 04, 05 |
| 13 | handlers+routes | Admin/ProviderController (375) — 3 routes (destroy, refreshMetadata, rotateSpKeys) | 375 | 12 |
| 14 | handlers+routes | Admin/ScimTokenController (77) + ScimTokenSpec (31) — 3 routes; Admin/AuditController (98) — 2 routes | 206 | 09, 02 |
| 15 | handlers+routes | Scim/ScimController base (258) + Http/Middleware/ScimAuthenticate (61) — infrastructure, 0 routes | 319 | 02, 07 |
| 16 | handlers+routes | Scim/ScimDiscoveryController (61) + ScimSpec (143) — 5 routes (all trivial discovery documents; exceeds the 4-route rule, noted as a deviation) | 204 | 15 |
| 17 | handlers+routes | Scim/ScimUsersController (161) — 4 routes (index, search, show, store) | 161 | 09, 15 |
| 18 | handlers+routes | Scim/ScimUsersController (161) — 3 routes (replace, patch, destroy) | 161 | 17 |
| 19 | handlers+routes | Scim/ScimGroupsController (158) — 4 routes (index, search, show, store) | 158 | 09, 15 |
| 20 | handlers+routes | Scim/ScimGroupsController (158) — 3 routes (replace, patch, destroy) | 158 | 19 |
| 21 | jobs+listeners+commands | PruneIdentityCommand (24), RefreshMetadataCommand (39), SamlMetadataNeedsAttention (15), UlamsIdentityServiceProvider (47), config.php (64), routes.php (80) — wiring, scheduler, rate limiters | 269 | 05, 06, 10–20 |
| 22 | tests | TestCase (181), Support/FakeIdp (209), Support/FakeSamlIdp (313), Support/RunsOidcLogin (93), Support/RunsSamlLogin (84), Support/RunsScim (85) — test harness | 965 | 01–21 |
| 23 | tests | OidcLoginTest (273), IdTokenValidationTest (276), DiscoveryTest (105), StateTest (88), PkceTest (23), OidcExceptionQwenTest (40) | 805 | 03, 06, 10, 22 |
| 24 | tests | SamlLoginTest (46), SamlStartAndMetadataTest (200), SamlSettingsTest (155), SamlAssertionQwenTest (123) | 524 | 04, 05, 11, 22 |
| 25 | tests | SamlResponseValidationTest (658) | 658 | 24 |
| 26 | tests | SamlLogoutTest (331), SamlMetadataRefreshTest (229), SamlAdminApiTest (288) | 848 | 05, 11, 12, 13, 22 |
| 27 | tests | ScimDiscoveryAndAuthTest (283), ScimIsolationTest (149), ScimFilterParserTest (139), ScimPatchApplierTest (213) | 784 | 08, 15, 16, 22 |
| 28 | tests | ScimUsersTest (639), ScimGroupsTest (367) | 1006 | 09, 17–20, 22 |
| 29 | tests | ProviderAdminApiTest (227), IsolationTest (198), AccountLinkingTest (252), AuditLogTest (134), SsoRefusedExceptionQwenTest (54) | 865 | 02, 06, 12, 13, 14, 22 |

## Unknowns

- Whether the `templates-email` package's `AccountConfirmed` listener queues the e-mail is a matter of that package; this inventory only records that identity dispatches the event synchronously.
- The exact JSON shapes of the admin and SCIM responses are documented by the OpenAPI annotation classes (`ScimTokenSpec`, `ScimSpec`, and the `@OA` blocks in `ProviderController`/`AuditController`); they were not transcribed field by field here.
- `robrichards/xmlseclibs` is not a direct requirement in `api/composer.json`; it arrives transitively through `onelogin/php-saml`. The Go port will need its own XML signature implementation or an equivalent library.
- The `identity.http_handler` container binding is a test seam only (bound in `tests/TestCase.php`); production code always uses `SafeHttp`'s default client.

INVENTORY-COMPLETE
