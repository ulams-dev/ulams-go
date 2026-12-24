needs: 101320
gate: port/gates/go.sh auth
mode: yolo
commit: feat(auth): port the avatar upload and delete handlers (file processing)
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the `auth` package's avatar handlers. This is file/media processing, so
it is its own task per the size rules. Read `port/LARAVEL-GO-NOTES.md` §8
(storage) and §3 (handlers, uploads) first.

## Routes (from the inventory)

- POST `api/profile/upload-avatar` — ProfileAPIController@uploadAvatar,
  auth:api, UserPolicy@update (self).
- DELETE `api/profile/delete-avatar` — ProfileAPIController@deleteAvatar,
  auth:api.
- POST `api/admin/users/{id}/avatar` — UserController@uploadAvatar, auth:api,
  UserPolicy@update.
- DELETE `api/admin/users/{id}/avatar` — UserController@deleteAvatar,
  auth:api, UserPolicy@update.

## PHP to read (line counts verified with `wc -l`)

- Http/Controllers/ProfileAPIController.php (163) — read only the
  uploadAvatar and deleteAvatar method ranges.
- Http/Controllers/Admin/UserController.php (152) — read only the uploadAvatar
  and deleteAvatar method ranges.
- Http/Requests/UploadAvatarRequest.php (28), Admin/UserAvatarUploadRequest.php
  (23), Admin/UserAvatarDeleteRequest.php (11)
- Services/UserService.php (308) — read only the uploadAvatar and deleteAvatar
  method ranges (the service is task 101303).

About 250 lines in total.

## What to build

- `api-go/auth/handlers_avatar.go`: the four handlers as
  `func(r *web.Request) *web.Response`; the input structs
  (UploadAvatarRequest, Admin/UserAvatarUploadRequest,
  UserAvatarDeleteRequest) with `Rules()` (the file upload, the image mime
  validation); the storage calls through the tenant disk (`tenancy.Disk(ctx)`,
  notes §8) — store the file, set path_avatar, delete the old file; the
  responses through the compat envelopes. Register the routes in
  `api-go/auth/routes.go`. The UserService.uploadAvatar/deleteAvatar storage
  calls stubbed in task 101303 are completed here.

## Go files to create or change

- api-go/auth/handlers_avatar.go, api-go/auth/routes.go (append),
  api-go/auth/user_service.go (complete the avatar storage calls)
- port/packages/auth/deviations.md — append

## Tests

Go feature tests with laraveltest.FakeDisk: upload (the file is stored,
path_avatar is set, the avatar_url resolves), delete (the file is removed,
path_avatar cleared), the admin variants (an admin uploads/deletes another
user's avatar), the validation (a non-image is rejected). Plus the two-tenant
isolation test — the avatar of tenant a's user is stored in tenant a's disk
and is invisible to tenant b. The full 1:1 port of tests/API/ProfileApiTest.php
happens in task 101337.

## Deviations to record

- The storage disk and the file-processing approach.
- The image validation rules.