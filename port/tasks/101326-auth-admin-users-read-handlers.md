needs: 101325
gate: port/gates/go.sh auth
mode: yolo
commit: feat(auth): port the admin user read and create handlers
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the `auth` package's admin user read and create handlers. Read
`port/LARAVEL-GO-NOTES.md` §3 and §12 first.

## Routes (from the inventory)

- GET `api/admin/users` — UserController@listUsers, auth:api,
  UserPolicy@viewAny (`user_list` or `user_list_course-authored`). Lists users
  with filters and pagination.
- POST `api/admin/users` — UserController@createUser, auth:api,
  UserPolicy@create (`user_create`). Creates a user (fires the Illuminate
  Registered + AccountRegistered events).
- GET `api/admin/users/{id}` — UserController@getUser, auth:api,
  UserPolicy@view. Reads one user.

## PHP to read (line counts verified with `wc -l`)

- Http/Controllers/Admin/UserController.php (152) — read only the listUsers,
  createUser and getUser method ranges.
- Http/Requests/Admin/UsersListRequest.php (31), UserCreateRequest.php (55),
  UserGetRequest.php (21)
- Dtos/Admin/UserAssignableDto.php (27)
- Http/Resources/UserFullResource.php (54), UserCollection.php (11),
  UserFullCollection.php (23)
- Http/Controllers/Admin/Swagger/UserSwagger.php (366) — read only the three
  operations.

About 740 lines in total. The user service and repository are tasks 101303 and
101302; the policies are task 101309.

## JSON shapes

UserFullResource / UserCollection / UserFullCollection: the user's full fields
(id, names, email, avatar_url, the interests, the model-fields, the roles, the
settings, the groups, the onboarding status, the timestamps). Match the PHP
field names.

## What to build

- `api-go/auth/handlers_admin_users_read.go`: the three handlers as
  `func(r *web.Request) *web.Response`; the input structs with `Rules()`; the
  policy checks; the list uses the core pagination (compat.Paginated); the
  responses through the compat envelopes (create answers the 201). Register
  the routes in `api-go/auth/routes.go`.

## Go files to create or change

- api-go/auth/handlers_admin_users_read.go, api-go/auth/routes.go (append),
  api-go/auth/resources.go (append)
- port/packages/auth/deviations.md — append

## Tests

Go feature tests: list (the filters, the pagination, the permission), create
(the user, the roles, the validation), get (one user, the 404). Plus the
two-tenant isolation test — the users of tenant a are invisible to tenant b.
The full 1:1 port of tests/API/Admin/UserApiTest.php (1374 lines, 37 methods)
happens in task 101335.

## Deviations to record

- The model-fields and interests via contracts (the tests fake them).
- The `user_list_course-authored` permission variant.