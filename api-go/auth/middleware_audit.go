package auth

import (
	"context"
	"log/slog"
	"math"
	"regexp"
	"slices"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/core"
)

// This file holds RecordAgentAudit, the Go port of
// Ulams\Auth\Http\Middleware\RecordAgentAudit (ADR 0074): the append-only
// agent audit log, one row per request made with a scoped token that changes
// something, plus reads of the users and reports areas (personal data).
// Request and response bodies are never stored. It also keeps the token's
// last_used_at / last_used_ip fresh and counts the request against the
// token's daily usage row.
//
// The PHP middleware is a handle/terminate pair: handle() stamps the start
// time, terminate() runs after the response is sent. The Go port is one
// middleware that runs its work after next() returns — the framework's
// middleware-after pattern: the code after next runs once the response is
// ready, with the request context still alive for the database writes
// (r.AfterResponse runs after the context is canceled). The audit write
// therefore delays the response by its duration instead of running after the
// flush; the work is in-process, notes §7. See
// port/packages/auth/deviations.md.

// auditState is the state RecordAgentAudit and EnforceTokenScopes share
// through the request context: the scope area EnforceTokenScopes resolved
// and whether the token's rate limit refused the request. The PHP carries
// the same two values in request attributes ('ulams.scope_area',
// 'ulams.rate_limited'); the framework has no attribute bag, so the outer
// middleware (RecordAgentAudit) creates the state, passes it downstream and
// reads it after the response.
type auditState struct {
	// area is the scope area EnforceTokenScopes resolved for the route.
	area string

	// rateLimited reports whether the token's rate limit refused the
	// request, so the usage counters count it as rate_limited.
	rateLimited bool
}

// auditStateKey is the private context key the shared audit state travels
// under.
type auditStateKey struct{}

// MarkRateLimited sets the shared audit state's rateLimited flag, the PHP
// $request->attributes->set('ulams.rate_limited', true): a middleware that
// enforces its own rate limit (the identity package's ScimAuthenticate) marks
// the request so the usage counters count the refusal as rate_limited, not as
// an error. A request whose audit middleware did not run carries no state and
// the mark is a no-op.
func MarkRateLimited(r *web.Request) {
	if state, ok := r.Value(auditStateKey{}).(*auditState); ok {
		state.rateLimited = true
	}
}

// touchAfterSeconds is the PHP RecordAgentAudit::TOUCH_AFTER_SECONDS: the
// last-used touch skips the write when the stored touch is younger than this
// and comes from the same IP.
const touchAfterSeconds = 60

// RecordAgentAudit is the Go port of
// Ulams\Auth\Http\Middleware\RecordAgentAudit. A failure to log never fails
// the request: every error is logged and swallowed, the PHP report($e).
type RecordAgentAudit struct{}

// Handle runs the request, then records the audit after the response is
// ready.
func (RecordAgentAudit) Handle(r *web.Request, next web.Next) *web.Response {
	state := &auditState{}
	started := time.Now()

	ctx := context.WithValue(r.Context(), auditStateKey{}, state)

	// Resolve the scoped token once and cache it for the rest of the
	// request, the way the PHP TokenContext::resolve caches in the request
	// attribute bag: EnforceTokenScopes downstream reads the cached context
	// instead of resolving again. A request without a scoped token caches
	// the nil answer.
	tc, err := Resolve(r)
	if err != nil {
		// The PHP resolves in terminate() inside a try/catch: a failure
		// never fails the request. EnforceTokenScopes resolves again
		// downstream and fails loudly there, as the PHP does.
		slog.ErrorContext(r, "Resolving the scoped token failed.", "error", err)
	} else if tc != nil {
		ctx = WithTokenContext(ctx, tc)
	}

	res := next(r.WithContext(ctx))

	recordAgentAudit(r, tc, state, res, started)

	return res
}

// recordAgentAudit is the Go counterpart of RecordAgentAudit::terminate().
func recordAgentAudit(r *web.Request, tc *TokenContext, state *auditState, res *web.Response, started time.Time) {
	if tc == nil {
		return
	}

	if err := recordAudit(r, tc, state, res, started); err != nil {
		slog.ErrorContext(r, "Recording the agent audit failed.", "error", err)
	}
}

// recordAudit writes the audit row, the usage counters and the last-used
// touch. It answers the first error; the caller logs and swallows it.
func recordAudit(r *web.Request, tc *TokenContext, state *auditState, res *web.Response, started time.Time) error {
	// Keep last_used_at / last_used_ip fresh, the PHP touch().
	if err := touchToken(r, tc); err != nil {
		return err
	}

	// Count the request against today's usage row, the PHP
	// TokenUsage::record().
	if err := RecordUsage(r, tc.TokenID, res.Status, state.rateLimited); err != nil {
		return err
	}

	// Only requests that change something are audited, plus reads of the
	// users and reports areas (personal data).
	write := !slices.Contains([]string{"GET", "HEAD", "OPTIONS"}, r.Method)

	area := state.area
	if area == "" {
		// EnforceTokenScopes did not run or resolved no area: recompute
		// it, the same answer the PHP attribute carries.
		if requirement := Requirement(r.Route().URI, r.Method); requirement != nil {
			area = requirement.Area
		}
	}

	if !write && !(area != "" && AuditsReads(area)) {
		return nil
	}

	ip := r.IP()
	duration := time.Since(started).Milliseconds()

	// The PHP truncates the path to 500 characters; the path always carries
	// at least the leading slash, so the truncated value is never null.
	path := "/" + strings.TrimLeft(r.URL.Path, "/")
	if runes := []rune(path); len(runes) > 500 {
		path = string(runes[:500])
	}

	row := AgentAuditLog{
		TokenID:        &tc.TokenID,
		AgentName:      tc.Meta.AgentName,
		Client:         limitString(r.Header.Get("X-Ulams-Client"), 32),
		UserAgent:      limitString(r.UserAgent(), 255),
		Method:         r.Method,
		Path:           path,
		Status:         int64(res.Status),
		DryRun:         parseDryRun(r.Header.Get("X-Ulams-Dry-Run")),
		IdempotencyKey: limitString(r.Header.Get("Idempotency-Key"), 255),
		IP:             &ip,
		DurationMs:     &duration,
	}

	if tc.User != nil {
		row.UserID = &tc.User.ID
	}

	if name := r.Route().Name; name != "" {
		row.RouteName = &name
	}

	row.RouteParams = routeParams(r)

	// The PHP reads the 'ulams.request_id' attribute (the core RequestId
	// middleware) and falls back to the X-Request-Id header.
	requestID := core.RequestID(r)
	if requestID == "" {
		requestID = r.Header.Get("X-Request-Id")
	}
	row.RequestID = limitString(requestID, 64)

	return model.Create(r, &row)
}

// touchToken is the Go counterpart of the PHP RecordAgentAudit::touch: it
// keeps the token's last_used_at / last_used_ip fresh and skips the write
// when the stored touch is younger than touchAfterSeconds and comes from the
// same IP.
func touchToken(r *web.Request, tc *TokenContext) error {
	meta := tc.Meta
	ip := r.IP()
	now := date.Now(r)

	if meta.LastUsedAt != nil &&
		math.Abs(now.Sub(*meta.LastUsedAt).Seconds()) < touchAfterSeconds &&
		meta.LastUsedIP != nil && *meta.LastUsedIP == ip {
		return nil
	}

	return model.Update(r, &meta, db.Values{
		"last_used_at": now,
		"last_used_ip": ip,
	})
}

// routeParamRe matches a route parameter placeholder, {name}, in a route
// URI; the name may carry a binding column ({post:slug}) or an optional
// marker ({user?}).
var routeParamRe = regexp.MustCompile(`\{([^}]+)\}`)

// routeParams is the Go counterpart of the PHP RecordAgentAudit::params:
// the route's parameters as a JSON map. The PHP reads the router's resolved
// parameters ($route->parameters()); the framework exposes them one by one
// (r.PathValue), so the parameter names are read from the route URI and each
// value with PathValue. A route with no parameters answers an empty map;
// the PHP stores an empty array there (deviations.md).
func routeParams(r *web.Request) *db.JSON[map[string]any] {
	uri := r.Route().URI
	if uri == "" {
		return nil
	}

	params := map[string]any{}
	for _, match := range routeParamRe.FindAllStringSubmatch(uri, -1) {
		name := match[1]
		if i := strings.IndexAny(name, ":?"); i >= 0 {
			name = name[:i]
		}
		params[name] = r.PathValue(name)
	}

	return &db.JSON[map[string]any]{V: params}
}

// parseDryRun is the Go counterpart of PHP's filter_var($value,
// FILTER_VALIDATE_BOOLEAN): "1", "true", "on" and "yes" in any case are
// true, everything else false.
func parseDryRun(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "1", "true", "on", "yes":
		return true
	}

	return false
}

// limitString is the Go counterpart of the PHP RecordAgentAudit::limit: the
// value truncated to max characters, or nil when empty. PHP's mb_substr
// counts characters, so the truncation counts runes.
func limitString(value string, max int) *string {
	if value == "" {
		return nil
	}

	runes := []rune(value)
	if len(runes) > max {
		runes = runes[:max]
	}

	truncated := string(runes)

	return &truncated
}
