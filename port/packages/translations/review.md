# Review: api-go/translations vs api/packages/translations

Task 101699-translations-review. Compared `api-go/translations/` against
`port/packages/translations/inventory.md` route by route, checked the table,
the JSON shapes, the permissions, the services, the command and the tests, and
fixed what the review found. The PHP code in `api/` was read, not changed.

## Route-by-route comparison

The PHP routes (`api/packages/translations/src/routes.php`) and the Go routes
(`api-go/translations/routes.go`, registered on the API group so every path
carries the `/api` prefix) match one for one on path, verb, middleware and
permission:

| # | Method | Path | PHP middleware / policy | Go middleware | Match |
|---|--------|------|-------------------------|---------------|-------|
| 1 | GET | `/api/admin/translations` | `auth:api`; `LanguageLinePolicy@list` → `translation_list` OR `translation_list_readonly` | `passport.Auth` + `permissions.RequireAny(translation_list, translation_list_readonly)` | yes |
| 2 | POST | `/api/admin/translations` | `auth:api`; `Policy@create` → `translation_create` | `passport.Auth` + `permissions.Require(translation_create)` | yes |
| 3 | PUT | `/api/admin/translations/{id}` | `auth:api`; `Policy@update` → `translation_update` | `passport.Auth` + `permissions.Require(translation_update)` | yes |
| 4 | GET | `/api/admin/translations/{id}` | `auth:api`; `Policy@read` → `translation_read` | `passport.Auth` + `permissions.Require(translation_read)` | yes |
| 5 | DELETE | `/api/admin/translations/{id}` | `auth:api`; `Policy@delete` → `translation_delete` | `passport.Auth` + `permissions.Require(translation_delete)` | yes |
| 6 | POST | `/api/admin/translations/retrieve` | `auth:api`; no policy check (`RetrieveTranslationRequest::authorize()` defaults true) | `passport.Auth` only, registered as the literal `/retrieve` so a member route does not shadow it | yes |
| 7 | GET | `/api/translations` | none (public); `PublicListLanguageLineRequest::authorize()` returns true | bare API router, no middleware; the global tenancy `Identify` still resolves the tenant | yes |

The member routes bind `{id}` and the handlers load the row with
`model.FromRoute`, answering the 404 a missing id raises. The permission names
are the six `TranslationsPermissionsEnum` constants verbatim
(`translation_list`, `translation_create`, `translation_read`,
`translation_update`, `translation_delete`, `translation_list_readonly`), all
declared with `permissions.Define` in `Package.Register`.

## Table and migrations

`language_lines` carries every PHP column: `id` (auto-increment), `group`
(string, indexed), `key` (string), `text` (text, holding the
`{locale: translation}` JSON object), `public` (boolean, default false),
`created_at`, `updated_at`. Both PHP migrations are ported forward-only with
the PHP column names and the PHP dates
(`2022_06_20_182151_create_language_lines_table`,
`2022_07_22_081643_add_public_column_to_language_lines_table`), each guarded on
the absence of what it creates, with no `down`. `seeders_test.go` proves the
columns, the nullability and the `public` default against a real tenant
database.

## JSON shapes and envelopes

- Admin resource: the `LanguageLine` model's json tags are exactly
  `{id, group, key, text, public, created_at, updated_at}` — the field copy of
  `LanguageLineAdminResource` (deviation 9).
- Public resource: the `PublicIndex` handler maps each row through the
  unexported `publicLanguageLine` struct carrying exactly `{id, group, key,
  text}` — no `public`, no timestamps — on both the paginated and the
  whole-collection path (deviation 15).
- Retrieve resource: the `Translation` struct is `{key, value}`.
- Messages match the PHP `__()` strings: "Language lines retrieved
  successfully", "Language line saved successfully", "Language line updated
  successfully", "Language line deleted successfully", "Error while deleting a
  language line", "Retrieve translation successfully". The show endpoint
  answers an empty message, the way `sendResponseForResource` defaults.
- Create answers the 201 (`compat.StatusCreated`); a missing id and a failed
  delete answer the 404 (`model.FromRoute` and `compat.Error(404, ...)`).

## Services

The admin list search is exact matches on group, key and public (the
`BaseRepository::allQuery` two-argument `where`), with the order criterion and
the `ConstantEnum` defaults (`created_at` desc, per_page 15). The public list
forces `public = true` (the `EqualCriterion`), applies optional `whereIn`
filters on key and group, and defaults to `created_at` desc. Create, update and
delete match `LanguageLineService`. The retrieve resolver merges the converted
language files with the tenant's `language_lines`, strips the locale region
(`pl-PL` → `pl`), answers a full key with one result and a group key with one
result per leaf, and lets the database win (deviations 6, 16, 18).

## Command

`translations:merge-permissions` is registered in-process
(`MergeTranslationsOfPermissions`), regenerating the merged permission keys
into the lang files — the in-process classification of the synchronous artisan
command (deviation 17).

## Tests

Every one of the 32 PHPUnit test methods across the 11 test files has a Go
counterpart: create (4), delete (3), list (7), public list (7), show (2),
update (2), retrieve (3), merge command (1), AcceptLanguage (1, ported in
`compat/lang_test.go`, deviation 7), translation loader (1) and translation
manager (1). The two-tenant isolation tests
(`TestAdminTranslationEndpointsAreInvisibleAcrossTenants`,
`TestPublicTranslationEndpointsAreInvisibleAcrossTenants`,
`TestLanguageLinesAreInvisibleAcrossTenants`,
`TestLanguageLineServiceIsTenantScoped`) cover the endpoints. The package's
full gate (`port/gates/go.sh translations`) passes.

## What the review found and fixed

One divergence, fixed inside `api-go/translations/`:

- **Retrieve of a missing dotted key.** Laravel's `__()` returns the requested
  key for a missing translation, so the PHP retrieve endpoint answers
  `[{key, value: key}]` for a dotted key that resolves to nothing; the Go
  `Retrieve` resolver answered `[]`. Fixed in `service.go`: a dotted key that
  resolves to nothing now answers the key itself, while a bare group key with
  no lines still answers the empty list (the way the translator answers an
  empty group). The isolation test and a new
  `TestLanguageLineServiceRetrieveOfAMissingKey` were updated/added to prove
  it. This is now parity, not a deviation.

## Missing or divergent

None beyond the fixed item above. Every route, table column, JSON shape,
permission, service behaviour, the command and the test coverage match the
inventory. The "Not yet ported" entries in `deviations.md` (the
`translation-loader.*` / `ulams_translations.*` config keys, replaced per
deviation 19, and the Swagger operationIds, recorded for a future OpenAPI task)
are deliberate and recorded, not gaps.

## Follow-up task files

No larger gaps remain, so no `10169Na-translations-<slug>.md` follow-up files
are needed.

## deviations.md completeness

`port/packages/translations/deviations.md` exists and is complete: it records
every deliberate difference in the PHP / Go / Why format — the factory and
base-model replacements (1–4), the collapsed repository/criteria/DTO layers
(5), the `__()` merge reproduced by the resolver (6), AcceptLanguage-in-compat
(7), the 403-before-404 policy order (8, 10), the resource-layer decisions
(9, 15), the delete-failure path (11), the `UpdateLine` naming (12), the
uniqueness-check group source (13), the boolean-input shape (14), the retrieve
resolver (16), the in-process merge command (17), the loader replacement (18),
the config-key replacements (19) and the lang-file route (20). It carries the
in-process classification of the merge command, the AcceptLanguage-in-compat
entry and the Swagger-operationIds "Not yet ported" entries the task names.

REVIEW-COMPLETE