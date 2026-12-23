package tenancy

// The ulams:tenant:work-once command: one pass of background work for one
// domain, for hosts that cannot keep a long-lived process (api/packages/
// tenancy/src/Console/WorkOnceCommand.php).
//
// The Go port is a thin wrapper over the framework's queue:work: it runs the
// optional scheduler tick (ulams:tenant:schedule-loop --once), then
// queue:work --stop-when-empty with the given queues and connection, and
// exits. The --memory and --timeout flags have no worker-level counterpart
// in Go: a job's timeout comes from its JobOptions, and the Go worker does
// not enforce a memory limit (deviation 55).

import (
	"context"
	"flag"
	"strconv"

	laravel "go.laravel.com"
	"go.laravel.com/console"
)

// WorkOnceCommand is the Go port of WorkOnceCommand: run the scheduler tick
// and drain a queue once, then exit, for cron instead of long-lived workers.
type WorkOnceCommand struct {
	queues     string
	connection string
	timeout    int
	maxTime    int
	memory     int
	schedule   bool
}

func (*WorkOnceCommand) Name() string { return "ulams:tenant:work-once" }

func (*WorkOnceCommand) Description() string {
	return "Run the scheduler tick and drain a queue once, then exit (for cron instead of long-lived workers)"
}

// Flags declares the command's options, the PHP signature's {--queue},
// {--connection}, {--timeout}, {--max-time}, {--memory} and {--schedule}.
// The --timeout and --memory flags are accepted for command-line parity but
// have no worker-level counterpart in Go (deviation 55).
func (cmd *WorkOnceCommand) Flags(flags *flag.FlagSet) {
	flags.StringVar(&cmd.queues, "queue", "default,broadcast,video", "Comma-separated queues to drain, highest priority first")
	flags.StringVar(&cmd.connection, "connection", "", "Queue connection (default: the default connection)")
	flags.IntVar(&cmd.timeout, "timeout", 60, "Seconds a single job may run (no worker-level counterpart in Go: a job's timeout comes from its JobOptions)")
	flags.IntVar(&cmd.maxTime, "max-time", 50, "Stop taking new jobs after this many seconds")
	flags.IntVar(&cmd.memory, "memory", 256, "Memory limit of the worker in MB (no Go counterpart: the Go worker does not enforce a memory limit)")
	flags.BoolVar(&cmd.schedule, "schedule", false, "Run one scheduler tick before the queue (only on the line that runs every minute)")
}

// Run runs the optional scheduler tick, then drains the queue and exits. The
// PHP command answers FAILURE when the tick failed, whatever the worker did.
func (cmd *WorkOnceCommand) Run(ctx context.Context, c *console.Console) error {
	app := laravel.ServicesOf[*laravel.App](ctx)

	tickFailed := false
	if cmd.schedule {
		// The PHP $this->call('ulams:tenant:schedule-loop', ['--once' => true]).
		if err := app.Call(ctx, c, "ulams:tenant:schedule-loop", "--once"); err != nil {
			// the queue is still worth draining, but cron should see the failure
			c.Error("The scheduler tick failed.")
			tickFailed = true
		}
	}

	// The PHP queue:work call. The framework's queue:work takes the
	// connection as a positional argument and has no --timeout or --memory
	// flag: the job timeouts come from the jobs' JobOptions and the worker
	// does not enforce a memory limit (deviations).
	args := []string{"queue:work"}
	if cmd.connection != "" {
		args = append(args, cmd.connection)
	}
	args = append(args,
		"--queue="+cmd.queues,
		"--stop-when-empty",
		"--sleep=1",
		"--max-time="+strconv.Itoa(max(1, cmd.maxTime)),
	)

	err := app.Call(ctx, c, args...)

	if tickFailed {
		return console.Exit(1)
	}

	return err
}