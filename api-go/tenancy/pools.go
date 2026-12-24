package tenancy

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"sync"
	"time"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
)

const (
	// tenantMaxConnections caps how many connections each tenant's pool holds
	// open at once, so many tenants share one database server without
	// exhausting it.
	tenantMaxConnections = 5
	// tenantPoolIdle is how long a tenant's pool may sit unused before the
	// reaper closes it.
	tenantPoolIdle = 15 * time.Minute
	// tenantReaperInterval is how often the reaper looks for idle pools.
	tenantReaperInterval = time.Minute
)

// poolEntry is one tenant's open connection and when it was last used.
type poolEntry struct {
	conn     *db.DB
	lastUsed time.Time
}

// Pools keeps one open database connection pool per tenant, opening each
// lazily from the tenant's db_name, db_user and db_password against the
// platform database's host and port, the way the PHP application gives each
// tenant its own database. Pools is safe for concurrent use.
//
// A pool is opened on the first query that needs it and reused afterwards.
// Pools idle for more than tenantPoolIdle are closed by a background reaper,
// and Close closes every pool for shutdown.
type Pools struct {
	mu        sync.Mutex
	pools     map[int64]*poolEntry
	platform  *url.URL
	invalid   error
	idle      time.Duration
	interval  time.Duration
	now       func() time.Time
	done      chan struct{}
	reaping   bool
	closed    bool
	drivers   []db.Driver
	encrypter *crypt.Encrypter
}

// NewPools returns a Pools that builds each tenant's database URL from the
// tenant's own credentials against the platform database URL's scheme, host
// and port. platformURL is the application's DATABASE_URL; the tenant
// supplies the database name, user and password.
func NewPools(platformURL string, drivers []db.Driver) *Pools {
	p := &Pools{
		pools:    map[int64]*poolEntry{},
		idle:     tenantPoolIdle,
		interval: tenantReaperInterval,
		now:      time.Now,
		done:     make(chan struct{}),
		drivers:  drivers,
	}

	if platformURL == "" {
		p.invalid = errors.New("tenancy: the platform database URL is empty, so tenant connections cannot be built; set DATABASE_URL")
		return p
	}

	u, err := url.Parse(platformURL)
	if err != nil {
		p.invalid = fmt.Errorf("tenancy: the platform database URL isn't valid: %w", err)
		return p
	}
	if u.Host == "" {
		p.invalid = errors.New("tenancy: the platform database URL names no host")
		return p
	}

	// Keep the scheme, host and any connection options; the tenant supplies
	// the user, password and database name.
	p.platform = &url.URL{Scheme: u.Scheme, Host: u.Host, RawQuery: u.RawQuery}

	return p
}

// Connection returns a copy of ctx whose queries, models and transactions run
// on tenant's database pool, opening the pool on first use and reusing it
// afterwards. Handlers and jobs bind the returned context and never need to
// know about tenancy.
func (p *Pools) Connection(ctx context.Context, tenant Tenant) (context.Context, error) {
	conn, err := p.get(tenant)
	if err != nil {
		return ctx, err
	}

	return conn.Context(ctx), nil
}

// WithEncrypter sets the encrypter every tenant pool carries, so the
// crypt.Encrypted columns of the tenant models encrypt and decrypt on the
// tenant connections the way they do on the application's own connections
// (APP_KEY). It must be called before the first pool is opened; a nil
// encrypter leaves the pools without one, and encrypted columns then fail on
// first use with the framework's missing-encrypter error.
func (p *Pools) WithEncrypter(encrypter *crypt.Encrypter) *Pools {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.encrypter = encrypter

	return p
}

// get returns tenant's open pool, opening it on first use. The caller must
// not hold p.mu.
func (p *Pools) get(tenant Tenant) (*db.DB, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.pruneIdleLocked()

	if entry, ok := p.pools[tenant.ID]; ok {
		entry.lastUsed = p.now()
		return entry.conn, nil
	}

	u, err := p.tenantURL(tenant)
	if err != nil {
		return nil, err
	}

	// db.Open is lazy: it validates the URL and builds the pool without
	// connecting, so the first query connects and later errors (a wrong
	// password, a missing database) surface there rather than here.
	conn, err := db.Open(db.Config{
		URL:            u,
		MaxConnections: tenantMaxConnections,
		Name:           "tenant:" + tenant.Slug,
	}, p.drivers...)
	if err != nil {
		return nil, fmt.Errorf("tenancy: opening the %s tenant database: %w", tenant.Slug, err)
	}

	// The tenant connection carries the application's encrypter, so the
	// crypt.Encrypted columns of the tenant models work on it the way they
	// work on the application's own connections.
	if p.encrypter != nil {
		conn = conn.WithEncrypter(p.encrypter)
	}

	p.pools[tenant.ID] = &poolEntry{conn: conn, lastUsed: p.now()}
	p.startReaperLocked()

	return conn, nil
}

// tenantURL builds the tenant's database URL: the platform's scheme, host and
// options with the tenant's own user, password and database name.
func (p *Pools) tenantURL(tenant Tenant) (string, error) {
	if p.invalid != nil {
		return "", p.invalid
	}
	if tenant.DBName == "" {
		return "", fmt.Errorf("tenancy: the %s tenant names no database", tenant.Slug)
	}

	u := *p.platform
	u.User = url.UserPassword(tenant.DBUser, tenantPassword(tenant))
	u.Path = "/" + tenant.DBName

	return u.String(), nil
}

// tenantPassword returns the tenant's decrypted database password, or "" when
// the tenant stores none.
func tenantPassword(tenant Tenant) string {
	if tenant.DBPassword == nil {
		return ""
	}

	return tenant.DBPassword.Value
}

// pruneIdle closes every pool idle for longer than the idle timeout. The
// caller must hold p.mu.
func (p *Pools) pruneIdleLocked() {
	cutoff := p.now().Add(-p.idle)
	for id, entry := range p.pools {
		if entry.lastUsed.Before(cutoff) {
			_ = entry.conn.Close()
			delete(p.pools, id)
		}
	}
}

// pruneIdle closes every pool idle for longer than the idle timeout.
func (p *Pools) pruneIdle() {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.pruneIdleLocked()
}

// startReaperLocked starts the background reaper the first time a pool is
// opened. The caller must hold p.mu.
func (p *Pools) startReaperLocked() {
	if p.reaping || p.closed {
		return
	}
	p.reaping = true

	go func() {
		ticker := time.NewTicker(p.interval)
		defer ticker.Stop()
		for {
			select {
			case <-p.done:
				return
			case <-ticker.C:
				p.pruneIdle()
			}
		}
	}()
}

// Close closes every tenant pool and stops the reaper, for shutdown. It is
// safe to call more than once.
func (p *Pools) Close() error {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil
	}
	p.closed = true
	p.reaping = false
	close(p.done)

	entries := p.pools
	p.pools = map[int64]*poolEntry{}
	p.mu.Unlock()

	var errs []error
	for _, entry := range entries {
		if err := entry.conn.Close(); err != nil {
			errs = append(errs, err)
		}
	}

	return errors.Join(errs...)
}

// count returns the number of open tenant pools. It exists for tests.
func (p *Pools) count() int {
	p.mu.Lock()
	defer p.mu.Unlock()

	return len(p.pools)
}