needs: 101303
gate: port/gates/go.sh auth
mode: yolo
commit: feat(auth): port the user group service, repository, criteria and the group tree
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the `auth` package's user-group layer: the UserGroupService, the
UserGroupRepository, the group criteria and DTOs, and the GroupTree helper.
Read `port/LARAVEL-GO-NOTES.md` §4 (queries, relations, pagination) first. The
inventory's "Services" and "Support classes" sections describe the behaviour.

## PHP to read (line counts verified with `wc -l`)

- Services/UserGroupService.php (144), Services/Contracts/UserGroupServiceContract.php (57)
- Repositories/UserGroupRepository.php (38), Repositories/Contracts/UserGroupRepositoryContract.php (12)
- Repositories/Criteria/UserGroupSearchCriterion.php (70), UserGroupRootCriterion.php (19)
- Dtos/UserGroupDto.php (54), UserGroupFilterCriteriaDto.php (49)
- Support/GroupTree.php (63)
- Models/Group.php (116) — already ported in task 101301; re-read only the
  relations and the breadcrumb helper if you need them.

About 460 lines in total.

## What to build

- `api-go/auth/group_service.go`: UserGroupService — create/update/delete
  (group CRUD via the repository), addMember/removeMember (attach/detach, fire
  UserAddedToGroup/UserRemovedFromGroup — the event structs exist from task
  101303), addMembers/removeMembers (bulk, one event per affected user),
  addMemberToMultipleGroups/registerMemberToMultipleGroups,
  addMemberIfGroupIsRegisterable, searchAndPaginate (criteria),
  getRegisterableGroups. Every function takes context.Context.
- `api-go/auth/group_repository.go`: UserGroupRepository over
  `core.BaseRepository[auth.Group]` — model(), getFieldsSearchable(), orderBy.
- `api-go/auth/dtos.go` (append): UserGroupDto, UserGroupFilterCriteriaDto.
- `api-go/auth/criteria.go` (append): UserGroupSearchCriterion,
  UserGroupRootCriterion over the core Criterion interface.
- `api-go/auth/group_tree.go`: GroupTree — BFS descendants of groups via
  groups.parent_id, MAX_DEPTH 10, cycle-safe, one query per level (the
  inventory's description). The course-variants package will need it through a
  contract; note that here (its planner adds the interface).

## Go files to create or change

- api-go/auth/group_service.go, api-go/auth/group_repository.go
- api-go/auth/dtos.go, api-go/auth/criteria.go (append)
- api-go/auth/group_tree.go
- port/packages/auth/deviations.md — append

## Tests

Go tests (package auth_test), direct service calls: group CRUD; add/remove a
member fires the event and attaches/detaches the pivot; the bulk variants;
addMemberIfGroupIsRegisterable only when registerable; searchAndPaginate with
the criteria; getRegisterableGroups. GroupTree: descendants, a cycle, the
depth cap (port tests/Support/GroupTreeTest.php — 77 lines, 4 methods — here
since GroupTree lands in this task). The two-tenant check — a group of tenant
a is invisible to tenant b.

## Deviations to record

- The GroupTree is provided for the course-variants package through a contract
  its planner adds (note only; no interface yet).
- Any difference between the Go core BaseRepository pagination and the PHP.