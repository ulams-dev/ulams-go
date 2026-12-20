package tenancy

import (
	"context"

	"go.laravel.com/config"
	"go.laravel.com/storage"
)

// Disk returns the disk the tenant's files live on. A tenant with a bucket on
// a platform that has S3 configured gets an S3 disk for its own bucket, with
// the tenant's storage key pair when the tenant row holds one and the
// platform's keys otherwise — the way the PHP application writes each
// tenant's AWS_* settings into its env file. Without a bucket, or without S3
// configured on the platform, the tenant gets a local directory of its own
// beneath storage/app/tenants, which is what the tests use. A context that
// belongs to no tenant gets the application's default disk.
func Disk(ctx context.Context) (*storage.Disk, error) {
	tenant, ok := From(ctx)
	if !ok {
		return storage.From(ctx), nil
	}

	if s3, ok := config.From(ctx).Filesystems.Disks["s3"].(config.S3Disk); ok && tenant.Bucket != "" {
		return storage.Build(ctx, s3DiskFor(tenant, s3))
	}

	root := config.From(ctx).App.StoragePath("app", "tenants", tenant.Slug)

	return storage.Build(ctx, config.LocalDisk{Root: root})
}

// s3DiskFor returns the platform's S3 disk pointed at the tenant's bucket,
// with the tenant's own key pair when it has one. The endpoint, region, path
// style and public URL stay the platform's.
func s3DiskFor(tenant Tenant, s3 config.S3Disk) config.S3Disk {
	disk := s3
	disk.Bucket = tenant.Bucket
	if tenant.StorageKey != nil && tenant.StorageSecret != nil {
		disk.Credentials.AccessKeyID = tenant.StorageKey.Value
		disk.Credentials.SecretAccessKey = tenant.StorageSecret.Value
	}

	return disk
}