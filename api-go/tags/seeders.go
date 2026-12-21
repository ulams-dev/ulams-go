package tags

import (
	"context"

	laravel "go.laravel.com"
	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/permissions"
)

// The seeders port the PHP package's database seeders. The permission
// seeder (TagsPermissionSeeder) is ported; the demo-data seeder
// (TagsSeeder) is deferred until the courses package exists, because it
// creates a Course the tags package cannot reach without importing the
// courses package (see port/packages/tags/deviations.md).

// seeders lists the package's seeders. Register registers them with
// app.Seeders; db:seed runs the package's seeders before the application's
// own, and each seeder runs by the name it carries.
var seeders = []laravel.Seeder{
	{Name: "tags:permissions", Run: SeedPermissions},
}

// SeedPermissions is the Go port of TagsPermissionSeeder
// (api/packages/tags/database/seeders/TagsPermissionSeeder.php): it
// find-or-creates the admin and tutor roles and the four tags permissions
// on the api guard, then grants all four permissions to both roles, the way
// Spatie's Role::findOrCreate, Permission::findOrCreate and givePermissionTo
// do. The student role gets none of them. Every write is a find-or-create,
// so running the seeder twice changes nothing.
func SeedPermissions(ctx context.Context) error {
	roles := make([]permissions.Role, 0, 2)
	for _, name := range []string{"admin", "tutor"} {
		role, _, err := model.FirstOrCreate[permissions.Role](ctx, db.Values{
			"name":       name,
			"guard_name": permissions.Guard,
		}, nil)
		if err != nil {
			return err
		}
		roles = append(roles, role)
	}

	perms := make([]permissions.Permission, 0, 4)
	for _, name := range []string{PermissionCreate, PermissionList, PermissionUpdate, PermissionDelete} {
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
	for _, role := range roles {
		for _, permission := range perms {
			if _, _, err := model.FirstOrCreate[permissions.RoleHasPermission](ctx, db.Values{
				"permission_id": permission.ID,
				"role_id":       role.ID,
			}, nil); err != nil {
				return err
			}
		}
	}

	return nil
}