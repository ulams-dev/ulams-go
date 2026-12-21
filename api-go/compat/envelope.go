package compat

import (
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"net/http"

	"go.laravel.com/pagination"
	"go.laravel.com/validation"
	"go.laravel.com/web"
)

// The envelopes below use encoding/json/v2, the encoder the framework's
// web.JSON answers with, so a compat envelope escapes characters the same
// way every other ported endpoint does (PHP's json_encode escapes forward
// slashes and leaves "&" raw; both decode to the same strings).

// okEnvelope is the PHP sendResponse body: success, message, and data.
// The key order follows the PHP array.
type okEnvelope struct {
	Success bool   `json:"success"`
	Message string `json:"message"`
	Data    any    `json:"data"`
}

// okEnvelopeNoData is the PHP sendResponse body for null data: the data key
// is left out, the way PHP leaves it out for null.
type okEnvelopeNoData struct {
	Success bool   `json:"success"`
	Message string `json:"message"`
}

// errorEnvelope is the PHP sendError body: success and message, no data.
type errorEnvelope struct {
	Success bool   `json:"success"`
	Message string `json:"message"`
}

// validationEnvelope is the Laravel validation body the PHP exception
// handler (App\Exceptions\Handler::invalidJson) answers a failed
// validation with: message and errors, no success key.
type validationEnvelope struct {
	Message string            `json:"message"`
	Errors  validation.Errors `json:"errors"`
}

// paginatedEnvelope is the PHP sendResponseWithMeta body: success, data,
// meta and message, in that order.
type paginatedEnvelope struct {
	Success bool            `json:"success"`
	Data    json.RawMessage `json:"data"`
	Meta    json.RawMessage `json:"meta"`
	Message string          `json:"message"`
}

// paginatorState mirrors the JSON the framework's paginator marshals to.
// Paginated splits the items out and answers the rest as meta.
type paginatorState struct {
	CurrentPage  int             `json:"current_page"`
	Data         json.RawMessage `json:"data"`
	FirstPageURL string          `json:"first_page_url"`
	From         *int            `json:"from"`
	LastPage     int             `json:"last_page"`
	LastPageURL  string          `json:"last_page_url"`
	Links        json.RawMessage `json:"links"`
	NextPageURL  *string         `json:"next_page_url"`
	Path         string          `json:"path"`
	PerPage      int             `json:"per_page"`
	PrevPageURL  *string         `json:"prev_page_url"`
	To           *int            `json:"to"`
	Total        int             `json:"total"`
}

// metaOut is the meta UlamsBaseController::sendResponseWithMeta answers:
// the PHP LengthAwarePaginator::toArray keys once its data key is removed,
// in the order the PHP array holds them.
type metaOut struct {
	CurrentPage  int             `json:"current_page"`
	FirstPageURL string          `json:"first_page_url"`
	From         *int            `json:"from"`
	LastPage     int             `json:"last_page"`
	LastPageURL  string          `json:"last_page_url"`
	Links        json.RawMessage `json:"links"`
	NextPageURL  *string         `json:"next_page_url"`
	Path         string          `json:"path"`
	PerPage      int             `json:"per_page"`
	PrevPageURL  *string         `json:"prev_page_url"`
	To           *int            `json:"to"`
	Total        int             `json:"total"`
}

// OK answers the envelope UlamsBaseController::sendResponse builds:
//
//	{"success": true, "message": "...", "data": ...}
//
// The data key is left out when data is nil, the way PHP leaves it out for
// null. Answer a created resource with the 201 the PHP
// sendResponseForResource uses for a recently created model:
//
//	return compat.OK(resource, "created").WithStatus(compat.StatusCreated)
func OK(data any, message string) *web.Response {
	if data == nil {
		return web.JSON(okEnvelopeNoData{Success: true, Message: message})
	}

	return web.JSON(okEnvelope{Success: true, Message: message, Data: data})
}

// Error answers the envelope UlamsBaseController::sendError builds:
//
//	{"success": false, "message": "..."}
//
// When errors is not empty it answers the Laravel validation shape the PHP
// exception handler builds for a failed validation instead:
//
//	{"message": "...", "errors": {"field": ["message"]}}
//
// with the given status, normally 422. The success key follows the PHP
// sendResponse formula (true for a 2xx status) so a caller can answer a 2xx
// message through Error as well.
func Error(status int, message string, errors validation.Errors) *web.Response {
	if len(errors) > 0 {
		return web.JSON(validationEnvelope{Message: message, Errors: errors}).WithStatus(status)
	}

	return web.JSON(errorEnvelope{Success: status >= 200 && status < 300, Message: message}).WithStatus(status)
}

// Paginated answers the envelope UlamsBaseController::sendResponseWithMeta
// builds for a paginated list — the shape sendResponseForResource produces
// when it wraps a paginator:
//
//	{"success": true, "data": [...], "meta": {...}, "message": "..."}
//
// The items land under data; the paginator's state and navigation links land
// under meta with the keys the PHP LengthAwarePaginator::toArray holds:
// current_page, first_page_url, from, last_page, last_page_url, links,
// next_page_url, path, per_page, prev_page_url, to and total. The previous
// and next link labels carry the request locale's pagination.previous and
// pagination.next translations, the way PHP's linkCollection does.
//
// Endpoints that answer every row (per_page of zero or less) skip the
// paginator and answer compat.OK with the whole collection, the way the PHP
// services return a Collection instead of a paginator.
func Paginated[T any](ctx context.Context, p *pagination.Paginator[T], message string) *web.Response {
	raw, err := jsonv2.Marshal(p)
	if err != nil {
		return web.Fail(err)
	}

	var state paginatorState
	if err := jsonv2.Unmarshal(raw, &state); err != nil {
		return web.Fail(err)
	}

	links, err := normalizeLinks(ctx, state.Links)
	if err != nil {
		return web.Fail(err)
	}

	meta, err := jsonv2.Marshal(metaOut{
		CurrentPage:  state.CurrentPage,
		FirstPageURL: state.FirstPageURL,
		From:         state.From,
		LastPage:     state.LastPage,
		LastPageURL:  state.LastPageURL,
		Links:        links,
		NextPageURL:  state.NextPageURL,
		Path:         state.Path,
		PerPage:      state.PerPage,
		PrevPageURL:  state.PrevPageURL,
		To:           state.To,
		Total:        state.Total,
	})
	if err != nil {
		return web.Fail(err)
	}

	data := state.Data
	if len(data) == 0 {
		data = json.RawMessage("null")
	}

	return web.JSON(paginatedEnvelope{Success: true, Data: data, Meta: meta, Message: message})
}

// encodedLink is one navigation link as the framework's paginator encodes
// it: url, label, page and active, the keys PHP's linkCollection encodes. A
// disabled previous or next link carries null url and page; a gap carries
// no page at all.
type encodedLink struct {
	URL    *string `json:"url"`
	Label  string  `json:"label"`
	Page   *int    `json:"page"`
	Active bool    `json:"active"`
}

// gapLinkOut is a gap entry as PHP's linkCollection encodes it: url, label
// and active, no page.
type gapLinkOut struct {
	URL    *string `json:"url"`
	Label  string  `json:"label"`
	Active bool    `json:"active"`
}

// normalizeLinks rewrites the paginator's links into the shape PHP's
// linkCollection encodes: every page link and the previous and next entries
// carry url, label, page and active (null url and page at the ends); gaps
// carry url, label and active, no page. The first and last labels become
// the request locale's pagination.previous and pagination.next translations,
// the way PHP's paginator translates them.
func normalizeLinks(ctx context.Context, raw json.RawMessage) (json.RawMessage, error) {
	var elements []json.RawMessage
	if err := jsonv2.Unmarshal(raw, &elements); err != nil {
		return nil, err
	}

	out := make([]any, len(elements))
	for i, element := range elements {
		var link encodedLink
		if err := jsonv2.Unmarshal(element, &link); err != nil {
			return nil, err
		}

		if link.Page == nil && link.Label == "..." {
			out[i] = gapLinkOut{URL: link.URL, Label: link.Label, Active: link.Active}

			continue
		}

		out[i] = encodedLink{URL: link.URL, Label: link.Label, Page: link.Page, Active: link.Active}
	}

	if len(out) > 0 {
		if first, ok := out[0].(encodedLink); ok {
			first.Label = T(ctx, "pagination.previous", nil)
			out[0] = first
		}
		if last, ok := out[len(out)-1].(encodedLink); ok {
			last.Label = T(ctx, "pagination.next", nil)
			out[len(out)-1] = last
		}
	}

	return jsonv2.Marshal(out)
}

// StatusCreated is the status the PHP sendResponse answers a created
// resource with; it exists so callers can write
// compat.OK(data, message).WithStatus(compat.StatusCreated) without
// importing net/http.
const StatusCreated = http.StatusCreated
