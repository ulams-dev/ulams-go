needs: 101308 101203
gate: port/gates/go.sh auth
mode: yolo
commit: feat(auth): port the auth policies, the config and the administrable-settings registration
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the `auth` package's policies, its config and the registration of its
six admin-editable settings. Read `port/LARAVEL-GO-NOTES.md` §6 (authn/z) and
§8 (config) first; read `port/packages/settings/deviations.md` §11 for the
AdministrableConfig arrangement.

## PHP to read (line counts verified with `wc -l`)

- Policies/UserPolicy.php (100), GroupPolicy.php (60), ApiTokenPolicy.php (60),
  DeviceAuthorizationPolicy.php (32)
- config.php (36)
- Providers/SettingsServiceProvider.php (36)

About 325 lines in total. The permissions package (`api-go/permissions`:
Can, HasRole, Require, RequireAny, Define) is task 000080; the settings
AdministrableConfigService is task 101203; the models and the permission
declarations are task 101301.

## What to build

- `api-go/auth/policies.go`: the four policies as Go functions encapsulating
  the permission + ownership logic the PHP policies carry (UserPolicy: view,
  viewAny, update, updateSelf, updateSettings, updateInterests, delete,
  impersonate; GroupPolicy: viewAny, view, create, update, delete, addMember,
  removeMember; ApiTokenPolicy: viewAny, create, view, update, delete,
  viewUsage, viewAudit, manage; DeviceAuthorizationPolicy: view, approve,
  deny). The framework has no policy abstraction — the handlers and the route
  middleware call these functions, or use permissions.Require/RequireAny where
  the check is a plain permission; record the approach. UserPolicy::isOwned is
  a TODO stub returning false in PHP — keep it false and record.
- `api-go/auth/config.go`: the `ulams_auth` config — the static values
  (superadmins, version, max_tokens_per_user, device_approve_per_minute,
  agent_audit_days, social_login.trusted_domains) from config.Env /
  config.From(ctx); the admin-editable values (registration,
  account_must_be_enabled_by_admin, auto_verified_email, return_url,
  socialite_remember_me, token_expiration_minutes) through the
  contracts.AdministrableConfig interface.
- `api-go/contracts/contracts.go`: add `AdministrableConfig` — the interface
  the settings package provides and auth calls: RegisterConfig(key, rules,
  public, readonly) and GetConfig(ctx, key) (and Set if a handler writes it).
  Document it; add the CONTRACTS.md table row.
- `api-go/settings/package.go`: provide the implementation —
  `contracts.Provide[contracts.AdministrableConfig](app, <adapter over
  AdministrableConfigService>)` in the settings Package.Register (the settings
  package is already ported; this is the one cross-package change).
- `api-go/auth/settings_provider.go`: the port of SettingsServiceProvider —
  register the six admin-editable settings (and the socialite client id/secret/
  redirect keys) through contracts.AdministrableConfig at Register time.

## Go files to create or change

- api-go/auth/policies.go, api-go/auth/config.go,
  api-go/auth/settings_provider.go
- api-go/contracts/contracts.go — add AdministrableConfig
- api-go/settings/package.go — provide it
- port/CONTRACTS.md — the table row
- port/packages/auth/deviations.md — append

## Tests

Go tests (package auth_test): each policy function answers the same as the PHP
policy for the cases the inventory names (owner vs non-owner, the permission
held vs not, the impersonate permission, the token owner vs token_manage);
the config reads the static values and the admin-editable values (with a fake
AdministrableConfig); the settings provider registers the six keys (idempotent).
The two-tenant check — the settings of tenant a do not leak to tenant b.

## Deviations to record

- The policies are Go functions, not a framework policy abstraction.
- UserPolicy::isOwned stays a false stub (the PHP TODO).
- The admin-editable settings go through contracts.AdministrableConfig; the
  settings package provides it.