package tenancy

import (
	"context"
	"errors"

	"app/contracts"
)

// errNoCommerceProvider is the logic error the null commerce channel
// provisioner answers when something asks it to create a channel: no commerce
// provider with channels is configured, so there is no channel to create. The
// PHP NullCommerceChannelProvisioner throws a LogicException with this message.
var errNoCommerceProvider = errors.New("no commerce provider with channels is configured (COMMERCE_PROVIDER=sylius)")

// NullCommerceChannelProvisioner is the default commerce channel provisioner:
// no commerce provider with channels is configured, so tenants have no sales
// channel. The commerce-sylius package's contracts.Provide replaces it when a
// provider is configured (task 101119), the way the PHP container's last
// binding wins.
type NullCommerceChannelProvisioner struct{}

var _ contracts.CommerceChannelProvisioner = NullCommerceChannelProvisioner{}

// Enabled reports that no commerce provider is configured.
func (NullCommerceChannelProvisioner) Enabled(ctx context.Context) (bool, error) {
	return false, nil
}

// Ensure answers the logic error: there is no channel to create.
func (NullCommerceChannelProvisioner) Ensure(ctx context.Context, tenantSlug, webhookURL, webhookSecret string) (string, error) {
	return "", errNoCommerceProvider
}

// Disable is a no-op: there is no channel to take off sale.
func (NullCommerceChannelProvisioner) Disable(ctx context.Context, tenantSlug string) error {
	return nil
}

// NullStorageIdentityProvisioner is the default storage identity provisioner:
// the driver manages no identities, so every tenant keeps using the platform's
// object-store keys (TENANCY_S3_IDENTITY_DRIVER=none, the default). An identity
// driver replaces it when configured (task 101119).
type NullStorageIdentityProvisioner struct{}

var _ StorageIdentityProvisioner = NullStorageIdentityProvisioner{}

// Ensure answers nil: the driver manages no identities, so the tenant keeps
// using the platform keys.
func (NullStorageIdentityProvisioner) Ensure(ctx context.Context, slug, bucket string, current *StorageCredentials) (*StorageCredentials, error) {
	return nil, nil
}

// Rotate answers nil: there is no identity to issue an additional key for.
func (NullStorageIdentityProvisioner) Rotate(ctx context.Context, slug, bucket string) (*StorageCredentials, error) {
	return nil, nil
}

// Prune is a no-op: there are no keys to prune.
func (NullStorageIdentityProvisioner) Prune(ctx context.Context, slug string, keep StorageCredentials) error {
	return nil
}

// Revoke is a no-op: there is no identity to revoke.
func (NullStorageIdentityProvisioner) Revoke(ctx context.Context, slug string) error {
	return nil
}