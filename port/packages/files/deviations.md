# Deviations: api-go/files

Deliberate differences between the Go port (`api-go/files/`) and the PHP
application's behaviour. Each entry names the PHP behaviour, the Go
behaviour, and why. Written for task 101701 (the files package data layer:
the users-table migration, the models.User field and the permission
seeder); later tasks append to this file.

## 1. The seeder skips the Spatie permission cache

- **PHP** — `Ulams\Files\Database\Seeders\PermissionTableSeeder::run`
  (`api/packages/files/database/seeders/PermissionTableSeeder.php`) starts
  with `app()[\Spatie\Permission\PermissionRegistrar::class]->forgetCachedPermissions()`.
- **Go** — `files.SeedFilePermissions` does not invalidate any cache.
- **Why** — the Go permissions package invalidates its per-user cache on
  assignment, and the seeder runs against a database whose cache is empty,
  so the port skips it (the same note `api-go/core/seeders.go` and
  `api-go/permissions/seeders.go` carry).

## 2. No DatabaseSeeder wrapper

- **PHP** — the package's `DatabaseSeeder`
  (`api/packages/files/database/seeders/DatabaseSeeder.php`) only calls
  `PermissionTableSeeder::class`; the wrapper exists because Laravel's
  per-package seeder convention expects one.
- **Go** — the port registers `SeedFilePermissions` directly as the
  `files:permissions` seeder (`api-go/files/seeders.go`), with no wrapper.
- **Why** — the Go seeder list has one entry per seeder; a wrapper that
  calls one seeder adds nothing.

## 3. The migration is forward-only

- **PHP** — `AddAccessToDirectoriesToUsersTable::down`
  (`api/packages/files/database/migrations/2022_04_05_120000_add_access_to_directories_to_users_table.php`)
  drops the `access_to_directories` column.
- **Go** — `files/migrations` carries the `up` only: the guarded column
  add, no `down`.
- **Why** — the port's migrations are forward-only (the house rule every
  ported migration follows); a rollback that drops the column has no
  counterpart in the Go migrator.

## 4. models.User.AccessToDirectories is hidden from JSON

- **PHP** — the `access_to_directories` column is not in any files-package
  resource or in the core user resource's exposed fields; `FileService`
  reads it with `json_decode` and writes it back with `json_encode`
  (`api/packages/files/src/Http/Services/FileService.php`).
- **Go** — `models.User.AccessToDirectories` is a nullable
  `*db.JSON[[]string]` carrying `json:"-"`.
- **Why** — no endpoint returns the column, so a client cannot tell whether
  the field carries a json tag; hiding it keeps the model's JSON surface at
  the PHP one. The pointer is required because the column is nullable; the
  `db.JSON[[]string]` type is the framework's mapping for a json column
  (the identity package's `EmailDomains` uses the same shape).

## 5. Not yet ported

- The files package's HTTP layer (routes, handlers, the FileService
  directory-access logic) ports in a later task; this task ports the data
  layer only.
- Swagger/OpenAPI annotations: the port has no OpenAPI layer yet; record
  the operationIds for a future OpenAPI task once the HTTP layer ports.

## 6. The package listing in bootstrap/app.go

- **PHP** — the package's service provider registers the migration and the
  seeder when the application boots.
- **Go** — task 101701 added `files.New()` to `Options.Packages` in
  `api-go/bootstrap/app.go` itself; the orchestrator's listing step had not
  run yet when the task was executed.
- **Why** — the task's tests build the application through
  `bootstrap.Options()` (`app/tests`), so the package must be listed for
  its migration and seeder to register; the listing is the orchestrator's
  to keep, and this entry records that it was done here.