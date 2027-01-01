needs: 101502
gate: port/gates/go.sh permissions
mode: yolo
commit: docs(permissions): record the events, policy and translations decisions
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Record the remaining decisions of the `permissions` package in
`port/packages/permissions/deviations.md`: the two events, the policy that
is never enforced, the service providers and the translation files. The
package has no jobs, no queued listeners, no artisan commands and no
scheduled tasks (the inventory confirms); this task writes no Go code unless
a decision turns out to need one.

## PHP to read (line counts verified with `wc -l`)

- `api/packages/permissions/src/Events/Permission.php` (31) — the abstract
  base event; the Go event structs were ported in 101502, read it to
  confirm the payload (user + role) and the dynamic `$role` property note
- `api/packages/permissions/src/Policies/PermissionsPolicy.php` (47)
- `api/packages/permissions/src/AuthServiceProvider.php` (20)
- `api/packages/permissions/src/UlamsPermissionsServiceProvider.php` (32)
- `api/packages/permissions/resources/lang/en/permissions.php` (11)
- `api/packages/permissions/resources/lang/pl/permissions.php` (11)

About 152 lines in total.

## Decisions to record (append to port/packages/permissions/deviations.md)

- **Events** (`PermissionRoleChanged`, `PermissionRoleRemoved`): dispatched
  synchronously with `event()` in the PHP (create: controller l.54; update:
  service l.72; delete: service l.60) and NO listener for either exists
  anywhere in `api/` — classification per `port/LARAVEL-GO-NOTES.md` §7
  "Durable or in-process": **in-process**, pure fan-out, nothing to lose on
  crash. The Go port defines the two event structs (101502) and dispatches
  them from the handlers (101503/101504) so the ported PHPUnit event
  assertions stay portable; no listeners are registered.
- **PermissionsPolicy**: registered for `UserAdmin` in
  `AuthServiceProvider.php:12-14` but never invoked in the request flow —
  authorization happens in the FormRequests' `Gate::check()`. The Go port
  uses `permissions.Require` route middleware (101503/101504); the policy is
  not ported.
- **Service providers**: `UlamsPermissionsServiceProvider` binds the service
  as a singleton, loads the routes and the translations;
  `AuthServiceProvider` registers the policy. The Go port has no container
  bindings: the service functions live in the package (101502), the routes
  register in `Package.Register` (101503/101504), the seeder registers in
  `Package.Register` (101505).
- **Translations** (`resources/lang/{en,pl}/permissions.php`): loaded under
  the namespace `permission` but never read at runtime —
  `PermissionsService.php:67` uses `__("Admin role cannot be updated")`
  without a namespace, and the error strings are hardcoded in the Go port.
  Not ported; record it.
- **Jobs, listeners, commands, schedule**: none exist in the package;
  nothing to port.

## Tests

No new tests; the gate builds, vets and runs the existing `permissions`
package tests.