# auth package test speed (task 101341)

Goal: `port/gates/go.sh auth` (docker compose up + `go build ./...` + `go vet ./...` +
`go test ./auth/...`) under 15 minutes, with all `func Test` functions kept — none removed,
skipped or weakened.

## Measurements (step 1)

The auth package has **519** `func Test` functions. Before this work the full suite took
**~25–31 minutes** (~3s per test).

Probing (temporary `zz_speed_probe*_test.go` files, since removed) showed where the time went:

| Cost | Per test | Notes |
| --- | --- | --- |
| `tests.New` / `laraveltest.New` + `RefreshDatabase` | ~990ms once, ~13ms after | one-time app boot, not the bottleneck |
| `tenancytest.TwoTenants(t, client)` | **~1.4s** | creates **two** databases and runs the app's **44 migrations in each**, per test |

`TwoTenants` is the dominant cost: ~519 tests × ~1.4s ≈ 12 minutes of pure
create-database + migrate + drop-migrations, on top of the tests' own work. The tenant
**schema never changes between tests** — only the data does — so rebuilding it every test is
wasted effort.

bcrypt was already at the minimum in tests (`BCRYPT_ROUNDS=4`, set by `tests.New`), so no
change was needed there.

## Change (step 2)

New file **`api-go/auth/shared_tenants_test.go`** builds the two tenant databases **once per
package** (`sync.Once`) and reuses them:

- `twoTenants(t, client)` is a drop-in replacement for `tenancytest.TwoTenants`. It returns two
  tenants — one on `tenancytest.HostA`, one on `tenancytest.HostB` — each with its own tenant
  row in the platform database (created inside the test's transaction, so it rolls back with
  the test).
- The shared databases are built once (`sharedTenantPair` → `buildSharedTenant`): drop any
  database a previous run left, create a fresh one, run the 44 app migrations.
- Between tests the shared databases are **truncated** (`TRUNCATE … RESTART IDENTITY CASCADE`)
  so the next test starts from the same empty, freshly migrated schema. The table list is read
  fresh on every truncate (not cached at build time) because a few tests create tables the
  migrations do not carry — `categories`, `model_fields_values`, `notifications` — via
  `ensureTable`; those must be truncated too or their rows leak between tests. The `migrations`
  table is left alone (migrator bookkeeping, not test data).
- The tenant **pools are closed** in cleanup (`tenancy.PoolsFrom(ctx).Close()`), the way
  `tenancytest.TwoTenants` does. Without this the pools' connections to the shared databases
  accumulate across the package's tests until PostgreSQL answers
  `FATAL: sorry, too many clients already (SQLSTATE 53300)`.

All 472 `tenancytest.TwoTenants(t, client)` call sites in `api-go/auth/*_test.go` were switched
to the local `twoTenants(t, client)`, and the 14 now-orphaned `"app/tenancy/tenancytest"`
imports were removed. The shared `tenancytest` helper in other packages is untouched, and no
test or assertion was removed, skipped or weakened — every test still starts from a freshly
migrated, empty tenant schema; only the per-test create+migrate+drop is gone.

## Before / after (step 4)

| | Full `go test ./auth/...` | Result |
| --- | --- | --- |
| **Before** | ~25–31 min (~3s/test, 519 tests) | pass |
| **After** | **203s (~3.4 min)** (`-count=1`, all 519 tests) | pass |

The suite went from ~25–31 minutes to ~3.4 minutes — roughly a **8–9× speedup** — and the gate
(docker + build + vet + test) fits comfortably under the 15-minute budget: `port/gates/go.sh auth`
measured **241s** on a real run (`ok app/auth 232.344s`), well under the 900s limit, with all 519
tests passing.

## Reuse note

Other packages can reuse this pattern: build the tenant schema once per package, truncate
between tests, and close the tenant pools in cleanup. It lives in `api-go/auth/` here because
the task scopes the change to that package and leaves the shared `tenancytest` helper alone.