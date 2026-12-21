package core_test

import (
	"strings"
	"testing"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/schema"

	"app/core"
	"app/tests"
)

// These tests cover the core package's data layer: the CspReport model and
// the users-table completion migration. The PHP counterparts are
// CspReportTest (the collector, ported with the handlers) and the users
// migrations; here the model round-trip and the schema are proved directly.

// TestCspReportRoundTrips proves the CspReport model writes and reads the
// csp_reports table the way Ulams\Core\Models\CspReport does: the row
// carries no created_at or updated_at (PHP $timestamps = false), the two
// timestamps are first_seen_at and last_seen_at, and the unique index on
// (directive, blocked_host, document_path) refuses a second row with the
// same triple.
func TestCspReportRoundTrips(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	firstSeen := time.Date(2026, 10, 9, 12, 0, 0, 0, time.UTC)
	lastSeen := time.Date(2026, 10, 10, 8, 30, 0, 0, time.UTC)

	report := core.CspReport{
		Directive:    "frame-src",
		BlockedHost:  "tool.example.test",
		DocumentPath: "/learn/1/2",
		Count:        1,
		FirstSeenAt:  firstSeen,
		LastSeenAt:   lastSeen,
	}
	if err := model.Create(ctx, &report); err != nil {
		t.Fatalf("creating the csp report: %v", err)
	}
	if report.ID == 0 {
		t.Fatal("the csp report has no id after create")
	}

	// The row reads back with its count and both timestamps.
	fresh, err := model.Find[core.CspReport](ctx, report.ID)
	if err != nil {
		t.Fatalf("reading the csp report back: %v", err)
	}
	if fresh.Count != 1 {
		t.Errorf("the csp report's count is %d; want 1", fresh.Count)
	}
	if !fresh.FirstSeenAt.Equal(firstSeen) {
		t.Errorf("first_seen_at is %v; want %v", fresh.FirstSeenAt, firstSeen)
	}
	if !fresh.LastSeenAt.Equal(lastSeen) {
		t.Errorf("last_seen_at is %v; want %v", fresh.LastSeenAt, lastSeen)
	}
	if fresh.Directive != "frame-src" || fresh.BlockedHost != "tool.example.test" || fresh.DocumentPath != "/learn/1/2" {
		t.Errorf("the csp report reads back as %q/%q/%q", fresh.Directive, fresh.BlockedHost, fresh.DocumentPath)
	}

	// The table carries no created_at or updated_at: the PHP model sets
	// $timestamps = false, so the Go model has no timestamp fields and the
	// migration adds no timestamp columns.
	columns, err := schema.Columns(ctx, "csp_reports")
	if err != nil {
		t.Fatalf("reading the csp_reports columns: %v", err)
	}
	for _, column := range columns {
		switch strings.ToLower(column.Name) {
		case "created_at", "updated_at":
			t.Errorf("the csp_reports table has a %s column; the PHP model sets $timestamps = false", column.Name)
		}
	}

	// A second row with the same directive, blocked host and document path
	// breaks the unique index.
	duplicate := core.CspReport{
		Directive:    "frame-src",
		BlockedHost:  "tool.example.test",
		DocumentPath: "/learn/1/2",
		Count:        1,
		FirstSeenAt:  firstSeen,
		LastSeenAt:   lastSeen,
	}
	if err := model.Create(ctx, &duplicate); err == nil {
		t.Error("a duplicate (directive, blocked_host, document_path) should break the unique index")
	}

	// A different document path is a distinct row.
	other := core.CspReport{
		Directive:    "frame-src",
		BlockedHost:  "tool.example.test",
		DocumentPath: "/learn/3/4",
		Count:        1,
		FirstSeenAt:  firstSeen,
		LastSeenAt:   lastSeen,
	}
	if err := model.Create(ctx, &other); err != nil {
		t.Errorf("a different document path should be a distinct row: %v", err)
	}

	count, err := model.Query[core.CspReport]().Count(ctx)
	if err != nil {
		t.Fatalf("counting the csp reports: %v", err)
	}
	if count != 2 {
		t.Errorf("the csp_reports table holds %d rows; want 2", count)
	}

	// The count column is an unsigned big integer defaulting to zero, the
	// way the PHP migration declares it.
	for _, column := range columns {
		if strings.EqualFold(column.Name, "count") {
			if !strings.Contains(column.Type, "bigint") {
				t.Errorf("the count column's type is %q; want a bigint", column.Type)
			}
		}
	}
}

// TestUsersMigrationAddsTheUlamsColumns proves the users-table completion
// migration (0001_01_01_000007) leaves the users table carrying every column
// the PHP core package declares, with the PHP schema's types and
// nullability, and that the email column is aligned to nullable
// varchar(120).
func TestUsersMigrationAddsTheUlamsColumns(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	columns, err := schema.Columns(ctx, "users")
	if err != nil {
		t.Fatalf("reading the users columns: %v", err)
	}

	have := make(map[string]db.ColumnInfo, len(columns))
	for _, column := range columns {
		have[strings.ToLower(column.Name)] = column
	}

	// The twelve columns the PHP core package declares, with the nullability
	// and type the PHP schema gives them. The scaffold's name column and the
	// soft-delete column have no PHP counterpart and are not listed.
	type want struct {
		nullable bool
		typ      string
	}
	// The plain string columns carry the framework's default 255-character
	// limit, the way Laravel's $table->string() defaults; the PHP schema
	// declares them without a length, so 255 is the matching type.
	wants := map[string]want{
		"phone":                {true, "character varying(255)"},
		"is_active":            {false, "boolean"},
		"password_reset_token": {true, "character varying(32)"},
		"path_avatar":          {true, "character varying(255)"},
		"gender":               {true, "integer"},
		"age":                  {true, "integer"},
		"country":              {true, "character varying(255)"},
		"city":                 {true, "character varying(255)"},
		"street":               {true, "character varying(255)"},
		"postcode":             {true, "character varying(255)"},
		"current_timezone":     {true, "character varying(50)"},
		"onboarding_completed": {false, "boolean"},
	}

	for name, expectation := range wants {
		column, ok := have[name]
		if !ok {
			t.Errorf("the users table has no %s column", name)
			continue
		}
		if column.Nullable != expectation.nullable {
			t.Errorf("the %s column is nullable=%t; want %t", name, column.Nullable, expectation.nullable)
		}
		if column.Type != expectation.typ {
			t.Errorf("the %s column's type is %q; want %q", name, column.Type, expectation.typ)
		}
	}

	// The boolean columns carry the PHP defaults: is_active defaults to true,
	// onboarding_completed to false, current_timezone to 'UTC'.
	defaults := map[string]string{
		"is_active":        "true",
		"onboarding_completed": "false",
		"current_timezone": "UTC",
	}
	for name, fragment := range defaults {
		column, ok := have[name]
		if !ok {
			continue
		}
		if column.Default == nil {
			t.Errorf("the %s column has no default; want one containing %q", name, fragment)
			continue
		}
		if !strings.Contains(*column.Default, fragment) {
			t.Errorf("the %s column's default is %q; want one containing %q", name, *column.Default, fragment)
		}
	}

	// The email column is aligned with the PHP schema: nullable
	// varchar(120).
	email, ok := have["email"]
	if !ok {
		t.Fatal("the users table has no email column")
	}
	if !email.Nullable {
		t.Error("the email column is not nullable; the PHP schema declares it nullable")
	}
	if !strings.Contains(email.Type, "(120)") {
		t.Errorf("the email column's type is %q; want varchar(120)", email.Type)
	}
}