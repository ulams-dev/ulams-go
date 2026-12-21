needs: 100102
gate: port/gates/go.sh tags
mode: yolo
commit: feat(tags): port the tags handlers and routes
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the HTTP layer of the `tags` package: the six endpoints of
`TagsAPIController`, their validation, the permission checks the policies
carry and the routes.

## PHP to read (line counts verified with `wc -l`)

- `api/packages/tags/src/Http/Controllers/TagsAPIController.php` (120)
- `api/packages/tags/src/Http/Request/TagInsertRequest.php` (33)
- `api/packages/tags/src/Http/Request/TagRemoveRequest.php` (31)
- `api/packages/tags/src/Policies/TagPolicy.php` (40)
- `api/packages/tags/src/AuthServiceProvider.php` (19)
- `api/packages/tags/src/routes.php` (20)
- `api/packages/tags/src/UlamsTagsServiceProvider.php` (60)
- `api/packages/tags/src/config.php` (4)

About 330 lines in total. `src/Http/Controllers/Swagger/TagsApiSwagger.php`
(248) is annotation-only and is not ported (see the deviations below).

## Routes (all six, same paths, verbs and guards)

| Method | Path | Guard | Permission |
| --- | --- | --- | --- |
| GET | `/api/tags` | none | none |
| GET | `/api/tags/unique` | none | none |
| POST | `/api/admin/tags` | `passport.Auth` | `tags_create` |
| DELETE | `/api/admin/tags` | `passport.Auth` | `tags_delete` |
| GET | `/api/admin/tags/unique` | `passport.Auth` | `tags_list` |
| GET | `/api/admin/tags/{tag}` | `passport.Auth` | `tags_list` |

Register on the API group (`app.API(routes)` in `Register`); the group
carries the `/api` prefix. Register `/api/admin/tags/unique` before
`/api/admin/tags/{tag}` so the static route is not shadowed by the parameter,
the way the PHP routes file orders them. The PHP `role` middleware alias is
registered but no tags route uses it; skip it.

## Endpoints and their answers

- **Index** `GET /api/tags` — public. Query parameters: `title` (equality
  filter — the only searchable field), `skip` and `limit` (offset/limit;
  non-numeric values are ignored). Ordered by `id asc`. Answers
  `compat.OK(tags, "Tags fetched successfully")`: `{"success": true,
  "message": "Tags fetched successfully", "data": [tag, ...]}`. Every other
  query parameter is ignored, the way PHP's `$request->except(['skip',
  'limit'])` plus the searchable-field filter ignores them.
- **Unique** `GET /api/tags/unique` — public. Answers
  `compat.OK(uniqueTags, "Tags unique fetched successfully")` where each item
  carries only `title`: `[{"title": "..."}]`. PHP's 404 branch for an empty
  result is unreachable (an empty Eloquent collection is truthy), so the
  endpoint always answers 200.
- **Create** `POST /api/admin/tags` — input `{model_type, model_id, tags}`;
  validation: `model_type` required string, `model_id` required integer,
  `tags` required array. Answers 200, not 201 — the PHP controller uses
  `sendResponse`, not `sendResponseForResource`:
  `compat.OK(createdTags, "Tag created successfully")`. A service error
  answers `compat.Error(404, err.Error(), nil)` — the PHP controller catches
  every exception and answers `sendError($error->getMessage())`, whose
  default code is 404.
- **Destroy** `DELETE /api/admin/tags` — input `{tags: [id, ...]}`,
  validation `tags` required array. When at least one row was deleted:
  `compat.OK([]tagResponse{}, "Tags deleted successfully")` (an empty array,
  not a missing `data` key). Otherwise `compat.Error(404, "Tag not found",
  nil)`.
- **UniqueAdmin** `GET /api/admin/tags/unique` — like Unique.
- **Show** `GET /api/admin/tags/{tag}` — `model.FromRoute[Tag](r, "tag")`
  answers the 404 when the row is missing (the PHP route binding throws
  first; the controller's `empty($tag)` branch is unreachable). Answers
  `compat.OK(tag, "Tag fetched successfully")`.

## The tag JSON shape

The PHP model casts `morphable_type` on serialization: the database holds the
morph alias, the API shows the class name (`morphClassOf` from task 100101).
The framework has no model casts, so the handlers answer a dedicated response
struct (the framework docs, "Serializing models"):

```go
type tagResponse struct {
	ID            int64     `json:"id"`
	Title         *string   `json:"title"`
	MorphableType string    `json:"morphable_type"`
	MorphableID   int64     `json:"morphable_id"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}
```

built from a `Tag` with `MorphableType: morphClassOf(tag.MorphableType)`.
The unique endpoints answer `[{"title": "..."}]` — a struct with only the
`title` field.

## Authorization

`TagPolicy` (create/list/delete → the Spatie permission check) and
`AuthServiceProvider` have no Go counterpart: the permission checks ride on
the routes as `permissions.Require("tags_create")`,
`permissions.Require("tags_delete")` and `permissions.Require("tags_list")`
(the skill, section 3). The middleware answers the 403
`{"error": "This action is unauthorized."}` a denied PHP policy answers. The
FormRequests' `authorize()` runs before their rules in PHP; the middleware
runs before the handler's validation in Go — the same order.

## Go files to create or change

- `api-go/tags/handlers.go` — the six handlers and their input structs
  (`TagInsert` with `Rules()`, `TagRemove` with `Rules()`), the
  `tagResponse` struct and the response shaping.
- `api-go/tags/routes.go` — the route registration (the table above).
- `api-go/tags/package.go` — `Register` also calls `app.API(routes)`.
- `api-go/tags/helpers_test.go`, `api-go/tags/tags_test.go`,
  `api-go/tags/isolation_test.go` — the tests below.

## Tests

Port `api/packages/tags/tests/API/TagsApiTest.php` (174 lines, 9 test
methods; `tests/TestCase.php`, 37 lines, carries no test methods) — the seven
that do not depend on the seeder (task 100104 ports the other two):

- `testTagsInsert` → an admin user holding `tags_create` creates a tag: 200,
  `data` holds one tag with the given title. Set
  `ULAMS_TAGS_TAG_MODEL_MAP={"test":"test"}` so the morph value resolves.
- `testTagsIndex` → `GET /api/tags` answers 200 (public, no token).
- `testTagShow` → create a tag, `GET /api/admin/tags/{id}` answers 200 with
  `data.id`.
- `testTagDestroy` → create two tags, delete them by id: 200.
- `testTagsUnique` → `GET /api/tags/unique` answers 200 with distinct titles.
- `testTagsUniqueAdmin` → the same on the admin route with `tags_list`.
- `testAdminRoutesRequireAuthentication` → all four admin routes answer 401
  without a token; the database keeps the pre-existing tag and gains no
  "guest" tag.

Plus, on top of the PHP suite:

- a validation test: `POST /api/admin/tags` without `model_type` answers 422
  with the `{"message": ..., "errors": {...}}` shape;
- a destroy test: deleting an unknown id answers 404
  `{"success": false, "message": "Tag not found"}`;
- a show test: an unknown id answers 404;
- the two-tenant isolation test for all six endpoints (the skill, section
  2.9): a tag stored on tenant a is invisible to tenant b — the lists are
  empty on b and the ids answer 404 there.

## Deviations to record (append to port/packages/tags/deviations.md)

- The Swagger annotations (`TagsApiSwagger.php`, operationIds `tags.get`,
  `tags.unique.get`, `admin.tags.post`, `admin.tags.delete`,
  `admin.tags.by-tag.get`, `admin.tags.unique.get`) have no Go counterpart:
  the port has no OpenAPI layer yet. The operationIds are recorded here for
  a future OpenAPI task.
- `TagPolicy` and `AuthServiceProvider` are replaced by the
  `permissions.Require` middleware on the routes.
- The provider's `AdministrableConfig::registerConfig('ulams_tags.morphable_classes')`
  is not ported: the settings package is not ported yet and nothing reads
  the key.
- The `role` middleware alias is not registered: no tags route uses it.
- A `tags` entry that is not a JSON object (e.g. `["str"]`) answers 422 in
  Go where PHP skips it; entries without a non-empty `title` are skipped in
  both.