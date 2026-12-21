package core

import (
	"context"

	laravel "go.laravel.com"
	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/permissions"
)

// The permission names the RoleTableSeeder creates on the api guard.
const (
	PermissionAccessDashboard = "access dashboard"
	PermissionUserManage      = "user manage"
)

// seeders lists the package's seeders. Register registers them with
// app.Seeders; db:seed runs the package's seeders before the application's
// own, and each seeder runs by the name it carries.
var seeders = []laravel.Seeder{
	{Name: "core:roles", Run: SeedRoles},
}

// SeedRoles is the Go port of RoleTableSeeder
// (api/packages/core/src/Seeders/RoleTableSeeder.php): it find-or-creates
// the permissions "access dashboard" and "user manage" and the roles
// student, tutor and admin on the api guard, then grants "access dashboard"
// to tutor and both permissions to admin; student gets none. Every write is
// a find-or-create, so running the seeder twice changes nothing.
//
// The PHP seeder also forgets the Spatie permission cache; the permissions
// package invalidates its per-user cache on assignment, and the seeder runs
// against a database whose cache is empty, so the port skips it.
func SeedRoles(ctx context.Context) error {
	// The PHP seeder creates the union of the instructor and admin
	// permissions first; the find-or-create keeps it idempotent.
	for _, name := range []string{PermissionAccessDashboard, PermissionUserManage} {
		if _, err := CreatePermissionWithName(ctx, name); err != nil {
			return err
		}
	}

	// student: no permissions.
	if _, _, err := model.FirstOrCreate[permissions.Role](ctx, db.Values{
		"name":       string(UserRoleStudent),
		"guard_name": permissions.Guard,
	}, nil); err != nil {
		return err
	}

	// tutor: access dashboard.
	tutor, _, err := model.FirstOrCreate[permissions.Role](ctx, db.Values{
		"name":       string(UserRoleTutor),
		"guard_name": permissions.Guard,
	}, nil)
	if err != nil {
		return err
	}
	if err := grantPermissions(ctx, tutor.ID, []string{PermissionAccessDashboard}); err != nil {
		return err
	}

	// admin: both permissions.
	admin, _, err := model.FirstOrCreate[permissions.Role](ctx, db.Values{
		"name":       string(UserRoleAdmin),
		"guard_name": permissions.Guard,
	}, nil)
	if err != nil {
		return err
	}

	return grantPermissions(ctx, admin.ID, []string{PermissionAccessDashboard, PermissionUserManage})
}

// CreatePermissionWithName is the Go port of
// RoleTableSeeder::createPermissionWithName: it find-or-creates the
// permission named name on the api guard and answers it.
func CreatePermissionWithName(ctx context.Context, name string) (permissions.Permission, error) {
	permission, _, err := model.FirstOrCreate[permissions.Permission](ctx, db.Values{
		"name":       name,
		"guard_name": permissions.Guard,
	}, nil)

	return permission, err
}

// grantPermissions gives role the permissions named, the Go port of
// Spatie's givePermissionTo: the role_has_permissions rows are attached
// find-or-create, so the grant is idempotent and never removes a permission
// another seeder granted.
func grantPermissions(ctx context.Context, roleID int64, names []string) error {
	for _, name := range names {
		permission, err := CreatePermissionWithName(ctx, name)
		if err != nil {
			return err
		}
		if _, _, err := model.FirstOrCreate[permissions.RoleHasPermission](ctx, db.Values{
			"permission_id": permission.ID,
			"role_id":       roleID,
		}, nil); err != nil {
			return err
		}
	}

	return nil
}