package core_test

// The core services' own tests: the CSP collector and the health check,
// called as service functions rather than over HTTP. The HTTP tests in
// handlers_test.go prove the endpoints; these prove the service layer the
// endpoints sit on (CspReportService, HealthCheckService).

import (
	"context"
	"testing"

	"go.laravel.com/date"
	"go.laravel.com/pagination"

	"app/core"
	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
)

// TestRecordCspReportsAnswersTheRecordedCount proves RecordCspReports stores
// one legacy report and answers how many it recorded.
func TestRecordCspReportsAnswersTheRecordedCount(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	payload := map[string]any{"csp-report": map[string]any{
		"document-uri":         "http://coffee.app.localhost/learn/1/2",
		"effective-directive":  "frame-src",
		"blocked-uri":          "https://tool.example.test/x",
	}}

	var recorded int
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		recorded, err = core.RecordCspReports(ctx, payload)

		return err
	}); err != nil {
		t.Fatalf("recording: %v", err)
	}
	if recorded != 1 {
		t.Fatalf("recorded %d, want 1", recorded)
	}

	rows := readCspRows(t, client, a)
	if len(rows) != 1 {
		t.Fatalf("stored %d rows, want 1", len(rows))
	}
	if rows[0].Directive != "frame-src" || rows[0].BlockedHost != "tool.example.test" {
		t.Fatalf("stored row = %+v, want frame-src on tool.example.test", rows[0])
	}
}

// TestRecordCspReportsCapsAtTwentyViolations proves one request records at
// most maxPerRequest violations, however many it carries.
func TestRecordCspReportsCapsAtTwentyViolations(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	list := make([]any, 0, 30)
	for i := 0; i < 30; i++ {
		list = append(list, map[string]any{"type": "csp-violation", "body": map[string]any{
			"documentURL":        "http://a.test/p",
			"effectiveDirective": "img-src",
			"blockedURL":         "http://b.test/x",
		}})
	}

	var recorded int
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		recorded, err = core.RecordCspReports(ctx, list)

		return err
	}); err != nil {
		t.Fatalf("recording: %v", err)
	}
	if recorded != 20 {
		t.Fatalf("recorded %d, want 20", recorded)
	}
}

// TestListCspReportsClampsPerPage proves the per-page clamp: nil defaults to
// 25, values below 1 are lifted to 1 and values above 100 are cut to 100.
func TestListCspReportsClampsPerPage(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	now := date.Now(client.Context())
	createCspRow(t, client, a, core.CspReport{
		Directive: "img-src", BlockedHost: "a.test", DocumentPath: "/", Count: 1,
		FirstSeenAt: now, LastSeenAt: now,
	})

	cases := []struct {
		perPage *int
		want    int
	}{
		{nil, 25},
		{intPtr(1), 1},
		{intPtr(0), 1},
		{intPtr(-5), 1},
		{intPtr(200), 100},
	}

	for _, c := range cases {
		var paginator *pagination.Paginator[core.CspReport]
		if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
			var err error
			paginator, err = core.ListCspReports(ctx, c.perPage, pagination.Page{Number: 1})

			return err
		}); err != nil {
			t.Fatalf("listing: %v", err)
		}
		if paginator.PerPage() != c.want {
			t.Errorf("per_page %v: PerPage = %d, want %d", c.perPage, paginator.PerPage(), c.want)
		}
	}
}

// TestGetHealthDataProbesTheDatabaseAndDisk proves the health check answers a
// database status and a disk measurement. The redis probe is bounded, so the
// answer comes back even when the cache's redis is unreachable.
func TestGetHealthDataProbesTheDatabaseAndDisk(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	var data core.HealthData
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		data = core.GetHealthData(ctx)

		return nil
	}); err != nil {
		t.Fatalf("health check: %v", err)
	}

	if data.DbStatus != "OK" {
		t.Errorf("db_status = %q, want OK", data.DbStatus)
	}
	if data.Disk.Status != "OK" {
		t.Errorf("disk.status = %q, want OK", data.Disk.Status)
	}
	if data.Disk.TotalSpace == nil || data.Disk.UsedSpace == nil || data.Disk.FreeSpace == nil {
		t.Errorf("the disk probe left out free/total/used: %+v", data.Disk)
	}
}