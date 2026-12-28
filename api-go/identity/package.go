// Package identity is the Go port of the ULAMS identity package
// (api/packages/identity): single sign-on providers of a tenant, the links
// between their subjects and local users, the tamper-evident audit trail,
// the SAML session and replay tables and the SCIM external-id map. This
// task ports the data layer — the migrations, the six models, the permission
// declarations and the permission seeder; the services, handlers and routes
// port in later tasks.
package identity

import (
	"context"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/routing"
	"go.laravel.com/schedule"

	"app/identity/migrations"
	"app/permissions"
)

// The permission names the PHP package's IdentityPermissionEnum declares and
// its seeder grants to the admin role. The Go port declares them the same
// way, so permissions:sync inserts them into the tenant databases.
const (
	// PermissionProviderManage creates, changes and deletes identity
	// providers (IdentityPermissionEnum::PROVIDER_MANAGE).
	PermissionProviderManage = "identity_provider_manage"
	// PermissionAuditRead reads the identity audit log and verifies its
	// chain (IdentityPermissionEnum::AUDIT_READ).
	PermissionAuditRead = "identity_audit_read"
	// PermissionScimManage creates and revokes the SCIM tokens of identity
	// providers (IdentityPermissionEnum::SCIM_MANAGE).
	PermissionScimManage = "identity_scim_manage"
)

// AdminPermissions is the Go port of IdentityPermissionEnum::
// adminPermissions: the permissions the seeder grants to the admin role.
func AdminPermissions() []string {
	return []string{PermissionProviderManage, PermissionAuditRead, PermissionScimManage}
}

// Package installs the identity package: its migrations, its seeders, its
// permission declarations and its configuration.
type Package struct {
	config Config
}

// New returns the package.
func New() *Package {
	return &Package{}
}

// Register installs the package's components. Laravel may call it more than
// once; every call produces the same registrations: the migration list is
// fixed, the seeder list is fixed and the seeder is idempotent,
// permissions.Define deduplicates the names it is given, the config is read
// from the environment once and registered as a service so ConfigFrom reads
// it, and the commands and the schedule entries are fixed.
func (p *Package) Register(app *laravel.Registrar) error {
	app.Migrations(migrations.All...)
	app.Seeders(seeders...)
	permissions.Define(PermissionProviderManage, PermissionAuditRead, PermissionScimManage)

	// Read the ulams_identity settings from the environment once, the way the
	// PHP config file is read at boot, and register them as a service so
	// ConfigFrom reads them.
	p.config = readConfig(app.Env())
	app.Services(&p.config)

	// The admin provider routes stay registered whatever the config carries,
	// the way the PHP routes.php registers the admin group outside the enabled
	// check. The route functions read the ulams_identity config the closure
	// carries: the two named rate limiters (ulams-identity-admin, per user,
	// admin_rate_limit per minute) ride on the groups below with the config's
	// limits, the Go counterpart of the PHP RateLimiter::for registrations
	// (port/packages/identity/deviations.md).
	app.API(func(route *routing.Router, cfg *config.Config) { adminRoutes(route, cfg, p.config) })

	// The public sign-in routes and the SCIM server's routes ride on the
	// ulams_identity.enabled config the way the PHP routes.php skips the groups
	// when it is false: the routes are registered only when the config carries
	// the enabled value, so a request to them answers the 404 the route
	// mismatch does when it is off. The public group carries the
	// ulams-identity limiter (per IP, public_rate_limit per minute) the same
	// way.
	if p.config.Enabled {
		app.API(func(route *routing.Router, cfg *config.Config) { routes(route, cfg, p.config) })
		app.API(scimRoutes)
	}

	// The two console commands and their schedule (UlamsIdentityServiceProvider::boot):
	// the metadata refresh daily at ulams_identity.saml.metadata_refresh_at
	// ('03:30') and the prune daily at '03:50', both without overlapping. The
	// commands are scheduled tasks, not queue jobs, and they visit every
	// active tenant themselves (tenancy.Each; port/packages/identity/
	// deviations.md).
	app.Commands(Commands...)
	app.Schedule(func(ctx context.Context, s *schedule.Schedule) {
		s.Command("identity:refresh-metadata").DailyAt(p.config.SAML.MetadataRefreshAt).WithoutOverlapping()
		s.Command("identity:prune").DailyAt("03:50").WithoutOverlapping()
	})

	return nil
}
