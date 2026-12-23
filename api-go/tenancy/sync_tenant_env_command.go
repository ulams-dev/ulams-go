package tenancy

// The ulams:tenant:sync-env command (api/packages/tenancy/src/Console/
// SyncTenantEnvCommand.php): the H5P platform export plus, per tenant, the
// optional storage-key rotation, TenantProvisioner::syncRuntime (env file,
// Passport keys, optional migrate), the storage ownership hand-over and the
// optional key prune. It runs on the platform only: a tenant context is
// refused, the PHP TenantContext::isPlatform guard.

import (
	"context"
	"flag"

	laravel "go.laravel.com"
	"go.laravel.com/console"
	"go.laravel.com/model"
	"go.laravel.com/schema"
)

// SyncTenantEnvCommand is the Go port of SyncTenantEnvCommand:
// `ulams:tenant:sync-env {--migrate --rotate-storage-keys
// --prune-storage-keys --tenant=*}`.
type SyncTenantEnvCommand struct {
	migrate           bool
	rotateStorageKeys bool
	pruneStorageKeys  bool
	tenants           stringSliceFlag
}

func (*SyncTenantEnvCommand) Name() string { return "ulams:tenant:sync-env" }

func (*SyncTenantEnvCommand) Description() string {
	return "Rebuild .env.<host> files, domain registrations and Passport keys of all tenants from the tenants table"
}

// Flags declares the command's options, the PHP signature's {--migrate},
// {--rotate-storage-keys}, {--prune-storage-keys} and the repeatable
// {--tenant=*}.
func (cmd *SyncTenantEnvCommand) Flags(flags *flag.FlagSet) {
	flags.BoolVar(&cmd.migrate, "migrate", false, "Also run pending migrations for every tenant")
	flags.BoolVar(&cmd.rotateStorageKeys, "rotate-storage-keys", false, "Give every tenant its own object-store key (a new key when it has one); old keys keep working until pruned")
	flags.BoolVar(&cmd.pruneStorageKeys, "prune-storage-keys", false, "Delete the object-store keys of each tenant except the one in use")
	flags.Var(&cmd.tenants, "tenant", "Limit --rotate-storage-keys and --prune-storage-keys to these slugs")
}

// Run syncs every tenant. The PHP handle: the platform guard, the tenants
// table check, the H5P platform export, then per tenant the rotation, the
// runtime sync, the hand-over and the prune, each tenant's failure recorded
// and the command failing at the end.
func (cmd *SyncTenantEnvCommand) Run(ctx context.Context, c *console.Console) error {
	// The PHP TenantContext::isPlatform guard: the Go counterpart is a
	// context carrying no tenant (the command runs on the platform).
	if _, ok := From(ctx); ok {
		c.Errorf("Run tenant commands on the platform, without --domain.")

		return console.Exit(1)
	}

	exists, err := schema.HasTable(ctx, "tenants")
	if err != nil {
		return err
	}
	if !exists {
		c.Line("No tenants table yet, nothing to sync.")

		return nil
	}

	failed := false

	// The H5P platform export runs before the tenants; its failure does not
	// stop the per-tenant loop, the PHP try/catch around exportPlatform.
	exporter := laravel.ServicesOf[*H5PServiceConfigExporter](ctx)
	if err := exporter.ExportPlatform(ctx); err != nil {
		failed = true
		c.Errorf("  H5P service config: %s", err)
	}

	// The --tenant filter, the PHP array_filter of the option: empty values
	// are dropped, and an empty filter means every tenant.
	only := make(map[string]bool, len(cmd.tenants))
	for _, slug := range cmd.tenants {
		if slug != "" {
			only[slug] = true
		}
	}

	tenants, err := model.Query[Tenant]().OrderBy("slug").Get(ctx)
	if err != nil {
		return err
	}

	domains := laravel.ServicesOf[DomainRegistry](ctx)
	for i := range tenants {
		tenant := &tenants[i]

		if err := cmd.syncTenant(ctx, c, domains, tenant, only); err != nil {
			failed = true
			c.Errorf("  %s: %s", tenant.APIHost, err)
		}
	}

	if failed {
		return console.Exit(1)
	}

	return nil
}

// syncTenant runs one tenant's sync: the optional rotation, the runtime
// sync, the storage hand-over and the optional prune. The PHP per-tenant
// try/catch: any error is the caller's per-tenant failure line.
func (cmd *SyncTenantEnvCommand) syncTenant(ctx context.Context, c *console.Console, domains DomainRegistry, tenant *Tenant, only map[string]bool) error {
	if cmd.rotateStorageKeys && (len(only) == 0 || only[tenant.Slug]) {
		rotated, err := RotateStorageKey(ctx, tenant)
		if err != nil {
			return err
		}
		if rotated {
			c.Line("  storage key issued " + tenant.Slug)
		} else {
			c.Line("  storage identities are off (TENANCY_S3_IDENTITY_DRIVER=none), " + tenant.Slug + " keeps the platform keys")
		}
	}

	if err := SyncRuntime(ctx, tenant, cmd.migrate); err != nil {
		return err
	}

	storagePath, err := domains.StoragePath(ctx, tenant.APIHost)
	if err != nil {
		return err
	}
	if err := HandOverStorage(ctx, storagePath); err != nil {
		return err
	}

	if cmd.pruneStorageKeys && (len(only) == 0 || only[tenant.Slug]) {
		pruned, err := PruneStorageKeys(ctx, tenant)
		if err != nil {
			return err
		}
		if pruned {
			c.Line("  old storage keys deleted " + tenant.Slug)
		}
	}

	c.Line("  synced " + tenant.APIHost)

	return nil
}