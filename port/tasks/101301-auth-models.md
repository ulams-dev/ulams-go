needs: 000030 000040 000050 000060 000070 000080 000090 000100 101001
gate: port/gates/go.sh auth
mode: yolo
commit: feat(auth): port the auth migrations, models, enums and permission declarations
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the data layer of the `auth` package: its 16 migrations, its 12 models,
the auth `User` model, the enums, the `UserSettingValueCast` and the 27
permission declarations. Read `port/LARAVEL-GO-NOTES.md` §4 (migrations,
models, relations) first; copy the shape of `api-go/example/` and
`api-go/core/`. The full route table, JSON shapes and cross-package map are
in `port/packages/auth/inventory.md` — read the sections this task names.

## Already ported — do not recreate

- The `users` table and every PHP column on it (first_name, last_name, email,
  phone, is_active, password, remember_token, password_reset_token,
  email_verified_at, path_avatar, gender, age, country, city, street,
  postcode, current_timezone, onboarding_completed, deleted_at): core task
  101001 and `api-go/models/user.go`. Not read.
- The permission tables and the Passport `oauth_*` tables:
  `api-go/permissions/migrations`, `api-go/passport`. Not read.
- The `user_settings` table (core migration 2021_02_01_181131, task 101001);
  only the auth alter of its `value` column is ported here.

## PHP to read (line counts verified with `wc -l`)

Migrations, `api/packages/auth/database/migrations/` (489 lines total):
2020_12_28_103405_create_category_user_table.php (37),
2021_08_31_000000_create_user_groups_tables.php (33),
2021_09_16_000000_add_fields_to_groups_table.php (24),
2022_01_26_130000_change_user_settings_value_field_type_.php (22),
2022_05_05_120500_add_soft_delete_to_users_table.php (22),
2023_02_12_080500_create_social_accounts_table.php (26),
2023_02_12_090500_create_pre_users_table.php (26),
2023_07_05_113318_add_delete_user_token_column_to_users_table.php (22),
2023_10_17_095647_add_soft_delete_to_groups_table.php (22),
2026_10_10_100000_create_api_token_meta_table.php (34),
2026_10_10_100100_create_agent_audit_log_table.php (44),
2026_10_10_100200_create_device_authorizations_table.php (39),
2026_10_20_310000_create_api_token_usage_daily_table.php (34),
2026_10_22_100000_create_login_handoff_tables.php (51),
2026_10_22_100100_add_unique_provider_index_to_social_accounts.php (28),
2026_10_30_110000_add_resource_ids_to_api_token_meta_table.php (25).

Models, traits and the cast, `api/packages/auth/src/` (~430 lines):
Models/User.php (75), Models/Group.php (116), Models/GroupUser.php (9),
Models/PreUser.php (72), Models/SocialAccount.php (37),
Models/UserSetting.php (43), Models/ApiTokenMeta.php (43),
Models/ApiTokenUsage.php (21), Models/AgentAuditLog.php (33),
Models/DeviceAuthorization.php (58), Models/LoginHandoffCode.php (33),
Models/LoginHandoffState.php (29), Models/Traits/HasCompositePrimaryKeyTrait.php
(90), Models/Traits/HasGroups.php (27), Models/Traits/HasOnboardingStatus.php
(21), Models/Traits/UserHasSettings.php (18),
Models/Traits/ExtendableModelTrait.php (10), Casts/UserSettingValueCast.php (30).

Enums, `api/packages/auth/src/Enums/` (~100 lines): AuthPermissionsEnum.php
(46), TokenExpirationEnum.php (10), GenderType.php (11), OnboardingStatus.php
(11), SettingStatusEnum.php (11), SocialiteProvidersEnum.php (11).

About 1,020 lines in total.

## Tables (PHP column names; never rename)

- `category_user` — user_id, category_id, timestamps; PK (user_id,
  category_id); FK user_id → users cascade. The FK to categories is commented
  out in PHP; the `categories` table is owned by the categories package (not
  yet ported).
- `groups` — id, timestamps, name, registerable (bool default false),
  parent_id (nullable, no FK), deleted_at.
- `group_user` — group_id, user_id; PK (user_id, group_id); FKs cascade.
- `social_accounts` — id, user_id FK→users, provider, provider_id,
  timestamps; unique (provider, provider_id).
- `pre_users` — id, first_name, last_name (nullable), token, provider,
  provider_id, timestamps.
- `user_settings` — alter `value` to text nullable (the table is core's).
- `users` — alter: add `delete_user_token` longText nullable. `deleted_at`
  already exists (scaffold/core) — record the no-op.
- `api_token_meta` — id, token_id(100) unique FK→oauth_access_tokens.id
  cascade, kind(16) default 'cli', agent_name(100) nullable, created_via(16)
  default 'admin', rate_limit_per_minute nullable, last_used_at nullable,
  last_used_ip(45) nullable, timestamps, resource_ids json nullable.
- `agent_audit_log` — id, token_id(100) nullable, user_id nullable,
  agent_name(100) nullable, client(32) nullable, user_agent(255) nullable,
  method(8), route_name(150) nullable, path(500), route_params json nullable,
  status smallint, dry_run bool default false, idempotency_key(255) nullable,
  request_id(64) nullable, duration_ms nullable, ip(45) nullable, created_at.
  No FKs on purpose; indexes (token_id,created_at), (user_id,created_at),
  created_at. updated_at is null (append-only).
- `device_authorizations` — id, device_code_hash(64) unique,
  user_code_hash(64) indexed, client_name(100), agent_name(100) nullable,
  requested_scopes json, approved_scopes json nullable, status(16) default
  'pending', user_id nullable, token_id(100) nullable,
  access_token_encrypted text nullable, ip(45) nullable, user_agent(255)
  nullable, last_polled_at nullable, expires_at indexed, timestamps.
- `api_token_usage_daily` — id, token_id(100) FK→oauth_access_tokens cascade,
  day date, requests/errors/rate_limited unsigned int default 0, timestamps;
  unique (token_id, day).
- `login_handoff_states` — id, state_hash(64) unique, protocol(16),
  provider(64), host(255), return_to text, challenge(64), data text nullable,
  expires_at indexed, consumed_at nullable, timestamps.
- `login_handoff_codes` — id, code_hash(64) unique, kind(16), host(255),
  user_id nullable, challenge(64), remember_me bool default false, payload
  text nullable, expires_at indexed, consumed_at nullable, timestamps.

Port each PHP migration as one guarded Go migration (HasTable/HasColumns), in
the same order and under the same name, so running against a database the PHP
application already migrated is a no-op. The social_accounts unique-index
migration deletes duplicate rows first (keep MIN(id) per provider+provider_id)
— port that data step too.

## The User model (the decision of this task)

The PHP `Ulams\Auth\Models\User` extends `Ulams\Core\Models\User` (already
ported as `api-go/models/user.go`, which carries every PHP column, the Roles
relation and the FullName/EmailVerified/AvatarURL methods) and adds the
relations groups(), settings(), interests(), the onboarding-status accessor
and the model-fields trait.

Decision: create `api-go/auth/user.go` with `type User struct` embedding
`models.User` and adding the auth relation fields — `Groups []Group`
(belongs_to_many via group_user, the HasGroups trait) and `Settings
[]UserSetting` (has_many, the UserHasSettings trait). The interests relation
(belongs_to_many Category via category_user) is added in task 101302 with the
`contracts.Categories` interface, because the Category type and the categories
table belong to the categories package (not yet ported).

Verify the nested embedding (auth.User embeds models.User embeds
model.Model) with a round-trip test: create a user, load it with its groups
and settings. If the framework's model machinery does not see the embedded
model.Model or the inherited fields, fall back to defining auth.User with
`model.Model` and the duplicated PHP columns; record the fallback.

The PHP model events (deleting → AccountDeleted, updated → AccountBlocked when
is_active turns false) become model-event listeners registered in task 101308;
define the two small event structs (Events/AccountDeleted.php 7,
Events/AccountBlocked.php 7) now and leave the dispatch hook, or leave both to
101308 — decide and record.

## Models

One Go struct per PHP model, `model.Model` embedded, explicit columns with
`json` tags matching the PHP column names, nullable columns as pointers,
`json:"-"` for the PHP `$hidden` (device_code_hash, user_code_hash,
access_token_encrypted, code_hash, payload, state_hash), `TableName()` for
each. Casts: requested_scopes/approved_scopes/route_params/resource_ids are
`db.JSON[...]`; last_used_at/expires_at/consumed_at/last_polled_at are
`*time.Time`; the payload/data encrypted columns are `crypt.Encrypted[...]`;
day is `date.Date`. AgentAuditLog is append-only (no updated_at, immutable
rows). UserSetting carries the composite primary key (user_id, key) — port
HasCompositePrimaryKeyTrait as the model's key handling (`$incrementing=false`,
`$timestamps=false`); record how.

## Enums, permissions and the cast

`api-go/auth/enums.go`: AuthPermissionsEnum (the 27 names in the inventory),
TokenExpirationEnum, GenderType, OnboardingStatus, SettingStatusEnum,
SocialiteProvidersEnum as typed constants (the `api-go/core/enums.go` pattern —
no enum dependency). In the package Register, `permissions.Define(...)` all 27
AuthPermissionsEnum names so `permissions:sync` inserts them (the example
package's pattern). `api-go/auth/casts.go`: UserSettingValueCast — values of
keys starting `option_` read as booleans ('1'/'true'/1/true → true, else
false); the framework has no model casts, so apply it in the UserSetting read
path or as a method; record.

## Go files to create or change

- api-go/auth/package.go — Package, New(), Register: app.Migrations,
  permissions.Define; idempotent.
- api-go/auth/migrations/migrations.go — the 16 guarded migrations.
- api-go/auth/models.go (or one file per model) — the 11 non-User models.
- api-go/auth/user.go — the auth User model.
- api-go/auth/enums.go, api-go/auth/casts.go
- api-go/bootstrap/app.go — add auth.New() to Options.Packages.
- port/CONTRACTS.md — add the exceptions-table row `core | app/core` if the
  core task did not (the auth package imports app/core and app/models like
  tags/bookmarksnotes/settings do).
- port/packages/auth/deviations.md — create it; record the entries below.

## Tests

Go tests (package auth_test): every model round-trips (create, read, the
casts, the composite key, the append-only AgentAuditLog, the unique indexes);
the migrations are no-ops against an already-migrated database; a two-tenant
check — a group and a user of tenant a are invisible to tenant b. The PHP
factories (UserFactory 10, GroupFactory 20, PreUserFactory 24,
SocialAccountFactory 22, UserSettingFactory 20) are dev-only; add Go factories
under api-go/database/factories or build rows in the tests; record.

## Deviations to record

- users.deleted_at and onboarding_completed already exist (scaffold/core); the
  auth soft-delete migration is a no-op.
- The categories and model_fields tables are owned by the categories and
  model-fields packages (not yet ported); the category_user pivot is auth's,
  the interests relation and the additional fields go through contracts
  (task 101302).
- The PHP model events become model-event listeners (task 101308).
- The UserSettingValueCast and the composite primary key have no framework
  counterpart; ported as methods / key handling.
- The factories become Go factories or inline test rows.