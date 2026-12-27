needs: 101418
gate: port/gates/go.sh identity
mode: yolo
commit: feat(identity): port the SCIM groups handlers — index, search, show, store
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the first four of the `identity` package's SCIM groups handlers. Read
`port/LARAVEL-GO-NOTES.md` §3 (handlers) first.

## Routes (from the inventory; same paths, verbs, middleware)

SCIM group, middleware `ScimAuthenticate`, `auth:api`:

- GET `api/scim/v2/Groups` — ScimGroupsController@index. The list with
  filtering, pagination and attributes/excludedAttributes.
- POST `api/scim/v2/Groups/.search` — ScimGroupsController@search. The POST
  search variant.
- GET `api/scim/v2/Groups/{id}` — ScimGroupsController@show. One group, with
  the conditional-get (If-None-Match / ETag).
- POST `api/scim/v2/Groups` — ScimGroupsController@store. Creates a group.

## PHP to read (line counts verified with `wc -l`)

- src/Http/Controllers/Scim/ScimGroupsController.php (158) — read the index,
  search, show and store actions.

About 158 lines (the whole controller; this task ports four of its seven
actions). The provisioners are task 101409; the controller base is task 101415.

## JSON shapes

- The SCIM group representation (RFC 7643): schemas URNs, id, displayName,
  members. The list response is a ListResponse. Match the PHP field names
  exactly (read the controller and the mappers).

## What to build

- api-go/identity/handlers_scim_groups.go: the four handlers as
  `func(r *web.Request) *web.Response`, returning the SCIM documents as
  `application/scim+json` through the SCIM controller base; the filter and
  pagination through the filter parser/compiler and the controller base.
  Register the routes in api-go/identity/routes.go with the ScimAuthenticate
  and auth:api middleware.

## Tests

Go feature tests (package identity_test) covering the main behaviour: creating
a group (the display name uniqueness, the members), listing with filtering and
pagination, showing one with the conditional-get, and the search. Plus the
two-tenant isolation test — a group provisioned in tenant a is invisible to
tenant b. The full 1:1 port of tests/Feature/ScimGroupsTest.php happens in
task 101428; this task covers these routes' main behaviour.

## Deviations to record

- The SCIM responses use `application/scim+json`, not the compat envelope.