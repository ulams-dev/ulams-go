needs: 101319
gate: port/gates/go.sh auth
mode: yolo
commit: feat(auth): port the profile deletion handlers
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the `auth` package's profile self-deletion handlers. Read
`port/LARAVEL-GO-NOTES.md` §3 and §12 first.

## Routes (from the inventory)

- POST `api/profile/delete/init` — ProfileAPIController@initProfileDeletion,
  auth:api, Gate `delete` (UserPolicy@delete). Sets the delete_user_token and
  dispatches AccountDeletionRequested (the confirmation e-mail).
- DELETE `api/profile` — ProfileAPIController@delete, auth:api, Gate `delete`.
  Deletes the signed-in user (the soft delete + the AccountDeleted event).
- GET `api/profile/delete/{userId}/{token}` —
  ProfileAPIController@confirmDeletionProfile, public (userId + token in the
  URL). Confirms the deletion (UserService.confirmDeletionProfile).

## PHP to read (line counts verified with `wc -l`)

- Http/Controllers/ProfileAPIController.php (163) — read only the method
  ranges of delete, initProfileDeletion and confirmDeletionProfile.
- Http/Requests/ProfileDeleteRequest.php (19), InitProfileDeletionRequest.php
  (27)

About 230 lines in total. The user service is task 101303; the policies are
task 101309; the listeners (AccountDeleted → RevokeUserTokens,
EmailAnonymisation, RemoveUserSocialAccounts, MaskUserData) are task 101311.

## What to build

- `api-go/auth/handlers_profile_deletion.go`: the three handlers as
  `func(r *web.Request) *web.Response`; the input structs with `Rules()`; the
  policy checks; the responses through the compat envelopes. Register the
  routes in `api-go/auth/routes.go`.

## Go files to create or change

- api-go/auth/handlers_profile_deletion.go, api-go/auth/routes.go (append)
- port/packages/auth/deviations.md — append

## Tests

Go feature tests: init (the delete_user_token is set, the confirmation e-mail
queues), delete (the user is soft-deleted, the events fire), confirm (a valid
token confirms, an expired/invalid token fails — the DeletionTokenExpired
Exception). Use client.Travel for the token expiry. Plus the two-tenant
isolation test — tenant a's deletion does not touch tenant b's users. The full
1:1 port of tests/API/ProfileApiTest.php happens in task 101337.

## Deviations to record

- The deletion token in the URL and its expiry.