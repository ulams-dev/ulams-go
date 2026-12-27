needs: 000030 000040 000050 000060 000070 000080 000090 000100 101001 101301
gate: port/gates/go.sh identity
mode: yolo
commit: feat(identity): port the identity migrations, models, permission enum and seeder
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the `identity` package's migrations, models, permission enum and
permission seeder. This is the first task of the package: it creates the
`api-go/identity/` skeleton, registers it in `api-go/bootstrap/app.go`,
declares the three permissions and adds the CONTRACTS.md exception row that
lets the package import `app/auth` directly (identity calls the auth
user/group/token services without a contracts interface; auth imports no
identity code, so there is no cycle).

## Tables and models (from the inventory)

- `identity_providers` (UUID PK): slug, name, protocol (oidc/saml), enabled,
  email_domains json, trust_email, jit_enabled, default_role, oidc json,
  oidc_client_secret (encrypted), oidc_secret_hint, last_login_at, last_error,
  saml json, saml_idp_certs json, saml_sp_key/cert (encrypted),
  saml_sp_next_key/cert, metadata_refreshed_at, scim_user_id (unique),
  scim_group_roles json. Hidden: oidc_client_secret, saml_sp_key,
  saml_sp_next_key. Method `ownsDomainOf(email)` (case-insensitive domain
  match). Constants OIDC='oidc', SAML='saml'.
- `identity_links`: provider_id FK cascade, user_id FK→users cascade, subject,
  email_at_link, linked_via (jit/email_trust/scim). Unique (provider_id,
  subject) and (provider_id, user_id).
- `identity_audit` (no timestamps): actor, actor_id, provider_id, action,
  subject_type, subject_id, data json, ip, user_agent, request_id, created_at,
  prev_hash, hash. Append-only via PostgreSQL triggers
  `identity_audit_no_change`/`identity_audit_no_truncate`; the companion table
  `identity_audit_head` (no model, raw DB, lockForUpdate) serialises writers.
- `identity_sessions`: provider_id FK, user_id FK, token_id (unique), name_id,
  name_id_format, session_index, created_at, ended_at, logout_request_hash,
  logout_return_to.
- `identity_external_ids`: provider_id FK, resource_type (user/group),
  local_id, external_id, user_name, user_name_key, source, meta json,
  deleted_at (manual tombstone — NOT the SoftDeletes trait; queries filter
  `whereNull('deleted_at')`).
- `saml_replays`: provider_id FK, id_hash, expires_at. Unique (provider_id,
  id_hash).

## Migrations (5, in order; guard on table absence)

- 2026_10_26_100000_create_identity_providers_table.php (60)
- 2026_10_26_100100_create_identity_audit_tables.php (64) — seeds the head
  row; on PostgreSQL creates the immutable trigger function and two triggers.
- 2026_10_28_100000_add_saml_to_identity_providers.php (69)
- 2026_11_02_100000_create_scim_tables.php (54)
- 2026_11_03_100000_add_scim_group_roles_to_identity_providers.php (25)

The trigger SQL is PostgreSQL-only; the Go migration must run it conditionally
(the tests run on PostgreSQL, so the triggers must work there).

## PHP to read (line counts verified with `wc -l`)

- database/migrations/*.php (5 files, 272 lines, listed above)
- src/Models/IdentityProvider.php (73), IdentityLink.php (30),
  IdentityAudit.php (33), IdentitySession.php (28), ExternalId.php (37),
  SamlReplay.php (24)
- database/seeders/IdentityPermissionSeeder.php (20)
- src/Enums/IdentityPermissionEnum.php (21)

About 538 lines in total.

## What to build

- api-go/identity/package.go — Register (idempotent); `permissions.Define` the
  three permissions (identity_provider_manage, identity_audit_read,
  identity_scim_manage, guard api) and the IdentityPermissionEnum constants.
- api-go/identity/migrations/migrations.go — the five migrations.
- api-go/identity/models.go — the six models with columns, casts, hidden
  fields and `ownsDomainOf`.
- api-go/identity/seeder.go — findOrCreate the three permissions and give them
  to the admin role.
- api-go/bootstrap/app.go — add identity to the Packages list.
- port/CONTRACTS.md — the exception row: identity imports app/auth directly.
- port/packages/identity/deviations.md — create it; record the app/auth import
  exception and the durable/in-process classification (no queued jobs;
  AccountConfirmed and SamlMetadataNeedsAttention are synchronous in-process;
  the two scheduled commands go to the scheduler).

## Tests

Migration and model smoke tests: each migration runs, each model round-trips,
the audit triggers refuse UPDATE/DELETE on PostgreSQL. A two-tenant isolation
smoke test: a provider created in tenant a is invisible to tenant b. The full
PHPUnit port of the model behaviour happens in tasks 101422-101429.

## Deviations to record

- The identity package imports app/auth directly (new CONTRACTS.md exception
  row) instead of a contracts interface: the auth surface it calls is large
  and acyclic.
- The PostgreSQL audit triggers are created in the migration; the Go migration
  handles the PostgreSQL-only SQL.