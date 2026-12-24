package core

// This file ports the five global HTTP middleware the PHP core provider
// (api/packages/core/src/UlamsServiceProvider.php) applies to every request:
// RequestId, EnforceTrustedOrigin, SetTimezoneForUser, ProtectJsonResponses
// and Idempotency. The PHP middleware run after routing and authentication;
// the Go framework's global middleware run before routing, so the ports read
// the request path (r.URL.Path) instead of the matched route and resolve the
// tenant and the user themselves. The mapping is recorded in
// port/packages/core/deviations.md.

import (
	"bytes"
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/auth"
	"go.laravel.com/cache"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/log"
	"go.laravel.com/model"
	"go.laravel.com/str"
	"go.laravel.com/web"

	"app/compat"
	"app/models"
	"app/passport"
	"app/tenancy"
)

// ---------------------------------------------------------------------------
// RequestId
// ---------------------------------------------------------------------------

// requestIdHeader is the header RequestId reads and echoes, the PHP
// RequestId::HEADER.
const requestIdHeader = "X-Request-Id"

// requestIDKey is the private context key RequestId stores the request id
// under; RequestID reads it back.
type requestIDKey struct{}

// RequestId accepts a caller's X-Request-Id when it is a ULID or a UUID and
// replaces anything else with a fresh ULID, puts the id in the log context so
// every log line and every job dispatched from the request carries it, and
// echoes it in the response header (api/packages/core/src/Http/Middleware/
// RequestId.php, ADR 0074).
type RequestId struct{}

func (m RequestId) Handle(r *web.Request, next web.Next) *web.Response {
	id := r.Header.Get(requestIdHeader)
	if !isULID(id) && !isUUID(id) {
		id = str.ULID()
	}

	ctx := log.With(r.Context(), "request_id", id)
	ctx = context.WithValue(ctx, requestIDKey{}, id)

	res := next(r.WithContext(ctx))

	return res.WithHeader(requestIdHeader, id)
}

// RequestID returns the request id the RequestId middleware assigned to the
// request or context ctx carries, or "" when it carries none.
func RequestID(ctx context.Context) string {
	id, _ := ctx.Value(requestIDKey{}).(string)

	return id
}

// crockford is the ULID base-32 alphabet in upper case, omitting I, L, O and
// U, the way Laravel's Str::isUlid matches it case-insensitively.
const crockford = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

// isULID reports whether value is a 26-character ULID in any letter case.
func isULID(value string) bool {
	if len(value) != 26 {
		return false
	}
	for i := 0; i < len(value); i++ {
		c := value[i]
		if 'a' <= c && c <= 'z' {
			c -= 'a' - 'A'
		}
		if strings.IndexByte(crockford, c) < 0 {
			return false
		}
	}

	return true
}

// isUUID reports whether value is a UUID in the 8-4-4-4-12 hex form, the way
// Laravel's Str::isUuid matches it case-insensitively.
func isUUID(value string) bool {
	if len(value) != 36 {
		return false
	}
	for i := 0; i < len(value); i++ {
		switch {
		case i == 8 || i == 13 || i == 18 || i == 23:
			if value[i] != '-' {
				return false
			}
		default:
			c := value[i]
			if !('0' <= c && c <= '9' || 'a' <= c && c <= 'f' || 'A' <= c && c <= 'F') {
				return false
			}
		}
	}

	return true
}

// ---------------------------------------------------------------------------
// EnforceTrustedOrigin
// ---------------------------------------------------------------------------

// EnforceTrustedOrigin refuses POST, PUT, PATCH and DELETE whose Origin (or,
// without it, Sec-Fetch-Site) says the request was started by a page that is
// not one of the tenant's own apps (api/packages/core/src/Http/Middleware/
// EnforceTrustedOrigin.php). Clients that send neither header are not
// browsers and pass through to bearer-token authentication. Content origins
// never match, not even through the localhost patterns.
type EnforceTrustedOrigin struct {
	cfg *Config
	// env is the application environment the localhost fallback reads; the
	// PHP middleware reads app()->environment('production').
	env config.Environment
}

// NewEnforceTrustedOrigin builds the origin check from the registered
// ulams.core config and the application environment, the way the core
// package registers it. The auth package's ReturnUrlPolicy reuses the check
// for the redirect-based logins (port/packages/auth/deviations.md).
func NewEnforceTrustedOrigin(cfg *Config, env config.Environment) EnforceTrustedOrigin {
	return EnforceTrustedOrigin{cfg: cfg, env: env}
}

// IsTrusted reports whether origin is one of the tenant's own apps or an
// explicitly trusted origin, the exported counterpart of isTrusted for the
// auth package's ReturnUrlPolicy.
func (m EnforceTrustedOrigin) IsTrusted(origin string) bool {
	return m.isTrusted(origin)
}

func (m EnforceTrustedOrigin) Handle(r *web.Request, next web.Next) *web.Response {
	sec := m.cfg.Security
	if !sec.OriginCheck {
		return next(r)
	}
	switch r.Method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return next(r)
	}
	if len(sec.OriginExempt) > 0 && r.Is(sec.OriginExempt...) {
		return next(r)
	}

	if origin, ok := headerValue(r, "Origin"); ok {
		if m.isTrusted(origin) {
			return next(r)
		}

		return crossOriginRefused()
	}

	if site, ok := headerValue(r, "Sec-Fetch-Site"); ok {
		switch strings.ToLower(site) {
		case "same-origin", "none":
			return next(r)
		}

		return crossOriginRefused()
	}

	return next(r)
}

// isTrusted reports whether origin is one of the tenant's own apps or an
// explicitly trusted origin. Content origins are never trusted.
func (m EnforceTrustedOrigin) isTrusted(origin string) bool {
	parts, ok := parseOrigin(origin)
	if !ok {
		return false // "null" (sandboxed frames), garbage
	}

	if m.isContentOrigin(parts.host) {
		return false
	}

	for _, allowed := range m.allowList() {
		if allowed == parts {
			return true
		}
	}

	return m.env != config.Production &&
		m.cfg.Security.TrustLocalhostOutsideProduction &&
		(parts.host == "localhost" || strings.HasSuffix(parts.host, ".localhost"))
}

// allowList returns the parsed origins of the tenant's own apps and the
// configured trusted origins, dropping the content origins among them.
func (m EnforceTrustedOrigin) allowList() []originParts {
	urls := []string{
		m.cfg.Security.FrontendURL,
		m.cfg.Security.AdminURL,
		m.cfg.Security.AppURL,
	}
	urls = append(urls, m.cfg.Security.TrustedOrigins...)

	var allowed []originParts
	for _, u := range urls {
		if parts, ok := parseOrigin(u); ok && !m.isContentOrigin(parts.host) {
			allowed = append(allowed, parts)
		}
	}

	return allowed
}

// isContentOrigin reports whether host is a content origin: a `<slug>.content.
// <domain>` or `content.<domain>` host, or whatever CONTENT_ORIGIN says.
func (m EnforceTrustedOrigin) isContentOrigin(host string) bool {
	if slices.Contains(strings.Split(host, "."), "content") {
		return true
	}
	if m.cfg.Security.ContentOrigin != "" {
		if parts, ok := parseOrigin(m.cfg.Security.ContentOrigin); ok {
			return parts.host == host
		}
	}

	return false
}

// originParts is a parsed origin: scheme, host and port, the PHP isTrusted
// compares as [$scheme, $host, $port].
type originParts struct {
	scheme string
	host   string
	port   string
}

// parseOrigin parses an origin URL into its scheme, lower-cased host and port,
// defaulting the port to 443 for https and 80 for http. It reports false for
// anything that is not an http(s) URL with a host, the PHP parse.
func parseOrigin(raw string) (originParts, bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme == "" || u.Hostname() == "" {
		return originParts{}, false
	}

	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return originParts{}, false
	}

	port := u.Port()
	if port == "" {
		if scheme == "https" {
			port = "443"
		} else {
			port = "80"
		}
	}

	return originParts{scheme: scheme, host: strings.ToLower(u.Hostname()), port: port}, true
}

// headerValue returns the first value of the request header name and whether
// the header is present at all, so an empty header value is told apart from a
// missing one the way PHP's `$request->headers->get` returns null.
func headerValue(r *web.Request, name string) (string, bool) {
	values := r.Header.Values(name)
	if len(values) == 0 {
		return "", false
	}

	return values[0], true
}

func crossOriginRefused() *web.Response {
	return web.JSON(map[string]string{
		"message": "Cross-origin request refused",
	}).WithStatus(http.StatusForbidden)
}

// ---------------------------------------------------------------------------
// SetTimezoneForUser
// ---------------------------------------------------------------------------

// SetTimezoneForUser stores the CURRENT-TIMEZONE header a client sends on the
// authenticated user, so the user's next request runs in the timezone they
// last used (api/packages/core/src/Http/Middleware/
// SetTimezoneForUserMiddleware.php). Probes and scrapes on up and metrics
// carry no user and are skipped.
type SetTimezoneForUser struct{}

func (m SetTimezoneForUser) Handle(r *web.Request, next web.Next) *web.Response {
	if r.Is("up", "metrics") {
		return next(r)
	}

	timezone := r.Header.Get("Current-Timezone")
	if timezone == "" {
		return next(r)
	}

	tenant, hasTenant := resolveTenant(r)
	userID := resolveUserID(r, tenant, hasTenant)
	if userID == 0 {
		return next(r)
	}

	set := func(ctx context.Context) {
		var user models.User
		user, err := model.Query[models.User]().
			Scope(compat.NotDeleted[models.User]()).
			WhereEq("id", userID).
			First(ctx)
		if err != nil {
			return
		}
		if user.CurrentTimezone != nil && *user.CurrentTimezone == timezone {
			return
		}
		_ = model.Update(ctx, &user, db.Values{"current_timezone": timezone})
	}

	if hasTenant {
		_ = tenancy.Run(r, tenant, func(ctx context.Context) error {
			set(ctx)

			return nil
		})
	} else {
		set(r.Context())
	}

	return next(r)
}

// ---------------------------------------------------------------------------
// ProtectJsonResponses
// ---------------------------------------------------------------------------

// ProtectJsonResponses stops another origin's page from loading a JSON answer
// of the API in no-cors mode: a JSON response that does not already carry a
// Cross-Origin-Resource-Policy gets `same-origin`, and every JSON response
// gets `X-Content-Type-Options: nosniff`. Files are not JSON and keep their
// own policy (api/packages/core/src/Http/Middleware/
// ProtectJsonResponses.php).
type ProtectJsonResponses struct{}

func (m ProtectJsonResponses) Handle(r *web.Request, next web.Next) *web.Response {
	res := next(r)

	if !strings.Contains(res.Header.Get("Content-Type"), "application/json") {
		return res
	}

	if res.Header.Get("Cross-Origin-Resource-Policy") == "" {
		res.Header.Set("Cross-Origin-Resource-Policy", "same-origin")
	}
	res.Header.Set("X-Content-Type-Options", "nosniff")

	return res
}

// ---------------------------------------------------------------------------
// Idempotency
// ---------------------------------------------------------------------------

const (
	// idempotencyHeader is the header Idempotency reads, the PHP
	// Idempotency::HEADER.
	idempotencyHeader = "Idempotency-Key"
	// IdempotencyTTL is how long a stored response replays, the PHP
	// Idempotency::TTL_SECONDS (86400). It is exported so the ported
	// IdempotencyTest can assert the constant the way the PHP test does.
	IdempotencyTTL = 24 * time.Hour
	// idempotencyLockTTL is how long the in-progress lock lives, the PHP
	// Idempotency::LOCK_SECONDS (30).
	idempotencyLockTTL = 30 * time.Second
	// maxStoredBytes is the largest response body Idempotency stores, the PHP
	// Idempotency::MAX_STORED_BYTES.
	maxStoredBytes = 1048576
)

// idempotencyNotStored lists the statuses whose answers say nothing about the
// work, so the caller can retry; the PHP Idempotency::NOT_STORED.
var idempotencyNotStored = []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusTooManyRequests}

// Idempotency gives POST, PUT, PATCH and DELETE an Idempotency-Key so an agent
// or a CLI can retry after a timeout without doing the work twice
// (api/packages/core/src/Http/Middleware/Idempotency.php, ADR 0074). The same
// key with the same body replays the stored response for 24 hours with
// `Idempotent-Replayed: true`; the same key with a different body is 422
// idempotency_mismatch; a duplicate arriving while the first is still running
// is 409 idempotency_in_progress. Only authenticated requests take part.
//
// The PHP middleware scopes a key by host, user, method, route and key. The
// Go middleware runs before routing, so it scopes by the request path
// (r.URL.Path) instead of the matched route's URI, and it stores the response
// on the tenant-scoped cache so keys never replay across tenants.
type Idempotency struct{}

// storedResponse is the cached answer Idempotency replays.
type storedResponse struct {
	Hash    string            `json:"hash"`
	Status  int               `json:"status"`
	Body    string            `json:"body"`
	Headers map[string]string `json:"headers"`
}

func (m Idempotency) Handle(r *web.Request, next web.Next) *web.Response {
	keys := r.Header.Values(idempotencyHeader)
	if len(keys) == 0 {
		return next(r)
	}
	switch r.Method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return next(r)
	}

	key := keys[0]
	if key == "" || len(key) > 255 {
		return idempotencyError("The Idempotency-Key must be 1 to 255 characters.", "idempotency_key_invalid", http.StatusUnprocessableEntity)
	}

	tenant, hasTenant := resolveTenant(r)
	userID := resolveUserID(r, tenant, hasTenant)
	if userID == 0 {
		return next(r)
	}

	// Read the body to hash it, then hand it back to the handler.
	var raw []byte
	if r.Body != nil {
		var err error
		if raw, err = io.ReadAll(r.Body); err != nil {
			return web.Fail(err)
		}
		_ = r.Body.Close()
	}
	r.Body = io.NopCloser(bytes.NewReader(raw))

	hash := bodyHash(r, raw)
	base := idempotencyBase(strings.ToLower(r.Hostname()), strconv.FormatInt(userID, 10), r.Method, r.URL.Path, key)

	if hasTenant {
		var res *web.Response
		if err := tenancy.Run(r, tenant, func(ctx context.Context) error {
			res = runIdempotency(ctx, r, next, base, hash)

			return nil
		}); err != nil {
			return web.Fail(err)
		}

		return res
	}

	return runIdempotency(r.Context(), r, next, base, hash)
}

// runIdempotency replays a stored response, or runs the request under the
// in-progress lock and stores its answer. ctx carries the tenant (or the
// platform) whose cache scopes the key.
func runIdempotency(ctx context.Context, r *web.Request, next web.Next, base, hash string) *web.Response {
	c := tenancy.Cache(ctx)

	if stored, found, err := c.Get[storedResponse](ctx, base); err == nil && found {
		return replayStored(stored, hash)
	}

	var res *web.Response
	ran, err := c.Lock(base+":lock", idempotencyLockTTL).Run(ctx, func(ctx context.Context) error {
		// another worker may have finished between the first look and the lock
		if stored, found, err := c.Get[storedResponse](ctx, base); err == nil && found {
			res = replayStored(stored, hash)

			return nil
		}

		res = next(r)
		storeIdempotent(ctx, c, base, hash, res)

		return nil
	})
	if err != nil {
		return web.Fail(err)
	}
	if !ran {
		return idempotencyError("A request with this Idempotency-Key is still being processed.", "idempotency_in_progress", http.StatusConflict)
	}

	return res
}

// replayStored answers a stored response, or reports the body mismatch.
func replayStored(stored storedResponse, hash string) *web.Response {
	if stored.Hash != hash {
		return idempotencyError("This Idempotency-Key was already used with a different request body.", "idempotency_mismatch", http.StatusUnprocessableEntity)
	}

	res := web.Text(stored.Body).WithStatus(stored.Status)
	for name, value := range stored.Headers {
		res.Header.Set(name, value)
	}

	return res.WithHeader("Idempotent-Replayed", "true")
}

// storeIdempotent caches res when it says something about the work: a status
// below 500, none of the not-stored statuses, and a body of at most one
// megabyte. Only the headers a replay must reproduce are kept.
func storeIdempotent(ctx context.Context, c *cache.Cache, base, hash string, res *web.Response) {
	status := res.Status
	if status == 0 {
		status = http.StatusOK
	}
	if status >= 500 || slices.Contains(idempotencyNotStored, status) || res.Body == nil || len(res.Body) > maxStoredBytes {
		return
	}

	headers := map[string]string{}
	for _, name := range []string{"Content-Type", "Location", "Content-Disposition"} {
		if value := res.Header.Get(name); value != "" {
			headers[name] = value
		}
	}

	_ = c.Put(ctx, base, storedResponse{
		Hash:    hash,
		Status:  status,
		Body:    string(res.Body),
		Headers: headers,
	}, IdempotencyTTL)
}

// idempotencyBase returns the cache key a request's idempotency state lives
// under: a sha256 of the host, user, method, path and key, the PHP base.
func idempotencyBase(host, userID, method, path, key string) string {
	return "idempotency:" + sha256Hex(strings.Join([]string{host, userID, method, path, key}, "|"))
}

func idempotencyError(message, code string, status int) *web.Response {
	return web.JSON(map[string]any{
		"success": false,
		"message": message,
		"error":   code,
	}).WithStatus(status)
}

// bodyHash returns a sha256 of everything that identifies the request body:
// the query string and, for a multipart request, the field values and each
// uploaded file's name, original name, size and content hash (so two uploads
// of the same bytes hash alike even though their multipart boundaries differ),
// or the raw body otherwise. The PHP bodyHash.
func bodyHash(r *web.Request, raw []byte) string {
	payload := idemPayload{
		MediaType: mediaType(r.Header.Get("Content-Type")),
		Query:     r.URL.Query(),
	}

	if payload.MediaType == "multipart/form-data" {
		if _, params, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err == nil {
			if boundary, ok := params["boundary"]; ok {
				payload.Fields, payload.Files = parseMultipart(raw, boundary)
			} else {
				payload.Body = string(raw)
			}
		} else {
			payload.Body = string(raw)
		}
	} else {
		payload.Body = string(raw)
	}

	encoded, err := json.Marshal(payload)
	if err != nil {
		return sha256Hex(string(raw))
	}

	return sha256Hex(string(encoded))
}

// idemPayload is the canonical form bodyHash hashes.
type idemPayload struct {
	MediaType string              `json:"media_type"`
	Query     url.Values          `json:"query"`
	Body      string              `json:"body,omitempty"`
	Fields    map[string][]string `json:"fields,omitempty"`
	Files     []idemFile          `json:"files,omitempty"`
}

// idemFile is one uploaded file in the hash: its field name, original name,
// size and content hash, the PHP files entry.
type idemFile struct {
	Name     string `json:"name"`
	FileName string `json:"file_name"`
	Size     int64  `json:"size"`
	SHA1     string `json:"sha1"`
}

func mediaType(contentType string) string {
	mediaType, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		return ""
	}

	return mediaType
}

// parseMultipart reads a multipart body and returns its field values and its
// uploaded files, each reduced to name, original name, size and content hash.
func parseMultipart(raw []byte, boundary string) (map[string][]string, []idemFile) {
	form, err := multipart.NewReader(bytes.NewReader(raw), boundary).ReadForm(32 << 20)
	if err != nil {
		return nil, nil
	}

	var files []idemFile
	for name, headers := range form.File {
		for _, header := range headers {
			file, err := header.Open()
			if err != nil {
				continue
			}
			content, _ := io.ReadAll(file)
			_ = file.Close()

			sum := sha1.Sum(content)
			files = append(files, idemFile{
				Name:     name,
				FileName: header.Filename,
				Size:     header.Size,
				SHA1:     hex.EncodeToString(sum[:]),
			})
		}
	}
	// The files come from a map, so sort them to keep the hash stable.
	slices.SortFunc(files, func(a, b idemFile) int {
		return strings.Compare(a.Name+"\x00"+a.FileName, b.Name+"\x00"+b.FileName)
	})

	return form.Value, files
}

// ---------------------------------------------------------------------------
// shared helpers
// ---------------------------------------------------------------------------

// resolveTenant returns the tenant a request belongs to. The core middleware
// run before the tenancy Identify middleware, so the request context usually
// carries no tenant yet; the tenant is then resolved from the host through the
// registry, which reads the platform connection (safe here, because Identify
// has not bound a tenant database to the request yet).
func resolveTenant(r *web.Request) (tenancy.Tenant, bool) {
	if tenant, ok := tenancy.From(r); ok {
		return tenant, true
	}

	tenant, found, err := tenancy.RegistryFrom(r).Lookup(r, tenancy.ResolveHost(r))
	if err != nil || !found {
		return tenancy.Tenant{}, false
	}

	return tenant, true
}

// resolveUserID returns the authenticated user's id for r, or 0 for a guest.
// It reads the request's authentication guard, which the test client's
// ActingAs and a session set, and — when the request carries a bearer token
// and a tenant is known — verifies the token against the tenant the way the
// passport guard does.
func resolveUserID(r *web.Request, tenant tenancy.Tenant, hasTenant bool) int64 {
	if id := auth.ID(r); id != "" {
		if n, err := strconv.ParseInt(id, 10, 64); err == nil {
			return n
		}
	}

	token := r.BearerToken()
	if token == "" || !hasTenant {
		return 0
	}

	var userID int64
	_ = tenancy.Run(r, tenant, func(ctx context.Context) error {
		uid, _, err := passport.Verify(ctx, token)
		if err == nil {
			userID = uid
		}

		return nil
	})

	return userID
}

func sha256Hex(value string) string {
	sum := sha256.Sum256([]byte(value))

	return hex.EncodeToString(sum[:])
}