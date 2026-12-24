needs: 101329
gate: port/gates/go.sh auth
mode: yolo
commit: feat(auth): port the user group read handlers
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the `auth` package's user group read handlers. Read
`port/LARAVEL-GO-NOTES.md` §3 and §12 first.

## Routes (from the inventory)

- GET `api/admin/user-groups` — UserGroupsController@listGroups, auth:api,
  GroupPolicy@viewAny. Lists groups with filters and pagination.
- GET `api/admin/user-groups/tree` — UserGroupsController@listGroupsTree,
  auth:api, GroupPolicy@viewAny. The group tree.
- GET `api/admin/user-groups/users` — UserGroupsController@listWithUsers,
  auth:api, GroupPolicy@viewAny. Groups with their users.
- GET `api/admin/user-groups/{id}` — UserGroupsController@getGroup, auth:api,
  GroupPolicy@view. Reads one group.

## PHP to read (line counts verified with `wc -l`)

- Http/Controllers/Admin/UserGroupsController.php (97) — read only the
  listGroups, listGroupsTree, listWithUsers and getGroup method ranges.
- Http/Requests/Admin/UserGroupListRequest.php (24), UserGroupGetRequest.php
  (11)
- Http/Resources/UserGroupResource.php (35), UserGroupDetailedResource.php
  (37), UserGroupTreeResource.php (31)
- Http/Controllers/Admin/Swagger/UserGroupsSwagger.php (388) — read only the
  four operations.

About 680 lines in total. The group service, repository and GroupTree are task
101304; the policies are task 101309.

## JSON shapes

UserGroupResource / UserGroupDetailedResource / UserGroupTreeResource: the
group's id, name, registerable, parent_id, the breadcrumbs (the
getNameWithBreadcrumbsAttribute), the children, the members. Match the PHP
field names.

## What to build

- `api-go/auth/handlers_user_groups_read.go`: the four handlers as
  `func(r *web.Request) *web.Response`; the input structs with `Rules()`; the
  policy checks; the list uses the core pagination (compat.Paginated); the
  tree uses GroupTree; the responses through the compat envelopes. Register
  the routes in `api-go/auth/routes.go`.

## Go files to create or change

- api-go/auth/handlers_user_groups_read.go, api-go/auth/routes.go (append),
  api-go/auth/resources.go (append)
- port/packages/auth/deviations.md — append

## Tests

Go feature tests: list (the filters, the pagination), tree (the hierarchy),
listWithUsers (the groups with members), get (one group, the 404). Plus the
two-tenant isolation test — the groups of tenant a are invisible to tenant b.
The full 1:1 port of tests/API/Admin/UserGroupApiTest.php (550 lines, 17
methods) happens in task 101336.

## Deviations to record

- The group tree and the breadcrumbs.