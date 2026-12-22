package core

// The observability stack (api/packages/core/src/Observability): the
// Prometheus metric types and text renderer, the metrics registry the
// collectors register with, the core collector (queue sizes and ages, failed
// jobs, heartbeats, database connections), the heartbeat the scheduler and
// the queue worker write, and the request-id propagation for the outbound
// service calls. GET /metrics is the tenancy package's route (not yet
// ported): it renders the registry this package installs as a service
// (port/packages/core/deviations.md).

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/date"
	"go.laravel.com/queue"

	"app/tenancy"
)

// ---------------------------------------------------------------------------
// Metric (Metric.php)
// ---------------------------------------------------------------------------

// Label is one label of a Prometheus sample. The PHP labels are an ordered
// array; the Go port keeps the order with a slice, because the exposition
// format renders the labels in the order the collector wrote them.
type Label struct {
	Name  string
	Value string
}

// Sample is one Prometheus sample: a value and its labels. A nil Labels
// renders the sample without a label set, the way the PHP samples carry an
// optional labels array.
type Sample struct {
	Value  float64
	Labels []Label
}

// Metric is one Prometheus metric family: a name, a help text and samples.
// The Go port of the PHP Metric class.
type Metric struct {
	Name    string
	Type    string
	Help    string
	Samples []Sample
}

// Gauge builds a gauge metric family, the PHP Metric::gauge. The PHP samples
// are [value, labels] pairs; the Go port takes Sample values.
func Gauge(name, help string, samples []Sample) Metric {
	return Metric{Name: name, Type: "gauge", Help: help, Samples: samples}
}

// ---------------------------------------------------------------------------
// PrometheusText (PrometheusText.php)
// ---------------------------------------------------------------------------

// PrometheusContentType is the content type GET /metrics answers, the PHP
// PrometheusText::CONTENT_TYPE.
const PrometheusContentType = "text/plain; version=0.0.4; charset=utf-8"

// RenderPrometheusText renders metric families in the Prometheus text
// exposition format (version 0.0.4), the PHP PrometheusText::render. A
// family without samples is skipped.
func RenderPrometheusText(metrics []Metric) string {
	var out strings.Builder

	for _, metric := range metrics {
		if len(metric.Samples) == 0 {
			continue
		}

		out.WriteString("# HELP ")
		out.WriteString(metric.Name)
		out.WriteString(" ")
		out.WriteString(escapeHelp(metric.Help))
		out.WriteString("\n# TYPE ")
		out.WriteString(metric.Name)
		out.WriteString(" ")
		out.WriteString(metric.Type)
		out.WriteString("\n")

		for _, sample := range metric.Samples {
			out.WriteString(metric.Name)
			out.WriteString(renderLabels(sample.Labels))
			out.WriteString(" ")
			out.WriteString(formatNumber(sample.Value))
			out.WriteString("\n")
		}
	}

	return out.String()
}

// renderLabels renders the label set, or "" when the sample carries none.
func renderLabels(labels []Label) string {
	if len(labels) == 0 {
		return ""
	}

	var out strings.Builder
	out.WriteByte('{')
	for i, label := range labels {
		if i > 0 {
			out.WriteByte(',')
		}
		out.WriteString(label.Name)
		out.WriteString(`="`)
		out.WriteString(escapeLabel(label.Value))
		out.WriteByte('"')
	}
	out.WriteByte('}')

	return out.String()
}

// formatNumber renders a sample value the way the PHP number() does: an
// integer value renders without a decimal part, NaN and the infinities keep
// their exposition spellings, and a float renders with six decimals and the
// trailing zeros and dot trimmed, falling back to "0".
func formatNumber(value float64) string {
	switch {
	case math.IsNaN(value):
		return "NaN"
	case math.IsInf(value, 1):
		return "+Inf"
	case math.IsInf(value, -1):
		return "-Inf"
	case value == math.Trunc(value) && value >= -9.223372036854776e18 && value <= 9.223372036854776e18:
		return strconv.FormatInt(int64(value), 10)
	}

	text := strings.TrimRight(strconv.FormatFloat(value, 'f', 6, 64), "0")
	text = strings.TrimRight(text, ".")
	if text == "" || text == "-" {
		return "0"
	}

	return text
}

// escapeLabel escapes a label value: backslash, newline and double quote.
func escapeLabel(value string) string {
	return strings.NewReplacer(`\`, `\\`, "\n", `\n`, `"`, `\"`).Replace(value)
}

// escapeHelp escapes a help text: backslash and newline.
func escapeHelp(value string) string {
	return strings.NewReplacer(`\`, `\\`, "\n", `\n`).Replace(value)
}

// ---------------------------------------------------------------------------
// MetricsRegistry (MetricsRegistry.php)
// ---------------------------------------------------------------------------

// Collector computes one collector's metrics at scrape time. It takes the
// context the scrape carries, so its queries run on the connection the
// caller bound; the PHP collectors take no argument and read the default
// connection.
type Collector func(ctx context.Context) ([]Metric, error)

// MetricsRegistry holds the collectors, keyed by name in registration order.
// Collectors register themselves here (core, tenancy, ai, ...); GET /metrics
// renders what they return at scrape time. Nothing is stored between
// scrapes. A collector that panics or errors is reported in
// ulams_collector_up and skipped, so one broken source never hides the rest.
// The Go port of the PHP MetricsRegistry, which the core provider builds as
// a container singleton.
type MetricsRegistry struct {
	mu         sync.Mutex
	collectors []registryCollector
}

// registryCollector is one named collector.
type registryCollector struct {
	name string
	fn   Collector
}

// NewMetricsRegistry returns an empty registry.
func NewMetricsRegistry() *MetricsRegistry {
	return &MetricsRegistry{}
}

// Register adds a collector under name, replacing the collector registered
// under the same name, the way the PHP array assignment does.
func (r *MetricsRegistry) Register(name string, collector Collector) {
	r.mu.Lock()
	defer r.mu.Unlock()

	for i := range r.collectors {
		if r.collectors[i].name == name {
			r.collectors[i].fn = collector

			return
		}
	}

	r.collectors = append(r.collectors, registryCollector{name: name, fn: collector})
}

// Collect runs every collector and answers the metrics plus the
// ulams_collector_up gauge, the PHP MetricsRegistry::collect. A collector
// that panics or errors is logged as a warning and reported down, so the
// other collectors still answer.
func (r *MetricsRegistry) Collect(ctx context.Context) []Metric {
	r.mu.Lock()
	collectors := slices.Clone(r.collectors)
	r.mu.Unlock()

	var metrics []Metric
	status := make([]Sample, 0, len(collectors))

	for _, collector := range collectors {
		collected, err := runCollector(ctx, collector.fn)
		if err != nil {
			slog.WarnContext(ctx, "Metrics collector failed", "collector", collector.name, "error", err)
			status = append(status, Sample{Value: 0, Labels: []Label{{Name: "collector", Value: collector.name}}})

			continue
		}

		metrics = append(metrics, collected...)
		status = append(status, Sample{Value: 1, Labels: []Label{{Name: "collector", Value: collector.name}}})
	}

	metrics = append(metrics, Gauge("ulams_collector_up", "1 when the collector ran without error at this scrape.", status))

	return metrics
}

// Render collects and renders the exposition text, the PHP
// MetricsRegistry::render.
func (r *MetricsRegistry) Render(ctx context.Context) string {
	return RenderPrometheusText(r.Collect(ctx))
}

// runCollector runs one collector, turning a panic into an error so one
// broken collector never takes the scrape down, the PHP try/catch.
func runCollector(ctx context.Context, fn Collector) (metrics []Metric, err error) {
	defer func() {
		if v := recover(); v != nil {
			metrics = nil
			err = fmt.Errorf("%v", v)
		}
	}()

	return fn(ctx)
}

// MetricsFrom returns the metrics registry the application registered, the
// Go counterpart of resolving MetricsRegistry from the container. The
// tenancy package's GET /metrics route renders it (not yet ported).
func MetricsFrom(ctx context.Context) *MetricsRegistry {
	return laravel.ServicesOf[*MetricsRegistry](ctx)
}

// ---------------------------------------------------------------------------
// CoreMetrics (CoreMetrics.php)
// ---------------------------------------------------------------------------

// CollectCoreMetrics is the Go port of CoreMetrics::__invoke: the gauges the
// core owns, computed when Prometheus scrapes — queues, failed jobs,
// heartbeats and database connections. The spatie/laravel-health results
// (ResultStore::latestResults) are parked: no maintained Go library and the
// health package is not ported (port/packages/core/deviations.md).
func CollectCoreMetrics(ctx context.Context) ([]Metric, error) {
	metrics := []Metric{
		Gauge("ulams_up", "The application answered the scrape.", []Sample{{Value: 1}}),
	}

	sizes, ages, queued, err := queueSamples(ctx)
	if err != nil {
		return nil, err
	}
	if queued {
		metrics = append(metrics,
			Gauge("ulams_queue_size", "Jobs waiting in a queue (pending, delayed and reserved).", sizes),
			Gauge("ulams_queue_oldest_job_age_seconds", "Age of the oldest pending job in a queue, 0 when it is empty.", ages),
		)
	}

	failed, err := failedJobsCount(ctx)
	if err != nil {
		return nil, err
	}
	metrics = append(metrics, Gauge("ulams_failed_jobs", "Rows in the failed jobs table.", []Sample{{Value: float64(failed)}}))

	metrics = append(metrics, heartbeatsMetric(ctx))

	connections, postgres, err := databaseConnections(ctx)
	if err != nil {
		return nil, err
	}
	if postgres {
		metrics = append(metrics, connections)
	}

	return metrics, nil
}

// MetricQueues answers the queues whose depth and oldest job the metrics
// report (ulams.core.metrics.queues), the PHP CoreMetrics::queues.
func MetricQueues(ctx context.Context) []string {
	return ConfigFrom(ctx).Metrics.Queues
}

// queueSamples answers one size and one age sample per configured queue. It
// reports false when the default connection's driver is not one the PHP
// driver() accepts (database, redis), the way the PHP metrics answer null
// then. The sizes and ages come from the framework's queue.Sizes, which the
// database and redis drivers implement; the PHP reads the jobs table and
// the redis list directly (port/packages/core/deviations.md).
func queueSamples(ctx context.Context) (sizes, ages []Sample, queued bool, err error) {
	cfg := config.From(ctx)
	connection := cfg.Queue.Default
	conn, known := cfg.Queue.Connections[connection]
	if !known || (conn.Driver != "database" && conn.Driver != "redis") {
		return nil, nil, false, nil
	}

	q := queue.From(ctx)
	for _, name := range MetricQueues(ctx) {
		state, supported, err := q.Sizes(ctx, connection, name)
		if err != nil {
			return nil, nil, false, err
		}
		if !supported {
			continue
		}

		sizes = append(sizes, Sample{Value: float64(state.Total()), Labels: []Label{{Name: "queue", Value: name}}})

		age := 0
		if !state.OldestPending.IsZero() {
			age = max(int(date.Now(ctx).Sub(state.OldestPending).Seconds()), 0)
		}
		ages = append(ages, Sample{Value: float64(age), Labels: []Label{{Name: "queue", Value: name}}})
	}

	return sizes, ages, true, nil
}

// failedJobsCount counts the rows of the failed jobs table, the PHP
// failedJobs.
func failedJobsCount(ctx context.Context) (int, error) {
	table := config.From(ctx).Queue.Failed.Table
	if table == "" {
		table = "failed_jobs"
	}

	return db.Table(table).Count(ctx)
}

// heartbeatsMetric answers the heartbeat ages, the PHP heartbeats: one
// sample per heartbeat that was ever beaten, absent otherwise.
func heartbeatsMetric(ctx context.Context) Metric {
	var samples []Sample
	for _, name := range []string{HeartbeatScheduler, HeartbeatQueue} {
		if age, beaten := HeartbeatAge(ctx, name); beaten {
			samples = append(samples, Sample{Value: float64(age), Labels: []Label{{Name: "name", Value: name}}})
		}
	}

	return Gauge("ulams_heartbeat_age_seconds", "Seconds since the scheduler or a queue worker last beat; absent when it never did.", samples)
}

// pgStatRow is one row of the pg_stat_activity aggregate.
type pgStatRow struct {
	State string `db:"state"`
	Total int64  `db:"total"`
}

// databaseConnections answers the connection gauge from pg_stat_activity,
// the PHP databaseConnections. It reports false when the default database
// is not PostgreSQL, the way the PHP answers null on another driver.
func databaseConnections(ctx context.Context) (Metric, bool, error) {
	if !isPostgres(ctx) {
		return Metric{}, false, nil
	}

	rows, err := db.Select[pgStatRow](ctx,
		"select coalesce(state, 'background') as state, count(*) as total from pg_stat_activity where datname = current_database() group by 1")
	if err != nil {
		return Metric{}, false, err
	}

	samples := make([]Sample, 0, len(rows))
	for _, row := range rows {
		samples = append(samples, Sample{Value: float64(row.Total), Labels: []Label{{Name: "state", Value: row.State}}})
	}

	return Gauge("ulams_db_connections", "Connections to this database by state (pg_stat_activity).", samples), true, nil
}

// isPostgres reports whether the default database runs PostgreSQL, the PHP
// getDriverName() === 'pgsql' check. The framework selects the driver by the
// connection URL's scheme.
func isPostgres(ctx context.Context) bool {
	scheme, _, _ := strings.Cut(config.From(ctx).Database.URL, "://")

	return scheme == "postgres" || scheme == "postgresql"
}

// ---------------------------------------------------------------------------
// Heartbeat (Heartbeat.php)
// ---------------------------------------------------------------------------

// The heartbeat names and the staleness bound, the PHP Heartbeat constants.
const (
	// HeartbeatScheduler is the heartbeat the scheduled command writes.
	HeartbeatScheduler = "scheduler"
	// HeartbeatQueue is the heartbeat a queue worker writes.
	HeartbeatQueue = "queue"
	// HeartbeatStaleAfterSeconds is the bound above which a beat counts as
	// stale: the scheduler beats every minute.
	HeartbeatStaleAfterSeconds = 300

	// heartbeatTTL is the cache lifetime of a beat, the PHP 86400.
	heartbeatTTL = 24 * time.Hour
)

// heartbeatKey is the cache key of a heartbeat.
func heartbeatKey(name string) string {
	return "ulams:heartbeat:" + name
}

// HeartbeatBeat writes the current time under name in the (per-tenant
// prefixed) cache, the PHP Heartbeat::beat.
func HeartbeatBeat(ctx context.Context, name string) error {
	return tenancy.Cache(ctx).Put(ctx, heartbeatKey(name), date.Now(ctx).Unix(), heartbeatTTL)
}

// HeartbeatAge answers the seconds since the last beat of name, and false
// when there was none or the cache is unreachable, the PHP Heartbeat::age.
func HeartbeatAge(ctx context.Context, name string) (int, bool) {
	at, found, err := tenancy.Cache(ctx).Get[int64](ctx, heartbeatKey(name))
	if err != nil || !found {
		return 0, false
	}

	return max(int(date.Now(ctx).Unix()-at), 0), true
}

// ---------------------------------------------------------------------------
// Propagation (Propagation.php)
// ---------------------------------------------------------------------------

// PropagationHeaders answers the headers that carry the current request id
// to the services the API calls (H5P, PDF), so their logs share it, the PHP
// Propagation::headers. An empty map when the context carries no request id.
func PropagationHeaders(ctx context.Context) map[string]string {
	id := RequestID(ctx)
	if id == "" {
		return nil
	}

	return map[string]string{"X-Request-Id": id}
}