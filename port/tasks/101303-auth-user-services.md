needs: 101302
gate: port/gates/go.sh auth
mode: yolo
commit: feat(auth): port the user and auth services and the auth event structs
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the `auth` package's user and authentication services and the event
structs they dispatch. Read `port/LARAVEL-GO-NOTES.md` §7 (events, listeners,
durable or in-process) and §8 (mail) first. The inventory's "Services" section
describes each method; read it for the behaviour, not the whole file.

## PHP to read (line counts verified with `wc -l`)

- Services/UserService.php (308), Services/AuthService.php (81)
- Services/Contracts/UserServiceContract.php (64), AuthServiceContract.php (17)
- Events/Auth.php (29), AccountConfirmed.php (9), Login.php (7),
  Impersonate.php (7), AccountDeletionRequested.php (26), ForgotPassword.php
  (21), ResetPassword.php (7), PasswordChanged.php (7), AccountRegistered.php
  (22), AccountDeleted.php (7), AccountBlocked.php (7), Logout.php (7),
  AccountMustBeEnableByAdmin.php (32), UserAddedToGroup.php (7),
  UserRemovedFromGroup.php (7)
- Notifications/ResetPassword.php (30)

About 660 lines in total. The user repository, DTOs, criteria and rules are
task 101302; the models are task 101301.

## What to build

- `api-go/auth/user_service.go`: UserService — create, createWithSettings,
  update, putUsingDto, patchUsingDto, login, impersonate, uploadAvatar/
  deleteAvatar (the storage calls; the avatar file processing itself is task
  101317), search/searchAndPaginate (via the repository),
  updateAdditionalFieldsFromRequest (via contracts.ModelFields),
  anonymiseEmail, assignableUsersWithCriteria, initProfileDeletion,
  confirmDeletionProfile. Every function takes context.Context.
- `api-go/auth/auth_service.go`: AuthService — forgotPassword (timing
  equalisation sleep), resetPassword, createTokenForUser (Passport token via
  `passport.Issue`; the expiry is `passport.PersonalAccessTokensExpireIn`, set
  before the call the way the passport package documents), refreshToken.
- `api-go/auth/events.go`: the event structs above as Go types (plain data —
  the user id, the return URL, the token). The PHP events are dispatched
  synchronously with `event(new …)`; in Go they are `event.Dispatch(ctx, …)`
  with `laravel.Listen`/`laravel.ListenQueued` listeners (task 101308). The
  User model boot events (AccountDeleted, AccountBlocked) and the group events
  (UserAddedToGroup, UserRemovedFromGroup) are defined here too so every later
  task can dispatch them.
- `api-go/auth/notifications.go`: the ResetPassword notification (mail) —
  the framework `mail.Message`/`notification.Notification` pattern; the reset
  URL is built from the event's return URL or the front's password.reset page.
- Provide `contracts.Users` (Find by id → UserRef) from the auth package in
  the package Register (the users package IS auth); note it in CONTRACTS.md.

## Durable or in-process (notes §7)

Record each in port/packages/auth/deviations.md as one line (PHP class,
durable or in-process, reason):

- SendEmailVerificationNotification (mail) — durable (queued mail).
- CreatePasswordResetToken (mail) — durable (queued mail).
- RevokeUserTokens, EmailAnonymisation, RemoveUserSocialAccounts,
  MaskUserData — in-process (fast DB writes, recomputable).
- RecordAgentAudit::terminate — in-process (append-only log, cheap to lose).

(The listeners themselves are task 101308; the classification is recorded
here so the decision is made once.)

## Go files to create or change

- api-go/auth/user_service.go, api-go/auth/auth_service.go,
  api-go/auth/events.go, api-go/auth/notifications.go
- api-go/auth/package.go — register the event listeners' placeholders and the
  contracts.Users provider (the listeners themselves land in 101308).
- port/CONTRACTS.md — the contracts.Users provider row.
- port/packages/auth/deviations.md — append the durable/in-process lines.

## Tests

Go tests (package auth_test), direct service calls via client.Context():
create/update/patch a user (the AccountConfirmed dispatch on auto-verified
email change), login (wrong password fails, the Login event fires),
impersonate, forgotPassword/resetPassword (the token is set and cleared),
initProfileDeletion/confirmDeletionProfile (the delete_user_token round-trip,
the soft delete). Use eventtest to assert the dispatched events. The two-tenant
check — a user created in tenant a is not found in tenant b. The PHPUnit tests
of these services are ported with the handler and test tasks (101331-101336).

## Deviations to record

- The events are dispatched with event.Dispatch and the listeners registered
  with laravel.Listen/ListenQueued (task 101308); the PHP synchronous
  `event(new …)` has no Go equivalent.
- The avatar upload/delete storage calls are stubbed until task 101317.
- The contracts.Users provider (auth provides it).