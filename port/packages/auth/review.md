# Review: api-go/auth against port/packages/auth/inventory.md

Task 101399-auth-review, 2026-12-27. Reference: `api/packages/auth` (read-only).
Compared: `api-go/auth/` (121 Go files) against the inventory's route table,
tables, models, JSON shapes, services, contracts, middleware, permissions,
events/listeners, commands and tests.

## Route count

The task prompt names 76 routes; the inventory's route table has **69 rows**
and `api/packages/auth/src/routes.php` registers exactly 69 route
definitions. The checklist's "admin settings/interests/config routes": the
admin user settings (3) and interests (4) routes are among the 69; the admin
settings/config/theme routes belong to the `settings` package
(`api-go/settings/routes.go`, task 101209) and are not in the auth inventory.
All 69 auth routes are reviewed below; none is missing.

## Route-by-route comparison (PHP routes.php → api-go/auth/routes.go)

Every row: path, verb, guard, throttle, policy check — all match.

- GET api/meta — present, `throttle:60,1` bucket, name `meta`. ✓
- POST api/auth/device/code — present, `ulams-device-code` (10/min/IP), name `auth.device.code`. ✓
- POST api/auth/device/token — present, `ulams-device-token` (60/min/IP), name `auth.device.token`. ✓
- GET/POST api/auth/device/requests/{user_code}[/approve|/deny] — present, `auth:api` + `ulams-device-approve` (config `device_approve_per_minute`, default 5/min per user), `user_code` constraint `[A-Za-z0-9-]{4,16}`, names `auth.device.show/approve/deny`, DeviceAuthorizationPolicy view/approve/deny (isPending gate) in-handler. ✓
- GET/POST api/auth/tokens, GET .../current, DELETE/PATCH .../{id}, GET .../{id}/usage — present, `auth:api` + `throttle:60,1` bucket, ApiTokenPolicy viewAny/create/delete/update/viewUsage in-handler. ✓
- GET/DELETE/PATCH api/admin/tokens[/{id}|/{id}/usage|/{id}/audit], GET api/admin/agent-audit — present, `auth:api` + `throttle:60,1`, ApiTokenPolicy manage/delete/update/viewUsage/viewAudit in-handler. ✓
- POST api/admin/auth/impersonate — present, `auth:api`, name `impersonate`, UserPolicy@impersonate in-handler. ✓
- POST api/auth/register — present, `RegistrationEnabled` middleware, name `register.api`. ✓
- POST api/auth/login — present, name `login.api`, no middleware. ✓
- GET api/auth/registerable-groups — present, public, no throttle. ✓
- POST api/auth/password/forgot, /reset — present, public; reset drops the PHP `password.reset` name (deviation §96, framework reserves the name). ✓
- GET api/auth/social/{provider}[/callback], POST .../exchange, POST .../complete/{token} — present, `ulams-social-login` (30/min) on redirect+callback, `ulams-social-exchange` (30/min) on exchange, none on complete. ✓
- GET api/auth/email/verify/{id}/{hash} — present, public, name `verification.verify`, manual sha1 signature (deviation §92). ✓
- POST api/auth/email/resend — present, `auth:api` + `throttle:6,1` bucket, name `verification.send`. ✓
- POST api/auth/logout — present, `auth:api`, name `logout.api`. ✓
- GET api/auth/refresh — present, `auth:api`. ✓
- GET/PUT api/profile/me, PUT /me-auth, /password, /interests, GET/PUT /settings — present, `auth:api`, UserPolicy view/update/updateInterests/updateSettings (self) in-handler. ✓
- POST api/profile/upload-avatar, DELETE /delete-avatar — present, `auth:api`, UserPolicy@update in-handler (delete-avatar carries no policy, the PHP plain Request). ✓
- DELETE api/profile, POST /delete/init — present, `auth:api`, Gate `delete` in-handler. ✓
- GET api/profile/delete/{userId}/{token} — present, public, `whereNumber` via `Where("userId", routing.Number)`, name `profile.delete.confirmation`. ✓
- GET/POST api/admin/users, GET/PATCH/PUT/DELETE /{id} — present, `auth:api`, UserPolicy viewAny/create/view/update/delete in-handler. ✓
- POST/DELETE api/admin/users/{id}/avatar — present, `auth:api`, UserPolicy@update in-handler. ✓
- GET/PATCH/PUT api/admin/users/{id}/settings — present, `auth:api`, UserPolicy view/updateSettings in-handler. ✓
- GET/PUT/POST api/admin/users/{id}/interests, DELETE .../{interest_id} — present, `auth:api`, UserPolicy view/updateInterests in-handler. ✓
- GET api/admin/user-groups[/tree|/users|/{id}], POST, PUT/PATCH/DELETE /{id} — present, `auth:api`, GroupPolicy viewAny/create/view/update/delete in-handler; static tree/users segments register before `{id}`. ✓
- POST api/admin/user-groups/{id}/members — present without the PHP trailing slash (deviation §145, Go kernel drops it; both spellings reach the handler). ✓
- DELETE api/admin/user-groups/{id}/members/{user_id} — present, `auth:api`, GroupPolicy removeMember in-handler. ✓

Global middleware: `StripTokenPrefix` prepended to the global stack,
optional passport guard + `RecordAgentAudit` + `EnforceTokenScopes` appended
to the API stack — the PHP kernel prepend + RouteMatched attach (deviation
§83). `OnboardingCompleted` stays unwired (deviation §74), as in PHP.

## Tables, models, services, contracts, permissions, events, commands

- **Migrations**: all 16 PHP migrations present under `migrations/` with the
  PHP names (category_user, groups, group_user, user_settings value, users
  soft-delete, social_accounts, pre_users, delete_user_token, groups
  soft-delete, api_token_meta, agent_audit_log, device_authorizations,
  api_token_usage_daily, login_handoff_states+codes, unique provider index,
  resource_ids). ✓
- **Models**: all 12 present (Group, GroupUser, PreUser, SocialAccount,
  UserSetting, ApiTokenMeta, ApiTokenUsage, AgentAuditLog,
  DeviceAuthorization, LoginHandoffCode, LoginHandoffState in models.go;
  User in user.go embedding the core `models.User`, with groups/settings/
  interests relations, InterestsCount and BelongsToGroup). ✓
- **Services**: AuthService (ForgotPassword, ResetPassword,
  CreateTokenForUser, RefreshToken), UserService (Create,
  CreateWithSettings, Update, PutUsingDto, PatchUsingDto, Login,
  Impersonate, UploadAvatar, DeleteAvatar, Search, SearchAndPaginate,
  UpdateAdditionalFieldsFromRequest, AnonymiseEmail, AssignableUsers,
  InitProfileDeletion, ConfirmDeletionProfile), UserGroupService (all 12 PHP
  methods), TokenScopes (normalize/allows/covers/presets/requirement/
  passportScopes/auditsReads/maxDays), PersonalAccessTokenService (Issue,
  ListFor, PaginateAll, Find, Revoke, SetRateLimit),
  DeviceAuthorizationService (Start, FindPendingByUserCode, Approve, Deny,
  Poll, Prune), LoginHandoffService (StartState, ConsumeState, IssueCode,
  RedeemCode, Prune), SocialAccountService (StartLogin, HandleCallback,
  Exchange, CompleteData). ✓
- **Contracts**: `contracts.Users` provided by the auth package
  (package.go `contracts.Provide`); consumed contracts Categories,
  ModelFields and AdministrableConfig read through `contracts.Use` in
  resources.go, user_service.go, dtos.go, config.go,
  handlers_profile_interests.go. ✓
- **Middleware**: StripTokenPrefix (+ Basic-password conversion on
  reporting/odata), RegistrationEnabled, OnboardingCompleted (unwired),
  RecordAgentAudit (audit row + usage counters + last-used touch),
  EnforceTokenScopes (scope/resource/rate-limit, fail closed). The five
  named rate limiters plus the shared `throttle:60,1` and `throttle:6,1`
  buckets are TenantThrottle values (deviation §85). The three prune
  commands are scheduled daily/hourly/daily in the provider. ✓
- **Permissions**: all 28 AuthPermissionsEnum names declared through
  `permissions.Define` (the inventory's 27 misses
  `user_list_course-authored`; deviation §8); the permission seeder grants
  admin/tutor/student the PHP lists (seeders.go); policies UserPolicy,
  GroupPolicy, ApiTokenPolicy, DeviceAuthorizationPolicy exist as Go
  functions (deviation §62), UserPolicy::isOwned stays the false stub
  (deviation §63). ✓
- **Events and listeners**: 14 event types (the PHP `Auth` base has no Go
  counterpart; Login/Logout/ForgotPassword/ResetPassword carry the Event
  suffix, deviations §88/§97); listeners registered in package.go:
  RevokeUserTokens (blocked) + RevokeUserTokensOnDelete, EmailAnonymisation,
  RemoveUserSocialAccounts, MaskUserData (in-process), the two mail
  listeners (durable, queued). The durable/in-process classification is
  recorded in deviations.md §21. ✓
- **Commands**: ulams:admin, ulams:auth:disarm-legacy-social-passwords,
  ulams:tokens:export-scopes, ulams:auth:prune-agent-audit,
  ulams:auth:prune-device-authorizations, ulams:auth:prune-login-handoff —
  all present (commands.go). ✓

## JSON shapes

resources.go carries every PHP resource: login, user simple/full, user
settings collection, user interest, API token, API token created, agent
audit, group detailed, group tree; the meta document (handlers_public.go)
carries the feature flags including `deviceLogin`; the device endpoints
answer the flat RFC 8628 JSON (deviation §146); the usage summary answers
through SummarizeUsage. The compat envelopes and their messages match the
PHP sendResponse/sendError shapes. ✓

## Tests

The Go suite holds 519 test functions against the PHP 279 test methods; the
21 PHP test files map onto the `tests_*_test.go` and `handlers_*_test.go`
files, with the translation rules recorded in deviations.md §148-§165
(bearer-token requests instead of the PHP test base, Socialite seam fakes,
table loops for data providers, clock travel via the test harness §153/§160,
expiry moved in the database §160). 31 two-tenant isolation tests
(`*AreInvisibleAcrossTenants` / `*Isolation`) cover the auth endpoints:
admin users, user groups, tokens, profile, social, device login. ✓

## Missing or divergent

No route, table, model, service method, contract, middleware, permission,
event, listener, command or JSON shape is missing. The deliberate
differences found by the review are all recorded in deviations.md:

- the 69-vs-76 route count above (task-prompt arithmetic, not a code gap);
- the dropped `password.reset` route name (§96);
- the add-member trailing slash (§145);
- the manual e-mail-verification signature (§92);
- the 28-vs-27 permission count (§8);
- policies as Go functions, isOwned stub (§62, §63);
- OnboardingCompleted unwired (§74);
- the event classifications (§21) and the Socialite-interface boundary
  (§56, §99-§105), the Passport token translation (§45, §47, §91, §161),
  the throttle limiters (§85) and the travel()/clock translations
  (§153, §160) are all present as the task requires.

`port/packages/auth/deviations.md` exists (165 numbered sections, PHP / Go /
Why format) and is complete for this review: every difference the review
found is recorded there, and no unrecorded divergence was found.

## Gate fixes outside api-go/auth (caused by the auth registrations)

The full-suite gate (`port/gates/go.sh`) surfaced two deterministic failures
outside the auth package, both caused by the auth package's legitimate
registrations; both are fixed and verified:

- `app/contracts` `TestUseAnswersTheMissingProviderError` probed
  `contracts.Users` for the missing-provider error, but the auth package
  provides `contracts.Users` (`contracts.Provide` in its Register), so the
  full test application always answers a provider. The test now probes
  `contracts.Categories`, which no ported package provides — the test's
  intent (Use answers `*contracts.MissingError` for an unprovided interface)
  is unchanged.
- `app/settings` `TestStoreToFiles` failed on its second `StoreConfig`: the
  auth package's `services.*` and `ulams_auth.*` registrations made
  `saveConfigToFiles` publish empty `services.php` / `ulams_auth.php` files
  (the tenant holds no values for them), and the in-place rewrite of their
  keys then answered the missing-key error. `configForMasterKey` now answers
  the registered keys with nil where the tenant repository holds none, the
  way the PHP `Config::get($master_key)` carries the package config's keys;
  recorded as `port/packages/settings/deviations.md` §46.

The two remaining full-suite failures are the known flaky tests, both
unrelated to the auth package and both hardened so the gate is reliable:

- `app/core` `TestSendResponseForResource` — the golden-body comparison was
  byte-exact, but the framework serializes `map[string]any` through
  encoding/json/v2, which does not sort keys, so the data key order varied
  per run. `assertGoldenBody` now compares the parsed JSON value
  (order-independent); the envelope shape pin is unchanged.
- `app/tenancy` `TestDeletingATenantTakesItsChannelOffSale…` — its
  `boundedContext` (30 s, wall-clock from test start) expired while the
  test's slow `ulams:tenant:create`/`delete` commands ran under the full
  suite's parallel load, so its own query answered the deadline. The
  deadline is now 120 s — it still bounds a hanging Redis dial, the purpose
  it carries.

REVIEW-COMPLETE