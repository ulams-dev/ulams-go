package tenancy

// The ulams:tenant:ensure-buckets command: the Go port of
// EnsureTenantBucketsCommand (api/packages/tenancy/src/Console/
// EnsureTenantBucketsCommand.php). It creates the platform bucket and every
// tenant bucket when missing and re-applies their public-read policy, the
// BucketProvisionerContract::ensure calls. It runs on the platform only.

import (
	"context"
	"flag"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/console"
	"go.laravel.com/model"
	"go.laravel.com/schema"
)

// EnsureBucketsCommand is the Go port of EnsureTenantBucketsCommand:
// `ulams:tenant:ensure-buckets`.
type EnsureBucketsCommand struct{}

func (*EnsureBucketsCommand) Name() string { return "ulams:tenant:ensure-buckets" }

func (*EnsureBucketsCommand) Description() string {
	return "Create the platform bucket and every tenant bucket when missing and re-apply their public-read policy (after moving to another object store)"
}

// Flags declares the command's options; the PHP signature has none.
func (*EnsureBucketsCommand) Flags(flags *flag.FlagSet) {}

// Run ensures the platform bucket and every tenant bucket. The PHP handle:
// the platform guard, the platform bucket from the s3 disk, every tenant's
// bucket when the tenants table exists, and the ensure call per bucket.
func (cmd *EnsureBucketsCommand) Run(ctx context.Context, c *console.Console) error {
	// The PHP TenantContext::isPlatform guard: the command runs on the
	// platform, a tenant context is refused.
	if _, ok := From(ctx); ok {
		c.Errorf("Run tenant commands on the platform, without --domain.")

		return console.Exit(1)
	}

	// The bucket names: the platform bucket from the s3 disk, then every
	// tenant's bucket ordered by slug when the tenants table exists, the PHP
	// $names expression. array_filter drops an empty platform bucket.
	var names []string
	if disk, ok := config.From(ctx).Filesystems.Disks["s3"].(config.S3Disk); ok && disk.Bucket != "" {
		names = append(names, disk.Bucket)
	}
	if exists, err := schema.HasTable(ctx, "tenants"); err == nil && exists {
		tenants, err := model.Query[Tenant]().OrderBy("slug").Get(ctx)
		if err != nil {
			return err
		}
		for _, tenant := range tenants {
			names = append(names, tenant.Bucket)
		}
	}

	// The ensure call per unique bucket, the PHP array_unique loop.
	seen := make(map[string]bool, len(names))
	failed := false
	for _, bucket := range names {
		if seen[bucket] {
			continue
		}
		seen[bucket] = true

		buckets := laravel.ServicesOf[BucketProvisioner](ctx)
		if err := buckets.Ensure(ctx, bucket); err != nil {
			failed = true
			c.Errorf("  %s: %s", bucket, err.Error())

			continue
		}
		c.Linef("  ready %s", bucket)
	}

	if failed {
		return console.Exit(1)
	}

	return nil
}

// compile-time check that the command satisfies the framework's Command
// interface, the way every registered command does.
var _ laravel.Command = (*EnsureBucketsCommand)(nil)