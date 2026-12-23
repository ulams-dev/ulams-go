package settings

import (
	"context"

	laravel "go.laravel.com"
	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/core"
	"app/permissions"
)

// The seeders port the settings package's database seeders:
// DatabaseSeeder (api/packages/settings/database/seeders/DatabaseSeeder.php),
// which seeds the eight sample settings, and PermissionTableSeeder
// (api/packages/settings/database/seeders/PermissionTableSeeder.php), which
// declares the nine settings permissions and grants them to the admin and
// tutor roles. Every write is a find-or-create, so running a seeder twice
// changes nothing.

// seeders lists the package's seeders. Register registers them with
// app.Seeders; db:seed runs the package's seeders before the application's
// own, and each seeder runs by the name it carries.
var seeders = []laravel.Seeder{
	{Name: "settings:database", Run: SeedDatabase},
	{Name: "settings:permissions", Run: SeedPermissions},
}

// SeedDatabase is the Go port of DatabaseSeeder: it find-or-creates the
// eight sample settings the PHP seeder seeds — the default and enum
// currencies, the app name and env config settings, the Stripe publishable
// key, the cookie consent markdown text and the tutor avatar image and
// file. Each firstOrCreate matches on the whole attribute set the PHP seeder
// passes, so a setting the tenant already changed is left alone.
func SeedDatabase(ctx context.Context) error {
	setting := func(group, key, value string, public, enumerable bool, typ SettingType) error {
		_, _, err := model.FirstOrCreate[Setting](ctx, db.Values{
			"group":      group,
			"key":        key,
			"value":      value,
			"public":     public,
			"enumerable": enumerable,
			"type":       typ,
		}, nil)

		return err
	}

	if err := setting("currencies", "default", "USD", true, true, SettingTypeText); err != nil {
		return err
	}
	if err := setting("currencies", "enum", `["USD","EUR"]`, true, true, SettingTypeJSON); err != nil {
		return err
	}
	if err := setting("config", "app.name", "app.name", true, true, SettingTypeConfig); err != nil {
		return err
	}
	if err := setting("config", "app.env", "app.env", true, true, SettingTypeConfig); err != nil {
		return err
	}
	if err := setting("stripe", "publishable_key", "pk_test_51Ig8icJ9tg9t712TnCR6sKY9OXwWoFGWH4ERZXoxUVIemnZR0B6Ei0MzjjeuWgOzLYKjPNbT8NbG1ku1T2pGCP4B00GnY0uusI", true, true, SettingTypeText); err != nil {
		return err
	}
	if err := setting("texts", "cookie", `
## Cookie consent
Ordered

1. Lorem ipsum dolor sit amet
2. Consectetur adipiscing elit
3. Integer molestie lorem at massa

            `, true, true, SettingTypeMarkdown); err != nil {
		return err
	}
	if err := setting("images", "tutor", "tutor_avatar.jpg", true, true, SettingTypeImage); err != nil {
		return err
	}

	return setting("files", "tutor", "tutor_avatar.jpg", true, true, SettingTypeFile)
}

// SeedPermissions is the Go port of PermissionTableSeeder: it find-or-creates
// the nine settings permissions on the api guard, then grants the eight
// permissions the PHP seeder gives admin (every one but
// settings_list_readonly) to the admin role and settings_list_readonly to the
// tutor role. The student role gets none of them. Every write is a
// find-or-create, so running the seeder twice changes nothing.
func SeedPermissions(ctx context.Context) error {
	// Declare the nine permissions on the api guard.
	for _, permission := range SettingsPermissions {
		if _, _, err := model.FirstOrCreate[permissions.Permission](ctx, db.Values{
			"name":       string(permission),
			"guard_name": permissions.Guard,
		}, nil); err != nil {
			return err
		}
	}

	// admin: every permission but settings_list_readonly.
	admin, _, err := model.FirstOrCreate[permissions.Role](ctx, db.Values{
		"name":       string(core.UserRoleAdmin),
		"guard_name": permissions.Guard,
	}, nil)
	if err != nil {
		return err
	}
	if err := grantPermissions(ctx, admin.ID, []SettingsPermission{
		PermissionSettingsManage,
		PermissionSettingsCreate,
		PermissionSettingsDelete,
		PermissionSettingsUpdate,
		PermissionSettingsRead,
		PermissionSettingsList,
		PermissionSettingsConfigList,
		PermissionSettingsConfigUpdate,
	}); err != nil {
		return err
	}

	// tutor: settings_list_readonly.
	tutor, _, err := model.FirstOrCreate[permissions.Role](ctx, db.Values{
		"name":       string(core.UserRoleTutor),
		"guard_name": permissions.Guard,
	}, nil)
	if err != nil {
		return err
	}

	return grantPermissions(ctx, tutor.ID, []SettingsPermission{
		PermissionSettingsListReadonly,
	})
}

// grantPermissions gives role the permissions named, the Go port of Spatie's
// givePermissionTo: the role_has_permissions rows are attached
// find-or-create, so the grant is idempotent and never removes a permission
// another seeder granted.
func grantPermissions(ctx context.Context, roleID int64, names []SettingsPermission) error {
	for _, name := range names {
		permission, _, err := model.FirstOrCreate[permissions.Permission](ctx, db.Values{
			"name":       string(name),
			"guard_name": permissions.Guard,
		}, nil)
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