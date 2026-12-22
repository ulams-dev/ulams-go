package tenancy

import (
	"context"
	"fmt"
	"os"

	"go.laravel.com/config"
	"go.laravel.com/crypt"
	"go.laravel.com/model"
)

// tenantsDomainRegistry is the Go DomainRegistry. The PHP MultidomainRegistry
// wraps the laravel-multidomain package: it writes a `.env.<host>` file per
// domain, keeps a per-host storage directory and answers registration from the
// domain list plus the env file. The Go port has no per-host env files: the
// platform database's tenants table is the registry, a host is registered
// while it resolves to an active tenant, and the tenant's env values live in
// the row's env_overrides column (task 101105, recorded in
// port/packages/tenancy/deviations.md).
type tenantsDomainRegistry struct{}

var _ DomainRegistry = tenantsDomainRegistry{}

// IsRegistered reports whether host resolves to an active tenant. The PHP
// isRegistered checks the domain list and the `.env.<host>` file; the Go port
// checks that the registry resolves host to a tenant that serves requests.
func (tenantsDomainRegistry) IsRegistered(ctx context.Context, host string) (bool, error) {
	tenant, found, err := RegistryFrom(ctx).Lookup(ctx, host)
	if err != nil {
		return false, err
	}

	return found && tenant.Active(), nil
}

// StoragePath answers the tenant's storage directory,
// storage/app/tenants/<slug> — the tenancy.Disk local fallback root. The PHP
// storagePath answers storage/<host with underscores>; the Go port keys the
// directory by the tenant slug instead (deviation).
func (tenantsDomainRegistry) StoragePath(ctx context.Context, host string) (string, error) {
	tenant, found, err := RegistryFrom(ctx).Lookup(ctx, host)
	if err != nil {
		return "", err
	}
	if !found {
		return "", fmt.Errorf("tenancy: no tenant answers on host %q", host)
	}

	return config.From(ctx).App.StoragePath("app", "tenants", tenant.Slug), nil
}

// Add records the env values on the tenant's env_overrides column and creates
// its storage directory, the PHP domain:add. The PHP writes a `.env.<host>`
// file; the Go port stores the values on the tenant row instead (deviation).
// An empty value set leaves the column NULL, the way ApplyEnv treats an empty
// override map.
func (tenantsDomainRegistry) Add(ctx context.Context, host string, values map[string]string) error {
	tenant, found, err := loadTenant(ctx, host)
	if err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("tenancy: no tenant answers on host %q", host)
	}

	if len(values) > 0 {
		tenant.EnvOverrides = &crypt.Encrypted[map[string]string]{Value: values}
	} else {
		tenant.EnvOverrides = nil
	}
	if err := model.Save(ctx, &tenant); err != nil {
		return err
	}
	RegistryFrom(ctx).Forget(host)

	path := config.From(ctx).App.StoragePath("app", "tenants", tenant.Slug)

	return os.MkdirAll(path, 0o755)
}

// Remove is the inverse of Add: it clears the tenant's env_overrides and
// removes its storage directory, the PHP domain:remove --force. A host no
// tenant answers is not an error — there is nothing left to remove.
func (tenantsDomainRegistry) Remove(ctx context.Context, host string) error {
	tenant, found, err := loadTenant(ctx, host)
	if err != nil {
		return err
	}
	if !found {
		return nil
	}

	tenant.EnvOverrides = nil
	if err := model.Save(ctx, &tenant); err != nil {
		return err
	}
	RegistryFrom(ctx).Forget(host)

	path := config.From(ctx).App.StoragePath("app", "tenants", tenant.Slug)

	return os.RemoveAll(path)
}