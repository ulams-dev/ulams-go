// Package tenancy is the ULAMS multi-tenancy core: it resolves the tenant a
// request belongs to from its host, against the platform database's tenants
// table, the way the PHP ulams/tenancy package serves one deployment for many
// domains.
//
// The Identify middleware runs on every request: a host that is neither a
// platform host nor an active tenant's host gets a 404, and a known tenant is
// stored in the request's context for tenancy.From. Task 000040 extends the
// package with per-tenant database connections.
package tenancy

import (
	"context"
	"strings"

	laravel "go.laravel.com"

	"app/tenancy/migrations"
)

// defaultPlatformHosts mirrors the PHP config's default
// (ulams_tenancy.platform_hosts): the hosts the platform itself answers on.
const defaultPlatformHosts = "api.localhost,localhost,127.0.0.1,caddy,api"

// Config holds the package's settings, read from the environment at startup.
type Config struct {
	// EnforceKnownHosts answers 404 for hosts that are neither platform hosts
	// nor active tenants. TENANCY_ENFORCE_HOSTS, on unless set to false.
	EnforceKnownHosts bool
	// PlatformHosts are the hosts the platform answers on, without a tenant.
	// TENANCY_PLATFORM_HOSTS, comma-separated.
	PlatformHosts []string
}

// Package installs the tenancy middleware, the tenant registry and the
// tenants table migration. Install it with laravel.Options.Packages.
type Package struct {
	config   Config
	registry *Registry
}

// New returns the package.
func New() *Package {
	return &Package{}
}

// Register reads the package's settings and installs its components. Laravel
// may call it more than once; every call produces the same registrations.
func (p *Package) Register(app *laravel.Registrar) error {
	env := app.Env()
	p.config = Config{
		EnforceKnownHosts: env.Bool("TENANCY_ENFORCE_HOSTS", true),
		PlatformHosts:     hostList(env.String("TENANCY_PLATFORM_HOSTS", defaultPlatformHosts)),
	}
	p.registry = NewRegistry()

	app.Services(p.registry)
	app.Migrations(migrations.All...)
	app.Middleware(func(m *laravel.Middleware) {
		m.Global.Append(Identify{pkg: p})
	})

	return nil
}

// RegistryFrom returns the tenant registry ctx's application installed.
func RegistryFrom(ctx context.Context) *Registry {
	return laravel.ServicesOf[*Registry](ctx)
}

// isPlatformHost reports whether host is one the platform answers on. The
// comparison is exact, as in the PHP middleware: a subdomain of a platform
// host is not the platform host.
func (p *Package) isPlatformHost(host string) bool {
	for _, platform := range p.config.PlatformHosts {
		if host == platform {
			return true
		}
	}

	return false
}

// hostList splits a comma-separated environment value into lower-cased,
// trimmed hosts, dropping empty items, the way the PHP config's $list helper
// does.
func hostList(value string) []string {
	var hosts []string
	for item := range strings.SplitSeq(value, ",") {
		if item = strings.ToLower(strings.TrimSpace(item)); item != "" {
			hosts = append(hosts, item)
		}
	}

	return hosts
}