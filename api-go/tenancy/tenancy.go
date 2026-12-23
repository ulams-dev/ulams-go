// Package tenancy is the ULAMS multi-tenancy core: it resolves the tenant a
// request belongs to from its host, against the platform database's tenants
// table, and binds that tenant's database connection to the request, the way
// the PHP ulams/tenancy package serves one deployment for many domains.
//
// The Identify middleware runs on every request: a host that is neither a
// platform host nor an active tenant's host gets a 404, a known tenant is
// stored in the request's context for tenancy.From, and the tenant's database
// pool (Pools) is bound to the request so every query it makes runs on the
// tenant database. Jobs, commands and the scheduler bind a tenant with
// tenancy.Run and visit every tenant with tenancy.Each.
package tenancy

import (
	"cmp"
	"context"
	"strings"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/routing"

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
	// PlatformAPI turns the platform API on: the platform routes answer their
	// JSON only while it is true and the request is on a platform host, and
	// answer the 404 otherwise (the PHP ulams_tenancy.platform_api).
	// TENANCY_PLATFORM_API, off unless set to true.
	PlatformAPI bool
}

// Package installs the tenancy middleware, the tenant registry, the
// per-tenant connection pools and the tenants table migration. Install it
// with laravel.Options.Packages.
type Package struct {
	config   Config
	registry *Registry
	pools    *Pools
	metrics  metricsSettings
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
		PlatformAPI:       env.Bool("TENANCY_PLATFORM_API", false),
	}
	// The ulams.core.metrics settings the /metrics gate and the tenant
	// collector read (metrics.go): the core package owns the PHP config, but
	// tenancy cannot import core, so they are read from the same environment
	// variables here (deviations.md).
	p.metrics = readMetricsSettings(env)
	p.registry = NewRegistry()
	// Tenant pools connect to the platform database's host and port with the
	// tenant's own credentials, the way the PHP application's per-tenant env
	// files inherit DB_HOST and DB_PORT.
	p.pools = NewPools(env.String("DATABASE_URL", ""), []db.Driver{postgres.Driver})

	app.Services(p.registry)
	app.Services(p.pools)

	// The privileged admin connection the Postgres database provisioner
	// runs on, the PHP database.php pgsql_admin block: its URL comes from
	// the DB_ADMIN_* environment, falling back to the DB_* names and then
	// to the PHP defaults (adminConnectionURL). The connection's name is
	// ulams_tenancy.admin_connection, TENANCY_ADMIN_CONNECTION in Go.
	adminConnection := cmp.Or(env.String("TENANCY_ADMIN_CONNECTION", ""), "pgsql_admin")
	cfg := app.Config()
	if cfg.Database.Connections == nil {
		cfg.Database.Connections = map[string]config.Connection{}
	}
	cfg.Database.Connections[adminConnection] = config.Connection{
		URL:            adminConnectionURL(env),
		MaxConnections: 5,
	}

	// The database provisioner the deployment selects, the PHP
	// ulams_tenancy.database_provisioner: "manual" selects the manual
	// provisioner, the default "admin" the Postgres one. Task 101119
	// reads the setting from the config and may replace this service;
	// SelectDatabaseProvisioner is the selection helper it calls.
	app.Services(SelectDatabaseProvisioner(
		env.String("TENANCY_DATABASE_PROVISIONER", "admin"),
		adminConnection,
		env.String("DATABASE_URL", ""),
		[]db.Driver{postgres.Driver},
	))

	// The domain registry: the platform database's tenants table stands in
	// for the multidomain `.env.<host>` files (deviations 3 and 9).
	app.Services(tenantsDomainRegistry{})

	// The H5P service config exporter: the least-privilege env files and
	// Passport public keys the H5P service mounts in production. The PHP
	// container binds it as a singleton built from the environment path,
	// storage_path() and the ulams_tenancy.h5p_service_config_dir setting;
	// every method is a no-op without H5P_SERVICE_CONFIG_DIR, the PHP
	// disabled exporter (task 101107).
	app.Services(NewH5PServiceConfigExporter(
		cfg.App.BasePath,
		cfg.App.StoragePath(),
		env.String("H5P_SERVICE_CONFIG_DIR", ""),
	))

	// The operator-facing tenant provisioning command.
	app.Commands(&CreateTenantCommand{})

	// The tenant template command: create, change or remove the starting
	// point of new tenants (ulams:tenant:create --template), task 101113.
	app.Commands(&TemplateCommand{})

	// The command that re-exports the platform and every provisioned tenant.
	app.Commands(&ExportH5PConfigCommand{})

	// The remaining tenant lifecycle commands (task 101112): the deletion,
	// the listing, the per-tenant env rebuild and the searchable-events view
	// recreation.
	app.Commands(&DeleteTenantCommand{})
	app.Commands(&ListTenantsCommand{})
	app.Commands(&SyncTenantEnvCommand{})
	app.Commands(&SetTenantEnvCommand{})
	app.Commands(&RecreateViewsCommand{})

	// The demo seeder, the bucket reconciler and the commerce-channel
	// reconciler (task 101114). The demo seeder is the last step of
	// ulams:tenant:create; the two reconcilers are operator-facing.
	app.Commands(&SeedTenantDemoCommand{})
	app.Commands(&EnsureBucketsCommand{})
	app.Commands(&CommerceChannelCommand{})

	// The per-target upgrade runner over the upgrade registry.
	app.Commands(&UpgradeCommand{})

	// The cron-style commands for hosts that cannot keep the long-lived
	// process: the per-minute scheduler with the replica lock and the queue
	// drainer (task 101110). The lock setting and the tenant slug come from
	// the environment, the PHP ulams_tenancy.scheduler_lock and
	// ulams_tenancy.tenant_slug.
	app.Commands(&ScheduleLoopCommand{
		SchedulerLock: env.Bool("TENANCY_SCHEDULER_LOCK", true),
		TenantSlug:    env.String("TENANT_SLUG", ""),
	})
	app.Commands(&WorkOnceCommand{})

	// The tenant command runner, read back with CommandRunnerFrom: it
	// resolves the tenant by host, binds it with Run and calls the named
	// command on the application in-process (task 101105).
	app.Services(inProcessCommandRunner{})

	// The default null provisioners, the PHP NullCommerceChannelProvisioner
	// and NullStorageIdentityProvisioner: no commerce provider and no
	// storage identity driver is configured. Task 101119 replaces them per
	// config. The commerce null is a service the provisioner falls back to
	// when no package provided the contract, so a test fake that provides
	// the contract always wins, the way the PHP container's last binding
	// does.
	app.Services(NullStorageIdentityProvisioner{})
	app.Services(NullCommerceChannelProvisioner{})
	// The in-process command registry the lti_keys and demo provisioning
	// steps look their commands up in. Allocating the builder here makes the
	// service exist even when no package registers a command; the lti and demo
	// packages add their implementations during their own Register.
	laravel.Builder[TenantCommands](app)

	// The two durable jobs the platform API dispatches when a tenant is
	// created or deleted through it, and the long-job queue connection they
	// run on: the database driver on the platform database, the PHP
	// `database-long-job` connection (ADR 0083). The concrete connection PHP
	// resolves at runtime from QUEUE_CONNECTION is recorded as an unknown
	// (port/packages/tenancy/deviations.md).
	app.Jobs(ProvisionTenantJob{}, DeleteTenantJob{})
	if cfg.Queue.Connections == nil {
		cfg.Queue.Connections = map[string]config.QueueConnection{}
	}
	cfg.Queue.Connections[LongJobConnection] = config.QueueConnection{
		Driver: "database",
		Table:  "jobs",
		Queue:  LongJobQueue,
	}

	// The ten upgrade steps every installation has. Idempotent: it flushes the
	// registry first, so every application build produces the same registry.
	RegisterDefaultUpgradeSteps()

	app.Migrations(migrations.All...)
	app.Middleware(func(m *laravel.Middleware) {
		m.Global.Append(Identify{pkg: p})
	})

	// The platform API's read endpoints (task 101115): the platform route
	// group behind EnsurePlatformApi, passport.Auth and the 60/min throttle,
	// guarded by platform_admin. The route function runs after every package
	// Register, so the middleware the permissions package installs into the
	// tenancy package (permissions/platform.go) is in place by then.
	app.API(func(route *routing.Router, cfg *config.Config) {
		platformRoutes(route, p)
	})

	// The Prometheus scrape endpoint (task 101118): a bare route, no auth
	// middleware — the handler gates the platform host and the scraper (a
	// private-network CIDR or the bearer token) itself. The global Identify
	// middleware still runs on it, so an unknown host answers its 404 before
	// the handler, the PHP RejectUnknownHost parity.
	app.Bare(func(route *routing.Router, cfg *config.Config) {
		route.Get("/metrics", p.Metrics)
	})

	// The tenant metrics collector, registered with the core package's
	// metrics registry through the hook core installs (core imports tenancy,
	// not the other way around). The PHP registers it on the platform process
	// only; the Go process serves every host, so it is registered always and
	// the /metrics route gates the host (deviations.md).
	if RegisterMetricsCollector != nil {
		RegisterMetricsCollector("tenancy", p.CollectTenantMetrics)
	}

	// The platform_admin permission every platform request requires, so
	// permissions:sync inserts it into the tenant databases. The permissions
	// package installs Define into the tenancy package (this package cannot
	// import it back); its init sets it before this Register runs.
	if DefinePermission != nil {
		DefinePermission(PlatformPermission)
	}

	return nil
}

// RegistryFrom returns the tenant registry ctx's application installed.
func RegistryFrom(ctx context.Context) *Registry {
	return laravel.ServicesOf[*Registry](ctx)
}

// PoolsFrom returns the per-tenant connection pools ctx's application
// installed.
func PoolsFrom(ctx context.Context) *Pools {
	return laravel.ServicesOf[*Pools](ctx)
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
