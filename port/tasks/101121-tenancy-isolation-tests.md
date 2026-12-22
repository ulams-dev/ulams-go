needs: 101120
gate: port/gates/go.sh tenancy
mode: yolo
commit: test(tenancy): port the tenant and storage isolation tests
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the integration-level isolation coverage: the tenant isolation test,
the storage isolation test and the Redis key purger test, scoped to what the
Go stack supports today.

## Already ported — do not recreate

- The registry, the pools, the `Identify` middleware and `tenancytest`:
  tasks 000030–000050. The host-gating tests: tasks 101115–101118.
- The provisioner, the lifecycle, the storage identity and the bucket
  provisioner: tasks 101104–101106.

## PHP to read (line counts verified with `wc -l`)

- `api/packages/tenancy/tests/Integration/TenantIsolationTest.php` (498)
- `api/packages/tenancy/tests/Integration/StorageIsolationTest.php` (268)
- `api/packages/tenancy/tests/Integration/RedisKeyPurgerTest.php` (38)

About 804 lines in total.

## Scope (the decision of this task)

`TenantIsolationTest` covers features of packages that are NOT ported yet
(tokens, learner insights, identity providers, SAML, SCIM, social login, LTI
keys, layout topics, LiaScript, interactive packages, course-builder
sessions, course-as-code endpoints). Port the TENANCY-LEVEL subset the Go
stack supports and record the deferred coverage as a deviation with the list
of unported features:

- tenants are served on their own hosts (the registry resolves each host to
  its tenant; an unknown host 404s — the RejectUnknownHost parity),
- data written on tenant a's database is invisible to tenant b (the
  per-tenant pools; `tenancytest.TwoTenants` provisions the databases),
- the tenant's identity (slug, hosts, status) comes from its own row,
- the platform API sees all tenants but answers only on platform hosts,
- the provisioning writes (env overrides, storage credentials, passport keys)
  stay on the tenant's row and never leak into another tenant's context.

`StorageIsolationTest` needs an object store: port it against the local disk
fallback (deviation 14) or a fake S3 (task 101106's seam) — the keys-work-on-
own-bucket property becomes "the tenant disk resolves to the tenant's bucket
and credentials"; record what you could not prove without a real store.

`RedisKeyPurgerTest` needs Redis: port it when the test environment has one
(check `port/compose.yml` and the committed test environment); skip with a
recorded reason when not.

## Go files to create or change

- `api-go/tenancy/isolation_test.go` — the tenant isolation subset
- `api-go/tenancy/storage_isolation_test.go`
- `api-go/tenancy/redis_purger_integration_test.go`

## Tests

The three files above. Every test uses a timeout (the isolation tests
provision real databases). Follow the skill §2.9 pattern for the two-tenant
setup (`tenancytest.TwoTenants`, `apiRequest` with the host set, `client.Do`).

## Deviations to record (append to port/packages/tenancy/deviations.md)

- The deferred TenantIsolationTest coverage: the list of unported-package
  features the PHP test exercises.
- The StorageIsolationTest scope without a real object store.
- The RedisKeyPurgerTest skip reason if Redis is absent from the test
  environment.