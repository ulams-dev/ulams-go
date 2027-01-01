package permissions

import (
	"context"

	laravel "go.laravel.com"
	"go.laravel.com/db"
	"go.laravel.com/model"
)

// seeders lists the package's seeders. Register registers them with
// app.Seeders; db:seed runs the package's seeders before the application's
// own, and each seeder runs by the name it carries.
var seeders = []laravel.Seeder{
	{Name: "permissions:permission-table", Run: SeedPermissionTable},
}

// SeedPermissionTable is the Go port of PermissionTableSeeder
// (api/packages/permissions/database/seeders/PermissionTableSeeder.php): it
// find-or-creates the admin role and the six permission_role_* permissions
// on the api guard, then grants all six to the admin role. Every write is a
// find-or-create, so running the seeder twice changes nothing.
//
// The PHP seeder also forgets the Spatie permission cache
// (PermissionRegistrar::forgetCachedPermissions); the permissions package
// invalidates its per-user cache on assignment, and the seeder runs against
// a database whose cache is empty, so the port skips it (the same note
// api-go/core/seeders.go carries for the core seeder).
//
// The PHP seeder carries a "@todo remove neccesity of using 'web' guard"
// comment; the Go port has a single guard constant (Guard, "api"), so the
// comment's intent is resolved.
func SeedPermissionTable(ctx context.Context) error {
	// The admin role on the api guard.
	admin, _, err := model.FirstOrCreate[Role](ctx, db.Values{
		"name":       "admin",
		"guard_name": Guard,
	}, nil)
	if err != nil {
		return err
	}

	// The six permissions the admin API's routes require, find-or-created
	// the way the PHP seeder's Permission::findOrCreate loop does.
	names := []string{
		PermissionRoleManage,
		PermissionRoleList,
		PermissionRoleRead,
		PermissionRoleCreate,
		PermissionRoleUpdate,
		PermissionRoleDelete,
	}
	for _, name := range names {
		if _, _, err := model.FirstOrCreate[Permission](ctx, db.Values{
			"name":       name,
			"guard_name": Guard,
		}, nil); err != nil {
			return err
		}
	}

	// Grant all six to the admin role, the port of
	// $apiAdmin->givePermissionTo($permissions).
	for _, name := range names {
		permission, err := model.Query[Permission]().
			WhereEq("name", name).
			WhereEq("guard_name", Guard).
			First(ctx)
		if err != nil {
			return err
		}
		if _, _, err := model.FirstOrCreate[RoleHasPermission](ctx, db.Values{
			"permission_id": permission.ID,
			"role_id":       admin.ID,
		}, nil); err != nil {
			return err
		}
	}

	return nil
}