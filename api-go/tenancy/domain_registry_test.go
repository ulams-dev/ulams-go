package tenancy_test

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/model"

	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
)

// These tests cover the Go DomainRegistry, which backs the registration with
// the platform database's tenants table instead of the multidomain `.env.<host>`
// files (deviations 3 and 9): a host is registered while it resolves to an
// active tenant, the env values live on the tenant's env_overrides column and
// the storage directory is keyed by the tenant slug.

// newRegistryClient builds the test application with two tenants provisioned
// and answers the domain registry and a context with a timeout: the registry
// talks to the database, so a hung connection must not wedge the test.
func newRegistryClient(t *testing.T) (tenancy.DomainRegistry, context.Context) {
	t.Helper()

	client := tests.New(t)
	tenancytest.TwoTenants(t, client)

	ctx, cancel := context.WithTimeout(client.Context(), 60*time.Second)
	t.Cleanup(cancel)

	return laravel.ServicesOf[tenancy.DomainRegistry](client.Context()), ctx
}

// loadTenantRow reads the tenant that answers host from the platform database.
func loadTenantRow(t *testing.T, ctx context.Context, host string) tenancy.Tenant {
	t.Helper()

	tenant, err := model.Query[tenancy.Tenant]().WhereEq("api_host", host).First(ctx)
	if err != nil {
		t.Fatalf("loading the tenant row for %s: %v", host, err)
	}

	return tenant
}

// TestDomainRegistryResolvesRegisteredHosts: a host a tenant answers on is
// registered; a host no tenant answers is not.
func TestDomainRegistryResolvesRegisteredHosts(t *testing.T) {
	registry, ctx := newRegistryClient(t)

	for _, host := range []string{tenancytest.HostA, tenancytest.HostB} {
		registered, err := registry.IsRegistered(ctx, host)
		if err != nil {
			t.Fatalf("IsRegistered(%s): %v", host, err)
		}
		if !registered {
			t.Errorf("IsRegistered(%s) is false, want true", host)
		}
	}

	registered, err := registry.IsRegistered(ctx, "nope.test")
	if err != nil {
		t.Fatalf("IsRegistered(nope.test): %v", err)
	}
	if registered {
		t.Error("IsRegistered(nope.test) is true, want false")
	}
}

// TestDomainRegistryStoragePath: the storage path is the tenant's directory
// storage/app/tenants/<slug>; an unknown host has none.
func TestDomainRegistryStoragePath(t *testing.T) {
	registry, ctx := newRegistryClient(t)

	want := config.From(ctx).App.StoragePath("app", "tenants", "a")
	got, err := registry.StoragePath(ctx, tenancytest.HostA)
	if err != nil {
		t.Fatalf("StoragePath(%s): %v", tenancytest.HostA, err)
	}
	if got != want {
		t.Errorf("StoragePath(%s) is %q, want %q", tenancytest.HostA, got, want)
	}

	if _, err := registry.StoragePath(ctx, "nope.test"); err == nil {
		t.Error("StoragePath(nope.test) answered nil, want an error")
	}
}

// TestDomainRegistryAddRecordsEnvValuesAndCreatesStorage: Add records the env
// values on the tenant's env_overrides column — there is no `.env.<host>`
// file to write — and creates the tenant's storage directory. Remove is the
// inverse.
func TestDomainRegistryAddRecordsEnvValuesAndCreatesStorage(t *testing.T) {
	registry, ctx := newRegistryClient(t)

	values := map[string]string{"FOO": "bar", "TENANT_ONLY": "1"}
	if err := registry.Add(ctx, tenancytest.HostA, values); err != nil {
		t.Fatalf("Add: %v", err)
	}

	tenant := loadTenantRow(t, ctx, tenancytest.HostA)
	if tenant.EnvOverrides == nil {
		t.Fatal("the tenant's env_overrides are nil after Add, want the recorded values")
	}
	for key, want := range values {
		if got := tenant.EnvOverrides.Value[key]; got != want {
			t.Errorf("env_overrides[%s] is %q, want %q", key, got, want)
		}
	}

	path := config.From(ctx).App.StoragePath("app", "tenants", tenant.Slug)
	if info, err := os.Stat(path); err != nil || !info.IsDir() {
		t.Errorf("the storage directory %s does not exist after Add: %v", path, err)
	}

	if err := registry.Remove(ctx, tenancytest.HostA); err != nil {
		t.Fatalf("Remove: %v", err)
	}

	tenant = loadTenantRow(t, ctx, tenancytest.HostA)
	if tenant.EnvOverrides != nil {
		t.Errorf("the tenant's env_overrides are %v after Remove, want nil", tenant.EnvOverrides)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("the storage directory %s still exists after Remove: %v", path, err)
	}

	// Removing a host no tenant answers is not an error: there is nothing
	// left to remove.
	if err := registry.Remove(ctx, "nope.test"); err != nil {
		t.Errorf("Remove(nope.test): %v", err)
	}
}

// TestDomainRegistryAddUnknownHost: a host no tenant answers cannot be
// registered — there is no tenant row to record the values on.
func TestDomainRegistryAddUnknownHost(t *testing.T) {
	registry, ctx := newRegistryClient(t)

	err := registry.Add(ctx, "nope.test", map[string]string{"FOO": "bar"})
	if err == nil {
		t.Fatal("Add(nope.test) answered nil, want an error")
	}
	if !strings.Contains(err.Error(), "nope.test") {
		t.Errorf("the error does not name the host: %v", err)
	}
}