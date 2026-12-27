# Deviations: api-go/identity

Deliberate differences between the Go port (`api-go/identity/`) and the PHP
application's behaviour. Each entry names the PHP behaviour, the Go
behaviour, and why. Written for task 101401 (the identity data layer);
later tasks (services, handlers, routes, jobs, commands, tests) append to
this file.

## 1. The identity package imports app/auth directly

- **PHP** — the identity services call the auth package's user, group and
  token services through the container (`Ulams\Identity\Services\*` resolve
  `Ulams\Auth\Services\*`); the packages are separate Composer packages with
  no import rule between them.
- **Go** — the identity package imports `app/auth` directly instead of
  calling the auth surface through a `contracts` interface. The exception is
  the row `identity | app/auth` in the `port/CONTRACTS.md` exceptions table.
- **Why** — the auth surface identity calls is large (user lookup and
  creation, group membership, token issuance and revocation) and acyclic:
  the auth package imports no identity code, so a direct import cannot
  cycle. A contracts interface would only restate it.

## 2. The PostgreSQL audit triggers are created in the migration

- **PHP** — `2026_10_26_100100_create_identity_audit_tables` runs
  `DB::unprepared` for the `identity_audit_immutable()` function and the
  `identity_audit_no_change` / `identity_audit_no_truncate` triggers,
  guarded on `DB::getDriverName() === 'pgsql'`.
- **Go** — `api-go/identity/migrations/migrations.go` runs the same SQL
  through `db.From(ctx).Unprepared`, guarded on
  `db.From(ctx).Dialect() == db.Postgres`. The statements are idempotent
  (`CREATE OR REPLACE FUNCTION`, `CREATE TRIGGER`), so re-running them on an
  existing database changes nothing.
- **Why** — the trigger SQL is PostgreSQL-only; the Go migration carries the
  dialect check the PHP migration carries, so the append-only guarantee
  holds on the test and production PostgreSQL and is simply absent on other
  drivers, as in PHP.

## 3. Durable or in-process classification

The identity package queues no jobs in PHP: every `dispatch()` is synchronous
and every event is dispatched inline. The Go port keeps that shape — there
is no `jobs.go` and no queued listener.

- `Ulams\Auth\Events\AccountConfirmed` (dispatched by
  `AccountResolver::resolve`, `api/packages/identity/src/Services/
  AccountResolver.php`) — **in-process**: a synchronous event whose listeners
  send mail and record the audit row; a crash before the response only costs
  a recomputation of the same notification. The Go port dispatches it with
  `event.Dispatch` and `laravel.Listen` when the services task ports it.
- `Ulams\Identity\Events\SamlMetadataNeedsAttention` — **in-process**: the
  daily metadata refresh raises it when a change needs an administrator; the
  change is also in the audit trail and the provider's `last_error`, so a
  lost dispatch loses nothing durable. Same port shape as above.
- `identity:refresh-metadata` (daily at 03:30) and `identity:prune` (daily
  at 03:50), scheduled by `UlamsIdentityServiceProvider::boot` — **the
  scheduler**: the commands task ports them as `laravel.Command`s listed in
  the package's `Registrar.Commands` and schedules them with
  `app.Schedule`, wrapped in `tenancy.Schedule` so every tenant is visited,
  the way the PHP scheduler visits every tenant's queue.

## 4. The audit and session models let the framework stamp created_at

- **PHP** — `IdentityAudit`, `IdentitySession` and `SamlReplay` set
  `$timestamps = false`; the audit log service sets `created_at` explicitly
  when it appends a row, and the session service sets it on login.
- **Go** — the models define `CreatedAt` (and `EndedAt` on the session), so
  the framework stamps `created_at` on `model.Create` when it is zero. The
  services task may still set it explicitly; an explicit value is preserved.
- **Why** — the framework stamps only the timestamp fields a model defines;
  defining `CreatedAt` is the native way to get the same column filled, and
  the row ends up with the same value either way. `SamlReplay` defines no
  timestamp field at all, matching PHP exactly.

## 5. The append-only trigger required a change to the auth test helper

- **PHP** — the auth package's tests reset their tenant databases with
  `migrate:fresh`, which drops and recreates the tables; a TRUNCATE trigger
  never fires on a DROP.
- **Go** — the auth package's shared-tenant test helper
  (`api-go/auth/shared_tenants_test.go`) resets its shared tenant databases
  with one multi-table `TRUNCATE ... restart identity cascade`, which the
  `identity_audit_no_truncate` trigger refuses. The helper now disables the
  two `identity_audit` triggers around the truncate, re-enables them, and
  re-seeds the `identity_audit_head` row the truncate removed, so the shared
  database ends as a fresh migration leaves it.
- **Why** — the trigger is the append-only guarantee the PHP migration
  creates; the test helper is the only place that truncates every table, so
  the fix belongs there rather than in weakening the trigger.

## 6. Parity notes

- The UUID primary key of `identity_providers` is generated by the framework
  (a `uuid.UUID` ID field gets a UUID v7 on create), the way PHP's
  `HasUuids` trait generates one. The framework's uuid type is the standard
  library `uuid` package, so the models use it, not `github.com/google/uuid`.
- The `links` relation on `IdentityProvider` carries
  `model:"has_many,foreign_key=provider_id"`: the framework's convention
  would infer `identity_provider_id`, the PHP relation names `provider_id`.
- The seeder is registered as `identity:permissions` and runs through
  `db:seed`, the way the PHP `IdentityPermissionSeeder` runs through
  `php artisan db:seed`; every write is a find-or-create, so it is
  idempotent.
- The migrations guard on the table's (or column's) absence, so running them
  against a database the PHP application already migrated is a no-op.

## Not yet ported

- The identity services (`ProviderService`, `AccountResolver`,
  `IdentityAuditLog`, the SCIM services), the HTTP layer (providers, audit,
  SCIM endpoints), the two console commands, the events and their listeners,
  and the full PHPUnit port of the model behaviour (tasks 101422-101429).
- Swagger/OpenAPI annotations: the port has no OpenAPI layer yet; record the
  operationIds under this heading for a future OpenAPI task.