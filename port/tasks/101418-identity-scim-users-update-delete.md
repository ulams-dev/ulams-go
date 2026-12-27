needs: 101417
gate: port/gates/go.sh identity
mode: yolo
commit: feat(identity): port the SCIM users handlers — replace, patch, destroy
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the remaining three of the `identity` package's SCIM users handlers. Read
`port/LARAVEL-GO-NOTES.md` §3 (handlers) first.

## Routes (from the inventory; same paths, verbs, middleware)

SCIM group, middleware `ScimAuthenticate`, `auth:api`:

- PUT `api/scim/v2/Users/{id}` — ScimUsersController@replace. Full replace,
  with the If-Match conditional.
- PATCH `api/scim/v2/Users/{id}` — ScimUsersController@patch. RFC 7644 PATCH
  with the If-Match conditional.
- DELETE `api/scim/v2/Users/{id}` — ScimUsersController@destroy. Deactivates or
  anonymises per config.

## PHP to read (line counts verified with `wc -l`)

- src/Http/Controllers/Scim/ScimUsersController.php (161) — read the replace,
  patch and destroy actions.

About 161 lines (the whole controller; this task ports three of its seven
actions). The provisioners and PATCH applier are tasks 101409 and 101408.

## JSON shapes

- The SCIM user representation (RFC 7643); the replace/patch return the updated
  user, the destroy returns a confirmation. Match the PHP field names exactly
  (read the controller and the mappers).

## What to build

- api-go/identity/handlers_scim_users.go (append): the three handlers as
  `func(r *web.Request) *web.Response`; the If-Match conditional through the
  controller base; the PATCH through the PATCH applier; the destroy through the
  provisioner (deactivate or anonymise per `scim.delete_behaviour`). Register
  the routes in api-go/identity/routes.go with the ScimAuthenticate and
  auth:api middleware.

## Tests

Go feature tests (package identity_test) covering the main behaviour: the PUT
replace, the PATCH (the Entra quirks, the pathless remove, the sub-attribute
and value paths), the If-Match mismatch, and the destroy (deactivation revokes
sessions/tokens, the anonymise behaviour, admins protected). Plus the
two-tenant isolation test — a user patched or deleted in tenant a does not
touch tenant b. The full 1:1 port of tests/Feature/ScimUsersTest.php happens
in task 101428; this task covers these routes' main behaviour.

## Deviations to record

- The SCIM responses use `application/scim+json`, not the compat envelope.