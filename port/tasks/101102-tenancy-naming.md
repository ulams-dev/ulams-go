needs: 101101
gate: port/gates/go.sh tenancy
mode: yolo
commit: feat(tenancy): port tenant naming and support helpers
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the naming and support layer of the `tenancy` package: `TenantNaming`
(slug validation, resource-name patterns, the `.env.<host>` value map), the
Passport key-file permissions helper, the storage root hand-over helper, and
the `Tenant` model's URL methods.

## Already ported — do not recreate

- The `tenants` table, the `Tenant` model and the encrypted casts: tasks
  000030–000050 and 101101.
- `TenantContext` (`slug()`/`isPlatform()`): `tenancy.From(ctx)` reports the
  tenant of the context and no tenant on platform hosts. Verify the parity
  against `src/Support/TenantContext.php` (19) and record it; no new code
  unless the verification finds a gap.

## PHP to read (line counts verified with `wc -l`)

- `api/packages/tenancy/src/Support/TenantNaming.php` (192)
- `api/packages/tenancy/src/Support/TenantContext.php` (19) — parity check
- `api/packages/tenancy/src/Support/PassportKeyPermissions.php` (33)
- `api/packages/tenancy/src/Support/StorageOwnership.php` (42)
- `api/packages/tenancy/tests/Unit/TenantNamingTest.php` (160)
- `api/packages/tenancy/tests/Unit/PassportKeyPermissionsTest.php` (46)

About 492 lines in total.

## What TenantNaming does (from the inventory)

- `SLUG_PATTERN = '/^[a-z][a-z0-9]{1,29}$/'` and `RESERVED_SLUGS` (18 names:
  api, app, admin, www, storage, minio, ws, metrics, platform, default, test,
  postgres, docs, files, content, status, mail, cdn, assets).
- `Origin(host)` — scheme + host + optional non-default port.
- `AssertValidSlug`, `InheritableKeys` (keys of
  `ulams_tenancy.inherited_env`), `InheritedValues(tenant)` (platform defaults
  overlaid with the tenant's `env_overrides`), `Pattern(key, slug)`
  (`{slug}` substitution into the naming patterns).
- `NewTenantAttributes(slug)` — the full attribute set including a random
  40-character `db_password` and a `base64:`-prefixed random `app_key`.
- `EmailDomain`, `AdminEmail`, `BucketPublicURL(tenant)`, `EnvValue(value)`
  (dotenv quoting).
- `EnvValues(tenant)` — the full `.env.<host>` value map: inherited keys +
  AWS keys + COMMERCE_CHANNEL/SECRET + APP_NAME/APP_URL/APP_KEY/TENANT_SLUG/
  FRONTEND_URL/ADMIN_URL/DEMO_MODE/H5P_INTERNAL_TOKEN (an HMAC of app_key)/
  CONTENT_ORIGIN/DB_*/FILESYSTEM_DRIVER=s3/AWS_BUCKET/AWS_URL/REDIS_PREFIX/
  CACHE_PREFIX/HORIZON_PREFIX/MAIL_*/INITIAL_USER_*. Read the PHP file for
  the exact key list; it is the contract with the H5P service and the
  provisioner's env step.
- The config keys it reads (`ulams_tenancy.scheme`, `port`, `api_host`,
  `front_host`, `admin_host`, `content_host`, `email_domain`, `database`,
  `bucket`, `redis_prefix`, `storage_public_url`, `bucket_public_url`,
  `inherited_env`, `demo_password`) come from `src/config.php` (147) — read
  only the lines that define these keys. The full config merge is task
  101119; until then read the environment directly with the PHP defaults
  (`TENANCY_SCHEME` http, `{slug}.localhost`, `{slug}.app.localhost`,
  `{slug}.admin.localhost`, `{slug}.content.localhost`, `{slug}.ulams.app`,
  `ulams_{slug}`, `ulams-{slug}`, `ulams_{slug}_`,
  `http://storage.localhost`, null) and record that the consolidation lands
  in 101119.

## Go files to create or change

- `api-go/tenancy/naming.go` — the `TenantNaming` port as package-level
  functions and constants (Go has no static classes): `SlugPattern`,
  `ReservedSlugs`, `Origin`, `AssertValidSlug`, `InheritableKeys`,
  `InheritedValues`, `Pattern`, `NewTenantAttributes`, `EmailDomain`,
  `AdminEmail`, `BucketPublicURL`, `EnvValues`, `EnvValue`. The functions
  take the context they need for config reads.
- `api-go/tenancy/tenant.go` — add `APIURL`, `FrontURL`, `AdminURL` (via
  `Origin`).
- `api-go/tenancy/key_permissions.go` — `PassportKeyPermissions.Apply(dir)`:
  chmod `oauth-private.key` 0600, `oauth-public.key` 0640 (the modes Passport
  13 / league/oauth2-server 9 accept); missing files are skipped.
- `api-go/tenancy/storage_ownership.go` — `StorageOwnership.HandOver(dir)`:
  when running as root, chown the tenant storage directory recursively to the
  owner of the application storage path and apply the key permissions. In Go
  the process usually is not root; keep the root check and record that the
  hand-over is a no-op for non-root processes.
- `api-go/tenancy/naming_test.go` — port `tests/Unit/TenantNamingTest.php`
  (13 tests): port handling, resource-name derivation, demo slug length
  limit, unique secrets, env-value isolation, content-origin forms, bucket
  public URL pattern/fallback, H5P internal token, invalid slugs, dotenv
  quoting.
- `api-go/tenancy/key_permissions_test.go` — port
  `tests/Unit/PassportKeyPermissionsTest.php` (2 tests): key files get the
  accepted modes, missing files skipped.

## Tests

Port the two test files above. Plus a Go test: `NewTenantAttributes` produces
a valid slug set with unique secrets, and `EnvValues` of two tenants differ
in every tenant-specific key (the isolation property the PHP test checks).

## Deviations to record (append to port/packages/tenancy/deviations.md)

- `TenantContext` parity with `tenancy.From` (what you verified).
- Config reads go straight to the environment until task 101119 consolidates
  them into the package `Config`.
- `StorageOwnership.HandOver` is a no-op for non-root processes.
- Any difference in the dotenv quoting or the HMAC of the H5P internal token.