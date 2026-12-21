# Deviations: api-go/passport

Deliberate differences between the Go port (`api-go/passport/`) and the PHP
side (Laravel Passport v13, `laravel/passport` v13.9.0 in `api/`). Each entry
names the PHP behaviour, the Go behaviour, and why. Written for task
000060-auth-guarda (the data layer); later passport tasks append to this file.

## 1. The `users` table is the Laravel default schema, not the ulams schema

- **PHP** — the tenant databases' `users` table is created by
  `api/packages/core/database/migrations/2019_02_18_000001_ulams_create_users_table.php`
  (`first_name`, `last_name`, nullable `email`, `phone`, `is_active`,
  `password_reset_token`, profile columns, ...).
- **Go** — the scaffold's `users` table
  (`api-go/database/migrations/0001_01_01_000000_create_users_table.go`) is
  the Laravel default schema (`name`, `email`, `password`, `remember_token`),
  and `models.User` matches it. The passport package creates no second users
  model; the bearer-token guard (task 000060-auth-guardc) loads a user by id
  only.
- **Why** — the identity package ports the ulams users schema in a later task.
  Until then the passport data layer works against the scaffold schema; the
  oauth tables carry no foreign key to `users` in either codebase, so nothing
  else depends on the difference.

## 2. Client ids are generated as UUID v7, not v4

- **PHP** — Passport generates client ids with `Str::uuid()` (version 4) when
  it creates a client.
- **Go** — `passport.Client.ID` is a `uuid.UUID`; the framework generates a
  time-ordered version 7 UUID when the field is left zero on `model.Create`.
- **Why** — the framework's built-in key generation; the column type (`uuid`)
  and the stored format are unchanged, and version 7 keeps client ids
  time-ordered like the rest of the port's tables.