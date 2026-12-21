package core_test

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"go.laravel.com/web"

	"app/core"
)

// These tests cover the shared query DTOs (dtos.go): the pagination, order
// and period parsing the PHP PaginationDto, OrderDto and PeriodDto do from
// a request. The PHP counterparts have no direct unit tests of their own —
// CriteriaApiTest exercises the criteria end-to-end (task 101007) — so the
// parsing rules are proved here directly.

func requestWithQuery(t *testing.T, query string) *web.Request {
	t.Helper()

	return web.NewRequest(httptest.NewRequest(http.MethodGet, "/api/thing?"+query, nil))
}

func intPtr(v int) *int { return &v }

func strPtr(v string) *string { return &v }

// TestPaginationFromRequest proves the pagination parsing: the limit falls
// back to DefaultLimit (the PHP config('paginate.default.limit', 10) whose
// config file does not exist), a truthy page parameter moves the skip to
// (page - 1) * limit, explicit skip and limit parameters win over both, a
// page of "0" or "" is falsy and takes the no-page branch, and a parameter
// that is not a number coerces to 0 the way PHP's string-to-int arithmetic
// does.
func TestPaginationFromRequest(t *testing.T) {
	tests := []struct {
		name      string
		query     string
		wantSkip  int
		wantLimit int
	}{
		{"no parameters", "", 0, core.DefaultLimit},
		{"explicit skip and limit", "skip=5&limit=20", 5, 20},
		{"page moves the skip", "page=3", 20, core.DefaultLimit},
		{"explicit parameters win over page", "page=3&skip=7&limit=15", 7, 15},
		{"page 0 is falsy", "page=0", 0, core.DefaultLimit},
		{"page 0 with skip", "page=0&skip=4", 4, core.DefaultLimit},
		{"page abc coerces to 0", "page=abc", -core.DefaultLimit, core.DefaultLimit},
		{"limit abc coerces to 0", "limit=abc", 0, 0},
		{"skip abc coerces to 0", "skip=abc", 0, core.DefaultLimit},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dto := core.PaginationFromRequest(requestWithQuery(t, tt.query))

			if dto.Skip == nil || *dto.Skip != tt.wantSkip {
				t.Errorf("skip is %v; want %d", dto.Skip, tt.wantSkip)
			}
			if dto.Limit == nil || *dto.Limit != tt.wantLimit {
				t.Errorf("limit is %v; want %d", dto.Limit, tt.wantLimit)
			}
		})
	}
}

// TestPaginationDtoGetPage proves getPage: 0 when the skip is absent or 0,
// otherwise the floor of the limit over the skip, the PHP arithmetic (the
// limit divided by the skip), a nil limit counting as 0 the way PHP's null
// division does.
func TestPaginationDtoGetPage(t *testing.T) {
	tests := []struct {
		name  string
		dto   core.PaginationDto
		want  int
	}{
		{"no skip", core.PaginationDto{}, 0},
		{"zero skip", core.PaginationDto{Skip: intPtr(0), Limit: intPtr(10)}, 0},
		{"limit over skip", core.PaginationDto{Skip: intPtr(5), Limit: intPtr(10)}, 2},
		{"skip over limit floors to 0", core.PaginationDto{Skip: intPtr(20), Limit: intPtr(10)}, 0},
		{"nil limit counts as 0", core.PaginationDto{Skip: intPtr(10)}, 0},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.dto.GetPage(); got != tt.want {
				t.Errorf("GetPage() is %d; want %d", got, tt.want)
			}
		})
	}
}

// TestPaginationDtoToArray proves toArray answers the skip and the limit
// under the PHP keys.
func TestPaginationDtoToArray(t *testing.T) {
	dto := core.PaginationDto{Skip: intPtr(5), Limit: intPtr(20)}

	arr, ok := dto.ToArray().(map[string]any)
	if !ok {
		t.Fatalf("toArray answers %T; want a map", dto.ToArray())
	}
	if arr["skip"] != dto.Skip {
		t.Errorf("toArray's skip is %v; want %v", arr["skip"], dto.Skip)
	}
	if arr["limit"] != dto.Limit {
		t.Errorf("toArray's limit is %v; want %v", arr["limit"], dto.Limit)
	}
}

// TestOrderFromRequest proves the order parsing: the order_by and order
// parameters as they arrive, nil when the request carries none.
func TestOrderFromRequest(t *testing.T) {
	empty := core.OrderFromRequest(requestWithQuery(t, ""))
	if empty.OrderBy != nil || empty.Order != nil {
		t.Errorf("an empty request yields %+v; want both nil", empty)
	}

	full := core.OrderFromRequest(requestWithQuery(t, "order_by=name&order=desc"))
	if full.OrderBy == nil || *full.OrderBy != "name" {
		t.Errorf("order_by is %v; want \"name\"", full.OrderBy)
	}
	if full.Order == nil || *full.Order != "desc" {
		t.Errorf("order is %v; want \"desc\"", full.Order)
	}

	partial := core.OrderFromRequest(requestWithQuery(t, "order=asc"))
	if partial.OrderBy != nil {
		t.Errorf("order_by is %v; want nil", partial.OrderBy)
	}
	if partial.Order == nil || *partial.Order != "asc" {
		t.Errorf("order is %v; want \"asc\"", partial.Order)
	}
}

// TestOrderDtoToArray proves toArray answers the order_by and the order
// under the PHP keys.
func TestOrderDtoToArray(t *testing.T) {
	dto := core.OrderDto{OrderBy: strPtr("name"), Order: strPtr("asc")}

	arr, ok := dto.ToArray().(map[string]any)
	if !ok {
		t.Fatalf("toArray answers %T; want a map", dto.ToArray())
	}
	if arr["order_by"] != dto.OrderBy {
		t.Errorf("toArray's order_by is %v; want %v", arr["order_by"], dto.OrderBy)
	}
	if arr["order"] != dto.Order {
		t.Errorf("toArray's order is %v; want %v", arr["order"], dto.Order)
	}
}

// TestPeriodFromRequest proves the period parsing: the from parameter parses
// to the start of its day and the to parameter to the end of its day, the
// way Carbon's startOfDay/endOfDay do; a parameter the request does not
// carry, or one that does not parse, stays nil.
func TestPeriodFromRequest(t *testing.T) {
	empty := core.PeriodFromRequest(requestWithQuery(t, ""))
	if empty.From != nil || empty.To != nil {
		t.Errorf("an empty request yields %+v; want both nil", empty)
	}

	date := core.PeriodFromRequest(requestWithQuery(t, "from=2026-01-15&to=2026-01-20"))
	wantFrom := time.Date(2026, 1, 15, 0, 0, 0, 0, time.UTC)
	wantTo := time.Date(2026, 1, 20, 23, 59, 59, 999999000, time.UTC)
	if date.From == nil || !date.From.Equal(wantFrom) {
		t.Errorf("from is %v; want %v", date.From, wantFrom)
	}
	if date.To == nil || !date.To.Equal(wantTo) {
		t.Errorf("to is %v; want %v", date.To, wantTo)
	}

	// A datetime with a time of day still normalises to the day boundary,
	// the way Carbon's startOfDay/endOfDay do.
	datetime := core.PeriodFromRequest(requestWithQuery(t, "from=2026-01-15%2014:30:00&to=2026-01-20%2008:15:00"))
	if datetime.From == nil || !datetime.From.Equal(wantFrom) {
		t.Errorf("from is %v; want %v", datetime.From, wantFrom)
	}
	if datetime.To == nil || !datetime.To.Equal(wantTo) {
		t.Errorf("to is %v; want %v", datetime.To, wantTo)
	}

	// RFC 3339 parses too and normalises the same way.
	rfc := core.PeriodFromRequest(requestWithQuery(t, "from=2026-01-15T14:30:00Z"))
	if rfc.From == nil || !rfc.From.Equal(wantFrom) {
		t.Errorf("from is %v; want %v", rfc.From, wantFrom)
	}

	// A value that does not parse stays nil; the PHP answers a 500 for it,
	// the port keeps the boundary absent (see deviations.md).
	bad := core.PeriodFromRequest(requestWithQuery(t, "from=not-a-date&to=also-bad"))
	if bad.From != nil {
		t.Errorf("from is %v; want nil", bad.From)
	}
	if bad.To != nil {
		t.Errorf("to is %v; want nil", bad.To)
	}
}

// TestPeriodDtoToArray proves toArray answers the from and the to under the
// PHP keys.
func TestPeriodDtoToArray(t *testing.T) {
	from := time.Date(2026, 1, 15, 0, 0, 0, 0, time.UTC)
	dto := core.PeriodDto{From: &from}

	arr, ok := dto.ToArray().(map[string]any)
	if !ok {
		t.Fatalf("toArray answers %T; want a map", dto.ToArray())
	}
	if arr["from"] != dto.From {
		t.Errorf("toArray's from is %v; want %v", arr["from"], dto.From)
	}
	if arr["to"] != dto.To {
		t.Errorf("toArray's to is %v; want %v", arr["to"], dto.To)
	}
}