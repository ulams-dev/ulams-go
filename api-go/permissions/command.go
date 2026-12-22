package permissions

import (
	"context"

	laravel "go.laravel.com"
	"go.laravel.com/console"
	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/tenancy"
)

// SyncPermissions inserts the permissions packages declared with Define into
// the tenant databases, the way the PHP application's seeders call
// Permission::findOrCreate for every permission a package owns. Permissions
// that already exist are left alone.
//
// Run it with no argument to visit every active tenant (tenancy.Each), or with
// a tenant slug to sync that tenant's database only:
//
//	go run . permissions:sync
//	go run . permissions:sync acme
type SyncPermissions struct{}

func (*SyncPermissions) Name() string        { return "permissions:sync" }
func (*SyncPermissions) Description() string { return "Insert the declared permissions missing from the tenant databases" }

func (*SyncPermissions) Arguments() []laravel.Argument {
	return []laravel.Argument{
		{
			Name:        "tenant",
			Description: "Sync only this tenant's database, by slug",
			Required:    false,
		},
	}
}

func (*SyncPermissions) Run(ctx context.Context, c *console.Console) error {
	names := Defined()
	if len(names) == 0 {
		c.Info("No permissions have been declared; nothing to sync.")

		return nil
	}

	if len(c.Args) > 0 {
		tenant, err := model.Query[tenancy.Tenant]().
			WhereEq("slug", c.Args[0]).
			First(ctx)
		if err != nil {
			return err
		}

		return tenancy.Run(ctx, tenant, func(ctx context.Context) error {
			return syncTenant(ctx, names)
		})
	}

	return tenancy.Each(ctx, func(ctx context.Context, tenant tenancy.Tenant) error {
		return syncTenant(ctx, names)
	})
}

// permissionsSync is the contracts.PermissionsSync implementation: it inserts
// the declared permissions into the tenant database the context carries. The
// tenancy provisioner's permissions step calls it on a tenant-bound context.
type permissionsSync struct{}

func (permissionsSync) SyncTenant(ctx context.Context) error {
	return syncTenant(ctx, Defined())
}

// syncTenant inserts every declared permission that the tenant database does
// not hold yet.
func syncTenant(ctx context.Context, names []string) error {
	for _, name := range names {
		if _, _, err := model.FirstOrCreate[Permission](ctx, db.Values{
			"name":       name,
			"guard_name": Guard,
		}, nil); err != nil {
			return err
		}
	}

	return nil
}