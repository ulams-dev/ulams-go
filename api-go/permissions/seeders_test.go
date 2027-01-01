package permissions_test

import (
	"context"
	"slices"
	"testing"

	"go.laravel.com/model"

	"app/permissions"
	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
)

// These tests port the behaviour of PermissionTableSeeder
// (api/packages/permissions/database/seeders/PermissionTableSeeder.php):
// the admin role and the six permission_role_* permissions are created on
// the api guard and the admin role holds all six. The Go port
// (permissions.SeedPermissionTable) writes with find-or-create, so it is
// idempotent. The PHP test runs against one database; the Go port runs
// against the tenant databases, the way every permissions test does.

// permissionTableNames lists the six permissions the seeder creates, in the
// order the PHP seeder's array carries them.
var permissionTableNames = []string{
	permissions.PermissionRoleManage,
	permissions.PermissionRoleList,
	permissions.PermissionRoleRead,
	permissions.PermissionRoleCreate,
	permissions.PermissionRoleUpdate,
	permissions.PermissionRoleDelete,
}

// assertPermissionTableSeeded asserts the seeder's result on the current
// tenant: the admin role exists once on the api guard, the six permissions
// exist once each on the api guard, and the admin role holds all six.
func assertPermissionTableSeeded(t *testing.T, ctx context.Context) {
	t.Helper()

	roles, err := model.Query[permissions.Role]().
		WhereEq("name", "admin").
		WhereEq("guard_name", permissions.Guard).
		Count(ctx)
	if err != nil {
		t.Fatalf("counting the admin role: %v", err)
	}
	if roles != 1 {
		t.Errorf("the admin role count is %d; want 1", roles)
	}

	admin, err := model.Query[permissions.Role]().
		WhereEq("name", "admin").
		WhereEq("guard_name", permissions.Guard).
		First(ctx)
	if err != nil {
		t.Fatalf("reading the admin role: %v", err)
	}

	for _, name := range permissionTableNames {
		count, err := model.Query[permissions.Permission]().
			WhereEq("name", name).
			WhereEq("guard_name", permissions.Guard).
			Count(ctx)
		if err != nil {
			t.Fatalf("counting the %q permission: %v", name, err)
		}
		if count != 1 {
			t.Errorf("the %q permission count is %d; want 1", name, count)
		}
	}

	// The admin role holds all six: one role_has_permissions row per
	// permission, and no other grant.
	grants, err := model.Query[permissions.RoleHasPermission]().
		WhereEq("role_id", admin.ID).
		Count(ctx)
	if err != nil {
		t.Fatalf("counting the admin role's grants: %v", err)
	}
	if grants != len(permissionTableNames) {
		t.Errorf("the admin role holds %d grants; want %d", grants, len(permissionTableNames))
	}

	for _, name := range permissionTableNames {
		permission, err := model.Query[permissions.Permission]().
			WhereEq("name", name).
			WhereEq("guard_name", permissions.Guard).
			First(ctx)
		if err != nil {
			t.Fatalf("reading the %q permission: %v", name, err)
		}
		count, err := model.Query[permissions.RoleHasPermission]().
			WhereEq("role_id", admin.ID).
			WhereEq("permission_id", permission.ID).
			Count(ctx)
		if err != nil {
			t.Fatalf("counting the admin role's %q grant: %v", name, err)
		}
		if count != 1 {
			t.Errorf("the admin role's %q grant is missing; want 1 row", name)
		}
	}
}

// TestSeedPermissionTableCreatesTheAdminRolePermissionsAndGrants proves the
// seeder: after it runs on a provisioned tenant, the admin role exists on
// the api guard, the six permissions exist on the api guard, and the admin
// role holds all six. The other tenant's database stays empty, the seed
// lives in the tenant it ran on.
func TestSeedPermissionTableCreatesTheAdminRolePermissionsAndGrants(t *testing.T) {
	client := tests.New(t)
	a, b := tenancytest.TwoTenants(t, client)

	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		if err := permissions.SeedPermissionTable(ctx); err != nil {
			return err
		}
		assertPermissionTableSeeded(t, ctx)
		return nil
	}); err != nil {
		t.Fatalf("the seeder: %v", err)
	}

	// Tenant b's database carries none of it.
	if err := tenancy.Run(client.Context(), b, func(ctx context.Context) error {
		count, err := model.Query[permissions.Role]().
			WhereEq("name", "admin").
			Count(ctx)
		if err != nil {
			return err
		}
		if count != 0 {
			t.Errorf("the b tenant holds %d admin roles; want 0", count)
		}
		count, err = model.Query[permissions.Permission]().Count(ctx)
		if err != nil {
			return err
		}
		if count != 0 {
			t.Errorf("the b tenant holds %d permissions; want 0", count)
		}
		return nil
	}); err != nil {
		t.Fatalf("reading the b tenant: %v", err)
	}
}

// TestSeedPermissionTableIsIdempotent proves running the seeder twice
// changes nothing: every write is a find-or-create, so the second run leaves
// the same rows.
func TestSeedPermissionTableIsIdempotent(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		if err := permissions.SeedPermissionTable(ctx); err != nil {
			return err
		}

		rolesBefore, err := model.Query[permissions.Role]().Count(ctx)
		if err != nil {
			return err
		}
		permissionsBefore, err := model.Query[permissions.Permission]().Count(ctx)
		if err != nil {
			return err
		}
		grantsBefore, err := model.Query[permissions.RoleHasPermission]().Count(ctx)
		if err != nil {
			return err
		}

		if err := permissions.SeedPermissionTable(ctx); err != nil {
			return err
		}

		rolesAfter, err := model.Query[permissions.Role]().Count(ctx)
		if err != nil {
			return err
		}
		permissionsAfter, err := model.Query[permissions.Permission]().Count(ctx)
		if err != nil {
			return err
		}
		grantsAfter, err := model.Query[permissions.RoleHasPermission]().Count(ctx)
		if err != nil {
			return err
		}

		if rolesAfter != rolesBefore {
			t.Errorf("the role count went %d → %d across two runs; want it unchanged", rolesBefore, rolesAfter)
		}
		if permissionsAfter != permissionsBefore {
			t.Errorf("the permission count went %d → %d across two runs; want it unchanged", permissionsBefore, permissionsAfter)
		}
		if grantsAfter != grantsBefore {
			t.Errorf("the grant count went %d → %d across two runs; want it unchanged", grantsBefore, grantsAfter)
		}

		// The second run leaves the same rows: the admin role still holds
		// exactly the six permissions.
		assertPermissionTableSeeded(t, ctx)

		return nil
	}); err != nil {
		t.Fatalf("the idempotent seeder: %v", err)
	}
}

// TestPermissionTableSeederIsRegistered proves the seeder is registered with
// the registrar: client.Seed runs the named seeder the way db:seed does, and
// the admin role, the six permissions and the six grants land in the
// database. An unregistered name fails the test.
func TestPermissionTableSeederIsRegistered(t *testing.T) {
	client := tests.New(t)

	client.Seed("permissions:permission-table")

	ctx := client.Context()

	roles, err := model.Query[permissions.Role]().
		WhereEq("name", "admin").
		WhereEq("guard_name", permissions.Guard).
		Count(ctx)
	if err != nil {
		t.Fatalf("counting the admin role: %v", err)
	}
	if roles != 1 {
		t.Errorf("the admin role count is %d; want 1", roles)
	}

	names, err := model.Query[permissions.Permission]().
		WhereEq("guard_name", permissions.Guard).
		Pluck[string](ctx, "name")
	if err != nil {
		t.Fatalf("reading the permission names: %v", err)
	}
	slices.Sort(names)
	want := slices.Clone(permissionTableNames)
	slices.Sort(want)
	if !slices.Equal(names, want) {
		t.Errorf("the permissions on the api guard = %v, want %v", names, want)
	}

	grants, err := model.Query[permissions.RoleHasPermission]().Count(ctx)
	if err != nil {
		t.Fatalf("counting the grants: %v", err)
	}
	if grants != len(permissionTableNames) {
		t.Errorf("the role_has_permissions rows = %d, want %d", grants, len(permissionTableNames))
	}
}