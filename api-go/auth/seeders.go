package auth

import (
	"context"
	"math/rand/v2"

	laravel "go.laravel.com"
	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/core"
	"app/database/factories"
	"app/models"
	"app/permissions"
)

// The seeders port the auth package's database seeders
// (api/packages/auth/database/seeders): AuthPermissionSeeder, which seeds
// the admin, tutor and student roles with their permissions, and
// UserGroupsSeeder, the development seeder that fills a fresh tenant with
// demo users and groups.

// seeders lists the package's seeders. Register registers them with
// app.Seeders; db:seed runs the package's seeders before the application's
// own, and each seeder runs by the name it carries.
var seeders = []laravel.Seeder{
	{Name: "auth:permissions", Run: SeedAuthPermissions},
	{Name: "auth:user-groups", Run: SeedUserGroups},
}

// adminPermissions are the permissions AuthPermissionSeeder grants the admin
// role: every AuthPermissionsEnum member but user_manage, the PHP seeder's
// 27-constant list.
var adminPermissions = []Permission{
	PermissionUserCreate,
	PermissionUserDelete,
	PermissionUserGroupCreate,
	PermissionUserGroupDelete,
	PermissionUserGroupList,
	PermissionUserGroupMemberAdd,
	PermissionUserGroupMemberRemove,
	PermissionUserGroupRead,
	PermissionUserGroupUpdate,
	PermissionUserInterestUpdate,
	PermissionUserList,
	PermissionUserRead,
	PermissionUserSettingUpdate,
	PermissionUserUpdate,
	PermissionUserVerifyAccount,
	PermissionUserGroupListSelf,
	PermissionUserGroupReadSelf,
	PermissionUserInterestUpdateSelf,
	PermissionUserListOwned,
	PermissionUserReadOwned,
	PermissionUserReadSelf,
	PermissionUserSettingUpdateSelf,
	PermissionUserUpdateSelf,
	PermissionUserDeleteSelf,
	PermissionUserImpersonate,
	PermissionTokenManage,
	PermissionPlatformAdmin,
}

// tutorPermissions are the permissions AuthPermissionSeeder grants the tutor
// role: the nine self-and-owned permissions.
var tutorPermissions = []Permission{
	PermissionUserGroupListSelf,
	PermissionUserGroupReadSelf,
	PermissionUserInterestUpdateSelf,
	PermissionUserListOwned,
	PermissionUserReadOwned,
	PermissionUserReadSelf,
	PermissionUserSettingUpdateSelf,
	PermissionUserUpdateSelf,
	PermissionUserDeleteSelf,
}

// studentPermissions are the permissions AuthPermissionSeeder grants the
// student role: the seven self permissions.
var studentPermissions = []Permission{
	PermissionUserGroupListSelf,
	PermissionUserGroupReadSelf,
	PermissionUserInterestUpdateSelf,
	PermissionUserReadSelf,
	PermissionUserSettingUpdateSelf,
	PermissionUserUpdateSelf,
	PermissionUserDeleteSelf,
}

// SeedAuthPermissions is the Go port of AuthPermissionSeeder
// (api/packages/auth/database/seeders/AuthPermissionSeeder.php): it
// find-or-creates the admin, tutor and student roles and every
// AuthPermissionsEnum permission on the api guard, then grants the admin the
// 27 management permissions, the tutor the 9 self-and-owned permissions and
// the student the 7 self permissions, the way Spatie's Role::findOrCreate,
// Permission::findOrCreate and givePermissionTo do. Every write is a
// find-or-create, so running the seeder twice changes nothing.
func SeedAuthPermissions(ctx context.Context) error {
	// Every permission the enum declares, so permissions:sync and the
	// grants below find their rows.
	for _, name := range AuthPermissions {
		if _, err := core.CreatePermissionWithName(ctx, name); err != nil {
			return err
		}
	}

	grants := []struct {
		role        string
		permissions []Permission
	}{
		{string(core.UserRoleAdmin), adminPermissions},
		{string(core.UserRoleTutor), tutorPermissions},
		{string(core.UserRoleStudent), studentPermissions},
	}

	for _, grant := range grants {
		role, _, err := model.FirstOrCreate[permissions.Role](ctx, db.Values{
			"name":       grant.role,
			"guard_name": permissions.Guard,
		}, nil)
		if err != nil {
			return err
		}

		if err := grantRolePermissions(ctx, role.ID, grant.permissions); err != nil {
			return err
		}
	}

	return nil
}

// grantRolePermissions gives the role the permissions, the Go port of
// Spatie's givePermissionTo: the role_has_permissions rows are attached
// find-or-create, so the grant is idempotent and never removes a permission
// another seeder granted.
func grantRolePermissions(ctx context.Context, roleID int64, names []Permission) error {
	for _, name := range names {
		permission, err := core.CreatePermissionWithName(ctx, string(name))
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

// SeedUserGroups is the Go port of UserGroupsSeeder
// (api/packages/auth/database/seeders/UserGroupsSeeder.php), the development
// seeder: it creates 15 users and 5 groups and attaches 5 random users to
// each group, the way the PHP factory run does. The PHP seeder runs against
// the factories; the Go port uses the same user factory and creates the
// groups directly (the Group model carries no factory yet).
func SeedUserGroups(ctx context.Context) error {
	users := make([]models.User, 0, 15)
	for i := 0; i < 15; i++ {
		user, err := factories.User.Create(ctx, func(*models.User) {})
		if err != nil {
			return err
		}

		users = append(users, user)
	}

	for i := 0; i < 5; i++ {
		group := Group{
			Name:         maskWord(),
			Registerable: rand.IntN(2) == 0,
		}
		if err := model.Create(ctx, &group); err != nil {
			return err
		}

		// The PHP picks 5 random users per group; the port shuffles the
		// user ids and takes the first five.
		order := rand.Perm(len(users))
		for _, idx := range order[:5] {
			if err := model.Create(ctx, &GroupUser{
				ID:      users[idx].ID,
				GroupID: group.ID,
			}); err != nil {
				return err
			}
		}
	}

	return nil
}