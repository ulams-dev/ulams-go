# Laravel Go notes

Working notes for the port of the ULAMS API to Laravel Go (`api-go/`). Read this before
writing Laravel Go code. The framework is new here; never write its API from memory — copy
patterns from the bundled docs and from code that already compiles in `api-go/`.

## Finding the documentation

The bundled docs match the installed `go.laravel.com` version and need no network:

    cd api-go && bash .agents/skills/writing-laravel-go-apps/scripts/docs-path.sh

It prints the docs directory (for example `~/go/pkg/mod/go.laravel.com@v0.4.0/docs`). Read
the relevant page before using any subsystem. The skills under `.agents/skills/`
(`writing-laravel-go-apps`, `database-and-models`, `validation-and-input`,
`auth-and-authorization`, `queues-and-workflows`, `testing-laravel-go-apps`) point at the
right pages.

## Running things

- Build / vet / test from `api-go/`: `go build ./...`, `go vet ./...`, `go test ./...`.
- The gate is `port/gates/go.sh`: it starts the database, then runs build, vet and test.
- Console commands: `go run . <command>` (for example `go run . migrate`, `go run . route:list`).
- Database: `docker compose -f port/compose.yml up -d --wait` starts Postgres on
  `127.0.0.1:5433` (user `postgres`, no password). Databases: `ulams_port` (development)
  and `ulams_port_test` (tests).

## Database and testing

- `api-go/.env` and `api-go/.env.example` set
  `DATABASE_URL=postgres://postgres@127.0.0.1:5433/ulams_port`. `.env` is git-ignored;
  `.env.example` is committed.
- The test suite does not run against the development database. `laraveltest.RefreshDatabase`
  (set in `tests/tests.go`) takes the `DATABASE_URL` database, appends `_test`, and each test
  package borrows a numbered copy (`ulams_port_test_1`, `ulams_port_test_2`, ...) that it
  creates and migrates itself. The `postgres` user has permission to create databases.
- The gate exports nothing, so the test `DATABASE_URL` is committed in `tests/tests.go` (the
  `laraveltest.Env` map), not only in the ignored `.env`. Keep it there.
- Every test gets its own database in a transaction that rolls back. Never clean tables by
  hand; define schema in migrations. See `.agents/skills/testing-laravel-go-apps`.

## Decisions taken in the bootstrap (task 000010)

- The Inertia/React frontend was removed: `resources/`, `package.json`, `package-lock.json`,
  `tsconfig.json`, `vite.config.ts`, `node_modules/`, the welcome handler/route/test, and the
  Inertia middleware and `Views` option from `bootstrap/app.go`. The app is a JSON API only.
  The framework renders HTML error pages from built-ins, so no views are needed.
- The `inertia-frontend` skill is kept under `.agents/skills/` as harmless reference even
  though the app has no frontend.
- `INERTIA_SSR` and `VITE_REVERB_*` were removed from `.env`/`.env.example`. The framework's
  config still reads `INERTIA_SSR` (default `false`) and `REVERB_*`, which remain.

## Open points

- Multi-tenancy: the scaffold uses a single `DATABASE_URL`. Later tasks
  (`000030-tenancy-registry`, `000040-tenancy-connections`) add per-tenant databases resolved
  from the request host. The test `DATABASE_URL` in `tests/tests.go` hardcodes one database
  and will need to adapt (per-tenant test databases) when tenancy lands.
- `routes/channels.go` (one broadcast channel) and the Reverb/broadcast config remain from the
  scaffold. Decide per package whether broadcasting is needed.