# Review: api-go/tags (task 100199)

Reviewed `api-go/tags/` against `port/packages/tags/inventory.md` and the
PHP package `api/packages/tags/`. The gate (`port/gates/go.sh`) passes:
build, vet and the package's tests are green.

## Route-by-route comparison

`api-go/tags/routes.go` vs `api/packages/tags/src/routes.php`:

| PHP route | Go route | Match |
|---|---|---|
| GET `/api/tags` → `index`, no middleware | `route.Get("/tags", Index)` | yes |
| GET `/api/tags/unique` → `unique`, no middleware | `route.Get("/tags/unique", Unique)` | yes |
| POST `/api/admin/tags` → `create`, `auth:api` + policy `create` (`tags_create`) | `admin.Post("", Create)` behind `passport.Auth` + `permissions.Require("tags_create")` | yes |
| DELETE `/api/admin/tags` → `destroy`, `auth:api` + policy `delete` (`tags_delete`) | `admin.Delete("", Destroy)` behind `passport.Auth` + `permissions.Require("tags_delete")` | yes |
| GET `/api/admin/tags/unique` → `uniqueAdmin`, `auth:api` + `$this->authorize('list')` (`tags_list`) | `admin.Get("/unique", UniqueAdmin)` behind `passport.Auth` + `permissions.Require("tags_list")` | yes |
| GET `/api/admin/tags/{tag}` → `show`, `auth:api` + `SubstituteBindings` + `authorize('list')` (`tags_list`) | `admin.Get("/{tag}", Show)` behind `passport.Auth` + `permissions.Require("tags_list")`; binding via `model.FromRoute[Tag]` | yes |

The static `/admin/tags/unique` is registered before the `{tag}` parameter
route, as the PHP routes file orders them. The PHP `SubstituteBindings`
middleware has no Go counterpart because `model.FromRoute` performs the
binding natively (the skill's standard mapping). The unused `role` middleware
alias is not registered (deviation 16). The package is listed in
`Options.Packages` in `api-go/bootstrap/app.go`; `Register` is idempotent.

## Migration and model

- The migration (`migrations/migrations.go`) guards on the table's absence,
  keeps the PHP migration's name and date, and creates `id`, nullable
  `title`, `morphs('morphable')` (`morphable_type` string + `morphable_id`
  unsigned big integer, indexed) and the timestamps — matching
  `2021_04_26_092614_create_tags_table.php`. The only difference is
  `table.ID()` (bigint) for the integer autoincrement primary key, recorded
  as deviation 6.
- The `Tag` model maps every column; the nullable `title` is a `*string`;
  the `json` tags match the PHP resource fields (`id`, `title`,
  `morphable_type`, `morphable_id`, `created_at`, `updated_at`).

## JSON shapes and messages

- Tag envelope: `tagResponse` carries id, title, morphable_type (the class
  name behind the stored alias, via `morphClassOf`), morphable_id,
  created_at, updated_at — matching the PHP `MorphType` cast behaviour.
- Unique endpoints: `[{"title": ...}]` via `titleResponse` — matching PHP's
  Tag models with only `title` populated.
- Messages: "Tag created successfully", "Tags fetched successfully",
  "Tag fetched successfully", "Tags deleted successfully",
  "Tags unique fetched successfully" and the destroy 404 "Tag not found"
  all match `TagsAPIController`. "Tags not found" (the unique 404 branch)
  is unreachable in PHP — an empty Eloquent collection is truthy — and the
  Go endpoints always answer 200, matching the real PHP behaviour (recorded
  under Parity in deviations.md).
- Create answers 200, not 201 (PHP uses `sendResponse`, not
  `sendResponseForResource`). Destroy answers the empty `data` array on
  success and the 404 on a zero delete count. Show answers 404 for an
  unknown id.

## Permissions, contracts, seeders

- `tags_create`, `tags_delete`, `tags_list`, `tags_update` are declared with
  `permissions.Define` in `package.go`.
- The `tags:permissions` seeder find-or-creates the admin and tutor roles
  and the four permissions on the api guard and grants all four to both
  roles, matching `TagsPermissionSeeder`; the student role gets none.
- `contracts.Tags` (UniqueTagsFromActiveCourses) is provided by
  `tagsService` in `package.go`; `UniqueTagsFromActiveCourses` consumes
  `contracts.Courses` (PublishedIDs) through `contracts.Use`.

## Tests

All nine `TagsApiTest.php` methods have Go counterparts:

| PHPUnit | Go |
|---|---|
| testTagsInsert | TestAUserCanCreateATag |
| testTagsIndex | TestTagsIndexIsPublic |
| testTagShow | TestTagShow |
| testTagDestroy | TestATagCanBeDestroyed |
| testTagsUnique | TestTagsUniqueIsPublicAndDistinct |
| testTagsUniqueAdmin | TestAdminUniqueListsDistinctTitles |
| testAdminRoutesRequireAuthentication | TestAdminRoutesRequireAuthentication |
| testAdminRoutesRequirePermissions | TestAdminRoutesRequirePermissions (seeders_test.go) |
| testTutorCanListTagsInAdmin | TestTutorCanListTagsInAdmin (seeders_test.go) |

The two-tenant isolation test (`TestTagEndpointsAreInvisibleAcrossTenants`)
covers all six endpoints: a tag created on tenant a is visible on a's lists,
unique endpoints and show, and invisible on b — every list empty, the tag's
id answering 404 on b's show and destroy alike. A model-level isolation test
(`TestTagsAreInvisibleAcrossTenants` in models_test.go) and service-level
tests (including the contracts.Courses fake) round out the suite.

## Missing or divergent

Nothing is missing: all six routes, the migration, the model, the service
surface, the permission seeder, the contracts provider and all nine tests
are ported. The deliberate differences are the 21 entries in
`port/packages/tags/deviations.md` (dropped Tag::$rules and TagDto, the
local morph-alias map, the environment-based tag_model_map, the middleware
replacing the policy, the unported demo seeder and Swagger annotations, and
the accepted input-shape edges). This review added deviation 21: a
non-integer entry in the remove request's `tags` answers 422 in Go (typed
`[]int64` bind failure) where PHP passes validation and answers the 404
"Tag not found" — the same accepted edge as deviation 17 for the insert
request.

`deviations.md` exists, uses the PHP / Go / Why format the skill describes,
and is complete: every difference a client could tell is recorded, and the
Parity section lists what was checked and matches.

REVIEW-COMPLETE