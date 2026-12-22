# Deviations: api-go/tags

Deliberate differences between the Go port (`api-go/tags/`) and the PHP
application's behaviour. Each entry names the PHP behaviour, the Go
behaviour, and why. Written for task 100101 (the tags data layer),
appended by task 100103 (the HTTP layer) and task 100104 (the seeders);
later tasks append to this file.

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

## Resolution to 3 (task 000130): the aliases live in the core registry

- **PHP** — unchanged: `Ulams\Core\Support\MorphMap` holds the alias → class
  map; the `MorphType` cast canonicalises class names to aliases on write and
  resolves aliases to class names on read.
- **Go** — resolved: `api-go/tags/morph.go` is deleted. The eight tag-owner
  aliases now live in `morphAliases` in `package.go` and are registered with
  the shared core registry (`core.Register`) during `Package.Register`, the
  way the PHP service providers register them into `MorphMap`. The service and
  the handlers read and write through `core.Canonical` (PHP
  `MorphMap::canonical`) and `core.ClassOf` (PHP `MorphMap::classOf`); there is
  no local helper. The stored `*_type` values and the class names in the JSON
  responses are unchanged.
- **Why** — the core package now ports `MorphMap` (`api-go/core/morph.go`), so
  the tags package imports the shared registry instead of keeping a local copy
  (the porting skill, section 3; `port/LARAVEL-GO-NOTES.md` section 13). The
  PHP tags package registers no aliases of its own — the courses, cart, webinar
  and core providers do — but those packages are not ported yet, so the tags
  package registers the eight owners its `morphable_type` column can hold; when
  those packages are ported, their tasks register the same aliases and the
  idempotent `core.Register` makes the overlap harmless.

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

## 7. TagDto has no Go counterpart

- **PHP** — `Ulams\Tags\Dto\TagDto` (`api/packages/tags/src/Dto/TagDto.php`)
  reads `model_type`, `model_id` and `tags` from the insert request and
  resolves `modelName` from `ulams_tags.tag_model_map`.
- **Go** — the handler passes the validated fields to the service functions
  (`InsertTags(ctx, modelType, modelID, entries)`) directly; the DTO's only
  behaviour, the model-name lookup, lives in `config.go`.
- **Why** — the DTO is a request-shaping layer the Go handlers replace with
  their input structs; a struct carrying the same three fields adds nothing
  a function signature does not already say.

## 8. The repository and service contracts have no Go counterparts

- **PHP** — `TagRepositoryContract` and `TagServiceContract`
  (`api/packages/tags/src/Repository/Contracts/`,
  `src/Services/Contracts/`) declare the package's surface and are bound in
  the container.
- **Go** — the service functions in `service.go` are the package's surface;
  the cross-package surface is the `contracts.Tags` interface
  (`api-go/contracts/contracts.go`), provided by `tagsService` in
  `package.go`.
- **Why** — Go resolves implementations by type, not by a container
  binding; the contract interfaces the framework needs live in
  `api-go/contracts`, and the service functions need no interface of their
  own until another package calls them.

## 9. tag_model_map comes from an environment variable

- **PHP** — `ulams_tags.tag_model_map` is a publishable config file
  (`api/packages/tags/src/config.php`, default `[]`), and the settings
  package can layer administrable config over it.
- **Go** — the `ULAMS_TAGS_TAG_MODEL_MAP` environment variable holds a JSON
  object mapping `model_type` to the value the PHP config would hold (a
  class name or an alias); the default is empty, the PHP default. It is
  read per call (`config.go`).
- **Why** — the Go port has no config files; the settings package port will
  layer its database values over the environment value later.

## 10. An unconfigured map answers a service error, not a database error

- **PHP** — with an unconfigured map `TagDto::getModelName()` answers null,
  `TagService::insert` stores null in the not-null `morphable_type` column
  and the row is rejected; the controller catches the exception and answers
  `sendError` (404).
- **Go** — `InsertTags` answers its own error before the insert when the
  map holds no entry for `model_type`, so the handler answers 404 with a
  clearer message. The status code matches; the message differs.
- **Why** — failing before the insert names the configuration problem
  instead of surfacing a database constraint error; the edge case where
  every entry lacks a title (PHP answers 200 with an empty collection, Go
  answers the error) is accepted for the clearer message.

## 11. A falsy title "0" is stored in Go

- **PHP** — `TagService::insert` skips an entry unless
  `isset($tag['title']) and $tag['title']`; PHP's loose truthiness skips
  the string `"0"` as well as `null` and `""`.
- **Go** — `InsertTags` skips only a nil or empty title; a tag titled `"0"`
  is created.
- **Why** — the task defines the rule as "non-empty title"; reproducing
  PHP's `"0"`-is-falsy quirk in Go would read as a bug. The edge is
  accepted.

## 12. The unique endpoints answer titles, not tag models

- **PHP** — `TagRepository::unique()` and
  `uniqueTagsFromActiveCourses()` return collections of Tag models with
  only `title` populated; a tag with a null title appears as
  `{"title": null}`.
- **Go** — `UniqueTitles` and `UniqueTagsFromActiveCourses` answer
  `[]string` and leave out the null titles, which carry no title to
  answer.
- **Why** — the `contracts.Tags` interface and the task's service surface
  answer titles; the handler task shapes the response. A null-title tag is
  an edge the PHP seeders and factories do not create.

## 13. The Swagger annotations have no Go counterpart

- **PHP** — `src/Http/Controllers/Swagger/TagsApiSwagger.php` (248 lines)
  annotates the six operations with the operationIds `tags.get`,
  `tags.unique.get`, `admin.tags.post`, `admin.tags.delete`,
  `admin.tags.by-tag.get` and `admin.tags.unique.get`.
- **Go** — no annotations: the port has no OpenAPI layer yet.
- **Why** — the operationIds are recorded here for a future OpenAPI task;
  the annotations are documentation-only and change no response.

## 14. TagPolicy and AuthServiceProvider are replaced by route middleware

- **PHP** — `TagPolicy` (`src/Policies/TagPolicy.php`) answers create/list/
  delete from the Spatie permissions `tags_create`, `tags_list` and
  `tags_delete`; `AuthServiceProvider` registers it for `Tag`, and the
  FormRequests' `authorize()` plus the controller's
  `$this->authorize('list', Tag::class)` run the policy.
- **Go** — the permission checks ride on the routes as
  `permissions.Require("tags_create")`, `permissions.Require("tags_delete")`
  and `permissions.Require("tags_list")` (`routes.go`); the middleware
  answers the 403 `{"error": "This action is unauthorized."}` a denied PHP
  policy answers.
- **Why** — the framework has no policy layer for package models; the
  permission middleware is the house pattern (the porting skill, section 3).
  The order matches: the middleware runs before the handler's validation,
  the way PHP runs `authorize()` before the FormRequest's rules.

## 15. AdministrableConfig::registerConfig is not ported

- **PHP** — `UlamsTagsServiceProvider::boot` calls
  `AdministrableConfig::registerConfig('ulams_tags.morphable_classes')`.
- **Go** — not ported.
- **Why** — the settings package is not ported yet and nothing reads the
  key (the inventory's Unknowns records that the key does not even exist in
  the package's config file).

## 16. The role middleware alias is not registered

- **PHP** — the provider registers the `role` middleware alias (Spatie
  `RoleMiddleware`, `src/UlamsTagsServiceProvider.php`).
- **Go** — not registered.
- **Why** — no tags route uses it.

## 17. A tags entry that is not a JSON object answers 422 in Go

- **PHP** — `TagInsertRequest` validates `tags` as `required|array`; an
  entry that is not an object (e.g. `["str"]`) passes validation and
  `TagService::insert` skips it, having no `title` to read.
- **Go** — the `TagInsert` input struct decodes `tags` into `[]TagEntry`;
  an entry that is not a JSON object fails the list type rule and answers
  422. Entries without a non-empty `title` are skipped in both.
- **Why** — the Go input struct types the entries; accepting a
  heterogeneous array would need an untyped field and a manual shape check.
  The edge is accepted.

## 18. An index query failure answers 500 in Go

- **PHP** — `TagsAPIController@index` catches every exception and answers
  `sendError($error->getMessage())`, whose default code is 404.
- **Go** — the `Index` handler answers `web.Fail(err)`, a 500 for a database
  failure. The `Create` handler keeps the PHP 404 catch-all
  (`compat.Error(404, err.Error(), nil)`), as the task specifies.
- **Why** — the index's only failure is a database error the PHP catch-all
  would answer 404 with an SQL message; the task defines the index without
  an error branch, and a 500 reads truer for a database failure. The edge
  is accepted.

## 19. The demo-data seeder (TagsSeeder) is not ported yet

- **PHP** — `TagsSeeder`
  (`api/packages/tags/database/seeders/TagsSeeder.php`) creates a `Course`
  through the courses package's factory (guarded on
  `class_exists('Ulams\Courses\Models\Course')`), registers the test
  morphable class, and creates five tags ('Bestseller', 'Nowości',
  'Promocje', 'Najlepsze hity', 'Na czasie') attached to it.
- **Go** — the seeder is not registered; `api-go/tags/seeders.go` carries
  only the `tags:permissions` seeder.
- **Why** — the courses package is not ported yet, so the seeder cannot
  create its `Course`: the tags package may not import the courses package
  (the import rule), and the `contracts.Courses` interface carries only
  `PublishedIDs`, no way to create a course. When the courses package is
  ported, the courses task adds the contract method the demo seeder needs
  and registers the `tags:demo` seeder with it. The PHP guard
  (`class_exists`) makes the seeder a no-op without the courses package
  anyway, so leaving it unregistered changes no behaviour.

## 20. The permission labels are not read by the tags package

- **PHP** — `api/packages/tags/resources/lang/{en,pl}/permissions.php`
  hold the permission labels ('Create tag', 'Delete tag', 'List tags
  (admin)', 'Update tag' and the Polish equivalents); the tags package
  never reads them itself.
- **Go** — the tags package reads no labels; the labels reach the admin UI
  through the converted language files (`permissions.tags_create` etc.),
  the way `lang:convert` merges them (compat deviation 3).
- **Why** — parity with the PHP package, which only declares the labels
  for the translations namespace; the Go port has no admin UI yet, and the
  converted files already carry the labels.

## 21. A tags entry that is not an integer answers 422 in Go (remove request)

- **PHP** — `TagRemoveRequest` validates `tags` as `required|array`; an
  entry that is not an integer (e.g. `["abc"]`) passes validation,
  `whereIn('id', ['abc'])` deletes nothing, and the controller answers the
  404 `sendError('Tag not found')`.
- **Go** — the `TagRemove` input struct decodes `tags` into `[]int64`; an
  entry that is not a JSON integer fails the bind and answers 422.
- **Why** — the Go input struct types the entries, the same reason as
  deviation 17 for the insert request; the edge is accepted.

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
- The six routes (task 100103): same paths, verbs and guards as
  `src/routes.php` — `GET /api/tags` and `GET /api/tags/unique` public, the
  four `/api/admin/tags` endpoints behind `auth:api` (passport.Auth) and the
  policy permissions (`tags_create`, `tags_delete`, `tags_list`); the static
  `/admin/tags/unique` is registered before the `/admin/tags/{tag}`
  parameter, as the PHP routes file orders them.
- The envelopes and status codes (task 100103): `compat.OK`
  (`{"success": true, "message": ..., "data": ...}`) and `compat.Error`
  (`{"success": false, "message": ...}`) reproduce sendResponse/sendError;
  create answers 200, not 201; destroy answers the empty `data` array on
  success and the 404 `"Tag not found"` on a zero delete count; show answers
  404 for an unknown id; the unique endpoints always answer 200 (PHP's 404
  branch is unreachable); a failed validation answers the 422
  `{"message": ..., "errors": {...}}` shape and a denied permission the 403
  `{"error": "This action is unauthorized."}`.
- The tag JSON shape (task 100103): `id`, `title`, `morphable_type` (the
  class name behind the stored alias, via `core.ClassOf`), `morphable_id`,
  `created_at` and `updated_at`; the unique endpoints answer
  `[{"title": "..."}]`, only the title field.

## Not yet ported (later tasks)

- The demo-data seeder (`TagsSeeder`, deviation 19): deferred until the
  courses package exists. The `ulams_tags.tag_model_map` configuration the
  `TagsSeeder` touches is ported as the `ULAMS_TAGS_TAG_MODEL_MAP`
  environment variable (deviation 9). See the inventory's Unknowns.

The controllers, FormRequests, policy and routes are ported (task 100103);
the permission seeder (`TagsPermissionSeeder`, as the `tags:permissions`
seeder) is ported (task 100104); the Swagger annotations are recorded in
deviation 13 for a future OpenAPI task.