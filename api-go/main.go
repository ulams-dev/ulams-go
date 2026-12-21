package main

import (
	"os"
	"strings"

	laravel "go.laravel.com"

	"app/bootstrap"
)

func main() {
	options := bootstrap.Options()

	// A named command runs exactly as Laravel runs it. The default command —
	// no name, or "serve" itself, possibly after global flags — runs the API
	// as one long-lived process: the HTTP server, the queue worker pool and
	// the scheduler loop together, so one binary replaces the php-fpm,
	// Horizon, per-tenant queue workers and scheduler the PHP deployment
	// needed under supervisor.
	if len(os.Args) > 1 && !strings.HasPrefix(os.Args[1], "-") && os.Args[1] != "serve" {
		laravel.Run(options)

		return
	}

	args := os.Args[1:]
	if len(args) > 0 && args[0] == "serve" {
		args = args[1:]
	}
	runOneProcess(options, args)
}