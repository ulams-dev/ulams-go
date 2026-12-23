package tenancy_test

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"go.laravel.com/crypt"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/redis"

	"app/tenancy"
	"app/tests"
)

// The GET /metrics endpoint (task 101118): the platform host and scraper
// gate — a private-network CIDR or the bearer token, the forwarded-header
// refusal and the plain-text 404 — and the tenant gauges the tenancy
// collector renders. The tests build their own applications with tests.New;
// the metrics route is bare, so no platform keys or tokens are needed.

// createTenantWithStatus writes a tenant row with the given status, for the
// gauge test that counts the tenants by status.
func createTenantWithStatus(t *testing.T, ctx context.Context, client *laraveltest.Client, slug, status string) {
	t.Helper()

	tenant := tenancy.Tenant{
		Slug:        slug,
		Name:        slug,
		APIHost:     slug + ".localhost",
		FrontHost:   slug + ".app.localhost",
		AdminHost:   slug + ".admin.localhost",
		DBName:      "ulams_" + slug,
		DBUser:      "ulams_" + slug,
		DBPassword:  &crypt.Encrypted[string]{Value: "db-secret-" + slug},
		AppKey:      &crypt.Encrypted[string]{Value: "base64:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="},
		Bucket:      "ulams-" + slug,
		RedisPrefix: "ulams_" + slug + "_",
		Status:      status,
	}
	if err := model.Create(ctx, &tenant); err != nil {
		t.Fatalf("creating the %s tenant: %v", slug, err)
	}
}

// TestMetricsServesThePlatformHostFromAnAllowedNetwork proves the CIDR gate:
// a scraper on a private address gets the rendered registry, with the PHP
// controller's Content-Type and Cache-Control headers.
func TestMetricsServesThePlatformHostFromAnAllowedNetwork(t *testing.T) {
	client := tests.New(t)

	res := platformGet(t, client.WithIP("127.0.0.1"), "/metrics", platformHost, "")
	res.AssertOK()
	res.AssertHeader("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	res.AssertHeader("Cache-Control", "no-store")

	for _, gauge := range []string{"ulams_tenants", "ulams_collector_up"} {
		if !strings.Contains(res.Body, gauge) {
			t.Errorf("the scrape does not carry the %s gauge:\n%s", gauge, res.Body)
		}
	}
}

// TestMetricsAnswersThePlainText404FromADisallowedNetwork proves the other
// side of the CIDR gate: the test client's default address (192.0.2.1) is
// outside the allowed ranges, so a scraper without the token gets the
// plain-text 404 the PHP controller answers.
func TestMetricsAnswersThePlainText404FromADisallowedNetwork(t *testing.T) {
	client := tests.New(t)

	res := platformGet(t, client, "/metrics", platformHost, "")
	res.AssertNotFound()
	res.AssertSee("Not found.")
	res.AssertHeader("Content-Type", "text/plain; charset=utf-8")
}

// TestMetricsAcceptsTheBearerToken proves the token gate: a scraper that is
// not on an allowed network but carries the METRICS_TOKEN bearer token gets
// the registry; a wrong token gets the plain-text 404.
func TestMetricsAcceptsTheBearerToken(t *testing.T) {
	client := tests.New(t, laraveltest.Env(map[string]string{
		"METRICS_TOKEN": "scrape-secret",
	}))

	ok := platformGet(t, client, "/metrics", platformHost, "scrape-secret")
	ok.AssertOK()

	wrong := platformGet(t, client, "/metrics", platformHost, "wrong-secret")
	wrong.AssertNotFound()
	wrong.AssertSee("Not found.")
}

// TestMetricsRefusesForwardedRequestsThatCarryNoToken proves the gateway
// refusal: a request that was forwarded from outside (X-Forwarded-For or
// CF-Connecting-IP) must present the token even when it arrives from an
// allowed network.
func TestMetricsRefusesForwardedRequestsThatCarryNoToken(t *testing.T) {
	client := tests.New(t)

	for _, header := range [][2]string{
		{"X-Forwarded-For", "203.0.113.9"},
		{"CF-Connecting-IP", "203.0.113.9"},
	} {
		request := httptest.NewRequest(http.MethodGet, "/metrics", nil)
		request.Host = platformHost
		request.RemoteAddr = "127.0.0.1:1234"
		request.Header.Set(header[0], header[1])

		client.Do(request).
			AssertNotFound().
			AssertSee("Not found.")
	}
}

// TestMetricsAnswersThePlainText404OnANonPlatformHost proves the host gate:
// the metrics handler answers the plain-text 404 for a host that is not a
// platform host. The known-host enforcement is off so the request reaches
// the handler — with it on, the Identify middleware answers its own 404
// first, the PHP RejectUnknownHost parity (deviations.md).
func TestMetricsAnswersThePlainText404OnANonPlatformHost(t *testing.T) {
	client := tests.New(t, laraveltest.Env(map[string]string{
		"TENANCY_ENFORCE_HOSTS": "false",
	}))

	res := platformGet(t, client, "/metrics", "unknown.test", "")
	res.AssertNotFound()
	res.AssertSee("Not found.")
	res.AssertHeader("Content-Type", "text/plain; charset=utf-8")
}

// TestMetricsRendersTheTenantGauges proves the tenancy collector: the
// ulams_tenants gauge counts the provisioned tenants by status, the three
// statuses the PHP TenantMetrics reports, each with its label.
func TestMetricsRendersTheTenantGauges(t *testing.T) {
	client := tests.New(t)

	ctx, cancel := context.WithTimeout(client.Context(), 60*time.Second)
	defer cancel()

	createTenantWithStatus(t, ctx, client, "active-one", tenancy.StatusActive)
	createTenantWithStatus(t, ctx, client, "active-two", tenancy.StatusActive)
	createTenantWithStatus(t, ctx, client, "provisioning-one", tenancy.StatusProvisioning)
	createTenantWithStatus(t, ctx, client, "failed-one", tenancy.StatusFailed)

	res := platformGet(t, client.WithIP("127.0.0.1"), "/metrics", platformHost, "")
	res.AssertOK()
	res.AssertSee(`ulams_tenants{status="active"} 2`)
	res.AssertSee(`ulams_tenants{status="provisioning"} 1`)
	res.AssertSee(`ulams_tenants{status="failed"} 1`)
}

// TestMetricsRendersTheTenantQueueGauge proves the queue gauge: with the
// Redis queue driver and a reachable Redis, every active tenant answers a
// ulams_tenant_queue_size sample per configured queue — the depth of the
// tenant's prefixed queue keys, the llen plus the two zcards. Without a test
// Redis the test skips with the reason recorded (deviations.md).
func TestMetricsRendersTheTenantQueueGauge(t *testing.T) {
	if !redisReachable() {
		t.Skip("no test Redis at 127.0.0.1:6379: the ulams_tenant_queue_size gauge needs the Redis queue driver and a reachable server")
	}

	client := tests.New(t, laraveltest.Env(map[string]string{
		"QUEUE_CONNECTION": "redis",
	}))

	ctx, cancel := context.WithTimeout(client.Context(), 60*time.Second)
	defer cancel()

	createPlatformTenant(ctx, t, client, "acme", "acme.localhost", nil, nil)

	// One job waiting in the tenant's default queue. The framework's Redis
	// clients carry no application prefix, so the key carries the tenant's
	// redis_prefix, the way the PHP connection's prefix option does.
	key := "ulams_acme_queues:default"
	if _, err := redis.From(ctx).LPush(ctx, key, "job").Result(); err != nil {
		t.Fatalf("pushing the queue job: %v", err)
	}
	t.Cleanup(func() {
		_, _ = redis.From(ctx).Del(ctx, key).Result()
	})

	res := platformGet(t, client.WithIP("127.0.0.1"), "/metrics", platformHost, "")
	res.AssertOK()
	res.AssertSee(`ulams_tenant_queue_size{tenant="acme",queue="default"} 1`)
}

// redisReachable reports whether a Redis server answers at the address the
// framework's default connection uses.
func redisReachable() bool {
	conn, err := net.DialTimeout("tcp", "127.0.0.1:6379", 2*time.Second)
	if err != nil {
		return false
	}

	return conn.Close() == nil
}