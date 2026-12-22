package core

// The core HTTP layer's services: the CSP report collector
// (CspReportService, ADR 0044) and the health check
// (HealthCheckService). Reports come from browsers without any credentials,
// so everything in them is untrusted: only a directive name from a fixed
// shape, the host of the blocked resource and the path of the page are kept,
// truncated, aggregated into one row with a counter. Every function takes the
// context the caller carries, so its queries run on the tenant's database.

import (
	"context"
	"fmt"
	"math"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/pagination"
	"go.laravel.com/redis"
)

// ---------------------------------------------------------------------------
// CspReportService
// ---------------------------------------------------------------------------

// maxPerRequest is the violations one report request records: browsers send
// one, the Reporting API batches a few (CspReportService::MAX_PER_REQUEST).
const maxPerRequest = 20

// cspKeywords are the blocked-uri keywords kept as they are
// (CspReportService::KEYWORDS).
var cspKeywords = []string{"inline", "eval", "data", "blob", "self", "wasm-eval", "trusted-types-policy", "trusted-types-sink"}

// directivePattern is the fixed shape a directive name must have: the first
// token of the violated directive, lower-case letters and hyphens, two to
// forty-one characters (CspReportService::normalise).
var directivePattern = regexp.MustCompile(`^[a-z][a-z-]{1,40}$`)

// cspViolation is one violation in the common shape both wire formats
// normalise to: the raw directive, blocked and document values of the report.
type cspViolation struct {
	directive any
	blocked   any
	document  any
}

// cspRow is the normalised row the collector aggregates: a directive name,
// the blocked host and the document path, all truncated.
type cspRow struct {
	Directive    string
	BlockedHost  string
	DocumentPath string
}

// RecordCspReports stores the violations of one report request (either wire
// format) and answers how many it recorded. The Go port of
// CspReportService::record: the violations are normalised to at most
// maxPerRequest rows and each is aggregated per unique row with an
// insert-or-ignore plus an increment inside a transaction.
func RecordCspReports(ctx context.Context, payload any) (int, error) {
	recorded := 0

	violations := cspViolations(payload)
	if len(violations) > maxPerRequest {
		violations = violations[:maxPerRequest]
	}

	for _, violation := range violations {
		row, ok := normaliseCspViolation(violation)
		if !ok {
			continue
		}

		err := db.Transaction(ctx, func(ctx context.Context) error {
			now := date.Now(ctx)

			// insertOrIgnore: the unique row exists or it is created with a
			// zero count.
			if _, err := db.Exec(ctx,
				`insert into csp_reports (directive, blocked_host, document_path, count, first_seen_at, last_seen_at) values (?, ?, ?, 0, ?, ?) on conflict do nothing`,
				row.Directive, row.BlockedHost, row.DocumentPath, now, now); err != nil {
				return err
			}

			// increment('count', 1, ['last_seen_at' => $now]).
			_, err := db.Exec(ctx,
				`update csp_reports set count = count + 1, last_seen_at = ? where directive = ? and blocked_host = ? and document_path = ?`,
				now, row.Directive, row.BlockedHost, row.DocumentPath)

			return err
		})
		if err != nil {
			return recorded, err
		}

		recorded++
	}

	return recorded, nil
}

// cspViolations parses both CSP wire formats and answers the violation
// objects in a common shape. `application/csp-report` is {"csp-report":
// {...}}; `application/reports+json` is a list of {"type": "csp-violation",
// "body": {...}}. The Go port of CspReportService::violations.
func cspViolations(payload any) []cspViolation {
	if m, ok := payload.(map[string]any); ok {
		if r, ok := m["csp-report"].(map[string]any); ok {
			return []cspViolation{{
				directive: coalesce(r["effective-directive"], r["violated-directive"]),
				blocked:   r["blocked-uri"],
				document:  r["document-uri"],
			}}
		}
	}

	list, ok := payload.([]any)
	if !ok {
		list = []any{payload}
	}

	var out []cspViolation
	for _, entry := range list {
		m, ok := entry.(map[string]any)
		if !ok || m["type"] != "csp-violation" {
			continue
		}

		b, ok := m["body"].(map[string]any)
		if !ok {
			continue
		}

		out = append(out, cspViolation{
			directive: coalesce(b["effectiveDirective"], b["violatedDirective"]),
			blocked:   coalesce(b["blockedURL"], b["blockedURI"]),
			document:  coalesce(b["documentURL"], b["documentURI"]),
		})
	}

	return out
}

// coalesce answers the first value that is not nil, the Go counterpart of
// the PHP ?? chains the service reads the report fields with.
func coalesce(values ...any) any {
	for _, value := range values {
		if value != nil {
			return value
		}
	}

	return nil
}

// normaliseCspViolation reduces one violation to the row the collector
// stores, or reports false when the violation carries nothing storable: the
// directive and the document must be strings, the directive's first token
// must match the fixed shape. The Go port of CspReportService::normalise.
func normaliseCspViolation(v cspViolation) (*cspRow, bool) {
	directive, ok1 := v.directive.(string)
	document, ok2 := v.document.(string)
	if !ok1 || !ok2 {
		return nil, false
	}

	// `script-src-elem 'self' ...` or `script-src-elem`: the first token, a
	// plain directive name.
	directive = strings.ToLower(cspFirstToken(strings.TrimSpace(directive)))
	if !directivePattern.MatchString(directive) {
		return nil, false
	}

	documentPath := cspDocumentPath(document)
	if documentPath == "" {
		documentPath = "/"
	}

	return &cspRow{
		Directive:    directive,
		BlockedHost:  cspBlockedHost(v.blocked),
		DocumentPath: truncateRunes(documentPath, 255),
	}, true
}

// cspFirstToken answers the substring before the first space, the PHP
// strtok with " ".
func cspFirstToken(s string) string {
	if i := strings.Index(s, " "); i >= 0 {
		return s[:i]
	}

	return s
}

// cspDocumentPath answers the path of a document URI, the PHP
// parse_url($document, PHP_URL_PATH).
func cspDocumentPath(document string) string {
	u, err := url.Parse(document)
	if err != nil {
		return ""
	}
	if u.Path != "" {
		return u.Path
	}

	return u.Opaque
}

// cspBlockedHost reduces a blocked-uri to the host the row keeps: a keyword
// stays as it is, a URL keeps its host with the port, a scheme-only URI
// (data:, blob:, about:) keeps the scheme, and anything else is "unknown".
// The Go port of CspReportService::blockedHost.
func cspBlockedHost(blocked any) string {
	s, ok := blocked.(string)
	if !ok || strings.TrimSpace(s) == "" {
		return "inline"
	}

	s = strings.ToLower(strings.TrimSpace(s))
	if slices.Contains(cspKeywords, s) {
		return s
	}

	u, err := url.Parse(s)
	if err != nil {
		return "unknown"
	}
	if host := u.Hostname(); host != "" {
		if port := u.Port(); port != "" {
			host = host + ":" + port
		}

		return truncateRunes(host, 255)
	}
	if u.Scheme != "" {
		return truncateRunes(u.Scheme, 32)
	}

	return "unknown"
}

// truncateRunes cuts s to at most n characters, the PHP mb_substr.
func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}

	return string(r[:n])
}

// ListCspReports answers one page of the tenant's CSP reports, newest first.
// perPage is clamped to 1..100 and defaults to 25, the PHP
// CspReportService::list.
func ListCspReports(ctx context.Context, perPage *int, page pagination.Page) (*pagination.Paginator[CspReport], error) {
	size := 25
	if perPage != nil {
		size = *perPage
	}
	page.Size = min(max(size, 1), 100)

	return model.Query[CspReport]().
		OrderByDesc("last_seen_at").
		OrderBy("id").
		Paginate(ctx, page)
}

// PruneCspReports deletes the rows whose last_seen_at is older than days
// days ago and answers how many, the PHP CspReportService::prune.
func PruneCspReports(ctx context.Context, days int) (int64, error) {
	cutoff := date.Now(ctx).AddDate(0, 0, -days)

	return model.Query[CspReport]().
		Where("last_seen_at", "<", cutoff).
		Delete(ctx)
}

// ---------------------------------------------------------------------------
// HealthCheckService
// ---------------------------------------------------------------------------

// HealthData is the health check's answer: the state of the database, of the
// cache's redis, the CPU load and the disk. The Go port of
// HealthCheckService::getHealthData.
type HealthData struct {
	DbStatus    string    `json:"db_status"`
	RedisStatus string    `json:"redis_status"`
	CpuUsage    string    `json:"cpu_usage"`
	Disk        DiskSpace `json:"disk"`
}

// DiskSpace is the disk part of the health check. The free, total and used
// keys are left out when the probe fails, the way PHP answers only a status
// then.
type DiskSpace struct {
	FreeSpace       *float64 `json:"free_space,omitempty"`
	TotalSpace      *float64 `json:"total_space,omitempty"`
	UsedSpace       *float64 `json:"used_space,omitempty"`
	PercentageUsage string   `json:"percentage_usage,omitempty"`
	Status          string   `json:"status"`
}

// GetHealthData answers the health check's data. Each part catches its own
// error and answers a message, the way HealthCheckService does.
func GetHealthData(ctx context.Context) HealthData {
	return HealthData{
		DbStatus:    dbStatus(ctx),
		RedisStatus: redisStatus(ctx),
		CpuUsage:    cpuUsage(),
		Disk:        diskSpace(),
	}
}

// dbStatus probes the database the context carries, the PHP
// HealthCheckService::getDbStatus.
func dbStatus(ctx context.Context) string {
	if _, err := db.Select[string](ctx, "select 1"); err != nil {
		return err.Error()
	}

	return "OK"
}

// redisProbeTimeout bounds the redis ping: the health check must answer even
// when the cache's redis is unreachable, and an unreachable address makes the
// connection pool retry each dial until it times out. Five seconds is far
// under the route timeout and far above a healthy redis round trip.
const redisProbeTimeout = 5 * time.Second

// redisStatus pings the framework's redis connection, the PHP
// HealthCheckService::getRedisStatus. The port has no redis of its own in
// the test environment, so the answer there is the "Connection failed"
// message PHP answers on failure.
func redisStatus(ctx context.Context) (out string) {
	defer func() {
		if v := recover(); v != nil {
			out = fmt.Sprintf("Connection failed: %v", v)
		}
	}()

	pingCtx, cancel := context.WithTimeout(ctx, redisProbeTimeout)
	defer cancel()

	res, err := redis.From(pingCtx).Ping(pingCtx).Result()
	if err != nil {
		return "Connection failed: " + err.Error()
	}
	if res == "PONG" {
		return "OK"
	}

	return "Unexpected response: " + res
}

// cpuUsage reads the one-minute load average, the PHP
// HealthCheckService::getCpuUsage (sys_getloadavg()[0]).
func cpuUsage() string {
	data, err := os.ReadFile("/proc/loadavg")
	if err != nil {
		return "Failed to get CPU usage: " + err.Error()
	}

	fields := strings.Fields(string(data))
	if len(fields) == 0 {
		return "Failed to get CPU usage: empty /proc/loadavg"
	}

	return fields[0]
}

// diskSpace measures the root filesystem, the PHP
// HealthCheckService::getDiskSpace.
func diskSpace() DiskSpace {
	var stat syscall.Statfs_t
	if err := syscall.Statfs("/", &stat); err != nil {
		return DiskSpace{Status: "Failed to get disk space: " + err.Error()}
	}

	block := float64(stat.Frsize)
	total := float64(stat.Blocks) * block
	free := float64(stat.Bavail) * block
	used := total - free
	percentage := math.Round(used/total*100*100) / 100

	return DiskSpace{
		FreeSpace:       &free,
		TotalSpace:      &total,
		UsedSpace:       &used,
		PercentageUsage: strconv.FormatFloat(percentage, 'f', -1, 64) + "%",
		Status:          "OK",
	}
}