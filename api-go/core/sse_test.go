package core_test

// The SSE reader loop's endpoint tests (EventStreamTest, ADR 0105). The PHP
// test registers a /sse-test route in setUp that streams fixed rows after the
// Last-Event-ID; the Go port registers the same route on a Bare option so the
// streamed body is produced when the response is sent through the kernel (a
// web.Stream body is only rendered by the kernel, so it cannot be read from a
// direct EventStream call). The route mirrors the PHP setUp: it streams the
// given rows after the Last-Event-ID and honours the max, preamble, last and
// ping query parameters.

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/laraveltest"
	"go.laravel.com/routing"
	"go.laravel.com/web"

	"app/core"
	"app/tests"
)

// sseRows builds the rows the PHP EventStreamTest's setUp builds: ids 10 to
// 40, the third one a RUN_FINISHED, each carrying the text "é".
func sseRows() []core.SSEvent {
	rows := make([]core.SSEvent, 0, 4)
	for _, n := range []int{1, 2, 3, 4} {
		kind := "TEXT"
		if n == 3 {
			kind = "RUN_FINISHED"
		}
		rows = append(rows, core.SSEvent{
			ID:      int64(n * 10),
			Payload: map[string]any{"type": kind, "n": n, "text": "é"},
		})
	}
	return rows
}

// sseClient builds the test application the PHP EventStreamTest's setUp
// builds: the full app plus a /sse-test route that streams the given rows.
func sseClient(t *testing.T, rows []core.SSEvent) *laraveltest.Client {
	return tests.New(t, laraveltest.OptionFunc(func(_ testing.TB, options *laravel.Options) {
		options.Routes.Bare = func(route *routing.Router, _ *config.Config) {
			route.Get("/sse-test", sseTestHandler(rows))
		}
	}))
}

// sseTestHandler builds the /sse-test route handler the PHP test's setUp
// builds: it streams rows after the Last-Event-ID, and the max, preamble,
// last and ping query parameters switch the stream's behaviour on.
func sseTestHandler(rows []core.SSEvent) func(*web.Request) *web.Response {
	return func(r *web.Request) *web.Response {
		opts := core.EventStreamOptions{
			Fetch: func(_ context.Context, after int64) ([]core.SSEvent, error) {
				var out []core.SSEvent
				for _, row := range rows {
					if row.ID > after {
						out = append(out, row)
					}
				}
				return out, nil
			},
			After:       lastEventID(r),
			MaxSeconds:  queryInt(r, "max"),
			PollMs:      100,
			PingSeconds: 10,
		}
		query := r.URL.Query()
		if query.Has("preamble") {
			opts.Preamble = map[string]any{"type": "HELLO"}
		}
		if query.Has("last") {
			opts.Last = func(row core.SSEvent) bool {
				return row.Payload["type"] == "RUN_FINISHED"
			}
		}
		if ping := query.Get("ping"); ping != "" {
			if n, err := strconv.Atoi(ping); err == nil {
				opts.PingSeconds = n
			}
		}

		return core.EventStream(r, opts)
	}
}

// lastEventID reads the request's Last-Event-ID header, the PHP
// $r->header('Last-Event-ID') ?: 0.
func lastEventID(r *web.Request) int64 {
	if value := r.Header.Get("Last-Event-ID"); value != "" {
		if n, err := strconv.ParseInt(value, 10, 64); err == nil {
			return n
		}
	}
	return 0
}

// queryInt reads an integer query parameter, the PHP (int) $r->query(name, 0).
func queryInt(r *web.Request, name string) int {
	if value := r.URL.Query().Get(name); value != "" {
		if n, err := strconv.Atoi(value); err == nil {
			return n
		}
	}
	return 0
}

// sseEvent is one parsed SSE event: its id (nil for the preamble) and its
// decoded data.
type sseEvent struct {
	id   *int
	data map[string]any
}

// readSSE parses an SSE body into its events, the PHP EventStreamTest::read:
// chunks are split on the blank line, an id line sets the id and a data line
// sets the data; chunks without data (the retry hint) are dropped.
func readSSE(body string) []sseEvent {
	var events []sseEvent
	for _, chunk := range strings.Split(strings.TrimSpace(body), "\n\n") {
		var id *int
		var data map[string]any
		for _, line := range strings.Split(chunk, "\n") {
			switch {
			case strings.HasPrefix(line, "id: "):
				if n, err := strconv.Atoi(strings.TrimPrefix(line, "id: ")); err == nil {
					id = &n
				}
			case strings.HasPrefix(line, "data: "):
				_ = json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &data)
			}
		}
		if data != nil {
			events = append(events, sseEvent{id: id, data: data})
		}
	}
	return events
}

// sseIDs collects the ids of the events that carry one.
func sseIDs(events []sseEvent) []int {
	ids := make([]int, 0, len(events))
	for _, event := range events {
		if event.id != nil {
			ids = append(ids, *event.id)
		}
	}
	return ids
}

func TestEventStreamSendsTheHeadersThatKeepProxiesFromBuffering(t *testing.T) {
	client := sseClient(t, sseRows())

	response := client.Get("/sse-test")
	response.AssertOK()
	if contentType := response.Header.Get("Content-Type"); !strings.HasPrefix(contentType, "text/event-stream") {
		t.Errorf("Content-Type = %q, want it to start with text/event-stream", contentType)
	}
	if buffering := response.Header.Get("X-Accel-Buffering"); buffering != "no" {
		t.Errorf("X-Accel-Buffering = %q, want no", buffering)
	}
	if cacheControl := response.Header.Get("Cache-Control"); !strings.Contains(cacheControl, "no-cache") {
		t.Errorf("Cache-Control = %q, want it to contain no-cache", cacheControl)
	}
	if !strings.HasPrefix(response.Body, "retry: 1000\n\n") {
		t.Errorf("body = %q, want it to start with the retry hint", response.Body)
	}
}

func TestEventStreamSendsThePreambleWithoutAnIDThenEveryRowWithItsID(t *testing.T) {
	client := sseClient(t, sseRows())

	response := client.Get("/sse-test?preamble=1")
	response.AssertOK()

	events := readSSE(response.Body)
	if len(events) < 5 {
		t.Fatalf("got %d events, want 5", len(events))
	}
	if events[0].data["type"] != "HELLO" {
		t.Errorf("events[0].data.type = %v, want HELLO", events[0].data["type"])
	}
	if events[0].id != nil {
		t.Errorf("events[0].id = %v, want nil", *events[0].id)
	}
	for i, want := range []int{10, 20, 30, 40} {
		if events[i+1].id == nil || *events[i+1].id != want {
			t.Errorf("events[%d].id = %v, want %d", i+1, events[i+1].id, want)
		}
	}
	if events[1].data["text"] != "é" {
		t.Errorf("events[1].data.text = %v, want é", events[1].data["text"])
	}
}

func TestEventStreamResumesAfterLastEventID(t *testing.T) {
	client := sseClient(t, sseRows())

	response := client.WithHeader("Last-Event-ID", "20").Get("/sse-test")
	response.AssertOK()

	want := []int{30, 40}
	if ids := sseIDs(readSSE(response.Body)); !equalInts(ids, want) {
		t.Errorf("ids = %v, want %v", ids, want)
	}
}

func TestEventStreamEndsAfterTheRowTheCallerCallsFinal(t *testing.T) {
	client := sseClient(t, sseRows())

	response := client.Get("/sse-test?last=1&max=5")
	response.AssertOK()

	want := []int{10, 20, 30}
	if ids := sseIDs(readSSE(response.Body)); !equalInts(ids, want) {
		t.Errorf("ids = %v, want %v", ids, want)
	}
}

func TestEventStreamClosesAfterTheTimeCapAndPingsWhileIdle(t *testing.T) {
	client := sseClient(t, nil)

	started := time.Now()
	response := client.Get("/sse-test?max=1&ping=0")
	elapsed := time.Since(started)
	response.AssertOK()

	if elapsed >= 3*time.Second {
		t.Errorf("the stream took %v, want under 3s", elapsed)
	}
	if !strings.Contains(response.Body, ": ping") {
		t.Errorf("body = %q, want it to contain a ping", response.Body)
	}
}

// equalInts reports whether two int slices hold the same values in order.
func equalInts(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}