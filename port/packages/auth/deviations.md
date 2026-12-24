# Deviations: api-go/auth

Deliberate differences between the Go port (`api-go/auth/`) and the PHP
application's behaviour. Each entry names the PHP behaviour, the Go
behaviour, and why. Written for task 101301 (the auth data layer); later
tasks (the HTTP layer, the model-event listeners 101308, the interests
relation 101302) append to this file.

## 1. The users soft-delete and onboarding migrations are no-ops

- **PHP** — `2022_05_05_120500_add_soft_delete_to_users_table.php` adds
  `deleted_at` to `users`, and the core scaffold already carries
  `onboarding_completed`; the auth package's alter of `user_settings.value`
  (2022_01_26) changes the column type on a table the core migration
  2021_02_01_181131 created.
- **Go** — every migration guards on the schema state it changes
  (`schema.HasTable` / `schema.HasColumns`), so against a database this port
  already migrated the two users alters are no-ops: `deleted_at` already
  exists (the scaffold's users migration), and the `user_settings` table is
  core's. The migrations still run and still create the tables on a fresh
  database, in the PHP order and under the PHP names.
- **Why** — the Go app uses the existing PHP schema; a guarded migration is
  a no-op where the column already exists and creates it where it does not,
  the way the task requires.

## 2. The categories and model_fields tables belong to later packages

- **PHP** — `Ulams\Auth\Models\User` has an `interests()` relation
  (belongs_to_many Category via the `category_user` pivot) and an
  onboarding-status accessor that counts the interests; the `categories` and
  `model_fields` tables are owned by the categories and model-fields
  packages.
- **Go** — the `category_user` pivot is auth's and its migration is ported
  here, but the `interests` relation and the onboarding-status accessor land
  with task 101302, once the `contracts.Categories` interface exists: the
  Category type and the categories table are not ported yet, and a ported
  package may not import another ported package directly.
- **Why** — Go forbids import cycles; the relation crosses the package
  boundary through `app/contracts` (port/CONTRACTS.md), the way the other
  cross-package relations do.

## 3. The PHP model events become model-event listeners (task 101308)

- **PHP** — `Ulams\Auth\Models\User` boots two hooks: `deleting` dispatches
  `AccountDeleted`, and `updated` dispatches `AccountBlocked` when
  `is_active` turns false. The listeners (RevokeUserTokens,
  EmailAnonymisation, RemoveUserSocialAccounts, MaskUserData) run in-process.
- **Go** — `api-go/auth/events.go` carries the two event types
  (`AccountDeleted`, `AccountBlocked`) now; the dispatch hooks and their
  listeners are registered as model-event listeners in task 101308.
- **Why** — the framework's model-event hooks and the listener registration
  are a later task's concern (the HTTP layer wires them); the event types
  are defined now so 101308 only adds the hooks and the listeners.

## 4. UserSettingValueCast becomes a function and a method

- **PHP** — `Ulams\Auth\Casts\UserSettingValueCast` casts the
  `user_settings.value` column: values of keys starting `option_` read as
  booleans (`'1'`/`'true'`/`1`/`true` → true, everything else false), every
  other key keeps its stored string.
- **Go** — the framework has no model casts, so `api-go/auth/casts.go`
  carries `UserSettingValue(key string, value *string) any` — the cast's
  logic as a standalone function — and `UserSetting.ValueAsBool()`, the
  boolean reading of one setting. The read path calls them where the PHP
  cast fires.
- **Why** — there is no cast hook on a framework model; a function on the
  read path is the straightforward counterpart. The PHP cast also answers
  true for the integers 1 and the booleans true; those reach the cast only
  when code writes the attribute before the read, and the Go column is a
  string, so the string forms carry the same meaning.

## 5. The composite primary keys become single-ID key handling

- **PHP** — `UserSetting` and `GroupUser` carry composite primary keys
  (`(user_id, key)` and `(user_id, group_id)`) through
  `HasCompositePrimaryKeyTrait` (`$incrementing = false`,
  `$timestamps = false`); the trait overrides `getKey()`, `setKeysForSaveQuery`
  and the delete/update key binding.
- **Go** — the framework's model machinery supports a single `ID` field, so
  both models map `ID` to the `user_id` column and carry the second key
  column (`Key`, `GroupID`) as an explicit field. Operations that need both
  key columns — updating or deleting one setting, one pivot row — go through
  the query builder with `WhereEq` on both columns, the counterpart of the
  trait's `setKeysForSaveQuery`.
- **Why** — the framework has no composite-key support; mapping the ID to
  the first key column and querying on both columns is the port's key
  handling, recorded here as the task requires.

## 6. AgentAuditLog immutability aborts with an error

- **PHP** — `AgentAuditLog` boots `updating(fn () => false)`, which cancels
  every update silently: the model's `save()` answers without writing.
- **Go** — the framework's `Updating` hook aborts an update by returning an
  error, so `api-go/auth/models.go` returns `ErrAgentAuditLogImmutable` from
  the hook. A caller that updates an audit-log row gets the error instead of
  a silent no-op.
- **Why** — the framework's hook has no "cancel silently" outcome; the error
  is the port's counterpart, and it is stricter, not looser: the row is
  still never changed.

## 7. The encrypted columns need the encrypter on the tenant connections

- **PHP** — `DeviceAuthorization.access_token_encrypted`,
  `LoginHandoffCode.payload` and `LoginHandoffState.data` are encrypted
  `text` columns; Laravel encrypts them with the application key on every
  connection.
- **Go** — the framework attaches the encrypter to the connections the
  application opens from `APP_KEY`, but the tenancy package opens each
  tenant's pool itself (`db.Open`), so the tenant connections carried no
  encrypter and the encrypted columns failed on first use. Task 101301
  wires the application's encrypter into the tenant pools
  (`tenancy.Pools.WithEncrypter`, set in the tenancy package's Register from
  `cfg.App.Key`), so the encrypted columns round-trip on the tenant
  connections the way they do on the application's own.
- **Why** — the tenant pools are the connections every tenant model query
  runs on; without the encrypter the auth package's encrypted columns cannot
  work in the multi-tenant application. A missing or invalid `APP_KEY`
  leaves the pools without an encrypter, the framework's deferred-error
  behaviour: the encrypted columns then fail on first use with the
  framework's missing-encrypter error.

## 8. The permission count is 28, not the inventory's 27

- **PHP** — `AuthPermissionsEnum` declares 28 constants and the
  `AuthPermissionSeeder` inserts every one of them through `asArray()`.
- **Go** — `api-go/auth/package.go` declares all 28 names in
  `AuthPermissions` and `permissions.Define`s them in the package Register,
  so `permissions:sync` inserts them into the tenant databases the way the
  PHP seeder does. The package inventory counts 27 because it misses
  `user_list_course-authored` (`USER_LIST_OWNED`).
- **Why** — the PHP enum and seeder are the reference; the inventory's count
  is one short. All 28 are declared.

## 9. The auth User embeds the core models.User

- **PHP** — `Ulams\Auth\Models\User` extends `Ulams\Core\Models\User`, which
  carries every PHP column, the Roles relation and the
  FullName/EmailVerified/AvatarURL methods.
- **Go** — `api-go/auth/user.go` defines `type User struct` embedding
  `models.User` and adding the two auth relation fields (`Groups`,
  `Settings`). The framework's reflection flattens the embedded struct's
  columns and key, so the embedded model's fields are the auth user's
  fields; the round-trip test in `models_test.go` proves it (create a user,
  load it with its groups and settings).
- **Why** — the task's decision: embed rather than duplicate the PHP
  columns, and verify the nested embedding with a round-trip test. The
  fallback (defining `auth.User` with `model.Model` and the duplicated
  columns) was not needed.

## 10. The PHP factories become inline test rows

- **PHP** — the package ships UserFactory, GroupFactory, PreUserFactory,
  SocialAccountFactory and UserSettingFactory for the PHPUnit tests.
- **Go** — the tests build the rows inline (`api-go/auth/models_test.go`);
  there is no shared factory package yet.
- **Why** — the factories are dev-only; inline rows keep the tests
  self-contained until a shared factory package exists. Recorded as the task
  allows ("Go factories or inline test rows").

## 11. The social_accounts dedup migration keeps its data step

- **PHP** — `2026_10_22_100100_add_unique_provider_index_to_social_accounts`
  deletes the duplicate rows first (keeping `MIN(id)` per provider and
  provider_id) and then adds the unique index.
- **Go** — the ported migration runs the same delete-then-index sequence,
  guarded on the index's absence, so a database that already carries the
  index is a no-op and a database with duplicates converges on the PHP
  result.
- **Why** — the task requires the data step to be ported; the guard keeps it
  idempotent against an already-migrated database.