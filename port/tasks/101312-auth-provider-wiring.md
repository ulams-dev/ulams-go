needs: 101311
gate: port/gates/go.sh auth
mode: yolo
commit: feat(auth): wire the auth package — middleware, rate limiters, schedule, bindings, policies and events
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Complete the `auth` package wiring: the service-provider equivalents that
attach the global middleware, define the named rate limiters, register the
schedule, bind the service and repository contracts, register the policies and
map the events to the listeners. Read `port/LARAVEL-GO-NOTES.md` §1
(registration), §2 (middleware, routes) and §7 (scheduler) first. The
inventory's route table and the "UlamsAuthServiceProvider" description name
everything.

## PHP to read (line counts verified with `wc -l`)

- UlamsAuthServiceProvider.php (144) — the boot() lines 100-127 (the global
  middleware prepend/attach, the schedule, the named rate limiters) and the
  `public array $bindings` (the six service contracts and four repository
  contracts).
- Providers/EventServiceProvider.php (45) — the event → listener map.
- Providers/AuthServiceProvider.php (38) — the policy registration.

About 225 lines in total. Everything they wire is already ported (tasks
101301-101311); this task only assembles it.

## What to build

- Complete `api-go/auth/package.go` Register (idempotent):
  - attach the global middleware: StripTokenPrefix (prepended to the kernel),
    then RecordAgentAudit and EnforceTokenScopes on every matched route (the
    PHP boot attaches them on match);
  - define the named rate limiters: `ulams-device-code` (10/min/IP),
    `ulams-device-token` (60/min/IP), `ulams-social-login` (30/min/IP),
    `ulams-social-exchange` (30/min/IP), `ulams-device-approve`
    (`ulams_auth.device_approve_per_minute`, default 5/min, per signed-in
    user) — the framework `rate` / `middleware.Throttle*` pattern;
  - register the schedule: `ulams:auth:prune-agent-audit` daily,
    `ulams:auth:prune-device-authorizations` hourly,
    `ulams:auth:prune-login-handoff` daily (the framework schedule pattern,
    notes §7);
  - register the policies (the task 101309 functions) with the routes'
    permission checks;
  - map the events to the listeners (the task 101311 listeners) — the
    EventServiceProvider equivalent;
  - the service/repository contract bindings: in Go the services are plain
    package functions, so the bindings become the contracts the package
    provides (contracts.Users from task 101303; note any the demo, courses or
    course-variants packages will consume).
- `api-go/auth/routes.go`: the route registration skeleton — the API group,
  the per-route middleware (passport.Auth, permissions.Require/RequireAny, the
  throttle limiters) the inventory's route table names. The handler tasks
  (101313 onward) add their routes here; this task lays the group and the
  middleware helpers they reuse.

## Go files to create or change

- api-go/auth/package.go (complete Register), api-go/auth/routes.go (skeleton)
- port/packages/auth/deviations.md — append

## Tests

Go tests (package auth_test): the package registers idempotently (Register
twice produces the same registrations); the named rate limiters answer the PHP
limits (a burst over the limit answers 429); the schedule lists the three
prune entries at the right frequencies; the global middleware run on a request
(the audit row is written, the token prefix stripped). The two-tenant check —
the rate-limit counters and audit rows of tenant a are invisible to tenant b.

## Deviations to record

- The PHP container bindings become Go package functions and contracts.
- The global middleware attachment order (StripTokenPrefix prepended, then
  RecordAgentAudit + EnforceTokenScopes on match).
- The schedule frequencies.