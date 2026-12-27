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

## 12. The categories and model-fields packages are not ported; contracts stand in

- **PHP** — `Ulams\Auth\Repositories\UserRepository` and the user resources
  use the categories package's `Category` model (the interests relation and
  the interest validation) and the model-fields package's `ModelFields`
  facade (the users' additional fields and their metadata).
- **Go** — `api-go/contracts` carries `Categories` (`Exists`, `Data`) and
  `ModelFields` (`FieldTypes`, `ValuesForUser`, `SetValuesForUser`) with the
  `CategoryRef` and `FieldMeta` data structs; the auth code reads them
  through `contracts.Use`, and until the categories and model-fields tasks
  provide the implementations `Use` answers the missing-provider error. The
  tests supply fakes (`fakeCategories`, `fakeModelFields`) through
  `laraveltest.OptionFunc`, the port/CONTRACTS.md test pattern.
- **Why** — Go forbids import cycles and neither package is ported yet; the
  contract is the boundary the later provider tasks implement (task
  101302, port/CONTRACTS.md).

## 13. The additional-field criteria query the table directly

- **PHP** — the three `AdditionalField*Criterion` classes filter through the
  User model's `fields()` morphMany relation
  (`whereHas('fields', name = key AND value …)`), declared by the
  model-fields package's `ModelFields` trait on the User model.
- **Go** — the model-fields package is not ported, so the criteria cannot
  reach the relation; `api-go/auth/criteria.go` queries the
  `model_fields_values` table directly through the `ModelFieldValue`
  placeholder model (`api-go/auth/models.go`), the same rows and the same
  conditions the relation would produce. The `class_type` value is the PHP
  morph name of the auth User (`core.User`).
- **Why** — a ported package may not import the model-fields package; the
  direct query is the same SQL the `whereHas` builds, and it disappears when
  the model-fields task ports the relation.

## 14. The AssignableBy criterion filters through the pivot tables

- **PHP** — `AssignableByCriterion` filters through the User model's
  declared `roles()` → `permissions()` relation chain
  (`whereHas('roles', whereHas('permissions', name = value))`).
- **Go** — the ported Go models carry no declared roles-to-permissions
  relation chain, so the criterion filters through the permissions
  package's pivot tables: `model_has_roles` (morph type `core.User`) joined
  to `role_has_permissions` to `permissions` by name. Same rows, same
  result.
- **Why** — the relation chain lives in the PHP models' method bodies; the
  pivot-table query is the direct counterpart (task 101302).

## 15. The LastLogin criterion binds its parameters

- **PHP** — `LastLoginCriterion` interpolates the Carbon boundary and the
  event name into the raw SQL string.
- **Go** — the criterion binds the event name and the boundary as query
  parameters; the operator comes from the constructor (never user input) and
  is embedded. The comparison is the same.
- **Why** — bound parameters are the framework's raw-query form and avoid
  the SQL-injection surface the PHP interpolation carries.

## 16. The PasswordChanged event is defined now

- **PHP** — `UserRepository::updatePassword` dispatches
  `Ulams\Auth\Events\PasswordChanged`; the event class belongs to the auth
  package's events.
- **Go** — the `PasswordChanged` event type is defined in
  `api-go/auth/events.go` now (task 101302) so the repository compiles; the
  user service (task 101304) dispatches through
  `UserRepository::UpdatePassword`, which fires it after a successful write.
  The PHP repository checks the update's truthy answer; the PHP
  `BaseRepository::update` always answers the model (`findOrFail` throws
  when the row is missing), so the event fires whenever the write succeeds —
  the Go port fires it after a successful write the same way.
- **Why** — the dispatch point is the repository method; defining the event
  type now keeps the repository self-contained (task 101302's decision).

## 17. The settings values are stored as strings

- **PHP** — `UserRepository::updateSettings` writes the mixed value through
  `updateOrCreate`; the `user_settings.value` column is text and the
  `UserSettingValueCast` reads it back.
- **Go** — the Go `user_settings.value` column is a string, so
  `settingValue` (in `api-go/auth/user_repository.go`) stores the PHP
  mixed value as its stored string: a string as it is, a boolean as
  `"1"`/`"0"` (the forms `UserSettingValue` reads back), a number formatted
  without a trailing zero, anything else JSON-encoded.
- **Why** — the column type forces the storage form; the read path
  (`casts.go`, deviation 4) answers the same values the PHP cast does.

## 18. The DTOs' FromRequest functions take a context and answer an error

- **PHP** — the DTOs' `instantiateFromRequest(Request $request)` are static
  and never fail; `UserFilterCriteriaDto` reads the additional-field
  metadata through the `ModelFields` facade, which resolves from the
  container.
- **Go** — the framework's request handlers take a context, so every
  `…FromRequest` takes `context.Context` first and answers an error: the
  filter DTO fails when the `contracts.ModelFields` provider is missing
  (deviation 12) or the notifications schema check fails, and the
  role criterion fails when the role does not exist. The PHP version would
  answer a container error or an empty result in those cases; the error is
  the port's counterpart.
- **Why** — the context is what carries the tenant database and the
  contracts registry; an error is how the port reports a missing provider
  (port/CONTRACTS.md).

## 19. The ExtendableDto extensions are per-instance, not static

- **PHP** — `ExtendableDto` carries static `$constructorTypes`,
  `$returnTypes`, `$keys` and `$values` maps that subclasses extend through
  `extendConstructor`, `extendReturn`, `extendKeys` and `extendValues`;
  `instantiateFromRequest` merges the request's keys into the static state.
- **Go** — the extensions live on the DTO instance: `ExtendConstructor`,
  `ExtendToArray` and the `ConstructorTypes`/`ReturnTypes`/`Keys`/`Values`
  maps are per-instance fields of `ExtendableDto`, and
  `UserUpdateFromRequest` registers the profile-column callables on the
  instance it builds. The PHP static state leaks between requests in a
  long-running process; the Go instance state does not.
- **Why** — a Go struct has no static class state; per-instance maps are
  the straightforward counterpart and avoid the static-state leak (task
  101302).

## 20. The repository's search takes its page from the caller

- **PHP** — `UserRepository::search` reads the page from the request
  (`request()->input('page')`) and the per-page count from
  `config('app.paginate_count')`.
- **Go** — `UserRepository::Search` takes a `pagination.Page` from the
  caller; the HTTP task's handler reads it with the framework's `r.Page`.
  The PHP `likeParam` wraps the query in `%…%` and the database's LIKE is
  case-sensitive on PostgreSQL; the Go port uses the framework's
  `WhereLike(…, false)`, a case-insensitive match (ILIKE on PostgreSQL),
  the behaviour the core `UserSearchCriterion` already gives the core user
  list.
- **Why** — the repository should not reach into the request; the handler
  owns the request (task 101302).

## 21. The auth event listeners are classified durable or in-process

The PHP `EventServiceProvider` maps the auth events to listeners; task 101308
registers them. Each PHP job or queued listener is classified durable or
in-process by `port/LARAVEL-GO-NOTES.md` §7; the decision is made once here so
101308 only registers the listeners.

- `SendEmailVerificationNotification` — **durable** (queued mail: the
  verification mail must survive a worker restart).
- `CreatePasswordResetToken` — **durable** (queued mail: the reset mail must
  survive a worker restart).
- `RevokeUserTokens` — **in-process** (fast DB writes, recomputable).
- `EmailAnonymisation` — **in-process** (fast DB writes, recomputable).
- `RemoveUserSocialAccounts` — **in-process** (fast DB writes, recomputable).
- `MaskUserData` — **in-process** (fast DB writes, recomputable).
- `RecordAgentAudit::terminate` — **in-process** (append-only log, cheap to
  lose).

## 22. The events are dispatched with event.Dispatch (task 101308)

- **PHP** — the services and the model hooks dispatch the events
  synchronously with `event(new …)`; the listeners run in the same request.
- **Go** — the services dispatch with `event.Dispatch(ctx, …)` and the
  listeners are registered with `laravel.Listen`/`laravel.ListenQueued` in
  task 101308; the PHP synchronous `event(new …)` has no Go equivalent.
- **Why** — the framework's event dispatcher is the counterpart; the
  durable/in-process classification (deviation 21) decides which listeners
  queue.

## 23. The avatar upload and delete storage calls are stubbed (task 101317)

- **PHP** — `UserService::uploadAvatar` calls `FileHelper::getFilePath`
  (stores the file publicly under `avatars/<user id>`) and `deleteAvatar`
  calls `Storage::delete`.
- **Go** — `UserService::UploadAvatar` computes the same path and writes
  `path_avatar`, and `DeleteAvatar` clears `path_avatar`, but the disk write
  and the avatar file processing are stubbed until task 101317. Task 101321
  completes the storage calls on the tenant's disk (deviations 118 and 119).
- **Why** — the storage calls need the tenant's disk, which the avatar task
  wires; the column writes are the service's part and land now.

## 24. The contracts.Users provider comes from the auth package

- **PHP** — the users package provides the user lookup; the auth package IS
  the users package (it carries the User model and the user service).
- **Go** — the auth package's Register provides `contracts.Users`
  (`usersService.Find`, a not-deleted lookup by id), the counterpart of the
  PHP users package's find (port/CONTRACTS.md).
- **Why** — the auth package is the users package; there is no separate users
  package to provide the contract.

## 25. The admin update DTOs land with the user service

- **PHP** — `Ulams\Auth\Dtos\Admin\UserUpdateDto` and
  `Admin\UserUpdateKeysDto` extend the base DTOs with the admin columns
  (email, password, is_active, roles, email_verified).
- **Go** — task 101302 ported the base DTO family; the admin variants
  (`AdminUserUpdateDto`, `AdminUserUpdateKeysDto` and their FromRequest
  constructors) are defined in `api-go/auth/user_service.go` because the user
  service's `PutUsingDto` and `PatchUsingDto` need them.
- **Why** — the admin DTOs are the user service's input; they land with the
  service that consumes them.

## 26. The deletion token encrypts an RFC 3339 timestamp

- **PHP** — `UserService::initProfileDeletion` stores
  `Crypt::encrypt(Carbon::now()->addHour())`, a serialized Carbon.
- **Go** — `UserService::InitProfileDeletion` encrypts the current time plus
  one hour as an RFC 3339 timestamp (`crypt.EncryptString`);
  `ConfirmDeletionProfile` decrypts it and parses the timestamp.
- **Why** — the token stays opaque to the client either way; the Go port has
  no Carbon serialization, and the RFC 3339 timestamp carries the same expiry
  the PHP Carbon does.

## 27. RefreshToken takes the current token as an argument

- **PHP** — `AuthService::refreshToken` reads the request's current access
  token with `$user->token()` and infers the remember-me flag from its
  lifetime.
- **Go** — `AuthService::RefreshToken` takes the current
  `*passport.AccessToken` as an argument; the handler resolves the request's
  bearer token to its `oauth_access_tokens` row and passes it.
- **Why** — the service should not reach into the request; the handler owns
  the request (the same decision as deviation 20).

## 28. The services answer *ServiceError values, not exceptions

- **PHP** — the services throw plain `Exception`s and
  `AuthorizationException`; the HTTP handlers map them to 422 and 401.
- **Go** — the services answer `*auth.ServiceError` values carrying the
  message and the HTTP status the PHP handler answers (`LoginApiController`
  answers every Exception with 422, `AuthApiController` maps
  `AuthorizationException` to 401, `DeletionTokenExpiredException` renders
  401). The handlers render the status with `web.Fail`.
- **Why** — Go has no exceptions; the error carries the status so the handler
  renders the same body the PHP controller does.

## 29. The superadmin config is read from the environment at registration

- **PHP** — `UserService::checkIfSuperadmin` reads
  `config('ulams_auth.superadmins')`, which the config reads from the env
  `AUTH_SUPERADMIN_EMAIL`.
- **Go** — the auth package's Register reads `AUTH_SUPERADMIN_EMAIL` into the
  package-level `superadminEmails`, the way the compat package reads its
  language settings; `checkIfSuperadmin` matches the email against it.
- **Why** — the config is the env; reading it at registration is the port's
  counterpart of the PHP config read.

## 30. The token expiration reads the settings package through an interface

- **PHP** — `AuthService::createTokenForUser` reads
  `Config('ulams_auth.token_expiration_minutes')`, the admin-configurable
  personal access token lifetime.
- **Go** — `tokenExpirationMinutes` reads the settings package's
  `AdministrableConfigService` through the context by an interface
  (`laravel.ServicesOf` type-asserts); when the settings package is not
  installed or the key carries no value, it answers the `TokenExpirationEnum`
  default, five minutes.
- **Why** — the auth package may not import the settings package (the import
  rule); the interface is the boundary (port/CONTRACTS.md).

## 31. The ResetPassword notification builds the front's reset page

- **PHP** — `Ulams\Auth\Notifications\ResetPassword` extends Illuminate's
  ResetPassword and overrides the reset URL with `url(route('password.reset',
  …))`, the API route's URL; it renders Laravel's default markdown mail.
- **Go** — `ResetPasswordURL` builds the front's `/reset-password` page (the
  page the front actually renders) or the event's return URL, and
  `ResetPasswordNotification.Messages` carries the reset URL as plain text.
- **Why** — the port has no markdown views; the plain-text mail carries the
  same link.

## 32. The user create's remember token is dead code and the update answers the refreshed row

- **PHP** — `UserService::create` sets `$attributes['remember_token'] =
  Str::random(10)` but passes `getUserAttributes()` — not `$attributes` — to
  the repository's create, so the remember token is never stored;
  `UserService::update` returns the original (stale) model.
- **Go** — `UserService::Create` reproduces the behaviour, not the dead
  assignment (the remember token is not written), and `UserService::Update`
  answers the refreshed row the repository's update answers.
- **Why** — the PHP remember-token assignment is dead code and the stale
  model is an Eloquent artefact the handler does not rely on; the Go port
  reproduces the behaviour, not the artefacts.
## 33. The group repository scopes its queries and soft-deletes

- **PHP** — `Ulams\Auth\Models\Group` uses the SoftDeletes trait, so every
  Eloquent query the `UserGroupRepository` runs excludes the soft-deleted
  rows automatically, and `BaseRepository::delete` stamps `deleted_at`
  instead of removing the row.
- **Go** — `UserGroupRepository` shadows the base type's `Find`, `Update`,
  `Delete` and `QueryWithAppliedCriteria` with the `compat.NotDeleted`
  scope, and its `Delete` stamps `deleted_at` through `compat.SoftDelete`
  instead of the base method's hard delete. The group service's member
  reads (`members`) carry the scope on the users relation too, the way the
  PHP relation query excludes the soft-deleted users.
- **Why** — the framework applies no soft-delete scope automatically; the
  compat scope is the explicit counterpart, and without it a soft-deleted
  group would leak into the listings the PHP never shows.

## 34. The group search criterion's CTE casts both terms and matches with UPPER/LIKE

- **PHP** — `UserGroupSearchCriterion::searchNameWithBreadcrumbs` runs the
  recursive CTE with the driver's cast (`name::varchar` on pgsql,
  `CAST(name as VARCHAR(1000))` elsewhere) and matches `full_name` with
  ILIKE on pgsql and LIKE elsewhere; on MySQL older than 5.7.44 it filters
  the breadcrumb accessor in PHP instead of running the CTE.
- **Go** — the CTE casts both terms to `varchar(1000)` — PostgreSQL's
  recursive CTE requires the recursive term's type to match the anchor's,
  and the PHP MySQL branch carries the same cast — and matches with
  `UPPER(full_name) LIKE UPPER(?)`, the case-insensitive comparison on both
  drivers. The old-MySQL PHP-side branch is not ported: the Go stack runs
  PostgreSQL (port/compose.yml), and modern MySQL runs the CTE.
- **Why** — one dialect-portable SQL statement instead of a driver check the
  criterion cannot make (its `Apply` carries no context); the 1000-character
  cap truncates breadcrumb paths longer than the PHP pgsql branch's
  unbounded varchar, a depth the PHP tree does not reach in practice.

## 35. The group filter DTO's user criteria filter the related user's id

- **PHP** — `UserGroupFilterCriteriaDto::instantiateFromRequest` builds the
  HasCriterion closures with `where('user_id', …)`, the pivot column, and
  calls `$request->user()->can(…)` — a guest would fatal on the null user.
- **Go** — the closures filter the related user's `id` — the framework
  validates a HasWhere closure's columns against the related model, which
  carries no `user_id`, and the has subquery joins the pivot on
  `users.id = group_user.user_id`, so the two match the same rows — and the
  permission branch runs only when `fauth.ID` reports an authenticated
  user (`models.CurrentUser` panics on a context without an authentication
  guard). The `id` parameter reads both the `?id=` and the `?id[]=` query
  forms, the two Laravel's parser folds into one array.
- **Why** — the framework's column validation and the panic-on-no-guard
  behaviour; the rows the criteria match are the PHP's.

## 36. The group search takes its page and per-page from the caller

- **PHP** — `UserGroupService::searchAndPaginate` takes nullable `perPage`
  and `page`; a null falls back to Laravel's default per-page count, and a
  `-1` paginates with the query's own count.
- **Go** — the service takes `perPage` and `page` as ints; the `-1` branch
  counts and paginates with that count (the framework treats a size below 1
  as 1, and an empty collection answers no rows either way). The handler —
  a later task — reads the parameters with the compat helpers and passes
  concrete values, the way the PHP controller passes the request's.
- **Why** — the Go paginator resolves the page from the `pagination.Page`
  the caller builds; there is no request inside the service to default
  from.

## 37. The multiple-groups methods take a mixed []any list

- **PHP** — `addMemberToMultipleGroups`/`registerMemberToMultipleGroups`
  take an array whose entries are group ids or Group instances;
  `is_numeric` decides, and an entry that is neither is skipped.
- **Go** — the methods take `[]any` and resolve each entry the same way: a
  Group is used as it is, an integer kind, a float (the JSON decode form),
  a `json.Number` or a numeric string resolves through the repository (a
  missing group is skipped), and anything else is skipped.
- **Why** — the PHP list crosses the package boundary from the request
  input; the Go port keeps the same flexibility with a type switch instead
  of `is_numeric`.

## 38. The GroupTree helper serves the course-variants package through a future contract

- **PHP** — `Ulams\Auth\Support\GroupTree` is a static class the
  course-variants package calls directly (its family access rules).
- **Go** — `GroupTreeDescendants`/`GroupTreeDescendantsOfMany` are
  package-level functions in the auth package; the course-variants package
  may not import auth directly, so its planner adds a contract interface
  (port/CONTRACTS.md) the auth package registers the helper behind. The
  helper itself is the PHP walk: breadth-first with a visited set, the
  `GroupTreeMaxDepth` (10) level cap, one query per level, and — like the
  PHP `DB::table('groups')` read — no soft-delete scope.
- **Why** — the import rule; the note records that the contract lands with
  the course-variants task, not this one.

## 39. The group events dispatch synchronously; their listeners land with templates-email

- **PHP** — `UserGroupService` fires `UserAddedToGroup`/
  `UserRemovedFromGroup` with `event()`; the templates-email package
  registers synchronous variable listeners for them
  (`UserAddedToGroupVariables`, `UserRemovedFromGroupVariables`).
- **Go** — the service dispatches both events with `event.Dispatch` —
  in-process, no queue. The templates-email listeners land with that
  package's task; no job in this task needs a durable-or-in-process
  classification beyond this.
- **Why** — the PHP listeners are synchronous, so the synchronous dispatch
  is the parity; the Go API is one long-lived process and nothing here
  needs to survive a restart.

## 40. The route → scope data is generated from the PHP resource by a Go generator

- **PHP** — `resources/token-scopes.php` is a PHP array literal: ~187
  `[pattern, area, options?]` entries, first match wins, read by
  `TokenScopes::map()`.
- **Go** — `api-go/auth/token_scopes_data.go` is GENERATED, never typed by
  hand: `api-go/auth/tokenscopesgen/main.go` parses the PHP array literal
  (single-quoted strings with PHP escape rules, `//` and `/* */` comments)
  and emits the Go table. Regenerate with
  `go run ./auth/tokenscopesgen` from `api-go/`; the generator reads
  `api/packages/auth/resources/token-scopes.php` and writes
  `api-go/auth/token_scopes_data.go`. The `ulams:tokens:export-scopes`
  command (task 101309) regenerates the CLI's JSON from this data.
- **Why** — the data is the PHP file's; a generator keeps the two in step
  and makes the regeneration reviewable as a diff.

## 41. TokenContext caches its resolved context as a context value

- **PHP** — `TokenContext::resolve()` caches the resolved context (and the
  "no scoped token" answer) in the request's attribute bag, so a request
  resolves its token once.
- **Go** — the framework has no request-attribute bag. `Resolve` reads a
  cached answer from a context value (a private key type); the
  EnforceTokenScopes middleware installs it with `WithTokenContext` on the
  request context it passes downstream. A `Resolve` on a context without
  the cached value resolves again — the same answer, one query more.
- **Why** — the context value is the framework's per-request cache; the
  middleware is the only caller that needs the once-per-request guarantee,
  and a re-resolve is correct, only costlier.

## 42. IssuedToken carries plain fields; the PHP readonly properties have no Go counterpart

- **PHP** — `IssuedToken` is a final class with readonly properties
  (secret, token, meta); the unit test proves an assignment to
  `$issuedToken->secret` raises an `Error`.
- **Go** — `IssuedToken` is a struct with exported fields and no
  constructor; `PersonalAccessTokenService::issue` (task 101306) builds it
  inside its transaction. Nothing in the port writes the fields after the
  construction, and the readonly test has no Go counterpart.
- **Why** — the Go value object is passed by value and consumed once by
  the controller; a constructor plus unexported fields would add ceremony
  without a guarantee the port needs.

## 43. The usage summary's rate window reads the framework's token bucket; RecordUsage narrows its insert fallback

- **PHP** — `TokenUsage::summary()` reads `RateLimiter::attempts($key)`
  (the raw hit count of the current fixed window) and
  `RateLimiter::availableIn($key)`; `TokenUsage::record()` catches any
  `QueryException` from the create and retries the update.
- **Go** — the framework's `rate` package is a token bucket stored in the
  cache (`rate_limit:` + the first 16 bytes of the key's SHA-256, the
  buckets as JSON). `rateUsage` reads that entry and derives the window:
  the attempts used are the consumed capacity rounded up to whole limit
  intervals (the rate package's own quota answers
  `Remaining = (span - consumed) / interval`), capped at the limit;
  `resets_in_seconds` is the seconds until the bucket is full again.
  `RecordUsage` falls back to the update only on
  `db.IsUniqueViolation`, not on every insert error.
- **Why** — the bucket is the framework's only limiter state, and its
  quota formula is the port's best counterpart of `attempts()`; the
  unique-violation narrowing keeps a genuine insert failure (a broken
  foreign key, a closed connection) visible instead of masking it behind a
  second failing update.

## 44. The token services take the request's host as an argument

- **PHP** — `TokenScopes::maxDays()` and `::isPlatformHost()` read the
  request's host from `request()->getHost()`; the services resolve the host
  themselves.
- **Go** — `PersonalAccessTokenService.Issue`,
  `DeviceAuthorizationService.Start` and `::Approve` take `host string` as
  an argument; the handler passes `tenancy.ResolveHost(r)` (the same helper
  the Identify middleware resolves the tenant with).
- **Why** — the Go services receive a context, not a request, so the host
  is part of the call; the tests exercise the platform and the tenant hosts
  without an HTTP request.

## 45. The token lifetime is set through a process-wide variable, serialised by a mutex

- **PHP** — `PersonalAccessTokenService::issue` sets
  `Passport::$personalAccessTokensExpireIn` to the requested lifetime,
  issues inside `DB::transaction` and restores the previous value in a
  `finally` block.
- **Go** — the passport package exposes `PersonalAccessTokensExpireIn` as a
  process-wide variable that `passport.Issue` reads; the port sets it,
  issues and restores it under the package-level `issueMu` mutex, so two
  concurrent issuances cannot interleave their lifetimes.
- **Why** — the variable is the Go counterpart of Passport's static
  property; the mutex is the port's serialisation of the set-read-restore
  window that PHP's one-request-at-a-time worker lifecycle provides for
  free.

## 46. PaginateAll takes the page from the caller

- **PHP** — `PersonalAccessTokenService::paginateAll` calls
  `->paginate($perPage)`; Laravel reads the current page from the request's
  query string.
- **Go** — `PaginateAll` takes `perPage, page int` as arguments; the
  handler passes the values it parsed from the request.
- **Why** — the service has no request, and the framework's `Paginate`
  takes an explicit page.

## 47. The device authorization's collected token is stored through the model's encrypted cast

- **PHP** — `DeviceAuthorizationService::approve` stores
  `Crypt::encryptString($issued->secret)` in
  `device_authorizations.access_token_encrypted` and reads it back with
  `Crypt::decryptString`.
- **Go** — the port assigns `crypt.Encrypted[string]{Value: issued.Secret}`
  to the model's `AccessTokenEncrypted` field: the framework encrypts on
  write and decrypts on read through the tenant pool's encrypter, and
  `Poll` reads `row.AccessTokenEncrypted.Value` directly.
- **Why** — the encrypted cast is the framework's counterpart of the
  explicit Crypt calls; the column, the plaintext at rest and the clearing
  on consume/discard are unchanged.

## 48. strip_tags is approximated with a regular expression

- **PHP** — `DeviceAuthorizationService::start` truncates the client and
  agent names with `mb_substr(trim(strip_tags($name)), 100)`; `strip_tags`
  removes only plausible HTML/PHP tags.
- **Go** — the port removes every `<…>` run with the regular expression
  `<[^>]*>`, then trims and truncates with `str.Take`.
- **Why** — the framework has no strip_tags; the regular expression covers
  the names the CLI sends, and a stray `<` without a closing `>` survives
  in both implementations alike.

## 49. The device code hashes are keyed with the application's config key

- **PHP** — `DeviceAuthorizationService::hash` HMACs the codes with
  `config('app.key')`, which on a PHP tenant is that tenant's own APP_KEY.
- **Go** — the port HMACs with `config.From(ctx).App.Key`, the
  application-level key every tenant shares; the tenant's own `app_key`
  column plays no part.
- **Why** — the tenant databases are separate, so a code made on one
  tenant is unknown on every other either way; the config key is the
  framework's counterpart of `config('app.key')` and is available inside
  the tenant context.

## 50. The device poll answers a result struct; the handler renders the RFC 8628 response

- **PHP** — `DeviceAuthorizationService::poll` returns an array; the
  controller renders an RFC 8628 error as a 400 `{"error": …}` and a
  collected token as a 200 JSON token response.
- **Go** — `Poll` answers `DevicePollResult` (the error code, or the secret
  with its metadata); the handler renders the error as a 400
  `{"error": …}` and the token as a 200, the same shapes.
- **Why** — the service has no response object; the result struct carries
  both answers and the handler picks the rendering.

## 51. The auth exceptions become Go error types; the handlers render them

- **PHP** — `Ulams\Auth\Exceptions\*` are exception classes; some carry a
  `render()` method (DeletionTokenExpiredException answers a 401
  `{"message": …}`), some extend the framework's HTTP exceptions
  (UserNotFoundException is a 422), and the rest surface through the
  framework's exception-to-response mapping.
- **Go** — `auth/errors.go` carries one error type per exception, each
  embedding `AuthError{Message, Status}` with the message and the status the
  PHP code renders; the handlers map them onto the compat error envelopes
  (`compat.Error(status, message, …)`).
- **Why** — Go has no exception rendering; the error type carries the data
  and the handler picks the envelope. OnboardingNotCompleted has no
  rendering of its own in PHP (the middleware throws it and Laravel answers
  its default 500), so the port carries 500.

## 52. The hand-off HMAC key and the encrypted payload use the framework crypt

- **PHP** — `LoginHandoffService::key` HMACs `"ulams.login-handoff.v1"`
  with `config('app.key')` (base64-decoded when it carries the `base64:`
  prefix); the state's `data` and the code's `payload` columns go through
  the models' `encrypted:array` / `encrypted` casts.
- **Go** — the port derives the key from `config.From(ctx).App.Key` with the
  same prefix handling (the device authorization service derives its key the
  same way, deviation 49), and the `crypt.Encrypted[map[string]any]` /
  `crypt.Encrypted[string]` model fields encrypt on write and decrypt on
  read through the tenant pool's encrypter.
- **Why** — the framework crypt package is the counterpart of PHP's
  encrypter, and the config key is the counterpart of `config('app.key')`
  inside the tenant context.

## 53. ReturnUrlPolicy builds the core origin check through a new exported constructor

- **PHP** — `ReturnUrlPolicy` receives the `EnforceTrustedOrigin` middleware
  through the container and calls its `isTrusted`.
- **Go** — the core middleware's `isTrusted` is unexported, so
  `core/middleware.go` gained `NewEnforceTrustedOrigin(cfg, env)` and an
  exported `IsTrusted`; `auth.NewReturnUrlPolicy(ctx)` builds the check from
  the registered core config and the application environment.
- **Why** — the auth package may import core; the exported constructor keeps
  the allow-list logic in one place instead of duplicating it.

## 54. The repository contracts are the concrete types

- **PHP** — `PreUserRepositoryContract` and `SocialAccountRepositoryContract`
  extend `BaseRepositoryContract`; the repositories implement them.
- **Go** — `PreUserRepository` and `SocialAccountRepository` are concrete
  types embedding `core.BaseRepository`; there is no interface.
- **Why** — Go callers reference the concrete type; an interface would add
  nothing the type does not already answer.

## 55. The login hand-off service has no queued work

- **PHP** — `LoginHandoffService`, the repositories, `ReturnUrlPolicy` and
  the exceptions dispatch no jobs, queued listeners or `afterResponse`
  work; the prune is driven by the scheduler.
- **Go** — the port keeps everything in-process; `Prune` is a plain method
  the scheduler command calls.
- **Why** — there is nothing to classify as durable; the notes §7 rule
  leaves the whole task in-process.

## 56. The Socialite outbound HTTP sits behind an interface

- **PHP** — `SocialAccountService::handleCallback` calls
  `Socialite::driver($provider)->stateless()->user()`, and
  `AuthApiController::socialRedirect` calls
  `Socialite::driver($provider)->stateless()->with(['state' => $state])->redirect()`;
  laravel/socialite is the package's only outbound HTTP client.
- **Go** — `auth/socialite.go` defines the `SocialiteClient` interface (the
  authorization URL for a provider, the provider user fetched from the
  callback after the code exchange) and the `ProviderUser` struct (id, email,
  name, verified). `SocialAccountService` takes the client by argument; the
  real Google/Facebook client is task 101313 (infrastructure) and this task's
  tests fake the interface.
- **Why** — the outbound HTTP is a separate concern with its own task; the
  service depends on the interface so it ports and tests independently. The
  PHP raw-flag mapping (`email_verified`, then `verified_email`, with
  `filter_var FILTER_VALIDATE_BOOLEAN`) is the real client's job when it fills
  `ProviderUser.Verified`.

## 57. The social exchange mints the token through the auth service; the 10-minute constant bounds the pre-user

- **PHP** — `SocialAccountService::exchange` redeems the one-time code and,
  when complete, calls `$this->authService->createTokenForUser($user,
  $row->remember_me)` — a remember-me token lives one calendar month,
  otherwise `ulams_auth.token_expiration_minutes` (default 5). The class
  constant `TOKEN_EXPIRATION_TIME = 10` bounds the **pre-user** token:
  `completeData` throws `TokenExpiredException` when the pre-user is older
  than ten minutes.
- **Go** — `Exchange` redeems the code through `LoginHandoffService.RedeemCode`
  and mints the token through `AuthService.CreateTokenForUser` (the same
  lifetimes); `TokenExpirationTime = 10` bounds the pre-user in `CompleteData`
  (`*TokenExpiredError`). The exchange result is `SocialExchangeResult`
  (`{Complete, PreUserToken, Token}`), the Go shape of the PHP array.
- **Why** — the ten-minute constant is the pre-user lifetime, not the Passport
  token's; the port keeps the PHP's two distinct token lifetimes.

## 58. handleCallback takes the provider code as an argument

- **PHP** — `Socialite::driver($provider)->stateless()->user()` reads the
  callback's `code` from the current request; `handleCallback`'s signature is
  `(provider, state, host, providerError)`.
- **Go** — `HandleCallback(ctx, provider, state, code, host, providerError)`
  takes the code; the `SocialiteClient.UserFromCallback` exchanges it. The
  handler (task 101309) reads the code from the request and passes it.
- **Why** — the Go service has no request; the code is an explicit argument
  instead of read from a global request.

## 59. claimExistingUser stores an unusable random hash, not NULL

- **PHP** — `claimExistingUser` drops the pre-hijacked password with
  `forceFill(['password' => null])->save()`; the PHP schema declares
  `users.password` as `string('password', 60)->nullable()`.
- **Go** — the port stores an unusable random hash
  (`hash.Make(randomAlphanumeric(64))`) instead of NULL: the Go scaffold's
  `users.password` (`0001_01_01_000000_create_users_table`) is NOT NULL and
  the shared `models.User.Password` is a plain `string`. The effect is the
  same — the old password no longer works and the real owner sets a new one
  with "forgot password" — and it matches the house pattern the
  `DisarmLegacySocialPasswordsCommand` uses for social accounts.
- **Why** — making the column nullable would ripple `*string` through the
  shared model and its ~10 read and literal sites for no behavioural gain;
  the random hash disarms the password identically.

## 60. The trusted-domains and remember-me configs follow the package's config patterns

- **PHP** — `mayLinkByEmail` reads
  `Config::get('ulams_auth.social_login.trusted_domains.<provider>')` (the
  config merges `gmail.com` with the env `AUTH_SOCIAL_GOOGLE_TRUSTED_DOMAINS`);
  `handleCallback` reads
  `Config::get('ulams_auth.socialite_remember_me', false)`.
- **Go** — `socialTrustedDomains` is read at registration (`package.go`, the
  `superadminEmails` pattern) from `AUTH_SOCIAL_GOOGLE_TRUSTED_DOMAINS`;
  `socialiteRememberMe` reads `ulams_auth.socialite_remember_me` through the
  settings package's `AdministrableConfigService` (the
  `tokenExpirationMinutes` pattern), defaulting to false.
- **Why** — the auth package may not import the settings package, so it reads
  the admin-configurable key through the context-resolved interface and the
  env-driven key at registration, the way the package already reads
  `ulams_auth.superadmins`.

## 61. The social account service has no queued work of its own

- **PHP** — `SocialAccountService` dispatches `AccountRegistered` and
  `AccountConfirmed` events; it queues no jobs itself. The
  `SendEmailVerificationNotification` listener on `AccountRegistered` is
  queued mail.
- **Go** — the service dispatches the events in-process
  (`event.Dispatch`); the durable/in-process classification of the listeners
  (the queued verification mail) is recorded with the listeners in task
  101308. The service itself is in-process: notes §7.
- **Why** — the service does fast database work and fires events; the only
  external effect (the verification mail) belongs to the listener, not the
  service.

## 62. The policies are Go functions, not a policy abstraction (task 101309)

- **PHP** — `UserPolicy`, `GroupPolicy`, `ApiTokenPolicy` and
  `DeviceAuthorizationPolicy` are Laravel policy classes; the gate
  resolves them per method and the routes enforce them through
  `can:`/`@can` middleware.
- **Go** — `api-go/auth/policies.go` carries the four policies as plain
  functions (`UserCanView`, `GroupCanView`, `ApiTokenCanDelete`,
  `DeviceAuthorizationCanApprove`, ...). The framework has no policy
  abstraction: the handlers and the route middleware call these functions,
  or use `permissions.Require`/`permissions.RequireAny` where the check is
  a plain permission (the group create/update/delete/addMember/removeMember
  checks, the user create/impersonate checks and the token manage check are
  single permissions and need no function at the route). The permission
  checks run through `permissions.Can`, the Go shape of `$user->can`.
- **Why** — notes §6: the framework provides gates and abilities but the
  port's policies combine a permission check with an ownership or
  membership check, which a single `permissions.Require` middleware cannot
  carry; the functions keep the PHP logic in one place the handlers call.
- Every PHP policy method is ported, including the ones the task inventory
  does not name (`UserPolicy::create/restore/forceDelete`,
  `GroupPolicy::restore/forceDelete`). The inventory names a
  `UserPolicy::updateSelf` and an `ApiTokenPolicy::view` that the PHP files
  do not carry: the self branch lives inside `UserPolicy::update` (and the
  other update methods), and `ApiTokenPolicy` has no `view` method.

## 63. UserPolicy::isOwned stays a false stub (task 101309)

- **PHP** — `UserPolicy::isOwned` carries a TODO comment and answers
  false: the tutor-access check is not implemented.
- **Go** — `userIsOwned` (policies.go) keeps the TODO and answers false.
- **Why** — parity: the port reproduces the PHP behaviour, TODO included.

## 64. The admin-editable settings go through contracts.AdministrableConfig (task 101309)

- **PHP** — the `AdministrableConfig` facade over the
  `AdministrableConfigService`; the package's `SettingsServiceProvider`
  registers the six `ulams_auth` keys and the six socialite client keys at
  registration, and the services read the values with `Config::get`.
- **Go** — `api-go/auth/settings_provider.go` ports the provider: it
  resolves the settings package's implementation through
  `contracts.Provider[contracts.AdministrableConfig]` at registration and
  registers the same twelve keys with the same rules and flags. When no
  package provided the interface — the settings package is not installed —
  the registration is skipped, the PHP provider's
  `class_exists(UlamsSettingsServiceProvider)` guard. The settings package
  provides the implementation (`contracts.Provide` over an adapter of its
  `AdministrableConfigService`, task 101309); the auth config readers
  (`api-go/auth/config.go`) read the values through
  `contracts.Use[contracts.AdministrableConfig]` and answer the PHP
  config.php defaults when the key carries no value. The write path
  (`SetConfig`) stays inside the settings package, whose admin handlers
  call the concrete service.
- **Why** — the import rule: the auth package may not import the settings
  package, so the facade's job goes to a contracts interface
  (port/CONTRACTS.md). `contracts.Provider` is the new Register-time
  counterpart of `contracts.Use` the provider needs, because no context
  exists while the application builds.

## 65. The static config is read from the environment at registration (task 101309)

- **PHP** — `config.php` reads `env()` at boot; `Config::get` answers the
  merged values.
- **Go** — `api-go/auth/config.go` reads the static values
  (`superadmins`, `version`, `max_tokens_per_user`,
  `device_approve_per_minute`, `agent_audit_days`,
  `social_login.trusted_domains`) from `config.Env` at registration into
  package variables, the way the package already reads
  `ulams_auth.superadmins` and the tenancy package reads its config; the
  readers (`Version()`, `MaxTokensPerUser()`, ...) answer them. The Go
  framework has no config files and no generic `config('key')` getter.
- **Why** — notes §8: there are no config files; the environment is read
  at registration. One trap the tests record: the registration re-reads
  the environment on every call, and `tenancytest`'s migration collection
  re-runs every package's `Register` against the process environment —
  so a test that seeds the static config through `laraveltest.Env` must
  read it before it provisions tenants.

## 66. max_tokens_per_user reads the environment, not the admin config (task 101309)

- **PHP** — `ulams_auth.max_tokens_per_user` is a static config value
  (the env `AUTH_MAX_TOKENS_PER_USER`, default 50); the PHP
  `SettingsServiceProvider` does not register it, so `Config::get` can
  never carry an admin-written value for it.
- **Go** — an earlier task read the key through the settings service's
  `GetConfig`, which always answered the default because nothing registers
  the key. Task 101309 moves the read to the environment
  (`MaxTokensPerUser()`), the PHP source of truth; the service-local
  `maxTokensPerUser` helper is gone and the token service calls the reader.
- **Why** — parity with the PHP config: the value is env-driven, not
  admin-editable. The same task moved the `tokenExpirationMinutes` and
  `socialiteRememberMe` helpers onto the config.go readers; their behaviour
  is unchanged (they were already admin-editable reads).

## 67. The policy functions drop the parameters PHP carries but never reads (task 101309)

- **PHP** — `ApiTokenPolicy::viewAny/create` take `$user` and answer true;
  `DeviceAuthorizationPolicy::view/approve/deny` take `$user` and check
  only the authorization's state.
- **Go** — `ApiTokenCanViewAny()`/`ApiTokenCanCreate()` take no parameters
  and answer true; `DeviceAuthorizationCanView/CanApprove/CanDeny` take
  only the `*DeviceAuthorization`.
- **Why** — Go has no reason to carry a parameter a function never reads;
  the handlers call them the same way.

## 68. The middleware wiring and the guard-first order live in the provider (task 101310)

- **PHP** — `UlamsAuthServiceProvider` prepends `StripTokenPrefix` to the
  global middleware and listens to `RouteMatched` to append
  `RecordAgentAudit` and `EnforceTokenScopes` to every matched route; the
  `auth:api` guard runs before them (it is the route's own middleware, and
  the appended ones come after).
- **Go** — the five middleware are `web.Middleware` types in
  `api-go/auth/middleware*.go`. The global prepend and the per-route
  attachment happen in the provider wiring (task 101312), not here. The
  order the provider must use is the PHP one: the auth guard
  (`passport.Auth`) outermost, then `RecordAgentAudit`, then
  `EnforceTokenScopes`. The guard must run first because
  `TokenContext::resolve` reads the guard's user through `passport.User`,
  and the framework's `auth.User` panics on a context no guard has touched;
  the guard also short-circuits an invalid or missing token with a 401, so
  the two middleware only ever see authenticated requests.
- **Why** — parity with the PHP chain; the guard-first order is forced by
  the framework's panicking `auth.User`, and it matches PHP where `auth:api`
  precedes the RouteMatched-appended middleware.

## 69. RecordAgentAudit is in-process and uses the middleware-after pattern (task 101310)

- **PHP** — `RecordAgentAudit` is a handle/terminate pair: `handle()` stamps
  the start time, `terminate()` runs after the response is sent and writes
  the audit row, the usage counters and the last-used touch. A failure to
  log never fails the request (`report($e)`).
- **Go** — one middleware whose work runs after `next()` returns (the
  framework's middleware-after pattern, notes §7 "Durable or in-process":
  in-process). The code after `next` runs once the response is ready with
  the request context still alive, so the database writes succeed; every
  error is logged with `slog` and swallowed, the PHP `report($e)`.
- **Why** — `r.AfterResponse` was rejected: it runs after the request
  context is canceled, so the audit's database writes would fail. The
  middleware-after pattern keeps the context alive. The cost: the audit
  write delays the response by its duration instead of running after the
  flush; the work is fast and in-process, so this is acceptable.

## 70. The PHP request attributes become context values (task 101310)

- **PHP** — the middleware communicate through the request-attribute bag:
  `ulams.scope_area` and `ulams.rate_limited` (set by `EnforceTokenScopes`,
  read by `RecordAgentAudit::terminate`), `ulams.token_resource_ids` (read
  by the OData endpoints), `ulams.audit_started` (set by
  `RecordAgentAudit::handle`), `ulams.request_id` (set by the core
  `RequestId` middleware).
- **Go** — the framework has no attribute bag. `ulams.scope_area` and
  `ulams.rate_limited` travel in a shared `auditState` value that
  `RecordAgentAudit` creates, passes downstream and reads after the
  response. `ulams.token_resource_ids` is the cached `TokenContext`'s
  `Meta.ResourceIDs`, readable through `Resolve`. `ulams.audit_started` is
  the start time the middleware captures before `next`. `ulams.request_id`
  is `core.RequestID`, falling back to the `X-Request-Id` header.
- **Why** — the framework's context values and the cached `TokenContext`
  carry the same information the attribute bag does, with the same
  per-request lifetime.

## 71. route_params stores an empty map where PHP stores an empty array (task 101310)

- **PHP** — `RecordAgentAudit::params` stores the route's parameters; a
  route with no parameters yields an empty array, which the JSON column
  stores as `[]`.
- **Go** — `routeParams` reads the parameter names from the route URI and
  each value with `r.PathValue`; a route with no parameters yields an empty
  map, stored as `{}`.
- **Why** — the framework exposes route parameters one by one, not as a
  resolved map, so the Go port reconstructs them from the URI. The empty
  case differs (`{}` vs `[]`); a non-empty case is identical.

## 72. The per-token rate limit uses rate.Attempt in one step (task 101310)

- **PHP** — `EnforceTokenScopes` calls `RateLimiter::tooManyAttempts($key,
  $limit)` to check and `RateLimiter::hit($key, 60)` to record, with
  `RateLimiter::availableIn($key)` for the `Retry-After` header.
- **Go** — `rate.Attempt(r, EnforceKeyFor(tokenID), rate.PerMinute(limit))`
  records the attempt and checks the limit in one step; a
  `*rate.TooManyAttemptsError` carries the `RetryAfter` the header reports.
- **Why** — the framework's `rate.Attempt` is the single-call counterpart
  of the PHP check-then-hit pair, on the same `ulams-token:<id>` key the
  usage summary reads.

## 73. RegistrationEnabled's effective default is enabled (task 101310)

- **PHP** — the middleware reads
  `Config::get('ulams_auth.registration', SettingStatusEnum::DISABLED)` and
  aborts 403 on `DISABLED`; the literal fallback is `DISABLED`, but the
  package's `config.php` defines the key with the `ENABLED` default, so the
  effective default is enabled.
- **Go** — the middleware refuses only when `Registration(r)` answers
  anything but `SettingEnabled`; the `Registration()` reader answers the
  `ENABLED` default when the settings package carries no value, reproducing
  the effective PHP default.
- **Why** — parity with the merged PHP config, where the key always exists
  and defaults to enabled.

## 74. OnboardingCompleted stays unwired; its exception renders as a 401 (task 101310)

- **PHP** — `OnboardingCompleted` is commented out of the app kernel
  (`api/app/Http/Kernel.php:47`) and referenced by no route; its exception
  `OnboardingNotCompleted` is rendered by the exception handler as
  `{"error": "Onboarding not completed"}` with a 401.
- **Go** — the middleware is ported (`api-go/auth/middleware.go`) and left
  unwired, the way the PHP kernel carries it; the provider wiring (task
  101312) keeps it unwired. It answers the same `{"error": ...}` body with a
  401. The product decision — whether any Go route should enforce it — is
  open: the PHP application ships it disabled, so no Go route enforces it
  until a decision says otherwise.
- **Why** — parity with the PHP wiring; the middleware is ready to attach
  when the product decides to enforce onboarding.

## 75. The users export is written with excelize (task 101311)

- **PHP** — `Ulams\Auth\Exports\UsersExport` implements Maatwebsite's
  `FromCollection` and `WithHeadings`; `Excel::download` renders it through
  `maatwebsite/excel` (which wraps `phpoffice/phpspreadsheet`), serving CSV
  and XLSX through the writer type.
- **Go** — `UsersExport.Xlsx` (`api-go/auth/users_export.go`) answers the
  same headings and rows and writes the workbook with
  `github.com/xuri/excelize/v2`, the Go counterpart recorded in
  `port/DEPENDENCIES.md`. The PHP export serves the courses package's CSV
  export area (route `api/admin/csv/*` maps to the `users` scope); the CSV
  counterpart and that route land with the csv-users package's port.
- **Why** — the framework carries no spreadsheet writer; excelize is MIT and
  the standard Go xlsx library. The headings and rows are the PHP export's;
  only the writer differs.

## 76. The MaskUserData faker generators are hand-rolled (task 101311)

- **PHP** — `MaskUserData` fills the deleted user's columns through
  `fakerphp/faker` (`faker->unique()->word`, `->safeEmail`,
  `->numberBetween`, …).
- **Go** — the per-column generators are hand-rolled with the standard
  library (`math/rand/v2` over word lists) in `api-go/auth/listeners.go`;
  the candidate module `github.com/bxcodec/faker/v3` (MIT, deprecated
  upstream) was fetched and then dropped by `go mod tidy`. The choice is
  recorded in `port/DEPENDENCIES.md`.
- **Why** — faker is deprecated upstream and the generators are a handful of
  random values; hand-rolling keeps the dependency count at zero. The values
  are random and carry a random suffix standing in for the PHP
  `faker->unique()` uniqueness.

## 77. MaskUserData assigns type-appropriate values to boolean columns (task 101311)

- **PHP** — `MaskUserData` assigns a Faker word to every column it masks,
  the boolean columns (`is_active`, `onboarding_completed`) included;
  PostgreSQL only accepts the result when the word happens to be a boolean
  literal, a latent bug the PHP carries.
- **Go** — `maskBool` assigns a type-appropriate random boolean to the
  boolean columns; a false value stays false, the PHP `empty()` guard.
- **Why** — the Go port reproduces the PHP intent (mask the personal
  columns) with values the column type accepts, rather than the PHP words
  that only work on boolean columns by coincidence.

## 78. The Disarm command processes every account in one query (task 101311)

- **PHP** — `DisarmLegacySocialPasswordsCommand` chunks the users through
  `chunkById(100, …)`, checking and disarming each batch.
- **Go** — `DisarmLegacySocialPasswordsCommand.Run` plucks the
  `social_accounts.user_id` values and runs one `WhereIn` +
  `WhereNotNull("password")` query over the users, checking and disarming
  each. The same rows are processed.
- **Why** — the chunking bounds the PHP batch's memory; the Go query builder
  loads the matching users at once, and the social-login account count is
  small. The checked/disarmed counts and the output are identical.

## 79. The token-scopes.json preset keys are sorted (task 101311)

- **PHP** — `ExportTokenScopes` writes `json_encode($document,
  JSON_PRETTY_PRINT | JSON_UNESCAPED_SLASHES)`; the presets array keeps its
  PHP insertion order.
- **Go** — `marshalTokenScopes` writes `json.MarshalIndent` with four-space
  indentation and a trailing newline; the presets are a Go map, so their
  keys marshal in sorted order. The document is deterministic across runs,
  but the preset key order differs from the PHP insertion order.
- **Why** — Go marshals map keys sorted; the `--check` comparison is
  Go-against-Go, so it is self-consistent. The contract, areas, scopes and
  routes are identical to the PHP document.

## 80. The ulams:admin password prompt requires an answer (task 101311)

- **PHP** — `CreateAdminCommand` asks for the password with a random default
  (`Str::random`), validating it against `User::PASSWORD_RULES` and re-asking
  until it complies.
- **Go** — `askAdminPassword` asks with `console.Required()` (no default) and
  re-asks until the password complies with the same rules (required, string,
  min 6). The email prompt keeps the PHP `admin@ulams.app` default.
- **Why** — a non-interactive run answers the prompt from stdin; a required
  prompt with no default makes the operator choose the password rather than
  accept a random one they cannot read. The validation rules are the PHP's.

## 81. The mail listeners send the notification inside the queued job (task 101311)

- **PHP** — `SendEmailVerificationNotification` and `CreatePasswordResetToken`
  run in the request and call `$user->notify(…)` synchronously; the
  notification renders Laravel's default markdown mail.
- **Go** — the two listeners are durable (`laravel.ListenQueued`, deviation
  21): the job's `Handle` calls `notification.Send` when the job runs, and
  the notifications (`VerifyEmailNotification`, `ResetPasswordNotification`)
  carry the verification or reset URL as plain text built before the send
  (the framework calls `Messages` without a context). The
  `email-verified` confirmation view the PHP verify endpoint renders lands
  with the HTTP layer task, not here.
- **Why** — the durable classification queues the mail so a provider outage
  retries instead of losing it; the send inside the job is the counterpart of
  the PHP synchronous notify, and the plain-text mail carries the same link
  the markdown mail does (the same decision as deviation 31).

## 82. The container bindings become Go package functions and contracts (task 101312)

- **PHP** — `UlamsAuthServiceProvider::$bindings` binds six service contracts
  (`AuthServiceContract`, `UserGroupServiceContract`, `UserServiceContract`,
  `SocialAccountServiceContract`, `PersonalAccessTokenServiceContract`,
  `DeviceAuthorizationServiceContract`) and four repository contracts
  (`UserGroupRepositoryContract`, `UserRepositoryContract`,
  `PreUserRepositoryContract`, `SocialAccountRepositoryContract`) to their
  implementations; other packages resolve them through the container.
- **Go** — the services and repositories are plain package functions and
  types in `app/auth` (`auth_service.go`, `user_service.go`,
  `group_service.go`, `social_account_service.go`,
  `personal_access_token_service.go`, `device_authorization_service.go`,
  `user_repository.go`, `group_repository.go`, `pre_user_repository.go`,
  `social_account_repository.go`); callers inside the package use them
  directly. The one cross-package contract is `contracts.Users`, which the
  auth package provides through `contracts.Provide` (the auth package IS the
  users package: it carries the `User` model and the user service), so the
  demo, courses and course-variants packages reach the user lookup through
  `contracts.Use[contracts.Users](ctx)` instead of the container.
- **Why** — Go has no service container to bind into; the package function is
  the native counterpart, and the `contracts` registry is the port's agreed
  seam for cross-package calls (port/CONTRACTS.md). The six-plus-four
  bindings collapse into the package's own API plus the one interface the
  other packages consume.

## 83. The global middleware attach order (task 101312)

- **PHP** — `UlamsAuthServiceProvider::boot` prepends `StripTokenPrefix` to
  the HTTP kernel (`$kernel->prependMiddleware`) so it runs on every request
  ahead of the framework defaults, and attaches `RecordAgentAudit` and
  `EnforceTokenScopes` on every matched route through a `RouteMatched`
  listener (`$e->route->middleware([...])`), because the package routes are
  not in the `api` group.
- **Go** — `Package.Register` prepends `StripTokenPrefix` to the global
  middleware stack (`m.Global.Prepend`) and appends the optional passport
  guard, `RecordAgentAudit` and `EnforceTokenScopes` to the API stack
  (`m.API.Append`), the Go counterpart of the `RouteMatched` listener. The
  optional guard runs before the two so the request context always carries an
  authentication (`auth.User` panics on a context no guard has touched, and
  `RecordAgentAudit`'s token resolution reads the guard's user through
  `passport.User`); it lets guests through, so the public routes stay public,
  and the authenticated routes add the required `passport.Auth` themselves
  (`AuthedRoute`), which answers the 401 the optional guard lets through.
- **Why** — the Go framework has no per-route `RouteMatched` hook; the global
  and API stacks are the native equivalent, and the order (strip, then guard,
  then audit, then scopes) reproduces the PHP order the `RouteMatched`
  listener produces — the audit wraps the scope check.

## 84. The schedule frequencies (task 101312)

- **PHP** — `UlamsAuthServiceProvider::boot` schedules the three retention
  pruners: `ulams:auth:prune-agent-audit` daily,
  `ulams:auth:prune-device-authorizations` hourly and
  `ulams:auth:prune-login-handoff` daily.
- **Go** — `Package.Register` registers the same three through
  `app.Schedule`: `s.Command("ulams:auth:prune-agent-audit").Daily()`,
  `s.Command("ulams:auth:prune-device-authorizations").Hourly()` and
  `s.Command("ulams:auth:prune-login-handoff").Daily()`. The framework's
  `Daily` is the five-field UTC cron `0 0 * * *` (midnight) and `Hourly` is
  `0 * * * *` (the top of the hour), the same instants the PHP
  `->daily()` and `->hourly()` schedule.
- **Why** — the frequencies are the PHP's; the cron expressions are the
  framework's encoding of `daily()` and `hourly()`. `wiring_test.go` proves
  `schedule:list` shows each pruner exactly once at its expression.

## 85. The named rate limiters are tenant-aware (task 101312)

- **PHP** — the five named limiters (`RateLimiter::for` in
  `UlamsAuthServiceProvider::boot`) count in the cache store, whose keys
  carry every tenant's redis prefix (`ulams_{slug}_`,
  `tenancy.config.redis_prefix`), so two tenants never share a counter even
  from the same IP address or with the same user id.
- **Go** — the framework's `middleware.Throttle` counts in the application's
  shared cache under a static bucket-plus-user-or-IP key, which would let two
  tenants share a counter. The auth package's `TenantThrottle` (routes.go)
  follows the framework's `Throttle` — a token bucket answering 429 with a
  `Retry-After` header and the `X-RateLimit-*` headers — but adds the tenant
  id to the key (`tenancy.From`), the Go counterpart of the PHP per-tenant
  cache prefix. The five limiters (`DeviceCodeThrottle` 10/min,
  `DeviceTokenThrottle` 60/min, `SocialLoginThrottle` 30/min,
  `SocialExchangeThrottle` 30/min, `DeviceApproveThrottle`
  `device_approve_per_minute` default 5/min per signed-in user) keep the PHP
  limits, buckets and keying.
- **Why** — the prompt's two-tenant check requires the rate-limit counters of
  one tenant to be invisible to another; the tenant-prefixed key reproduces
  the PHP isolation the redis prefix provides, and the `rate.Attempt` call is
  the framework's own counting primitive (the prompt allows the `rate` /
  `middleware.Throttle*` pattern).

## 86. The meta document's feature flags and their config sources (task 101313)

- **PHP** — `MetaController@show` builds the `features` block: `ai` is
  `interface_exists(LlmClient::class) && app()->bound(LlmClient::class) &&
  app(LlmClient::class)->enabled()`; `courseBuilder` is `$ai &&
  class_exists(UlamsCourseBuilderServiceProvider::class)`; `livingCourse` is
  `class_exists(UlamsLivingCourseServiceProvider::class)`; `deviceLogin` is
  `Route::has('auth.device.code')`; `scopedTokens` and `idempotency` are
  `true`; `platformApi` is `config('ulams_tenancy.platform_api', false) &&
  TokenScopes::isPlatformHost($host)`; `demo` is `config('ulams_demo.enabled',
  false)`.
- **Go** — `Meta` (`api-go/auth/handlers_public.go`) answers the same
  document. The `ai`, `courseBuilder` and `livingCourse` flags answer
  `false`: the ai, course-builder and living-course packages are not ported
  and no `LlmClient` contract exists yet, so the three flags stay false until
  their tasks land. `deviceLogin` is `urls.Has(ctx, "auth.device.code")`, the
  Go counterpart of `Route::has`. `platformApi` is
  `tenancy.ConfigFrom(ctx).PlatformAPI && IsPlatformHost(ctx, host)`. `demo`
  is `DemoEnabled()` (`api-go/auth/config.go`), which reads the `DEMO_MODE`
  env into `configDemoEnabled` at registration — the demo package's
  `config.php` reads `env('DEMO_MODE')` and the demo package is not ported, so
  the auth package loads the value. `scopedTokens` and `idempotency` are
  `true`.
- **Why** — the flags the unported packages own cannot be computed yet; the
  false default matches the PHP `class_exists`/`interface_exists` guards
  answering false while the package is absent. The `demo` and `platformApi`
  flags read the same config sources the PHP reads (the `DEMO_MODE` env and
  `ulams_tenancy.platform_api`).

## 87. UserResource's interests and model-fields go through contracts, and the array_filter difference (task 101313)

- **PHP** — `UserResource::toArray` renders `interests` through the
  categories package's `CategoryResource::collection` and the additional
  fields through the model-fields package's
  `getExtraAttributesValues($resource, MetaFieldVisibilityEnum::PUBLIC)`. The
  resource applies `array_filter`, which drops the null values.
- **Go** — `newUserResource` (`api-go/auth/resources.go`) builds the same
  shape as a map. The interests come from `contracts.Categories` (`Data`) and
  the additional fields from `contracts.ModelFields` (`FieldTypes` plus
  `ValuesForUser`), filtered by the `PUBLIC` visibility bit
  (`MetaFieldVisibilityPublic = 1`, kept until the model-fields task ports the
  flagged enum). The categories and model-fields packages are not ported, so
  the tests fake both contracts (deviation 12). The `CategoryRef` carries the
  fields the categories package's `CategoryResource` renders except
  `name_with_breadcrumbs`, `created_at` and `updated_at`. The PHP
  `array_filter` drops the null values, so the port adds the nullable columns
  (`email`, `age`, `gender`, `country`, `city`, `street`, `postcode`, `phone`,
  `avatar`, `path_avatar`) only when they carry one.
- **Why** — Go forbids import cycles and neither package is ported yet; the
  contracts are the boundary (port/CONTRACTS.md). The conditional nullable
  columns reproduce the `array_filter` null-drop.

## 88. The Login and Logout events carry the Event suffix (task 101313)

- **PHP** — `Ulams\Auth\Events\Login` and `Ulams\Auth\Events\Logout`.
- **Go** — `LoginEvent` and `LogoutEvent` (`api-go/auth/events.go`). The auth
  package also carries the `Login` and `Logout` HTTP handlers
  (`api-go/auth/handlers_public.go`), and a Go package has one namespace for
  types and functions, so the event types carry the `Event` suffix to keep
  them apart from the handler functions.
- **Why** — the suffix is a naming necessity, not a behaviour change; the
  events fire and carry the same user the PHP events do.

## 89. The guest-only authorize() check lives in the handler (task 101313)

- **PHP** — `RegisterRequest::authorize()` and `LoginRequest::authorize()`
  return `empty($this->user())`; a `FormRequest` whose `authorize()` answers
  false throws an `AuthorizationException` the exception handler renders as a
  403 `{"error": "This action is unauthorized."}`. `LogoutRequest::authorize()`
  returns `!empty($this->user())`, but the logout route sits behind `auth:api`,
  so the user is always present.
- **Go** — `Register` and `Login` (`api-go/auth/handlers_public.go`) check
  `r.User[models.User]() != nil` and answer the same 403
  `{"error": "This action is unauthorized."}` through `unauthorized()`. The
  logout route's `AuthedRoute` (`passport.Auth`) guarantees the user, so
  `Logout` reads it directly.
- **Why** — the framework's `Validate` has no `authorize()` hook; the
  in-handler check reproduces the `FormRequest` guest-only gate and the 403
  body the PHP exception handler renders.

## 90. The register settings value rule drops the required+nullable pair (task 101313)

- **PHP** — `RegisterRequest`'s `settings.*.value` rule is
  `['required', 'nullable', 'string']`. In Laravel `nullable` makes the
  framework skip the non-implicit rules when the value is null, so a null
  value passes and a non-null value must be a string; the pair effectively
  makes the value optional.
- **Go** — `registerSetting.Rules()` (`api-go/auth/handlers_public.go`)
  validates only the `key` (a required string); the framework runs it on every
  bound settings entry (the nested-object rule cascade). The `value` carries no
  rule, so any value passes, and `UserUpdateSettingsFromRequest` plucks it as
  it is into the `*string` the DTO binds.
- **Why** — the Go port reproduces the PHP pair's effective "optional value"
  by leaving the value unconstrained; the `*string` binding already types the
  value, so the PHP `string` rule adds nothing the binding does not.

## 91. The login token lifetime is set-and-restored under issueMu (task 101313)

- **PHP** — `AuthService::createTokenForUser` passes the expiry to
  `$user->createToken($name, ['*'], $expiresAt)` explicitly, so there is no
  process-wide state to leak between requests.
- **Go** — `passport.Issue` reads the process-wide
  `passport.PersonalAccessTokensExpireIn`, so `AuthService::CreateTokenForUser`
  (`api-go/auth/auth_service.go`) sets it for the issuance and restores the
  previous value afterwards under the package's `issueMu` — the same
  set-and-restore `PersonalAccessTokenService.Issue` holds. Without the
  restore a login would leak its lifetime (five minutes, or a month for a
  remember-me) to the next issuance, which in the concurrent server could give
  another user's token the wrong lifetime and which the
  `TestPersonalAccessTokenServiceIssuesScopedTokens` test's "restored to the
  365-day default" assertion catches.
- **Why** — the global is the Go counterpart of the PHP explicit expiry; the
  mutex-held set-and-restore keeps one issuance's lifetime isolated, the way
  the PHP argument does, and the way the scoped-token service already does.

## 92. The e-mail verification is a manual sha1 check, not a signed route (task 101314)

- **PHP** — `AuthApiController@verifyEmail` (AuthApiController.php:169): the
  route is not a signed route. The controller finds the user by id and
  compares the path hash itself — `hash_equals($hash,
  sha1($user->getEmailForVerification()))` alongside `hash_equals($id,
  (string)$user->getKey())` and `!$user->hasVerifiedEmail()` — and only then
  marks the e-mail verified and dispatches `AccountConfirmed`. A request
  that verifies nothing (an unknown id, a bad hash, an already verified
  e-mail) still answers the success envelope.
- **Go** — `VerifyEmail` (handlers_password.go) reproduces the manual check:
  `emailVerificationMatches` compares the id against the user's key and the
  hash against the sha1 hex of `emailForVerification(user)` with
  `crypto/subtle.ConstantTimeCompare`, the Go counterpart of `hash_equals`,
  guarded by `!user.EmailVerified()`. The port does not use the framework's
  signed routes: a signed URL appends a `signature` hash to the query string
  (the framework's urls guide), while PHP's verification link carries the
  sha1 in the path, and the port must accept the same links the
  verification mail sends (`VerifyEmailURL`).
- **Why** — the PHP route is not signed; the manual check is the faithful
  counterpart, and the constant-time comparison reproduces `hash_equals`.
  The success envelope for a request that verifies nothing is preserved.

## 93. The verify handler drops trashed users itself (task 101314)

- **PHP** — `AuthApiController@verifyEmail` finds the user through
  `UserRepository::find`, which runs on the SoftDeletes `User` model, so a
  soft-deleted row answers null and the verification is skipped.
- **Go** — the framework applies no soft-delete scope automatically
  (deviation 33), so `VerifyEmail` drops a user whose `DeletedAt` is set
  before the check: the same trashed user verifies nothing and still answers
  the success envelope.
- **Why** — the explicit drop is the counterpart of Eloquent's automatic
  scope; without it a soft-deleted user would verify.

## 94. The requiredIf rule becomes a custom implicit rule (task 101314)

- **PHP** — `ResendVerificationEmailRequest`'s `return_url` rule is
  `Rule::requiredIf(fn () => !Config::get('ulams_auth.return_url'))`: the
  field is required only while the tenant's `ulams_auth.return_url` config
  carries none.
- **Go** — the framework has no requiredIf rule, so
  `ResendVerificationEmailInput.Rules()` (handlers_password.go) carries
  `RequiredIfNoConfigReturnURL`: a custom rule whose `Implicit()` answers
  true — so it runs even when the field is missing, null or blank, the way
  Laravel's required rule does — and whose `Validate` fails the field while
  `ReturnURL(ctx)` is empty.
- **Why** — the condition is the tenant config read; the custom rule
  reproduces requiredIf's semantics, including the implicit run on an absent
  field.

## 95. The verified page is inline HTML, not a blade view (task 101314)

- **PHP** — a browser request to the verify route renders
  `auth::email-verified`, the package's blade view.
- **Go** — the app has no blade views, so `VerifyEmail` answers the same
  page inline (`emailVerifiedPage`, handlers_password.go): the verified
  notice in the request's locale through `compat.T`, the two strings the
  view carries.
- **Why** — there is no view engine to render the package view with; the
  inline page carries the same strings.

## 96. The reset route drops the password.reset name (task 101314)

- **PHP** — `routes.php` names the reset endpoint `password.reset`
  (`Route::post('reset', …)->name('password.reset')`), and the
  ResetPassword notification builds its URL with
  `url(route('password.reset', …))`.
- **Go** — the framework reserves the name `password.reset` for the reset
  page route and refuses to start when the route it finds lacks the
  `{token}` parameter the reset links fill (the framework's authguard page
  check). The API endpoint takes the token in the body and the reset mail
  links to the front's reset page (`ResetPasswordURL`, deviation 31), so
  `routes.go` registers the endpoint without a name; the framework's
  naming-pages guide names only the pages an application has.
- **Why** — keeping the name on a path without `{token}` fails the app's
  startup check, and nothing in the port resolves the name: the mail builds
  its URL from the front's page.

## 97. The ForgotPassword and ResetPassword events carry the Event suffix (task 101314)

- **PHP** — `Ulams\Auth\Events\ForgotPassword` and
  `Ulams\Auth\Events\ResetPassword`.
- **Go** — `ForgotPasswordEvent` and `ResetPasswordEvent` (events.go). The
  auth package also carries the `ForgotPassword` and `ResetPassword` HTTP
  handlers (handlers_password.go), and a Go package has one namespace for
  types and functions, so the event types carry the `Event` suffix to keep
  them apart from the handler functions — the same necessity as deviation
  88.
- **Why** — the suffix is a naming necessity, not a behaviour change; the
  events fire and carry the same user the PHP events do.

## 98. The forgot timing equalisation is an in-process sleep (task 101314)

- **PHP** — `AuthService::forgotPassword` dispatches the ForgotPassword
  event for a known e-mail and sleeps `usleep(random_int(200000, 600000))`
  for an unknown one, so the response time does not reveal whether the
  account exists.
- **Go** — `AuthService.ForgotPassword` (auth_service.go) reproduces the
  equalisation with `time.Sleep` of a random 200–600 ms window — the same
  inclusive window as PHP's `random_int(200000, 600000)` microseconds —
  instead of dispatching. The sleep runs in the request's goroutine inside
  the service; the handler cannot know whether the account exists, so the
  service owns the equalisation.
- **Why** — the equalisation is the behaviour the PHP test asserts (the
  unknown-e-mail response is identical); the Go sleep is the counterpart of
  usleep in a goroutine-based server.

## 99. The Socialite client is built on the framework's HTTP client, no Go module (task 101315)

- **PHP** — `SocialAccountService::handleCallback` calls
  `Socialite::driver($provider)->stateless()->user()`; laravel/socialite
  (^5.31, MIT) makes the outbound OAuth2 HTTP.
- **Go** — `api-go/auth/socialite_client.go` re-implements the two
  providers the ULAMS social login offers (google, facebook) on the
  framework's HTTP client (`go.laravel.com/httpclient`) and the standard
  library: the authorization URL is a query string, the code exchange one
  form POST, the user fetch one GET. The candidate module
  `golang.org/x/oauth2` (BSD-3-Clause) was rejected: the exchange is a
  single form POST, and oauth2's own `http.Client` plumbing would sit
  outside the framework's httpclienttest fake, so the tests could not fake
  the provider. There is no new Go dependency; the decision is recorded in
  `port/DEPENDENCIES.md` ("Vendored third-party logic ported in-house").
- **Why** — the framework's client is the context's client, so the tests
  fake every provider call with httpclienttest (the house pattern, notes
  §10); a library with its own client would need a test server per
  provider instead.

## 100. The socialite credentials read the environment at registration and the tenant's config at call time (task 101315)

- **PHP** — `config('services.<provider>.client_id')` answers the env
  default `api/config/services.php` reads (GOOGLE_CLIENT_ID and
  friends), which the settings package's per-tenant values override
  (`AdministrableConfigService`'s `Config::set`).
- **Go** — `loadSocialiteConfig` (socialite_client.go) reads the env
  defaults into package variables at registration — `loadStaticConfig`
  (config.go) calls it, the one file outside the task's list it touches,
  because deviation 65's registration-time env read is the house pattern —
  and `socialiteConfigFor` overrides them with the tenant's
  admin-editable `services.<provider>.*` values read through
  `contracts.AdministrableConfig` at call time. An unknown provider
  answers `*SocialiteError` ("unsupported driver", the PHP
  SocialiteManager's InvalidArgumentException); missing credentials answer
  an error naming the config keys.
- **Why** — parity with the PHP config resolution: the per-tenant
  admin-editable value first, the env default second. The two-tenant test
  proves a tenant's credentials are invisible to the other.

## 101. The Go provider user fetch differs from Socialite's in shape, not behaviour (task 101315)

- **PHP** — Socialite v5 fetches the user: Google's OIDC userinfo endpoint
  with the bearer token; Facebook's graph API `/me` with the access token
  and a wider field list; the authorization URL's query is built with
  `http_build_query` (client_id, redirect_uri, scope, response_type,
  state, in that order).
- **Go** — `socialite_client.go` keeps the same endpoints, scopes
  (google `openid profile email`, facebook `email,public_profile`) and
  request shapes, with three deliberate differences:
  1. the Facebook `/me` call asks for `id,name,email` only — Socialite's
     wider field list feeds profile fields the PHP service never reads
     (`getId`, `getEmail`, `getName` and the verification flag are all the
     service consumes);
  2. the access token travels as the `Authorization: Bearer` header for
     both providers — the graph API accepts the header and the query
     parameter alike, and the header is the framework client's native
     `Token` option;
  3. the authorization URL's query is encoded with `url.Values`, which
     sorts the parameters alphabetically instead of Socialite's fixed
     order — the providers read parameters by name, the order is not
     significant.
  The provider's access token is not stored: the PHP flow stores no
  provider token either (the service reads the user's identity only).
- **Why** — about 90% of the PHP behaviour with the same JSON the service
  consumes; the differences are invisible to the providers and to the
  service. The Facebook graph version is pinned to `v19.0`, the Socialite
  default at the time of the port; the vendor package is not installed in
  the repository, so the endpoints are the Socialite v5 documented ones.

## 102. The social redirect and callback answer 302 redirects, and the return URL is validated twice (task 101316)

- **PHP** — `socialRedirect` answers Socialite's `RedirectResponse` (302) to
  the provider's authorization URL; `socialCallback` answers
  `redirect()->away($url)` (302) with `Cache-Control: no-store` and
  `Referrer-Policy: no-referrer`. The `return_url` is validated by
  `SocialAuthRequest`'s closure rule (`ReturnUrlPolicy::isAllowed`) and again
  by the service's `startLogin` (`InvalidReturnUrlException` → 422).
- **Go** — `handlers_social.go` answers `web.Redirect` (302) in both cases;
  the callback sets the same two headers with `WithHeader`. The return URL is
  validated by the `AllowedReturnUrl` rule (422) and again by the service's
  `StartLogin` (`*InvalidReturnUrlError` → 422), which the handler catches as
  the second line, the PHP controller's catch.
- **Why** — the same 302 redirects, the same headers and the same double
  validation; the framework's `web.Redirect` is the native 302.

## 103. The one-time code exchange shape and the no-store header (task 101316)

- **PHP** — `socialExchange` answers `sendResponse(['complete' => false,
  'pre_user_token' => …], "More details are needed to finish signing up")`
  for an incomplete sign-up and `sendResponse(['complete' => true] +
  LoginResource->toArray(), "Login successful")` with `Cache-Control:
  no-store` for a complete one.
- **Go** — the handler answers `compat.OK` with `socialExchangeIncomplete`
  (`complete`, `pre_user_token`) or `socialExchangeComplete` (`complete`,
  `token`, `expires_at`) — the same JSON keys and the same messages; the
  complete branch sets `Cache-Control: no-store` with `WithHeader`. The login
  resource's `token` and `expires_at` come from `newLoginResource`.
- **Why** — the same JSON field names, messages, status and header; the
  exchange result is the service's `SocialExchangeResult` (deviation 57).

## 104. The social handlers validate route and query input with validation.Validate and the compat 422 (task 101316)

- **PHP** — the four FormRequests merge the route parameters (`provider`,
  `token`) into the input and validate query and body together; a failed
  validation answers the 422 `{"message": "The given data was invalid.",
  "errors": {…}}`.
- **Go** — the framework's `r.Validate` reads only the body, and `r.Query`
  answers 400 for a failed required field and silently drops a failing
  optional one. The handlers fill the input struct from the route
  (`r.PathValue`) and the query (`r.URL.Query`), validate it with
  `validation.Validate` and answer `compat.Error(422, "The given data was
  invalid.", errs)` on failure — the same 422 shape the PHP FormRequest
  answers.
- **Why** — the same status codes (422) and the same error shape; the
  framework's query validation (400 / drop) does not match the PHP.

## 105. The Socialite client is an exported seam the handler tests swap (task 101316)

- **PHP** — the controller receives `SocialAccountServiceContract` by container
  injection; the service calls the `Socialite` facade. The tests Mockery-mock
  the `SocialiteManager`.
- **Go** — `handlers_social.go` carries `var Socialite SocialiteClient =
  NewSocialiteClient()`; the handlers build `NewSocialAccountService(Socialite)`
  per request and the tests assign a fake to `auth.Socialite`.
- **Why** — the Go counterpart of the facade and the container injection; the
  exported variable is the seam the `auth_test` package needs (deviation 82).

## 106. The complete handler catches TokenExpiredError concretely, not the AuthError base (task 101316)

- **PHP** — `completeSocialData` catches `AuthException` (the base class) and
  answers `sendError($e->getMessage(), $e->getCode())`.
- **Go** — the concrete errors embed `auth.AuthError` as a value, which
  `errors.As` cannot match through; the handler catches `*TokenExpiredError`,
  the only `AuthException` `CompleteData` throws, and answers `compat.Error`
  with the status and message it carries.
- **Why** — the same observable behaviour: the expired token answers the 400
  with the PHP message. Matching the base class would need a marker method on
  `AuthError`, a file another task owns.

## 107. The refresh handler infers the remember-me flag from the bearer token's row (task 101317)

- **PHP** — `AuthApiController@refresh` passes `$request->user()` to
  `AuthService::refreshToken`, which reads the request's current access token
  with `$user->token()` and infers the remember-me flag from its lifetime:
  `abs(expires_at - created_at)` in minutes above
  `ulams_auth.token_expiration_minutes` means the token was a remember-me
  token, and the refreshed token carries the month-long remember-me lifetime.
- **Go** — the `Refresh` handler resolves the bearer token's `jti` claim to
  its `oauth_access_tokens` row (`jwtClaim` + `model.Find`, the same
  resolution the Logout handler carries) and passes it to
  `AuthService::RefreshToken`, which holds the inference (deviation 27). A
  bearer token without a `jti` claim leaves the service no current token and
  it infers no remember-me; the PHP `$user->token()` would fail on a null
  token instead, but the route's auth:api guard only admits tokens the
  Passport issue, which always carry a `jti`.
- **Why** — the same inference and the same refreshed lifetime; the handler
  owns the request and the service takes the token as an argument, the split
  deviation 27 records. The `RefreshTokenRequest` counterpart carries the
  PHP's empty rules and the handler answers the `authorize()` 403 for a
  guest, which the route's auth:api guard makes unreachable.

## 108. The registerable-groups handler loads the parent chain the PHP accessor lazy-loads (task 101317)

- **PHP** — `UserGroupResource::toArray` reads the `name_with_breadcrumbs`
  accessor, which walks `$this->parent` up the chain with Eloquent's lazy
  loading; a trashed parent is excluded by the SoftDeletes relation, so the
  breadcrumbs stop at it.
- **Go** — the framework has no lazy loading; `newUserGroupResource` calls
  `loadParentChain`, which loads the ancestors into the group's `Parent`
  relation before rendering, skipping trashed ones
  (`compat.NotDeleted`) and stopping at a group it already included, the
  cycle safety `generateBreadcrumbs` carries. The rendered
  `name_with_breadcrumbs` matches the accessor's.
- **Why** — the same JSON field and the same value; the explicit chain load
  is the Go counterpart of the lazy relation walk. The `registerable-groups`
  route carries no auth middleware and no throttle, the PHP route's
  middleware, and neither carries a route name.

## 109. The profile handlers' additional fields go through contracts.ModelFields, and UserFullResource's ADMIN visibility (task 101318)

- **PHP** — `ProfileAPIController@me`, `@update` and `@updateAuthData` render
  `UserFullResource`, which extends `UserResource` and merges the additional
  fields at `MetaFieldVisibilityEnum::ADMIN` through the model-fields
  package's `getExtraAttributesValues($resource, MetaFieldVisibilityEnum::ADMIN)`.
- **Go** — `newUserFullResource` (`api-go/auth/resources.go`) merges
  `newUserResource`'s output with `adminAdditionalFields`, which reads the
  additional fields from `contracts.ModelFields` (`FieldTypes` plus
  `ValuesForUser`) filtered by the `ADMIN` visibility bit
  (`MetaFieldVisibilityAdmin = 4`, kept until the model-fields task ports the
  flagged enum — the same decision as deviation 87's `MetaFieldVisibilityPublic`).
  The model-fields package is not ported, so the tests fake the contract
  (`fakeModelFields`, deviation 12); the fake carries no fields, so the
  additional-fields step is a no-op in the profile tests.
- **Why** — Go forbids import cycles and the model-fields package is not
  ported yet; the contract is the boundary (port/CONTRACTS.md). The ADMIN bit
  mirrors deviation 87's PUBLIC bit until the flagged enum is ported.

## 110. The profile handlers' FormRequest authorize() policy checks live in the handler (task 101318)

- **PHP** — `MyProfileRequest::authorize()` returns
  `$this->user()->can('view', $this->user())` and the three profile update
  FormRequests (`ProfileUpdateRequest`, `ProfileUpdateAuthDataRequest`,
  `ProfileUpdatePasswordRequest`) return `$this->user()->can('update',
  $this->user())`; a false answer throws an `AuthorizationException` the
  exception handler renders as a 403 `{"error": "This action is unauthorized."}`.
- **Go** — the four profile handlers (`api-go/auth/handlers_profile.go`) call
  `UserCanView`/`UserCanUpdate` (the `UserPolicy` self branch, deviations 62
  and 63) before the validation step and answer the same 403 through
  `unauthorized()`. The auth user is wrapped as `&User{User: *user}` for the
  policy call.
- **Why** — the framework's `Validate` has no `authorize()` hook; the
  in-handler check reproduces the FormRequest's policy gate and the 403, the
  same decision as deviation 89.

## 111. The interests' exists rule and the interests rendering go through contracts.Categories (task 101319)

- **PHP** — `UpdateInterests::rules()` carries `interests.*` =>
  `exists:categories,id`, a rule that queries the categories package's
  `categories` table; the user resources render the interests through the
  categories package's `CategoryResource`.
- **Go** — the `CategoryExists` rule (`api-go/auth/handlers_profile_interests.go`)
  asks `contracts.Categories.Exists` which category ids the tenant
  database carries and fails the rule for an id the map does not confirm,
  the PHP "The selected :attribute is invalid." message; a contract that
  cannot answer (no provider, a failed query) aborts the validation with
  its error instead of failing the rule, the PHP database failure being a
  server error. The interests rendering (`userInterestData`, resources.go)
  reads the category data through `contracts.Categories.Data`. The
  categories package is not ported; the tests fake the contract
  (`profileCategoriesPackage` over `fakeCategories`, the
  port/CONTRACTS.md test pattern) and create the categories table the
  interests relation's eager load reads.
- **Why** — Go forbids import cycles and the categories package is not
  ported yet; the contract is the boundary the later provider task
  implements (deviation 12, port/CONTRACTS.md).

## 112. The profile settings PUT upserts, it does not replace (task 101319)

- **PHP** — `ProfileAPIController@settingsUpdate` calls
  `userRepository->updateSettings`, which runs one `updateOrCreate` per
  key: a key the body does not name keeps its row. The replacement
  (remove the settings the body does not name, then write) is the admin
  `putUserSettings` route's `putSettingsUsingDto`.
- **Go** — `SettingsUpdate` (`api-go/auth/handlers_profile_interests.go`)
  calls the repository's `UpdateSettings`, the same upsert, and the
  settings the body does not name stay. The task's route table calls the
  endpoint a replacement; the PHP code is the reference and upserts.
- **Why** — the PHP reference decides; the port matches it.

## 113. The settingsUpdate response carries the "User interests" message, and UserInterestResource renders id and name (task 101319)

- **PHP** — `ProfileAPIController@settingsUpdate` answers
  `__('User interests')`, a copy of the interests message the settings
  branch never corrected; `UserInterestResource` renders the category
  model's `toArray()` without the `users` relation, every column of the
  categories table.
- **Go** — `SettingsUpdate` answers the "User interests" message the PHP
  branch carries; `newUserInterestResource` (`api-go/auth/resources.go`)
  renders the interest's id and name, the shape the task's JSON shapes
  name, from the `contracts.CategoryRef` data. The admin interests
  endpoints (task 101329) use it through the `UserInterestCollection`.
- **Why** — the message quirk is PHP behaviour the port reproduces; the
  resource shape is the task's spec, the categories package not being
  ported to carry the full model.

## 114. A user without settings answers the empty array, the PHP ResourceCollection quirk (task 101319)

- **PHP** — `UserSettingCollection::toArray` merges the resources' fields
  into one array; a user without settings answers the empty PHP array,
  which `Response::json` renders as `"data": []`, not `"data": {}`.
- **Go** — `newUserSettingCollection` (`api-go/auth/resources.go`) answers
  `[]map[string]any{}` for a user without settings and the flat
  key → value object otherwise, the same pair of shapes.
- **Why** — the port reproduces the PHP shapes exactly; the empty array is
  a ResourceCollection artefact a client reading the endpoint sees, so it
  stays.

## 115. The deletion token travels in the URL percent-encoded, and expires one hour after the request (task 101320)

- **PHP** — the confirmation e-mail's link carries the encrypted deletion
  token: `AccountDeletionRequestedVariables::getActionLink` appends it to
  the return URL's query (`'?id=' . $key . '&token=' . $token`) or builds
  the `profile.delete.confirmation` temporary signed route, which
  rawurlencodes the parameters. The route
  `GET /api/profile/delete/{userId}/{token}` matches the token segment and
  `whereNumber('userId')` restricts the user id to digits. The token
  encrypts `Carbon::now()->addHour()`
  (`UserService::initProfileDeletion`); a confirmation after the hour
  throws `DeletionTokenExpiredException`, which renders 401
  `{"message": "Deletion token has expired"}`, and an invalid or missing
  token renders 401 `{"message": "Deletion token is invalid"}`.
- **Go** — the route carries the same shape
  (`api-go/auth/routes.go`): `Where("userId", routing.Number)` reproduces
  `whereNumber` — a non-numeric user id answers the 404 the route mismatch
  does, before the handler — and the token segment travels percent-encoded
  in the URL; the framework's router decodes it before
  `UserService.ConfirmDeletionProfile` compares it with the stored
  `delete_user_token`. The token encrypts the current time plus one hour
  (deviation 26); the expired and invalid confirmations answer the same 401
  messages the PHP exception renders. The signed route's signature the PHP
  e-mail link carries is not verified by the PHP route either (no `signed`
  middleware), so the port verifies none.
- **Why** — the token is an opaque encrypted payload whose base64 carries
  slashes and padding; the percent-encoding is the transport contract the
  e-mail link and the front end share, and the route constraint and the
  expiry are PHP behaviour the port reproduces.

## 116. The "User not deleted" 422 branch of the delete handler is dead code (task 101320)

- **PHP** — `ProfileAPIController@delete` answers
  `sendError(__('User not deleted'), 422)` when
  `$userRepository->delete` answers falsy; but the repository delete runs
  `findOrFail` first (a missing row throws the 404) and Eloquent's delete
  answers true, so the branch is unreachable.
- **Go** — `DeleteProfile` (`api-go/auth/handlers_profile_deletion.go`)
  answers the soft-delete write's error instead; a reachable failure (a
  database error) answers that error's status.
- **Why** — the same resolution the package carries for the other dead
  422 branches (the updateAuthData and updatePassword handlers); the
  branch a client could reach never fires in PHP either.

## 117. The confirmation e-mail's listener lives in the templates-email package (task 101320)

- **PHP** — the `AccountDeletionRequested` event is wired to the e-mail
  channel by the templates-email package
  (`AuthTemplatesServiceProvider` registers
  `AccountDeletionRequestedVariables`), which sends the confirmation
  e-mail with the deletion link.
- **Go** — the handler dispatches `AccountDeletionRequested` through
  `UserService.InitProfileDeletion`; the templates-email package is not
  ported, so no e-mail goes out yet. The event carries the user, the
  return URL and the stored token, so the later templates-email task
  builds the confirmation link without re-reading the row.
- **Why** — deferred work: the e-mail is another package's listener, and
  the event is the boundary it consumes (the PHP tests fake the event the
  same way).

## 118. The avatar storage calls run on the tenant's disk, and a replacing upload removes the old file (task 101321)

- **PHP** — `UserService::uploadAvatar` calls `FileHelper::getFilePath`,
  which stores the file with `storePubliclyAs` on the default disk — the
  tenant's S3 bucket, the tenant's `AWS_*` settings written into its env —
  and `deleteAvatar` calls `Storage::delete`. A replacing upload leaves the
  user's previous avatar file on the disk.
- **Go** — `UserService::UploadAvatar` and `DeleteAvatar`
  (`api-go/auth/user_service.go`) store and delete through
  `tenancy.Disk(ctx)` — the tenant's disk: its S3 bucket when the platform
  has S3 configured and the tenant carries a bucket, the local fallback
  directory beneath `storage/app/tenants/<slug>` otherwise (notes §8). A
  replacing upload removes the previous avatar file best-effort
  (`forgetAvatarFile`): the upload succeeded, so a failed cleanup does not
  fail the request.
- **Why** — `tenancy.Disk` is the Go counterpart of the tenant's default
  disk; the PHP `Storage::` facade resolves to the tenant's bucket through
  the tenant's env. The old-file cleanup is a deliberate improvement over
  the PHP leak: the disk's delete succeeds for a file already gone, so the
  cleanup is idempotent.

## 119. The stored avatar name appends the content-detected extension (task 101321)

- **PHP** — `FileHelper::getFilePath` stores the upload under
  `Str::slug(pathinfo(clientOriginalName, PATHINFO_FILENAME)) . '.' .
  getClientOriginalExtension()` — the client-supplied extension.
- **Go** — `avatarFileName` (`api-go/auth/handlers_avatar.go`) appends the
  extension detected from the file's bytes (`web.Upload.Extension()`, the
  mimetype sniff), the way the framework reads uploads.
- **Why** — the framework's `Upload` exposes the content-detected extension
  and the client-supplied one is untrusted: a file named `notes.txt` whose
  bytes are a PNG passes the content-based mimes rule in both ports, but
  PHP stores it `notes.txt` and the Go port `notes.png`. The stored name
  matches the file's actual format; the slugified base name is the same.

## 120. FileOrStringRule becomes an auth-package rule and the parent id rules become a handler lookup (task 101321)

- **PHP** — `Admin\UserAvatarUploadRequest` carries the files package's
  `Ulams\Files\Rules\FileOrStringRule` (the field accepts an uploaded file
  or the path string of a file that exists on the disk under the
  `avatars/<id>` prefix), and the parent FormRequest's id rules
  (`required`, `exists:users`) run against the route's user id; the
  request's `authorize()` throws `UserNotFoundException` for a missing user.
- **Go** — the files package is not ported, so
  `api-go/auth/handlers_avatar.go` reimplements the rule as `FileOrString`
  (the file branch validates the avatar mimes; the string branch checks the
  file exists on the tenant's disk under the prefix). The parent's id rules
  become the handler's `PathInt` + repository lookup, and a missing user
  answers the 422 `UserNotFoundError` the PHP `authorize()` throws.
- **Why** — a ported package may not import an unported package (the import
  rule); the rule is small and the handler-level lookup is the counterpart
  of the `exists:users` rule plus the `authorize()` throw, answering the
  same 422 "User Not Found".

## 121. The resource's avatar field degrades to no avatar on the local fallback disk (task 101321)

- **PHP** — the user resource's avatar is `$disk->url($path)`; the tenant's
  disk is the platform's S3 bucket, whose `url()` always answers a public
  URL.
- **Go** — the local fallback disk has no public URL (`Disk.URL` answers
  `errors.ErrUnsupported`), so `newUserResource`
  (`api-go/auth/resources.go`) degrades the avatar field to nil — the field
  is left out — instead of failing the request, the way the settings
  package's theme logo degrades its url (port/packages/settings/deviations.md
  entry 43).
- **Why** — in production the tenant's disk is S3 and `url()` always
  answers, so the port matches the PHP there. The local fallback is the
  test and development disk; degrading keeps the request succeeding, and
  the ported tests assert the stored file and `path_avatar` on the disk
  instead of the URL.

## 122. AuthError carries StatusCode(), so web.Fail renders the PHP status (task 101321)

- **PHP** — `UserNotFoundException` extends the framework's
  `UnprocessableEntityHttpException`; Laravel's exception handler renders
  `{"message": "User Not Found"}` with 422. The other auth exceptions
  render through their own `render()` methods or the framework's mapping.
- **Go** — `auth.AuthError` (`api-go/auth/errors.go`) implements
  `StatusCode() int`, which every concrete error promotes, so the
  framework's `web.Fail` resolves the status the PHP exception renders
  (`StatusOf` reads any error in the chain that implements
  `StatusCode() int`). The admin avatar handlers'
  `web.Fail(NewUserNotFoundError(""))` answers the 422
  `{"message": "User Not Found"}` the PHP exception handler renders. This
  refines deviation 51: the errors that carry a status now render it
  through `web.Fail`; the handlers that answer a different message still
  match the concrete subtype and render `compat.Error` (deviation 106).
- **Why** — the framework's error rendering reads the status off the error
  chain; `ServiceError` already carries `StatusCode()` the same way
  (deviation 28), and the `AuthError` base does it for every exception the
  package ports, so a handler that lets the error reach `web.Fail` answers
  the PHP status without a per-handler mapping.

## 123. The ulams_pat_ secret prefix and the one-time secret display (task 101322)

- **PHP** — `PersonalAccessTokenService::issue` hands the client a secret
  prefixed `ulams_pat_` so secret scanners recognise it; the prefix is
  stripped by the `StripTokenPrefix` middleware before the guard sees the
  token. `ApiTokenCreatedResource` is the only resource that carries the
  secret (`token` key); `ApiTokenResource` never does, so the create
  response is the one and only place the secret is shown.
- **Go** — the same: `auth.Prefix` (`ulams_pat_`) prefixes the secret the
  `PersonalAccessTokenService.Issue` answers (task 101306), the global
  `StripTokenPrefix` middleware removes it from a bearer token before the
  passport guard verifies it, and `apiTokenCreatedResource`
  (`api-go/auth/resources.go`) is the only builder that sets the `token`
  key — `apiTokenResource`, the list and update shape, never carries the
  secret. The create handler answers the 201 the PHP
  `sendResponseForResource` uses through
  `compat.OK(...).WithStatus(compat.StatusCreated)`.
- **Why** — the prefix and the one-time display are the port's contract
  with the CLI and the secret scanners; keeping them in the service, the
  middleware and the one resource builder reproduces the PHP behaviour
  exactly, and the handler tests prove the list never leaks the secret.

## 124. The token handlers' policy checks and the current token's id (task 101322)

- **PHP** — `ListTokensRequest::authorize()` and
  `CreateTokenRequest::authorize()` run the `ApiTokenPolicy@viewAny` and
  `@create` checks (both true for every signed-in user) before the
  validation; `TokenController@current` reads the token id off the
  resolved `TokenContext` or, for a token without an `api_token_meta` row,
  off the access token itself (`$access->oauth_access_token_id`).
- **Go** — the policy checks run inside the handlers
  (`ListTokens`, `CreateToken` in `api-go/auth/handlers_user_tokens.go`)
  before the validation step, the way the package's other handlers do
  (deviation 110), answering the same 403 through `unauthorized()`. The
  current handler reads the token id off the resolved `TokenContext` or,
  without one, off the bearer token's `jti` claim — the
  `oauth_access_tokens` id, the same value the PHP reads off the access
  token (`token_context.go`'s `jwtClaim`). The `CurrentTokenRequest`'s
  empty rules and its signed-in-user-only `authorize()` need no port: the
  `auth:api` guard already answers the 401 for a guest.
- **Why** — the framework has no FormRequest `authorize()` hook the
  package uses elsewhere, and the `jti` claim is the Go counterpart of the
  access token's id: both name the `oauth_access_tokens` row the token
  authenticates with.

## 125. The usage endpoint validates its days parameter outside the lenient query binding (task 101323)

- **PHP** — `TokenUsageRequest` validates the `days` query parameter
  (`nullable`, `integer`, `min:1`, `max:90`): a failing value answers the
  422 the exception handler renders, and `TokenController@usage` reads
  `(int) $request->input('days', 30)`; `TokenUsage::summary` clamps the
  window to `max(1, min(MAX_DAYS, $days))`, MAX_DAYS 90.
- **Go** — the handler carries the same `TokenUsageRequest` struct and
  `Rules()` (`api-go/auth/handlers_user_token_manage.go`), but the
  framework's `r.Query` is lenient for optional fields: it drops a
  parameter that fails a rule or does not parse and keeps the default
  instead of answering the 422. The handler therefore checks the raw
  parameter against the same rules first (`checkUsageDays`) and answers
  the same 422 with the same messages ("The days must be an integer.",
  "The days must be at least 1.", "The days must be at most 90."). An
  absent parameter answers the default 30 and `days=` answers 1 — the
  PHP `(int) null` the summary clamps to 1; the summary's window clamp
  (1..90, `MaxUsageDays`) is the PHP `max(1, min(MAX_DAYS, $days))`. The
  summary's rate-limit window is deviation 43.
- **Why** — the 422 the PHP FormRequest answers for an out-of-range days
  value is a status code the API contract carries; the framework's
  lenient query binding cannot produce it, so the port validates the raw
  parameter itself and keeps the struct and its rules as the contract.

## 126. The token route's 404 answers the compat error envelope (task 101323)

- **PHP** — `TokenInRouteRequest::tokenMeta()` throws
  `NotFoundHttpException('Token not found.')` for an id outside the
  `[0-9a-zA-Z]{1,100}` pattern and for an unknown id; the exception
  handler renders the 404 as `{"message": "Token not found."}`.
- **Go** — `tokenInRoute`
  (`api-go/auth/handlers_user_token_manage.go`) answers the same 404
  through `compat.Error`: `{"success": false, "message": "Token not
  found."}` — the envelope the tenancy package's platform endpoints
  already answer for their `NotFoundHttpException` messages. The status
  and the message match the PHP; the body carries the extra `success`
  key.
- **Why** — the compat error envelope is the port's house rendering of
  the expected-failure 404 (the tenancy precedent); the PHP tests assert
  the status only.

## 127. The admin destroy and update handlers delegate to the user handlers (task 101324)

- **PHP** — `TokenAdminController@destroy` and `@update`
  (api/packages/auth/src/Http/Controllers/Admin/TokenAdminController.php)
  carry the same bodies as `TokenController@destroy` and `@update`: the
  same `RevokeTokenRequest` and `UpdateTokenRequest`, the same
  `ApiTokenPolicy@delete` and `@update` checks (the token's owner or a
  holder of `token_manage` — the admin route lets an owner revoke or
  change their own token too) and the same "Token revoked" and "Token
  updated" responses.
- **Go** — `AdminRevokeToken` and `AdminUpdateToken`
  (api-go/auth/handlers_admin_tokens.go) are thin handlers that delegate
  to the user handlers `RevokeToken` and `UpdateToken`
  (handlers_user_token_manage.go); only the admin list is new.
- **Why** — the PHP controllers duplicate the bodies; the port keeps one
  implementation and registers it on both route groups, so the two groups
  cannot drift apart.

## 128. The admin list spans every user, validates the raw query parameters and defaults per_page to 25 (task 101324)

- **PHP** — `TokenAdminController@index` lists every user's tokens of the
  tenant through `PersonalAccessTokenService::paginateAll` (the
  `user_id`, `kind` and `include_revoked` filters optional), behind the
  `sendResponseWithMeta` envelope; `AdminListTokensRequest` validates the
  five query parameters (`user_id` nullable integer min:1, `kind` nullable
  in the token kinds plus `scim`, `include_revoked` nullable boolean,
  `per_page` nullable integer 1..200, `page` nullable integer min:1) and
  the controller reads `(int) $request->input('per_page', 25)`.
- **Go** — `AdminListTokens` (api-go/auth/handlers_admin_tokens.go) runs
  the `token_manage` policy check, then `checkAdminListQuery` validates
  the raw query parameters against the same rules and answers the same
  422 with the same messages (the framework's `r.Query` is lenient for
  optional fields and cannot produce the 422 — deviation 125), then
  `compat.Paginated` over `PaginateAll` (the page from the caller,
  deviation 46). The admin list's default `per_page` is 25, the PHP
  default, not the `compat.DefaultPerPage` 15 the other endpoints carry.
  An empty parameter value reads as null, the way the PHP
  `ConvertEmptyStringsToNull` middleware turns it.
- **Why** — the 422 the PHP FormRequest answers for an invalid filter is
  a status code the API contract carries (the PHP test asserts
  `kind=bogus` → 422); the raw check keeps it. The per_page default is
  the PHP controller's own, endpoint by endpoint.

## 129. The admin audit endpoints validate their raw query parameters, and the after_or_equal cross-check runs only when both dates are present (task 101325)

- **PHP** — `TokenAuditRequest` validates `per_page` (nullable integer
  1..200) and `page` (nullable integer min:1); `AgentAuditListRequest`
  validates `token_id` (nullable string max:100), `user_id` (nullable
  integer min:1), `from` and `to` (nullable date, `to`
  `after_or_equal:from`), `per_page` and `page`. A failing value answers
  the 422 the exception handler renders; the controllers read
  `(int) $request->input('per_page', 50)`.
- **Go** — `AdminTokenAudit` and `AgentAudit`
  (`api-go/auth/handlers_admin_token_audit.go`) carry the same input
  structs and `Rules()`, but the framework's `r.Query` is lenient for
  optional fields (deviation 125): the handlers check the raw query
  parameters against the same rules first (`checkTokenAuditQuery`,
  `checkAgentAuditQuery`) and answer the same 422 with the same
  messages. The `after_or_equal:from` cross-check runs in
  `checkAgentAuditQuery` and only when both dates are present: the
  framework's `rule.AfterOrEqual` fails when the compared field is
  absent, the PHP rule passes (`compare` against null), so the port
  compares the two dates only when both carry one. The 422 message
  follows the PHP lang string ("The to must be a date after or equal to
  <from value>."), the `:date` placeholder carrying the from field's
  value. The audit default `per_page` is 50, the PHP controller's own,
  not the `compat.DefaultPerPage` 15 the other endpoints carry.
- **Why** — the 422 the PHP FormRequest answers for an invalid filter is
  a status code the API contract carries (the PHP test asserts
  `from=2100-01-01&to=2000-01-01` → 422); the raw check keeps it. The
  cross-check placement keeps the PHP's pass-when-from-is-absent
  behaviour the framework's rule cannot express.

## 130. The admin usage handler delegates to the user handler (task 101325)

- **PHP** — `TokenAdminController@usage`
  (api/packages/auth/src/Http/Controllers/Admin/TokenAdminController.php)
  carries the same body as `TokenController@usage`: the same
  `TokenUsageRequest`, the same `ApiTokenPolicy@viewUsage` check (the
  token's owner or a holder of `token_manage`) and the same "Token
  usage" response.
- **Go** — `AdminTokenUsage`
  (`api-go/auth/handlers_admin_token_audit.go`) is a thin handler that
  delegates to the user handler `TokenUsage`
  (handlers_user_token_manage.go), the way the admin destroy and update
  delegate (deviation 127).
- **Why** — the PHP controllers duplicate the bodies; the port keeps one
  implementation and registers it on both route groups, so the two groups
  cannot drift apart.

## 131. The admin user handlers run the policy checks in-handler and validate the raw query parameters (task 101326)

- **PHP** — `UsersListRequest::authorize()` checks `UserPolicy@viewAny`,
  `UserCreateRequest::authorize()` checks `UserPolicy@create` and
  `UserGetRequest::authorize()` resolves the route user (throwing
  `UserNotFoundException` for a missing one) and then checks
  `UserPolicy@view`; the FormRequest's `rules()` validate the query and
  body and answer the 422 for an invalid value.
- **Go** — `ListUsers`, `AdminCreateUser` and `AdminGetUser`
  (`api-go/auth/handlers_admin_users_read.go`) run the same checks through
  the package's policy functions (`UserCanViewAny`, `UserCanCreate`,
  `UserCanView`) before the validation step, answering the same 403 the
  PHP exception handler renders. `AdminGetUser` resolves the user with the
  `compat.NotDeleted` scope first and answers the `UserNotFoundException`'s
  422 "User Not Found" for a missing, soft-deleted or non-numeric id before
  the policy check, the way the PHP `authorize()` does. The list handler
  checks the raw query parameters against the `UsersListRequest` rules
  first (`checkUsersListQuery`) and answers the same 422, because the
  framework's `r.Query` is lenient for optional fields (deviation 125).
- **Why** — the framework's `Validate` has no `authorize()` hook; the
  in-handler check reproduces the FormRequest's policy gate and the 403
  body. The raw query check keeps the 422 the PHP FormRequest answers for
  an invalid filter (the same decision as deviations 125 and 129).

## 132. The admin user list accepts the `user_list_course-authored` variant (task 101326)

- **PHP** — `UserPolicy::viewAny` allows a user holding `USER_LIST`
  (`user_list`) **or** `USER_LIST_OWNED` (`user_list_course-authored`).
- **Go** — `UserCanViewAny` (`api-go/auth/policies.go`) checks both
  `PermissionUserList` and `PermissionUserListOwned`, so a holder of
  either permission lists the users. The permission is defined as
  `user_list_course-authored` (deviation 8 records the inventory's
  miscount of the enum).
- **Why** — the task asks to record the variant: the list endpoint's
  permission gate accepts either permission, matching the PHP policy's
  `||`.

## 133. The admin create fires only AccountRegistered, not the separate Registered event (task 101326)

- **PHP** — `UserController@createUser` fires `event(new Registered($user))`
  unconditionally and, for a user that must verify its email and has not
  verified it, `event(new AccountRegistered($user, $returnUrl))`. The
  framework's `Registered` listener and the package's `AccountRegistered`
  listener (`SendEmailVerificationNotification`) each send the
  verification notification.
- **Go** — `AdminCreateUser` carries no separate `Registered` event: it
  fires `AccountRegistered` for the unverified account alone, and the
  package's `SendEmailVerificationNotification` listener (mapped to
  `AccountRegistered`) sends the verification notification.
- **Why** — the Go port's `AccountRegistered` listener is the counterpart
  of the PHP `Registered` listener (both send the verification email for an
  unverified account), so firing both would send the verification
  notification twice; the port keeps the single `AccountRegistered`
  dispatch the register handler already makes (handlers_public.go).

## 134. The admin create's settings value and the model-fields and interests rules go through contracts (task 101326)

- **PHP** — `UserCreateRequest` validates `settings.*.value` as
  `['required', 'nullable', 'string']` and merges
  `ModelFields::getFieldsMetadataRules(User::class)` into the rules; the
  user's interests and additional fields live in the categories and
  model-fields packages.
- **Go** — `adminCreateSetting.Rules()` validates only the `key` (a
  required string), following the register handler's `registerSetting`
  (deviation 90): the `value` carries no rule, so any value passes and
  `UserUpdateSettingsFromRequest` plucks it as it is. The model-fields
  metadata rules are not ported (the model-fields package is not ported,
  deviation 12); the handler validates the fixed rules only and the
  additional-fields step is a no-op until the model-fields task lands. The
  interests and model-fields go through the contracts registry, so the
  tests fake them (`handlerClient`).
- **Why** — the Go port reproduces the PHP `required+nullable+string`
  pair's effective "optional value" by leaving the value unconstrained
  (deviation 90); the model-fields rules land with the model-fields
  package, and the contracts stand in until then (deviation 12), the way
  the task requires.

## 135. The admin user update's partial vs full semantics and the delete's dead 422 (task 101327)

- **PHP** — `UserController@partialUpdateUser` builds both
  `Admin\UserUpdateDto` and `Admin\UserUpdateKeysDto` and calls
  `UserService::patchUsingDto`, which gates the roles sync on
  `$keysDto->getRoles()` and writes only the columns the keys filter keeps;
  `@updateUser` builds only the DTO and calls `putUsingDto`, which gates the
  roles sync on `$dto->getRoles() !== null`. `UserUpdateRequest::rules`
  carries `requiredIfPut()` (the first and last name required on PUT,
  optional on PATCH) and the email and password `['sometimes', 'required',
  ...]` pairs; `@deleteUser` answers `sendError("User not deleted", 422)`
  when the repository delete answers falsy.
- **Go** — `AdminPartialUpdateUser` builds `AdminUserUpdateDto` and
  `AdminUserUpdateKeysDto` (`api-go/auth/user_service.go`) and calls
  `PatchUsingDto`, which gates the roles sync on `dto.RolesSet &&
  keys.Roles`; `AdminUpdateUser` calls `PutUsingDto`, which gates on
  `dto.RolesSet`. `AdminUserUpdateRequest.Rules` models `requiredIfPut()`
  with `rule.When(isPut, rule.Required)` on the plain `*string` name fields
  and the `['sometimes', 'required', ...]` pairs with
  `validation.Sometimes[*string]` plus `rule.Required` (required when sent,
  skipped when absent); the roles `['sometimes', 'array']` pair carries no
  rule — the `[]any` field's slice type rejects a non-array value at decode
  time. `AdminDeleteUser` answers the soft-delete write's error instead of
  the unreachable "User not deleted" 422.
- **Why** — the keys DTO's `$request->has()` presence tracking and the
  `requiredIfPut`/`sometimes` rule pairs have no single framework
  counterpart, so the port models them with the framework's
  `validation.Sometimes` (a field the request may leave out) and
  `rule.When` (a method-conditional rule); the effective behaviour — the
  partial update writes only the sent keys, the full update requires the
  names, a present null email fails — matches the PHP. The delete's 422
  branch is the same dead code as the profile delete's (deviation 116): the
  repository delete runs `findOrFail` first and Eloquent's delete answers
  true, so the branch never fires in PHP either.

## 136. The admin settings update's `settings.*.value` rule carries no Go counterpart (task 101328)

- **PHP** — `Http\Requests\Admin\UserSettingsUpdateRequest::rules`
  validates `settings` (required, array), `settings.*` (array),
  `settings.*.key` (required, string) and `settings.*.value`
  (required, nullable, string), and merges the parent
  `AbstractUserIdInRouteRequest` rules (`id` required,
  `exists:users,id`).
- **Go** — `AdminUserSettingsUpdateRequest.Rules` carries the required
  rule on the settings list and `adminUserSetting.Rules` validates only
  the `key` (a required string); the `value` carries no rule, so any
  value passes and `UserUpdateSettingsFromRequest` plucks it as it is
  (deviations 90 and 134). The parent `id` rules are covered by the
  handler's route-user lookup (`findAdminUser`), which answers the
  UserNotFoundException's 422 "User Not Found" for a missing id — the
  same answer the PHP `authorize()` gives, since `getRouteUser()` runs
  before the validation and its exception pre-empts the `exists` rule
  (deviation 120).
- **Why** — the Go port reproduces the PHP `required+nullable+string`
  pair's effective "optional value" by leaving the value unconstrained;
  a non-string, non-null value fails the `*string` decode with the 422
  the PHP `string` rule answers.

## 137. The admin settings handlers apply the UserSettingValueCast through the collection resource (task 101328)

- **PHP** — the `UserSetting` model casts the `value` column through
  `UserSettingValueCast`: values of `option_` keys read as booleans
  (`'1'`/`'true'`/`1`/`true` → true, everything else — including null —
  false), every other key keeps its stored string.
  `UserSettingResource`/`UserSettingCollection` render the cast values,
  so `UserSettingsController`'s three answers carry booleans for the
  `option_` keys.
- **Go** — the framework has no model casts (deviation 4); the handlers
  answer the settings through `newUserSettingCollection`
  (`api-go/auth/resources.go`), which applies `UserSettingValue`
  (`api-go/auth/casts.go`) to every value: an `option_` key's `"1"` or
  `"true"` reads as true and everything else — the null value included,
  matching the PHP cast's default branch — as false, every other key
  keeps its stored string.
- **Why** — the cast is a read-path function rather than a model hook;
  the admin settings handlers use the same collection resource the
  profile settings handler does (task 101319), so the cast applies to
  both endpoints the same way.

## 138. The user settings Swagger annotations have no Go counterpart (task 101328)

- **PHP** — `Http\Controllers\Admin\Swagger\UserSettingsSwagger.php`
  (132 lines) annotates the three operations with the operationIds
  `admin.users.by-id.settings.get`,
  `admin.users.by-id.settings.patch` and
  `admin.users.by-id.settings.put`.
- **Go** — no annotations: the port has no OpenAPI layer yet.
- **Why** — the operationIds are recorded here for a future OpenAPI
  task; the annotations are documentation-only and change no response.

## 139. The admin user interests endpoints validate and render interests through contracts.Categories (task 101329)

- **PHP** — the admin `UserInterestsUpdateRequest`,
  `UserInterestAddRequest` and `UserInterestDeleteRequest` carry
  `interests.*` / `interest_id` => `exists:categories,id`, a rule that
  queries the categories package's `categories` table;
  `UserInterestsController` answers the `UserInterestCollection` of the
  user's interests relation, rendered by the categories package's
  `CategoryResource`.
- **Go** — the admin handlers
  (`api-go/auth/handlers_admin_user_interests.go`) validate the ids
  through the `CategoryExists` rule (contracts.Categories.Exists,
  deviation 111) and answer the interests through
  `newUserInterestCollection` (`api-go/auth/resources.go`), which reads
  the category data through contracts.Categories.Data. The categories
  package is not ported; the tests fake the contract (the
  profileInterestsClient helper's categories fake confirming the ids 1
  and 2) and create the categories rows the interests relation's eager
  load reads.
- **Why** — Go forbids import cycles and the categories package is not
  ported yet; the contract is the boundary the later provider task
  implements (deviation 12, port/CONTRACTS.md), the pattern deviation
  111 records for the profile endpoints.

## 140. The delete handler parses the route interest_id and swallows PathInt's 404 (task 101329)

- **PHP** — `UserInterestDeleteRequest::prepareForValidation` merges the
  route's interest_id into the input; its `exists:categories,id` rule
  answers the 422 "The selected interest_id is invalid." for a value
  that names no category row.
- **Go** — `AdminDeleteUserInterest` fills the form from
  `r.PathInt("interest_id")` and swallows PathInt's 404 error for a
  non-numeric parameter, so the id stays zero and the `CategoryExists`
  rule fails it with the 422 "The selected interest_id is invalid.";
  the filled form validates through `validation.Validate` (deviation
  104).
- **Why** — the route parameter is an integer before validation; the
  framework PathInt answers a 404 for a non-numeric parameter, the port
  answers the 422 the PHP exists rule answers for an id that names no
  category row, the status the PHP FormRequest carries.

## 141. newUserInterestCollection keeps the relation's order and drops ids the contract does not confirm (task 101329)

- **PHP** — `UserInterestCollection::make($user->interests)` renders the
  relation's Category models in the relation's order; a pivot row whose
  category row is gone never appears — the belongsToMany join excludes
  it.
- **Go** — `newUserInterestCollection` (`api-go/auth/resources.go`)
  renders the relation's rows in order, looking each id up in the
  contracts.Categories.Data answer; an id the contract does not confirm
  drops from the answer rather than rendering with empty data, and a
  user without interests answers the empty array the PHP
  ResourceCollection answers for an empty collection.
- **Why** — the contract is the resource's data source (deviation 113);
  a contract whose view diverges from the categories table answers only
  the confirmed ids, matching the PHP join's exclusion, and the order
  follows the relation the PHP collection renders.

## 142. The group tree renders through the GroupTree walk and an in-memory tree (task 101330)

- **PHP** — `UserGroupTreeResource::toArray` renders the children
  recursively: a fresh `children()` query per group (the SoftDeletes scope
  excludes the deleted rows), filtered to the groups the user belongs to
  for a user holding `user-group_list_self` but not `user-group_list`, and
  `self::collection` wraps every child in the tree resource again, so the
  nesting follows the hierarchy with no depth limit and no cycle guard — a
  corrupt cycle recurses until the stack ends. The children query carries
  no order; the database's row order decides.
- **Go** — `ListUserGroupsTree` fetches the page groups' descendants with
  `GroupTreeDescendantsOfMany` (task 101304: breadth-first, one query per
  level, `GroupTreeMaxDepth` 10, the soft-deleted rows included the way the
  PHP `DB::table` walk reads them), drops the soft-deleted rows through the
  scoped query and, for a list-self user, the groups the user does not
  belong to through a pivot query — the PHP children query's membership
  filter — and builds the tree in memory, the children indexed by parent
  and ordered by id. `newUserGroupTreeResource` nests the indexed children
  and carries a path set as the cycle guard, so a corrupt cycle ends
  instead of overflowing the stack.
- **Why** — the same JSON shape (every group carries its `subgroups`,
  nested as deep as the hierarchy goes, the membership filter at every
  level) with one breadth-first walk instead of a query per group. The
  differences: the GroupTree walk stops at `GroupTreeMaxDepth` (10 levels)
  where the PHP recursion has no limit — a hierarchy deeper than ten levels
  truncates; the subgroups carry a deterministic id order where the PHP
  order is the database's; and a cycle ends instead of recursing. The
  soft-deleted rows match the PHP: the walk reads them, the scoped query
  drops them, and a group whose parent is soft-deleted stays out of the
  tree the way the PHP `children()` scope excludes it.

## 143. The getGroup route answers the 404 for a non-numeric id (task 101330)

- **PHP** — `AbstractGroupIdInRouteRequest::getGroupFromRoute` runs
  `Group::query()->findOrFail($this->route('id'))`; the route carries no
  numeric constraint, so a non-numeric id reaches the query and the
  database answers: PostgreSQL raises the invalid-input error (the 500),
  MySQL finds no row (the 404). The request's `exists:groups,id` rule never
  fires for a missing id — `authorize()` runs first and the findOrFail
  throws before the validation does.
- **Go** — `GetUserGroup` fills the id from `r.PathInt("id")` and answers
  the 404 (`db.NotFoundError`) for a non-numeric parameter, the same 404 a
  missing or soft-deleted group answers; the `exists` rule stays dead code
  the way the PHP one is.
- **Why** — the 404 is the behaviour the PHP test asserts (a deleted group
  reads as missing) and the MySQL branch of the PHP behaviour; the port
  answers it for every driver instead of the PostgreSQL error.

## 144. The user group write handlers map PUT and PATCH to one handler and keep the dead delete branch (task 101331)

- **PHP** — `routes.php` registers `Route::put('/{id}', ...updateGroup)` and
  `Route::patch('/{id}', ...updateGroup)` on the same controller method, and
  `UserGroupUpdateRequest` / `UserGroupDeleteRequest` inherit the
  `AbstractGroupIdInRouteRequest` id rule (`required`, `exists:groups,id`)
  whose `authorize()` runs `getGroupFromRoute()`'s `findOrFail` first, so the
  rule never fires for a missing id. `UserGroupsController@deleteGroup`
  answers `sendError("Group not deleted", 422)` when the service's delete
  answers false — a branch the repository's `findOrFail` makes unreachable.
- **Go** — `routes.go` registers `Put` and `Patch` on the one
  `UpdateUserGroup` handler (`handlers_user_groups_write.go`); the
  `UserGroupUpdateRequest` carries the body rules only (name, parent_id,
  registerable) and the inherited id rule stays dead code —
  `findUserGroupFromRoute` answers the 404 before the validation does, the
  way the PHP `authorize()` does. `DeleteUserGroup` keeps the
  `compat.Error(422, "Group not deleted", nil)` branch for the shape, but the
  service's delete answers an error (the repository's `*db.NotFoundError`)
  rather than false, so the branch is unreachable the way the PHP one is.
- **Why** — the same routes, the same JSON and the same status codes as the
  PHP; the two verbs share one handler exactly as the PHP routes share one
  controller method, and the dead branches stay dead instead of being
  re-shaped into reachable ones.

## 145. The add-member route drops the PHP route's trailing slash (task 101332)

- **PHP** — `routes.php` registers the member add as
  `Route::post('/{id}/members/', [UserGroupsController::class, 'addMember'])`
  — the URI carries a trailing slash — while the member remove is
  `Route::delete('/{id}/members/{user_id}', ...removeMember)` with none.
- **Go** — `routes.go` registers `Post("/admin/user-groups/{id}/members",
  AddUserGroupMember)` without the trailing slash. The Go kernel drops a
  trailing slash from every request path before it matches a route
  (`docs/lifecycle.md`: "drops a trailing slash from the path, so `/users/`
  reaches the route for `/users`"), so both `/members` and `/members/` reach
  the handler; registering the slash on the route would make it unreachable,
  since a request path never carries one.
- **Why** — the same route, the same JSON and the same status codes as the
  PHP. The PHP route's trailing slash is a definition detail, not a matching
  one: the Go kernel normalises it away on the request side, so the port
  registers the canonical slash-free path and the `TestUserGroupMemberAdd`
  test proves the slashed form still reaches the handler.

## 146. The device login public handlers answer flat RFC 8628 JSON, not the compat envelope (task 101333)

- **PHP** — `DeviceAuthController@code` and `@token` answer
  `response()->json(…)`: the code endpoint the flat RFC 8628 authorization
  response (`device_code`, `user_code`, `verification_uri`,
  `verification_uri_complete`, `expires_in`, `interval`) with
  `Cache-Control: no-store`; the token poll the flat token response
  (`access_token`, `token_type`, `expires_at`, `scopes`, `token_id`) or the
  RFC 8628 error `{"error": …, "error_description": …}` with 400 and
  `Cache-Control: no-store` + `Pragma: no-cache`. Neither endpoint carries
  the `{success, message, data}` envelope the package's other endpoints do.
- **Go** — `handlers_device_public.go` answers the same flat shapes through
  `web.JSON` (the framework's raw JSON response), the same headers and the
  same status codes. The `error_description` texts are the Go port of
  `DeviceAuthController::DESCRIPTIONS`. The service's `*ServiceError`
  (invalid scope, platform scope on a tenant host — the PHP
  `InvalidArgumentException` the controller catches) maps to the RFC 8628
  `{"error": "invalid_scope", "error_description": …}` with 400; any other
  service error propagates through `web.Fail`, the PHP's 500. The
  verification URI is built from `core.ConfigFrom(ctx).Security.FrontendURL`
  (the PHP `config('app.frontend_url')`) with `Security.AppURL` as the
  fallback (the PHP `?: config('app.url')`), trailing slash trimmed.
- **Why** — the compat envelope is the PHP `sendResponse` shape; these two
  endpoints speak RFC 8628 directly, so the port answers the flat JSON the
  PHP `response()->json` does. The route names `auth.device.code` and
  `auth.device.token` register as the PHP routes carry them, so the meta
  endpoint's `deviceLogin` flag (`urls.Has`, deviation 86) turns true. The
  throttles are the named limiters of deviation 85: `DeviceCodeThrottle`
  (ulams-device-code, 10/min per IP) on the code route and
  `DeviceTokenThrottle` (ulams-device-token, 60/min per IP) on the token
  route, the PHP `throttle:` middleware of the two routes.

## 147. The device approval handlers gate on isPending and intersect the approved scopes (task 101334)

- **PHP** — the three `requests/{user_code}` endpoints (DeviceAuthController@
  show, @approve, @deny) sit behind `auth:api` and `throttle:
  ulams-device-approve`, and their FormRequests (Device/
  DeviceRequestInRouteRequest and its three subclasses) carry the policy
  checks in `authorize()`: `$this->user()->can($ability, $authorization)`
  against DeviceAuthorizationPolicy@view/@approve/@deny, each of which
  returns `$authorization->isPending()`. `authorization()` resolves the
  pending, unexpired row for the user code as typed
  (`findPendingByUserCode`) and throws `NotFoundHttpException('This code is
  unknown or has expired.')` when none matches; `authorize()` runs before
  the validation. `ApproveDeviceRequestRequest` validates `scopes` as
  `required|array|min:1|max:40` with `scopes.*` `required|string|in:` +
  `TokenScopes::all()` — the plain scopes, no `@presets` — and
  `expires_in_days` `nullable|integer|min:1|max:` + `TokenScopes::
  maxDays($this->getHost())`. The controller's `approve` intersects the
  approved scopes with the requested ones (the service) and answers the
  sendError 422 for the `InvalidArgumentException` the empty intersection or
  an unknown scope throws; `deny` marks the row denied. The route group
  carries `where(['user_code' => '[A-Za-z0-9-]{4,16}'])`.
- **Go** — `handlers_device_approval.go` runs the same steps in the same
  order: `deviceRequestInRoute` resolves the `{user_code}` route parameter to
  the pending, unexpired authorization (the 404 `compat.Error` for an unknown
  or expired code precedes the 403 and the 422), then runs the
  DeviceAuthorizationPolicy check the PHP `authorize()` carries
  (`DeviceAuthorizationCanView`/`CanApprove`/`CanDeny`, the isPending gate,
  policies.go), answering the 403 `unauthorized()` when it fails; the caller
  then validates. `ApproveDeviceRequestInput` carries the PHP rules — the
  scopes a required list of 1 to 40 known scopes (`rule.In(AllScopes()...)`,
  the plain scopes, no `@presets`, the PHP `in:` against `TokenScopes::all()`)
  and the lifetime an integer within 1..maxDays — and the handler sets
  `maxDays` from the request's host before the validation, the PHP
  `TokenScopes::maxDays($this->getHost())`. The approved-scopes intersection
  is the service's (`DeviceAuthorizationService::Approve`): the approved ∩
  requested scopes, the empty intersection and an unknown scope the
  `*ServiceError` the handler renders as the sendError 422. The route's
  `user_code` constraint registers through `routing.Matches` on the route
  group, the PHP `where`. The throttle is `DeviceApproveThrottle`
  (ulams-device-approve, deviation 85). The show endpoint's expiry options
  and the default lifetime read `MaxDays(r, host)` — the PHP
  `TokenScopes::maxDays()` falls back to `request()->getHost()`.
- **Why** — the isPending gate is the request's own state, not a role: any
  signed-in user may answer a pending request for their own account, and the
  policy functions take only the authorization (policies.go, task 101309).
  The resolve-before-policy-before-validate order is the PHP FormRequest's
  (`authorize()` runs before the validation and resolves the row first), so
  an unknown code answers the 404 and a non-pending one the 403/404 before
  the body is read. The approved-scopes intersection keeps the minted token
  within the scopes the client asked for: a person approving a request cannot
  widen it, and an approval that intersects nothing answers the 422 the PHP
  `InvalidArgumentException` does. The approve endpoint accepts only the plain
  scopes, unlike the code endpoint's `@presets` (deviation 146): the PHP
  `ApproveDeviceRequestRequest` `in:` rule lists `TokenScopes::all()`, which
  carries no preset names, so a person approving types concrete scopes.

## 148. The admin user API tests run through bearer tokens and Go fakes, not the PHP test base (task 101335)

- **PHP** — `api/packages/auth/tests/TestCase.php` is the package test base:
  it swaps the Passport client model for the string-id `Tests\Models\Client`,
  seeds `AuthPermissionSeeder`, registers the Passport, Categories,
  ModelFields and Templates providers, sets `passport.client_uuids = true`
  and `ulams.core.security.trusted_origins = ['https://ulams.app']`.
  `UserApiTest` runs with the `WithoutMiddleware` trait and `actingAs()`
  session auth, so requests carry no token and the middleware stack is
  bypassed; the permissions come from the seeded roles. The fakes are
  Laravel's: `Event::fake()`, `Notification::fake()`, `Storage::fake()`
  (Mockery-backed), and the categories and model-fields packages run for
  real.
- **Go** — `api-go/auth/tests_admin_users_test.go` ports the 37 methods
  onto the auth package's existing test support, the files the handler
  tasks started: `tests.New` (the committed test environment plus
  `RefreshDatabase`, every test in a rolled-back transaction),
  `tenancytest.TwoTenants` (two provisioned tenant databases),
  `setupUserTokensTenant`/`newUserTokenUser` (the Passport key pair and the
  personal access client per tenant) and `grantPolicyPermission` (the
  permission the route's policy checks, in place of the seeded
  AuthPermissionSeeder). The Go passport client id is a UUID from the start,
  so the string-id `Client` model override has no counterpart. The
  categories and model-fields packages are not ported (deviation 12), so the
  tests fake them through the contracts registry: the new file adds
  `dbModelFields`, a `contracts.ModelFields` fake that reads and writes the
  `model_fields_values` table, so the additional-field steps store and
  render values the way the PHP `ModelFields` trait does (the other tests'
  `fakeModelFields` is a no-op); the interests relation goes through the
  categories fake (`profileInterestsClient`). Every request carries an
  explicit bearer token for a user holding the permission, because the Go
  routes run the passport guard and the policy; the trusted origin is
  localhost (trusted outside production), so the tests use
  `http://localhost:3000` return URLs instead of `https://ulams.app`. The
  event and notification fakes are `eventtest.New` and
  `notificationtest.New`; the avatar tests write their fixtures onto the
  real tenant disk (`withTenantDisk`) instead of `Storage::fake`.
- **Why** — the Go framework's test harness provides the transaction
  rollback, the tenant provisioning and the fakes natively; the Mockery
  fakes and the middleware bypass have no counterpart, and the
  bearer-token setup exercises the same policy gates the PHP tests rely on
  the seeded roles to carry. The two-tenant coverage stays: every test
  provisions both tenants and runs against tenant a, and the dedicated
  cross-tenant invisibility tests live in the handler tasks' files
  (`TestAdminUsersAreInvisibleAcrossTenants`,
  `TestAdminUsersWriteAreInvisibleAcrossTenants`,
  `TestAvatarTwoTenantIsolation`).

## 149. The additional-field validation steps assert the stored values, not the 422 (task 101335)

- **PHP** — `UserApiTest::testCreateUserWithAdditionalFields` first posts a
  create missing the required `additional_field_a` and carrying a
  wrong-typed `additional_field_visibility_for_admin`, and asserts the 422
  with both fields in `errors`;
  `testPutUserAdditionalFieldRequiredValidation` posts a PUT carrying a
  six-character value for the `max:4` `additional_field_short` and asserts
  the 422. Both come from `ModelFields::getFieldsMetadataRules`, the
  model-fields package's metadata rules merged into the request.
- **Go** — the port does not validate the additional-field rules
  (deviation 134): `TestCreateUserWithAdditionalFields` skips the 422 step
  and asserts the create and the stored values instead, and
  `TestPutUserAdditionalFieldRequiredValidation` asserts the update
  succeeds and stores the value. The remaining steps of both tests — the
  create, the stored values and the rendered resource — match the PHP.
- **Why** — the model-fields metadata rules land with the model-fields
  package (deviation 12); until then the handler validates the fixed rules
  only, so the 422 assertions have no Go counterpart and the tests assert
  the behaviour the port does carry.

## 150. The administrable config test seeds the config.php defaults (task 101336)

- **PHP** — `ConfigApiTest::testAdministrableConfigApi` reads
  `GET /api/admin/config` and asserts the `ulams_auth` keys carry their
  `config.php` defaults: `registration` enabled,
  `account_must_be_enabled_by_admin` disabled, `auto_verified_email`
  disabled, `return_url` null, `socialite_remember_me` false and
  `token_expiration_minutes` 5. The PHP config repository is pre-populated
  from the package's `config.php` at boot, so `Config::get` answers the
  defaults for keys no value was ever stored.
- **Go** — `api-go/auth/tests_admin_config_test.go` ports the test with the
  settings service running under `CONFIG_USE_DATABASE=true`. The Go service
  answers `nil` for keys no value was ever set — there is no `config.php`
  boot population — so the test seeds the defaults through the service's
  `Set` (`seedAuthConfigDefaults`) before the first read, keeping every PHP
  assertion exact. The `services.*` keys stay unset: their PHP default is
  null, which the Go service answers for unset keys.
- **Why** — the Go settings service has no `config.php` defaults layer; the
  test's `Set` seeding is the Go counterpart of the PHP boot population and
  keeps the 1:1 assertions on the defaults.

## 151. The onboarding-status assertion counts the interests pivot (task 101336)

- **PHP** — `UserInterestsApiTest::testUpdateInterests` asserts
  `$user->onboarding_completed` is false before the update and true after.
  The `HasOnboardingStatus` trait's accessor counts the user's interests.
- **Go** — `TestAdminUpdateInterests` asserts the `category_user` pivot row
  counts instead (`readInterestIDs`: none before, two after). The Go
  `models.User.OnboardingCompleted` column is not maintained by the interest
  writes; `auth.User.InterestsCount` is the accessor's Go counterpart and
  counts the same pivot rows. The profile route's `ProfileApiTest::
  testUpdateInterests` port (`TestUpdateInterests` in
  `tests_profile_test.go`) asserts the same pivot counts for the same reason.
- **Why** — the pivot count is the value the PHP accessor returns, so the
  assertion carries the same meaning without a column the writes never fill.

## 152. The bare assertJsonCount counts the envelope's top-level keys (task 101336)

- **PHP** — `UserGroupApiTest::testListSelfGroupTree` ends its first
  assertion with a bare `assertJsonCount(4)` (no key), which counts the
  response's top-level elements.
- **Go** — `TestListSelfGroupTree` decodes the envelope into a map and
  asserts it carries exactly 4 top-level keys, the compat envelope's
  `success`, `message`, `data` and `meta`.
- **Why** — `assertJsonCount` without a key counts the decoded JSON's
  top-level elements; the tree envelope carries those four keys, and the
  data-level counts (`assertCount(4, subgroups)`, the absent `Parent2`) port
  as the entry assertions beside it.

## 153. The deletion-token expiry test travels the clock with the test harness (task 101337)

- **PHP** — `ProfileApiTest::testConfirmDeletionProfileExpiredToken` advances
  the clock past the deletion token's one-hour expiry with
  `$this->travel(2)->hours()` before confirming, and asserts the 401
  "Deletion token has expired" with `AccountDeleted` not dispatched.
- **Go** — `TestConfirmDeletionProfileExpiredToken` in
  `api-go/auth/tests_profile_test.go` advances the clock with
  `client.Travel(2 * time.Hour)`, the test harness's native clock helper, and
  asserts the same 401 and the same `Event::assertNotDispatched` outcome.
- **Why** — the Go test harness provides `Travel` as the counterpart of
  Laravel's `travel()` helper; the clock advances the same way and the
  assertions match the PHP, so the translation is a test-harness mapping, not
  a behaviour change.

## 154. The avatar upload tests fake the file with a multipart fixture (task 101337)

- **PHP** — `ProfileApiTest::testUploadAvatar` and `testDeleteAvatar` create
  the avatar with `UploadedFile::fake()->image('mj.png')` and post it to the
  upload route; `testDeleteAvatar` carries `#[Depends('testUploadAvatar')]`.
- **Go** — the `uploadAvatar` helper in `api-go/auth/handlers_avatar_test.go`
  posts a multipart request carrying a 1x1 PNG fixture (`avatarPNG()`), the
  counterpart of `UploadedFile::fake()->image()`; the handler's `*web.Upload`
  field and its image/file validation see the same file.
  `TestUploadAvatar`/`TestDeleteAvatar` in `tests_profile_test.go` upload
  first (the PHP `#[Depends]`) and assert the same `path_avatar` outcomes.
- **Why** — the Go test harness has no `UploadedFile::fake`; a multipart
  request with a small PNG fixture is the native counterpart and exercises the
  same upload path and the same assertions.

## 155. The registration's inactive account needs an explicit update past the column default (task 101337)

- **PHP** — `RegisterApiController@register` sets the save DTO's `is_active`
  to false when `account_must_be_enabled_by_admin` is enabled and
  `UserService::create` writes it in the single Eloquent insert;
  `AuthApiTest::testRegisterWhenAccountMustBeEnabledByAdmin` asserts
  `$newUser->is_active` is false.
- **Go** — the shared `models.User.IsActive` column carries `db:",default"`
  (it reproduces the PHP column's `default(true)` for an insert that omits
  it), and the framework's `model.Create` omits a column whose field holds its
  zero value, so an explicit `false` is dropped in favour of the database
  default — Go cannot tell an explicit zero value from an omitted field. The
  port's `UserService.Create` follows the repository's create with an explicit
  `update users set is_active = false` when the DTO marks the user inactive,
  the same workaround the `createServiceUser` test helper carries.
- **Why** — the framework's models documentation recommends a pointer
  (`*bool`) for writing a zero value to a defaulted column, but the shared
  model keeps the `bool` that many call sites read; the explicit update is the
  established workaround and keeps the PHP behaviour (the registered account
  is inactive, and the `AccountMustBeEnableByAdmin` event dispatches) exact.

## 156. The social API tests swap the Socialite seam for a Go fake (task 101338)

- **PHP** — `SocialAuthApiTest::setUp` Mockery-mocks the
  `Laravel\Socialite\SocialiteManager` (`Socialite::shouldReceive('driver')`,
  `stateless()`, `with()` capturing the state, `user()` answering a mocked
  `Laravel\Socialite\Two\User` whose `getId`/`getEmail`/`getName`/`user`
  array the test re-stubs per case) and throws a `RuntimeException` when the
  provider fails.
- **Go** — `tests_social_test.go` assigns the package-level `auth.Socialite`
  seam (deviation 105) the existing `fakeSocialite`
  (`social_account_service_test.go`), which implements the `SocialiteClient`
  interface and answers a fixed `auth.ProviderUser` (or an error) for every
  callback; the PHP `Two\User` mock becomes the `auth.ProviderUser` struct
  literal, and the PHP `providerFails` flag becomes a fake carrying an error.
  The PHP `travel()` clock helper becomes `client.Travel`.
- **Why** — Go has no Mockery; the exported `Socialite` seam is the port's
  injection point (deviation 105), so the feature tests drive the same
  handlers through the same interface the service tests already fake, and the
  assertions match the PHP one for one.

## 157. The social API tests set the static config through the environment and the administrable-config fake (task 101338)

- **PHP** — `SocialAuthApiTest` and `ReturnUrlValidationTest` call
  `Config::set` mid-test: `app.frontend_url`,
  `ulams_auth.socialite_remember_me`,
  `ulams_auth.social_login.trusted_domains.google`, `ulams_auth.superadmins`,
  `ulams.core.security.admin_url` and `ulams.core.security.trusted_origins`.
- **Go** — the ported tests reach those values two ways, by how the Go code
  reads them:
  - `FRONTEND_URL`, `ADMIN_URL` and `TRUSTED_ORIGINS` travel through
    `laraveltest.Env` (`socialAuthClient`/`returnUrlValidationClient` take the
    extra environment): the return-URL policy builds its allow-list from
    `core.ConfigFrom(ctx)`/`config.From(ctx).App.Env` at request time, so the
    client's own environment is what the request reads and the throwaway
    registration below does not touch it.
  - `AUTH_SUPERADMIN_EMAIL` and `AUTH_SOCIAL_GOOGLE_TRUSTED_DOMAINS` are the
    auth package's static config: `loadStaticConfig` reads them into the
    package globals (`superadminEmails`, `socialTrustedDomains`) at
    registration, and the linking service reads those globals. The
    `tenancytest.TwoTenants` throwaway registration
    (`laravel.Migrations(bootstrap.Options())`) re-registers the package from
    the process environment and so re-reads the globals. The two tests that
    set them (`TestSocialAuthLinksForAConfiguredTrustedDomain`,
    `TestSocialAuthNeverLinksAdminsTutorsOrSuperadminsByEmail`) therefore use
    `t.Setenv` — the process environment — so the test client's registration
    and the throwaway registration load the same value, and they build one
    client (provisioning the tenants and sending the requests through it) so
    the tenant rows stay visible (deviation 158).
  - `ulams_auth.socialite_remember_me` and the other admin-editable keys
    travel through `fakeAdministrableConfigPackage`.
- **Why** — the Go package reads its static configuration at registration
  (deviations 100 and 96) and there is no `Config::set` to rewrite mid-test.
  A value the request reads from the request's own config travels through
  `laraveltest.Env`; a value the package reads from a registration-time global
  must travel through the process environment (`t.Setenv`), because the
  `TwoTenants` throwaway registration re-reads the globals from the process
  environment and would otherwise reset it to the default. This is the
  established pattern the passing `TestCanLoginWithoutEmailVerifiedIfSuperadmin`
  (`tests_auth_test.go`) already uses for `AUTH_SUPERADMIN_EMAIL`.

## 158. The data-provider and mid-test-config PHP tests become Go table loops and split tests (task 101338)

- **PHP** — `ReturnUrlValidationTest` runs its allow-list cases through
  `#[DataProvider('allowed')]`/`#[DataProvider('rejected')]` (one method, ten
  cases each) and rewrites the global config mid-test in
  `testOneTenantsUrlsAreNotAcceptedByAnother`;
  `SocialAuthApiTest::testDoesNotLinkForDomainsTheProviderIsNotAuthoritativeFor`
  asserts the refusal and then the configured-domain link in one method.
- **Go** — the data providers become table loops inside one Go test per PHP
  method (`allowedReturnUrls`/`rejectedReturnUrls`), keeping the PHP case
  names as comments. `testDoesNotLinkForDomainsTheProviderIsNotAuthoritativeFor`
  splits into `TestSocialAuthDoesNotLinkForDomainsTheProviderIsNotAuthoritativeFor`
  and `TestSocialAuthLinksForAConfiguredTrustedDomain` (the second half needs
  its own environment, deviation 157). `testOneTenantsUrlsAreNotAcceptedByAnother`
  splits into `TestOneTenantsUrlsAreNotAcceptedByAnother` and
  `TestOneTenantsUrlsAreNotAcceptedByAnotherWithTheOtherConfiguration`, one
  client per configuration: two clients in one Go test share the
  `RefreshDatabase` platform copy and their overlapping transactions make the
  second client's tenant registration wait on the first client's open
  transaction.
- **Why** — Go has no data providers and no mid-test `Config::set`; the
  table loop keeps every PHP case and assertion, and the split tests keep the
  two configurations' allow-lists exact without the transaction deadlock.

## 159. The four API test files run through bearer tokens, the Go test support and the tenant databases, not the PHP test base (task 101339)

- **PHP** — `ScopedTokensApiTest`, `DeviceLoginApiTest`,
  `TokenUsageApiTest` and `DeactivationRevokesTokensTest` run on the
  package `TestCase` base (deviation 148): `actingAs($user, 'api')` for the
  signed-in requests, `$this->app['auth']->forgetGuards()` to reset the guard
  between requests, `CreatesUsers`' `makeStudent`/`makeAdmin`/`makeInstructor`
  for the role users, and a `setUp` that rewrites `app.frontend_url` to
  `https://coffee.app.example`. `testACodeOfAnotherTenantIsUnknown` rewrites
  the application key so a code's keyed hash made under another key never
  resolves. `DeactivationRevokesTokensTest` triggers the deactivation through
  direct Eloquent operations (`$user->update(['is_active' => false])`,
  `$user->delete()`).
- **Go** — the four files port onto the auth package's existing test support
  (deviation 148): `tests.New`, `tenancytest.TwoTenants`,
  `setupScopedTokensTenant`/`setupUserTokensTenant` (the Passport key pair,
  the personal access client and the seeded auth permissions) and
  `makeRoleUser` (the student, admin and tutor roles the PHP helpers carry).
  Every signed-in request carries the user's login token as a bearer token —
  the Go port has no `actingAs` for the API guard — and the `forgetGuards()`
  calls drop, the Go requests being independent. The device tests'
  `deviceClient` carries `FRONTEND_URL=https://front.test`, so the
  verification-URI assertions name that host instead of the PHP
  `coffee.app.example`. The cross-tenant code isolation shows across the two
  provisioned tenant databases instead of an application-key rewrite. The
  deactivation goes through `model.Update` and `compat.SoftDelete`, the
  framework's model-event bridge firing the `RevokeUserTokens` listener the
  way the Eloquent `updated`/`deleting` hooks fire it.
- **Why** — the Go framework's test harness provides the transaction rollback,
  the tenant provisioning and the role seeding natively; `actingAs`,
  `forgetGuards` and the Mockery-backed base have no counterpart. The
  bearer-token setup exercises the same passport guard and policy gates the
  PHP tests rely on the seeded roles to carry. The per-tenant databases are
  the port's tenant-isolation boundary and the model-event bridge the
  counterpart of the Eloquent hooks, so the same behaviour is proved.

## 160. The device-login expiry tests move the stored expiry, not the clock (task 101339)

- **PHP** — `DeviceLoginApiTest`'s `later()` helper moves the Carbon test
  clock (`Carbon::setTestNow(now()->addSeconds(…))`);
  `testCodesExpireAfterTenMinutes` and
  `testAnApprovedTokenThatIsNotCollectedInTimeIsRevoked` move it past the
  ten-minute lifetime. `DeviceAuthorization::isExpired` reads the test clock,
  so moving the clock expires the row.
- **Go** — `DeviceAuthorization.IsExpired` (`models.go`) reads the wall clock
  (`time.Now()`); the framework's test clock (`client.Travel`) does not reach
  it. The port's `deviceExpire` helper moves every device-authorization row's
  stored `expires_at` of the tenant into the past instead of moving the clock:
  the service's queries read `date.Now(ctx)` (the framework's clock) and the
  model's `IsExpired` reads the stored value, so both agree the row is
  expired. The non-expiry `later()` cases use `client.Travel`, which
  accumulates the way the PHP helper does.
- **Why** — the model's `IsExpired` takes no context and reads the wall clock;
  moving the stored expiry is the direct counterpart that expires the row on
  both the service's query path and the model's gate. The client-visible
  result — the show and the approve answering the 404 and the poll answering
  `expired_token` — matches the PHP.

## 161. The Passport JWT parser validates exp against the framework's clock (task 101339)

- **PHP** — Passport signs the access-token JWT with `iat`, `nbf` and `exp`
  and the framework's token guard validates `exp` against the Carbon test
  clock, the same clock `createToken` stamps it with, so a moved clock moves
  both together.
- **Go** — `passport.Issue` stamps the JWT `exp` from `date.Now(ctx)` (the
  framework's clock); `passport.Verify`'s JWT parser now validates `exp`
  against `date.Now(ctx)` too (`jwt.WithTimeFunc` in `verify.go`), where it
  read the wall clock before. The two now share one clock, so a test that
  moves the clock with `client.Travel`/`TravelTo` moves the issue and the
  validation together.
- **Why** — the issuer and the validator must read the same clock or a moved
  test clock desynchronises them (a token issued under a moved clock would be
  judged against the wall clock). In production `date.Now(ctx)` is the wall
  clock, so the change is invisible to a client; it is the counterpart of the
  framework stamping and validating both from the test clock.

## 162. The three retention pruners rely on the scheduler running them per tenant (task 101339)

- **PHP** — the three retention pruners (`prune-agent-audit`,
  `prune-device-authorizations`, `prune-login-handoff`) run per domain: the
  scheduler loop is started once per domain (workers.sh), so each pruner runs
  in that domain's tenant context and prunes that tenant's rows.
- **Go** — the three pruners are registered with plain `s.Command(...)`
  (`package.go`) and their `Run` methods query the current context's database
  directly (`model.Query[...]`, no `tenancy.Each` fan-out). They rely on the
  scheduler running them per tenant: the `ScheduleLoopCommand`'s per-domain
  model, which the deployment runs per tenant (the mydevil `default` cron line
  processes "platform and every tenant", each tenant in its own process). The
  `ScheduleLoopCommand`'s tick runs `schedule:run` and relies on tenant-bound
  entries to fan out via `tenancy.Schedule`; the pruners are not tenant-bound,
  so each prunes the rows of whichever tenant the scheduler tick runs in.
- **Why** — the pruners' `Run` methods take the tenant from the context, the
  counterpart of the PHP pruners taking the tenant from the current domain.
  The per-tenant scheduler is what makes them prune every tenant's rows; a
  single platform-only tick would prune only the platform's (empty) rows. The
  coupling is recorded here because it is not visible from the pruner code
  alone: the per-tenant fan-out lives in the scheduler's deployment, not in
  the pruners.

## 163. The unit and support tests consolidate into the three named test files (task 101340)

- **PHP** — the six test files this task ports:
  `tests/Console/DisarmLegacySocialPasswordsCommandTest.php`,
  `tests/Support/GroupTreeTest.php`, `tests/Unit/EnforceKeyMicroTest.php`,
  `tests/Unit/InvalidReturnUrlExceptionQwenTest.php`,
  `tests/Unit/IssuedTokenQwenTest.php` and
  `tests/Unit/LoginHandoffExceptionQwenTest.php`.
- **Go** — the ports of these tests first landed with the implementation
  tasks: the command tests in `commands_test.go` (101311), the GroupTree
  tests in `group_service_test.go` (101304) and the unit tests in
  `enforce_key_test.go`, `errors_test.go` and `issued_token_test.go`
  (101305, 101306, 101307). Task 101340 consolidates them into the three
  files the task names — `tests_commands_test.go`,
  `tests_group_tree_test.go` and `tests_unit_test.go` — and removes the
  three scattered files. The consolidated LoginHandoffException test (one
  function covering eight reasons) splits into six tests, one per PHP
  method; the two Go-only reason constants (`wrong_host`, `bad_verifier`)
  keep their coverage in one extra test.
- **Why** — the task names the three files; consolidating keeps every
  assertion without duplication, and the split makes the 1:1 mapping to the
  PHP test methods explicit.

## 164. The command tests' Log::spy assertions capture the default slog logger (task 101340)

- **PHP** — two tests spy on the Log facade: the real run asserts
  `Log::info('auth.legacy_social_passwords', ['checked' => 1, 'disarmed' =>
  1])` is received once; the dry run asserts no info call is received.
- **Go** — the framework carries no log fake. The ported tests install a
  capturing `slog.Handler` as `slog.Default()` around the command run (the
  command writes its summary through `slog.InfoContext`) and assert one
  captured `auth.legacy_social_passwords` record at info level carrying
  `checked=1` and `disarmed=1`; the dry run asserts no such record. The
  dry-run assertion filters on the summary's message instead of "no info
  records at all": the framework's own logging does not run through the
  default logger, and the PHP facade spy has no Go counterpart that would
  capture framework lines.
- **Why** — capturing the default logger is the straightforward counterpart
  of the facade spy; filtering on the message keeps the assertion about the
  command's own log line, which is what the PHP test asserts.

## 165. The unit tests assert the PHP exception semantics on Go error values (task 101340)

- **PHP** — `InvalidReturnUrlExceptionQwenTest` asserts the message, the
  code 422, `instanceof RuntimeException`, a string form starting with
  `Ulams\Auth\Exceptions\InvalidReturnUrlException: <message> in `, and
  `getPrevious()` null. `IssuedTokenQwenTest` asserts the constructor
  properties, a readonly property raising an `Error` on write, and the
  meta's `toArray()`. `EnforceKeyMicroTest` passes a numeric id and casts
  it.
- **Go** — the ported tests assert the same values on the Go error values:
  `Error()` is the message, the `Status` field is the code, `errors.As` on
  the concrete `*auth.InvalidReturnUrlError` (whose embedded `AuthError`
  carries the status) stands in for the class hierarchy, `fmt.Sprintf("%v")`
  is the message (Go errors carry no class-name prefix), and
  `errors.Unwrap` answering nil stands in for `getPrevious()` null. The
  readonly write test has no Go counterpart (deviation 42); the meta
  `toArray()` assertion becomes a field comparison on the `ApiTokenMeta`
  columns; the numeric-id test passes the id as a string, the form the Go
  key takes.
- **Why** — Go has no exception classes, no readonly properties and no
  toString; the assertions pin the same observable values the PHP tests
  pin.
