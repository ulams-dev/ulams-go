# Deviations: api-go/tags

Deliberate differences between the Go port (`api-go/tags/`) and the PHP
application's behaviour. Each entry names the PHP behaviour, the Go
behaviour, and why. Written for task 100101 (the tags data layer); later
tasks append to this file.

## 1. Tag::$rules is dropped

- **PHP** — `Ulams\Tags\Models\Tag::$rules` (`api/packages/tags/src/Models/Tag.php`,
  lines 53-59) declares validation rules for `title`, `morphable_type`,
  `morphable_id`, `created_at` and `updated_at`.
- **Go** — the `Tag` model carries no rules; the later handlers task puts the
  real validation in its input struct, the way the PHP FormRequests do.
- **Why** — the property is declared but referenced nowhere in the package
  (the FormRequests carry the real validation), so dropping it changes no
  behaviour.

## 2. TagFactory has no Go counterpart

- **PHP** — `Database\Factories\Ulams\Tags\Models\TagFactory`
  (`api/packages/tags/database/factories/TagFactory.php`) builds tags with a
  faker word as the title; the tests pass `morphable_type`/`morphable_id`
  explicitly.
- **Go** — the tests construct `Tag` structs directly.
- **Why** — the Go port has no factory layer; a struct literal is the
  straightforward way to build a row in a test.

## 3. The morph-alias table is a local minimal copy of the core MorphMap

- **PHP** — `Ulams\Core\Support\MorphMap` holds the alias → class map every
  package registers into; the `MorphType` cast
  (`Ulams\Core\Models\Casts\MorphType`) merged onto `Tag::$morphTypeColumns`
  canonicalises class names to aliases on write and resolves aliases to class
  names on read, so the database stores the alias and the API shows the class
  name.
- **Go** — `api-go/tags/morph.go` holds `morphAliases`, a local map of the
  eight tag owners the PHP application maps (`course`, `lesson`, `topic`,
  `product`, `order`, `order_item`, `webinar`, `user`), and the two helpers
  `canonicalMorphType` (PHP `MorphMap::canonical`) and `morphClassOf` (PHP
  `MorphMap::classOf`). Unknown values pass through unchanged, the way PHP
  passes unmapped values through.
- **Why** — the compat package has no morph helper yet (see
  `port/packages/compat/deviations.md`, "Not yet ported"), and the tags
  package may not import an unported one. The full map belongs to the core
  port, and the compat package will carry the shared morph helper later; the
  local copy is the minimal piece the tags data layer needs. PHP's
  `aliasOf` also walks class parents (a subclass uses its nearest mapped
  ancestor's alias); the Go map matches exact class names only, which covers
  every value the PHP application stores for the tags table.

## 4. The morphable() morphTo relation is not ported

- **PHP** — `Tag::morphable()` returns `$this->morphTo()`; the inverse
  `morphMany(Tag::class, 'morphable')` relations live in the courses, cart
  and webinar packages.
- **Go** — the `Tag` model has no relation fields.
- **Why** — no tags endpoint reads the relation (the tags controllers answer
  the tag rows and their titles); the inverse relations belong to the courses,
  cart and webinar package ports, which will declare them on their own models.

## 5. tags_update is declared although nothing uses it

- **PHP** — `TagsPermissionsEnum::TAGS_UPDATE` exists and
  `TagsPermissionSeeder` creates it, but no endpoint and no `TagPolicy`
  method uses it.
- **Go** — `package.go` declares `tags_update` with `permissions.Define`
  alongside the other three.
- **Why** — parity with the PHP seeder: `permissions:sync` inserts the same
  four permission names into the tenant databases, so a tenant migrated by
  the Go port holds the same permissions as one seeded by PHP.

## 6. table.ID() creates a bigint primary key

- **PHP** — the migration
  (`api/packages/tags/database/migrations/2021_04_26_092614_create_tags_table.php`)
  creates `id` as `$table->integer('id')->autoIncrement()`.
- **Go** — the migration uses `table.ID()`, the house pattern of
  `api-go/example/migrations` and `api-go/permissions/migrations`, which
  creates a bigint primary key.
- **Why** — the Go migration guards on the table's absence, so against a
  database the PHP application already migrated it is a no-op and the
  integer column stays; the bigint only appears on a database the Go
  migrator creates from scratch. The model reads the column as `int64`
  either way.

## Parity (not deviations)

These were checked and match the PHP application:

- The `tags` table columns and nullability: `id` autoincrement primary key,
  nullable `title`, `morphable_type` (string, not null) and `morphable_id`
  (unsigned big integer, not null, indexed) from `morphs('morphable')`, and
  the `created_at`/`updated_at` timestamps.
- The migration name keeps the PHP date
  (`2021_04_26_092614_create_tags_table`).
- The four permission names `tags_create`, `tags_delete`, `tags_list`,
  `tags_update` (`api/packages/tags/src/Enums/TagsPermissionsEnum.php`).
- The morph-alias convention: the database stores the alias, the API shows
  the class name; unmapped values pass through unchanged.

## Not yet ported (later tasks)

- The `TagRepository`, `TagService` and `TagDto` (task 2).
- The controllers, FormRequests, policy, routes, Swagger annotations and the
  permission seeder (tasks 3 and 4).
- The `TagsSeeder` and the `ulams_tags.tag_model_map` configuration (the
  `TagDto` model-type map); see the inventory's Unknowns.