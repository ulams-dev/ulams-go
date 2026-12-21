needs: 000080 000090 000100
gate: port/gates/go.sh bookmarksnotes
mode: yolo
commit: feat(bookmarks_notes): port the bookmarks model, migration and package skeleton
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the data layer of the `bookmarks_notes` package: the `bookmarks` table
migrations, the `Bookmark` model with the core morph-alias convention, the
morph helpers and the package skeleton registered in `api-go/bootstrap/app.go`,
with the eight `bookmark_*` permission names declared.

## PHP to read (line counts verified with `wc -l`)

- `api/packages/bookmarks_notes/database/migrations/2023_02_23_125723_create_bookmarks_table.php` (24)
- `api/packages/bookmarks_notes/database/migrations/2023_03_20_140703_make_value_field_nullable_in_bookmarks_table.php` (22)
- `api/packages/bookmarks_notes/src/Models/Bookmark.php` (56)
- `api/packages/bookmarks_notes/src/Models/User.php` (21)
- `api/packages/bookmarks_notes/src/Enums/BookmarkPermissionEnum.php` (38)
- `api/packages/bookmarks_notes/database/factories/BookmarkFactory.php` (25 — reference only; no Go counterpart)
- Morph-alias reference from core (read only what you need):
  - `api/packages/core/src/Support/MorphMap.php` (143 — the `canonical` and
    `classOf` methods and the alias rules in the class docblock)
  - `api/packages/core/src/Models/Casts/MorphType.php` (25)
  - `api/packages/core/src/Models/Concerns/HasMorphTypeColumns.php` (37)

About 366 lines in total.

## Table

`bookmarks`, the PHP schema unchanged:

| Column | Type |
| --- | --- |
| `id` | bigint autoincrement primary key (`$table->id()`) |
| `value` | text, nullable (created NOT NULL in 2023_02_23, changed to nullable in 2023_03_20) |
| `bookmarkable_type` | string, not null (from `$table->morphs('bookmarkable')`) |
| `bookmarkable_id` | unsigned big integer, not null, indexed (from `morphs()`) |
| `user_id` | unsigned big integer, foreign key to `users.id` (`foreignId('user_id')->constrained('users')`) |
| `created_at`, `updated_at` | timestamps |

## Go files to create

- `api-go/bookmarksnotes/package.go` — `Package`, `New()`, `Register`:
  `app.Migrations(migrations.All...)` and `permissions.Define` for the eight
  permission names `bookmark_create`, `bookmark_update`, `bookmark_delete`,
  `bookmark_list`, `bookmark_create-own`, `bookmark_update-own`,
  `bookmark_delete-own`, `bookmark_list-own`
  (`api/packages/bookmarks_notes/src/Enums/BookmarkPermissionEnum.php`).
  Register stays idempotent.
- `api-go/bookmarksnotes/models.go` — the `Bookmark` model.
- `api-go/bookmarksnotes/morph.go` — the morph-alias helpers (below).
- `api-go/bookmarksnotes/migrations/migrations.go` — `All` with the two migrations.
- `api-go/bookmarksnotes/models_test.go` — the tests below.
- `port/packages/bookmarks_notes/deviations.md` — create it; record the entries below.

Add `bookmarksnotes.New()` to `Options.Packages` in `api-go/bootstrap/app.go`.

## The morph-alias convention (the decision of this task)

PHP stores a morph alias in `bookmarkable_type` and the API shows the class
name (`HasMorphTypeColumns` merges the `MorphType` cast onto the column; the
cast canonicalises class names to aliases on write and resolves aliases to
class names on read — `Ulams\Core\Support\MorphMap`). The compat package has
no morph helper yet (`port/packages/compat/deviations.md`, "Not yet ported"),
so the bookmarks package carries a minimal local copy, following the same
pattern as `api-go/tags/morph.go`:

- `api-go/bookmarksnotes/morph.go` holds `morphAliases`, an alias → class name
  table for the model classes that own bookmarks, and two helpers:
  - `canonicalMorphType(v string) string` — PHP `MorphMap::canonical`: an
    alias stays, a known class name becomes its alias, anything else stays.
  - `morphClassOf(v string) string` — PHP `MorphMap::classOf`: a known alias
    becomes its class name, anything else stays.
- The table covers the bookmark owners the PHP application maps: `course`,
  `lesson`, `topic` (courses), `user` (core). Unknown values pass through
  unchanged, the way PHP passes unmapped values through.

## Model

`Bookmark` maps every column of `bookmarks`; nullable columns are pointers:

```go
type Bookmark struct {
	model.Model

	ID               int64     `json:"id"`
	Value            *string   `json:"value"`
	BookmarkableType string    `json:"bookmarkable_type"`
	BookmarkableID   int64     `json:"bookmarkable_id"`
	UserID           int64     `json:"user_id"`
	CreatedAt        time.Time `json:"created_at"`
	UpdatedAt        time.Time `json:"updated_at"`
}
```

`TableName()` returns `bookmarks`. The `user()` belongsTo relation and the
`bookmarkable()` morphTo relation are not ported as model relations: the
handlers shape the response through a dedicated response struct (task 100303).
The `User` model (`src/Models/User.php`, 21 lines) is an empty subclass of the
core user; it has no Go counterpart — the `app/models` package's `User` serves
the same purpose.

## Migrations

Two migrations, keeping the PHP dates, each idempotent and forward-only,
following the house pattern of `api-go/example/migrations` and
`api-go/permissions/migrations`:

- `2023_02_23_125723_create_bookmarks_table` — guarded on the table's absence
  (`schema.HasTable`): `table.ID()`, `table.Text("value")` (NOT NULL — the
  original PHP schema; the second migration alters it), `table.Morphs("bookmarkable")`,
  `table.ForeignID("user_id").Constrained()`, `table.Timestamps()`.
- `2023_03_20_140703_make_value_field_nullable_in_bookmarks_table` — guarded
  on the column's nullability (check the schema docs for the helper; if none
  exists, guard on a sentinel or skip the guard): `schema.Alter` making
  `value` nullable. It is a no-op against a PHP-migrated database, which
  already has the column nullable.

The migrator orders migrations by name, so both run after
`0001_01_01_000000_create_users_table` and the `user_id` foreign key resolves.

## Third-party libraries

None needed. The PHP package's third-party libraries already have ported
equivalents: `spatie/laravel-permission` → `app/permissions`,
`laravel/passport` → `app/passport`, `bensampo/laravel-enum` → Go constants.
No `port/DEPENDENCIES.md` entry.

## Tests (models_test.go)

The PHP package has no model-level PHPUnit tests; write Go tests that prove
the data layer, using the `api-go/example` test helpers' shape (`tests.New`,
`tenancytest.TwoTenants`, `tenancy.Run` — copy the setup helpers from
`api-go/example/helpers_test.go`):

- the migrations create the `bookmarks` table with the PHP columns, the
  nullable `value` and the `user_id` foreign key;
- `model.Create` stores a bookmark and `model.Query[Bookmark]()` reads it back;
  a nil `value` round-trips as null;
- running the migrations twice changes nothing (idempotence);
- `canonicalMorphType` maps the known class names to aliases and passes
  unknown values through; `morphClassOf` resolves aliases back to class names.

## Deviations to record (port/packages/bookmarks_notes/deviations.md)

- `BookmarkFactory` has no Go counterpart; tests construct `Bookmark` structs.
- The morph-alias table is a local minimal copy of the core `MorphMap`; the
  full map belongs to the core port, and the compat package will carry the
  shared morph helper later.
- The `user()` belongsTo and `bookmarkable()` morphTo relations are not ported
  as model relations: the handlers shape the response through a dedicated
  response struct (task 100303).
- The `User` model (empty subclass of core user) has no Go counterpart; the
  `app/models` package's `User` serves the same purpose.
- `table.ID()` creates a bigint primary key; the PHP migration uses
  `$table->id()` which is also bigint, so this is parity.
- The second migration (make value nullable) is a no-op against a
  PHP-migrated database; the Go migration guards on the column state.