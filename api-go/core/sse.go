package core

// The server side of an append-only event log read over SSE, shared by the
// Course Builder (ADR 0011) and the course tutor (ADR 0105). The caller
// supplies how to read the rows after an id and, optionally, a cheap "last
// event" marker (a cache value bumped on every append): the loop only queries
// the table when the marker moved and falls back to polling it when there is
// none. Each row is sent with its id so a client resumes with
// Last-Event-ID. The connection closes after MaxSeconds (so a worker is not
// held; the client reconnects with the last id), when the client is gone, or
// right after a row the Last callback calls final. A comment ping goes out
// every PingSeconds to keep proxies from closing an idle stream.
//
// The Go port of api/packages/core/src/Http/Sse/EventStream.php: Symfony's
// StreamedResponse becomes web.Stream, which flushes each write, and the
// connection-abort check becomes the request context's cancellation.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"reflect"
	"strings"
	"time"

	"go.laravel.com/web"
)

// PingSeconds is the default idle ping interval, the PHP
// EventStream::PING_SECONDS.
const PingSeconds = 10

// SSEvent is one event row of the stream: an id and a payload. The Go
// counterpart of the PHP row objects (an int id and an array payload).
type SSEvent struct {
	ID      int64
	Payload map[string]any
}

// EventStreamOptions configures the SSE loop. It is the Go counterpart of
// the PHP EventStream::response arguments.
type EventStreamOptions struct {
	// Fetch answers the rows after the given id, in id order. The Go
	// counterpart of the PHP fetch closure.
	Fetch func(ctx context.Context, after int64) ([]SSEvent, error)
	// Marker is a cheap "last event" value that changes when rows were
	// appended; a nil answer (or an error) means unknown, and the loop then
	// polls Fetch on every pass. The Go counterpart of the PHP marker
	// closure.
	Marker func(ctx context.Context) (any, error)
	// After is the id to resume after: the request's Last-Event-ID.
	After int64
	// MaxSeconds caps the connection; zero or less closes it right after
	// the first pass.
	MaxSeconds int
	// PollMs is the delay between polls; at least 100 (the PHP pollMs).
	PollMs int
	// Preamble is sent first as an event without an id (not stored, not
	// resumable); nil sends none.
	Preamble any
	// Last reports the row after which the stream ends; nil never ends on
	// a row.
	Last func(row SSEvent) bool
	// PingSeconds is the idle ping interval; zero pings on every pass (the
	// PHP pingSeconds, default PING_SECONDS).
	PingSeconds int
}

// EventStream answers the SSE stream the PHP EventStream::response builds.
// ctx carries the request: its cancellation ends the stream when the client
// is gone, the way the PHP connection_aborted() check does. The response
// carries the headers that keep proxies from buffering the stream.
func EventStream(ctx context.Context, opts EventStreamOptions) *web.Response {
	pollMs := opts.PollMs
	if pollMs < 100 {
		pollMs = 100
	}
	pingSeconds := opts.PingSeconds

	return web.Stream(func(w io.Writer) error {
		// The reconnect hint and the preamble, then the loop.
		if _, err := fmt.Fprint(w, "retry: 1000\n\n"); err != nil {
			return err
		}
		if opts.Preamble != nil {
			data, err := sseJSON(opts.Preamble)
			if err != nil {
				return err
			}
			if _, err := fmt.Fprintf(w, "data: %s\n\n", data); err != nil {
				return err
			}
		}

		after := opts.After
		deadline := time.Now().Add(time.Duration(opts.MaxSeconds) * time.Second)
		lastPing := time.Now()
		var seen any
		haveSeen := false

		for {
			// The marker short-circuit: the table is only queried when the
			// marker moved or is unknown.
			var mark any
			known := false
			if opts.Marker != nil {
				if value, err := opts.Marker(ctx); err == nil && value != nil {
					mark = value
					known = true
				}
			}
			if !known || !haveSeen || !reflect.DeepEqual(mark, seen) {
				seen = mark
				haveSeen = true

				finished, err := sendRows(ctx, w, opts, &after)
				if err != nil {
					return err
				}
				if finished {
					return nil
				}
			}

			if opts.MaxSeconds <= 0 {
				return nil
			}
			select {
			case <-ctx.Done():
				return nil
			default:
			}

			if pingSeconds > 0 {
				if time.Since(lastPing) > time.Duration(pingSeconds)*time.Second {
					if _, err := fmt.Fprint(w, ": ping\n\n"); err != nil {
						return err
					}
					lastPing = time.Now()
				}
			} else {
				if _, err := fmt.Fprint(w, ": ping\n\n"); err != nil {
					return err
				}
				lastPing = time.Now()
			}

			select {
			case <-ctx.Done():
				return nil
			case <-time.After(time.Duration(pollMs) * time.Millisecond):
			}

			if !time.Now().Before(deadline) {
				return nil
			}
		}
	}).
		WithHeader("Content-Type", "text/event-stream").
		WithHeader("Cache-Control", "no-cache, no-transform").
		WithHeader("X-Accel-Buffering", "no").
		WithHeader("Connection", "keep-alive")
}

// sendRows sends every row Fetch answers after *after, updating *after as it
// goes, and reports whether the Last callback ended the stream on one of
// them. The Go port of the PHP loop's fetch-and-send block.
func sendRows(ctx context.Context, w io.Writer, opts EventStreamOptions, after *int64) (bool, error) {
	rows, err := opts.Fetch(ctx, *after)
	if err != nil {
		return false, err
	}

	for _, row := range rows {
		data, err := sseJSON(row.Payload)
		if err != nil {
			return false, err
		}
		if _, err := fmt.Fprintf(w, "id: %d\ndata: %s\n\n", row.ID, data); err != nil {
			return false, err
		}
		*after = row.ID
		if opts.Last != nil && opts.Last(row) {
			return true, nil
		}
	}

	return false, nil
}

// sseJSON encodes a payload the way the PHP json_encode with
// JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES does: UTF-8 as it is and
// no HTML escaping.
func sseJSON(payload any) (string, error) {
	var buf bytes.Buffer
	encoder := json.NewEncoder(&buf)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(payload); err != nil {
		return "", err
	}

	return strings.TrimRight(buf.String(), "\n"), nil
}