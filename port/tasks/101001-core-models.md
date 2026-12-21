needs: 000030 000040 000050 000060 000070 000080 000090 000100
gate: port/gates/go.sh core
mode: yolo
commit: feat(core): port the core data layer, morph registry, enums and role seeder
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the data layer of the `core` package: the morph-alias registry, the
users-table completion, the `csp_reports` and `user_settings` migrations, the
`CspReport` model, the enums, the role seeder and the package skeleton
registered in `api-go/bootstrap/app.go`.

## Already ported — do not recreate

- The permission tables (`permissions`, `roles`, `model_has_permissions`,
  `model_has_roles`, `role_has_permissions`): `api-go/permissions/migrations`.
  The PHP migration `2020_12_08_055436_create_permission_tables.php` (123) is
  not read.
- The Passport install (`2021_03_11_000002_install_passport.php`, 50) and the
  `api` guard prepend (`UlamsServiceProvider` lines 105–113): `api-go/passport`
  owns the oauth_clients rows, token issuing and the request guard answering
  401 `{"message":"Unauthenticated."}`. Not read.
- The `UlamsBaseController` envelopes: the compat package (task 000090).

## PHP to read (line counts verified with `wc -l`)

- `api/packages/core/src/Support/MorphMap.php` (152)
- `api/packages/core/src/Migrations/UlamsMigration.php` (34)
- `api/packages/core/database/migrations/2019_02_18_000001_ulams_create_users_table.php` (47)
- `api/packages/core/database/migrations/2021_02_01_181131_create_user_settings_table.php` (35)
- `api/packages/core/database/migrations/2021_03_11_000001_seed_roles.php` (31)
- `api/packages/core/database/migrations/2021_09_17_000000_make_email_unique.php` (33)
- `api/packages/core/database/migrations/2022_05_04_090525_add_column_timezone_in_users_table.php` (32)
- `api/packages/core/database/migrations/2026_10_09_200000_create_csp_reports_table.php` (34)
- `api/packages/core/src/Models/User.php` (89)
- `api/packages/core/src/Models/CspReport.php` (27)
- `api/packages/core/src/Models/MorphTypeBuilder.php` (66)
- `api/packages/core/src/Models/Relations/MorphToAlias.php` (41)
- `api/packages/core/src/Models/Casts/MorphType.php` (25)
- `api/packages/core/src/Models/Concerns/HasMorphAlias.php` (17)
- `api/packages/core/src/Models/Concerns/HasMorphTypeColumns.php` (37)
- `api/packages/core/database/factories/UserFactory.php` (27)
- `api/packages/core/src/Seeders/RoleTableSeeder.php` (38)
- `api/packages/core/src/Enums/BasicEnum.php` (109)
- `api/packages/core/src/Enums/StatusEnum.php` (9)
- `api/packages/core/src/Enums/UserRole.php` (10)
- `api/packages/core/tests/Features/MorphMapTest.php` (194)
- `api/packages/core/tests/Features/UlamsMigrationTest.php` (53)
- `api/packages/core/tests/Features/RoleTableSeederTest.php` (42)
- `api/packages/core/tests/Enums/BasicEnumTest.php` (47)

About 1,229 lines in total.

## Tables

- `users` — extend the app-level table (the decision below). PHP columns:
  first_name, last_name, email (varchar 120, nullable, unique index
  `users_email_unique`), phone, password, is_active (boolean, default true),
  remember_token, password_reset_token, email_verified_at, path_avatar,
  gender, age, country, city, street, postcode, created_at, updated_at,
  current_timezone (varchar 50, nullable, default 'UTC').
- `user_settings` — `user_id` unsigned big integer FK→users cascade, `key`
  varchar, `value` varchar nullable, primary key (`key`, `user_id`). No model
  exists in PHP; migration only.
- `csp_reports` — `id` bigIncrements, `directive` varchar(64) not null,
  `blocked_host` varchar(255) not null, `document_path` varchar(255) not
  null, `count` bigint unsigned default 0, `first_seen_at` timestamp not
  null, `last_seen_at` timestamp not null indexed, unique
  (`directive`, `blocked_host`, `document_path`).

## The users table (the decision of this task)

The Go scaffold already creates `users`
(`api-go/database/migrations/0001_01_01_000000_create_users_table.go`: name,
email unique, email_verified_at, password, remember_token, deleted_at) and
task 100303 added first_name/last_name via
`0001_01_01_000006_add_name_columns_to_users_table.go`. Follow that
precedent — the users table stays app-level:

- Create `api-go/database/migrations/0001_01_01_000007_add_ulams_user_columns.go`:
  guarded on the columns' absence (`schema.HasColumns`), `schema.Alter`,
  adding phone, is_active (boolean, default true), password_reset_token,
  path_avatar, gender, age, country, city, street, postcode,
  current_timezone (string, default 'UTC') and onboarding_completed (boolean,
  default false).
- `onboarding_completed` has no migration anywhere in the PHP repo (the
  inventory's Unknowns) but the auth package reads and writes it. Add it with
  the guarded migration and record the unknown origin in deviations.md.
- Check the PHP email column (varchar(120), nullable, unique): the scaffold
  created it non-null unique. Align the nullability with a guarded alter if
  the framework allows it, otherwise record the difference.
- The scaffold's extra `name` column has no PHP counterpart; keep it (the
  scaffold factories and seeders write it) and record it.

## The User model

Extend `api-go/models/user.go` (the app-level shared model, the precedent of
task 100303): add the new columns as fields with `json` tags matching the PHP
column names; nullable columns are pointers; `password`, `remember_token` and
`password_reset_token` carry `json:"-"` (the PHP `$hidden`). The PHP
accessors have no framework counterpart (no model accessors): add methods on
`models.User` — `FullName()` (first_name + " " + last_name), `EmailVerified()`
(email_verified_at != nil) and `AvatarURL(ctx)` (the tenant disk URL of
path_avatar via `tenancy.Disk(ctx)`, nil when empty). The JSON exposure of
these is the consuming resources' job (the auth package's UserResource, not
yet ported); record that. `getMorphClass()` returns `MorphMap::USER`
("user") — the permissions package already stores `ModelType = "user"`.

## The morph registry

`api-go/core/morph.go`: a Go port of `MorphMap` — a process-wide alias⇄class
registry with Register, Replace, AliasOf, AliasOrClass, ClassOf, Canonical,
QueryValue, Enforce and Flush, plus the `User` constant ("user"). The
framework has no `Relation::morphMap` and no model casts, so MorphTypeBuilder,
MorphToAlias, the MorphType cast and the two traits have no Eloquent
counterpart: the alias normalisation becomes explicit calls (Canonical on
write, ClassOf on read, QueryValue on filters) at the owning package's query
and response sites. The local copies in `api-go/tags/morph.go` and
`api-go/bookmarksnotes/morph.go` stay until those packages adopt the shared
registry; record that.

## The enums

`api-go/core/enums.go`: StatusEnum (0, 1) and UserRole (student, tutor,
admin) as typed constants with the BasicEnum helpers (GetAssoc, GetDetails,
IsValidName, IsValidValue, GetName, GetValue) as functions over the enum
sets. No `bensampo/laravel-enum` dependency — the framework has no enum
package and the helpers are a few lines; record it.

## The role seeder

`api-go/core/seeders.go`: the port of `RoleTableSeeder` — find-or-create the
permissions `access dashboard` and `user manage` and the roles `student`,
`tutor`, `admin` on the `api` guard (`permissions.Guard`), then grant
`access dashboard` to tutor and both permissions to admin; student gets
none. Use the `api-go/tags/seeders.go` pattern (the `permissions.Role` and
`permissions.Permission` models, `model.FirstOrCreate`, the
role_has_permissions sync) and register the seeder the way the tags package
registers its seeders with the registrar.

## The UlamsMigration helper

`api-go/core/migrations/ulams.go`: the port of `UlamsMigration::create` —
drops a pre-existing empty table, returns an error when a table with data
exists, skips when the ignore-migrations config key is set. Core's own
migrations use the house HasTable/HasColumns guards instead; the helper
exists for parity and for future package migrations that want the PHP
behaviour.

## Go files to create or change

- `api-go/core/package.go` — `Package`, `New()`, `Register`:
  `app.Migrations(migrations.All...)` and the seeders; idempotent.
- `api-go/core/morph.go`, `api-go/core/morph_test.go`
- `api-go/core/models.go` (the CspReport model), `api-go/core/models_test.go`
- `api-go/core/migrations/migrations.go` (csp_reports, user_settings),
  `api-go/core/migrations/ulams.go`, `api-go/core/migrations/ulams_test.go`
- `api-go/core/enums.go`, `api-go/core/enums_test.go`
- `api-go/core/seeders.go`, `api-go/core/seeders_test.go`
- `api-go/database/migrations/0001_01_01_000007_add_ulams_user_columns.go`
- `api-go/models/user.go` — extend with the PHP columns and the methods
- `api-go/bootstrap/app.go` — add `core.New()` to `Options.Packages`
- `port/CONTRACTS.md` — add the exceptions-table row: `core | app/core |
  foundation package every ported package extends (MorphMap, BaseRepository,
  DTOs, criteria, enums, SafeHttp, EventStream, LocalCopy, SchemaColumns);
  core imports no ported package, so no cycle.`
- `port/packages/core/deviations.md` — create it; record the entries below.

## Tests

Port `tests/Features/MorphMapTest.php` (10 methods),
`tests/Features/UlamsMigrationTest.php` (2),
`tests/Features/RoleTableSeederTest.php` (2) and
`tests/Enums/BasicEnumTest.php` (3). MorphMapTest is self-contained (it
creates its own probe tables). Plus Go tests: the users migration adds the
columns with the PHP types, defaults and nullability; the CspReport model
round-trips (count integer, the two timestamps, the unique constraint); the
seeder is idempotent and grants the right permissions per role; a two-tenant
check — the seeded roles exist in both tenant databases and a user of tenant
a holds no role in tenant b.

## Deviations to record (create port/packages/core/deviations.md)

- The permission tables migration and the Passport install migration are
  already ported elsewhere (permissions, passport); the core provider's
  guard prepend is passport's.
- The scaffold's `name` column and `deleted_at` on `users` have no PHP core
  counterpart (the auth package's migration adds deleted_at; the inventory
  says the core User model declares no SoftDeletes).
- `onboarding_completed` has no PHP migration; added guarded, origin unknown.
- The morph machinery (MorphTypeBuilder, MorphToAlias, the MorphType cast,
  HasMorphAlias, HasMorphTypeColumns) has no framework counterpart; replaced
  by explicit MorphMap calls at query and response sites.
- The enums replace bensampo/laravel-enum with constants plus helpers; no Go
  dependency.
- `UserFactory` has no Go counterpart; the app factories construct users.
- The User accessors become methods; their JSON exposure is the consuming
  resources' job.