needs: 000060 000070 000080 000090 000100 1010 1011
gate: port/gates/go.sh translations
mode: yolo
commit: feat(translations): port the language line model, migration and permission seeder
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the data layer of the `translations` package: the `language_lines`
table migrations, the `LanguageLine` model, the permission seeder and the
package skeleton registered in `api-go/bootstrap/app.go`. This is the
foundation every later translations task builds on.

## PHP to read (line counts verified with `wc -l`)

- `api/packages/translations/database/migrations/2022_06_20_182151_create_language_lines_table.php` (24)
- `api/packages/translations/database/migrations/2022_07_22_081643_add_public_column_to_language_lines_table.php` (22)
- `api/packages/translations/src/Models/LanguageLine.php` (22)
- `api/packages/translations/database/factories/LanguageLineFactory.php` (21)
- `api/packages/translations/database/seeders/TranslationsPermissionSeeder.php` (24)
- `api/packages/translations/src/Enum/TranslationsPermissionsEnum.php` (15)

About 128 lines in total.

## Table

`language_lines`, the PHP schema unchanged (two PHP migrations, one per
change):

| Column | Type | Notes |
| --- | --- | --- |
| `id` | bigint, autoincrement, primary key | `bigIncrements` |
| `group` | string, indexed | a translation group, e.g. `validation` |
| `key` | string | the key within the group, e.g. `attributes.last_name` |
| `text` | text | holds a JSON object `{locale: translation}`, e.g. `{"en":"last name","pl":"nazwisko"}` |
| `public` | boolean, default false | added by the second migration |
| `created_at`, `updated_at` | timestamps | from `$table->timestamps()` |

## Permissions

Six permission names (`TranslationsPermissionsEnum`): `translation_list`,
`translation_create`, `translation_read`, `translation_update`,
`translation_delete`, `translation_list_readonly`. Declare all six with
`permissions.Define` so `permissions:sync` inserts them into the tenant
databases.

## Go files to create

- `api-go/translations/package.go` — `Package`, `New()`, `Register`:
  `app.Migrations(migrations.All...)`, the permission seeder in `app.Seeders`
  and `permissions.Define` for the six names. Register stays idempotent.
- `api-go/translations/models.go` — the `LanguageLine` model.
- `api-go/translations/migrations/migrations.go` — `All` with the two
  migrations.
- `api-go/translations/seeders.go` — the permission seeder.
- `api-go/translations/seeders_test.go` — the tests below.
- `port/packages/translations/deviations.md` — create it; record the
  entries below.

Add `translations.New()` to `Options.Packages` in `api-go/bootstrap/app.go`.

## Model

`LanguageLine` maps every column of `language_lines`. The PHP model casts
`text` to array and `public` to boolean; the Go model carries the same shapes
(`api-go/example/models.go` is the pattern):

```go
type LanguageLine struct {
	model.Model

	ID        int64     `json:"id"`
	Group     string    `json:"group"`
	Key       string    `json:"key"`
	Text      ...       `json:"text"` // the JSON object {locale: translation}
	Public    bool      `json:"public"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}
```

`TableName()` returns `language_lines`. Two columns need care, verify both
against the framework docs (`.agents/skills/writing-laravel-go-apps/scripts/docs-path.sh`)
and the code that already compiles:

- `text` is a `text` column holding a JSON object, not a native json column.
  Find the framework type that round-trips it (the identity package uses
  `db.JSON[map[string]any]` for json columns — check whether it reads and
  writes a `text` column, or use a small custom `sql.Scanner`/`driver.Valuer`
  type). The JSON value is a map from a locale code to a translation string.
- `group` and `public` are SQL-reserved-ish words; confirm the model builder
  and the schema builder quote them so queries and the migration work on
  Postgres.

`LanguageLineFactory` has no Go counterpart; tests construct `LanguageLine`
structs (the tags decision). The Spatie base model's `$table`/`$fillable`
are replaced by the explicit `TableName()` and the struct fields.

## Migrations

Two migrations, keeping the PHP dates, forward-only, PHP column names, each
guarded so it is a no-op against a database the PHP application already
migrated (`api-go/example/migrations` and `api-go/permissions/migrations` are
the pattern):

- `2022_06_20_182151_create_language_lines_table` — guarded on the table's
  absence: `table.ID()`, `table.String("group")` with an index,
  `table.String("key")`, `table.Text("text")`, `table.Timestamps()`.
- `2022_07_22_081643_add_public_column_to_language_lines_table` — guarded on
  the column's absence: add `public` boolean default false. Check the schema
  docs for the add-column helper; if the framework has no guarded add-column,
  fold `public` into the create migration and record the difference.

`table.ID()` is a bigint where the PHP column is a `bigIncrements` (also a
bigint), so they match here.

## Seeder

`translations:permissions` — the `TranslationsPermissionSeeder` port, the
`api-go/tags/seeders.go` shape (find-or-create, idempotent):

- find-or-create the six permissions on the `api` guard
  (`permissions.Guard`, the `permissions.Permission` model);
- find-or-create the `admin` and `tutor` roles on the `api` guard
  (`permissions.Role`);
- grant all six permissions to `admin` and `translation_list_readonly` to
  `tutor` via `role_has_permissions` rows
  (`permissions.RoleHasPermission`), find-or-create so a second run changes
  nothing.

That is 6 permissions, 2 roles and 7 `role_has_permissions` rows (6 to admin,
1 to tutor).

## Tests (seeders_test.go)

The PHP package has no seeder-level PHPUnit test (the seeder runs in
`TestCase::setUp`); write Go tests that prove the data layer, copying the
setup helpers from `api-go/example/helpers_test.go` (`tests.New`,
`tenancytest.TwoTenants`, `tenancy.Run`):

- the migrations create `language_lines` with the PHP columns and
  nullability, and `public` defaults to false;
- `model.Create` stores a language line and `model.Query[LanguageLine]()`
  reads it back; the `text` JSON object round-trips (both locales);
- run the `translations:permissions` seeder inside `tenancy.Run`, then assert
  the six permission rows, the two role rows and the seven
  `role_has_permissions` rows exist, and that running it twice changes
  nothing.

## Deviations to record (port/packages/translations/deviations.md)

- `LanguageLineFactory` has no Go counterpart; tests construct `LanguageLine`
  structs.
- The Spatie base `LanguageLine` model (`$table`, `$fillable`) is replaced by
  the explicit `TableName()` and struct fields.
- Whatever you decide for the `text` column type and the `public`/`group`
  quoting, if it differs from the PHP, record it.
- The `translation-loader.*` and `ulams_translations.*` config keys have no
  Go counterpart yet; task 101606 records how they are replaced.