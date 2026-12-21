needs: 101001
gate: port/gates/go.sh core
mode: yolo
commit: feat(core): port the core DTOs, criteria and repository contracts
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the shared query machinery every package repository builds on: the DTOs,
the criteria and the repository contracts. This is library code for the other
ported packages; it has no routes of its own.

## PHP to read (line counts verified with `wc -l`)

- `api/packages/core/src/Dtos/PaginationDto.php` (74)
- `api/packages/core/src/Dtos/OrderDto.php` (56)
- `api/packages/core/src/Dtos/PeriodDto.php` (63)
- `api/packages/core/src/Dtos/CriteriaDto.php` (33)
- `api/packages/core/src/Dtos/Contracts/DtoContract.php` (11)
- `api/packages/core/src/Dtos/Contracts/CompareDtoContract.php` (16)
- `api/packages/core/src/Dtos/Contracts/InstantiateFromRequest.php` (11)
- `api/packages/core/src/Repositories/Criteria/Criterion.php` (21)
- `api/packages/core/src/Repositories/Criteria/Primitives/DateCriterion.php` (15)
- `api/packages/core/src/Repositories/Criteria/Primitives/DoesntHasCriterion.php` (15)
- `api/packages/core/src/Repositories/Criteria/Primitives/EqualCriterion.php` (16)
- `api/packages/core/src/Repositories/Criteria/Primitives/HasCriterion.php` (15)
- `api/packages/core/src/Repositories/Criteria/Primitives/InCriterion.php` (15)
- `api/packages/core/src/Repositories/Criteria/Primitives/IsNullCriterion.php` (15)
- `api/packages/core/src/Repositories/Criteria/Primitives/LikeCriterion.php` (15)
- `api/packages/core/src/Repositories/Criteria/Primitives/ModelCriterion.php` (15)
- `api/packages/core/src/Repositories/Criteria/Primitives/NotNullCriterion.php` (14)
- `api/packages/core/src/Repositories/Criteria/Primitives/WhereCriterion.php` (14)
- `api/packages/core/src/Repositories/Criteria/Primitives/WhereNotInOrIsNullCriterion.php` (17)
- `api/packages/core/src/Repositories/Criteria/FileTagCriterion.php` (13)
- `api/packages/core/src/Repositories/Criteria/FileTypeCriterion.php` (14)
- `api/packages/core/src/Repositories/Criteria/PeriodCriterion.php` (22)
- `api/packages/core/src/Repositories/Criteria/RoleCriterion.php` (21)
- `api/packages/core/src/Repositories/Criteria/UserCriterion.php` (20)
- `api/packages/core/src/Repositories/Criteria/UserSearchCriterion.php` (25)
- `api/packages/core/src/Repositories/Traits/Activationable.php` (13)
- `api/packages/core/src/Repositories/Contracts/BaseRepositoryContract.php` (61)
- `api/packages/core/src/Repositories/Contracts/UserableRepositoryContract.php` (20)
- `api/packages/core/src/Repositories/Contracts/ActivationContract.php` (10)

About 670 lines in total.

## What the machinery does (from the inventory)

- `PaginationDto` — skip/limit from the request query, the default limit from
  `config('paginate.default.limit')`.
- `OrderDto` — the order_by/order query parameters.
- `PeriodDto` — a from/to period (PHP Carbon → the framework's date helpers).
- `CriteriaDto` — a list of criteria plus an order.
- `Criterion` — an abstract criterion with the primitives that apply where
  clauses; `EqualCriterion` is morph-aware (it canonicalises values through
  `MorphMap::queryValue`, task 101001); `LikeCriterion` is ILIKE on pgsql
  (the `likeParam` helper of BaseRepository, task 101003).
- `FileTag`, `FileType`, `Period`, `Role`, `User`, `UserSearch` — the domain
  criteria the packages' repositories use.
- `Activationable` — the `getActive()` scope (is_active = true), the users
  column from task 101001.

## Go files to create

- `api-go/core/dtos.go` — the DTO structs and the contract interfaces
  (DtoContract, CompareDtoContract, InstantiateFromRequest as Go interfaces).
- `api-go/core/criteria.go` — the Criterion interface, the primitives and the
  domain criteria.
- `api-go/core/repository_contracts.go` — BaseRepositoryContract,
  UserableRepositoryContract, ActivationContract.
- `api-go/core/activationable.go` — the GetActive helper.
- `api-go/core/dtos_test.go` — Go tests: the pagination parsing (skip/limit,
  the config default), the order parsing, the period parsing. These have no
  direct PHPUnit counterpart — `CriteriaApiTest` (task 101007) covers the
  criteria end to end.

## Decisions

- The framework's query builder is the target: a Criterion applies its where
  clause to the builder the repository passes it. Read the framework docs
  (`.agents/skills/writing-laravel-go-apps/scripts/docs-path.sh`, the queries
  section) and the code that already compiles in `api-go/`; never write the
  builder API from memory.
- The DTOs read the request query parameters; the handlers pass the request.
  The `paginate.default.limit` config key: read the framework's config
  package and record the Go config key in deviations.md.
- These contracts are core-internal (the PHP `Repositories\Contracts` and
  `Dtos\Contracts`): they live in `api-go/core`, not `api-go/contracts`. The
  other ported packages reach them by importing `app/core` — the
  CONTRACTS.md exceptions row added by task 101001.
- Carbon has no Go counterpart: use the framework's date helpers (notes);
  record it.

## Deviations to record (append to port/packages/core/deviations.md)

- Carbon → the framework's date helpers.
- The abstract `Criterion` class → a Go interface with per-criterion types.
- The `paginate.default.limit` config key's Go counterpart.
- The repository and DTO contracts are core-internal interfaces, not
  `api-go/contracts` entries.