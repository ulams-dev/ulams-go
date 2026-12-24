needs: 101330
gate: port/gates/go.sh auth
mode: yolo
commit: feat(auth): port the user group write handlers
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the `auth` package's user group write handlers. Read
`port/LARAVEL-GO-NOTES.md` §3 and §12 first.

## Routes (from the inventory)

- POST `api/admin/user-groups` — UserGroupsController@createGroup, auth:api,
  GroupPolicy@create.
- PUT `api/admin/user-groups/{id}` — UserGroupsController@updateGroup,
  auth:api, GroupPolicy@update.
- PATCH `api/admin/user-groups/{id}` — UserGroupsController@updateGroup,
  auth:api, GroupPolicy@update.
- DELETE `api/admin/user-groups/{id}` — UserGroupsController@deleteGroup,
  auth:api, GroupPolicy@delete.

## PHP to read (line counts verified with `wc -l`)

- Http/Controllers/Admin/UserGroupsController.php (97) — read only the
  createGroup, updateGroup and deleteGroup method ranges.
- Http/Requests/Admin/UserGroupCreateRequest.php (24), UserGroupUpdateRequest
  .php (23), UserGroupDeleteRequest.php (11)

About 180 lines in total. The group service is task 101304; the policies are
task 101309.

## What to build

- `api-go/auth/handlers_user_groups_write.go`: the handlers as
  `func(r *web.Request) *web.Response`; the input structs with `Rules()`; the
  policy checks; the responses through the compat envelopes (create answers
  the 201). Register the routes in `api-go/auth/routes.go` (PUT and PATCH map
  to the same updateGroup handler).

## Go files to create or change

- api-go/auth/handlers_user_groups_write.go, api-go/auth/routes.go (append)
- port/packages/auth/deviations.md — append

## Tests

Go feature tests: create (the group, the validation), update (PUT and PATCH),
delete (the soft delete). Plus the two-tenant isolation test — the groups of
tenant a are invisible to tenant b. The full 1:1 port of
tests/API/Admin/UserGroupApiTest.php happens in task 101336.

## Deviations to record

- The PUT/PATCH mapping to one handler.