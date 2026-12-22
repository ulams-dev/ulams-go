package core

// The core package's queued jobs (api/packages/core/src/Observability).

import (
	"context"
	"time"

	"go.laravel.com/queue"

	"app/tenancy"
)

// QueueHeartbeatJob is the Go port of QueueHeartbeatJob: written by a queue
// worker, it proves that jobs are picked up, not only that they can be
// pushed. The scheduler's ulams:heartbeat command dispatches it every
// minute.
//
// Durable: the PHP job declares $tries = 1, and the rule makes anything
// with tries always durable (port/LARAVEL-GO-NOTES.md section 7). It is
// registered as a queued job and carries its tenant: the tenancy.Bind
// middleware binds the tenant the dispatching context carried, and a
// dispatch without a tenant (the scheduler's) runs on the platform.
type QueueHeartbeatJob struct{}

// JobOptions carries the PHP job's $tries = 1 and $timeout = 30.
func (QueueHeartbeatJob) JobOptions() queue.Options {
	return queue.Options{Tries: 1, Timeout: 30 * time.Second}
}

// Middleware binds the tenant id the dispatching context carried, the way
// every tenant job of the port does.
func (QueueHeartbeatJob) Middleware() []queue.Middleware {
	return []queue.Middleware{tenancy.Bind}
}

// Handle beats the queue heartbeat, the PHP handle.
func (QueueHeartbeatJob) Handle(ctx context.Context) error {
	return HeartbeatBeat(ctx, HeartbeatQueue)
}