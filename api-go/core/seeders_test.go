package core_test

import (
	"context"
	"testing"

	"go.laravel.com/model"

	"app/core"
	"app/models"
	"app/permissions"
	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
)

// These tests port api/packages/core/tests/Features/RoleTableSeederTest.php.
// The PHP seeder creates the permissions and roles on the api guard; the Go
// port (core.SeedRoles) does the same with find-or-create writes, so it is
// idempotent. The PHP test runs against one database; the Go port runs
// against the tenant databases, the way every permissions test does, and
// proves the seed is isolated per tenant.

// countPermissions answers how many permissions named name the api guard
// carries.
func countPermissions(ctx context.Context, name string) (int, error) {
	return model.Query[permissions.Permission]().
		WhereEq("name", name).
		WhereEq("guard_name", permissions.Guard).
		Count(ctx)
}

// countRoles answers how many roles named name the api guard carries.
func countRoles(ctx context.Context, name string) (int, error) {
	return model.Query[permissions.Role]().
		WhereEq("name", name).
		WhereEq("guard_name", permissions.Guard).
		Count(ctx)
}

// TestCreatePermissionWithName ports testCreatePermissionWithName:
// RoleTableSeeder::createPermissionWithName find-or-creates the permission
// and the row it answers is the row the database holds.
func TestCreatePermissionWithName(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		permission, err := core.CreatePermissionWithName(ctx, "testPermissionForTest")
		if err != nil {
			return err
		}
		if permission.Name != "testPermissionForTest" {
			t.Errorf("the permission's name is %q; want testPermissionForTest", permission.Name)
		}
		if permission.GuardName != permissions.Guard {
			t.Errorf("the permission's guard is %q; want %q", permission.GuardName, permissions.Guard)
		}

		// The row the database holds is the row the seeder answers.
		fromDB, err := model.Find[permissions.Permission](ctx, permission.ID)
		if err != nil {
			return err
		}
		if fromDB.Name != "testPermissionForTest" {
			t.Errorf("the stored permission's name is %q; want testPermissionForTest", fromDB.Name)
		}

		// Calling it again answers the same row, the find-or-create.
		again, err := core.CreatePermissionWithName(ctx, "testPermissionForTest")
		if err != nil {
			return err
		}
		if again.ID != permission.ID {
			t.Errorf("the second call answered permission %d; want %d", again.ID, permission.ID)
		}

		return nil
	}); err != nil {
		t.Fatalf("createPermissionWithName: %v", err)
	}
}

// TestRunSeeder ports testRunSeeder: after the seeder runs, the
// "access dashboard" permission exists once on the api guard, and the three
// roles and the grants the PHP seeder creates are all present.
func TestRunSeeder(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		// Start from no "access dashboard" permission, the way the PHP
		// test deletes it before seeding.
		if _, err := model.Query[permissions.Permission]().
			WhereEq("name", core.PermissionAccessDashboard).
			Delete(ctx); err != nil {
			return err
		}
		count, err := countPermissions(ctx, core.PermissionAccessDashboard)
		if err != nil {
			return err
		}
		if count != 0 {
			t.Fatalf("the access dashboard permission count is %d before seeding; want 0", count)
		}

		if err := core.SeedRoles(ctx); err != nil {
			return err
		}

		// The permission the PHP test counts exists once.
		count, err = countPermissions(ctx, core.PermissionAccessDashboard)
		if err != nil {
			return err
		}
		if count != 1 {
			t.Errorf("the access dashboard permission count is %d after seeding; want 1", count)
		}

		// Both permissions and all three roles exist.
		for _, name := range []string{core.PermissionAccessDashboard, core.PermissionUserManage} {
			count, err = countPermissions(ctx, name)
			if err != nil {
				return err
			}
			if count != 1 {
				t.Errorf("the %q permission count is %d; want 1", name, count)
			}
		}
		for _, role := range []string{string(core.UserRoleStudent), string(core.UserRoleTutor), string(core.UserRoleAdmin)} {
			count, err = countRoles(ctx, role)
			if err != nil {
				return err
			}
			if count != 1 {
				t.Errorf("the %q role count is %d; want 1", role, count)
			}
		}

		// The grants: tutor carries access dashboard, admin carries both,
		// student carries none.
		tutor, err := model.Query[permissions.Role]().WhereEq("name", string(core.UserRoleTutor)).First(ctx)
		if err != nil {
			return err
		}
		admin, err := model.Query[permissions.Role]().WhereEq("name", string(core.UserRoleAdmin)).First(ctx)
		if err != nil {
			return err
		}
		student, err := model.Query[permissions.Role]().WhereEq("name", string(core.UserRoleStudent)).First(ctx)
		if err != nil {
			return err
		}
		dashboard, err := model.Query[permissions.Permission]().WhereEq("name", core.PermissionAccessDashboard).First(ctx)
		if err != nil {
			return err
		}
		userManage, err := model.Query[permissions.Permission]().WhereEq("name", core.PermissionUserManage).First(ctx)
		if err != nil {
			return err
		}

		assertGrant := func(roleID, permissionID int64, want bool, label string) error {
			count, err := model.Query[permissions.RoleHasPermission]().
				WhereEq("role_id", roleID).
				WhereEq("permission_id", permissionID).
				Count(ctx)
			if err != nil {
				return err
			}
			if want && count != 1 {
				t.Errorf("%s: the grant is missing; want 1 row", label)
			}
			if !want && count != 0 {
				t.Errorf("%s: the grant is present; want 0 rows", label)
			}
			return nil
		}

		if err := assertGrant(tutor.ID, dashboard.ID, true, "tutor/access dashboard"); err != nil {
			return err
		}
		if err := assertGrant(admin.ID, dashboard.ID, true, "admin/access dashboard"); err != nil {
			return err
		}
		if err := assertGrant(admin.ID, userManage.ID, true, "admin/user manage"); err != nil {
			return err
		}
		if err := assertGrant(student.ID, dashboard.ID, false, "student/access dashboard"); err != nil {
			return err
		}

		// Three grants in total: tutor's one and admin's two.
		count, err = model.Query[permissions.RoleHasPermission]().Count(ctx)
		if err != nil {
			return err
		}
		if count != 3 {
			t.Errorf("the role_has_permissions table holds %d rows; want 3", count)
		}

		return nil
	}); err != nil {
		t.Fatalf("the seeder: %v", err)
	}
}

// TestSeedRolesIsIdempotent proves running the seeder twice changes nothing:
// every write is a find-or-create, so the second run leaves the same rows.
func TestSeedRolesIsIdempotent(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		if err := core.SeedRoles(ctx); err != nil {
			return err
		}

		permissionsBefore, err := model.Query[permissions.Permission]().Count(ctx)
		if err != nil {
			return err
		}
		rolesBefore, err := model.Query[permissions.Role]().Count(ctx)
		if err != nil {
			return err
		}
		grantsBefore, err := model.Query[permissions.RoleHasPermission]().Count(ctx)
		if err != nil {
			return err
		}

		if err := core.SeedRoles(ctx); err != nil {
			return err
		}

		permissionsAfter, err := model.Query[permissions.Permission]().Count(ctx)
		if err != nil {
			return err
		}
		rolesAfter, err := model.Query[permissions.Role]().Count(ctx)
		if err != nil {
			return err
		}
		grantsAfter, err := model.Query[permissions.RoleHasPermission]().Count(ctx)
		if err != nil {
			return err
		}

		if permissionsAfter != permissionsBefore {
			t.Errorf("the permission count went %d → %d across two runs; want it unchanged", permissionsBefore, permissionsAfter)
		}
		if rolesAfter != rolesBefore {
			t.Errorf("the role count went %d → %d across two runs; want it unchanged", rolesBefore, rolesAfter)
		}
		if grantsAfter != grantsBefore {
			t.Errorf("the grant count went %d → %d across two runs; want it unchanged", grantsBefore, grantsAfter)
		}

		return nil
	}); err != nil {
		t.Fatalf("the idempotent seeder: %v", err)
	}
}

// TestSeedRolesIsIsolatedPerTenant proves the seeded roles live in each
// tenant's own database and a role assignment in one tenant does not reach
// the other: the user of tenant a holds the admin role, and the user of
// tenant b — same name and email, a different database — holds none.
func TestSeedRolesIsIsolatedPerTenant(t *testing.T) {
	client := tests.New(t)
	a, b := tenancytest.TwoTenants(t, client)

	// Seed both tenants.
	for _, tenant := range []tenancy.Tenant{a, b} {
		if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
			return core.SeedRoles(ctx)
		}); err != nil {
			t.Fatalf("seeding the %s tenant: %v", tenant.Slug, err)
		}
	}

	// The user of tenant a holds the admin role.
	var userA models.User
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		userA = models.User{Name: "Shared", Email: ptr("shared@a.test")}
		if err := model.Create(ctx, &userA); err != nil {
			return err
		}
		return permissions.Assign(ctx, &userA, string(core.UserRoleAdmin))
	}); err != nil {
		t.Fatalf("assigning the admin role on the a tenant: %v", err)
	}

	var hasRole bool
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		hasRole, err = permissions.HasRole(ctx, &userA, string(core.UserRoleAdmin))
		return err
	}); err != nil {
		t.Fatalf("checking the a tenant's role: %v", err)
	}
	if !hasRole {
		t.Error("the a tenant's user holds the admin role, but HasRole says no")
	}

	// The user of tenant b, same name and email, holds no role: the
	// assignment in tenant a did not reach tenant b's database.
	var userB models.User
	if err := tenancy.Run(client.Context(), b, func(ctx context.Context) error {
		userB = models.User{Name: "Shared", Email: ptr("shared@a.test")}
		return model.Create(ctx, &userB)
	}); err != nil {
		t.Fatalf("creating the b tenant's user: %v", err)
	}

	if err := tenancy.Run(client.Context(), b, func(ctx context.Context) error {
		var err error
		hasRole, err = permissions.HasRole(ctx, &userB, string(core.UserRoleAdmin))
		return err
	}); err != nil {
		t.Fatalf("checking the b tenant's role: %v", err)
	}
	if hasRole {
		t.Error("the b tenant's user holds the admin role; the a tenant's assignment leaked")
	}
}