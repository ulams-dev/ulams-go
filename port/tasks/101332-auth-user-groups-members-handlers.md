needs: 101331
gate: port/gates/go.sh auth
mode: yolo
commit: feat(auth): port the user group member handlers
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the `auth` package's user group member handlers. Read
`port/LARAVEL-GO-NOTES.md` §3 and §12 first.

## Routes (from the inventory)

- POST `api/admin/user-groups/{id}/members/` — UserGroupsController@addMember,
  auth:api, GroupPolicy@addMember.
- DELETE `api/admin/user-groups/{id}/members/{user_id}` —
  UserGroupsController@removeMember, auth:api, GroupPolicy@removeMember.

## PHP to read (line counts verified with `wc -l`)

- Http/Controllers/Admin/UserGroupsController.php (97) — read only the
  addMember and removeMember method ranges.
- Http/Requests/Admin/UserGroupMemberAddRequest.php (28),
  UserGroupMemberRemoveRequest.php (34)

About 190 lines in total. The group service (addMember/removeMember, the
events) is task 101304; the policies are task 101309.

## What to build

- `api-go/auth/handlers_user_groups_members.go`: the two handlers as
  `func(r *web.Request) *web.Response`; the input structs with `Rules()`; the
  policy checks; the responses through the compat envelopes (the member
  collection). Register the routes in `api-go/auth/routes.go` (note the
  trailing slash on the add route).

## Go files to create or change

- api-go/auth/handlers_user_groups_members.go, api-go/auth/routes.go (append)
- port/packages/auth/deviations.md — append

## Tests

Go feature tests: addMember (the user joins, the UserAddedToGroup event
fires), removeMember (the user leaves, the UserRemovedFromGroup event fires).
Plus the two-tenant isolation test — the members of tenant a's groups are
invisible to tenant b. The full 1:1 port of tests/API/Admin/UserGroupApiTest.php
happens in task 101336.

## Deviations to record

- The trailing slash on the add-member route.