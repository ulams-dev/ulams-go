package core_test

// The failed-jobs tests, ported from
// api/packages/core/tests/Features/FailedJobsTest.php. The PHP test asserts
// the app's config/queue.php uses the database-uuids failer (failed_jobs.uuid
// is NOT NULL, so a non-uuid failer records nothing) and that a failed job is
// recorded under its uuid. The Go counterpart: the framework's queue config
// records failed jobs in the failed_jobs table on the default database, and a
// job that fails for good is recorded under its UUID job id — the framework
// assigns every job a UUIDv7 (queue.NewID), stored in the job_id column where
// the PHP database-uuids failer stores the uuid column.

import (
	"context"
	"errors"
	"regexp"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/queue"

	"app/tests"
)

// uuidPattern matches a UUID (the job_id the framework assigns), the shape
// the PHP failed_jobs.uuid column holds.
var uuidPattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// failingJob is a job that always fails, for the failed-jobs test. It declares
// Tries 1, the way the PHP QueueHeartbeatJob declares $tries = 1, so its first
// failed attempt fails for good and is recorded.
type failingJob struct{}

func (failingJob) JobOptions() queue.Options { return queue.Options{Tries: 1} }

func (failingJob) Handle(ctx context.Context) error { return errors.New("boom") }

// withJobs registers job types the test dispatches, the way Options.Jobs lists
// the application's jobs.
func withJobs(jobs ...any) laraveltest.Option {
	return laraveltest.OptionFunc(func(t testing.TB, options *laravel.Options) {
		options.Jobs = append(options.Jobs, jobs...)
	})
}

// TestTheQueueConfigRecordsFailedJobsInTheDefaultTable ports
// FailedJobsTest::test_the_app_queue_config_uses_the_uuid_failed_job_driver:
// the framework's queue configuration records permanently failed jobs in the
// failed_jobs table on the default database, and does not discard them.
func TestTheQueueConfigRecordsFailedJobsInTheDefaultTable(t *testing.T) {
	client := tests.New(t)
	cfg := config.From(client.Context())

	if cfg.Queue.Failed.Discard {
		t.Error("failed jobs are discarded; the port records them in the database")
	}
	if got := cfg.Queue.Failed.Table; got != "failed_jobs" {
		t.Errorf("failed jobs table = %q, want failed_jobs", got)
	}
	if got := cfg.Queue.Failed.Connection; got != "" {
		t.Errorf("failed jobs connection = %q, want the default database", got)
	}
}

// TestAFailedJobIsRecordedWithItsUUID ports
// FailedJobsTest::test_a_failed_job_is_recorded_with_its_uuid: a job that
// fails for good is recorded in failed_jobs under its UUID job id.
func TestAFailedJobIsRecordedWithItsUUID(t *testing.T) {
	client := tests.New(t, laraveltest.Queue("database"), withJobs(failingJob{}))
	ctx := client.Context()

	id, err := queue.Dispatch(ctx, failingJob{})
	if err != nil {
		t.Fatalf("dispatching the job: %v", err)
	}

	// Run the job through a worker, the way the queue worker pool does: it
	// fails for good and the failure is recorded.
	q := queue.From(ctx)
	w, err := q.Worker("database")
	if err != nil {
		t.Fatalf("the worker: %v", err)
	}
	reserved, err := w.Reserve(ctx, []string{"default"})
	if err != nil {
		t.Fatalf("reserving: %v", err)
	}
	if reserved == nil {
		t.Fatal("the dispatched job was not reserved")
	}
	processed, err := w.Process(ctx, reserved)
	if err != nil {
		t.Fatalf("processing: %v", err)
	}
	if processed.Outcome != queue.Failed {
		t.Fatalf("outcome = %v, want Failed", processed.Outcome)
	}

	// The failure is recorded under the job's UUID id.
	jobID, err := db.SelectOne[string](ctx, "select job_id from failed_jobs")
	if err != nil {
		t.Fatalf("reading the failed job: %v", err)
	}
	if jobID != string(id) {
		t.Errorf("failed job id = %q, want the dispatched id %q", jobID, id)
	}
	if !uuidPattern.MatchString(jobID) {
		t.Errorf("failed job id %q is not a UUID", jobID)
	}
}