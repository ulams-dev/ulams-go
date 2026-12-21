package permissions

import (
	"context"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/models"
)

// Assign gives user each role, creating a role that does not exist yet, the
// way the PHP PermissionsService creates roles with Role::findOrCreate before
// assigning them. Roles the user already holds are left alone.
func Assign(ctx context.Context, user *models.User, roles ...string) error {
	return db.Transaction(ctx, func(ctx context.Context) error {
		for _, name := range roles {
			role, err := findOrCreateRole(ctx, name)
			if err != nil {
				return err
			}
			if err := attachRole(ctx, user.ID, role.ID); err != nil {
				return err
			}
		}

		invalidate(ctx, user.ID)

		return nil
	})
}

// Remove takes each role away from user. A role that does not exist removes
// nothing and is not an error, so removing is idempotent; Spatie's removeRole
// throws RoleDoesNotExist instead (see port/packages/permissions/deviations.md).
func Remove(ctx context.Context, user *models.User, roles ...string) error {
	return db.Transaction(ctx, func(ctx context.Context) error {
		for _, name := range roles {
			roleIDs, err := model.Query[Role]().
				WhereEq("name", name).
				WhereEq("guard_name", Guard).
				Pluck[int64](ctx, "id")
			if err != nil {
				return err
			}
			if len(roleIDs) == 0 {
				continue
			}
			if _, err := model.Query[ModelHasRole]().
				WhereEq("model_type", ModelType).
				WhereEq("model_id", user.ID).
				WhereIn("role_id", roleIDs).
				Delete(ctx); err != nil {
				return err
			}
		}

		invalidate(ctx, user.ID)

		return nil
	})
}

// SyncRoles replaces the user's roles with the given ones: the roles the user
// does not get are detached, the ones the user gets are attached, and a role
// that does not exist yet is created, the way Spatie's syncRoles does. The
// target roles are resolved before anything is detached, so a bad name fails
// the whole sync without leaving the user role-less.
func SyncRoles(ctx context.Context, user *models.User, roles ...string) error {
	return db.Transaction(ctx, func(ctx context.Context) error {
		targets := make([]int64, 0, len(roles))
		for _, name := range roles {
			role, err := findOrCreateRole(ctx, name)
			if err != nil {
				return err
			}
			targets = append(targets, role.ID)
		}

		// An empty target list matches every row, so syncing a user down to
		// no roles detaches them all.
		if _, err := model.Query[ModelHasRole]().
			WhereEq("model_type", ModelType).
			WhereEq("model_id", user.ID).
			WhereNotIn("role_id", targets).
			Delete(ctx); err != nil {
			return err
		}

		for _, roleID := range targets {
			if err := attachRole(ctx, user.ID, roleID); err != nil {
				return err
			}
		}

		invalidate(ctx, user.ID)

		return nil
	})
}

// GivePermission grants user each permission directly, creating a permission
// that does not exist yet, the way the PHP seeders use
// Permission::findOrCreate. This is the model_has_permissions grant; a
// permission a role carries reaches the user through the role.
func GivePermission(ctx context.Context, user *models.User, permissions ...string) error {
	return db.Transaction(ctx, func(ctx context.Context) error {
		for _, name := range permissions {
			permission, err := findOrCreatePermission(ctx, name)
			if err != nil {
				return err
			}
			if err := attachPermission(ctx, user.ID, permission.ID); err != nil {
				return err
			}
		}

		invalidate(ctx, user.ID)

		return nil
	})
}

// findOrCreateRole returns the role named name on the Guard, inserting it when
// it does not exist, the way Spatie's Role::findOrCreate does.
func findOrCreateRole(ctx context.Context, name string) (Role, error) {
	role, _, err := model.FirstOrCreate[Role](ctx, db.Values{
		"name":       name,
		"guard_name": Guard,
	}, nil)

	return role, err
}

// findOrCreatePermission returns the permission named name on the Guard,
// inserting it when it does not exist.
func findOrCreatePermission(ctx context.Context, name string) (Permission, error) {
	permission, _, err := model.FirstOrCreate[Permission](ctx, db.Values{
		"name":       name,
		"guard_name": Guard,
	}, nil)

	return permission, err
}

// attachRole links user to role unless the link exists.
func attachRole(ctx context.Context, userID, roleID int64) error {
	_, _, err := model.FirstOrCreate[ModelHasRole](ctx, db.Values{
		"role_id":    roleID,
		"model_type": ModelType,
		"model_id":   userID,
	}, nil)

	return err
}

// attachPermission links user to permission unless the link exists.
func attachPermission(ctx context.Context, userID, permissionID int64) error {
	_, _, err := model.FirstOrCreate[ModelHasPermission](ctx, db.Values{
		"permission_id": permissionID,
		"model_type":    ModelType,
		"model_id":      userID,
	}, nil)

	return err
}