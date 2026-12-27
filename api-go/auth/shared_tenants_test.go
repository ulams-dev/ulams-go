package auth_test

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"sync"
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
	"app/tenancy/tenancytest"
)

// This file speeds the auth package's tests up (task 101341). The package's
// tests provision two tenants per test through tenancytest.TwoTenants, which
// creates two databases and runs the application's 44 migrations in each —
// about 1.4 seconds per test, the dominant cost of a 500+ test suite. The
// tenant schema never changes between tests, so this file builds the two
// tenant databases once per package (sync.Once) and reuses them: every test
// gets its own tenant rows pointing at the shared databases, and the shared
// databases are truncated between tests so no data leaks from one test to the
// next. The behaviour the tests observe is unchanged — each still starts from
// a freshly migrated, empty tenant schema — only the per-test database
// create+migrate+drop is gone.
//
// Other packages could reuse this pattern: build the tenant schema once,
// truncate between tests. It lives here because the task scopes the change to
// api-go/auth/ and the shared tenancytest helper is left untouched.

// speedTestAppKey is a fixed application key for the shared tenant rows; the
// tests never use it, but the column is not nullable. It matches the key
// tenancytest writes.
const speedTestAppKey = "base64:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="

// sharedTenant is one of the two tenant databases the auth tests share for the
// whole package. It carries a persistent connection used to truncate the
// database between tests.
type sharedTenant struct {
	slug     string
	host     string
	dbName   string
	platform *url.URL
	conn     *db.DB
}

// speedTenants holds the two shared tenant databases, built once per package.
var speedTenants struct {
	once     sync.Once
	err      error
	a, b     *sharedTenant
	platform *url.URL
}

// twoTenants is the fast drop-in replacement for tenancytest.TwoTenants: it
// returns two tenants of the shared databases, one on tenancytest.HostA and
// one on tenancytest.HostB, each with its own tenant row in the platform
// database (created inside the test's transaction, so it rolls back with the
// test). The shared databases are truncated when the test finishes, so the
// next test starts from the same empty schema.
func twoTenants(t *testing.T, client *laraveltest.Client) (tenancy.Tenant, tenancy.Tenant) {
	t.Helper()

	a, b := sharedTenantPair(t, client)

	ta := sharedTenantRow(t, client, a)
	tb := sharedTenantRow(t, client, b)

	t.Cleanup(func() {
		if err := a.truncate(); err != nil {
			t.Errorf("truncating the shared %s tenant database: %v", a.slug, err)
		}
		if err := b.truncate(); err != nil {
			t.Errorf("truncating the shared %s tenant database: %v", b.slug, err)
		}
	})

	// Close the tenant pools, the way tenancytest.TwoTenants does: the pools
	// hold connections to the shared databases, and leaving them open lets
	// them accumulate across the package's tests until the PostgreSQL server
	// answers "too many clients already". Registered last, so it runs first,
	// before the truncate.
	pools := tenancy.PoolsFrom(client.Context())
	t.Cleanup(func() { _ = pools.Close() })

	return ta, tb
}

// sharedTenantPair returns the two shared tenant databases, building them on
// first use. The build runs once per package; its error is recorded and
// re-raised on every test so a broken build fails fast everywhere.
func sharedTenantPair(t *testing.T, client *laraveltest.Client) (*sharedTenant, *sharedTenant) {
	t.Helper()

	speedTenants.once.Do(func() {
		platform, err := platformURL(client)
		if err != nil {
			speedTenants.err = err
			return
		}
		speedTenants.platform = platform

		migrations, err := laravel.Migrations(bootstrap.Options())
		if err != nil {
			speedTenants.err = err
			return
		}

		a, err := buildSharedTenant(client, "a", tenancytest.HostA, platform, migrations)
		speedTenants.a, speedTenants.err = a, err
		if err != nil {
			return
		}

		b, err := buildSharedTenant(client, "b", tenancytest.HostB, platform, migrations)
		speedTenants.b, speedTenants.err = b, err
	})

	if speedTenants.err != nil {
		t.Fatalf("building the shared tenant databases: %v", speedTenants.err)
	}

	return speedTenants.a, speedTenants.b
}

// buildSharedTenant creates one shared tenant database from scratch: it drops
// any database left by a previous run, creates a fresh one, migrates it and
// records its public tables for the between-test truncation. The connection it
// returns stays open for the life of the package and is reused to truncate.
func buildSharedTenant(client *laraveltest.Client, slug, host string, platform *url.URL, migrations []db.Migration) (*sharedTenant, error) {
	dbName := "ulams_auth_speedtest_" + slug
	tenantURL := withDatabase(platform, dbName)

	// Drop any database a previous run left behind, so this run starts from a
	// freshly migrated schema.
	server := *platform
	server.Path = "/postgres"
	sconn, err := db.Open(db.Config{URL: server.String(), MaxConnections: 1}, postgres.Driver)
	if err != nil {
		return nil, fmt.Errorf("opening the server to drop %s: %w", dbName, err)
	}
	if _, err := sconn.ExecContext(context.Background(), fmt.Sprintf(`drop database if exists "%s" with (force)`, dbName)); err != nil {
		sconn.Close()
		return nil, fmt.Errorf("dropping the old %s: %w", dbName, err)
	}
	if err := sconn.Close(); err != nil {
		return nil, fmt.Errorf("closing the server connection: %w", err)
	}

	if err := db.CreateDatabase(client.Context(), db.Config{URL: tenantURL}, postgres.Driver); err != nil {
		return nil, fmt.Errorf("creating the %s tenant database: %w", slug, err)
	}

	conn, err := db.Open(db.Config{URL: tenantURL}, postgres.Driver)
	if err != nil {
		return nil, fmt.Errorf("opening the %s tenant database: %w", slug, err)
	}

	if _, err := (db.Migrator{DB: conn, Migrations: migrations}).Migrate(client.Context()); err != nil {
		conn.Close()
		return nil, fmt.Errorf("migrating the %s tenant database: %w", slug, err)
	}

	return &sharedTenant{
		slug:     slug,
		host:     host,
		dbName:   dbName,
		platform: platform,
		conn:     conn,
	}, nil
}

// truncate empties every table of the shared database and restarts its
// sequences, so the next test starts from the freshly migrated schema. The
// table list is read fresh on every call, not cached at build time: a few
// tests create tables the application's migrations do not carry — the
// categories, model_fields_values and notifications tables of the packages
// this port has not reached yet, created through ensureTable — and those must
// be truncated too, or their rows leak from one test to the next. The
// migrations table is left alone: it holds the migrator's bookkeeping, not
// test data.
func (s *sharedTenant) truncate() error {
	tables, err := s.conn.Select[string](context.Background(),
		"select tablename from pg_tables where schemaname = 'public' and tablename <> 'migrations' order by tablename")
	if err != nil {
		return err
	}
	if len(tables) == 0 {
		return nil
	}

	// The identity_audit table is append-only: its PostgreSQL triggers
	// refuse TRUNCATE (and UPDATE and DELETE), so the truncate would fail
	// on it. Disable the two triggers for the truncate and re-enable them
	// after; the shared database then resets the way the PHP application's
	// migrate:fresh does, which drops the tables instead of truncating them.
	if _, err := s.conn.Exec(context.Background(),
		`alter table "identity_audit" disable trigger identity_audit_no_change, disable trigger identity_audit_no_truncate`); err != nil {
		return err
	}

	stmt := "truncate table "
	for i, table := range tables {
		if i > 0 {
			stmt += ", "
		}
		stmt += `"` + table + `"`
	}
	stmt += " restart identity cascade"

	if _, err := s.conn.Exec(context.Background(), stmt); err != nil {
		return err
	}

	if _, err := s.conn.Exec(context.Background(),
		`alter table "identity_audit" enable trigger identity_audit_no_change, enable trigger identity_audit_no_truncate`); err != nil {
		return err
	}

	// The audit migration seeds the head row; the truncate removed it, so
	// re-seed it to leave the shared database as a fresh migration does.
	if _, err := s.conn.Exec(context.Background(),
		`insert into "identity_audit_head" (id, last_id, last_hash) values (?, ?, ?)`,
		1, 0, strings.Repeat("0", 64)); err != nil {
		return err
	}

	return nil
}

// sharedTenantRow creates the tenant row for a shared tenant in the platform
// database, inside the test's transaction, and returns it. It mirrors the row
// tenancytest.provision writes, so the tenancy middleware and the tests see
// the same tenant.
func sharedTenantRow(t *testing.T, client *laraveltest.Client, s *sharedTenant) tenancy.Tenant {
	t.Helper()

	user, password := platformCredentials(s.platform)

	tenant := tenancy.Tenant{
		Slug:        s.slug,
		Name:        s.slug,
		APIHost:     s.host,
		FrontHost:   s.host,
		AdminHost:   s.host,
		DBName:      s.dbName,
		DBUser:      user,
		DBPassword:  &crypt.Encrypted[string]{Value: password},
		AppKey:      &crypt.Encrypted[string]{Value: speedTestAppKey},
		Bucket:      "ulams-" + s.slug,
		RedisPrefix: "ulams_" + s.slug + "_",
		Status:      tenancy.StatusActive,
	}

	if err := model.Create(client.Context(), &tenant); err != nil {
		t.Fatalf("creating the %s tenant row: %v", s.slug, err)
	}

	return tenant
}

// platformURL returns the test application's database URL, which names the
// PostgreSQL server and credentials the shared tenant databases are created
// on.
func platformURL(client *laraveltest.Client) (*url.URL, error) {
	raw := config.From(client.Context()).Database.URL
	if raw == "" {
		return nil, fmt.Errorf("the test application has no database URL; build the client with tests.New")
	}

	return url.Parse(raw)
}

// withDatabase returns the platform URL pointed at dbName, keeping its scheme,
// host, credentials and options.
func withDatabase(platform *url.URL, dbName string) string {
	u := *platform
	u.Path = "/" + dbName

	return u.String()
}

// platformCredentials returns the user and password the platform URL connects
// with; the shared tenants use the same, so they reach the same server.
func platformCredentials(platform *url.URL) (user, password string) {
	if platform.User == nil {
		return "", ""
	}

	user = platform.User.Username()
	password, _ = platform.User.Password()

	return user, password
}
