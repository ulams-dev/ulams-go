needs: 101301 101002 101003
gate: port/gates/go.sh auth
mode: yolo
commit: feat(auth): port the user repository, DTOs, criteria, rules and the cross-package contracts
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the user data layer of the `auth` package: the UserRepository, the user
DTOs, the criteria, the validation rules, and the contracts interfaces the
package needs from and provides to other packages. Read
`port/LARAVEL-GO-NOTES.md` §4 (queries, relations) and `port/CONTRACTS.md`
first; copy the `api-go/core/` repository/criteria/DTO patterns and the
`api-go/settings/` contract-provider pattern.

## PHP to read (line counts verified with `wc -l`)

- Repositories/UserRepository.php (189), Repositories/Contracts/UserRepositoryContract.php (34)
- Repositories/Criteria/AdditionalField/AdditionalFieldBooleanCriterion.php (19),
  AdditionalFieldEqualsCriterion.php (19), AdditionalFieldLikeCriterion.php (19),
  AssignableByCriterion.php (27), HideServiceUsersCriterion.php (22),
  LastLoginCriterion.php (22)
- Dtos/UserSaveDto.php (134), UserUpdateDto.php (42), UserUpdateKeysDto.php (105),
  UserUpdateSettingsDto.php (45), UserUpdateInterestsDto.php (40),
  UserUpdateAuthDataDto.php (36), UserFilterCriteriaDto.php (85),
  ExtendableDto.php (52), Dtos/Contracts/ModelKeysDtoContract.php (7)
- Rules/MatchOldPassword.php (20), Rules/NoHtmlTags.php (18)

About 700 lines in total. The core BaseRepository, criteria, DTO and enum
plumbing this builds on is already ported: `api-go/core/repository.go`,
`api-go/core/criteria.go`, `api-go/core/dtos.go`, `api-go/core/enums.go`
(task 101002/101003) — read their exported API, do not re-read the PHP core.

## What to build

- `api-go/auth/user_repository.go`: the Go counterpart of UserRepository over
  `core.BaseRepository[auth.User]` — findByEmail, findByEmailOrFail,
  findOrCreate, search, the settings patch/put/set/update helpers,
  addInterestById/removeInterestById/updateInterests, updatePassword (fires
  PasswordChanged — the event struct is defined in task 101304; leave the
  dispatch point or define the struct now, decide and record),
  findByIdWithRelations. Every function takes context.Context so the tenant
  database flows through.
- `api-go/auth/dtos.go`: the user DTOs as Go structs implementing the core
  DtoContract / InstantiateFromRequest counterparts (the core dtos.go
  pattern): UserSaveDto, UserUpdateDto, UserUpdateKeysDto, UserUpdateSettingsDto,
  UserUpdateInterestsDto, UserUpdateAuthDataDto, UserFilterCriteriaDto,
  ExtendableDto, ModelKeysDtoContract.
- `api-go/auth/criteria.go`: the six criteria (AdditionalField equals/like/
  boolean, AssignableBy, HideServiceUsers, LastLogin) over the core Criterion
  interface (core.NewEqualCriterion and friends).
- `api-go/auth/rules.go`: MatchOldPassword and NoHtmlTags as validation rules
  (the framework `validation/rule` pattern; see the validation-and-input skill
  and notes §3).

## Contracts (port/CONTRACTS.md)

Add to `api-go/contracts/contracts.go` and document each:

- `Users` already exists (Find). The auth package IS the users package: in
  task 101304 the user service provides `contracts.Users` (Find by id →
  UserRef). Note it here so the provider task picks it up.
- Add `Categories` — the interface the categories package provides and auth
  calls: interest validation and category data for the user resources. Carry
  only the methods auth really needs (for example `Exists(ctx, ids []int64)
  (map[int64]bool, error)` and `Data(ctx, ids []int64) ([]CategoryRef,
  error)` with a small `CategoryRef` struct — id, name and whatever the
  CategoryResource renders). The categories package is not ported yet; until
  it is, `contracts.Use` answers the missing-provider error and the auth tests
  supply a fake (the contracts fake pattern).
- Add `ModelFields` — the interface the model-fields package provides and auth
  calls for the users' additional fields: reading a user's additional field
  values, writing them, and the visibility/filter metadata the user resources
  and filters need. Same fake-in-tests arrangement.

Record both new interfaces in the CONTRACTS.md "What lives here today" table.

## Go files to create or change

- api-go/auth/user_repository.go, api-go/auth/dtos.go,
  api-go/auth/criteria.go, api-go/auth/rules.go
- api-go/contracts/contracts.go — add Categories, ModelFields (and CategoryRef)
- port/CONTRACTS.md — the table rows
- port/packages/auth/deviations.md — append

## Tests

Go tests (package auth_test): the repository finds users by email, creates,
updates, patches, sets/patches settings, adds/removes interests, updates the
password; the criteria filter as the PHP ones do; the rules reject/accept as
the PHP ones do. The user repository's two-tenant check — a user of tenant a
is invisible to tenant b. The contracts fakes (fakeCategories,
fakeModelFields) follow the port/CONTRACTS.md test pattern. The PHPUnit tests
of these classes are ported with the handler and test tasks (101331-101336);
this task's tests are the direct service/repository tests.

## Deviations to record

- The categories and model-fields packages are not ported; the Contracts
  interfaces stand in and the tests fake them.
- Any core BaseRepository/criteria API difference from the PHP (the Go core is
  already the reference — match it, not the PHP internals).
- The PasswordChanged event dispatch point (defined in task 101304).