package commands

import (
	"context"

	"go.laravel.com/schedule"
)

func Schedule(ctx context.Context, s *schedule.Schedule) {
	// OnOneRunner holds a cache lock per minute, so replicas that each run
	// the scheduler in their own process never run a task twice. The lock
	// needs the shared cache store the application configures.
	s.Command("inspire").Hourly().OnOneRunner()
}