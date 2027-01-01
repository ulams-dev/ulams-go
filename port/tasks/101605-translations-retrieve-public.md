needs: 101604
gate: port/gates/go.sh translations
mode: yolo
commit: feat(translations): port the retrieve translation and public list endpoints
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the last two translation endpoints: the admin retrieve (translate) and
the public read-only list. The admin list, show, create, update and delete
are tasks 101603 and 101604.

## Routes this task adds

| Method | Path | Handler | Middleware | Permission |
| --- | --- | --- | --- | --- |
| POST | `api/admin/translations/retrieve` | `Translate` | `passport.Auth` | none (the PHP `RetrieveTranslationRequest::authorize()` defaults to true) |
| GET | `api/translations` | `PublicIndex` | none (public) | none (`PublicListLanguageLineRequest::authorize()` returns true) |

The retrieve route sits in the admin group, so it requires a bearer token but
carries no permission check. The public route has no middleware at all; the
global `Identify` middleware still resolves the tenant from the host.

## JSON shapes

- Retrieve: `{"success": true, "data": [{key, value}], "message": "Retrieve
  translation successfully"}` — `compat.OK(translations, "Retrieve translation successfully")`.
  Each item is the `RetrieveTranslationResource` shape `{key, value}`. The
  request body is `{key: string, replace?: object}`.
- Public list, paginated (`per_page > 0`, default 15): the
  `sendResponseWithMeta` envelope `{"success": true, "data": [...], "meta":
  {...}, "message": "Language lines retrieved successfully"}` —
  `compat.Paginated(r, paginator, "Language lines retrieved successfully")`.
  Each item is the `LanguageLineResource` shape `{id, group, key, text}` —
  note: no `public` and no timestamps, unlike the admin resource.
- Public list, whole collection (`per_page <= 0`): `{"success": true,
  "message": ..., "data": [...]}` — `compat.OK(lines, "Language lines retrieved successfully")`.

The public list query params: `order_by`, `order`, `page`, `per_page`,
`group[]`, `key[]`. The criteria always force `public = true`
(`EqualCriterion('public', true)`), so a `public` query param cannot widen
the list; `group` and `key` become `whereIn` filters when present.

## PHP to read (line counts verified with `wc -l`)

- `api/packages/translations/src/Http/Controllers/TranslationApiController.php` (33)
- `api/packages/translations/src/Http/Requests/RetrieveTranslationRequest.php` (43)
- `api/packages/translations/src/Http/Requests/PublicListLanguageLineRequest.php` (30)
- `api/packages/translations/src/Http/Resources/LanguageLineResource.php` (18)
- `api/packages/translations/src/Http/Resources/RetrieveTranslationResource.php` (15)

About 139 lines in total.

## Go files to create or change

- `api-go/translations/handlers.go` — the `Translate` and `PublicIndex`
  handlers and their input structs. `Translate` validates `{key: required
  string, replace: sometimes object}`, calls the `Retrieve` service (task
  101602) and answers `compat.OK`. `PublicIndex` reads the order
  (`compat.Order`), `per_page` (`compat.PerPage`, default 15) and the `group`
  / `key` array filters, calls the `PublicList` service, then answers
  `compat.Paginated` when `per_page > 0` and `compat.OK` with the whole
  collection when `per_page <= 0`.
- `api-go/translations/routes.go` — add the two routes (below).
- `api-go/translations/handlers_test.go` — the tests below.
- `api-go/translations/isolation_test.go` — extend the isolation test.

## Routes

Add the retrieve route to the `admin` router (no permission middleware, the
group's `passport.Auth` is enough):

```go
admin.Post("/retrieve", Translate)
```

Register the public route on the bare API router (no `passport.Auth`):

```go
route.Prefix("/translations").Get("", PublicIndex)
```

The API group carries the `/api` prefix, so these answer
`/api/admin/translations/retrieve` and `/api/translations`. Register the
literal `/retrieve` so it is not shadowed by a member route.

## Tests

Port the PHPUnit tests below into Go feature tests (the skill §4):

- `api/packages/translations/tests/Api/RetrieveTranslationApiTest.php` (53, 3
  methods) — unauthorized (401 without a token); retrieve by full key
  (`translation::permissions.translation_list` resolves to one `{key, value}`
  whose value is the file translation); retrieve by partial key
  (`translation::permissions` returns one `{key, value}` per permission
  leaf).
- `api/packages/translations/tests/Api/LanguageLinePublicListApiTest.php`
  (126, 7 methods) — the public list returns only public lines; an empty list
  when there are none; a `public` query param cannot widen the list; filter by
  group; filter by key; filter by multiple keys; filter by key only.

Extend the two-tenant isolation test (`isolation_test.go`): a public line
stored on tenant a is invisible to tenant b — b's public list does not carry
it. The retrieve endpoint reads the tenant's translations, so a key resolved
on tenant a is not found on tenant b.

## Deviations to record (append to port/packages/translations/deviations.md)

- The `LanguageLineResource` (public) has no Go resource layer; the handler
  shapes the public item `{id, group, key, text}` (the model's json tags
  carry `public` and the timestamps, so the handler or a small response struct
  drops them for the public list). Record how the public item is shaped.
- The retrieve endpoint resolves keys through the `Retrieve` resolver (task
  101602), which merges database and file translations; the namespace prefix
  (`translation::`) is stripped for the lookup and the original key is echoed.
- The Swagger annotation interfaces (`TranslationApiSwagger`, 90 lines) have
  no OpenAPI layer in the port; record their operationIds under "Not yet
  ported".