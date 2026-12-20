// Package tenancytest gives the ported packages a way to prove that tenants
// never see each other's data. TwoTenants provisions two tenants against the
// test PostgreSQL; a package's isolation test sends requests to each tenant's
// host and asserts the data stays apart.
package tenancytest

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/url"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/bootstrap"
	"app/tenancy"
)

// Hosts the two tenants answer on. A test sends a request with its Host set to
// one of these to reach that tenant.
const (
	HostA = "a.test"
	HostB = "b.test"
)

// testAppKey is a fixed application key for the tenant rows the helper writes;
// the helper never uses it, but the column is not nullable.
const testAppKey = "base64:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="

// TwoTenants provisions two tenants for an isolation test. It creates two
// databases in the test PostgreSQL with names unique to this test, runs the
// application's migrations in both, registers them in the platform database as
// the hosts a.test and b.test, and returns both tenants. The databases are
// dropped and the tenant pools closed when the test finishes.
//
// Send a request with its Host set to HostA or HostB to reach each tenant: the
// Identify middleware binds the tenant's database, so handlers need no
// tenancy code. The client must be built with tests.New, so RefreshDatabase
// has prepared the platform database.
func TwoTenants(t *testing.T, client *laraveltest.Client) (a, b tenancy.Tenant) {
	t.Helper()

	ctx := client.Context()
	platform := platformURL(t, ctx)
	migrations := appMigrations(t)

	a = provision(t, ctx, platform, migrations, "a", HostA)
	b = provision(t, ctx, platform, migrations, "b", HostB)

	// Close the tenant pools before the databases are dropped, so the drop
	// does not wait on the pools' connections. Registered last, so it runs
	// first when the test's cleanups unwind.
	pools := tenancy.PoolsFrom(ctx)
	t.Cleanup(func() { _ = pools.Close() })

	return a, b
}

// provision creates one tenant's database, migrates it, registers the tenant
// row in the platform database, and schedules the database to be dropped.
func provision(t *testing.T, ctx context.Context, platform *url.URL, migrations []db.Migration, slug, host string) tenancy.Tenant {
	t.Helper()

	dbName := fmt.Sprintf("ulams_tenancy_%s_%s", slug, uniqueSuffix(t))
	tenantURL := withDatabase(platform, dbName)

	if err := db.CreateDatabase(ctx, db.Config{URL: tenantURL}, postgres.Driver); err != nil {
		t.Fatalf("tenancytest: creating the %s tenant database: %v", slug, err)
	}

	conn, err := db.Open(db.Config{URL: tenantURL}, postgres.Driver)
	if err != nil {
		t.Fatalf("tenancytest: opening the %s tenant database: %v", slug, err)
	}
	if _, err := (db.Migrator{DB: conn, Migrations: migrations}).Migrate(ctx); err != nil {
		t.Fatalf("tenancytest: migrating the %s tenant database: %v", slug, err)
	}
	if err := conn.Close(); err != nil {
		t.Fatalf("tenancytest: closing the %s tenant database: %v", slug, err)
	}

	t.Cleanup(func() { dropDatabase(t, platform, dbName) })

	user, password := platformCredentials(platform)
	tenant := tenancy.Tenant{
		Slug:        slug,
		Name:        slug,
		APIHost:     host,
		FrontHost:   host,
		AdminHost:   host,
		DBName:      dbName,
		DBUser:      user,
		DBPassword:  &crypt.Encrypted[string]{Value: password},
		AppKey:      &crypt.Encrypted[string]{Value: testAppKey},
		Bucket:      "ulams-" + slug,
		RedisPrefix: "ulams_" + slug + "_",
		Status:      tenancy.StatusActive,
	}
	if err := model.Create(ctx, &tenant); err != nil {
		t.Fatalf("tenancytest: creating the %s tenant row: %v", slug, err)
	}

	return tenant
}

// platformURL returns the test application's database URL, which names the
// PostgreSQL server and credentials the tenant databases are created on.
func platformURL(t *testing.T, ctx context.Context) *url.URL {
	t.Helper()

	raw := config.From(ctx).Database.URL
	if raw == "" {
		t.Fatal("tenancytest: the test application has no database URL; build the client with tests.New so RefreshDatabase prepares one")
	}

	u, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("tenancytest: the test database URL isn't valid: %v", err)
	}

	return u
}

// appMigrations returns the migrations the application runs, so the tenant
// databases get the same schema as the platform database.
func appMigrations(t *testing.T) []db.Migration {
	t.Helper()

	migrations, err := laravel.Migrations(bootstrap.Options())
	if err != nil {
		t.Fatalf("tenancytest: collecting the application's migrations: %v", err)
	}

	return migrations
}

// withDatabase returns the platform URL pointed at dbName, keeping its scheme,
// host, credentials and options.
func withDatabase(platform *url.URL, dbName string) string {
	u := *platform
	u.Path = "/" + dbName

	return u.String()
}

// platformCredentials returns the user and password the platform URL connects
// with; the tenants use the same, so they reach the same server.
func platformCredentials(platform *url.URL) (user, password string) {
	if platform.User == nil {
		return "", ""
	}

	user = platform.User.Username()
	password, _ = platform.User.Password()

	return user, password
}

// dropDatabase removes dbName from the server, forcing it closed if a pool
// still holds a connection.
func dropDatabase(t *testing.T, platform *url.URL, dbName string) {
	t.Helper()

	server := *platform
	server.Path = "/postgres"

	conn, err := db.Open(db.Config{URL: server.String(), MaxConnections: 1}, postgres.Driver)
	if err != nil {
		t.Errorf("tenancytest: opening the server to drop %s: %v", dbName, err)
		return
	}
	defer conn.Close()

	if _, err := conn.ExecContext(context.Background(), `drop database if exists "`+dbName+`" with (force)`); err != nil {
		t.Errorf("tenancytest: dropping %s: %v", dbName, err)
	}
}

// uniqueSuffix returns a short random suffix so two tests never collide on a
// tenant database name.
func uniqueSuffix(t *testing.T) string {
	t.Helper()

	buf := make([]byte, 4)
	if _, err := rand.Read(buf); err != nil {
		t.Fatalf("tenancytest: generating a unique database name: %v", err)
	}

	return hex.EncodeToString(buf)
}