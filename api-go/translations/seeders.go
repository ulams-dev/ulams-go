package translations

import (
	"context"

	laravel "go.laravel.com"
	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/permissions"
)

// The seeder ports the PHP package's database seeder
// (TranslationsPermissionSeeder).

// seeders lists the package's seeders. Register registers them with
// app.Seeders; db:seed runs the package's seeders before the application's
// own, and each seeder runs by the name it carries.
var seeders = []laravel.Seeder{
	{Name: "translations:permissions", Run: SeedPermissions},
}

// SeedPermissions is the Go port of TranslationsPermissionSeeder
// (api/packages/translations/database/seeders/TranslationsPermissionSeeder.php):
// it find-or-creates the six translations permissions and the admin and tutor
// roles on the api guard, then grants all six permissions to admin and
// translation_list_readonly to tutor, the way Spatie's
// Permission::findOrCreate, Role::findOrCreate and givePermissionTo do. Every
// write is a find-or-create, so running the seeder twice changes nothing.
func SeedPermissions(ctx context.Context) error {
	perms := make([]permissions.Permission, 0, len(allPermissions))
	for _, name := range allPermissions {
		permission, _, err := model.FirstOrCreate[permissions.Permission](ctx, db.Values{
			"name":       name,
			"guard_name": permissions.Guard,
		}, nil)
		if err != nil {
			return err
		}
		perms = append(perms, permission)
	}

	// admin holds all six permissions.
	admin, _, err := model.FirstOrCreate[permissions.Role](ctx, db.Values{
		"name":       "admin",
		"guard_name": permissions.Guard,
	}, nil)
	if err != nil {
		return err
	}

	// givePermissionTo syncs the role_has_permissions rows; the
	// find-or-create keeps the grant idempotent.
	for _, permission := range perms {
		if _, _, err := model.FirstOrCreate[permissions.RoleHasPermission](ctx, db.Values{
			"permission_id": permission.ID,
			"role_id":       admin.ID,
		}, nil); err != nil {
			return err
		}
	}

	// tutor holds translation_list_readonly only.
	tutor, _, err := model.FirstOrCreate[permissions.Role](ctx, db.Values{
		"name":       "tutor",
		"guard_name": permissions.Guard,
	}, nil)
	if err != nil {
		return err
	}

	readonly, _, err := model.FirstOrCreate[permissions.Permission](ctx, db.Values{
		"name":       PermissionListReadonly,
		"guard_name": permissions.Guard,
	}, nil)
	if err != nil {
		return err
	}

	if _, _, err := model.FirstOrCreate[permissions.RoleHasPermission](ctx, db.Values{
		"permission_id": readonly.ID,
		"role_id":       tutor.ID,
	}, nil); err != nil {
		return err
	}

	return nil
}
