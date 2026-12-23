package tenancy_test

// The work-once tests, ported from
// api/packages/tenancy/tests/Feature/WorkOnceCommandTest.php. The Go command
// is a thin wrapper over the framework's queue:work, so the tests run it
// against the test queue driver: the database connection, whose jobs table
// the test transaction rolls back.

import (
	"context"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/queue"

	"app/tests"
)

// countJob counts its runs in the tests' counter when the worker runs it.
// The Key field survives the queue's serialization, the way the framework's
// own noteJob keys its notes.
type countJob struct {
	Key string
}

func (j countJob) Handle(ctx context.Context) error {
	countUp(j.Key)

	return nil
}

// withJobs registers the job types the tests dispatch, the way Options.Jobs
// lists the application's jobs.
func withJobs(jobs ...any) laraveltest.Option {
	return laraveltest.OptionFunc(func(t testing.TB, options *laravel.Options) {
		options.Jobs = append(options.Jobs, jobs...)
	})
}

// newWorkOnceClient builds the test application with the database queue
// connection as the default and the counting job registered, the PHP test's
// work_once connection and its jobs table.
func newWorkOnceClient(t *testing.T, with ...laraveltest.Option) *laraveltest.Client {
	t.Helper()

	return tests.New(t, append([]laraveltest.Option{
		laraveltest.Queue("database"),
		withJobs(countJob{}),
	}, with...)...)
}

// TestWorkOnceDrainsTheQueueAndExits ports
// WorkOnceCommandTest::test_drains_the_queue_and_exits: the command runs the
// queued jobs and leaves the queue empty.
func TestWorkOnceDrainsTheQueueAndExits(t *testing.T) {
	client := newWorkOnceClient(t)
	ctx := client.Context()

	for range 2 {
		if _, err := queue.Dispatch(ctx, countJob{Key: "drain"}); err != nil {
			t.Fatalf("dispatching the job: %v", err)
		}
	}

	client.Command("ulams:tenant:work-once --connection=database --queue=default").AssertSuccessful()

	if got := countOf("drain"); got != 2 {
		t.Errorf("the jobs ran %d times, want 2", got)
	}
	client.AssertDatabaseCount("jobs", 0)
}

// TestWorkOnceDrainsOnlyTheGivenQueues ports
// WorkOnceCommandTest::test_only_the_given_queues_are_drained: a job on a
// queue the command does not drain stays in the queue.
func TestWorkOnceDrainsOnlyTheGivenQueues(t *testing.T) {
	client := newWorkOnceClient(t)

	if _, err := queue.OnQueue("builder").Dispatch(client.Context(), countJob{Key: "builder"}); err != nil {
		t.Fatalf("dispatching the job: %v", err)
	}

	client.Command("ulams:tenant:work-once --connection=database --queue=default").AssertSuccessful()

	if got := countOf("builder"); got != 0 {
		t.Errorf("the builder job ran %d times, want 0", got)
	}
	client.AssertDatabaseHas("jobs", db.Values{"queue": "builder"})
}

// TestWorkOnceWithAnEmptyQueueIsNotAnError ports
// WorkOnceCommandTest::test_empty_queue_is_not_an_error.
func TestWorkOnceWithAnEmptyQueueIsNotAnError(t *testing.T) {
	client := newWorkOnceClient(t)

	client.Command("ulams:tenant:work-once --connection=database --queue=default").AssertSuccessful()
}

// TestWorkOnceRunsTheSchedulerTickOnlyWithTheScheduleOption ports
// WorkOnceCommandTest::test_scheduler_tick_runs_only_with_the_schedule_option.
func TestWorkOnceRunsTheSchedulerTickOnlyWithTheScheduleOption(t *testing.T) {
	client := newWorkOnceClient(t, withSchedulePackage(tickPackage{key: "work-once-tick"}))

	client.Command("ulams:tenant:work-once --connection=database --queue=default").AssertSuccessful()
	if got := countOf("work-once-tick"); got != 0 {
		t.Errorf("the scheduler tick ran %d times, want 0", got)
	}

	client.Command("ulams:tenant:work-once --connection=database --queue=default --schedule").AssertSuccessful()
	if got := countOf("work-once-tick"); got != 1 {
		t.Errorf("the scheduler tick ran %d times, want 1", got)
	}
}