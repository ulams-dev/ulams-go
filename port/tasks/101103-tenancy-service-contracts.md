needs: 101102
gate: port/gates/go.sh tenancy
mode: yolo
commit: feat(tenancy): port the service contracts, templates, derivations and the redis purger
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the tenancy package's service contracts (the Go interfaces the
provisioner and the infrastructure services are written against), the
`TenantTemplates` and `TenantDerivations` services and the `RedisKeyPurger`.

## Already ported — do not recreate

- The models (`TenantOperation`, `TenantTemplate`, `TenantDerivation`,
  `TenantUpgradeStep`, `Tenant`), the migrations and `StorageCredentials`:
  task 101101.
- `TenantNaming`, the key-permission and ownership helpers: task 101102.
- `tenancy.Run`/`Each`/`Cache`/`Disk` and the registry: tasks 000030–000050.

## PHP to read (line counts verified with `wc -l`)

- `api/packages/tenancy/src/Services/Contracts/BucketProvisionerContract.php` (16)
- `api/packages/tenancy/src/Services/Contracts/CommerceChannelProvisionerContract.php` (25)
- `api/packages/tenancy/src/Services/Contracts/DatabaseProvisionerContract.php` (17)
- `api/packages/tenancy/src/Services/Contracts/DomainRegistryContract.php` (30)
- `api/packages/tenancy/src/Services/Contracts/StorageIdentityProvisionerContract.php` (38)
- `api/packages/tenancy/src/Services/Contracts/TenantCommandRunnerContract.php` (17)
- `api/packages/tenancy/src/Services/TenantTemplates.php` (96)
- `api/packages/tenancy/src/Services/TenantDerivations.php` (77)
- `api/packages/tenancy/src/Support/RedisKeyPurger.php` (82)

About 398 lines in total. No PHPUnit test file belongs to these services
alone; the command-level tests (TenantTemplateTest, DerivedTenantTest) are
ported by task 101113.

## The contracts (Go interfaces)

Five contracts stay inside the tenancy package (the demo, policy-lifecycle
and course-builder packages use `TenantCommandRunner` by importing
`app/tenancy` directly — it is a shared package): declare them in
`api-go/tenancy/contracts.go` as exported interfaces, each method taking
`ctx context.Context` first:

- `BucketProvisioner` — `Ensure(ctx, bucket) error` (create + anonymous
  read-only policy), `Delete(ctx, bucket) error` (all objects + bucket,
  missing ignored).
- `DatabaseProvisioner` — `Ensure(ctx, database, user, password) error`
  (idempotent role + database), `Drop(ctx, database, user) error`.
- `DomainRegistry` — `Add(ctx, host, values) error`, `Remove(ctx, host)
  error`, `IsRegistered(ctx, host) (bool, error)`, `StoragePath(ctx, host)
  (string, error)`.
- `StorageIdentityProvisioner` — `Ensure(ctx, slug, bucket, current)
  (*StorageCredentials, error)`, `Rotate(ctx, slug, bucket)
  (*StorageCredentials, error)`, `Prune(ctx, slug, keep) error`, `Revoke(ctx,
  slug) error`. A nil return means the driver manages no identities.
- `TenantCommandRunner` — `Run(ctx, host, arguments) (string, error)`; the
  Go implementation runs the command in-process for the tenant (task 101105
  builds it; this task only declares the interface). Register the default
  implementation as an application service in the package `Register` and
  export a resolver (`tenancy.CommandRunnerFrom(ctx)`) so the other packages
  can read it.

One contract crosses a package boundary: commerce-sylius implements the
commerce channel provisioner. Add it to `api-go/contracts/contracts.go` as
`contracts.CommerceChannelProvisioner` following `port/CONTRACTS.md` (name
after the providing package, plain data in the methods, no models):

- `Enabled(ctx) (bool, error)`
- `Ensure(ctx, tenantSlug, webhookURL, webhookSecret string) (string, error)`
  — idempotent channel creation, returns the channel code
- `Disable(ctx, tenantSlug) error` — off sale, orders kept

The tenancy package registers the null implementation (task 101105) with
`contracts.Provide[contracts.CommerceChannelProvisioner]`; a second `Provide`
from commerce-sylius replaces it, the way the PHP container's last binding
wins. Add the row to the "What lives here today" table in `port/CONTRACTS.md`.

## The services

- `api-go/tenancy/templates.go` — the `TenantTemplates` port: `Find(slug)`,
  `Save(ctx, slug, attributes)` (validates against `SLUG_PATTERN`
  `/^[a-z][a-z0-9-]{1,38}$/`, creates or updates, default name = humanised
  slug, `users` smallint, `env` encrypted) and `Delete(ctx, slug) (bool,
  error)`.
- `api-go/tenancy/derivations.go` — the `TenantDerivations` port:
  `Register(ctx, slug, parentSlug, purpose, reference, template, requestedBy)`
  (validates `PURPOSE_PATTERN` `/^[a-z][a-z0-9_]{1,31}$/` and the reference;
  the parent must exist and not itself be derived; one tenant per
  (parent, purpose, reference) — the same reference resumes; the slug must
  not serve another purpose; the quota `ulams_tenancy.derived.max_per_parent`
  (default 5, env `TENANCY_MAX_DERIVED_PER_PARENT`); replaces deleted rows;
  creates an ACTIVE row), `ActiveOf(ctx, parentSlug)` and `MarkDeleted(ctx,
  slug)` (status → deleted + deleted_at).
- `api-go/tenancy/redis_purger.go` — the `RedisKeyPurger` port:
  `Purge(ctx, prefix) (int, error)` — SCAN + DEL over the Redis databases
  (the default and the cache connection) for keys with the prefix, without
  the platform key prefix. Use the framework's `redis` package
  (`redis.From(ctx)`, `redis.Connection(ctx, name)`; go-redis/v9 is already
  in the dependency tree — no new module). A deployment without Redis
  answers zero, not an error; record that decision.

## Go files to create or change

- `api-go/tenancy/contracts.go`, `templates.go`, `derivations.go`,
  `redis_purger.go`
- `api-go/contracts/contracts.go` — add `CommerceChannelProvisioner`
- `port/CONTRACTS.md` — add the row
- `api-go/tenancy/templates_test.go`, `derivations_test.go`,
  `redis_purger_test.go`

## Tests

Go tests (the PHPUnit coverage arrives with the commands in task 101113):
template save/find/delete including the invalid-slug refusals and the
encrypted settings at rest; derivation registration — the quota, the same
reference resumes, one purpose per tenant, a derived tenant cannot be a
parent, `MarkDeleted` frees the quota and the reference; the purger against
the test Redis when one is configured and skipped (with a recorded reason)
when not. Every test that needs a running service uses a timeout so a hang
fails instead of stalling the loop.

## Deviations to record (append to port/packages/tenancy/deviations.md)

- The five tenancy-internal contracts are Go interfaces in the tenancy
  package, not container contracts; `TenantCommandRunner` is exported for the
  demo, policy-lifecycle and course-builder packages.
- `contracts.CommerceChannelProvisioner` carries plain data (tenant slug,
  URLs) instead of the `Tenant` model, per the contracts rule.
- The purger's behaviour without Redis.