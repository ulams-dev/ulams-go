# Review: api-go/bookmarksnotes against port/packages/bookmarks_notes/inventory.md

Task 100399-bookmarks_notes-review. The Go port was compared route by route,
migration by migration and test by test against the inventory and the PHP
reference in `api/packages/bookmarks_notes/`. The gate
(`port/gates/go.sh bookmarksnotes`) builds, vets and tests the package clean.

## Route-by-route comparison

The PHP routes (`src/routes.php`) and the Go routes
(`api-go/bookmarksnotes/routes.go`) match on path, verb, guard and permission.
The PHP `auth:api` guard is the Go `passport.Auth` middleware; the PHP policy
check (`Gate::allows`) is the Go `permissions.Require` middleware.

| # | Method | Path | PHP controller @method | PHP permission | Go handler | Go permission | Match |
|---|--------|------|------------------------|----------------|------------|---------------|-------|
| 1 | GET | /api/admin/bookmarks | AdminBookmarkController@findAll | bookmark_list | AdminList | bookmark_list | yes |
| 2 | POST | /api/admin/bookmarks | AdminBookmarkController@create | bookmark_create | AdminCreate | bookmark_create | yes |
| 3 | PATCH | /api/admin/bookmarks/{id} | AdminBookmarkController@update | bookmark_update | AdminUpdate | bookmark_update | yes |
| 4 | DELETE | /api/admin/bookmarks/{id} | AdminBookmarkController@delete | bookmark_delete | AdminDelete | bookmark_delete | yes |
| 5 | POST | /api/bookmarks | BookmarkController@create | bookmark_create-own | Create | bookmark_create-own | yes |
| 6 | PATCH | /api/bookmarks/{id} | BookmarkController@update | bookmark_update-own + owner | Update | bookmark_update-own + owner | yes |
| 7 | DELETE | /api/bookmarks/{id} | BookmarkController@delete | bookmark_delete-own + owner | Delete | bookmark_delete-own + owner | yes |
| 8 | GET | /api/bookmarks | BookmarkController@findAll | bookmark_list-own | List | bookmark_list-own | yes |

The admin update/delete carry no owner check (the PHP admin policy omits
`isOwner`); the learner update/delete carry the handler-level owner check that
answers the 403 a denied PHP policy answers. The 404-before-403 order of the
PHP `authorize()` (findOrFail inside authorize) is preserved for a user who
holds the permission; the no-permission-plus-missing-id case differs (403 in
Go where PHP answers 404) and is recorded as deviation 15.

## Migration and model

- `migrations/migrations.go` keeps both PHP migration names and dates
  (`2023_02_23_125723_create_bookmarks_table`,
  `2023_03_20_140703_make_value_field_nullable_in_bookmarks_table`). The
  create migration builds `id`, a NOT NULL `value` text, the `morphs
  ('bookmarkable')` pair, the `user_id` foreign key to `users` and the
  timestamps; the second alters `value` to nullable, guarded on the column's
  current nullability (deviation 5). `models_test.go` proves the columns, the
  nullability, the foreign key and idempotency against a real tenant database.
- `models.go` maps every column: `id`, `value` (a `*string`, the nullable
  column), `bookmarkable_type`, `bookmarkable_id`, `user_id`, `created_at`,
  `updated_at`, plus the `user` belongs_to relation. Nullable columns are
  pointers.

## JSON shapes

- The bookmark envelope (`bookmarkResponse`) carries exactly the six
  `BookmarkResource::toArray` fields: `id`, `value`, `user.{id, first_name,
  last_name}`, `bookmarkable`, `bookmarkable_id`, `bookmarkable_type` — no
  timestamps. The nested `topicResponse` reproduces `TopicResource` (id, title,
  type, lesson_id, course_id, course_title).
- Success messages: "Bookmark created successfully", "Bookmark updated
  successfully", "Bookmark deleted successfully", "Bookmarks fetched
  successfully". The PHP trailing periods and the empty list message differ;
  recorded as deviation 20.
- Create answers 201 (`compat.StatusCreated`); the list answers the pagination
  `meta` envelope (`compat.Paginated`); a missing id on update/delete answers
  404; a non-owner on the learner update/delete answers the 403
  `{"error": "This action is unauthorized."}`.

## Permissions, contracts, morph

- All eight permission names are declared with `permissions.Define` in
  `package.go`. The seeder (`seeders.go`, `bookmarksnotes:permissions`) grants
  the four admin permissions to the `admin` role and the four `-own`
  permissions to the `student` role; `seeders_test.go` proves the roles, the
  eight permission rows and the eight grants, and idempotency.
- `contracts.Courses` carries `TopicData` (the courses package provides the
  implementation when ported; deviation 18); `contracts.Users` is untouched
  (only `Find`).
- The morph-alias convention holds: `bookmarkable_type` is stored as the alias
  (`canonicalMorphType` on write, in `StoreBookmark`, `ModifyBookmark` and the
  criteria comparison) and shown as the class name (`morphClassOf` in
  `newBookmarkResponse`). `morph_internal_test.go` proves both helpers map the
  four owners and pass unknown values through.

## Tests

Every one of the 45 PHPUnit test methods across the eight test files has a Go
counterpart: the 24 learner methods in `bookmarks_test.go` (create 6, update 8,
delete 5, index 5) and the 21 admin methods in `admin_test.go` (create 5,
update 7, delete 5, index 4), each asserting the PHP status, envelope and
database state. The service tests (`service_test.go`), migration/model tests
(`models_test.go`), morph test (`morph_internal_test.go`) and seeder test
(`seeders_test.go`) cover the layers the PHP suite reaches only through HTTP.
The two-tenant isolation tests cover all eight endpoints:
`TestBookmarksAreInvisibleAcrossTenants` (POST/GET/PATCH/DELETE
/api/bookmarks) and `TestAdminBookmarksAreInvisibleAcrossTenants`
(POST/GET/PATCH/DELETE /api/admin/bookmarks) — a bookmark stored on tenant a is
absent from tenant b's list and its id answers 404 on b's member routes.

## What is missing or divergent

Nothing is missing: all eight routes, both migrations, the model, the service,
the handlers, the eight permissions, the seeder, the contracts and the 45 test
counterparts are present. The divergences are the deliberate ones recorded in
`deviations.md` (25 numbered entries plus the Parity and Not-yet-ported
sections): the dropped trailing periods and the list message (20), the
middleware-replaced policy (14), the 403-before-404 edge (15), the local morph
map (2), the collapsed service/repository/DTO layering (7), the allow-listed
order column (11), the alias-switched topic rendering (17) and the deferred
Swagger (13, 21). Two cross-cutting gaps the inventory flags under "indirect
behaviour" are now recorded in the Not-yet-ported section: the auth package's
`EnforceTokenScopes`/`RecordAgentAudit` middleware (token scopes
`api/bookmarks*` → learner, `api/admin/bookmarks*` → courses) and the courses
package's `ResponseCacheTags` listener — both deferred to later tasks, neither
fixable inside `api-go/bookmarksnotes/`.

## deviations.md completeness

`port/packages/bookmarks_notes/deviations.md` exists and records every
deliberate difference in the PHP / Go / Why shape the skill describes, with a
Parity section for the matched behaviour and a Not-yet-ported section for the
deferred work. It is complete for this package; this review added the two
cross-cutting gaps (token scopes, response-cache tags) to its Not-yet-ported
section. No further change is required.

REVIEW-COMPLETE