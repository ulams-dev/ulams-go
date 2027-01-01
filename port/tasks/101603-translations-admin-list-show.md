needs: 101602
gate: port/gates/go.sh translations
mode: yolo
commit: feat(translations): port the admin translation list and show endpoints
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the first two admin translation endpoints: the list and the show. This
task also wires the package's route registration and maps the PHP policy to
the permissions middleware. The remaining admin endpoints (create, update,
delete) are task 101604; the retrieve and public endpoints are task 101605.

## Routes this task adds

| Method | Path | Handler | Middleware | Permission |
| --- | --- | --- | --- | --- |
| GET | `api/admin/translations` | `Index` | `passport.Auth` | `translation_list` OR `translation_list_readonly` |
| GET | `api/admin/translations/{id}` | `Show` | `passport.Auth` | `translation_read` |

The PHP policy `LanguageLinePolicy@list` allows `translation_list` or
`translation_list_readonly`; map it to `permissions.RequireAny(...)`. The
`@read` check is `translation_read`; map it to `permissions.Require(...)`.

## JSON shapes

- List, paginated (`per_page > 0`): the `sendResponseWithMeta` envelope
  `{"success": true, "data": [...], "meta": {...}, "message": "Language lines retrieved successfully"}`
  — `compat.Paginated(r, paginator, "Language lines retrieved successfully")`.
  Each item is the `LanguageLineAdminResource` shape:
  `{id, group, key, text, public, created_at, updated_at}`.
- List, whole collection (`per_page <= 0`): `{"success": true, "message": ...,
  "data": [...]}` — `compat.OK(lines, "Language lines retrieved successfully")`.
- Show: `{"success": true, "message": "", "data": {id, group, key, text,
  public, created_at, updated_at}}` — `compat.OK(line, "")` (the PHP show
  passes no message).

The `text` field is the JSON object `{locale: translation}`. The message
strings are the literal English keys; `compat.T` returns a key no language
file holds, so a literal string is equivalent.

## PHP to read (line counts verified with `wc -l`)

- `api/packages/translations/src/Http/Controllers/TranslationAdminApiController.php` (93 — the `index` and `show` methods; the rest are later tasks)
- `api/packages/translations/src/Http/Requests/ListLanguageLineRequest.php` (20)
- `api/packages/translations/src/Http/Requests/ReadLanguageLineRequest.php` (25)
- `api/packages/translations/src/Http/Resources/LanguageLineAdminResource.php` (21)
- `api/packages/translations/src/Policies/LanguageLinePolicy.php` (39)
- `api/packages/translations/src/Providers/AuthServiceProvider.php` (19)
- `api/packages/translations/src/routes.php` (18)
- `api/packages/translations/src/UlamsTranslationsServiceProvider.php` (66)
- `api/packages/core/src/Http/Controllers/UlamsBaseController.php` (79 — the `sendResponse*` envelopes, lines 21–79)

About 380 lines in total.

## Go files to create or change

- `api-go/translations/handlers.go` — the `Index` and `Show` handlers and
  their input structs. `Index` reads the search query params (`group`, `key`,
  `public`), the order (`order_by`, `order` via `compat.Order`) and
  `per_page` (`compat.PerPage`, default 15); it calls the `List` service,
  then answers `compat.Paginated` when `per_page > 0` and `compat.OK` with
  the whole collection when `per_page <= 0`. `Show` loads the row with
  `model.FromRoute[LanguageLine](r)` (404 when missing) and answers
  `compat.OK(line, "")`.
- `api-go/translations/routes.go` — the route registration (below).
- `api-go/translations/package.go` — add `app.API(routes)` to `Register`
  (keep it idempotent).
- `api-go/translations/handlers_test.go` — the tests below.
- `api-go/translations/helpers_test.go` — copy the setup helpers from
  `api-go/example/helpers_test.go`.
- `api-go/translations/isolation_test.go` — the two-tenant isolation test.

## Routes

Register the way `api-go/bookmarksnotes/routes.go` does; the tenant is
already resolved by the global `Identify` middleware, so the routes only add
`passport.Auth` and the permission check:

```go
admin := route.Prefix("/admin/translations").Middleware(passport.Auth)
admin.Get("", Index).Middleware(permissions.RequireAny(PermissionList, PermissionListReadonly))
admin.Get("/{id}", Show).Middleware(permissions.Require(PermissionRead))
```

The API group carries the `/api` prefix, so these answer
`/api/admin/translations` and `/api/admin/translations/{id}`. Use the six
permission-name constants defined in `package.go` (task 101601).

## Policy and provider registration (the decision of this task)

The PHP `LanguageLinePolicy` + `AuthServiceProvider` map each Gate ability to
a permission; the Go port expresses them as `permissions.Require` /
`RequireAny` middleware on the routes (the skill's policy mapping). There is
no separate policy registration in Go. The `UlamsTranslationsServiceProvider`
boot work (push `AcceptLanguage`, load routes, load migrations, load
translations, merge config, register the command) is the package's `Register`
plus what the shared packages already do: `AcceptLanguage` is already a
global compat middleware (do not re-port it), migrations and seeders are
registered in task 101601, and the config and command are task 101606.

## Tests

Port the PHPUnit tests below into Go feature tests (the skill §4), copying
the helpers from `api-go/example/helpers_test.go`:

- `api/packages/translations/tests/TestCase.php` (72) — the shared base; its
  setup (seed permissions, register providers) is covered by the test helpers
  and the `translations:permissions` seeder, not ported as a test.
- `api/packages/translations/tests/Api/LanguageLineListApiTest.php` (146, 7
  methods) — unauthorized; list; readonly list (a user holding only
  `translation_list_readonly` reaches the list); list all (`per_page <= 0`);
  filter by group/key; filter by public; order by public.
- `api/packages/translations/tests/Api/LanguageLineShowApiTest.php` (47, 2
  methods) — unauthorized; successful show.
- `api/packages/translations/tests/Middleware/AcceptLanguageTest.php` (29) —
  already ported in compat (`compat/lang_test.go`); do not re-port, record it
  as a deviation.

Plus the two-tenant isolation test (`isolation_test.go`): a language line
stored on tenant a is invisible to tenant b — the list is empty on b and the
line's id answers 404 on b's host.

## Deviations to record (append to port/packages/translations/deviations.md)

- `AcceptLanguage` and its test live in the compat package, not here.
- The PHP `ReadLanguageLineRequest::authorize()` runs `findOrFail` before the
  Gate check, so a user without `translation_read` asking for a missing id
  gets a 404; `permissions.Require` answers 403 first, so the Go port answers
  403 for that case (the skill's accepted resolution).
- The `LanguageLineAdminResource` has no Go resource layer; the model's json
  tags are the response (the skill's resource mapping).
- The Swagger annotation interfaces
  (`TranslationAdminApiSwagger`, 329 lines) have no OpenAPI layer in the
  port; record their operationIds under "Not yet ported".