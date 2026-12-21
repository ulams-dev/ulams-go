needs: 101006
gate: port/gates/go.sh core
mode: yolo
commit: test(core): port the remaining core tests
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the three PHPUnit test files that remain after the build tasks: the
criteria API test, the base controller test and the runtime dependencies
guard.

## PHP to read (line counts verified with `wc -l`)

- `api/packages/core/tests/Api/CriteriaApiTest.php` (150)
- `api/packages/core/tests/Features/BaseControllerTest.php` (139)
- `api/packages/core/tests/Features/RuntimeDependenciesTest.php` (49)

About 338 lines in total.

## What to port

- `CriteriaApiTest` (8 methods) — the criteria API through the mock
  ExampleEntity package (the Go fixtures from task 101003): pagination, the
  date/like/in/isNull/equals/period criteria, the PeriodDto. Go:
  `api-go/core/criteria_api_test.go`. The mock package's routes and
  controller are registered in the test app the way task 101003 set them up.
- `BaseControllerTest` (7 methods) — the envelope responses, the
  resource/paginator envelopes, the 201 on a recent create. The
  `UlamsBaseController` is replaced by the compat envelopes (task 101005):
  port the assertions against `compat.OK`/`compat.Error`/`compat.Paginated`
  and the core handlers, so the 201-on-create, the paginator meta envelope
  and the `sendResponseWithMeta` shape stay proven. Go:
  `api-go/core/base_controller_test.go`.
- `RuntimeDependenciesTest` (2 methods) — the PHP-repo guard script (no
  factory/Mockery usage in `src`). The Go counterpart is an import-boundary
  test: every `api-go/core` source file imports only the allowed set — the
  framework (`go.laravel.com/...`), the standard library, `app/compat`,
  `app/tenancy`, `app/passport`, `app/permissions`, `app/contracts`,
  `app/models` — and nothing else from `api-go`. Go:
  `api-go/core/imports_test.go`.

## Tests

The three files above. No new endpoints, so no new isolation test — the
criteria fixtures run on the tenant database the existing helpers bind.

## Deviations to record (append to port/packages/core/deviations.md)

- `RuntimeDependenciesTest` adapted from a repo-structure guard to an
  import-boundary test.
- `BaseControllerTest` assertions moved onto the compat envelopes and the
  core handlers (the UlamsBaseController has no Go type).