package bookmarksnotes

import (
	"context"

	laravel "go.laravel.com"
	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/permissions"
)

// The seeder ports the PHP package's database seeder
// (BookmarkPermissionSeeder). The package has no other seeder.

// seeders lists the package's seeders. Register registers them with
// app.Seeders; db:seed runs the package's seeders before the application's
// own, and each seeder runs by the name it carries.
var seeders = []laravel.Seeder{
	{Name: "bookmarksnotes:permissions", Run: SeedPermissions},
}

// adminPermissions and studentPermissions are the two grant groups the PHP
// seeder's BookmarkPermissionEnum carries (adminPermissions() and
// studentPermissions()): the four admin permissions and the four learner
// permissions with the -own suffix.
var (
	adminPermissions   = []string{PermissionCreate, PermissionUpdate, PermissionDelete, PermissionList}
	studentPermissions = []string{PermissionCreateOwn, PermissionUpdateOwn, PermissionDeleteOwn, PermissionListOwn}
)

// SeedPermissions is the Go port of BookmarkPermissionSeeder
// (api/packages/bookmarks_notes/database/seeders/BookmarkPermissionSeeder.php):
// it find-or-creates the admin and student roles and the eight bookmarks
// permissions on the api guard, then grants the four admin permissions to the
// admin role and the four -own permissions to the student role, the way
// Spatie's Role::findOrCreate, Permission::findOrCreate and givePermissionTo
// do. Every write is a find-or-create, so running the seeder twice changes
// nothing.
func SeedPermissions(ctx context.Context) error {
	roles := make(map[string]permissions.Role, 2)
	for _, name := range []string{"admin", "student"} {
		role, _, err := model.FirstOrCreate[permissions.Role](ctx, db.Values{
			"name":       name,
			"guard_name": permissions.Guard,
		}, nil)
		if err != nil {
			return err
		}
		roles[name] = role
	}

	perms := make(map[string]permissions.Permission, 8)
	for _, name := range append(append([]string{}, adminPermissions...), studentPermissions...) {
		permission, _, err := model.FirstOrCreate[permissions.Permission](ctx, db.Values{
			"name":       name,
			"guard_name": permissions.Guard,
		}, nil)
		if err != nil {
			return err
		}
		perms[name] = permission
	}

	// givePermissionTo syncs the role_has_permissions rows; the
	// find-or-create keeps the grant idempotent.
	for _, group := range []struct {
		role        string
		permissions []string
	}{
		{"admin", adminPermissions},
		{"student", studentPermissions},
	} {
		role := roles[group.role]
		for _, name := range group.permissions {
			permission := perms[name]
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