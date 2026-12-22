needs: 101113
gate: port/gates/go.sh tenancy
mode: yolo
commit: feat(tenancy): port the demo, ensure-buckets and commerce-channel commands
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the three remaining tenant commands: `ulams:tenant:seed-demo`,
`ulams:tenant:ensure-buckets` and `ulams:tenant:commerce-channel`. The demo
command needs a settings contract — this task adds it.

## Already ported — do not recreate

- `TenantProvisioner.EnsureCommerceChannel`/`CommerceEnabled`: task 101104.
- The bucket provisioner: task 101106. The permissions package
  (`permissions.Assign`, `permissions.GivePermission`, the roles): task
  000080. The `core.UserRole` constants: task 101001 (`api-go/core/enums.go`).
- The command framework and the platform-only guard: notes §9, task 101111.

## PHP to read (line counts verified with `wc -l`)

- `api/packages/tenancy/src/Console/SeedTenantDemoCommand.php` (116)
- `api/packages/tenancy/src/Console/EnsureTenantBucketsCommand.php` (44)
- `api/packages/tenancy/src/Console/CommerceChannelCommand.php` (55)
- `api/packages/tenancy/tests/Feature/SeedTenantDemoCommandTest.php` (84)
- `api/packages/tenancy/tests/Feature/CommerceChannelTest.php` (177)
- `api/packages/settings/src/Support/DefaultLanguage.php` — only the
  GROUP/KEY/VALUES constants the demo seeder writes

About 476 lines in total.

## The settings contract (the decision of this task)

The demo seeder writes public settings through
`Ulams\Settings\Models\Setting` (updateOrCreate, type=text, public=true,
enumerable=true, sort=0): `global.companyName`, `global.language`,
`global.frontURL`, `theme.theme`, `theme.accent`. The settings package is
not ported yet. Add `contracts.Settings` to `api-go/contracts/contracts.go`
with only the methods the seeder calls (an upsert of a public, enumerable
setting: `Put(ctx, group, key, value string) error` or the shape the PHP
call needs — read `SeedTenantDemoCommand.php` first), following
`port/CONTRACTS.md`. The settings package provides the implementation in its
own task; until then `contracts.Use` answers the missing-provider error and
the tests supply a fake (the CONTRACTS.md pattern). Add the row to
`port/CONTRACTS.md`. Record the decision.

## What the commands do (from the inventory)

- `ulams:tenant:seed-demo {slug?}` — creates the demo users (admin/tutor/
  student roles from `core.UserRole`) and the public settings; refuses on
  the platform. Faker (`Faker\Factory`) supplies the demo first/last names —
  Go has no faker dependency: use a small built-in name list or math/rand
  and record it.
- `ulams:tenant:ensure-buckets` — `BucketProvisioner.Ensure` for the
  platform bucket (`filesystems.disks.s3.bucket`) and every tenant bucket.
  Platform only.
- `ulams:tenant:commerce-channel {slug?}` —
  `TenantProvisioner.EnsureCommerceChannel` for one or all active tenants;
  a no-op without a commerce provider. Platform only.

## Go files to create or change

- `api-go/tenancy/seed_demo_command.go`, `ensure_buckets_command.go`,
  `commerce_channel_command.go`
- `api-go/contracts/contracts.go` — add `Settings`
- `port/CONTRACTS.md` — add the row
- `api-go/tenancy/seed_demo_command_test.go`,
  `commerce_channel_command_test.go`

## Tests

Port `tests/Feature/SeedTenantDemoCommandTest.php` (4: demo users + public
settings created, the default language seeded/kept, an unknown language
refused, the platform refused) with a fake `contracts.Settings` provider,
and `tests/Feature/CommerceChannelTest.php` (9: the channel after the
permissions step, the code + secret reach the tenant env, the per-tenant
secret, skip-without-provider (not recorded), a rerun keeps the secret, the
unknown-tenant error, a provider failure marks failed and resumes at the
channel, delete disables the channel even when the provider is down, the
secret never in arrays/JSON, the upgrade step registered platform-scoped
every time) with a fake commerce provisioner. Every test uses a timeout.

## Deviations to record (append to port/packages/tenancy/deviations.md)

- The `contracts.Settings` interface stands in for the settings package
  until it is ported; the command answers the missing-provider error without
  it.
- The faker replacement (built-in names or math/rand).
- The demo account output if it differs from PHP's.