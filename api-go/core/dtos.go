package core

import (
	"fmt"
	"math"
	"net/url"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/web"
)

// This file ports the shared query DTOs every package repository builds on
// (api/packages/core/src/Dtos): PaginationDto, OrderDto, PeriodDto and
// CriteriaDto, plus the three contract interfaces they implement
// (Dtos\Contracts). The DTOs read the request query parameters; the handlers
// pass the request. See port/packages/core/deviations.md for the deliberate
// differences from the PHP code.

// DefaultLimit is the Go counterpart of the PHP config key
// paginate.default.limit. The PHP application ships no config/paginate.php
// (the key is read with config('paginate.default.limit', 10) and the file
// exists nowhere under api/), so the inline fallback always applies: 10 for
// PaginationDto and 15 for the packages' own PageDto. The Go port keeps the
// value as a constant; see port/packages/core/deviations.md.
const DefaultLimit = 10

// DtoContract is the Go port of
// Ulams\Core\Dtos\Contracts\DtoContract, the Arrayable contract every DTO
// implements. PHP's toArray answers an array — a map for the field DTOs and
// a list for CriteriaDto; the Go port answers any holding the map or the
// slice.
type DtoContract interface {
	// ToArray answers the DTO's data as a map[string]any for the field DTOs
	// or a slice for the list DTOs, the way the PHP toArray does.
	ToArray() any
}

// CompareDtoContract is the Go port of
// Ulams\Core\Dtos\Contracts\CompareDtoContract: a DTO that may carry
// different data but identifies a row by the same content (just an id, or a
// name and an id). BaseRepository::patch updateOrCreate's the row by the
// identifier.
type CompareDtoContract interface {
	// Identifier answers the column → value pairs that identify the row the
	// DTO describes, the way the PHP identifier does.
	Identifier() map[string]any

	// ToArray answers the DTO's data as a map, the way the PHP toArray does.
	ToArray() any
}

// InstantiateFromRequest is the Go port of
// Ulams\Core\Dtos\Contracts\InstantiateFromRequest. A Go interface cannot
// carry a constructor, so the port keeps the contract as a function type:
// every DTO the PHP builds from a request has a package-level constructor
// with this shape (PaginationFromRequest, OrderFromRequest,
// PeriodFromRequest), and code that builds "any request-built DTO"
// generically takes one. See port/packages/core/deviations.md.
type InstantiateFromRequest[T any] func(r *web.Request) T

// PaginationDto carries the skip and limit a query runs with, the Go port of
// Ulams\Core\Dtos\PaginationDto. The PHP class keeps both values private
// behind getSkip/getLimit; the Go port exports the fields, a nil pointer
// meaning the PHP null (no skip or limit clause).
type PaginationDto struct {
	// Skip is the number of rows to skip; nil applies no skip clause.
	Skip *int

	// Limit is the maximum number of rows; nil applies no limit clause.
	Limit *int
}

var _ DtoContract = PaginationDto{}

// PaginationFromRequest builds the DTO from the request query parameters,
// the Go port of PaginationDto::instantiateFromRequest:
//
//   - the limit falls back to DefaultLimit, the PHP
//     config('paginate.default.limit', 10) whose config file does not exist;
//   - when the request carries a truthy page parameter, the skip falls back
//     to (page - 1) * limit and the limit to DefaultLimit;
//   - otherwise the skip falls back to 0, the PHP
//     config('paginate.default.limit', 0) whose config file does not exist.
//
// A page of "0" or "" is falsy in PHP and takes the second branch, the way
// the PHP truthiness check does; a page that is not a number coerces to 0,
// the way PHP's string-to-int arithmetic does.
func PaginationFromRequest(r *web.Request) PaginationDto {
	q := r.URL.Query()

	limit := DefaultLimit

	if page := q.Get("page"); page != "" && page != "0" {
		pageNum, err := strconv.Atoi(page)
		if err != nil {
			pageNum = 0
		}

		skip := queryInt(q, "skip", (pageNum-1)*limit)
		rowLimit := queryInt(q, "limit", limit)

		return PaginationDto{Skip: &skip, Limit: &rowLimit}
	}

	skip := queryInt(q, "skip", 0)
	rowLimit := queryInt(q, "limit", limit)

	return PaginationDto{Skip: &skip, Limit: &rowLimit}
}

// GetPage is the Go port of PaginationDto::getPage: 0 when the skip is
// absent or 0, otherwise the floor of the limit over the skip. The PHP
// divides the limit by the skip here (not the skip by the limit); the port
// keeps the PHP arithmetic, a nil limit counting as 0 the way PHP's null
// division does.
func (d PaginationDto) GetPage() int {
	skip := 0
	if d.Skip != nil {
		skip = *d.Skip
	}
	if skip == 0 {
		return 0
	}

	limit := 0
	if d.Limit != nil {
		limit = *d.Limit
	}

	return int(math.Floor(float64(limit) / float64(skip)))
}

// ToArray is the Go port of PaginationDto::toArray: the skip and the limit
// under the PHP keys.
func (d PaginationDto) ToArray() any {
	return map[string]any{"skip": d.Skip, "limit": d.Limit}
}

// OrderDto carries the order_by and order query parameters, the Go port of
// Ulams\Core\Dtos\OrderDto. The PHP class keeps both values private behind
// getOrderBy/getOrder; the Go port exports the fields, a nil pointer
// meaning the PHP null (the request carries no such parameter).
type OrderDto struct {
	// OrderBy is the order_by parameter; nil when the request carries none.
	OrderBy *string

	// Order is the order parameter ("asc" or "desc"); nil when the request
	// carries none.
	Order *string
}

var _ DtoContract = OrderDto{}

// OrderFromRequest builds the DTO from the request query parameters, the Go
// port of OrderDto::instantiateFromRequest: the order_by and order
// parameters as they arrive, nil when the request carries none. The
// whitelist and the fallbacks belong to the repositories and the
// compat.Order helper, the way the PHP repositories apply them.
func OrderFromRequest(r *web.Request) OrderDto {
	q := r.URL.Query()

	var orderBy, order *string
	if values, ok := q["order_by"]; ok && len(values) > 0 {
		v := values[0]
		orderBy = &v
	}
	if values, ok := q["order"]; ok && len(values) > 0 {
		v := values[0]
		order = &v
	}

	return OrderDto{OrderBy: orderBy, Order: order}
}

// ToArray is the Go port of OrderDto::toArray: the order_by and the order
// under the PHP keys.
func (d OrderDto) ToArray() any {
	return map[string]any{"order_by": d.OrderBy, "order": d.Order}
}

// PeriodDto carries a from/to period, the Go port of
// Ulams\Core\Dtos\PeriodDto. The PHP class holds Carbon instances; the
// framework has no Carbon, so the port holds time.Time values (see
// port/packages/core/deviations.md).
type PeriodDto struct {
	// From is the start of the period, at 00:00:00 of its day; nil when the
	// request carries no usable from.
	From *time.Time

	// To is the end of the period, at 23:59:59.999999 of its day; nil when
	// the request carries no usable to.
	To *time.Time
}

var _ DtoContract = PeriodDto{}

// PeriodFromRequest builds the DTO from the request query parameters, the
// Go port of PeriodDto::instantiateFromRequest: the from parameter parses to
// the start of its day and the to parameter to the end of its day, the way
// Carbon's startOfDay/endOfDay do. A parameter the request does not carry,
// or one that does not parse as a date or datetime, stays nil; the PHP
// answers a 500 for an unparseable value (see
// port/packages/core/deviations.md).
func PeriodFromRequest(r *web.Request) PeriodDto {
	q := r.URL.Query()

	var from, to *time.Time
	if raw := q.Get("from"); raw != "" {
		if t, err := parsePeriodTime(raw); err == nil {
			t = startOfDay(t)
			from = &t
		}
	}
	if raw := q.Get("to"); raw != "" {
		if t, err := parsePeriodTime(raw); err == nil {
			t = endOfDay(t)
			to = &t
		}
	}

	return PeriodDto{From: from, To: to}
}

// ToArray is the Go port of PeriodDto::toArray: the from and the to under
// the PHP keys.
func (d PeriodDto) ToArray() any {
	return map[string]any{"from": d.From, "to": d.To}
}

// CriteriaDto holds the list of criteria a repository query runs with, the
// Go port of Ulams\Core\Dtos\CriteriaDto. The PHP class wraps an
// Illuminate Collection behind a private get(); the Go port exports the
// slice, generic over the model type the criteria apply to (see
// port/packages/core/deviations.md).
type CriteriaDto[T any] struct {
	// Criteria is the list the query applies, in order.
	Criteria []Criterion[T]
}

var _ DtoContract = CriteriaDto[any]{}

// NewCriteriaDto builds the DTO from a criteria list, the Go port of the
// CriteriaDto constructor.
func NewCriteriaDto[T any](criteria []Criterion[T]) CriteriaDto[T] {
	return CriteriaDto[T]{Criteria: criteria}
}

// ToArray is the Go port of CriteriaDto::toArray: the criteria list. The
// PHP Collection::toArray leaves the criterion objects as they are and
// BaseRepository::applyCriteria reads them back with instanceof; the Go port
// answers the typed slice, which the repositories range over directly.
func (d CriteriaDto[T]) ToArray() any {
	return d.Criteria
}

// periodLayouts are the layouts parsePeriodTime tries, in order: the format
// Carbon::__toString writes ("2026-12-21 14:30:00", the format the PHP tests
// send), RFC 3339, a datetime with a zone offset, and a bare date.
var periodLayouts = []string{
	"2006-01-02 15:04:05",
	time.RFC3339,
	"2006-01-02 15:04:05Z07:00",
	"2006-01-02",
}

// parsePeriodTime parses a period boundary the way Carbon's constructor
// does: a date with or without a time of day, in UTC when it carries no
// zone (the PHP application's timezone is UTC, api/config/app.php).
func parsePeriodTime(raw string) (time.Time, error) {
	for _, layout := range periodLayouts {
		if t, err := time.ParseInLocation(layout, raw, time.UTC); err == nil {
			return t, nil
		}
	}

	return time.Time{}, fmt.Errorf("core: %q is not a date or datetime", raw)
}

// startOfDay returns t at 00:00:00 of its day in t's location, the Go
// counterpart of Carbon::startOfDay.
func startOfDay(t time.Time) time.Time {
	year, month, day := t.Date()

	return time.Date(year, month, day, 0, 0, 0, 0, t.Location())
}

// endOfDay returns t at 23:59:59.999999 of its day in t's location, the Go
// counterpart of Carbon::endOfDay. Carbon stops at microseconds, so the port
// stops there too: a nanosecond-precise end of day rounds up to the next
// day when the driver writes it to a timestamp column.
func endOfDay(t time.Time) time.Time {
	year, month, day := t.Date()

	return time.Date(year, month, day, 23, 59, 59, 999999000, t.Location())
}

// queryInt reads an integer query parameter the way PHP's $request->get
// does: the default when the key is absent, the parsed number when present,
// and 0 when present but not a number (PHP's string-to-int coercion).
func queryInt(q url.Values, key string, def int) int {
	values, ok := q[key]
	if !ok || len(values) == 0 {
		return def
	}

	n, err := strconv.Atoi(strings.TrimSpace(values[0]))
	if err != nil {
		return 0
	}

	return n
}