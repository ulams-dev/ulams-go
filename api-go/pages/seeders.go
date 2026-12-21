package pages

import (
	"context"
	"fmt"

	laravel "go.laravel.com"
	"go.laravel.com/db"
	"go.laravel.com/hash"
	"go.laravel.com/model"

	"app/models"
	"app/permissions"
)

// The seeders port the PHP package's database seeders: the permission
// seeder (PermissionTableSeeder) as the pages:permissions seeder and the
// demo-data seeder (DatabaseSeeder) as the pages:demo seeder.

// seeders lists the package's seeders. Register registers them with
// app.Seeders; db:seed runs the package's seeders before the application's
// own, and each seeder runs by the name it carries.
var seeders = []laravel.Seeder{
	{Name: "pages:permissions", Run: SeedPermissions},
	{Name: "pages:demo", Run: SeedDemo},
}

// SeedPermissions is the Go port of PermissionTableSeeder
// (api/packages/pages/database/seeders/PermissionTableSeeder.php): it
// find-or-creates the admin role and the five page_* permissions on the api
// guard, then grants all five permissions to the admin role, the way Spatie's
// Role::findOrCreate, Permission::findOrCreate and givePermissionTo do. The
// admin role is the only role that receives them. Every write is a
// find-or-create, so running the seeder twice changes nothing. The Spatie
// PermissionRegistrar::forgetCachedPermissions() call has no Go counterpart:
// the permissions package manages its own cache (see
// port/packages/pages/deviations.md).
func SeedPermissions(ctx context.Context) error {
	role, _, err := model.FirstOrCreate[permissions.Role](ctx, db.Values{
		"name":       "admin",
		"guard_name": permissions.Guard,
	}, nil)
	if err != nil {
		return err
	}

	perms := make([]permissions.Permission, 0, 5)
	for _, name := range []string{PermissionList, PermissionRead, PermissionDelete, PermissionUpdate, PermissionCreate} {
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

// SeedDemo is the Go port of the pages DatabaseSeeder
// (api/packages/pages/database/seeders/DatabaseSeeder.php): it creates ten
// demo pages, each with its own author user, the way Page::factory()->count(10)
// nests a UserFactory instance for every page. The PHP factory draws faker
// catchphrases, slugs and markdown content and hashes "secret" as the user
// password; the Go port has no faker dependency, so it writes deterministic
// demo rows with the same password (see
// port/packages/pages/deviations.md). Like the PHP seeder it is not
// idempotent: every run adds ten more pages and ten more users.
func SeedDemo(ctx context.Context) error {
	for i := 1; i <= 10; i++ {
		password, err := hash.Make(ctx, "secret")
		if err != nil {
			return err
		}

		email := fmt.Sprintf("demo-author-%d@example.test", i)
		user := models.User{
			Name:     fmt.Sprintf("Demo Author %d", i),
			Email:    &email,
			Password: password,
		}
		if err := model.Create(ctx, &user); err != nil {
			return err
		}

		if _, err := InsertPage(ctx,
			fmt.Sprintf("demo-page-%d", i),
			fmt.Sprintf("Demo Page %d", i),
			fmt.Sprintf("# Demo Page %d\n\nThis page was created by the pages:demo seeder.", i),
			user.ID,
			true,
		); err != nil {
			return err
		}
	}

	return nil
}