needs: 101002
gate: port/gates/go.sh core
mode: yolo
commit: feat(core): port BaseRepository, SchemaColumns and the mock test harness
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the `BaseRepository` — the abstract repository every package repository
extends — plus the `SchemaColumns` memo it uses, and the ExampleEntity mock
package the PHPUnit tests exercise it through.

## PHP to read (line counts verified with `wc -l`)

- `api/packages/core/src/Repositories/BaseRepository.php` (411)
- `api/packages/core/src/Support/SchemaColumns.php` (38)
- `api/packages/core/tests/Mocks/TestController.php` (9)
- `api/packages/core/tests/Mocks/BaseRepository.php` (23)
- `api/packages/core/tests/Mocks/CompareDto.php` (15)
- `api/packages/core/tests/Mocks/UpdateDto.php` (25)
- `api/packages/core/tests/Mocks/UserRepository.php` (24)
- `api/packages/core/tests/Mocks/ExampleEntity/routes.php` (8)
- `api/packages/core/tests/Mocks/ExampleEntity/ExampleEntityServiceProvider.php` (13)
- `api/packages/core/tests/Mocks/ExampleEntity/ExampleEntity.php` (20)
- `api/packages/core/tests/Mocks/ExampleEntity/ExampleEntityFactory.php` (21)
- `api/packages/core/tests/Mocks/ExampleEntity/TestCase.php` (22)
- `api/packages/core/tests/Mocks/ExampleEntity/ExampleEntityMigration.php` (26)
- `api/packages/core/tests/Mocks/ExampleEntity/ExampleEntityRepository.php` (35)
- `api/packages/core/tests/Mocks/ExampleEntity/ExampleEntityService.php` (36)
- `api/packages/core/tests/Mocks/ExampleEntity/ExampleEntityController.php` (39)
- `api/packages/core/tests/Mocks/ExampleEntity/ExampleEntitySearchDto.php` (53)
- `api/packages/core/tests/Features/BaseRepositoryTest.php` (545)

About 1,363 lines in total.

## What BaseRepository does (from the inventory)

`makeModel`, `paginate`, `allQuery` (searchable-field filtering, morph-aware
via `MorphMap::queryValue`), `applyPagination(Dto)`, `all`, `allPaginated`,
`allWithOrder`, `allInUserContext(Query)`, `allIn`, `create`, `createAsUser`,
`createUsingModel`, `searchByCriteria`, `queryWithAppliedCriteria`,
`applyCriteria`, `remove`, `getEmptyColumns` (via `SchemaColumns`), `find`,
`update`, `updateUsingDto`, `updateAsUser`, `delete`, `deleteAsUser`, `patch`
(updateOrCreate by the DTO identifier), `deleteWhere`, `count`,
`countByCriteria`, `likeParam` (ILIKE on pgsql). Abstract:
`getFieldsSearchable()`, `model()`.

## Go files to create

- `api-go/core/repository.go` — the BaseRepository. The framework has no
  Eloquent repository base: the Go shape is a generic base type the package
  repositories embed, every function taking `context.Context` first so the
  tenant's database flows through (the service shape of `api-go/example`).
  Read the framework docs for the query builder and the pagination; copy
  patterns from the code that already compiles in `api-go/`.
- `api-go/core/schema_columns.go` — the per-database memoised column
  listings (Listings, Has, Flush). The memo is keyed by the tenant's
  database; the flush listener is wired in task 101006.
- The mock harness as Go test fixtures: the ExampleEntity model, migration,
  repository, service, controller and routes plus the mock BaseRepository and
  the mock DTOs, following the PHP mocks' behaviour. The fixtures live under
  `api-go/core`'s tests; check how the framework's test client registers test
  routes and tables (the `tests/Mocks` TestCase shows what the PHP tests
  expect).
- `api-go/core/repository_test.go` — the port of BaseRepositoryTest.

## Tests

Port every one of the 41 `BaseRepositoryTest` test methods. Plus a
two-tenant check: the repository queries run on the tenant's database — a row
created on tenant a is invisible to tenant b (`tenancytest.TwoTenants`, the
`api-go/example` helpers' shape).

## Deviations to record (append to port/packages/core/deviations.md)

- The mock ExampleEntity package becomes Go test fixtures, not a registered
  package.
- `tests/Mocks/FakeS3.php` (194) is not read here — the LocalCopy task
  (101006) replaces it with the framework's fake disk.
- The testbench harness (`tests/TestCase.php` 33, `tests/ApiTestTrait.php`
  45, `tests/Concerns/*` 93, `tests/CreatesUsers.php` 39) is replaced by
  `tests.New` and the `api-go/example` helpers; not read.
- The Eloquent-specific methods (`updateOrCreate` patching, the query
  builder internals) map to the framework's model and query APIs; record any
  method whose Go counterpart differs in behaviour.