needs: 101109
gate: port/gates/go.sh tenancy
mode: yolo
commit: feat(tenancy): port the schedule-loop and work-once commands
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the two cron-style commands: `ulams:tenant:schedule-loop` (the
long-lived per-minute scheduler with the replica lock) and
`ulams:tenant:work-once` (the cron replacement that drains the queue).

## Already ported — do not recreate

- `tenancy.Schedule` (the per-tenant scheduler fan-out) and the cache
  helpers: tasks 000030–000050 (deviation 15 describes the single-process
  scheduler).
- The framework's built-in `queue:work`, `schedule:run` and `schedule:work`
  commands and the `cache.Lock` API (notes §8, §9).

## PHP to read (line counts verified with `wc -l`)

- `api/packages/tenancy/src/Console/ScheduleLoopCommand.php` (119)
- `api/packages/tenancy/src/Console/WorkOnceCommand.php` (55)
- `api/packages/tenancy/tests/Feature/ScheduleLoopCommandTest.php` (110)
- `api/packages/tenancy/tests/Feature/WorkOnceCommandTest.php` (91)

About 375 lines in total.

## What the commands do (from the inventory)

- `ulams:tenant:schedule-loop {--max-time=3600 --once --lock}` — a
  long-lived scheduler for one domain: sleeps to the minute boundary, claims
  the minute with a 90 s cache lock `ulams:schedule-tick:<slug|platform>:<YmdHi>`
  (NOT released; skipped when `ulams_tenancy.scheduler_lock` is false or the
  store has no locks), then runs a fresh `ScheduleRunCommand`. Traps
  SIGTERM/SIGINT/SIGQUIT.
- `ulams:tenant:work-once {--queue=default,broadcast,video --connection
  --timeout=60 --max-time=50 --memory=256 --schedule}` — optional
  `ulams:tenant:schedule-loop --once`, then `queue:work --stop-when-empty
  --sleep=1 …`.

## The Go shape (the decision of this task)

One long-lived process already runs the scheduler and the queue worker
(`api-go/serve.go`); these commands serve cron-style hosts and multi-replica
deployments. Port both as thin commands over the framework's built-ins:

- `schedule-loop` keeps the per-minute cache lock (the replica guard is the
  point: two replicas must not tick the same minute twice) and runs the
  framework scheduler's due entries once per tick, fanned out per tenant with
  `tenancy.Schedule` where the entries are tenant-bound. The signal trapping
  maps to the context cancellation the framework already delivers (notes §9);
  record that.
- `work-once` runs the framework's `queue:work` with `--stop-when-empty` and
  the given queues/connection, plus the optional `--schedule` tick. The
  `--memory` flag has no Go counterpart — record it.

## Go files to create or change

- `api-go/tenancy/schedule_loop_command.go`, `api-go/tenancy/work_once_command.go`
- `api-go/tenancy/schedule_loop_command_test.go`,
  `api-go/tenancy/work_once_command_test.go`

## Tests

Port `tests/Feature/ScheduleLoopCommandTest.php` (6: one tick runs due
events in-process, only one replica per minute (cache lock), tenants do not
share a lock, the lock can be turned off, not-due events skipped, --once
--lock ticks once) against the test cache store, and
`tests/Feature/WorkOnceCommandTest.php` (4: drains the queue and exits, only
the given queues, an empty queue is not an error, the scheduler tick only
with --schedule) against the test queue driver. The loop command sleeps —
every test uses `--once` or a short `--max-time` and a test timeout so a hang
fails instead of stalling the loop.

## Deviations to record (append to port/packages/tenancy/deviations.md)

- The commands are thin wrappers over the framework's queue:work and
  scheduler; the per-domain process model of PHP is replaced by the
  single-process scheduler plus the per-minute lock (extends deviation 15).
- The `--memory` flag has no counterpart.
- The signal trapping maps to context cancellation.