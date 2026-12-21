needs: 000050
gate: port/gates/go.sh tenancy
mode: yolo
commit: feat(tenancy): run the web server, queue worker and scheduler in one process
---
The Go API runs as one long-lived process. PHP needed php-fpm, Horizon, one queue worker per tenant and a scheduler loop under supervisor only because a PHP request cannot keep working after its response. Remove that limit: one binary serves HTTP, runs the queue worker pool and ticks the scheduler, and short background work runs in-process.

Read `port/LARAVEL-GO-NOTES.md` section 7 (including "Durable or in-process") and "Tenancy for package authors", then the bundled Laravel Go docs on queues, the scheduler, events and the application lifecycle (graceful shutdown). Read `api-go/tenancy/queue.go`, `run.go` and `schedule.go`.

Build:
1. One process. The default command that starts the API (`serve` or whatever `api-go` uses today) also starts the queue worker pool for all tenants and the scheduler loop (`schedule:work` behaviour), each in its own goroutine. Config flags `QUEUE_WORKER_IN_PROCESS` and `SCHEDULER_IN_PROCESS`, both default true, allow switching either off when the API runs as several replicas; the scheduler must still use its one-runner lock so two replicas never run a task twice. On SIGTERM: stop taking HTTP requests, stop pulling new jobs, wait for running jobs and background work up to a timeout from config (default 30 s), then exit.
2. `tenancy.Go(ctx, name, fn func(ctx context.Context) error)` in `api-go/tenancy/background.go`: runs `fn` in a goroutine bound to the tenant of `ctx` (via `tenancy.Run`), detached from request cancellation, with panic recovery, error logging with the tenant id and `name`, and tracking so shutdown (point 1) waits for it. Use it for in-process work that does not need to survive a restart.
3. Check that `laravel.Listen` (after-response) listeners keep the tenant of the dispatching request. If they do not, add a wrapper `tenancy.Listen(fn)` that captures the tenant at dispatch and runs the listener under `tenancy.Run`.
4. Update `port/LARAVEL-GO-NOTES.md`: in "Durable or in-process" name the helpers from points 2 and 3, and in "Running things" describe the one-process start and the two flags.

Tests: `tenancy.Go` started from a request to `a.test` writes only into tenant A's database after the response is sent; a panic inside it is recovered and logged; shutdown waits for a running `tenancy.Go` function; an after-response listener dispatched for `b.test` sees tenant B.
