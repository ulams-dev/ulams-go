package files

import (
	"context"

	laravel "go.laravel.com"
	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/permissions"
)

// The five permission names the PHP PermissionTableSeeder
// (api/packages/files/database/seeders/PermissionTableSeeder.php) creates
// on the api guard, from Ulams\Files\Enums\FilePermissionsEnum.
const (
	PermissionFileList     = "file_list"
	PermissionFileListSelf = "file_list_self"
	PermissionFileCreate   = "file_create"
	PermissionFileDelete   = "file_delete"
	PermissionFileUpdate   = "file_update"
)

// filePermissions lists the five permissions the seeder creates and grants,
// in the order the PHP seeder's $permissions array carries them.
var filePermissions = []string{
	PermissionFileList,
	PermissionFileListSelf,
	PermissionFileDelete,
	PermissionFileUpdate,
	PermissionFileCreate,
}

// seeders lists the package's seeders. Register registers them with
// app.Seeders; db:seed runs the package's seeders before the application's
// own, and each seeder runs by the name it carries.
var seeders = []laravel.Seeder{
	{Name: "files:permissions", Run: SeedFilePermissions},
}

// SeedFilePermissions is the Go port of the files package's
// PermissionTableSeeder: it find-or-creates the admin and tutor roles and
// the five file_* permissions on the api guard, then grants all five to
// both roles. Every write is a find-or-create, so running the seeder twice
// changes nothing.
//
// The PHP seeder also forgets the Spatie permission cache
// (PermissionRegistrar::forgetCachedPermissions); the permissions package
// invalidates its per-user cache on assignment, and the seeder runs against
// a database whose cache is empty, so the port skips it (the same note
// api-go/core/seeders.go and api-go/permissions/seeders.go carry).
//
// The PHP DatabaseSeeder only calls PermissionTableSeeder; the Go port
// registers the seeder directly, with no wrapper.
func SeedFilePermissions(ctx context.Context) error {
	// The admin and tutor roles on the api guard, the port of
	// Role::findOrCreate('admin'|'tutor', 'api'). The core package's
	// SeedRoles creates the same roles; the find-or-create keeps the two
	// seeders idempotent against each other.
	admin, _, err := model.FirstOrCreate[permissions.Role](ctx, db.Values{
		"name":       "admin",
		"guard_name": permissions.Guard,
	}, nil)
	if err != nil {
		return err
	}

	tutor, _, err := model.FirstOrCreate[permissions.Role](ctx, db.Values{
		"name":       "tutor",
		"guard_name": permissions.Guard,
	}, nil)
	if err != nil {
		return err
	}

	// The five permissions, find-or-created the way the PHP seeder's
	// Permission::findOrCreate loop does.
	for _, name := range filePermissions {
		if _, _, err := model.FirstOrCreate[permissions.Permission](ctx, db.Values{
			"name":       name,
			"guard_name": permissions.Guard,
		}, nil); err != nil {
			return err
		}
	}

	// Grant all five to both roles, the port of
	// $admin->givePermissionTo($permissions) and
	// $tutor->givePermissionTo($permissions): the role_has_permissions
	// rows are attached find-or-create, so the grant is idempotent and
	// never removes a permission another seeder granted.
	for _, roleID := range []int64{admin.ID, tutor.ID} {
		for _, name := range filePermissions {
			permission, err := model.Query[permissions.Permission]().
				WhereEq("name", name).
				WhereEq("guard_name", permissions.Guard).
				First(ctx)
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
	}

	return nil
}
