package compat_test

import (
	"net/http/httptest"
	"testing"

	"go.laravel.com/web"

	"app/compat"
)

// The tests below pin the query-parameter helpers to the way the PHP
// endpoints read them: $request->get('per_page') ?? ConstantEnum::PER_PAGE,
// Laravel's paginator page resolution, and the order_by/order whitelist the
// FormRequests enforce with Rule::in([...]).

// requestWith builds a request carrying the query string.
func requestWith(query string) *web.Request {
	return web.NewRequest(httptest.NewRequest("GET", "/api/thing?"+query, nil))
}

func TestPerPageFallsBackToThePHPDefault(t *testing.T) {
	// The PHP endpoints fall back to Ulams\Core's ConstantEnum::PER_PAGE.
	if compat.DefaultPerPage != 15 {
		t.Errorf("DefaultPerPage = %d, want 15", compat.DefaultPerPage)
	}

	tests := []struct {
		query string
		want  int
	}{
		{"", 15},                     // missing
		{"per_page=", 15},            // empty
		{"per_page=abc", 15},         // not a number
		{"per_page=%2025%20", 25},    // padded (%20 decodes to a space)
		{"per_page=50", 50},          // a value
		{"per_page=0", 0},            // zero means "all rows"
		{"per_page=-1", -1},          // negative means "all rows"
		{"page=3&per_page=7", 7},     // among other parameters
		{"per_page=7&per_page=9", 7}, // the first occurrence wins, as PHP's get does
	}

	for _, tc := range tests {
		if got := compat.PerPage(requestWith(tc.query), compat.DefaultPerPage); got != tc.want {
			t.Errorf("PerPage(%q) = %d, want %d", tc.query, got, tc.want)
		}
	}

	// A caller-supplied fallback replaces the default.
	if got := compat.PerPage(requestWith(""), 25); got != 25 {
		t.Errorf("PerPage with a fallback = %d, want 25", got)
	}
}

func TestPageResolvesTheWayThePaginatorDoes(t *testing.T) {
	tests := []struct {
		query string
		want  int
	}{
		{"", 1},             // missing
		{"page=", 1},        // empty
		{"page=abc", 1},     // not a number
		{"page=0", 1},       // below one
		{"page=-2", 1},      // negative
		{"page=%204%20", 4}, // padded (%20 decodes to a space)
		{"page=3", 3},       // a value
		{"per_page=5&page=9", 9},
	}

	for _, tc := range tests {
		if got := compat.Page(requestWith(tc.query)); got != tc.want {
			t.Errorf("Page(%q) = %d, want %d", tc.query, got, tc.want)
		}
	}
}

func TestOrderReadsTheWhitelist(t *testing.T) {
	allowed := []string{"id", "created_at", "title"}

	tests := []struct {
		query         string
		wantColumn    string
		wantDirection string
	}{
		// The defaults stand when the parameters are missing or rejected.
		{"", "id", "desc"},
		{"order_by=", "id", "desc"},
		{"order_by=secret", "id", "desc"}, // not on the whitelist
		{"order=sideways", "id", "desc"},  // not asc or desc
		// A whitelisted column and a valid direction win.
		{"order_by=title", "title", "desc"},
		{"order_by=created_at&order=asc", "created_at", "asc"},
		{"order_by=id&order=DESC", "id", "desc"},           // any case
		{"order_by=id&order=Asc", "id", "asc"},             // any case
		{"order=asc", "id", "asc"},                         // direction alone
		{"order_by=title&order=sideways", "title", "desc"}, // one valid, one not
	}

	for _, tc := range tests {
		column, direction := compat.Order(requestWith(tc.query), allowed, "id", "desc")
		if column != tc.wantColumn || direction != tc.wantDirection {
			t.Errorf("Order(%q) = %q/%q, want %q/%q", tc.query, column, direction, tc.wantColumn, tc.wantDirection)
		}
	}

	// The defaults themselves follow the caller: the translations package's
	// ConstantEnum falls back to created_at/desc.
	column, direction := compat.Order(requestWith(""), allowed, "created_at", "DESC")
	if column != "created_at" || direction != "desc" {
		t.Errorf("Order with custom defaults = %q/%q, want created_at/desc", column, direction)
	}
}
