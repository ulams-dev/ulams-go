package core_test

// The core package's artisan command tests: csp-reports:prune and
// ulams:heartbeat. The PHP commands run inside each domain's scheduler loop;
// the Go port has one scheduler process, so the commands visit every tenant
// themselves (port/packages/core/deviations.md). These tests prove the
// retention pruning and the heartbeat beats.

import (
	"context"
	"testing"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"

	"app/core"
	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
)

// countCspRows answers how many CSP report rows tenant holds.
func countCspRows(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant) int {
	t.Helper()

	var count int
	err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		var err error
		count, err = db.SelectOne[int](ctx, "select count(*) from csp_reports")

		return err
	})
	if err != nil {
		t.Fatalf("counting the csp reports: %v", err)
	}

	return count
}

// TestCspReportsPruneDeletesWhatWasNotSeenForTheRetentionDays ports the
// csp-reports:prune command: with no --days it keeps the reports seen within
// ulams.core.csp.retention_days (default 30) and deletes the rest.
func TestCspReportsPruneDeletesWhatWasNotSeenForTheRetentionDays(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	now := date.Now(client.Context())
	createCspRow(t, client, a, core.CspReport{
		Directive: "img-src", BlockedHost: "old.test", DocumentPath: "/", Count: 1,
		FirstSeenAt: now.AddDate(0, 0, -32), LastSeenAt: now.AddDate(0, 0, -31),
	})
	createCspRow(t, client, a, core.CspReport{
		Directive: "img-src", BlockedHost: "fresh.test", DocumentPath: "/", Count: 1,
		FirstSeenAt: now.AddDate(0, 0, -30), LastSeenAt: now.AddDate(0, 0, -29),
	})

	// The command's info message lands on the console's messages stream
	// (standard error), the way the framework routes Console.Info.
	client.Command("csp-reports:prune").
		AssertSuccessful().
		AssertErrorOutputContains("Deleted 1 CSP report row(s) older than 30 days.")

	if got := countCspRows(t, client, a); got != 1 {
		t.Errorf("%d csp report rows left on tenant a, want the fresh one only", got)
	}
}

// TestCspReportsPruneHonoursTheDaysFlag ports the --days option: it overrides
// the retention setting.
func TestCspReportsPruneHonoursTheDaysFlag(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	now := date.Now(client.Context())
	createCspRow(t, client, a, core.CspReport{
		Directive: "img-src", BlockedHost: "old.test", DocumentPath: "/", Count: 1,
		FirstSeenAt: now.AddDate(0, 0, -32), LastSeenAt: now.AddDate(0, 0, -31),
	})
	// The 10-day row is the point of the flag: the default 30-day retention
	// keeps it, --days=7 deletes it.
	createCspRow(t, client, a, core.CspReport{
		Directive: "img-src", BlockedHost: "mid.test", DocumentPath: "/", Count: 1,
		FirstSeenAt: now.AddDate(0, 0, -10), LastSeenAt: now.AddDate(0, 0, -9),
	})
	createCspRow(t, client, a, core.CspReport{
		Directive: "img-src", BlockedHost: "fresh.test", DocumentPath: "/", Count: 1,
		FirstSeenAt: now.AddDate(0, 0, -1), LastSeenAt: now,
	})

	client.Command("csp-reports:prune --days=7").
		AssertSuccessful().
		AssertErrorOutputContains("Deleted 2 CSP report row(s) older than 7 days.")

	if got := countCspRows(t, client, a); got != 1 {
		t.Errorf("%d csp report rows left on tenant a, want the fresh one only", got)
	}
}

// TestUlamsHeartbeatBeatsBothHeartbeats ports the ulams:heartbeat command: it
// records the scheduler heartbeat and dispatches the queue heartbeat job,
// which runs on the sync connection and records the queue heartbeat.
func TestUlamsHeartbeatBeatsBothHeartbeats(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	client.Command("ulams:heartbeat").AssertSuccessful()

	for _, name := range []string{core.HeartbeatScheduler, core.HeartbeatQueue} {
		age, beaten := core.HeartbeatAge(ctx, name)
		if !beaten {
			t.Errorf("the %q heartbeat was not beaten", name)
			continue
		}
		if age > 5 {
			t.Errorf("the %q heartbeat is %d seconds old, want it just beaten", name, age)
		}
	}
}