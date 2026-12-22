needs: 101119
gate: port/gates/go.sh tenancy
mode: yolo
commit: test(tenancy): port the platform API feature tests
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the two comprehensive platform API test suites: `PlatformApiTest` and
`PlatformTemplateApiTest`. The handler tasks (101115–101117) already carry
basic feature tests; this task completes the PHP coverage.

## Already ported — do not recreate

- The whole platform API: tasks 101115–101118. The basic feature tests and
  the host-gating tests: the same tasks.
- The test helpers (`tests.New`, `tenancytest.TwoTenants`, `apiRequest`,
  `setupTenant`): the skill §2.7–2.9 and the existing
  `api-go/tenancy/*_test.go` files.

## PHP to read (line counts verified with `wc -l`)

- `api/packages/tenancy/tests/Feature/PlatformApiTest.php` (329)
- `api/packages/tenancy/tests/Feature/PlatformTemplateApiTest.php` (147)
- `api/packages/tenancy/tests/TestCase.php` (53) — only to understand the
  test environment (providers, user model, tenant_slug null)

About 529 lines in total.

## What the suites cover (from the inventory)

`PlatformApiTest` (15 tests): 404 when the API is off / on a tenant host,
login + platform_admin, secrets never exposed, create queues the job +
operation (202), validation/conflict/resume, the job runs and records the
steps, a failed step is kept, the delete confirm, the delete job, the delete
failure, the env allow-list, the operations list/show, a scoped token needs
the platform scope, the meta advertises the API.

`PlatformTemplateApiTest` (7 tests): 404 when off / tenant host, login +
platform_admin, the template CRUD without exposing the settings, the invalid
templates, a tenant created from a template for a purpose is recorded, the
quota/reference/unknown-template refusals, a parent with derived tenants is
not deleted via the API.

## Go files to create or change

- `api-go/tenancy/platform_api_test.go` — port PlatformApiTest
- `api-go/tenancy/platform_template_api_test.go` — port
  PlatformTemplateApiTest
- Reuse the helper functions the handler tasks built; add the missing ones
  (a platform admin user with `platform_admin`, a scoped token, the meta
  check) following the skill §2.7 pattern.

## Tests

The two ported suites. The platform admin user lives in the PLATFORM
database (the platform host's connection); the bearer token is issued for it
with the passport package. The "scoped token needs the platform scope" test
uses the passport token scopes. The "meta advertises the API" test reads
whichever endpoint the PHP test checks (read PlatformApiTest for it). Every
test uses a timeout; the job-running tests use `client.Attempt` or the test
queue driver.

## Deviations to record (append to port/packages/tenancy/deviations.md)

- Any test whose PHP setup has no Go counterpart (the login flow, the meta
  endpoint) — record what you asserted instead.