needs: 100101
gate: port/gates/go.sh tags
mode: yolo
commit: feat(tags): port the tag service and cross-package contracts
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the service layer of the `tags` package: the tag queries and writes
behind the handlers, the `tag_model_map` resolution and the two cross-package
contracts the package needs and provides.

## PHP to read (line counts verified with `wc -l`)

- `api/packages/tags/src/Repository/TagRepository.php` (82)
- `api/packages/tags/src/Repository/Contracts/TagRepositoryContract.php` (35)
- `api/packages/tags/src/Services/TagService.php` (48)
- `api/packages/tags/src/Services/Contracts/TagServiceContract.php` (14)
- `api/packages/tags/src/Dto/TagDto.php` (50)
- Core reference: `api/packages/core/src/Repositories/BaseRepository.php`
  (411 lines — read lines 90-165 only: `allQuery` and `all`, the index
  endpoint's search semantics)

About 430 lines in total.

## What the PHP does

- `TagRepository::insert` — `Tag::create($tagData)`.
- `TagRepository::deleteWhereIn($column, $payload)` — `whereIn(...)->delete()`,
  the affected row count (the `?bool` return coerces it).
- `TagRepository::unique` — `select('title')->distinct('title')->get()`:
  distinct titles, Tag models with only `title` populated.
- `TagRepository::uniqueTagsFromActiveCourses` — the same but only tags whose
  morphable is a `Course` with `status = 'published'`
  (`CourseStatusEnum::PUBLISHED`); a hard dependency on the courses package.
- `TagService::insert` — for each tag with a non-empty `title`, creates a row
  with `morphable_id`/`morphable_type` from the DTO; no duplicate check.
- `TagService::removeTags` — `deleteWhereIn('id', $tags)`.
- `TagDto` — reads `model_type`, `model_id`, `tags` from the insert request;
  `modelName = config("ulams_tags.tag_model_map.{model_type}", null)`.
- The index endpoint's list comes from core `BaseRepository::all()`: the only
  searchable field is `title` (equality), ordering `id asc`, `skip`/`limit`
  applied as offset/limit.

## Contracts to add (api-go/contracts/contracts.go)

Read `port/CONTRACTS.md` first. Add two interfaces and update its
"What lives here today" table:

- `Courses` — provided by the courses package (not ported yet):
  `PublishedIDs(ctx context.Context) ([]int64, error)` returns the ids of the
  courses whose `status` is `published`; an empty slice when none is.
  Document that the courses task provides the implementation.
- `Tags` — provided by the tags package:
  `UniqueTagsFromActiveCourses(ctx context.Context) ([]string, error)`
  returns the distinct titles of the tags attached to published courses.
  The courses package's `GET /api/tags/uniqueTags` calls it (task 102900).

## Go files to create or change

- `api-go/tags/service.go` — the service functions, every one taking
  `context.Context` first:
  - `InsertTags(ctx, modelType string, modelID int64, tags []TagEntry)
    ([]Tag, error)` — creates one tag per entry with a non-empty title,
    returns the created tags. `morphable_type` =
    `canonicalMorphType(tagModelMap[modelType])`; an entry without a title
    is skipped. When `tagModelMap` has no entry for `modelType`, answer an
    error (PHP stores null there and the not-null column rejects the row —
    see the deviations below).
  - `RemoveTags(ctx, ids []int64) (int64, error)` — deletes by id, returns
    the affected count.
  - `UniqueTitles(ctx) ([]string, error)` — distinct titles.
  - `UniqueTagsFromActiveCourses(ctx) ([]string, error)` — reads
    `contracts.Use[contracts.Courses]`, takes `PublishedIDs`, then the
    distinct titles of tags with `morphable_type = "course"` (the alias
    constant from `morph.go`) and `morphable_id` in those ids. A missing
    provider answers the `*contracts.MissingError`.
  - `ListTags(ctx, title *string, skip, limit int) ([]Tag, error)` — the
    index query: equality on `title` when set, `Offset(skip)` and `Limit(limit)`
    when positive, ordered by `id asc`.
  - `TagEntry` — `struct { Title *string `json:"title"` }`, the shape of one
    `tags` entry; task 100103's input struct reuses it.
- `api-go/tags/config.go` — the `tag_model_map` resolution: the
  `ULAMS_TAGS_TAG_MODEL_MAP` environment variable holds a JSON object mapping
  `model_type` to the value PHP's `ulams_tags.tag_model_map` would hold (a
  class name or an alias); the default is empty, the PHP default. Read it per
  call so tests can set it with `t.Setenv`.
- `api-go/tags/package.go` — `Register` also provides the `Tags` contract:
  `contracts.Provide[contracts.Tags](app, tagsService{})` (name the
  interface explicitly).
- `api-go/tags/service_test.go` — the tests below.

## Tests (service_test.go)

Call the service directly with the test client's context inside
`tenancy.Run` (the skill, section 4). Install a fake courses package with
`laraveltest.OptionFunc` (the `port/CONTRACTS.md` pattern) for
`UniqueTagsFromActiveCourses`:

- `InsertTags` stores the canonical morph value: with
  `ULAMS_TAGS_TAG_MODEL_MAP={"course":"Ulams\\Courses\\Models\\Course"}` the
  row carries `morphable_type = "course"`; an unmapped value stores as-is;
  an entry without a title is skipped; an unknown `model_type` answers an
  error.
- `RemoveTags` deletes the given ids and returns the count; unknown ids
  delete nothing.
- `UniqueTitles` returns each distinct title once.
- `UniqueTagsFromActiveCourses` returns the titles of the tags on the
  published course ids only (the fake answers `[]int64{1}`); with no
  `Courses` provider it answers the missing-provider error.
- `ListTags` filters by title equality, orders by id and honours skip/limit.

## Deviations to record (append to port/packages/tags/deviations.md)

- `TagDto` has no Go counterpart: the handler passes the validated fields to
  the service functions directly.
- `TagRepositoryContract`/`TagServiceContract` have no Go counterparts: the
  service functions are the package's surface; the cross-package surface is
  the `contracts.Tags` interface.
- `ulams_tags.tag_model_map` comes from the `ULAMS_TAGS_TAG_MODEL_MAP`
  environment variable (JSON) instead of the publishable config file or the
  settings package's config table; the default is empty, the PHP default.
  The settings package port will layer its database values over it.
- With an unconfigured map PHP stores null in the not-null `morphable_type`
  column and the row is rejected (the controller answers 404); the Go
  service answers its own error before the insert, so the handler answers
  404 with a clearer message. The status code matches; the message differs.