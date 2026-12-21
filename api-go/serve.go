package main

import (
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"net"
	"os"
	"os/signal"
	"strconv"
	"sync"
	"syscall"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/console"
	"go.laravel.com/db"
)

// runOneProcess runs the API as one long-lived process: the HTTP server, the
// queue worker pool that processes every tenant's jobs, and the scheduler
// loop, each in its own goroutine. The PHP deployment needed php-fpm,
// Horizon, one queue worker per tenant and a scheduler under supervisor only
// because a PHP request cannot keep working after its response; one Go
// process serves all of them.
//
// QUEUE_WORKER_IN_PROCESS and SCHEDULER_IN_PROCESS, on unless set to false,
// switch the worker and the scheduler off when the API runs as several
// replicas and those run as separate processes (queue:work, schedule:work).
// The scheduler's tasks keep their one-runner locks, so replicas never run a
// task twice.
//
// On SIGTERM the process stops taking HTTP requests, stops pulling new jobs,
// and waits up to SERVER_SHUTDOWN_TIMEOUT for running jobs, requests and
// background work before exiting.
func runOneProcess(options laravel.Options, args []string) {
	// Read the .env file into the process environment first, so the flags
	// below and libraries that read the environment see the values the
	// application runs with, as App.Run does before it dispatches.
	env := config.ReadEnv(config.Root())
	if err := env.Export(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}

	app, err := laravel.New(options)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}

	cfg := app.Config()
	addr, err := serveAddr(cfg, args)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			os.Exit(0)
		}
		// The flag set already printed the problem and the usage.
		os.Exit(2)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	// A second signal ends the process at once, as App.Run does.
	context.AfterFunc(ctx, stop)
	ctx = db.TrackWrites(ctx)

	// The worker pool and the scheduler loop run as the framework's own
	// commands, stopped by the same context that stops the HTTP server: the
	// worker finishes the jobs in flight, the scheduler waits for the tasks
	// in progress.
	var background sync.WaitGroup
	if env.Bool("QUEUE_WORKER_IN_PROCESS", true) {
		background.Go(func() { runInProcess(ctx, app, "queue:work") })
	}
	if env.Bool("SCHEDULER_IN_PROCESS", true) {
		background.Go(func() { runInProcess(ctx, app, "schedule:work") })
	}

	serveErr := app.Serve(ctx, addr)

	// The worker and the scheduler stop with the context, which the shutdown
	// signal already ended, or which ends here when the server failed before
	// listening. Give them the shutdown timeout to finish, then exit; a job
	// still running at that point is reclaimed by another worker about a
	// minute later.
	stop()
	finished := make(chan struct{})
	go func() {
		background.Wait()
		close(finished)
	}()

	select {
	case <-finished:
	case <-time.After(cfg.Server.ShutdownTimeout):
		fmt.Fprintf(os.Stderr, "Stopped with work still in progress after %s.\n", cfg.Server.ShutdownTimeout)
	}

	if err := app.Close(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if serveErr != nil {
		fmt.Fprintln(os.Stderr, serveErr)
		os.Exit(1)
	}
}

// runInProcess runs one of the framework's long-running commands — the queue
// worker or the scheduler loop — until ctx ends. Their failures reach the
// process's stderr; a stopped command is not a failure.
func runInProcess(ctx context.Context, app *laravel.App, name string) {
	err := app.Call(ctx, console.New(os.Stdin, os.Stdout, os.Stderr), name)
	if err != nil && ctx.Err() == nil {
		fmt.Fprintf(os.Stderr, "%s: %v\n", name, err)
	}
}

// serveAddr builds the listen address from the server configuration and the
// --host and --port flags of the serve command, which the built-in serve
// command answers with the same defaults. A bad flag prints the problem and
// the usage to stderr, as the framework's command parser does.
func serveAddr(cfg *config.Config, args []string) (string, error) {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)

	var host string
	var port int
	fs.StringVar(&host, "host", "", "Listen on this address, instead of the server configuration's")
	fs.IntVar(&port, "port", cfg.Server.Port, "Listen on this port, instead of the server configuration's")

	if err := fs.Parse(args); err != nil {
		return "", err
	}

	return net.JoinHostPort(cmp.Or(host, cfg.Server.Host), strconv.Itoa(port)), nil
}