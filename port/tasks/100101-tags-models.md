needs: 000080 000090 000100
gate: port/gates/go.sh tags
mode: yolo
commit: feat(tags): port the tags model, migration and package skeleton
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the data layer of the `tags` package: the `tags` table migration, the
`Tag` model with the core morph-alias convention, the morph helpers and the
package skeleton registered in `api-go/bootstrap/app.go`.

## PHP to read (line counts verified with `wc -l`)

- `api/packages/tags/database/migrations/2021_04_26_092614_create_tags_table.php` (33)
- `api/packages/tags/src/Models/Tag.php` (69)
- `api/packages/tags/database/factories/TagFactory.php` (28)
- Morph-alias reference from core (read only what you need):
  - `api/packages/core/src/Support/MorphMap.php` (143 — the `canonical` and
    `classOf` methods and the alias rules in the class docblock)
  - `api/packages/core/src/Models/Casts/MorphType.php` (25)
  - `api/packages/core/src/Models/Concerns/HasMorphTypeColumns.php` (37)

About 340 lines in total.

## Table

`tags`, the PHP schema unchanged:

| Column | Type |
| --- | --- |
| `id` | integer, autoincrement, primary key |
| `title` | string, nullable |
| `morphable_type` | string, not null (PHP `$table->morphs('morphable')`) |
| `morphable_id` | unsigned big integer, not null, indexed (from `morphs()`) |
| `created_at`, `updated_at` | timestamps |

## Go files to create

- `api-go/tags/package.go` — `Package`, `New()`, `Register`:
  `app.Migrations(migrations.All...)` and `permissions.Define` for the four
  permission names `tags_create`, `tags_delete`, `tags_list`, `tags_update`
  (`api/packages/tags/src/Enums/TagsPermissionsEnum.php`, 13 lines).
  Register stays idempotent.
- `api-go/tags/models.go` — the `Tag` model.
- `api-go/tags/morph.go` — the morph-alias helpers (below).
- `api-go/tags/migrations/migrations.go` — `All` with the one migration.
- `api-go/tags/models_test.go` — the tests below.
- `port/packages/tags/deviations.md` — create it; record the entries below.

Add `tags.New()` to `Options.Packages` in `api-go/bootstrap/app.go`.

## The morph-alias convention (the decision of this task)

PHP stores a morph alias in `morphable_type` and the API shows the class name
(`HasMorphTypeColumns` merges the `MorphType` cast onto the column; the cast
canonicalises class names to aliases on write and resolves aliases to class
names on read — `Ulams\Core\Support\MorphMap`). The compat package has no
morph helper yet (`port/packages/compat/deviations.md`, "Not yet ported"),
so the tags package carries a minimal local copy:

- `api-go/tags/morph.go` holds `morphAliases`, an alias → class name table
  for the model classes that own tags, and two helpers:
  - `canonicalMorphType(v string) string` — PHP `MorphMap::canonical`: an
    alias stays, a known class name becomes its alias, anything else stays.
  - `morphClassOf(v string) string` — PHP `MorphMap::classOf`: a known alias
    becomes its class name, anything else stays.
- The table covers the tag owners the PHP application maps: `course`,
  `lesson`, `topic` (courses), `product`, `order`, `order_item` (cart),
  `webinar` (webinar) and `user`. Unknown values pass through unchanged,
  the way PHP passes unmapped values through.

## Model

`Tag` maps every column of `tags`; nullable columns are pointers:

```go
type Tag struct {
	model.Model

	ID            int64     `json:"id"`
	Title         *string   `json:"title"`
	MorphableType string    `json:"morphable_type"`
	MorphableID   int64     `json:"morphable_id"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}
```

`TableName()` returns `tags`. The `morphable()` morphTo relation is not
ported (no tags endpoint reads it; the inverse relations live in the courses,
cart and webinar packages). `Tag::$rules` is dropped (declared, referenced
nowhere). `TagFactory` has no Go counterpart; tests construct `Tag` structs.

## Migration

One migration named `2021_04_26_092614_create_tags_table` (keep the PHP
date), guarded on the table's absence, forward-only, PHP column names:
`table.ID()`, `table.String("title").Nullable()`, `table.Morphs("morphable")`,
`table.Timestamps()` — the house pattern of `api-go/example/migrations` and
`api-go/permissions/migrations`. `table.Morphs` creates the not-null
`morphable_type` and `morphable_id` columns with their composite index; check
the schema docs (`.agents/skills/writing-laravel-go-apps/scripts/docs-path.sh`)
for the exact helpers. `table.ID()` is a bigint where the PHP column is an
integer; the migration is a no-op against the PHP-migrated database either
way — record the difference in deviations.md.

## Tests (models_test.go)

The PHP package has no model-level PHPUnit tests; write Go tests that prove
the data layer, using the `api-go/example` test helpers' shape (`tests.New`,
`tenancytest.TwoTenants`, `tenancy.Run` — copy the setup helpers from
`api-go/example/helpers_test.go`):

- the migration creates the `tags` table with the PHP columns and
  nullability;
- `model.Create` stores a tag and `model.Query[Tag]()` reads it back; a nil
  `title` round-trips as null;
- `canonicalMorphType` maps the known class names to aliases and passes
  unknown values through; `morphClassOf` resolves aliases back to class
  names.

## Deviations to record (port/packages/tags/deviations.md)

- `Tag::$rules` dropped: declared in PHP, referenced nowhere.
- `TagFactory` has no Go counterpart; tests construct `Tag` structs.
- The morph-alias table is a local minimal copy of the core `MorphMap`; the
  full map belongs to the core port, and the compat package will carry the
  shared morph helper later.
- The `morphable()` morphTo relation is not ported: no tags endpoint reads it.
- `tags_update` is declared with `permissions.Define` although no endpoint
  or policy method uses it; the PHP seeder creates it the same way.
- `table.ID()` creates a bigint primary key where the PHP migration uses an
  integer; the Go migration is a no-op against the PHP-migrated database.