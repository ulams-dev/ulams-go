needs: 000050
gate: port/gates/go.sh passport
mode: yolo
commit: feat(passport): add oauth models, test migrations and dependency record
---
Finish the data layer of `api-go/passport/` (Go package `passport`): the models and migrations for the tables Laravel Passport uses in the tenant database, and the third-party dependency record. A previous attempt left partial work in the working tree: `api-go/passport/models.go` (AccessToken and Client models) and `github.com/golang-jwt/jwt/v5 v5.4.0` in `api-go/go.mod` and `go.sum`. Fix and complete it; do not start over.

This task builds only the data layer and proves it works. The verification logic comes in task 000060-auth-guardb, the middleware in 000060-auth-guardc.

PHP reference — read these files; do not invent columns:
- api/database/migrations/2016_06_01_000002_create_oauth_access_tokens_table.php (64 lines)
- api/database/migrations/2016_06_01_000004_create_oauth_clients_table.php (66 lines)
- api/database/migrations/2026_10_08_140000_upgrade_oauth_clients_to_passport_13.php (159 lines) — the final column set of `oauth_clients` is the base migration plus this upgrade.
- api/packages/core/database/migrations/2019_02_18_000001_ulams_create_users_table.php (47 lines) — the `users` table of the PHP tenant databases, for reference only.

Build:
1. Verify and correct `api-go/passport/models.go`: `AccessToken` and `Client` must map every column of the final PHP schema, with the PHP column names and types. The framework panics on columns a model does not map.
2. Users: do not create a second users model. The scaffold already has `models.User` (api-go/models/user.go) and a users migration (api-go/database/migrations/0001_01_01_000000_create_users_table.go); the guard loads a user by id only. Record in `port/packages/passport/deviations.md` that the Go scaffold `users` table is the Laravel default schema, not the PHP ulams users schema, until the identity package ports it.
3. Migrations: add forward-only Go migrations that create `oauth_access_tokens` and `oauth_clients` with the PHP column names, following the existing files in `api-go/database/migrations/` (`schema.Create`, listed in `migrations.All`). `bootstrap.Options()` passes `migrations.All` to the framework and `tenancytest.TwoTenants` runs exactly those migrations in both tenant databases, so the tenant databases get the tables.
4. Dependency record: create `port/DEPENDENCIES.md` with an entry for `github.com/golang-jwt/jwt/v5` v5.4.0, licence MIT, used by `api-go/passport` to verify Passport RS256 JWTs. Keep the module in go.mod; task 000060-auth-guardb imports it.

Tests — the gate fails when `api-go/passport` has no `*_test.go`:
- A smoke test that provisions two tenants with `tenancytest.TwoTenants` (api-go/tenancy/tenancytest/tenancytest.go; see the tests in api-go/tenancy/ for how tests run code in a tenant context), inserts an `AccessToken` and a `Client` row through the models in a tenant context, reads them back and asserts the values. This proves the migrations run in the tenant databases and the models map the columns.

Before you stop, run the gate: port/gates/go.sh passport