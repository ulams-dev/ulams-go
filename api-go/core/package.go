// Package core is the Go port of the ULAMS core package (api/packages/core):
// the morph-alias registry every package's polymorphic columns store their
// aliases in, the users-table completion, the user_settings and csp_reports
// migrations, the CspReport model, the StatusEnum and UserRole enums, the
// role seeder that creates the student, tutor and admin roles, the global
// HTTP middleware, the CSP report collector and health check services, the
// four core HTTP endpoints (task 101005), the SafeHttp SSRF guard, the
// EventStream SSE loop, and the observability stack, the artisan commands
// and their schedule and the LocalCopy storage helper (task 101006): this
// package's Register is the Go counterpart of UlamsServiceProvider's
// register and boot.
//
// The PHP core package is much larger — the BaseRepository and criteria
// system port in earlier tasks; the parts that remain port in later tasks.
// See port/packages/core/inventory.md and port/packages/core/deviations.md.
package core

import (
	"context"

	laravel "go.laravel.com"
	"go.laravel.com/middleware"
	"go.laravel.com/schedule"

	"app/core/migrations"
	"app/permissions"
	"app/tenancy"
)

// Package installs the core package: its migrations, its seeders, the user
// morph alias, the permission declarations the role seeder creates, the
// ulams.core settings and the global HTTP middleware the PHP core provider
// applies to every request.
type Package struct {
	config Config
}

// New returns the package.
func New() *Package {
	return &Package{}
}

// Register installs the package's components. Laravel may call it more than
// once; every call produces the same registrations: the user alias
// registration and the enforcement are idempotent, the migration list is
// fixed, the seeder list is fixed and the seeder is idempotent, and
// permissions.Define deduplicates the names it is given.
func (p *Package) Register(app *laravel.Registrar) error {
	// Register the user morph alias and enforce the map, the way the PHP
	// core provider does: MorphMap::register([MorphMap::USER =>
	// User::class]) and MorphMap::enforce() once every provider has
	// booted (api/packages/core/src/UlamsServiceProvider.php).
	if err := Register(map[string]string{User: userClass}); err != nil {
		return err
	}
	Enforce()

	// The HTTP layer: the four core endpoints (task 101005). The packages
	// endpoint enumerates the registry below, which the PHP
	// CoreController::packages fills from composer's installed packages and
	// the vendored packages/versions.json manifest; the Go binary has no
	// composer, so the core package records its own entry here and later
	// ported packages add theirs the same way (deviations.md).
	RegisterPackage(PackageName, PackageVersion)
	app.API(routes)

	app.Migrations(migrations.All...)
	app.Seeders(seeders...)

	// The permissions the RoleTableSeeder creates, declared so the
	// permissions:sync command inserts them into the tenant databases.
	permissions.Define(PermissionAccessDashboard, PermissionUserManage)

	// Read the ulams.core settings from the environment once, the way the
	// PHP config file is read at boot, and register them as a service so
	// ConfigFrom reads them.
	p.config = readConfig(app.Env(), app.Config().App.URL)
	app.Services(&p.config)

	// The global HTTP middleware the PHP core provider applies to every
	// request (UlamsServiceProvider::boot). The PHP prepend/push order maps
	// onto the Go global stack as recorded in
	// port/packages/core/deviations.md: RequestId and EnforceTrustedOrigin
	// are prepended ahead of the framework defaults, and SetTimezoneForUser,
	// ProtectJsonResponses and Idempotency are appended after them. The
	// RouteMatched listener that attaches Idempotency in PHP is replaced by
	// the registration-time attachment above (port/packages/core/deviations.md).
	cfg := &p.config
	env := app.Config().App.Env
	app.Middleware(func(m *laravel.Middleware) {
		m.Global.Prepend(EnforceTrustedOrigin{cfg: cfg, env: env})
		m.Global.Prepend(RequestId{})
		m.Global.Append(SetTimezoneForUser{})
		m.Global.Append(ProtectJsonResponses{})
		m.Global.Append(Idempotency{})

		// The framework's default TrustHosts trusts only APP_URL's host and
		// its subdomains, answering 400 for every other host in production.
		// The PHP app carries no TrustHosts middleware at all — the tenancy
		// Identify middleware resolves the tenant from the host — and this is
		// a multi-tenant application that serves a dynamic set of tenant
		// hosts, so the wildcard replacement trusts every host the way PHP
		// does (port/packages/core/deviations.md).
		m.Replace(middleware.TrustHosts{Hosts: []string{"*"}})
	})

	// The observability stack: the metrics registry the PHP core provider
	// builds as a container singleton (UlamsServiceProvider::register) and
	// fills with the core collector (boot). GET /metrics — the tenancy
	// package's route (task 101118) — renders it through MetricsFrom
	// (port/packages/core/deviations.md).
	registry := NewMetricsRegistry()
	registry.Register("core", CollectCoreMetrics)

	// The tenancy package's collector registers itself through this hook:
	// core imports tenancy, not the other way around, so tenancy cannot name
	// the registry or its Metric type. The closure converts the tenancy
	// metric shape to the registry's when the hook fires; tenancy's Register
	// runs after this one (the bootstrap lists core first).
	tenancy.RegisterMetricsCollector = func(name string, collector func(ctx context.Context) ([]tenancy.MetricFamily, error)) {
		registry.Register(name, func(ctx context.Context) ([]Metric, error) {
			families, err := collector(ctx)
			if err != nil {
				return nil, err
			}

			metrics := make([]Metric, 0, len(families))
			for _, family := range families {
				samples := make([]Sample, 0, len(family.Samples))
				for _, sample := range family.Samples {
					labels := make([]Label, 0, len(sample.Labels))
					for _, label := range sample.Labels {
						labels = append(labels, Label{Name: label.Name, Value: label.Value})
					}
					samples = append(samples, Sample{Value: sample.Value, Labels: labels})
				}
				metrics = append(metrics, Metric{Name: family.Name, Type: family.Type, Help: family.Help, Samples: samples})
			}

			return metrics, nil
		})
	}

	app.Services(registry)

	// The artisan commands and their schedule (UlamsServiceProvider::boot).
	// The health:check entry is parked: the spatie/laravel-health command has
	// no Go counterpart yet, the health package is not ported
	// (port/packages/core/deviations.md).
	app.Commands(&PruneCspReportsCommand{}, &HeartbeatCommand{})
	app.Jobs(QueueHeartbeatJob{})
	app.Schedule(func(ctx context.Context, s *schedule.Schedule) {
		s.Command("csp-reports:prune").DailyAt("03:20")
		// liveness of the scheduler and of a queue worker, and fresh results
		// for /api/health outside the Docker HEALTHCHECK too (ADR 0021,
		// docs/operators/monitoring)
		s.Command("ulams:heartbeat").EveryMinute()
	})

	// The memoised column listings must not outlive a schema change in this
	// process: the PHP provider listens for MigrationsEnded and SchemaLoaded
	// and flushes SchemaColumns. The Go framework has no migration events and
	// the migrator has no completion hook, so the port clears the memo at
	// registration instead — a process that migrates in place (the test
	// harness) or restarts never reads a stale listing
	// (port/packages/core/deviations.md).
	SchemaColumnsFlush()

	return nil
}