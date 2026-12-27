needs: 101419
gate: port/gates/go.sh identity
mode: yolo
commit: feat(identity): port the SCIM groups handlers — replace, patch, destroy
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the remaining three of the `identity` package's SCIM groups handlers. Read
`port/LARAVEL-GO-NOTES.md` §3 (handlers) first.

## Routes (from the inventory; same paths, verbs, middleware)

SCIM group, middleware `ScimAuthenticate`, `auth:api`:

- PUT `api/scim/v2/Groups/{id}` — ScimGroupsController@replace. Full replace,
  with the If-Match conditional.
- PATCH `api/scim/v2/Groups/{id}` — ScimGroupsController@patch. RFC 7644 PATCH
  with the If-Match conditional.
- DELETE `api/scim/v2/Groups/{id}` — ScimGroupsController@destroy. Deletes the
  group, not the people.

## PHP to read (line counts verified with `wc -l`)

- src/Http/Controllers/Scim/ScimGroupsController.php (158) — read the replace,
  patch and destroy actions.

About 158 lines (the whole controller; this task ports three of its seven
actions). The provisioners and PATCH applier are tasks 101409 and 101408.

## JSON shapes

- The SCIM group representation (RFC 7643); the replace/patch return the
  updated group, the destroy returns a confirmation. Match the PHP field names
  exactly (read the controller and the mappers).

## What to build

- api-go/identity/handlers_scim_groups.go (append): the three handlers as
  `func(r *web.Request) *web.Response`; the If-Match conditional through the
  controller base; the PATCH through the PATCH applier; the destroy through the
  group provisioner (deletes the group, not the people; deprovision leaves
  groups). Register the routes in api-go/identity/routes.go with the
  ScimAuthenticate and auth:api middleware.

## Tests

Go feature tests (package identity_test) covering the main behaviour: the PUT
replace, the PATCH (the members add/remove in the Okta/Entra styles, the
failing patch), the If-Match mismatch, and the destroy (deletes the group, not
the people). Plus the two-tenant isolation test — a group patched or deleted in
tenant a does not touch tenant b. The full 1:1 port of
tests/Feature/ScimGroupsTest.php happens in task 101428; this task covers these
routes' main behaviour.

## Deviations to record

- The SCIM responses use `application/scim+json`, not the compat envelope.