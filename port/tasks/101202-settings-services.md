needs: 101201 101003
gate: port/gates/go.sh settings
mode: yolo
commit: feat(settings): port the settings service, repository, policy and the contracts.Settings provider
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the settings-store service layer: `SettingsService`,
`SettingsRepository`, `SettingsPolicy` and the `contracts.Settings` provider
that the tenancy demo seeder consumes.

## Routes covered (built by later tasks; this task builds the service only)

- GET `api/settings` (public) — `SettingsService::publicList`
- GET `api/settings/{group}/{key}` (public) — `SettingsService::find`
- GET `api/admin/settings` (auth:api) — `SettingsService::searchAndPaginate`
- GET `api/admin/settings/groups` (auth:api) — `SettingsService::groups`
- POST/PUT/DELETE `api/admin/settings` — `SettingsService::put` and the
  repository's find/update/delete

## Tables

`settings` (from task 101201). No new tables.

## Contracts

The settings package provides `contracts.Settings` (already declared in
`api-go/contracts/contracts.go`): `Has(ctx, group, key) (bool, error)` and
`Put(ctx, group, key, value) error`. `Put` upserts a public, enumerable
setting (type=text, public=true, enumerable=true, sort=0) — the PHP
`SettingsService::put` with its defaults. Implement the interface in the
package's `Register` with `contracts.Provide[contracts.Settings](app, ...)`.
The tenancy `ulams:tenant:seed-demo` command consumes it (task 101114).

## PHP to read (line counts verified with `wc -l`)

- `api/packages/settings/src/Services/Contracts/SettingsServiceContract.php` (21)
- `api/packages/settings/src/Services/SettingsService.php` (64)
- `api/packages/settings/src/Repositories/Contracts/SettingsRepositoryContract.php` (12)
- `api/packages/settings/src/Repositories/SettingsRepository.php` (45)
- `api/packages/settings/src/Policies/SettingsPolicy.php` (39)
- `api/packages/settings/src/AuthServiceProvider.php` (19)
- `api/packages/settings/tests/RepositoryTest.php` (103) — port
  test_search_repository (the repository-search test; the model-cast and
  data-accessor tests were ported in 101201).

About 200 lines in total.

## Service methods (SettingsService)

- `publicList()` — settings where public and enumerable, ordered by sort.
- `find(group, key, public)` — firstOrFail; when `public` is true, filter by
  the public flag too.
- `searchAndPaginate(search, perPage)` — filters by group/key; paginates or
  returns the full list when perPage <= 0.
- `groups()` — distinct groups (query builder on `settings`).
- `put(group, key, value, type, public)` — updateOrCreate; used by the logo
  endpoint and by course-builder's Apply\SiteTheme.

## Repository (SettingsRepository)

Extends the core `BaseRepository` (`api-go/core/repository.go`). Searchable
fields: key, group. Adds `findOrCreate(group, key)` (firstOrCreate). Inherits
find/update/delete from the core base. In Go, decide whether to extend the
core repository or write the queries directly in the service; the PHP split
exists only because of the container bindings. Record the decision.

## Policy (SettingsPolicy)

Maps list/view/create/update/delete to permissions:
`settings_list`|`settings_list_readonly`, `settings_read`, `settings_create`,
`settings_update`, `settings_delete`. These are simple permission checks (no
per-model ownership), so the Go handlers use `permissions.Require(...)`
middleware on the routes (tasks 101207–101208), not `auth.Authorize`. The
`list` policy allows either `settings_list` or `settings_list_readonly`; the
Go route middleware must accept both (check whether `permissions.Require`
takes multiple names, or record a deviation).

## Go files to create

- `api-go/settings/service.go` — the settings service functions (PublicList,
  Find, SearchAndPaginate, Groups, Put), each taking `context.Context`.
- `api-go/settings/repository.go` — the repository (or fold into service.go
  per the decision above).
- `api-go/settings/contracts.go` — the `contracts.Settings` provider
  (Has, Put) registered in `Package.Register`.
- `api-go/settings/package.go` — add `contracts.Provide[contracts.Settings]`
  to `Register`.
- `api-go/settings/service_test.go` — port test_search_repository; plus Go
  tests for publicList (only public+enumerable, ordered by sort), find (404
  when missing, public filter), groups (distinct), put (updateOrCreate).

## Deviations to record

- The policy becomes `permissions.Require` middleware; the `list` policy's
  two-permission check (settings_list OR settings_list_readonly) and how the
  Go middleware expresses it.
- The repository/service split (whether the Go service extends the core
  BaseRepository or queries directly).
- The `contracts.Settings` provider: `Has` and `Put` map to the PHP
  `Setting::query()->where(...)->exists()` and `updateOrCreate`; note the
  defaults (type=text, public=true, enumerable=true, sort=0).