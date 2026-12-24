needs: 101328
gate: port/gates/go.sh auth
mode: yolo
commit: feat(auth): port the admin user interests handlers
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the `auth` package's admin user interests handlers. Read
`port/LARAVEL-GO-NOTES.md` §3 and §12 first.

## Routes (from the inventory)

- GET `api/admin/users/{id}/interests` — UserInterestsController@listUserInterests,
  auth:api, UserPolicy@view.
- PUT `api/admin/users/{id}/interests` — UserInterestsController@updateUserInterests,
  auth:api, UserPolicy@updateInterests.
- POST `api/admin/users/{id}/interests` — UserInterestsController@addUserInterest,
  auth:api, UserPolicy@updateInterests.
- DELETE `api/admin/users/{id}/interests/{interest_id}` —
  UserInterestsController@deleteUserInterest, auth:api,
  UserPolicy@updateInterests.

## PHP to read (line counts verified with `wc -l`)

- Http/Controllers/Admin/UserInterestsController.php (65)
- Http/Requests/Admin/UserInterestsListRequest.php (11),
  UserInterestsUpdateRequest.php (29), UserInterestAddRequest.php (24),
  UserInterestDeleteRequest.php (33)
- Http/Resources/UserInterestResource.php (25), UserInterestCollection.php (11)
- Http/Controllers/Admin/Swagger/UserInterestsSwagger.php (177)

About 400 lines in total. The user repository (the interest helpers) is task
101302; the policies are task 101309; contracts.Categories is task 101302.

## JSON shapes

UserInterestResource: the interest's id and name (via contracts.Categories).
Match the PHP field names.

## What to build

- `api-go/auth/handlers_admin_user_interests.go`: the four handlers as
  `func(r *web.Request) *web.Response`; the input structs with `Rules()`; the
  policy checks; the interest validation against contracts.Categories; the
  responses through the compat envelopes. Register the routes in
  `api-go/auth/routes.go`.

## Go files to create or change

- api-go/auth/handlers_admin_user_interests.go, api-go/auth/routes.go (append),
  api-go/auth/resources.go (append)
- port/packages/auth/deviations.md — append

## Tests

Go feature tests with a fake contracts.Categories: list, update (the interests
are replaced), add (one interest), delete (one interest). Plus the two-tenant
isolation test — the interests of tenant a's user are invisible to tenant b.
The full 1:1 port of tests/API/Admin/UserInterestsApiTest.php (134 lines, 4
methods) happens in task 101336.

## Deviations to record

- The interests via contracts.Categories (the categories package is not
  ported; the tests fake it).