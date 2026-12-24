# Inventory: `api/packages/auth` (namespace `Ulams\Auth`)

Read-only analysis on 2026-12-24. Paths are relative to `api/packages/auth`. Line counts come from the task prompt's file listing.

## Summary

The `auth` package is the identity and access core of the ULAMS API: user accounts (registration, login, e-mail verification, password reset, impersonation, profile self-management and self-deletion), user groups (hierarchical, with registerable groups for self-service enrolment), user settings and interests, social login (Google/Facebook via Socialite with a PKCE-style one-time-code hand-off), scoped personal access tokens on top of Laravel Passport (the CLI/agent API tokens, ADR 0074), RFC 8628 device login for the CLI (ADR 0075), an append-only agent audit log, and the `GET /api/meta` capability document. It owns the `users` table extensions, `groups`, `group_user`, `pre_users`, `social_accounts`, `api_token_meta`, `agent_audit_log`, `device_authorizations`, `api_token_usage_daily`, `login_handoff_states` and `login_handoff_codes` tables, and registers the permission seeder, policies, middleware (token scope enforcement, agent audit, token prefix stripping) and three scheduled prune commands. Roughly 13,200 lines of PHP outside `tests/` and 5,959 lines of tests (21 test files, 279 test methods). Its `User` model extends `Ulams\Core\Models\User` and it depends heavily on `core` (base controller, repository, DTOs, enums, migration base) plus `categories`, `model-fields` and `settings`.

## Routes

All routes are under the `api` prefix (`src/routes.php`, 137 lines). Global middleware attached to every route on match (`UlamsAuthServiceProvider::boot`, lines 104-106): `RecordAgentAudit` then `EnforceTokenScopes`; `StripTokenPrefix` is prepended to the whole kernel (line 102). Permissions are enforced in FormRequest `authorize()` methods via policies (`UserPolicy`, `GroupPolicy`, `ApiTokenPolicy`, `DeviceAuthorizationPolicy`), not by route middleware.

| Method | Path | Controller@method | Middleware | Permission / policy |
|---|---|---|---|---|
| GET | api/meta | MetaController@show | throttle:60,1 | none (public) |
| POST | api/auth/device/code | DeviceAuthController@code | throttle:ulams-device-code | none (public) |
| POST | api/auth/device/token | DeviceAuthController@token | throttle:ulams-device-token | none (public) |
| GET | api/auth/device/requests/{user_code} | DeviceAuthController@show | auth:api, throttle:ulams-device-approve | DeviceAuthorizationPolicy@view (isPending) |
| POST | api/auth/device/requests/{user_code}/approve | DeviceAuthController@approve | auth:api, throttle:ulams-device-approve | DeviceAuthorizationPolicy@approve |
| POST | api/auth/device/requests/{user_code}/deny | DeviceAuthController@deny | auth:api, throttle:ulams-device-approve | DeviceAuthorizationPolicy@deny |
| GET | api/auth/tokens | TokenController@index | auth:api, throttle:60,1 | ApiTokenPolicy@viewAny (true) |
| POST | api/auth/tokens | TokenController@store | auth:api, throttle:60,1 | ApiTokenPolicy@create (true) |
| GET | api/auth/tokens/current | TokenController@current | auth:api, throttle:60,1 | any signed-in user |
| DELETE | api/auth/tokens/{id} | TokenController@destroy | auth:api, throttle:60,1 | ApiTokenPolicy@delete (owner or `token_manage`) |
| PATCH | api/auth/tokens/{id} | TokenController@update | auth:api, throttle:60,1 | ApiTokenPolicy@update |
| GET | api/auth/tokens/{id}/usage | TokenController@usage | auth:api, throttle:60,1 | ApiTokenPolicy@viewUsage |
| GET | api/admin/tokens | TokenAdminController@index | auth:api, throttle:60,1 | ApiTokenPolicy@manage (`token_manage`) |
| DELETE | api/admin/tokens/{id} | TokenAdminController@destroy | auth:api, throttle:60,1 | ApiTokenPolicy@delete |
| PATCH | api/admin/tokens/{id} | TokenAdminController@update | auth:api, throttle:60,1 | ApiTokenPolicy@update |
| GET | api/admin/tokens/{id}/usage | TokenAdminController@usage | auth:api, throttle:60,1 | ApiTokenPolicy@viewUsage |
| GET | api/admin/tokens/{id}/audit | TokenAdminController@audit | auth:api, throttle:60,1 | ApiTokenPolicy@viewAudit |
| GET | api/admin/agent-audit | TokenAdminController@agentAudit | auth:api, throttle:60,1 | ApiTokenPolicy@manage |
| POST | api/admin/auth/impersonate | LoginApiController@impersonate | auth:api | UserPolicy@impersonate (`user_impersonate`) |
| POST | api/auth/register | RegisterApiController@register | RegistrationEnabled | guest only; setting `ulams_auth.registration` must be `enabled` else 403 |
| POST | api/auth/login | LoginApiController@login | — | guest only |
| GET | api/auth/registerable-groups | AuthApiController@registerableGroups | — | none (no auth middleware on this route) |
| POST | api/auth/password/forgot | AuthApiController@forgotPassword | — | guest only |
| POST | api/auth/password/reset | AuthApiController@resetPassword | — | public (authorize true) |
| GET | api/auth/social/{provider} | AuthApiController@socialRedirect | throttle:ulams-social-login | public |
| GET | api/auth/social/{provider}/callback | AuthApiController@socialCallback | throttle:ulams-social-login | public |
| POST | api/auth/social/exchange | AuthApiController@socialExchange | throttle:ulams-social-exchange | public |
| POST | api/auth/social/complete/{token} | AuthApiController@completeSocialData | — | public |
| GET | api/auth/email/verify/{id}/{hash} | AuthApiController@verifyEmail | — | public (signed URL id/hash) |
| POST | api/auth/email/resend | AuthApiController@resendEmailVerification | auth:api, throttle:6,1 | any signed-in user |
| POST | api/auth/logout | LogoutApiController@logout | auth:api | any signed-in user |
| GET | api/auth/refresh | AuthApiController@refresh | auth:api | any signed-in user |
| GET | api/profile/me | ProfileAPIController@me | auth:api | UserPolicy@view (self) |
| PUT | api/profile/me | ProfileAPIController@update | auth:api | UserPolicy@update (self) |
| PUT | api/profile/me-auth | ProfileAPIController@updateAuthData | auth:api | UserPolicy@update (self) |
| PUT | api/profile/password | ProfileAPIController@updatePassword | auth:api | UserPolicy@update (self) |
| PUT | api/profile/interests | ProfileAPIController@interests | auth:api | UserPolicy@updateInterests (self) |
| GET | api/profile/settings | ProfileAPIController@settings | auth:api | none |
| PUT | api/profile/settings | ProfileAPIController@settingsUpdate | auth:api | UserPolicy@updateSettings (self) |
| POST | api/profile/upload-avatar | ProfileAPIController@uploadAvatar | auth:api | UserPolicy@update (self) |
| DELETE | api/profile/delete-avatar | ProfileAPIController@deleteAvatar | auth:api | none (plain Request) |
| DELETE | api/profile | ProfileAPIController@delete | auth:api | Gate `delete` (UserPolicy@delete) |
| POST | api/profile/delete/init | ProfileAPIController@initProfileDeletion | auth:api | Gate `delete` |
| GET | api/profile/delete/{userId}/{token} | ProfileAPIController@confirmDeletionProfile | — | public (userId + token in URL) |
| GET | api/admin/users | UserController@listUsers | auth:api | UserPolicy@viewAny (`user_list` or `user_list_course-authored`) |
| POST | api/admin/users | UserController@createUser | auth:api | UserPolicy@create (`user_create`) |
| GET | api/admin/users/{id} | UserController@getUser | auth:api | UserPolicy@view |
| PATCH | api/admin/users/{id} | UserController@partialUpdateUser | auth:api | UserPolicy@update |
| PUT | api/admin/users/{id} | UserController@updateUser | auth:api | UserPolicy@update |
| DELETE | api/admin/users/{id} | UserController@deleteUser | auth:api | UserPolicy@delete |
| POST | api/admin/users/{id}/avatar | UserController@uploadAvatar | auth:api | UserPolicy@update |
| DELETE | api/admin/users/{id}/avatar | UserController@deleteAvatar | auth:api | UserPolicy@update |
| GET | api/admin/users/{id}/settings | UserSettingsController@listUserSettings | auth:api | UserPolicy@view |
| PATCH | api/admin/users/{id}/settings | UserSettingsController@patchUserSettings | auth:api | UserPolicy@updateSettings |
| PUT | api/admin/users/{id}/settings | UserSettingsController@putUserSettings | auth:api | UserPolicy@updateSettings |
| GET | api/admin/users/{id}/interests | UserInterestsController@listUserInterests | auth:api | UserPolicy@view |
| PUT | api/admin/users/{id}/interests | UserInterestsController@updateUserInterests | auth:api | UserPolicy@updateInterests |
| POST | api/admin/users/{id}/interests | UserInterestsController@addUserInterest | auth:api | UserPolicy@updateInterests |
| DELETE | api/admin/users/{id}/interests/{interest_id} | UserInterestsController@deleteUserInterest | auth:api | UserPolicy@updateInterests |
| GET | api/admin/user-groups | UserGroupsController@listGroups | auth:api | GroupPolicy@viewAny |
| GET | api/admin/user-groups/tree | UserGroupsController@listGroupsTree | auth:api | GroupPolicy@viewAny |
| GET | api/admin/user-groups/users | UserGroupsController@listWithUsers | auth:api | GroupPolicy@viewAny |
| POST | api/admin/user-groups | UserGroupsController@createGroup | auth:api | GroupPolicy@create |
| GET | api/admin/user-groups/{id} | UserGroupsController@getGroup | auth:api | GroupPolicy@view |
| PUT | api/admin/user-groups/{id} | UserGroupsController@updateGroup | auth:api | GroupPolicy@update |
| PATCH | api/admin/user-groups/{id} | UserGroupsController@updateGroup | auth:api | GroupPolicy@update |
| DELETE | api/admin/user-groups/{id} | UserGroupsController@deleteGroup | auth:api | GroupPolicy@delete |
| POST | api/admin/user-groups/{id}/members/ | UserGroupsController@addMember | auth:api | GroupPolicy@addMember |
| DELETE | api/admin/user-groups/{id}/members/{user_id} | UserGroupsController@removeMember | auth:api | GroupPolicy@removeMember |

Named rate limiters defined in `UlamsAuthServiceProvider::boot` (lines 118-127): `ulams-device-code` (10/min/IP), `ulams-device-token` (60/min/IP), `ulams-social-login` (30/min/IP), `ulams-social-exchange` (30/min/IP), `ulams-device-approve` (`ulams_auth.device_approve_per_minute`, default 5/min, per signed-in user).

The `OnboardingCompleted` middleware (`src/Http/Middleware/OnboardingCompleted.php`) is NOT referenced by `routes.php`; it is commented out in `api/app/Http/Kernel.php:47`. Its exception `OnboardingNotCompleted` is rendered by `api/app/Exceptions/Handler.php:41`.

## Models

### User (`src/Models/User.php`, 75 lines)
- Table: `users` — created by core migration `2019_02_18_000001_ulams_create_users_table.php` (id, first_name, last_name, email(120) nullable, phone nullable, password(60) nullable, is_active bool default true, remember_token, password_reset_token(32) nullable, email_verified_at nullable, path_avatar nullable, gender int nullable, age int nullable, country, city, street, postcode nullable, timestamps). Altered by this package: `deleted_at` (2022_05_05), `delete_user_token` longText nullable (2023_07_05).
- Extends `\Ulams\Core\Models\User` (core package), which uses `Notifiable, HasRoles (spatie/laravel-permission), HasApiTokens (Passport), HasFactory`, implements `MustVerifyEmail, OAuthenticatable`, guard name `api`, casts `is_active`/`onboarding_completed` to bool, appends `avatar_url`, hidden `password, remember_token, password_reset_token`, `$guarded = ['id']`.
- Traits: `Ulams\Categories\Models\Traits\HasInterests` (categories package: `interests()` belongsToMany `Category` withTimestamps via `category_user`), `HasOnboardingStatus` (local: `onboarding_completed` accessor = count of interests), `UserHasSettings` (local: `settings()` hasMany `UserSetting`), `HasGroups` (local: `groups()` belongsToMany `Group` using `GroupUser` pivot; `belongsToGroup()`), `Ulams\ModelFields\Traits\ModelFields` (model-fields package), `SoftDeletes`.
- Model events (boot): `deleting` → dispatches `AccountDeleted`; `updated` → if `is_active` changed to false dispatches `AccountBlocked`.
- Constant `PASSWORD_RULES = ['required','string','min:6']`.
- Casts: inherited (`is_active`, `onboarding_completed` bool). Soft deletes: yes. Scopes: none in this package. Observers: none (events in `boot()`).
- Columns referenced in code but whose migrations I did not locate in this package: `current_timezone`, `onboarding_completed`, `points`, `notification_channels`, `access_to_directories` (see Unknowns).

### Group (`src/Models/Group.php`, 116 lines)
- Table: `groups` (created by this package, see Migrations). Columns: id, timestamps, name string, registerable bool default false, parent_id nullable (no FK constraint), deleted_at.
- `$guarded = ['id']`; casts `registerable => bool`; SoftDeletes.
- Relations: `users()` belongsToMany `User` using `GroupUser`; `parent()` belongsTo `Group` (parent_id); `children()` hasMany `Group` (parent_id, eager `children`).
- Helpers: `belongsToUser(User): bool`, `getNameWithBreadcrumbsAttribute()` + protected `generateBreadcrumbs()` (cycle-safe).
- Scopes: none. Observers: none.

### GroupUser (`src/Models/GroupUser.php`, 9 lines)
- Pivot model for `group_user` (extends `Illuminate\Database\Eloquent\Relations\Pivot`, empty).

### PreUser (`src/Models/PreUser.php`, 72 lines)
- Table: `pre_users` (this package). Columns: id, first_name nullable, last_name nullable, token string, provider string, provider_id string, timestamps.
- `$fillable` = the five string columns; casts all five to `string`. No relations, no soft deletes, no casts of note.

### SocialAccount (`src/Models/SocialAccount.php`, 37 lines)
- Table: `social_accounts` (this package). Columns: id, user_id (FK users), provider, provider_id, timestamps; unique index (provider, provider_id) added 2026_10_22.
- `$fillable` = user_id, provider, provider_id. Relation: `user()` belongsTo `User`. No soft deletes.

### UserSetting (`src/Models/UserSetting.php`, 43 lines)
- Table: `user_settings` — created by core migration `2021_02_01_181131` (user_id, key, value nullable, PK (key,user_id), FK user_id cascade). Value column changed to `text` nullable by this package's 2022_01_26 migration.
- Composite primary key `['user_id','key']` via local `HasCompositePrimaryKeyTrait` (90 lines; overrides setKeysForSaveQuery/setKeysForSelectQuery); `$incrementing = false`, `$timestamps = false`.
- Cast: `value` via local `Casts\UserSettingValueCast` — values of keys starting `option_` are read as booleans ('1'/'true'/1/true → true, else false).
- Relation: `user()` belongsTo `User`.

### ApiTokenMeta (`src/Models/ApiTokenMeta.php`, 43 lines)
- Table: `api_token_meta` (this package). Columns: id, token_id(100) unique FK → `oauth_access_tokens.id` cascade, kind(16) default 'cli', agent_name(100) nullable, created_via(16) default 'admin', rate_limit_per_minute nullable, last_used_at nullable, last_used_ip(45) nullable, timestamps, resource_ids json nullable.
- `$guarded = []`; casts `last_used_at` datetime, `rate_limit_per_minute` integer, `resource_ids` array.
- Constants: `KINDS = ['cli','agent','ci','integration']`, `KIND_SCIM = 'scim'` (issued only by the identity package, accepted only on `api/scim/*`), `CREATED_VIA = ['admin','cli','device']`.
- Relation: `token()` belongsTo `Laravel\Passport\Token` on `token_id`.

### ApiTokenUsage (`src/Models/ApiTokenUsage.php`, 21 lines)
- Table: `api_token_usage_daily` (this package). Columns: id, token_id(100) FK → oauth_access_tokens cascade, day date, requests/errors/rate_limited unsigned int default 0, timestamps; unique (token_id, day).
- Casts: day date, the three counters integer.

### AgentAuditLog (`src/Models/AgentAuditLog.php`, 33 lines)
- Table: `agent_audit_log` (this package). Columns: id, token_id(100) nullable, user_id nullable, agent_name(100) nullable, client(32) nullable, user_agent(255) nullable, method(8), route_name(150) nullable, path(500), route_params json nullable, status smallint, dry_run bool default false, idempotency_key(255) nullable, request_id(64) nullable, duration_ms nullable, ip(45) nullable, created_at (useCurrent). No FKs on purpose; indexes (token_id,created_at), (user_id,created_at), created_at.
- `UPDATED_AT = null`; casts route_params array, dry_run boolean, status/duration_ms integer. `booted()`: `updating(fn () => false)` — rows are immutable. Append-only; written by `RecordAgentAudit`, deleted only by `ulams:auth:prune-agent-audit`.

### DeviceAuthorization (`src/Models/DeviceAuthorization.php`, 58 lines)
- Table: `device_authorizations` (this package). Columns: id, device_code_hash(64) unique, user_code_hash(64) indexed, client_name(100), agent_name(100) nullable, requested_scopes json, approved_scopes json nullable, status(16) default 'pending' (pending|approved|denied|consumed|expired), user_id nullable, token_id(100) nullable, access_token_encrypted text nullable, ip(45) nullable, user_agent(255) nullable, last_polled_at nullable, expires_at indexed, timestamps.
- `$guarded = []`; hidden: device_code_hash, user_code_hash, access_token_encrypted; casts requested_scopes/approved_scopes array, last_polled_at/expires_at datetime.
- Methods: `isExpired()`, `isPending()` (status pending and not expired). Status constants PENDING/APPROVED/DENIED/CONSUMED/EXPIRED.

### LoginHandoffCode (`src/Models/LoginHandoffCode.php`, 33 lines)
- Table: `login_handoff_codes` (this package). Columns: id, code_hash(64) unique, kind(16) ('login'|'complete'), host(255), user_id nullable, challenge(64), remember_me bool default false, payload text nullable (encrypted), expires_at indexed, consumed_at nullable, timestamps.
- Casts: remember_me boolean, payload `encrypted`, expires_at/consumed_at datetime. Hidden: code_hash, payload. Constants KIND_LOGIN/KIND_COMPLETE.

### LoginHandoffState (`src/Models/LoginHandoffState.php`, 29 lines)
- Table: `login_handoff_states` (this package). Columns: id, state_hash(64) unique, protocol(16), provider(64), host(255), return_to text, challenge(64), data text nullable, expires_at indexed, consumed_at nullable, timestamps.
- Casts: data `encrypted:array`, expires_at/consumed_at datetime. Hidden: state_hash.

### Factories (`database/factories/`)
`UserFactory` (10), `GroupFactory` (20), `PreUserFactory` (24), `SocialAccountFactory` (22), `UserSettingFactory` (20), namespace `Database\Factories\Ulams\Auth\Models`. Not read in full (small).

## Migrations

In order (all under `database/migrations/`; the first three extend `Ulams\Core\Migrations\UlamsMigration`, the rest plain `Illuminate\Database\Migrations\Migration`):

1. `2020_12_28_103405_create_category_user_table.php` — creates `category_user` (user_id, category_id, timestamps; PK (user_id,category_id); FK user_id → users cascade; FK to categories commented out). Pivot for the categories package's interests relation.
2. `2021_08_31_000000_create_user_groups_tables.php` — creates `groups` (id, timestamps, name) and `group_user` (group_id, user_id; PK (user_id,group_id); FKs cascade).
3. `2021_09_16_000000_add_fields_to_groups_table.php` — alters `groups`: adds `registerable` bool default false, `parent_id` nullable (no FK).
4. `2022_01_26_130000_change_user_settings_value_field_type_.php` — alters `user_settings.value` to text nullable (table created by core).
5. `2022_05_05_120500_add_soft_delete_to_users_table.php` — adds `deleted_at` to `users`.
6. `2023_02_12_080500_create_social_accounts_table.php` — creates `social_accounts` (id, user_id FK users, provider, provider_id, timestamps). Note: its `down()` drops `pre_users` (bug, harmless).
7. `2023_02_12_090500_create_pre_users_table.php` — creates `pre_users` (id, first_name nullable, last_name nullable, token, provider, provider_id, timestamps).
8. `2023_07_05_113318_add_delete_user_token_column_to_users_table.php` — adds `delete_user_token` longText nullable to `users`.
9. `2023_10_17_095647_add_soft_delete_to_groups_table.php` — adds `deleted_at` to `groups`.
10. `2026_10_10_100000_create_api_token_meta_table.php` — creates `api_token_meta` (see Model).
11. `2026_10_10_100100_create_agent_audit_log_table.php` — creates `agent_audit_log` (see Model).
12. `2026_10_10_100200_create_device_authorizations_table.php` — creates `device_authorizations` (see Model).
13. `2026_10_20_310000_create_api_token_usage_daily_table.php` — creates `api_token_usage_daily` (see Model).
14. `2026_10_22_100000_create_login_handoff_tables.php` — creates `login_handoff_states` and `login_handoff_codes` (see Models).
15. `2026_10_22_100100_add_unique_provider_index_to_social_accounts.php` — deletes duplicate social_accounts (keeps MIN(id) per provider+provider_id), adds unique index `social_accounts_provider_provider_id_unique`.
16. `2026_10_30_110000_add_resource_ids_to_api_token_meta_table.php` — adds `resource_ids` json nullable to `api_token_meta`.

Seeders: `database/seeders/AuthPermissionSeeder.php` (73 lines) — creates spatie roles `admin`, `tutor`, `student` (guard `api`, values from `Ulams\Core\Enums\UserRole`) and all `AuthPermissionsEnum` permissions; gives admin 27 permissions, tutor 9, student 7 (lists in the seeder). `database/seeders/UserGroupsSeeder.php` (20 lines) — dev seeder: 15 users, 5 groups with 5 random members each.

## Services

Bindings registered in `UlamsAuthServiceProvider` (`public array $bindings`): six service contracts and four repository contracts.

### AuthService (`src/Services/AuthService.php`, 81) — implements `AuthServiceContract`
- `forgotPassword(email, returnUrl)` — finds user by e-mail (or sleeps ~200-600 ms to equalise timing), dispatches `ForgotPassword` event.
- `resetPassword(email, token, password)` — verifies `password_reset_token`, hashes new password, clears token, dispatches `ResetPassword`.
- `createTokenForUser(user, rememberMe)` — Passport personal access token; expiry 1 month with remember-me else `ulams_auth.token_expiration_minutes` (default 5); token name constant `Personal Access Token`.
- `refreshToken(user)` — mints a new token, remember-me inferred from the current token's lifetime.

### UserService (`src/Services/UserService.php`, 308) — implements `UserServiceContract`
- `create(UserSaveDto)` / `createWithSettings(dto, settingsDto)` — creates user (assigns role; fires `AccountConfirmed` when auto-verified).
- `update(User, UserSaveDto)`, `putUsingDto(dto, id)`, `patchUsingDto(dto, keysDto, id)` — full/partial update; fires `AccountConfirmed` on email change when auto-verified.
- `login(email, password)` — verifies credentials, fires `Login`, returns user.
- `impersonate(id)` — fires `Impersonate`, returns the target user.
- `uploadAvatar(user, file)` / `deleteAvatar(user)` — `Storage` delete of `path_avatar`; upload stores file (file processing).
- `search` / `searchAndPaginate` — via `UserRepositoryContract` with criteria.
- `updateAdditionalFieldsFromRequest(user, FormRequest)` — writes model-fields additional fields.
- `anonymiseEmail(user)` — used by the `EmailAnonymisation` listener.
- `assignableUsers` (deprecated) / `assignableUsersWithCriteria` — tutor-assignable user lists.
- `initProfileDeletion(user, returnUrl)` — sets `delete_user_token`, dispatches `AccountDeletionRequested`.
- `confirmDeletionProfile(userId, token)` — verifies token, soft-deletes the user.

### UserGroupService (`src/Services/UserGroupService.php`, 144) — implements `UserGroupServiceContract`
- `create/update/delete(UserGroupDto|Group)` — group CRUD via repository.
- `addMember(group, user)` / `removeMember` — attach/detach, fire `UserAddedToGroup`/`UserRemovedFromGroup`, return member collection.
- `addMembers(group, iterable<User>): int` / `removeMembers` — bulk variants, one event per affected user.
- `addMemberToMultipleGroups(groups, user)` / `registerMemberToMultipleGroups` — used by registration flows.
- `addMemberIfGroupIsRegisterable(group, user): bool` — only when `registerable`.
- `searchAndPaginate(criteria, appends, perPage, page, order)` — group listing with criteria (`UserGroupSearchCriterion`, `UserGroupRootCriterion`).
- `getRegisterableGroups()` — groups with `registerable = true`.

### SocialAccountService (`src/Services/SocialAccountService.php`, 321) — implements `SocialAccountServiceContract`
- `startLogin(provider, host, returnUrl, challenge)` — validates return URL against `ReturnUrlPolicy`, starts a hand-off state (protocol `social`).
- `handleCallback(provider, state, host, providerError)` — consumes state, calls `Socialite::driver($provider)->stateless()->user()` (outbound HTTP), finds or creates the user (pre-user flow fills missing data), links `SocialAccount`, fires `AccountRegistered`/`AccountConfirmed`, returns return-URL with one-time `code` or `error`.
- `exchange(code, verifier, host)` — redeems the one-time code (PKCE-style); returns `{complete, pre_user_token?, token?}`; mints a Passport token (10-minute expiration constant) when complete.
- `completeData(token, email, returnUrl)` — completes a pre-user's missing data after social sign-up; throws `TokenExpiredException`.
- Constructor injects AuthService, UserService, SocialAccountRepository, UserRepository, PreUserRepository, LoginHandoffService, ReturnUrlPolicy.

### LoginHandoffService (`src/Services/LoginHandoffService.php`, 207) — no contract (concrete class, injected directly)
- `startState(protocol, provider, host, returnTo, challenge, data)` — stores state row (TTL 600 s), returns HMAC-signed `nonce.exp.signature` state string (HMAC key derived from APP_KEY).
- `consumeState(state, protocol, provider, host)` — verifies signature/expiry/provider/host, burns the row; throws `LoginHandoffException` (reasons: malformed, bad_signature, expired, replayed, wrong_provider, wrong_host, unknown, bad_verifier).
- `issueCode(...)` — mints a one-time code (TTL 60 s), payload encrypted.
- `redeemCode(code, verifier, host)` — PKCE-style redemption; single use.
- `prune(): int` — deletes states/codes expired more than a day ago.
- Constants: STATE_TTL_SECONDS 600, CODE_TTL_SECONDS 60, CHALLENGE_PATTERN/VERIFIER_PATTERN (RFC 7636 style).

### PersonalAccessTokenService (`src/Services/PersonalAccessTokenService.php`, 132) — implements `PersonalAccessTokenServiceContract`
- `issue(user, name, scopes, expiresInDays, kind, agentName, createdVia, rateLimitPerMinute, callerScopes, resourceIds): IssuedToken` — validates scopes via `TokenScopes::normalize`, kind/createdVia, lifetime (1..365 days, 30 on platform hosts), no scope escalation vs caller, max `ulams_auth.max_tokens_per_user` (50) active tokens; in a DB transaction creates the Passport token + `api_token_meta` row; returns secret prefixed `ulams_pat_` (constant `PREFIX`).
- `listFor(user, includeRevoked)` / `paginateAll(userId, kind, includeRevoked, perPage)` / `find(tokenId)` — listings (token relation loaded).
- `revoke(meta)` — sets Passport token `revoked = true`.
- `setRateLimit(meta, perMinute)` — sets/clears the per-minute limit.

### DeviceAuthorizationService (`src/Services/DeviceAuthorizationService.php`, 224) — implements `DeviceAuthorizationServiceContract`
- `start(clientName, scopes, agentName, ip, userAgent)` — creates a pending device authorization; returns device_code + user_code.
- `findPendingByUserCode(userCode)` — lookup normalising case/dash (`normalizeUserCode` static).
- `approve(authorization, approver, scopes, expiresInDays)` — mints a scoped token for the approver with approved ∩ requested scopes; stores it encrypted in the row.
- `deny(authorization)` — marks denied.
- `poll(deviceCode)` — one RFC 8628 token poll: pending → `authorization_pending`-style error; approved → returns the access token once (clears the encrypted column, status consumed).
- `prune()` — revokes approved-but-uncollected tokens, expires stale rows, deletes old rows; returns `{revoked, deleted}`.

### Repositories (all extend `Ulams\Core\Repositories\BaseRepository`, contracts extend `Ulams\Core\Repositories\Contracts\BaseRepositoryContract`)
- `UserRepository` (189) — `findByEmail`, `findByEmailOrFail`, `findOrCreate(id)`, `search(query)`, `patchSettingsUsingDto`/`putSettingsUsingDto`/`setSettings`/`updateSettings`, `addInterestById`/`removeInterestById`/`updateInterestsUsingDto`/`updateInterests`, `updatePassword` (fires `PasswordChanged`), `findByIdWithRelations`.
- `UserGroupRepository` (38) — `model()`, `getFieldsSearchable()`, `orderBy(Builder, OrderDto)`.
- `PreUserRepository` (33) — `findByToken`.
- `SocialAccountRepository` (33) — `findByProviderAndProviderId`.
- Criteria (`src/Repositories/Criteria/`): `UserGroupSearchCriterion` (70), `UserGroupRootCriterion` (19), `AssignableByCriterion` (27), `HideServiceUsersCriterion` (22), `LastLoginCriterion` (22), `AdditionalField{Equals,Like,Boolean}Criterion` (19 each) — all implement the core `Criterion` interface.

### Support classes (`src/Support/`)
- `TokenScopes` (191) — scope vocabulary (`<area>:read|write`, `*`), presets (`read-only`, `author`, `admin`, `learner`, `ci`), `normalize`, `allows`, `covers`, `hasPlatformScope`, `isPlatformHost` (config `ulams_tenancy.platform_hosts`), `maxDays` (365/30), `requirement(uri, method)` against `resources/token-scopes.php` (first `Str::is` match wins; GET/HEAD/OPTIONS = read unless `level` says otherwise), `passportScopes`, `auditsReads` (users, reports).
- `TokenContext` (56) — resolves the scoped token behind a request from the Passport access token + `api_token_meta` row; caches in a request attribute.
- `TokenUsage` (80) — `record(tokenId, status, rateLimited)` daily counters (upsert with race fallback); `summary(meta, days)` (max 90 days) incl. rate-limit window from the `ulams-token:<id>` limiter.
- `GroupTree` (63) — BFS descendants of groups via `groups.parent_id`, MAX_DEPTH 10, cycle-safe, one query per level.
- `ReturnUrlPolicy` (44) — origin allow-list via core `EnforceTrustedOrigin` (`app.frontend_url`, `admin_url`, `app_url`, `trusted_origins`); rejects control chars/backslashes; `default()` = FRONTEND_URL + `/authentication`.
- `IssuedToken` (17) — value object (secret, Passport Token, ApiTokenMeta).
- `EnforceKey` (12) — rate limiter key `ulams-token:<tokenId>`.

### Other public classes
- `Exports\UsersExport` (80) — Maatwebsite Excel `FromCollection, WithHeadings` export of users (id, names, age, gender, address, email, roles, status, onboarding, timestamps). Used by the courses package's CSV export area (route `api/admin/csv/*` maps to the `users` scope).
- `Notifications\ResetPassword` (30) — extends `Illuminate\Auth\Notifications\ResetPassword`; builds the reset URL from the event's return URL (`?email=…&token=…`) or the named route `password.reset`.
- `Http\Resources\*` (16 files) — JSON shapes: `UserResource` (71, includes interests via `CategoryResource`, model-fields with visibility), `UserFullResource` (54), `UserSimpleResource` (23), `UserCollection`/`UserFullCollection`, `UserGroupResource` (35), `UserGroupDetailedResource` (37), `UserGroupTreeResource` (31), `UserInterestResource` (25), `UserSettingResource` (28), `UserSettingCollection` (31), `LoginResource` (16), `ApiTokenResource` (39), `ApiTokenCreatedResource` (20), `AgentAuditResource` (36). Trait `Traits\ResourceExtandable` (23) lets other packages extend resource output (`extend(callable)`, `apply`).
- `Dtos\*` (16 files) — request/transfer DTOs implementing core `DtoContract` + `InstantiateFromRequest`: `UserSaveDto` (134), `UserUpdateDto` (42), `UserUpdateKeysDto` (105), `UserUpdateSettingsDto` (45), `UserUpdateInterestsDto` (40), `UserUpdateAuthDataDto` (36), `UserFilterCriteriaDto` (85, uses ModelFields facade), `UserGroupDto` (54), `UserGroupFilterCriteriaDto` (49), `ExtendableDto` (52), `Dtos\Contracts\ModelKeysDtoContract` (7), Admin DTOs `UserAssignableDto` (27), `Admin\UserUpdateDto` (67), `Admin\UserUpdateKeysDto` (62).
- `Rules\*` — `AllowedReturnUrl` (22), `MatchOldPassword` (20), `NoHtmlTags` (18) custom validation rules.
- `Exceptions\*` — `AuthException` (base), `DeletionTokenExpiredException`, `InvalidReturnUrlException`, `LoginHandoffException` (reason constants), `OnboardingNotCompleted`, `TokenExpiredException`, `UserNotFoundException` (422).
- `Policies\*` — `UserPolicy` (100), `GroupPolicy` (60), `ApiTokenPolicy` (60), `DeviceAuthorizationPolicy` (32); registered in `Providers\AuthServiceProvider`. `UserPolicy::isOwned()` is a TODO stub returning false.
- `Casts\UserSettingValueCast` (30) — see UserSetting model.
- `Http\Middleware\*` — `StripTokenPrefix` (37, global: strips `ulams_pat_` from Bearer; converts HTTP Basic password to bearer on `api/reporting/odata*`), `RecordAgentAudit` (96, terminate hook: audit row + usage counters + last-used touch), `EnforceTokenScopes` (115, scope/resource/rate-limit enforcement, fail closed), `RegistrationEnabled` (20), `OnboardingCompleted` (43, currently unwired).

## Events, listeners, jobs, commands, schedule

### Events (`src/Events/`, all dispatched synchronously with `event(new …)`)
`Auth` (abstract base, carries user), `AccountRegistered` (+returnUrl), `AccountConfirmed` (extends Illuminate `Verified`), `AccountDeleted`, `AccountBlocked`, `AccountDeletionRequested` (+returnUrl, token getter), `AccountMustBeEnableByAdmin`, `ForgotPassword` (+returnUrl), `ResetPassword`, `PasswordChanged`, `Login`, `Logout`, `Impersonate`, `UserAddedToGroup`, `UserRemovedFromGroup`. Dispatch sites: `User` model boot (AccountDeleted, AccountBlocked), `UserService` (AccountConfirmed, Login, Impersonate, AccountDeletionRequested), `AuthService` (ForgotPassword, ResetPassword), `UserGroupService` (UserAddedToGroup, UserRemovedFromGroup), `UserRepository::updatePassword` (PasswordChanged), `SocialAccountService` (AccountRegistered, AccountConfirmed), `RegisterApiController` (AccountRegistered, AccountConfirmed, AccountMustBeEnableByAdmin), `AuthApiController` (AccountConfirmed, AccountRegistered), `LogoutApiController` (Logout), `UserController::createUser` (Illuminate `Registered` + AccountRegistered).

### Listeners (`src/Listeners/`, registered in `Providers\EventServiceProvider`)
| Event | Listener | What it does | Durable or in-process |
|---|---|---|---|
| AccountRegistered | SendEmailVerificationNotification | sends e-mail verification notification when user must verify and is unverified; static on/off switch | Durable — sends mail to an external service (PHP sends it synchronously; port as queued mail per notes §7) |
| ForgotPassword | CreatePasswordResetToken | sets random 32-char `password_reset_token`, notifies user with `ResetPassword` mail; static on/off switch | Durable — sends mail (PHP synchronous) |
| AccountBlocked | RevokeUserTokens | revokes all Passport access+refresh tokens, clears uncollected device tokens (status expired) | In-process — fast DB updates, loss only costs a stale session |
| AccountDeleted | RevokeUserTokens | as above | In-process — fast DB updates |
| AccountDeleted | EmailAnonymisation | `UserService::anonymiseEmail` | In-process — one DB write |
| AccountDeleted | RemoveUserSocialAccounts | deletes the user's social_accounts rows | In-process — one DB delete |
| AccountDeleted | MaskUserData | replaces all non-guarded user columns with Faker values (per-column generators; skips timestamps/password/gender/etc.) | In-process — recomputable masking, no external effect |

No listener implements `ShouldQueue`; there are no queued jobs and no `dispatch()->afterResponse()` calls in the package. The only after-response work is `RecordAgentAudit::terminate` (middleware terminate hook: audit row + usage counters — in-process, append-only log that is cheap to lose) and the synchronous mail above.

### Jobs
None (no `src/Jobs` directory; no `ShouldQueue` anywhere in `src/`).

### Commands (`src/Console/Commands/`)
| Command | Signature | What it does |
|---|---|---|
| CreateAdminCommand | `ulams:admin` | interactive: asks e-mail + password (validates `User::PASSWORD_RULES`), creates admin user, assigns `admin` role |
| DisarmLegacySocialPasswordsCommand | `ulams:auth:disarm-legacy-social-passwords {--dry-run}` | replaces the legacy password hash of "1" on social-login accounts with a random one, revokes their tokens; logs counts |
| ExportTokenScopesCommand | `ulams:tokens:export-scopes {--check}` | writes `resources/token-scopes.json` (contract 1: areas, scopes, presets, routes) for the CLI generator; `--check` fails when stale |
| PruneAgentAuditCommand | `ulams:auth:prune-agent-audit {--days=}` | deletes `agent_audit_log` rows older than `ulams_auth.agent_audit_days` (365) and `api_token_usage_daily` rows older than 97 days |
| PruneDeviceAuthorizationsCommand | `ulams:auth:prune-device-authorizations` | `DeviceAuthorizationService::prune()` |
| PruneLoginHandoffCommand | `ulams:auth:prune-login-handoff` | `LoginHandoffService::prune()` |

### Schedule (registered in `UlamsAuthServiceProvider::boot`, lines 107-111)
- `ulams:auth:prune-agent-audit` — daily.
- `ulams:auth:prune-device-authorizations` — hourly.
- `ulams:auth:prune-login-handoff` — daily.

## Cross-package dependencies

| Package | Classes used | For what | Kind |
|---|---|---|---|
| `core` (`Ulams\Core`) | `Models\User` | base class of the auth `User` (table, guard, roles, tokens, casts) | model inheritance (hard) |
| | `Http\Controllers\UlamsBaseController` | base of every controller (`sendResponse`) | hard call |
| | `Repositories\BaseRepository`, `Repositories\Contracts\BaseRepositoryContract` | base of all four repositories | hard call |
| | `Dtos\CriteriaDto`, `OrderDto`, `PaginationDto`, `Dtos\Contracts\DtoContract`, `InstantiateFromRequest` | DTO/criteria plumbing | hard call + type hints |
| | `Repositories\Criteria\Criterion`, `Primitives\{Equal,Has,In,DoesntHas}Criterion`, `PeriodCriterion`, `RoleCriterion`, `UserSearchCriterion` | user/group filtering | hard call |
| | `Enums\BasicEnum`, `UserRole` (student/tutor/admin), `StatusEnum` | enum base, role names in seeder/commands/DTOs | hard call |
| | `Migrations\UlamsMigration` | tenancy-aware base for the first three migrations | hard call |
| | `Http\Middleware\EnforceTrustedOrigin` | origin allow-list behind `ReturnUrlPolicy` | hard call |
| | `Tests\TestCase` | base of the package's test case | test-only |
| `categories` (`Ulams\Categories`) | `Models\Traits\HasInterests` | `interests()` relation on the auth `User` (via `category_user`) | model relation |
| | `Models\Category`, `Http\Resources\CategoryResource` | interest validation in requests, user resource output | hard call / resource |
| `model-fields` (`Ulams\ModelFields`) | `Traits\ModelFields`, `ModelFieldsServiceProvider` | additional user fields; provider registered by the auth provider | hard call + registration |
| | `Facades\ModelFields`, `Enum\MetaFieldTypeEnum`, `MetaFieldVisibilityEnum` | user create/update/filter and resource visibility | hard call |
| `settings` (`Ulams\Settings`) | `UlamsSettingsServiceProvider`, `Facades\AdministrableConfig` | registers the six admin-editable settings (conditional on `class_exists`) | hard call (conditional) |
| `ai` (`Ulams\Ai`) | `Contracts\LlmClient` | `GET /api/meta` feature flag | soft (`interface_exists` + bound check) |
| `course-builder`, `living-course` | their service providers | `GET /api/meta` feature flags | soft (`class_exists`) |
| `courses` (uses THIS package) | `Models\User` traits (HasGroups, HasOnboardingStatus, UserHasSettings), `Models\Group`, `Support\GroupTree`, `Dtos\Admin\UserAssignableDto`, `Http\Resources\UserFullResource`, `Services\Contracts\UserServiceContract`, `Repositories\Contracts\UserRepositoryContract`, `Traits\ResourceExtandable` | course authors, group access, user listings | hard call + model relation |
| `permissions` | `Models\User` | `UserAdmin` extends it | model inheritance |
| `demo` | `Services\Contracts\AuthServiceContract`, `Http\Resources\LoginResource`, `Models\User` | demo login | hard call |
| `assign-without-account` | `Events\AccountRegistered` | listens to it | event |
| `course-variants` | `Support\GroupTree` | family access rules | hard call |
| `topic-type-project`, `topic-type-gift`, `bulk-notifications`, `video`, `entitlements` | `Models\User` / `Models\Group` | policies, jobs, factories | model relation / type hint |
| `courses-import-export`, `topic-types`, `courses` | `Traits\ResourceExtandable` | extend resource output | hard call |
| many packages' tests | `UlamsAuthServiceProvider`, `Tests\Models\Client`, `Models\User`, `Database\Seeders\AuthPermissionSeeder` | test bootstrap | test-only |

## Third-party libraries

| Library | Used for |
|---|---|
| `laravel/passport` ^13.9 | OAuth2 personal access tokens and the `api` guard: `oauth_access_tokens`/`oauth_refresh_tokens`/`oauth_auth_codes`/`oauth_clients` tables (Passport's own migrations), `HasApiTokens`, `Token`, `AccessToken`, `PersonalAccessTokenResult`, `Passport::tokensCan/authorizationView/personalAccessTokensExpireIn`. The whole token model (login tokens, scoped tokens, device tokens) rests on it. |
| `laravel/socialite` ^5.31 | Social login: `Socialite::driver('google'|'facebook')->stateless()->user()` — outbound HTTP to the provider (the package's only outbound HTTP client; its own task per the size rules). |
| `spatie/laravel-permission` ^6.3 | Roles/permissions (`HasRoles` on core User, `Role`/`Permission` models, `permission_has_roles` etc. tables), guard `api`. |
| `maatwebsite/excel` ^3.1 | `UsersExport` (FromCollection, WithHeadings) for the users CSV/XLSX export. |
| `fakerphp/faker` ^1.9 | `MaskUserData` listener (anonymisation of deleted users). |

(`firebase/php-jwt` is in `api/composer.json` but is not imported by this package directly; Passport uses it internally.)

## Config, settings, permissions, translations

### Config (`src/config.php`, merged as `ulams_auth`)
- `superadmins` (env `AUTH_SUPERADMIN_EMAIL`), `registration` (enabled), `account_must_be_enabled_by_admin` (disabled), `auto_verified_email` (disabled), `return_url` (null), `socialite_remember_me` (false), `social_login.trusted_domains` (google: gmail.com + env `AUTH_SOCIAL_GOOGLE_TRUSTED_DOMAINS`; facebook: none), `token_expiration_minutes` (5), `version` (env `APP_VERSION`), `max_tokens_per_user` (env `AUTH_MAX_TOKENS_PER_USER`, 50), `device_approve_per_minute` (env `AUTH_DEVICE_APPROVE_PER_MINUTE`, 5), `agent_audit_days` (env `AUTH_AGENT_AUDIT_DAYS`, 365).
- Reads other config: `app.frontend_url` (ReturnUrlPolicy), `ulams_tenancy.platform_hosts` / `ulams_tenancy.platform_api` (TokenScopes, MetaController), `ulams_demo.enabled` (MetaController), `services.facebook.*` / `services.google.*` (Socialite).

### Admin-editable settings (registered via `AdministrableConfig` in `Providers\SettingsServiceProvider`)
`ulams_auth.registration`, `ulams_auth.account_must_be_enabled_by_admin`, `ulams_auth.auto_verified_email` (all `enabled|disabled`), `ulams_auth.return_url` (url), `ulams_auth.socialite_remember_me` (boolean), `ulams_auth.token_expiration_minutes` (integer, not admin-visible), plus `services.facebook.{client_id,client_secret,redirect}` and `services.google.{client_id,client_secret,redirect}` (nullable).

### Permissions (`src/Enums/AuthPermissionsEnum.php`, 27 constants)
`user_manage`, `user_create`, `user_delete`, `user_delete_self`, `user_update`, `user_update_self`, `user_read`, `user_read_self`, `user_read_course-authored` (×2 constants READ_OWNED/LIST_OWNED share the value), `user_list`, `user_verify_account`, `user-group_create`, `user-group_delete`, `user-group_list`, `user-group_list_self`, `user-group_member-add`, `user-group_member-remove`, `user-group_read`, `user-group_read_self`, `user-group_update`, `user-interest_update`, `user-interest_update_self`, `user-setting_update`, `user-setting_update_self`, `user_impersonate`, `token_manage`, `platform_admin`. Seeded on roles admin/tutor/student by `AuthPermissionSeeder`.

### Translations and views
- `resources/lang/en/permissions.php` (33) and `resources/lang/pl/permissions.php` (32) — permission labels, loaded under the `user` translation namespace (`loadTranslationsFrom(..., 'user')`).
- `resources/views/email-verified.blade.php` (22) — e-mail view namespace `auth` (publishable to `resources/views/vendor/auth`).
- `resources/token-scopes.php` (268) — the route→scope-area map (data, not translation): ~150 `[pattern, area, options?]` entries; areas: courses, users, enrolments, settings, events, certificates, commerce, reports, lti, builder, living-course, learner, tokens, webhooks, platform, identity, scim + pseudo-areas `public`/`none`; first match wins, unmapped routes denied for scoped tokens. `ulams:tokens:export-scopes` regenerates `resources/token-scopes.json` for the CLI.

## Tests

Base: `tests/TestCase.php` (51) extends `Ulams\Core\Tests\TestCase`, seeds `AuthPermissionSeeder`, registers Passport/Categories/ModelFields providers, sets `passport.client_uuids = true` and trusted origins. `tests/Models/Client.php` (11) is a Passport client model override (string id). Tests need the Postgres test DB (core TestCase) but no external services: Socialite is Mockery-mocked, notifications/events faked, uploads faked.

| File | Tests | Covers |
|---|---|---|
| tests/API/Admin/UserApiTest.php (1374) | 37 | admin user CRUD, filters, avatar, settings, interests endpoints |
| tests/API/Admin/UserGroupApiTest.php (550) | 17 | group CRUD, tree, members, permissions |
| tests/API/Admin/UserInterestsApiTest.php (134) | 4 | admin interest add/remove/update |
| tests/API/Admin/UserSettingsApiTest.php (167) | 4 | admin settings patch/put |
| tests/API/Admin/ConfigApiTest.php (235) | 1 | admin config endpoint interaction with auth settings |
| tests/API/AuthApiTest.php (768) | 26 | register, login, logout, refresh, password forgot/reset, e-mail verification, registerable groups |
| tests/API/ProfileApiTest.php (499) | 26 | profile me/update/auth-data/password/interests/settings/avatar/delete + deletion flow (uses `travel()`, `UploadedFile::fake()`) |
| tests/API/SocialAuthApiTest.php (657) | 43 | social login redirect/callback/exchange/complete, trusted-domain linking, pre-user flow (Mockery-mocked SocialiteManager, `travel()`) |
| tests/API/ReturnUrlValidationTest.php (244) | 12 | return-URL allow-list on all redirect logins |
| tests/API/ScopedTokensApiTest.php (347) | 24 | scoped token issue/list/revoke/update, scope enforcement, resource limits, presets |
| tests/API/TokenUsageApiTest.php (131) | 6 | usage counters and summary endpoint |
| tests/API/DeviceLoginApiTest.php (291) | 18 | RFC 8628 device code flow: code, poll, approve, deny, expiry |
| tests/API/DeactivationRevokesTokensTest.php (89) | 4 | deactivating/deleting a user revokes tokens (RevokeUserTokens) |
| tests/Console/DisarmLegacySocialPasswordsCommandTest.php (118) | 6 | legacy social password command incl. dry-run |
| tests/Support/GroupTreeTest.php (77) | 4 | GroupTree descendants, cycles, depth |
| tests/Unit/EnforceKeyMicroTest.php (72) | 6 | EnforceKey/TokenScopes micro logic |
| tests/Unit/InvalidReturnUrlExceptionQwenTest.php (42) | 5 | InvalidReturnUrlException behaviour |
| tests/Unit/IssuedTokenQwenTest.php (49) | 3 | IssuedToken value object |
| tests/Unit/LoginHandoffExceptionQwenTest.php (53) | 6 | LoginHandoffException reasons |

Total 279 test methods. The `*QwenTest.php` names are unusual (probably renamed from `*Test.php`); they are plain PHPUnit tests.

## Proposed task split

Base 1013 (plan file `port/tasks/101300-plan-auth.md` exists). Go code goes to `api-go/auth/` (Go package `auth`). Each task reads at most 1,500 PHP lines; handler tasks have at most 4 routes grouped by controller; infrastructure (Socialite HTTP, avatar file processing) gets its own task. Every task ports the PHPUnit tests of what it builds where noted, plus the two-tenant isolation test for handlers.

| # | Type | Files (lines) | Reads | Depends on |
|---|---|---|---|---|
| 101301 | migrations+models | 16 migrations (489); models User 75, Group 116, GroupUser 9, PreUser 72, SocialAccount 37, UserSetting 43, ApiTokenMeta 43, ApiTokenUsage 21, AgentAuditLog 33, DeviceAuthorization 58, LoginHandoffCode 33, LoginHandoffState 29; traits HasCompositePrimaryKeyTrait 90, HasGroups 27, HasOnboardingStatus 21, UserHasSettings 18, ExtendableModelTrait 10; Casts/UserSettingValueCast 30; 6 enums (100); 5 factories (96) | ~1447 | core models/migrations task |
| 101302 | services (user+auth) | Services/AuthService 81, UserService 308; Repositories/UserRepository 189; contracts AuthServiceContract 17, UserServiceContract 64, UserRepositoryContract 34; criteria AdditionalField* 57, AssignableBy 27, HideServiceUsers 22, LastLogin 22; DTOs UserSaveDto 134, UserUpdateDto 42, UserUpdateKeysDto 105, UserUpdateSettingsDto 45, UserUpdateInterestsDto 40, UserUpdateAuthDataDto 36, UserFilterCriteriaDto 85, ExtendableDto 52, ModelKeysDtoContract 7; Rules MatchOldPassword 20, NoHtmlTags 18 | ~1427 | 101301 |
| 101303 | services (groups+tokens) | Services/UserGroupService 144, PersonalAccessTokenService 132, DeviceAuthorizationService 224; Repositories/UserGroupRepository 38; contracts UserGroupServiceContract 57, UserGroupRepositoryContract 12, PersonalAccessTokenServiceContract 44, DeviceAuthorizationServiceContract 43; DTOs UserGroupDto 54, UserGroupFilterCriteriaDto 49; criteria UserGroupRoot 19, UserGroupSearch 70; Support TokenScopes 191, TokenContext 56, TokenUsage 80, IssuedToken 17, EnforceKey 12, GroupTree 63; resources/token-scopes.php 268 | ~1415 | 101301, 101302 |
| 101304 | services (social+handoff) | Services/SocialAccountService 321, LoginHandoffService 207; Repositories/PreUserRepository 33, SocialAccountRepository 33; contracts SocialAccountServiceContract 39, PreUserRepositoryContract 11, SocialAccountRepositoryContract 11; Support/ReturnUrlPolicy 44; Rules/AllowedReturnUrl 22; all 7 Exceptions (107) | ~846 | 101302, 101303 |
| 101305 | middleware+providers+policies | Middleware EnforceTokenScopes 115, RecordAgentAudit 96, OnboardingCompleted 43, RegistrationEnabled 20, StripTokenPrefix 37; providers UlamsAuthServiceProvider 144, EventServiceProvider 45, AuthServiceProvider 38, SettingsServiceProvider 36; config.php 36; policies UserPolicy 100, GroupPolicy 60, ApiTokenPolicy 60, DeviceAuthorizationPolicy 32 | ~862 | 101303 |
| 101306 | events+listeners+commands+seeders | 15 Events (201); 6 Listeners (274); 6 Commands (264); seeders AuthPermissionSeeder 73, UserGroupsSeeder 20; Notifications/ResetPassword 30; Exports/UsersExport 80; views/email-verified.blade.php 22 | ~964 | 101302, 101304, 101305 |
| 101307 | handlers (public auth) | MetaController 41, RegisterApiController 68, LoginApiController 62, LogoutApiController 20; requests RegisterRequest 61, LoginRequest 22, LogoutRequest 26; resources LoginResource 16, UserResource 71, UserSimpleResource 23; swagger MetaSwagger 25, RegisterSwagger 72, LoginSwagger 83, LogoutSwagger 26. Routes: meta, register, login, logout (4). Tests: parts of AuthApiTest | ~490 | 101302, 101305, 101306 |
| 101308 | handlers (password+email) | AuthApiController 205 (forgotPassword, resetPassword, verifyEmail, resendEmailVerification); requests ForgotPasswordRequest 31, ResetPasswordRequest 32, ResendVerificationEmailRequest 24; Swagger/AuthSwagger 334 (read the four operations). Routes: password/forgot, password/reset, email/verify, email/resend (4). Tests: AuthApiTest password/verification parts | ~660 | 101307 |
| 101309 | handlers (social) | AuthApiController 205 (socialRedirect, socialCallback, socialExchange, completeSocialData); requests SocialAuthRequest 28, SocialCallbackRequest 21, SocialExchangeRequest 17, CompleteSocialDataRequest 22. Routes: social/{provider}, social/{provider}/callback, social/exchange, social/complete/{token} (4). Infrastructure note: Socialite outbound HTTP — record Go client candidate in DEPENDENCIES.md. Tests: SocialAuthApiTest 657, ReturnUrlValidationTest 244 | ~1000 | 101304, 101308 |
| 101310 | handlers (refresh+groups) | AuthApiController 205 (refresh, registerableGroups); request RefreshTokenRequest 16. Routes: auth/refresh, auth/registerable-groups (2). Tests: AuthApiTest refresh part | ~250 | 101308 |
| 101311 | handlers (profile read/update) | ProfileAPIController 163 (me, update, updateAuthData, updatePassword); requests MyProfileRequest 26, ProfileUpdateRequest 35, ProfileUpdateAuthDataRequest 28, ProfileUpdatePasswordRequest 33; Swagger/ProfileSwagger 459 (read the four operations). Routes: profile/me GET+PUT, profile/me-auth, profile/password (4). Tests: ProfileApiTest parts | ~750 | 101307 |
| 101312 | handlers (profile interests/settings) | ProfileAPIController 163 (interests, settings, settingsUpdate); requests UpdateInterests 29, UserSettingsUpdateRequest 35. Routes: profile/interests, profile/settings GET+PUT (3). Tests: ProfileApiTest parts | ~260 | 101311 |
| 101313 | handlers (profile deletion+avatar) | ProfileAPIController 163 (uploadAvatar, deleteAvatar, delete, initProfileDeletion, confirmDeletionProfile — 5 methods but avatar is file processing: split below); requests UploadAvatarRequest 28, ProfileDeleteRequest 19, InitProfileDeletionRequest 27. Routes: profile/delete/init, profile DELETE, profile/delete/{userId}/{token} (3). Tests: ProfileApiTest deletion parts | ~240 | 101312 |
| 101314 | handlers (avatar file processing) | ProfileAPIController@uploadAvatar + UserController@uploadAvatar/deleteAvatar; requests UploadAvatarRequest 28, Admin/UserAvatarUploadRequest 23, Admin/UserAvatarDeleteRequest 11; UserService::uploadAvatar/deleteAvatar (from 101302). Routes: profile/upload-avatar, admin/users/{id}/avatar POST+DELETE (3). File/media processing — own task per size rules. Tests: ProfileApiTest avatar parts | ~150 | 101313 |
| 101315 | handlers (user tokens) | TokenController 103 (index, store, current); requests ListTokensRequest 20, CreateTokenRequest 39, CurrentTokenRequest 19; resources ApiTokenResource 39, ApiTokenCreatedResource 20; Swagger/TokenSwagger 96, TokenSchemas 62. Routes: auth/tokens GET+POST, auth/tokens/current (3). Tests: ScopedTokensApiTest parts | ~400 | 101303, 101307 |
| 101316 | handlers (user token manage) | TokenController 103 (destroy, update, usage); requests RevokeTokenRequest 11, UpdateTokenRequest 18, TokenUsageRequest 17, TokenInRouteRequest 34. Routes: auth/tokens/{id} DELETE+PATCH, auth/tokens/{id}/usage (3). Tests: ScopedTokensApiTest, TokenUsageApiTest 131 | ~220 | 101315 |
| 101317 | handlers (admin tokens) | TokenAdminController 83 (index, destroy, update); request AdminListTokensRequest 27; Swagger/TokenAdminSwagger 76. Routes: admin/tokens GET, admin/tokens/{id} DELETE+PATCH (3). Tests: ScopedTokensApiTest admin parts | ~220 | 101315 |
| 101318 | handlers (admin token audit) | TokenAdminController 83 (usage, audit, agentAudit); requests TokenUsageRequest 17, TokenAuditRequest 17, AgentAuditListRequest 27; resource AgentAuditResource 36. Routes: admin/tokens/{id}/usage, admin/tokens/{id}/audit, admin/agent-audit (3). Tests: TokenUsageApiTest, ScopedTokensApiTest audit parts | ~200 | 101317 |
| 101319 | handlers (admin users read/create) | UserController 152 (listUsers, createUser, getUser); requests UsersListRequest 31, UserCreateRequest 55, UserGetRequest 21, Admin/UserAssignableDto 27; resources UserFullResource 54, UserCollection 11, UserFullCollection 23; Swagger/UserSwagger 366 (read the three operations). Routes: admin/users GET+POST, admin/users/{id} GET (3). Tests: UserApiTest parts | ~740 | 101302, 101307 |
| 101320 | handlers (admin users update/delete) | UserController 152 (partialUpdateUser, updateUser, deleteUser); requests UserUpdateRequest 58, UserDeleteRequest 11; DTOs Admin/UserUpdateDto 67, Admin/UserUpdateKeysDto 62. Routes: admin/users/{id} PATCH+PUT+DELETE (3). Tests: UserApiTest parts | ~300 | 101319 |
| 101321 | handlers (admin user settings) | UserSettingsController 51 (list, patch, put); requests Admin/UserSettingsListRequest 11, Admin/UserSettingsUpdateRequest 35; resources UserSettingResource 28, UserSettingCollection 31; Swagger/UserSettingsSwagger 132. Routes: admin/users/{id}/settings GET+PATCH+PUT (3). Tests: UserSettingsApiTest 167 | ~300 | 101319 |
| 101322 | handlers (admin user interests) | UserInterestsController 65 (list, update, add, delete); requests Admin/UserInterestsListRequest 11, UserInterestsUpdateRequest 29, UserInterestAddRequest 24, UserInterestDeleteRequest 33; resources UserInterestResource 25, UserInterestCollection 11; Swagger/UserInterestsSwagger 177. Routes: admin/users/{id}/interests GET+PUT+POST, admin/users/{id}/interests/{interest_id} DELETE (4). Tests: UserInterestsApiTest 134 | ~400 | 101319 |
| 101323 | handlers (user groups read) | UserGroupsController 97 (listGroups, listGroupsTree, listWithUsers, getGroup); requests Admin/UserGroupListRequest 24, UserGroupGetRequest 11; resources UserGroupResource 35, UserGroupDetailedResource 37, UserGroupTreeResource 31; Swagger/UserGroupsSwagger 388 (read the four operations). Routes: admin/user-groups GET, /tree, /users, /{id} GET (4). Tests: UserGroupApiTest parts | ~680 | 101303, 101307 |
| 101324 | handlers (user groups write) | UserGroupsController 97 (createGroup, updateGroup, deleteGroup); requests Admin/UserGroupCreateRequest 24, UserGroupUpdateRequest 23, UserGroupDeleteRequest 11. Routes: admin/user-groups POST, PUT+PATCH /{id}, DELETE /{id} (3). Tests: UserGroupApiTest parts | ~180 | 101323 |
| 101325 | handlers (user groups members) | UserGroupsController 97 (addMember, removeMember); requests Admin/UserGroupMemberAddRequest 28, UserGroupMemberRemoveRequest 34. Routes: admin/user-groups/{id}/members POST, /{id}/members/{user_id} DELETE (2). Tests: UserGroupApiTest member parts | ~190 | 101324 |
| 101326 | handlers (device login public) | DeviceAuthController 123 (code, token); requests Device/DeviceCodeRequest 31, DeviceTokenRequest 24; Swagger/DeviceAuthSwagger 108. Routes: auth/device/code, auth/device/token (2). Tests: DeviceLoginApiTest parts | ~290 | 101303, 101305 |
| 101327 | handlers (device login approval) | DeviceAuthController 123 (show, approve, deny); requests Device/DeviceRequestInRouteRequest 31, ApproveDeviceRequestRequest 23, DenyDeviceRequestRequest 11, ShowDeviceRequestRequest 11. Routes: auth/device/requests/{user_code} GET, /approve, /deny (3). Tests: DeviceLoginApiTest approval parts | ~230 | 101326 |
| 101328 | tests (admin users) | tests/API/Admin/UserApiTest 1374 (+ TestCase 51, Client 11) | ~1440 | 101319-101322 |
| 101329 | tests (admin groups/settings/interests/config) | tests/API/Admin/UserGroupApiTest 550, UserSettingsApiTest 167, UserInterestsApiTest 134, ConfigApiTest 235 | ~1090 | 101328 |
| 101330 | tests (auth+profile) | tests/API/AuthApiTest 768, ProfileApiTest 499 | ~1270 | 101329 |
| 101331 | tests (social+return URLs) | tests/API/SocialAuthApiTest 657, ReturnUrlValidationTest 244 | ~900 | 101330 |
| 101332 | tests (tokens+device+deactivation) | tests/API/ScopedTokensApiTest 347, DeviceLoginApiTest 291, TokenUsageApiTest 131, DeactivationRevokesTokensTest 89 | ~860 | 101331 |
| 101333 | tests (unit+support) | tests/Console/DisarmLegacySocialPasswordsCommandTest 118, tests/Support/GroupTreeTest 77, tests/Unit/* 216 | ~410 | 101332 |
| 101399 | review | compares Go package with this inventory route by route; writes review.md + deviations.md | — | all above |

Notes for the planner: tasks 101307-101327 each also port the focused PHPUnit tests of their routes (the 101328-101333 tasks cover the remaining large test files and the unit tests); every handler task adds the two-tenant isolation test. `UsersExport` (101306) needs a Go Excel candidate recorded in `port/DEPENDENCIES.md` or parked in `deviations.md`. The Socialite HTTP client (101309) and the avatar upload (101314) are the infrastructure items.

## Unknowns

- Columns `current_timezone`, `onboarding_completed`, `points`, `notification_channels`, `access_to_directories` are referenced (core `User` casts, `MaskUserData` generators, `HasOnboardingStatus`) but their migrations were not located inside this package; they likely come from later core migrations I did not read.
- `resources/lang/pl/permissions.php` (32 lines) and `resources/views/email-verified.blade.php` (22) were not read in full; the PL file is assumed to carry the same keys in Polish (not verified line by line).
- The five factories were not read in full (small, dev-only).
- `Ulams\Core\Repositories\BaseRepository` internals (search/paginate/criteria application) belong to the core package and were not read; the Go port must match whatever core provides there.
- The exact JSON field lists of the 16 Http\Resources were not all read; the review task must compare them route by route.
- Passport's own tables (`oauth_access_tokens`, `oauth_refresh_tokens`, `oauth_auth_codes`, `oauth_clients`, `oauth_client_endpoints`) come from the Passport package migrations, not this one; their exact shape was not read here.
- Whether the `identity` package really issues `scim`-kind tokens (only referenced in comments in this package) was not verified.
- `tests/API/Admin/ConfigApiTest.php` has 1 test method by my count but is 235 lines; its exact coverage was not read.
- The `OnboardingCompleted` middleware is unwired (commented out in the app kernel); whether any Go route should still enforce it is a product decision.

INVENTORY-COMPLETE