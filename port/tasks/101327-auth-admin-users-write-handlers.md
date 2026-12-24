needs: 101326
gate: port/gates/go.sh auth
mode: yolo
commit: feat(auth): port the admin user update and delete handlers
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the `auth` package's admin user update and delete handlers. Read
`port/LARAVEL-GO-NOTES.md` §3 and §12 first.

## Routes (from the inventory)

- PATCH `api/admin/users/{id}` — UserController@partialUpdateUser, auth:api,
  UserPolicy@update. Partial update.
- PUT `api/admin/users/{id}` — UserController@updateUser, auth:api,
  UserPolicy@update. Full update.
- DELETE `api/admin/users/{id}` — UserController@deleteUser, auth:api,
  UserPolicy@delete. Soft-deletes the user (the AccountDeleted event).

## PHP to read (line counts verified with `wc -l`)

- Http/Controllers/Admin/UserController.php (152) — read only the
  partialUpdateUser, updateUser and deleteUser method ranges.
- Http/Requests/Admin/UserUpdateRequest.php (58), UserDeleteRequest.php (11)
- Dtos/Admin/UserUpdateDto.php (67), Admin/UserUpdateKeysDto.php (62)

About 300 lines in total. The user service is task 101303; the policies are
task 101309; the listeners (AccountDeleted) are task 101311.

## What to build

- `api-go/auth/handlers_admin_users_write.go`: the three handlers as
  `func(r *web.Request) *web.Response`; the input structs with `Rules()`; the
  policy checks; the responses through the compat envelopes. Register the
  routes in `api-go/auth/routes.go`.

## Go files to create or change

- api-go/auth/handlers_admin_users_write.go, api-go/auth/routes.go (append)
- port/packages/auth/deviations.md — append

## Tests

Go feature tests: partial update (the keys change), full update (the fields
change, the email change fires AccountConfirmed when auto-verified), delete
(the soft delete, the events fire). Plus the two-tenant isolation test — the
users of tenant a are invisible to tenant b. The full 1:1 port of
tests/API/Admin/UserApiTest.php happens in task 101335.

## Deviations to record

- The partial vs full update semantics (the UserUpdateKeysDto).