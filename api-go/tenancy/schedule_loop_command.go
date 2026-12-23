package tenancy

// The ulams:tenant:schedule-loop command: the long-lived per-minute
// scheduler with the replica lock (api/packages/tenancy/src/Console/
// ScheduleLoopCommand.php).
//
// The Go port is a thin wrapper over the framework's scheduler: one tick is
// the framework's schedule:run, which runs the due entries once, and the
// tenant-bound entries fan out per tenant themselves (tenancy.Schedule), so
// the tick needs no tenant. The per-domain process model of PHP —
// workers.sh starts one loop per domain — is replaced by the single-process
// scheduler plus the per-minute cache lock (deviations 15 and 54). The lock
// is the replica guard: two replicas must not tick the same minute twice.
//
// The signal trapping of PHP (SIGTERM, SIGINT and SIGQUIT set $stopping)
// maps to the context cancellation the framework delivers on SIGINT and
// SIGTERM (notes §9): the loop ends when the context ends.

import (
	"cmp"
	"context"
	"flag"
	"io"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/cache"
	"go.laravel.com/console"
	"go.laravel.com/date"
)

// ScheduleLoopCommand is the Go port of ScheduleLoopCommand: a long-lived
// scheduler for one domain that runs the scheduler in-process at the start
// of every minute, claiming each minute with a cache lock so that replicas
// do not tick twice.
type ScheduleLoopCommand struct {
	// SchedulerLock claims each minute with a cache lock so that replicas do
	// not tick the same minute twice (TENANCY_SCHEDULER_LOCK, on unless set
	// to false). When false, a single scheduler runs every tick.
	SchedulerLock bool
	// TenantSlug names the scheduler instance in the lock name when the
	// command runs without a tenant context (TENANT_SLUG, the PHP
	// ulams_tenancy.tenant_slug). Empty means the platform.
	TenantSlug string

	maxTime int
	once    bool
	lock    bool
}

func (*ScheduleLoopCommand) Name() string { return "ulams:tenant:schedule-loop" }

func (*ScheduleLoopCommand) Description() string {
	return "Run the scheduler of this domain every minute in one long-lived process"
}

// Flags declares the command's options, the PHP signature's {--max-time},
// {--once} and {--lock}.
func (c *ScheduleLoopCommand) Flags(flags *flag.FlagSet) {
	flags.IntVar(&c.maxTime, "max-time", 3600, "Exit after this many seconds (the supervisor starts it again with fresh code and config)")
	flags.BoolVar(&c.once, "once", false, "Run one scheduler tick now and exit")
	flags.BoolVar(&c.lock, "lock", false, "With --once, claim the minute with the shared lock first (workers.sh lean mode: one process ticks every domain each minute)")
}

// Run runs the loop. --once runs a single tick and exits; without it the
// command sleeps to the start of every minute and ticks, until --max-time
// seconds have passed or the context is canceled.
func (c *ScheduleLoopCommand) Run(ctx context.Context, con *console.Console) error {
	if c.once {
		if c.lock {
			// The PHP --once --lock path: claim the minute and run the tick,
			// and answer success whether this replica claimed it or not.
			_, _ = c.RunMinute(ctx, con, date.Now(ctx))

			return nil
		}

		return c.tick(ctx, con)
	}

	// The long loop. PHP traps SIGTERM/SIGINT/SIGQUIT and sets $stopping;
	// the framework cancels the command's context on SIGINT/SIGTERM instead
	// (notes §9), so the loop ends when the context ends.
	until := time.Now().Add(time.Duration(max(60, c.maxTime)) * time.Second)
	for ctx.Err() == nil && time.Now().Before(until) {
		if err := sleepUntilNextMinute(ctx); err != nil {
			return nil
		}
		// The PHP loop discards the tick's outcome: a failed tick does not
		// stop the loop, the next minute's tick runs.
		_, _ = c.RunMinute(ctx, con, date.Now(ctx))
	}

	return nil
}

// RunMinute runs the scheduler tick of the given minute unless another
// replica already claimed it, the PHP ScheduleLoopCommand::runMinute. It
// returns whether this process ran the tick. con receives the tick's output;
// nil discards it, the PHP NullOutput.
func (c *ScheduleLoopCommand) RunMinute(ctx context.Context, con *console.Console, minute time.Time) (bool, error) {
	claimed, err := c.claim(ctx, minute)
	if err != nil || !claimed {
		return claimed, err
	}

	// The tick's outcome is the PHP runMinute's discarded int: neither the
	// loop nor the --once --lock path fails on a failed tick.
	_ = c.tick(ctx, con)

	return true, nil
}

// claim takes the minute's lock in the shared cache, the PHP
// ScheduleLoopCommand::claim. The lock is deliberately not released: it
// expires after 90 seconds, so a replica a few seconds behind does not run
// the same minute again. SchedulerLock false (TENANCY_SCHEDULER_LOCK=false)
// means a single scheduler: every tick runs.
func (c *ScheduleLoopCommand) claim(ctx context.Context, minute time.Time) (bool, error) {
	if !c.SchedulerLock {
		return true, nil
	}

	name := "ulams:schedule-tick:" + c.slug(ctx) + ":" + minute.UTC().Format("200601021504")

	return cache.Lock(name, 90*time.Second).Acquire(ctx)
}

// slug names the scheduler instance in the lock name, the PHP
// config('ulams_tenancy.tenant_slug') ?: 'platform': the tenant of the
// context when the command runs on one tenant, the TENANT_SLUG value
// otherwise, and the platform when neither is set.
func (c *ScheduleLoopCommand) slug(ctx context.Context) string {
	if tenant, ok := From(ctx); ok {
		return tenant.Slug
	}

	return cmp.Or(c.TenantSlug, Platform)
}

// tick runs the framework scheduler's due entries once, the PHP
// ScheduleLoopCommand::tick: a fresh ScheduleRunCommand per tick, whose
// start time decides which events are due. Tenant-bound entries fan out per
// tenant themselves (tenancy.Schedule), so the tick needs no tenant.
func (c *ScheduleLoopCommand) tick(ctx context.Context, con *console.Console) error {
	if con == nil {
		con = console.New(nil, io.Discard, io.Discard)
	}

	app := laravel.ServicesOf[*laravel.App](ctx)

	return app.Call(ctx, con, "schedule:run")
}

// sleepUntilNextMinute waits until the start of the next minute, the PHP
// ScheduleLoopCommand::sleepUntilNextMinute. It returns the context's error
// when the context ends first — the signal trapping of PHP, which ends the
// loop through $stopping.
func sleepUntilNextMinute(ctx context.Context) error {
	next := time.Now().Truncate(time.Minute).Add(time.Minute)

	timer := time.NewTimer(time.Until(next))
	defer timer.Stop()

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}