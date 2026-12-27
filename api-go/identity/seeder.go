package identity

import (
	"context"

	laravel "go.laravel.com"
	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/permissions"
)

// seeders lists the package's seeders. Register registers them with
// app.Seeders; db:seed runs the package's seeders before the application's
// own, and each seeder runs by the name it carries.
var seeders = []laravel.Seeder{
	{Name: "identity:permissions", Run: SeedPermissions},
}

// SeedPermissions is the Go port of IdentityPermissionSeeder
// (api/packages/identity/database/seeders/IdentityPermissionSeeder.php): it
// find-or-creates the admin role and the three identity permissions on the
// api guard, then grants all three permissions to the admin role, the way
// Spatie's Role::findOrCreate, Permission::findOrCreate and givePermissionTo
// do. Every write is a find-or-create, so running the seeder twice changes
// nothing.
func SeedPermissions(ctx context.Context) error {
	role, _, err := model.FirstOrCreate[permissions.Role](ctx, db.Values{
		"name":       "admin",
		"guard_name": permissions.Guard,
	}, nil)
	if err != nil {
		return err
	}

	perms := make([]permissions.Permission, 0, 3)
	for _, name := range AdminPermissions() {
		permission, _, err := model.FirstOrCreate[permissions.Permission](ctx, db.Values{
			"name":       name,
			"guard_name": permissions.Guard,
		}, nil)
		if err != nil {
			return err
		}
		perms = append(perms, permission)
	}

	// givePermissionTo syncs the role_has_permissions rows; the
	// find-or-create keeps the grant idempotent.
	for _, permission := range perms {
		if _, _, err := model.FirstOrCreate[permissions.RoleHasPermission](ctx, db.Values{
			"permission_id": permission.ID,
			"role_id":       role.ID,
		}, nil); err != nil {
			return err
		}
	}

	return nil
}
