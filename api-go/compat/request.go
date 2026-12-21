package compat

import (
	"slices"
	"strconv"
	"strings"

	"go.laravel.com/web"
)

// DefaultPerPage is the per_page the PHP endpoints fall back to when the
// request carries none: Ulams\Core's and the translations package's
// ConstantEnum::PER_PAGE.
const DefaultPerPage = 15

// PerPage returns the per_page query parameter, the way the PHP endpoints
// read it ($request->get('per_page') ?? ConstantEnum::PER_PAGE): fallback
// when the parameter is missing or not a number. A value of zero or less
// means "all rows": the PHP services then return the whole collection
// instead of a paginator, so handlers answer compat.OK with every row and
// skip compat.Paginated.
//
// Endpoints whose PHP FormRequest validates per_page (an integer between
// bounds) keep that validation in their input struct; this helper is the
// unvalidated pattern.
func PerPage(r *web.Request, fallback int) int {
	raw := strings.TrimSpace(r.URL.Query().Get("per_page"))
	if raw == "" {
		return fallback
	}

	per, err := strconv.Atoi(raw)
	if err != nil {
		return fallback
	}

	return per
}

// Page returns the page query parameter the way Laravel's paginator
// resolves it (PaginationState::resolveUsing): page 1 when the parameter
// is missing, empty, not a number, or below 1.
//
// The framework's r.Page(perPage) builds the pagination.Page the Paginate
// call takes from the same parameter; this helper exists for the handlers
// that read the number themselves.
func Page(r *web.Request) int {
	page, err := strconv.Atoi(strings.TrimSpace(r.URL.Query().Get("page")))
	if err != nil || page < 1 {
		return 1
	}

	return page
}

// Order reads the order_by and order query parameters against a whitelist,
// the way the PHP endpoints do: order_by must name one of allowed (the
// FormRequests enforce it with Rule::in([...]) and answer 422 otherwise —
// endpoints that validate keep that rule in their input struct), and order
// must be asc or desc, in any case. A missing or rejected value falls back
// to defaultColumn and defaultDirection, the way the DTOs' ?? defaults do
// (Ulams\Tasks\Dtos\OrderDto falls back to id/desc, the translations
// package's ConstantEnum to created_at/desc).
//
// The returned direction is lower-case, ready for the query builder's
// OrderBy.
func Order(r *web.Request, allowed []string, defaultColumn, defaultDirection string) (column, direction string) {
	column = defaultColumn
	if raw := strings.TrimSpace(r.URL.Query().Get("order_by")); raw != "" && slices.Contains(allowed, raw) {
		column = raw
	}

	direction = strings.ToLower(strings.TrimSpace(defaultDirection))
	if raw := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("order"))); raw == "asc" || raw == "desc" {
		direction = raw
	}

	return column, direction
}
