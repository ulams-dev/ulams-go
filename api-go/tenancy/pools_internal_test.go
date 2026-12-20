package tenancy

import (
	"context"
	"testing"
	"time"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
)

// encString wraps a plain value as an encrypted column value.
func encString(value string) *crypt.Encrypted[string] {
	return &crypt.Encrypted[string]{Value: value}
}

// newTestPools returns Pools with a fixed clock and a short idle timeout, so a
// test can age a pool without waiting.
func newTestPools(t *testing.T) (*Pools, *time.Time) {
	t.Helper()

	p := NewPools("postgres://postgres@127.0.0.1:5433/ulams_port", []db.Driver{postgres.Driver})
	now := time.Now()
	p.now = func() time.Time { return now }
	p.idle = 15 * time.Minute
	t.Cleanup(func() { _ = p.Close() })

	return p, &now
}

// TestPoolsOpensOnePoolPerTenant checks the pools are opened lazily and reused:
// the first Connection opens the tenant's pool, and a second returns the same
// one. db.Open is lazy, so no database is needed.
func TestPoolsOpensOnePoolPerTenant(t *testing.T) {
	p, _ := newTestPools(t)

	tenant := Tenant{ID: 1, Slug: "acme", DBName: "ulams_acme", DBUser: "postgres"}

	first, err := p.Connection(context.Background(), tenant)
	if err != nil {
		t.Fatalf("the first Connection: %v", err)
	}
	second, err := p.Connection(context.Background(), tenant)
	if err != nil {
		t.Fatalf("the second Connection: %v", err)
	}

	if p.count() != 1 {
		t.Errorf("the pools hold %d entries, want 1", p.count())
	}
	if db.From(first) != db.From(second) {
		t.Error("two Connections to the same tenant returned different pools")
	}
}

// TestPoolsClosesIdlePools checks a pool idle for longer than the idle timeout
// is closed and dropped.
func TestPoolsClosesIdlePools(t *testing.T) {
	p, now := newTestPools(t)

	tenant := Tenant{ID: 1, Slug: "acme", DBName: "ulams_acme", DBUser: "postgres"}
	if _, err := p.Connection(context.Background(), tenant); err != nil {
		t.Fatalf("the first Connection: %v", err)
	}
	if p.count() != 1 {
		t.Fatalf("the pools hold %d entries, want 1", p.count())
	}

	// Age the pool past the idle timeout and prune.
	*now = now.Add(16 * time.Minute)
	p.pruneIdle()

	if p.count() != 0 {
		t.Errorf("the pools hold %d entries after pruning, want 0", p.count())
	}

	// A fresh pool is opened on the next use.
	if _, err := p.Connection(context.Background(), tenant); err != nil {
		t.Fatalf("the Connection after pruning: %v", err)
	}
	if p.count() != 1 {
		t.Errorf("the pools hold %d entries after reopening, want 1", p.count())
	}
}

// TestPoolsCloseIsIdempotent checks Close can be called more than once.
func TestPoolsCloseIsIdempotent(t *testing.T) {
	p, _ := newTestPools(t)

	tenant := Tenant{ID: 1, Slug: "acme", DBName: "ulams_acme", DBUser: "postgres"}
	if _, err := p.Connection(context.Background(), tenant); err != nil {
		t.Fatalf("the first Connection: %v", err)
	}

	if err := p.Close(); err != nil {
		t.Fatalf("the first Close: %v", err)
	}
	if err := p.Close(); err != nil {
		t.Fatalf("the second Close: %v", err)
	}
	if p.count() != 0 {
		t.Errorf("the pools hold %d entries after Close, want 0", p.count())
	}
}

// TestPoolsBuildsTheTenantURL checks the tenant URL takes the platform's scheme,
// host and options with the tenant's own credentials and database name.
func TestPoolsBuildsTheTenantURL(t *testing.T) {
	p := NewPools("postgres://platform@db.internal:6432/ulams?sslmode=require", []db.Driver{postgres.Driver})

	tenant := Tenant{
		Slug:       "acme",
		DBName:     "ulams_acme",
		DBUser:     "acme",
		DBPassword: encString("s3cret"),
	}

	got, err := p.tenantURL(tenant)
	if err != nil {
		t.Fatalf("tenantURL: %v", err)
	}

	want := "postgres://acme:s3cret@db.internal:6432/ulams_acme?sslmode=require"
	if got != want {
		t.Errorf("tenantURL = %q, want %q", got, want)
	}
}

// TestPoolsWithoutAPlatformURL reports the error instead of panicking.
func TestPoolsWithoutAPlatformURL(t *testing.T) {
	p := NewPools("", []db.Driver{postgres.Driver})

	_, err := p.Connection(context.Background(), Tenant{ID: 1, Slug: "acme", DBName: "ulams_acme"})
	if err == nil {
		t.Fatal("Connection returned no error, want the missing platform URL")
	}
}