package tenancy

import (
	"context"
	"crypto/subtle"
	"net"
	"net/http"
	"strings"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/redis"
	"go.laravel.com/web"
)

// The tenant Prometheus gauges and the GET /metrics endpoint, the Go
// counterparts of Ulams\Tenancy\Observability\TenantMetrics and
// Ulams\Tenancy\Http\Controllers\MetricsController.
//
// The core package owns the metrics registry (core.MetricsRegistry) and the
// Prometheus text renderer, but the tenancy package cannot import core: core
// imports tenancy (its heartbeat and queue code read the tenant cache), so
// the import would be a cycle. The two boundaries that cross it are:
//
//   - the collector: tenancy answers MetricFamily values (below) and the
//     core package converts them when it registers the collector through the
//     RegisterMetricsCollector hook it installs (core/package.go);
//   - the scrape: the handler resolves the registry through the
//     metricsRenderer interface with laravel.ServicesOf, which the framework
//     matches structurally, so no import is needed.
//
// The PHP registers the tenancy collector on the platform process only
// (TenantContext::isPlatform()); the Go process serves every host, so the
// collector is registered always and the /metrics route gates the host
// (deviations.md).

// MetricFamily is one Prometheus metric family as the tenancy collector
// answers it: a name, a type, a help text and samples. It mirrors the core
// package's Metric type, which tenancy cannot name (deviations.md).
type MetricFamily struct {
	Name    string
	Type    string
	Help    string
	Samples []MetricSample
}

// MetricSample is one Prometheus sample: a value and its labels. It mirrors
// the core package's Sample type.
type MetricSample struct {
	Value  float64
	Labels []MetricLabel
}

// MetricLabel is one label of a Prometheus sample. It mirrors the core
// package's Label type.
type MetricLabel struct {
	Name  string
	Value string
}

// RegisterMetricsCollector is installed by the core package during its
// Register: it adds a named collector to the application's metrics registry,
// converting the tenancy metric shape to the registry's. The core package
// imports tenancy, not the other way around, so tenancy cannot name
// core.MetricsRegistry; the bootstrap lists core before tenancy, so the hook
// is in place by the time tenancy's Register runs. The nil check in Register
// covers an application build that lists no core package.
var RegisterMetricsCollector func(name string, collector func(ctx context.Context) ([]MetricFamily, error))

// metricsRenderer is the interface the core package's *core.MetricsRegistry
// satisfies — its Render method, which takes only standard library types.
// laravel.ServicesOf resolves it from the context, so the /metrics handler
// renders the registry without tenancy importing core.
type metricsRenderer interface {
	Render(ctx context.Context) string
}

// metricsSettings holds the ulams.core.metrics settings the /metrics gate
// and the tenant collector read: the scrape token, the CIDRs served without
// a token and the queues the queue gauge reports. The core package owns the
// PHP config (ulams.core.metrics), but tenancy cannot import core, so the
// settings are read from the same environment variables at registration
// (deviations.md).
type metricsSettings struct {
	// Token is ulams.core.metrics.token (env METRICS_TOKEN): the bearer
	// token GET /metrics accepts.
	Token string
	// AllowedCIDRs is ulams.core.metrics.allowed_cidrs (env
	// METRICS_ALLOWED_CIDRS): the callers GET /metrics serves without a
	// token.
	AllowedCIDRs []string
	// Queues is ulams.core.metrics.queues (env METRICS_QUEUES): the queues
	// the tenant queue gauge reports.
	Queues []string
}

// The PHP config's defaults for ulams.core.metrics.allowed_cidrs and
// ulams.core.metrics.queues; core/config.go carries the same values.
const (
	defaultMetricsCIDRs  = "127.0.0.0/8,10.0.0.0/8,172.16.0.0/12,192.168.0.0/16,::1/128,fc00::/7"
	defaultMetricsQueues = "default,broadcast,video,builder,queue-long-job"
)

// readMetricsSettings reads the metrics settings from the environment, the
// way the core package reads ulams.core.metrics.
func readMetricsSettings(env *config.Env) metricsSettings {
	return metricsSettings{
		Token:        env.String("METRICS_TOKEN"),
		AllowedCIDRs: splitList(env.String("METRICS_ALLOWED_CIDRS", defaultMetricsCIDRs)),
		Queues:       splitList(env.String("METRICS_QUEUES", defaultMetricsQueues)),
	}
}

// splitList splits a comma-separated value into trimmed, non-empty items,
// the way the PHP config's $list helper does.
func splitList(value string) []string {
	var items []string
	for item := range strings.SplitSeq(value, ",") {
		if item = strings.TrimSpace(item); item != "" {
			items = append(items, item)
		}
	}

	return items
}

// tenantStatuses are the statuses the ulams_tenants gauge reports, in the
// order the PHP TenantMetrics iterates them.
var tenantStatuses = []string{StatusActive, StatusProvisioning, StatusFailed}

// CollectTenantMetrics computes the tenant gauges, the Go counterpart of
// Ulams\Tenancy\Observability\TenantMetrics::__invoke: the provisioned
// tenants by status, and — when the default queue connection runs on Redis —
// the depth of every active tenant's queues. A deployment whose queue runs
// elsewhere answers the tenant gauge only (deviations.md).
func (p *Package) CollectTenantMetrics(ctx context.Context) ([]MetricFamily, error) {
	counts, err := tenantStatusCounts(ctx)
	if err != nil {
		return nil, err
	}

	samples := make([]MetricSample, 0, len(tenantStatuses))
	for _, status := range tenantStatuses {
		samples = append(samples, MetricSample{
			Value:  float64(counts[status]),
			Labels: []MetricLabel{{Name: "status", Value: status}},
		})
	}

	metrics := []MetricFamily{{
		Name:    "ulams_tenants",
		Type:    "gauge",
		Help:    "Provisioned tenants by status.",
		Samples: samples,
	}}

	if redisQueue(ctx) {
		queueMetric, err := p.tenantQueues(ctx)
		if err != nil {
			return nil, err
		}

		metrics = append(metrics, queueMetric)
	}

	return metrics, nil
}

// tenantStatusCount is one row of the tenants table's status aggregate.
type tenantStatusCount struct {
	Status string `db:"status"`
	Total  int64  `db:"total"`
}

// tenantStatusCounts answers the tenants table's row count per status, the
// PHP TenantMetrics' selectRaw('status, count(*) as total')->groupBy('status').
// The query runs on the connection the context carries: the scrape arrives
// at a platform host, where no tenant pool is bound, so it reads the platform
// database the tenants table lives in.
func tenantStatusCounts(ctx context.Context) (map[string]int64, error) {
	rows, err := db.Select[tenantStatusCount](ctx,
		"select status, count(*) as total from tenants group by status")
	if err != nil {
		return nil, err
	}

	counts := make(map[string]int64, len(rows))
	for _, row := range rows {
		counts[row.Status] = row.Total
	}

	return counts, nil
}

// redisQueue reports whether the default queue connection runs on Redis,
// the PHP config('queue.connections.' . config('queue.default') . '.driver')
// === 'redis' check that gates the queue gauge.
func redisQueue(ctx context.Context) bool {
	cfg := config.From(ctx)

	conn, known := cfg.Queue.Connections[cfg.Queue.Default]

	return known && conn.Driver == "redis"
}

// tenantQueues answers the queue depth gauge, the PHP TenantMetrics' private
// tenantQueues: one sample per active tenant per configured queue, the depth
// of the tenant's queues. A tenant's Redis keys carry its own prefix, so the
// PHP reads them through a connection prefixed with the tenant's
// redis_prefix; the Go port prepends the prefix to every key instead
// (deviations.md).
func (p *Package) tenantQueues(ctx context.Context) (MetricFamily, error) {
	tenants, err := model.Query[Tenant]().
		WhereEq("status", StatusActive).
		Get(ctx)
	if err != nil {
		return MetricFamily{}, err
	}

	client := redis.From(ctx)

	samples := []MetricSample{}
	for _, tenant := range tenants {
		for _, queue := range p.metrics.Queues {
			size, err := queueSize(ctx, client, tenant.RedisPrefix, queue)
			if err != nil {
				return MetricFamily{}, err
			}

			samples = append(samples, MetricSample{
				Value: float64(size),
				Labels: []MetricLabel{
					{Name: "tenant", Value: tenant.Slug},
					{Name: "queue", Value: queue},
				},
			})
		}
	}

	return MetricFamily{
		Name:    "ulams_tenant_queue_size",
		Type:    "gauge",
		Help:    "Jobs waiting in a queue of an active tenant (Redis queue only).",
		Samples: samples,
	}, nil
}

// queueSize answers the depth of one queue of one tenant: the llen of
// queues:<name> plus the zcard of its :delayed and :reserved sorted sets,
// the PHP TenantMetrics' llen + zcard sum. The key carries the tenant's
// Redis prefix, the PHP connection's prefix option.
func queueSize(ctx context.Context, client redis.Client, prefix, queue string) (int64, error) {
	key := prefix + "queues:" + queue

	size, err := client.LLen(ctx, key).Result()
	if err != nil {
		return 0, err
	}

	delayed, err := client.ZCard(ctx, key+":delayed").Result()
	if err != nil {
		return 0, err
	}

	reserved, err := client.ZCard(ctx, key+":reserved").Result()
	if err != nil {
		return 0, err
	}

	return size + delayed + reserved, nil
}

// metricsTextContentType is the Content-Type GET /metrics answers, the PHP
// PrometheusText::CONTENT_TYPE. The core package carries the same value
// (core.PrometheusContentType); tenancy cannot import core, so it is
// repeated here.
const metricsTextContentType = "text/plain; version=0.0.4; charset=utf-8"

// Metrics answers GET /metrics for Prometheus, the Go counterpart of
// Ulams\Tenancy\Http\Controllers\MetricsController. The PHP controller runs
// on the platform process only (TenantContext::isPlatform()); the Go process
// serves every host, so the handler gates the host itself: a request that is
// not on a platform host, or that is on one but not allowed (below), gets
// the plain-text 404 the PHP controller answers. An allowed request renders
// the metrics registry the core package installed, with the PHP's
// Cache-Control: no-store.
func (p *Package) Metrics(r *web.Request) *web.Response {
	if !p.isPlatformHost(ResolveHost(r)) || !p.metricsAllowed(r) {
		return web.Text("Not found.").WithStatus(http.StatusNotFound)
	}

	res := web.Text(laravel.ServicesOf[metricsRenderer](r).Render(r))

	return res.
		WithHeader("Content-Type", metricsTextContentType).
		WithHeader("Cache-Control", "no-store")
}

// metricsAllowed reports whether the request may scrape the metrics, the PHP
// MetricsController::allowed: the bearer token (METRICS_TOKEN) when one is
// configured and matches, otherwise — and only when the request was not
// forwarded through a gateway — the client IP inside one of the allowed CIDRs
// (METRICS_ALLOWED_CIDRS).
func (p *Package) metricsAllowed(r *web.Request) bool {
	// The token. The PHP reads the server bag (HTTP_AUTHORIZATION), because
	// Passport blanks the header of a token it cannot validate and the scrape
	// token is not a JWT; the Go bare route runs no Passport middleware, so
	// the header arrives as sent and BearerToken extracts it. The comparison
	// is constant-time, the PHP hash_equals.
	if token, given := p.metrics.Token, r.BearerToken(); token != "" && given != "" &&
		subtle.ConstantTimeCompare([]byte(token), []byte(given)) == 1 {
		return true
	}

	// Behind a gateway the address of the real client matters, not the
	// gateway's: a request that was forwarded from outside carries one of
	// these headers and must present the token instead.
	if r.Header.Get("CF-Connecting-IP") != "" || r.Header.Get("X-Forwarded-For") != "" {
		return false
	}

	ip := net.ParseIP(r.IP())
	if ip == nil {
		return false
	}

	// The CIDR check, the PHP IpUtils::checkIp: the standard net package
	// parses the configured CIDRs and matches the client IP (deviations.md).
	// A configured plain address keeps the IpUtils behaviour of matching it
	// exactly.
	for _, cidr := range p.metrics.AllowedCIDRs {
		if _, network, err := net.ParseCIDR(cidr); err == nil {
			if network.Contains(ip) {
				return true
			}

			continue
		}

		if plain := net.ParseIP(cidr); plain != nil && plain.Equal(ip) {
			return true
		}
	}

	return false
}