package tenancy_test

// The schedule-loop tests, ported from
// api/packages/tenancy/tests/Feature/ScheduleLoopCommandTest.php. The Go
// command is a thin wrapper over the framework's schedule:run, so the tests
// register a scheduled entry through a test package and run the command
// against the test cache store: the memory store, whose locks coordinate
// within the process — the two "replicas" of the tests share it.
//
// The loop command sleeps, so every test uses --once or calls RunMinute
// directly; a hang fails the test timeout instead of stalling the loop.

import (
	"context"
	"io"
	"sync"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/console"
	"go.laravel.com/laraveltest"
	"go.laravel.com/schedule"

	"app/tenancy"
	"app/tests"
)

// counters is the tests' run counter, the PHP tests' $ran: each test counts
// its own key, so tests never interfere.
var counters struct {
	sync.Mutex
	m map[string]int
}

func countUp(key string) {
	counters.Lock()
	defer counters.Unlock()
	if counters.m == nil {
		counters.m = map[string]int{}
	}
	counters.m[key]++
}

func countOf(key string) int {
	counters.Lock()
	defer counters.Unlock()

	return counters.m[key]
}

// tickPackage registers one scheduled entry that counts its runs, the PHP
// tests' $this->app->make(Schedule::class)->call(...)->everyMinute(). An
// empty cron registers the entry everyMinute; a non-empty one replaces the
// frequency, the way the tests use cron('0 0 31 2 *').
type tickPackage struct {
	key  string
	cron string
}

func (p tickPackage) Register(app *laravel.Registrar) error {
	app.Schedule(func(ctx context.Context, s *schedule.Schedule) {
		task := s.Call("test-tick", func(ctx context.Context) error {
			countUp(p.key)

			return nil
		})
		if p.cron != "" {
			task.Cron(p.cron)
		} else {
			task.EveryMinute()
		}
	})

	return nil
}

// withSchedulePackage adds the tick package to the test application.
func withSchedulePackage(p tickPackage) laraveltest.Option {
	return laraveltest.OptionFunc(func(t testing.TB, options *laravel.Options) {
		options.Packages = append(options.Packages, p)
	})
}

// discardConsole answers a console that discards its output, the PHP
// NullOutput the runMinute tests pass.
func discardConsole() *console.Console {
	return console.New(nil, io.Discard, io.Discard)
}

// TestOneTickRunsTheDueEventsInProcess ports
// ScheduleLoopCommandTest::test_one_tick_runs_the_due_events_in_process: a
// second tick gets a fresh start time and runs the event again.
func TestOneTickRunsTheDueEventsInProcess(t *testing.T) {
	client := tests.New(t, withSchedulePackage(tickPackage{key: "one-tick"}))

	client.Command("ulams:tenant:schedule-loop --once").AssertSuccessful()
	client.Command("ulams:tenant:schedule-loop --once").AssertSuccessful()

	if got := countOf("one-tick"); got != 2 {
		t.Errorf("the event ran %d times, want 2", got)
	}
}

// TestOnlyOneReplicaRunsEachMinute ports
// ScheduleLoopCommandTest::test_only_one_replica_runs_each_minute: the
// replica that claims the minute runs the tick, the other skips it, and the
// next minute is free again.
func TestOnlyOneReplicaRunsEachMinute(t *testing.T) {
	client := tests.New(t, withSchedulePackage(tickPackage{key: "replica"}))
	minute := time.Date(2026, 10, 9, 10, 15, 20, 0, time.UTC)

	replicaA := &tenancy.ScheduleLoopCommand{SchedulerLock: true}
	replicaB := &tenancy.ScheduleLoopCommand{SchedulerLock: true}

	ran, err := replicaA.RunMinute(client.Context(), discardConsole(), minute)
	if err != nil {
		t.Fatalf("replica A's minute: %v", err)
	}
	if !ran {
		t.Fatal("replica A did not run the minute")
	}

	// another replica, same minute (a few seconds later): skipped
	ran, err = replicaB.RunMinute(client.Context(), discardConsole(), minute.Add(5*time.Second))
	if err != nil {
		t.Fatalf("replica B's minute: %v", err)
	}
	if ran {
		t.Fatal("replica B ran the minute replica A claimed")
	}
	if got := countOf("replica"); got != 1 {
		t.Errorf("the event ran %d times, want 1", got)
	}

	// the next minute is free again, for whichever replica gets there first
	ran, err = replicaB.RunMinute(client.Context(), discardConsole(), minute.Add(time.Minute))
	if err != nil {
		t.Fatalf("replica B's next minute: %v", err)
	}
	if !ran {
		t.Fatal("replica B did not run the next minute")
	}
	if got := countOf("replica"); got != 2 {
		t.Errorf("the event ran %d times, want 2", got)
	}
}

// TestTenantsDoNotShareALock ports
// ScheduleLoopCommandTest::test_tenants_do_not_share_a_lock: the lock name
// carries the tenant slug, so two tenants claim the same minute separately.
func TestTenantsDoNotShareALock(t *testing.T) {
	client := tests.New(t)
	minute := time.Date(2026, 10, 9, 10, 15, 0, 0, time.UTC)

	coffee := &tenancy.ScheduleLoopCommand{SchedulerLock: true, TenantSlug: "coffee"}
	tea := &tenancy.ScheduleLoopCommand{SchedulerLock: true, TenantSlug: "tea"}

	ran, err := coffee.RunMinute(client.Context(), discardConsole(), minute)
	if err != nil || !ran {
		t.Fatalf("coffee's minute: ran=%v err=%v", ran, err)
	}

	ran, err = tea.RunMinute(client.Context(), discardConsole(), minute)
	if err != nil || !ran {
		t.Fatalf("tea's minute: ran=%v err=%v", ran, err)
	}

	ran, err = coffee.RunMinute(client.Context(), discardConsole(), minute)
	if err != nil {
		t.Fatalf("coffee's second minute: %v", err)
	}
	if ran {
		t.Fatal("coffee ran the minute it already claimed")
	}
}

// TestTheLockCanBeTurnedOff ports
// ScheduleLoopCommandTest::test_the_lock_can_be_turned_off:
// TENANCY_SCHEDULER_LOCK=false means a single scheduler, every tick runs.
func TestTheLockCanBeTurnedOff(t *testing.T) {
	client := tests.New(t,
		laraveltest.Env(map[string]string{"TENANCY_SCHEDULER_LOCK": "false"}),
		withSchedulePackage(tickPackage{key: "no-lock"}),
	)

	client.Command("ulams:tenant:schedule-loop --once --lock").AssertSuccessful()
	client.Command("ulams:tenant:schedule-loop --once --lock").AssertSuccessful()

	if got := countOf("no-lock"); got != 2 {
		t.Errorf("the event ran %d times, want 2", got)
	}
}

// TestEventsThatAreNotDueAreSkipped ports
// ScheduleLoopCommandTest::test_events_that_are_not_due_are_skipped: an
// event whose cron never matches does not run.
func TestEventsThatAreNotDueAreSkipped(t *testing.T) {
	client := tests.New(t, withSchedulePackage(tickPackage{key: "not-due", cron: "0 0 31 2 *"}))

	client.Command("ulams:tenant:schedule-loop --once").AssertSuccessful()

	if got := countOf("not-due"); got != 0 {
		t.Errorf("the event ran %d times, want 0", got)
	}
}

// TestOnceWithLockTicksTheMinuteOnlyOnce ports
// ScheduleLoopCommandTest::test_once_with_lock_ticks_the_minute_only_once:
// the same minute is claimed once; the next minute runs again.
func TestOnceWithLockTicksTheMinuteOnlyOnce(t *testing.T) {
	client := tests.New(t, withSchedulePackage(tickPackage{key: "once-lock"}))
	client.TravelTo(time.Date(2026, 10, 10, 9, 30, 10, 0, time.UTC))

	client.Command("ulams:tenant:schedule-loop --once --lock").AssertSuccessful()
	// the same minute again (another replica, or a second pass): claimed already
	client.Command("ulams:tenant:schedule-loop --once --lock").AssertSuccessful()

	if got := countOf("once-lock"); got != 1 {
		t.Errorf("the event ran %d times, want 1", got)
	}

	client.TravelTo(time.Date(2026, 10, 10, 9, 31, 10, 0, time.UTC))
	client.Command("ulams:tenant:schedule-loop --once --lock").AssertSuccessful()

	if got := countOf("once-lock"); got != 2 {
		t.Errorf("the event ran %d times, want 2", got)
	}
}