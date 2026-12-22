package core

// The core package's artisan commands
// (api/packages/core/src/Console and src/Observability/HeartbeatCommand.php).

import (
	"context"
	"flag"

	"go.laravel.com/console"
	"go.laravel.com/queue"

	"app/tenancy"
)

// ---------------------------------------------------------------------------
// csp-reports:prune (PruneCspReportsCommand.php)
// ---------------------------------------------------------------------------

// PruneCspReportsCommand is the Go port of PruneCspReportsCommand: it
// deletes the aggregated CSP violation reports that were not seen for a
// while. The retention comes from --days or the ulams.core.csp.retention_days
// setting (default 30).
//
// csp_reports is a tenant table. The PHP command runs inside each domain's
// scheduler loop, so every tenant is pruned daily; the Go port has one
// scheduler process, so the command visits every active tenant itself (the
// permissions:sync precedent) and sums the deleted rows
// (port/packages/core/deviations.md).
type PruneCspReportsCommand struct {
	days int
}

func (*PruneCspReportsCommand) Name() string        { return "csp-reports:prune" }
func (*PruneCspReportsCommand) Description() string { return "Delete aggregated CSP violation reports that were not seen for a while" }

// Flags declares the --days option, the PHP signature's {--days= }. Zero
// (the default) means "not given": the retention setting applies.
func (c *PruneCspReportsCommand) Flags(flags *flag.FlagSet) {
	flags.IntVar(&c.days, "days", 0, "Keep reports seen within this many days (default: ulams.core.csp.retention_days)")
}

func (cmd *PruneCspReportsCommand) Run(ctx context.Context, c *console.Console) error {
	days := cmd.days
	if days == 0 {
		days = ConfigFrom(ctx).Csp.RetentionDays
	}

	var total int64
	if err := tenancy.Each(ctx, func(ctx context.Context, tenant tenancy.Tenant) error {
		deleted, err := PruneCspReports(ctx, days)
		total += deleted

		return err
	}); err != nil {
		return err
	}

	c.Infof("Deleted %d CSP report row(s) older than %d days.", total, days)

	return nil
}

// ---------------------------------------------------------------------------
// ulams:heartbeat (HeartbeatCommand.php)
// ---------------------------------------------------------------------------

// HeartbeatCommand is the Go port of HeartbeatCommand: scheduled every
// minute, it records that the scheduler runs and dispatches a job through
// the queue that records that a worker runs (the ulams_heartbeat_age_seconds
// metric). The PHP runs it inside each domain's scheduler loop; the Go port
// has one scheduler process, so the heartbeat is process-level — the liveness
// it proves (the scheduler and the queue worker pool) is process-level in Go
// (port/packages/core/deviations.md).
type HeartbeatCommand struct{}

func (*HeartbeatCommand) Name() string        { return "ulams:heartbeat" }
func (*HeartbeatCommand) Description() string { return "Record the scheduler heartbeat and queue a job that records the queue heartbeat" }

func (*HeartbeatCommand) Run(ctx context.Context, c *console.Console) error {
	if err := HeartbeatBeat(ctx, HeartbeatScheduler); err != nil {
		return err
	}

	_, err := queue.Dispatch(ctx, QueueHeartbeatJob{})

	return err
}