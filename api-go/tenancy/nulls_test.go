package tenancy_test

import (
	"context"
	"strings"
	"testing"

	laravel "go.laravel.com"

	"app/tenancy"
	"app/tests"
)

// These tests cover the two null provisioners, the PHP
// NullCommerceChannelProvisioner and NullStorageIdentityProvisioner: the
// defaults for a deployment that configures no commerce provider and no
// storage identity driver (TENANCY_S3_IDENTITY_DRIVER=none).

// TestNullCommerceChannelProvisioner covers the PHP
// NullCommerceChannelProvisioner: Enabled answers false, Ensure throws the
// logic error naming the commerce provider, Disable is a no-op.
func TestNullCommerceChannelProvisioner(t *testing.T) {
	var provisioner tenancy.NullCommerceChannelProvisioner
	ctx := context.Background()

	enabled, err := provisioner.Enabled(ctx)
	if err != nil {
		t.Fatalf("Enabled: %v", err)
	}
	if enabled {
		t.Error("Enabled is true, want false")
	}

	channel, err := provisioner.Ensure(ctx, "acme", "https://acme.test/api/commerce/webhooks/sylius", "whsec_x")
	if err == nil {
		t.Fatalf("Ensure answered %q, want the logic error", channel)
	}
	if !strings.Contains(err.Error(), "no commerce provider with channels is configured") {
		t.Errorf("the error does not name the missing provider: %v", err)
	}
	if !strings.Contains(err.Error(), "COMMERCE_PROVIDER=sylius") {
		t.Errorf("the error does not name the provider variable: %v", err)
	}

	if err := provisioner.Disable(ctx, "acme"); err != nil {
		t.Errorf("Disable: %v", err)
	}
}

// TestNullStorageIdentityProvisioner covers the PHP
// NullStorageIdentityProvisioner: the driver manages no identities, so every
// method answers nil or does nothing and the tenant keeps using the
// platform's keys.
func TestNullStorageIdentityProvisioner(t *testing.T) {
	var provisioner tenancy.NullStorageIdentityProvisioner
	ctx := context.Background()

	credentials, err := provisioner.Ensure(ctx, "acme", "ulams-acme", nil)
	if err != nil || credentials != nil {
		t.Errorf("Ensure answered (%v, %v), want (nil, nil)", credentials, err)
	}

	credentials, err = provisioner.Rotate(ctx, "acme", "ulams-acme")
	if err != nil || credentials != nil {
		t.Errorf("Rotate answered (%v, %v), want (nil, nil)", credentials, err)
	}

	if err := provisioner.Prune(ctx, "acme", tenancy.NewStorageCredentials("AKIAkeep", "secret")); err != nil {
		t.Errorf("Prune: %v", err)
	}

	if err := provisioner.Revoke(ctx, "acme"); err != nil {
		t.Errorf("Revoke: %v", err)
	}
}

// TestNullProvisionersAreTheRegisteredDefaults covers the package wiring: the
// tenancy package registers both nulls as the defaults, so a deployment that
// configures no provider gets the null behaviour — CommerceEnabled answers
// false and the storage identity service is the null provisioner.
func TestNullProvisionersAreTheRegisteredDefaults(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	if _, ok := laravel.ServicesOf[tenancy.StorageIdentityProvisioner](ctx).(tenancy.NullStorageIdentityProvisioner); !ok {
		t.Error("the registered storage identity provisioner is not the null one")
	}

	enabled, err := tenancy.CommerceEnabled(ctx)
	if err != nil {
		t.Fatalf("CommerceEnabled: %v", err)
	}
	if enabled {
		t.Error("CommerceEnabled is true with no commerce provider, want false")
	}
}