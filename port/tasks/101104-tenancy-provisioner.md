needs: 101103
gate: port/gates/go.sh tenancy
mode: yolo
commit: feat(tenancy): port the tenant provisioner and lifecycle
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the two central services of the `tenancy` package: `TenantProvisioner`
(the eleven provisioning steps, `syncRuntime`, `deprovision`, the commerce
channel and the storage-key rotation) and `TenantLifecycle` (prepare,
applyEnv, delete).

## Already ported — do not recreate

- The models, `StorageCredentials`, `TenantNaming`, the key-permission and
  ownership helpers: tasks 101101–101102.
- The contract interfaces (`BucketProvisioner`, `DatabaseProvisioner`,
  `DomainRegistry`, `StorageIdentityProvisioner`, `TenantCommandRunner`,
  `contracts.CommerceChannelProvisioner`): task 101103.
- `tenancy.Run`/`Each`, the registry and the pools: tasks 000030–000050.
- The passport package (`api-go/passport`): token issuing and verification.
  Check whether it exposes key-pair generation for the `passport_keys` step;
  if not, generate the RSA pair in the step and record it.

## PHP to read (line counts verified with `wc -l`)

- `api/packages/tenancy/src/Services/TenantProvisioner.php` (319)
- `api/packages/tenancy/src/Services/TenantLifecycle.php` (159)
- `api/packages/tenancy/src/config.php` (147) — only the lines defining
  `inherited_env`, `derived.max_per_parent` and the s3/storage_identity keys
  the two services read

About 625 lines in total. No PHPUnit test file belongs to these services
alone; CreateTenantCommandTest, CommerceChannelTest, DerivedTenantTest and
TenantTemplateTest are ported by tasks 101111–101114.

## TenantProvisioner

- `STEPS = [database, bucket, storage_identity, env, migrate, passport_keys,
  passport_client, permissions, commerce_channel, lti_keys, demo]`.
- `Provision(ctx, tenant, users, report)` — runs the unfinished steps in
  order, records each on the tenant (`MarkCompleted`), reports
  ('skipped'|'running'|'done') through the callback, sets status failed +
  `last_error` and rethrows on failure, exports the H5P config (task 101107
  builds the exporter — call it through an interface or a package-level
  function you declare now and implement later; do not import a type that
  does not exist yet), sets status active. The `commerce_channel` step is
  skipped WITHOUT recording when the commerce provisioner is disabled.
- `SyncRuntime(ctx, tenant, migrate)` — rebuilds the env file, the Passport
  keys and the H5P export for an already-provisioned tenant, optional
  migrate.
- `Deprovision(ctx, tenant, report)` — disables the commerce channel (best
  effort), drops the database, revokes the storage identity, deletes the
  bucket, removes the env file + H5P export.
- `CommerceEnabled`, `EnsureCommerceChannel(ctx, tenant) (string, error)`
  (creates or repairs the channel + a `whsec_`+random webhook secret, records
  the step, rewrites the env), `RotateStorageKey(ctx, tenant) (bool, error)`,
  `PruneStorageKeys(ctx, tenant) (bool, error)`.
- The step dispatch: in PHP every step shells out to a child
  `php artisan --domain=<host>` process. In Go the steps run IN-PROCESS on a
  tenant-bound context (`tenancy.Run`): `migrate` → the framework's migrator
  against the tenant pool (read the framework docs `migrations.md` and
  `db/migrate.go`; the `migrate` command takes `--database=<name>` for named
  connections — find the way to run the app's migrations on a tenant pool and
  record it), `passport_client` → the personal access client row,
  `permissions` → the permissions package's sync, `lti_keys` → the lti
  package's command when registered (skip when not — the package is not
  ported), `demo` → the `ulams:tenant:seed-demo` command (task 101114; skip
  when not registered yet). Record the whole in-process decision as one
  deviation.
- Passport keys: generate or restore `oauth-private.key`/`oauth-public.key`
  in the tenant storage dir with the key-permission modes (task 101102).

## TenantLifecycle

- `DELETE_STEPS = [database, bucket, env, redis]`.
- `Prepare(ctx, slug, options, redo)` — validates the slug and options,
  applies the template starting point for new tenants, creates or updates the
  registry row, forgets the steps that must rerun (env/demo on display
  changes, the `--redo` steps), throws the invalid-argument error otherwise.
- `ApplyEnv(ctx, tenant, set, unset)` — the allow-listed inheritable keys
  (`TenantNaming.InheritableKeys`), saves the encrypted overrides, syncs the
  runtime.
- `Delete(ctx, tenant, report, withDerived)` — deletes the derived children
  first (or refuses when `withDerived` is false and children exist),
  deprovisions, purges the Redis keys by prefix (`RedisKeyPurger`, task
  101103), deletes the upgrade-step rows and the tenant row, marks the
  derivation deleted.

## How the services reach their dependencies

The PHP container binds singletons; the Go port resolves the contracts from
the application: the package `Register` (task 101119 wires the real ones per
config; until then register the null/placeholder implementations the earlier
tasks declared) installs them, and the provisioner reads them with
`laravel.ServicesOf` / `contracts.Use` from the context it carries. Tests
install fakes with `laraveltest.OptionFunc` following `port/CONTRACTS.md`
("How a test supplies a fake").

## Go files to create or change

- `api-go/tenancy/provisioner.go`, `api-go/tenancy/lifecycle.go`
- `api-go/tenancy/provisioner_test.go`, `api-go/tenancy/lifecycle_test.go`

## Tests

Go tests with fake provisioners (the pattern of the PHP
`tests/Mocks/FakeTenantCommandRunner.php`, `FakeStorageIdentityProvisioner.php`
and `FakeCommerceChannelProvisioner.php` — read them, 45+63+43 lines):
the provisioning order and step recording, resume after a failure (the
finished steps are not rerun), the failure path (status failed + last_error,
the error rethrown), the commerce step skipped without recording when
disabled, `EnsureCommerceChannel` creates the `whsec_` secret and records the
step, `SyncRuntime` rebuilds, `Deprovision` order, `Prepare` template
starting point and the forget-rerun rules, `ApplyEnv` allow-list, `Delete`
with and without derived children.

## Deviations to record (append to port/packages/tenancy/deviations.md)

- The provisioning steps run in-process on tenant-bound contexts instead of
  child `php artisan --domain=` processes (one long-lived process; deviation
  11 already establishes Run/Each as the replacement — extend it).
- The mechanism you chose for the `migrate` step on a tenant pool.
- The passport key generation if the passport package does not expose it.
- The H5P export call site before task 101107 lands (declare-then-implement).