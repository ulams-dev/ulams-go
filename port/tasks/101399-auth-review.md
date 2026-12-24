needs: 101301 101302 101303 101304 101305 101306 101307 101308 101309 101310 101311 101312 101313 101314 101315 101316 101317 101318 101319 101320 101321 101322 101323 101324 101325 101326 101327 101328 101329 101330 101331 101332 101333 101334 101335 101336 101337 101338 101339 101340
gate: port/gates/go.sh && port/gates/file.sh port/packages/auth/review.md REVIEW-COMPLETE
mode: yolo
commit: docs(auth): review the auth port against the inventory
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Review the `auth` port: compare `api-go/auth/` with
`port/packages/auth/inventory.md` route by route, list what is missing,
and write `port/packages/auth/review.md`.

## What to check

- Every one of the 76 routes the inventory names exists with the same path,
  verb, middleware (`auth:api`, the throttle limiters, the token-scope and
  agent-audit middleware) and permission/policy: the public auth routes
  (register, login, logout, refresh, password forgot/reset, e-mail
  verification, social redirect/callback/exchange/complete, device code and
  token), the profile routes (me, update, auth-data, password, interests,
  settings, avatar, delete), the user token routes, the admin user routes,
  the admin group routes (list, tree, users, get, create, update, delete,
  members add/remove), the admin settings/interests/config routes, the
  device approval routes (show, approve, deny), the token usage summary and
  `GET /api/meta`.
- The tables: all 16 migrations carry every PHP column and index — the
  `users` extensions, `groups`, `group_user`, `pre_users`, `social_accounts`,
  `api_token_meta`, `agent_audit_log`, `device_authorizations`,
  `api_token_usage_daily`, `login_handoff_states`, `login_handoff_codes`.
- The models: the 12 models with their relations, casts and scopes; the
  `User` model extending the core user model.
- The JSON shapes: every resource (user, group, group tree, token, device
  request, usage summary, meta) matches the PHP field names; the compat
  envelopes and their messages.
- The services: UserService, AuthService, GroupService, TokenScopeService,
  PersonalAccessTokenService, DeviceAuthorizationService,
  LoginHandoffService, SocialAccountService — each with the same public
  methods and the same event emissions.
- The contracts: `contracts.Users` provided by auth; the consumed
  contracts (Categories, ModelFields, AdministrableConfig) wired through
  the contract registry.
- The middleware: token scope enforcement, agent audit, token prefix
  stripping, and the two others the inventory names; the rate limiters and
  the scheduled prune commands registered in the provider.
- The permissions: every declared permission with `permissions.Define`; the
  PermissionTableSeeder grants; the policies (UserPolicy, GroupPolicy,
  DeviceAuthorizationPolicy, token policies).
- The events and listeners: the durable/in-process classification per
  notes §7 recorded in deviations.md; the RevokeUserTokens listener.
- The commands: the three scheduled prune commands and
  DisarmLegacySocialPasswordsCommand.
- The tests: every PHPUnit test method of the 21 test files (279 methods)
  has a Go counterpart or a recorded deviation; the two-tenant isolation
  tests cover the auth endpoints.
- `port/packages/auth/deviations.md` exists and records every deliberate
  difference in the format the skill describes (PHP / Go / Why), including
  the Socialite-interface boundary, the Passport token translation, the
  event classifications, the throttle limiters and the `travel()`/clock
  translations.

## What to write

`port/packages/auth/review.md` (at least 20 lines): the route-by-route
comparison, the list of what is missing or divergent, and the confirmation
that deviations.md is complete. End the file with the line
`REVIEW-COMPLETE`.

Fix what the review finds inside `api-go/auth/` (the gate builds, vets
and tests the package); record any remaining deliberate difference in
deviations.md. Do not change the PHP code.