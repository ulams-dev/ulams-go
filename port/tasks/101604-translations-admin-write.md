needs: 101603
gate: port/gates/go.sh translations
mode: yolo
commit: feat(translations): port the admin translation create, update and delete endpoints
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the three remaining admin translation write endpoints: create, update
and delete. The list and show are task 101603; the retrieve and public
endpoints are task 101605.

## Routes this task adds

| Method | Path | Handler | Middleware | Permission |
| --- | --- | --- | --- | --- |
| POST | `api/admin/translations` | `Store` | `passport.Auth` | `translation_create` |
| PUT | `api/admin/translations/{id}` | `Update` | `passport.Auth` | `translation_update` |
| DELETE | `api/admin/translations/{id}` | `Destroy` | `passport.Auth` | `translation_delete` |

The update route is `PUT` (the PHP `Route::put('{id}', ...)`), not PATCH.

## JSON shapes

- Store: the created model answers the 201 the PHP `sendResponseForResource`
  uses for a `wasRecentlyCreated` model:
  `{"success": true, "message": "Language line saved successfully", "data": {id, group, key, text, public, created_at, updated_at}}`
  — `compat.OK(line, "Language line saved successfully").WithStatus(compat.StatusCreated)`.
- Update: `{"success": true, "message": "Language line updated successfully",
  "data": {...}}` — `compat.OK(line, "Language line updated successfully")`.
- Delete, success: `{"success": true, "message": "Language line deleted
  successfully"}` with no `data` key — `compat.OK(nil, "Language line deleted successfully")`.
- Delete, failure (the service deleted nothing): `{"success": false,
  "message": "Error while deleting a language line"}` with 404 —
  `compat.Error(404, "Error while deleting a language line", nil)`.

The request body for create and update: `{group: string, key: string,
text: {locale: string}, public?: boolean}`.

## Validation (the PHP FormRequests)

- `CreateLanguageLineRequest` (26): `group` required string max 255; `key`
  required string max 255 **unique within the group**
  (`unique:language_lines,key,NULL,id,group,<group>`); `text` required array
  min 1; `text.*` required string max 255; `public` boolean.
- `UpdateLanguageLineRequest` (48): the same fields but `sometimes`, and the
  `key` uniqueness excludes the current row
  (`unique:language_lines,key,<id>,id,group,<group>`).
- `DeleteLanguageLineRequest` (25): no rules; `authorize()` is the policy
  `delete` check (the permission middleware carries it).

The "unique within the group" rule is a custom check: the input struct's
`Rules()` (or a handler pre-check) must reject a `key` already used by another
`language_lines` row with the same `group` (excluding the row being updated).
Follow the validation-and-input skill for how a custom uniqueness check is
expressed in Laravel for Go.

## PHP to read (line counts verified with `wc -l`)

- `api/packages/translations/src/Http/Controllers/TranslationAdminApiController.php` (93 — the `store`, `update` and `delete` methods)
- `api/packages/translations/src/Http/Requests/CreateLanguageLineRequest.php` (26)
- `api/packages/translations/src/Http/Requests/UpdateLanguageLineRequest.php` (48)
- `api/packages/translations/src/Http/Requests/DeleteLanguageLineRequest.php` (25)

About 192 lines in total.

## Go files to create or change

- `api-go/translations/handlers.go` — the `Store`, `Update` and `Destroy`
  handlers and their input structs (`CreateLanguageLine`,
  `UpdateLanguageLine`), each with a `Rules()` method. `Store` validates,
  calls the `Create` service and answers the 201. `Update` validates, loads
  the row with `model.FromRoute[LanguageLine](r)`, calls the `Update` service
  and answers `compat.OK`. `Destroy` loads the row, calls the `Delete`
  service and answers `compat.OK(nil, ...)` or the 404 `compat.Error`.
- `api-go/translations/routes.go` — add the three routes (below).
- `api-go/translations/handlers_test.go` — the tests below.
- `api-go/translations/isolation_test.go` — extend the isolation test.

## Routes

Add to the `admin` router in `routes.go` (task 101603 created it):

```go
admin.Post("", Store).Middleware(permissions.Require(PermissionCreate))
admin.Put("/{id}", Update).Middleware(permissions.Require(PermissionUpdate))
admin.Delete("/{id}", Destroy).Middleware(permissions.Require(PermissionDelete))
```

## Tests

Port the PHPUnit tests below into Go feature tests (the skill §4):

- `api/packages/translations/tests/Api/LanguageLineCreateApiTest.php` (67, 4
  methods) — unauthorized; required validation (422); group+key uniqueness
  (a duplicate `key` in the same `group` is rejected, the same `key` in a
  different `group` is accepted); successful create (201).
- `api/packages/translations/tests/Api/LanguageLineUpdateApiTest.php` (54, 2
  methods) — unauthorized; successful update.
- `api/packages/translations/tests/Api/LanguageLineDeleteApiTest.php` (59, 3
  methods) — unauthorized; successful delete; not-found (404).

Extend the two-tenant isolation test (`isolation_test.go`): a line created on
tenant a is invisible to tenant b — b's list does not carry it and updating or
deleting a's line id on b's host answers 404.

## Deviations to record (append to port/packages/translations/deviations.md)

- The PHP `UpdateLanguageLineRequest::authorize()` /
  `DeleteLanguageLineRequest::authorize()` run `findOrFail` before the Gate
  check, so a user without the permission asking for a missing id gets a 404;
  `permissions.Require` answers 403 first (the skill's accepted resolution).
- The delete failure path: the PHP service `delete` returns the repository
  result; the Go `Delete` service returns whether a row was deleted and the
  handler answers the 404 `compat.Error` when it is false.