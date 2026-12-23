package tenancy_test

import (
	"net/http"
	"reflect"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/laraveltest"

	"app/tenancy"
	"app/tests"
)

// These tests cover the package wiring (tenancy.go): the provisioners the
// package Config selects, the platform API gate that follows
// TENANCY_PLATFORM_API and the idempotent registration — the Go counterpart
// of the PHP service provider's register and boot
// (UlamsTenancyServiceProvider). The config reads themselves are tested in
// config_internal_test.go.

// TestWiringSelectsTheDatabaseProvisionerPerConfig proves the package
// wiring: TENANCY_DATABASE_PROVISIONER=manual registers the manual
// provisioner, the default "admin" the Postgres one
// (UlamsTenancyServiceProvider::register).
func TestWiringSelectsTheDatabaseProvisionerPerConfig(t *testing.T) {
	manual := tests.New(t, laraveltest.Env(map[string]string{"TENANCY_DATABASE_PROVISIONER": "manual"}))
	if _, ok := laravel.ServicesOf[tenancy.DatabaseProvisioner](manual.Context()).(*tenancy.ManualDatabaseProvisioner); !ok {
		t.Error("TENANCY_DATABASE_PROVISIONER=manual did not register the manual database provisioner")
	}

	admin := tests.New(t)
	if _, ok := laravel.ServicesOf[tenancy.DatabaseProvisioner](admin.Context()).(*tenancy.PostgresDatabaseProvisioner); !ok {
		t.Error("the default database_provisioner did not register the Postgres database provisioner")
	}
}

// TestWiringSelectsTheStorageIdentityProvisionerPerConfig proves the package
// wiring: TENANCY_S3_IDENTITY_DRIVER=seaweedfs registers the SeaweedFS
// identity provisioner, the default "none" the null one.
func TestWiringSelectsTheStorageIdentityProvisionerPerConfig(t *testing.T) {
	seaweed := tests.New(t, laraveltest.Env(map[string]string{"TENANCY_S3_IDENTITY_DRIVER": "seaweedfs"}))
	if _, ok := laravel.ServicesOf[tenancy.StorageIdentityProvisioner](seaweed.Context()).(*tenancy.SeaweedFsIdentityProvisioner); !ok {
		t.Error("TENANCY_S3_IDENTITY_DRIVER=seaweedfs did not register the SeaweedFS identity provisioner")
	}

	null := tests.New(t)
	if _, ok := laravel.ServicesOf[tenancy.StorageIdentityProvisioner](null.Context()).(tenancy.NullStorageIdentityProvisioner); !ok {
		t.Error("the default storage identity driver did not register the null provisioner")
	}
}

// TestWiringRegistersTheBucketProvisioner proves the package wiring: the
// bucket provisioner is the S3 one built from the ulams_tenancy.s3 block
// (S3BucketProvisioner::fromConfig).
func TestWiringRegistersTheBucketProvisioner(t *testing.T) {
	client := tests.New(t)
	if _, ok := laravel.ServicesOf[tenancy.BucketProvisioner](client.Context()).(*tenancy.S3BucketProvisioner); !ok {
		t.Error("the registered bucket provisioner is not the S3 one")
	}
}

// TestThePlatformAPIGateFollowsTheConfig proves the platform API gate reads
// the package Config: the setting follows TENANCY_PLATFORM_API and drives
// the EnsurePlatformApi middleware — the platform route answers the 404
// while the setting is off and the 401 of the authentication step while it
// is on.
func TestThePlatformAPIGateFollowsTheConfig(t *testing.T) {
	off := tests.New(t)
	if tenancy.ConfigFrom(off.Context()).PlatformAPI {
		t.Error("PlatformAPI is true with TENANCY_PLATFORM_API unset")
	}
	get(t, off, "localhost", "/api/platform/tenants").
		AssertStatus(http.StatusNotFound)

	on := tests.New(t, laraveltest.Env(map[string]string{"TENANCY_PLATFORM_API": "true"}))
	if !tenancy.ConfigFrom(on.Context()).PlatformAPI {
		t.Error("PlatformAPI is false with TENANCY_PLATFORM_API=true")
	}
	get(t, on, "localhost", "/api/platform/tenants").
		AssertStatus(http.StatusUnauthorized)
}

// stepNames answers the names of the registered upgrade steps, in order.
func stepNames(steps []tenancy.UpgradeStep) []string {
	names := make([]string, 0, len(steps))
	for _, step := range steps {
		names = append(names, step.Name)
	}

	return names
}

// TestRegisterIsIdempotent builds the application twice in one process: the
// second build runs the package's Register again while the package-level
// state of the first build exists. Every call must produce the same
// registrations — the same upgrade steps, the same config and the same
// services — and the middleware must resolve the platform host on both.
func TestRegisterIsIdempotent(t *testing.T) {
	first := tests.New(t)
	firstSteps := stepNames(tenancy.All())
	firstConfig := *tenancy.ConfigFrom(first.Context())

	second := tests.New(t)
	secondSteps := stepNames(tenancy.All())
	secondConfig := *tenancy.ConfigFrom(second.Context())

	if !reflect.DeepEqual(firstSteps, secondSteps) {
		t.Errorf("the upgrade steps differ between the builds: %v vs %v", firstSteps, secondSteps)
	}
	if !reflect.DeepEqual(firstConfig, secondConfig) {
		t.Errorf("the config differs between the builds: %+v vs %+v", firstConfig, secondConfig)
	}

	for name, client := range map[string]*laraveltest.Client{"first": first, "second": second} {
		ctx := client.Context()

		if _, ok := laravel.ServicesOf[tenancy.DatabaseProvisioner](ctx).(*tenancy.PostgresDatabaseProvisioner); !ok {
			t.Errorf("the %s build does not carry the Postgres database provisioner", name)
		}
		if _, ok := laravel.ServicesOf[tenancy.StorageIdentityProvisioner](ctx).(tenancy.NullStorageIdentityProvisioner); !ok {
			t.Errorf("the %s build does not carry the null storage identity provisioner", name)
		}
		if _, ok := laravel.ServicesOf[tenancy.BucketProvisioner](ctx).(*tenancy.S3BucketProvisioner); !ok {
			t.Errorf("the %s build does not carry the S3 bucket provisioner", name)
		}

		get(t, client, "localhost", "/api/version").AssertOK()
	}
}