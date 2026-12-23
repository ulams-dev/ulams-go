package tenancy

import (
	"context"

	laravel "go.laravel.com"
	"go.laravel.com/console"
	"go.laravel.com/model"
)

// ExportH5PConfigCommand is the Go port of ExportH5PServiceConfigCommand
// (api/packages/tenancy/src/Console/ExportH5PServiceConfigCommand.php): it
// writes the least-privilege env files and Passport public keys the H5P
// service mounts in production (H5P_SERVICE_CONFIG_DIR) — the platform's and
// every provisioned tenant's.
type ExportH5PConfigCommand struct{}

func (*ExportH5PConfigCommand) Name() string        { return "ulams:h5p:export-config" }
func (*ExportH5PConfigCommand) Description() string {
	return "Write the least-privilege env files and Passport public keys the H5P service mounts in production (H5P_SERVICE_CONFIG_DIR)"
}

// Run exports the platform and every tenant whose env step is done. A tenant
// context is refused the way the PHP command refuses one
// (TenantContext::isPlatform): the Go counterpart is a context carrying no
// tenant — the command runs on the platform, and the in-process command
// runner binds a tenant with Run before it reaches a command (deviations).
func (*ExportH5PConfigCommand) Run(ctx context.Context, c *console.Console) error {
	if _, ok := From(ctx); ok {
		c.Errorf("Run tenant commands on the platform, without --domain.")

		return console.Exit(1)
	}

	exporter := laravel.ServicesOf[*H5PServiceConfigExporter](ctx)
	if !exporter.Enabled() {
		c.Warn("H5P_SERVICE_CONFIG_DIR is not set; nothing to export (development mounts the API directory).")

		return nil
	}

	failed := false

	if err := exporter.ExportPlatform(ctx); err != nil {
		failed = true
		c.Errorf("  platform: %s", err)
	} else {
		c.Line("  exported platform")
	}

	// Every tenant whose env step is done, ordered by slug, the PHP
	// Tenant::query()->orderBy('slug')->get() filtered by hasCompleted('env').
	// The loop runs on the platform context: the domain registry resolves the
	// storage path through the platform database's tenants table.
	tenants, err := model.Query[Tenant]().OrderBy("slug").Get(ctx)
	if err != nil {
		return err
	}

	domains := laravel.ServicesOf[DomainRegistry](ctx)
	for _, tenant := range tenants {
		if !tenant.HasCompleted(StepEnv) {
			continue
		}

		storagePath, err := domains.StoragePath(ctx, tenant.APIHost)
		if err != nil {
			failed = true
			c.Errorf("  %s: %s", tenant.APIHost, err)

			continue
		}

		if err := exporter.ExportTenant(ctx, tenant.APIHost, storagePath); err != nil {
			failed = true
			c.Errorf("  %s: %s", tenant.APIHost, err)

			continue
		}

		c.Line("  exported " + tenant.APIHost)
	}

	if failed {
		return console.Exit(1)
	}

	return nil
}