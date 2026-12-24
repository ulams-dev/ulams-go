needs: 101310
gate: port/gates/go.sh auth
mode: yolo
commit: feat(auth): port the auth listeners, commands, seeders, the reset-password notification and the users export
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the `auth` package's listeners, console commands, seeders, the
reset-password notification and the users export. Read
`port/LARAVEL-GO-NOTES.md` §7 (events, listeners, durable or in-process,
scheduler) and §9 (commands) first. The inventory's "Events, listeners, jobs,
commands, schedule" section describes each.

## PHP to read (line counts verified with `wc -l`)

- Listeners/SendEmailVerificationNotification.php (30),
  CreatePasswordResetToken.php (44), RevokeUserTokens.php (34),
  EmailAnonymisation.php (21), RemoveUserSocialAccounts.php (23),
  MaskUserData.php (122)
- Console/Commands/CreateAdminCommand.php (86),
  DisarmLegacySocialPasswordsCommand.php (71),
  ExportTokenScopesCommand.php (38), PruneAgentAuditCommand.php (28),
  PruneDeviceAuthorizationsCommand.php (21), PruneLoginHandoffCommand.php (20)
- database/seeders/AuthPermissionSeeder.php (73), UserGroupsSeeder.php (20)
- Exports/UsersExport.php (80)
- resources/views/email-verified.blade.php (22)
- tests/Console/DisarmLegacySocialPasswordsCommandTest.php (118)

About 900 lines in total. The event structs are task 101303; the services are
tasks 101303-101308; the permission declarations are task 101301.

## What to build

- `api-go/auth/listeners.go`: the six listeners. Register them with
  `laravel.Listen` (in-process) or `laravel.ListenQueued` (durable) per the
  classification recorded in task 101303: SendEmailVerificationNotification and
  CreatePasswordResetToken are durable (queued mail); RevokeUserTokens,
  EmailAnonymisation, RemoveUserSocialAccounts and MaskUserData are
  in-process. MaskUserData replaces the non-guarded user columns with random
  values (the fakerphp equivalent — see the dependency note below).
- `api-go/auth/commands.go`: the six commands as `laravel.Command`
  implementations (CreateAdmin `ulams:admin`,
  DisarmLegacySocialPasswords `ulams:auth:disarm-legacy-social-passwords
  {--dry-run}`, ExportTokenScopes `ulams:tokens:export-scopes {--check}`,
  PruneAgentAudit `ulams:auth:prune-agent-audit {--days=}`,
  PruneDeviceAuthorizations `ulams:auth:prune-device-authorizations`,
  PruneLoginHandoff `ulams:auth:prune-login-handoff`), listed in
  `api-go/auth/commands/all.go` or the package's commands list.
- `api-go/auth/seeders.go`: AuthPermissionSeeder (the admin/tutor/student
  roles with the 27/9/7 permissions the inventory lists) and UserGroupsSeeder
  (the dev seeder). Use the `api-go/tags/seeders.go` / `api-go/core/seeders.go`
  pattern (permissions.Role/Permission, FirstOrCreate, role_has_permissions).
- `api-go/auth/notifications.go` (append): the ResetPassword notification is
  task 101303; the email-verified view (resources/views/email-verified.blade.php)
  becomes a Go mail view or a recorded deviation.
- `api-go/auth/users_export.go`: UsersExport — the Maatwebsite Excel export of
  users (id, names, age, gender, address, email, roles, status, onboarding,
  timestamps). Third-party: name the Go Excel candidate
  `github.com/xuri/excelize/v2` (MIT) and record it in
  `port/DEPENDENCIES.md` with its licence, or park the export in
  `port/packages/auth/deviations.md` if no maintained library is acceptable.
  The courses package's CSV export area uses it (route api/admin/csv/* maps to
  the users scope) — note that.

## Third-party dependency

- maatwebsite/excel → `github.com/xuri/excelize/v2` (MIT): record in
  port/DEPENDENCIES.md (module, version, licence, used by, why) or park.
- fakerphp/faker → the MaskUserData anonymisation: record a Go candidate
  (`github.com/bxcodec/faker/v3`, MIT) or hand-roll the per-column generators
  with the standard library; record the choice.

## Go files to create or change

- api-go/auth/listeners.go, api-go/auth/commands.go,
  api-go/auth/seeders.go, api-go/auth/users_export.go
- port/DEPENDENCIES.md — the excelize (and faker) rows, or the park note
- port/packages/auth/deviations.md — append

## Tests

Port tests/Console/DisarmLegacySocialPasswordsCommandTest.php (118, 6 methods
including dry-run) as a Go test (client.Command). Add: each listener fires and
does what the PHP one does (the mail listeners queue mail — mailtest; the
in-process ones write the DB); the prune commands delete the right rows; the
seeder is idempotent and grants the right permissions per role; the export
produces the rows. The two-tenant check — the audit/usage rows and the seeded
roles of tenant a are invisible to tenant b.

## Deviations to record

- The durable/in-process classification of each listener (one line each).
- The excelize and faker choices (recorded or parked).
- The email-verified view.