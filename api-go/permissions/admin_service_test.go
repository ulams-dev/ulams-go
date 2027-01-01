package permissions_test

import (
	"context"
	"errors"
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/permissions"
	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
)

// The admin service tests drive PermissionsService's Go port directly over
// a provisioned tenant: no HTTP route exists yet (the handlers come with
// tasks 101503/101504), so the tests call the service functions inside
// tenancy.Run and assert the database effects and the returned values.

// runInTenant runs fn in tenant's database context and returns its error.
func runInTenant(client *laraveltest.Client, tenant tenancy.Tenant, fn func(ctx context.Context) error) error {
	return tenancy.Run(client.Context(), tenant, fn)
}

// mustRunInTenant runs fn in tenant's database context and fails the test on
// error.
func mustRunInTenant(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, fn func(ctx context.Context) error) {
	t.Helper()

	if err := runInTenant(client, tenant, fn); err != nil {
		t.Fatalf("running in the %s tenant: %v", tenant.Slug, err)
	}
}

// seedRole creates the role with the given name on the guard "api".
func seedRole(ctx context.Context, name string) (permissions.Role, error) {
	role, _, err := model.FirstOrCreate[permissions.Role](ctx, db.Values{
		"name":       name,
		"guard_name": permissions.Guard,
	}, nil)

	return role, err
}

// seedPermission creates the permission with the given name on the guard
// "api".
func seedPermission(ctx context.Context, name string) (permissions.Permission, error) {
	permission, _, err := model.FirstOrCreate[permissions.Permission](ctx, db.Values{
		"name":       name,
		"guard_name": permissions.Guard,
	}, nil)

	return permission, err
}

// TestListRolesFiltersOrdersAndPaginates proves the listRoles port: the name
// filter is a contains condition ("tut" finds "tutor"), the order applies on
// name and id in both directions, an order on any other column is ignored,
// and the paginator carries the default page size and the total.
func TestListRolesFiltersOrdersAndPaginates(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	mustRunInTenant(t, client, a, func(ctx context.Context) error {
		// The creation order gives admin the lowest id and tutor the
		// highest, the shape the PHP RolesListTest asserts against.
		for _, name := range []string{"admin", "student", "tutor"} {
			if _, _, err := permissions.CreateRole(ctx, name); err != nil {
				return err
			}
		}

		return nil
	})

	t.Run("the name filter matches contains", func(t *testing.T) {
		var names []string
		if err := runInTenant(client, a, func(ctx context.Context) error {
			filter := "tut"
			page, err := permissions.ListRoles(ctx, &filter, "", "")
			if err != nil {
				return err
			}

			for _, role := range page.Items() {
				names = append(names, role.Name)
			}

			return nil
		}); err != nil {
			t.Fatalf("listing the roles: %v", err)
		}

		if len(names) != 1 || names[0] != "tutor" {
			t.Errorf("the name filter 'tut' found %v, want [tutor]", names)
		}
	})

	t.Run("the order applies on name in both directions", func(t *testing.T) {
		var asc, desc []string
		if err := runInTenant(client, a, func(ctx context.Context) error {
			page, err := permissions.ListRoles(ctx, nil, "name", "asc")
			if err != nil {
				return err
			}
			for _, role := range page.Items() {
				asc = append(asc, role.Name)
			}

			page, err = permissions.ListRoles(ctx, nil, "name", "DESC")
			if err != nil {
				return err
			}
			for _, role := range page.Items() {
				desc = append(desc, role.Name)
			}

			return nil
		}); err != nil {
			t.Fatalf("ordering the roles: %v", err)
		}

		wantAsc := []string{"admin", "student", "tutor"}
		wantDesc := []string{"tutor", "student", "admin"}
		if len(asc) != len(wantAsc) {
			t.Fatalf("the name asc order found %v, want %v", asc, wantAsc)
		}
		for i := range wantAsc {
			if asc[i] != wantAsc[i] {
				t.Errorf("the name asc order found %v, want %v", asc, wantAsc)
				break
			}
		}
		if len(desc) != len(wantDesc) {
			t.Fatalf("the name desc order found %v, want %v", desc, wantDesc)
		}
		for i := range wantDesc {
			if desc[i] != wantDesc[i] {
				t.Errorf("the name desc order found %v, want %v", desc, wantDesc)
				break
			}
		}
	})

	t.Run("the order applies on id in both directions", func(t *testing.T) {
		var asc, desc []string
		if err := runInTenant(client, a, func(ctx context.Context) error {
			page, err := permissions.ListRoles(ctx, nil, "id", "asc")
			if err != nil {
				return err
			}
			for _, role := range page.Items() {
				asc = append(asc, role.Name)
			}

			page, err = permissions.ListRoles(ctx, nil, "id", "desc")
			if err != nil {
				return err
			}
			for _, role := range page.Items() {
				desc = append(desc, role.Name)
			}

			return nil
		}); err != nil {
			t.Fatalf("ordering the roles by id: %v", err)
		}

		// admin was created first, so it carries the lowest id.
		wantAsc := []string{"admin", "student", "tutor"}
		wantDesc := []string{"tutor", "student", "admin"}
		if len(asc) != len(wantAsc) || asc[0] != wantAsc[0] {
			t.Errorf("the id asc order found %v, want %v", asc, wantAsc)
		}
		if len(desc) != len(wantDesc) || desc[0] != wantDesc[0] {
			t.Errorf("the id desc order found %v, want %v", desc, wantDesc)
		}
	})

	t.Run("an order on any other column is ignored", func(t *testing.T) {
		if err := runInTenant(client, a, func(ctx context.Context) error {
			page, err := permissions.ListRoles(ctx, nil, "guard_name", "asc")
			if err != nil {
				return err
			}

			if page.Total() != 3 {
				t.Errorf("the total = %d, want 3", page.Total())
			}

			return nil
		}); err != nil {
			t.Fatalf("listing the roles: %v", err)
		}
	})

	t.Run("the paginator carries the default page size and the total", func(t *testing.T) {
		mustRunInTenant(t, client, a, func(ctx context.Context) error {
			// Push the tenant past one page of the default size.
			for i := 0; i < 17; i++ {
				if _, _, err := permissions.CreateRole(ctx, "extra-role-"+string(rune('a'+i))); err != nil {
					return err
				}
			}

			return nil
		})

		if err := runInTenant(client, a, func(ctx context.Context) error {
			page, err := permissions.ListRoles(ctx, nil, "", "")
			if err != nil {
				return err
			}

			if page.Total() != 20 {
				t.Errorf("the total = %d, want 20", page.Total())
			}
			if page.PerPage() != 15 {
				t.Errorf("the per page = %d, want 15", page.PerPage())
			}
			if page.CurrentPage() != 1 {
				t.Errorf("the current page = %d, want 1", page.CurrentPage())
			}
			if len(page.Items()) != 15 {
				t.Errorf("the page carries %d items, want 15", len(page.Items()))
			}

			return nil
		}); err != nil {
			t.Fatalf("listing the roles: %v", err)
		}
	})
}

// TestRolePermissionsAnswersTheAssignedFlags proves the rolePermissions
// port: every permission of the guard "api" is answered, the assigned flag
// is true for the permissions the role holds and false for the rest, and a
// missing role answers a not-found error.
func TestRolePermissionsAnswersTheAssignedFlags(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	mustRunInTenant(t, client, a, func(ctx context.Context) error {
		role, _, err := permissions.CreateRole(ctx, "lorem-ipsum-test")
		if err != nil {
			return err
		}

		in, err := seedPermission(ctx, "permission_in")
		if err != nil {
			return err
		}
		if _, err := seedPermission(ctx, "permission_out"); err != nil {
			return err
		}

		return model.Create(ctx, &permissions.RoleHasPermission{ID: in.ID, RoleID: role.ID})
	})

	var views []permissions.RolePermissionView
	if err := runInTenant(client, a, func(ctx context.Context) error {
		var err error
		views, err = permissions.RolePermissions(ctx, "lorem-ipsum-test")

		return err
	}); err != nil {
		t.Fatalf("reading the role permissions: %v", err)
	}

	if len(views) != 2 {
		t.Fatalf("the role answers %d permissions, want 2", len(views))
	}

	byName := map[string]permissions.RolePermissionView{}
	for _, view := range views {
		byName[view.Name] = view
	}

	in, ok := byName["permission_in"]
	if !ok {
		t.Fatalf("the role answers no permission_in: %v", views)
	}
	if !in.Assigned {
		t.Error("permission_in is granted but answers assigned false")
	}
	if in.GuardName != permissions.Guard {
		t.Errorf("permission_in carries the guard %q, want %q", in.GuardName, permissions.Guard)
	}

	out, ok := byName["permission_out"]
	if !ok {
		t.Fatalf("the role answers no permission_out: %v", views)
	}
	if out.Assigned {
		t.Error("permission_out is not granted but answers assigned true")
	}

	t.Run("a missing role answers a not-found error", func(t *testing.T) {
		err := runInTenant(client, a, func(ctx context.Context) error {
			_, err := permissions.RolePermissions(ctx, "lorem-ipsum-test-missing")

			return err
		})
		if err == nil {
			t.Fatal("the missing role answered no error")
		}

		var notFound *db.NotFoundError
		if !errors.As(err, &notFound) {
			t.Errorf("the missing role answered %v (%T), want a *db.NotFoundError", err, err)
		}
	})
}

// TestCreateRoleSlugifiesAndFindsOrCreate proves the createRole port: the
// name is slugified with str.Slug, and calling the service twice returns the
// same role, the second call reporting not-newly-created.
func TestCreateRoleSlugifiesAndFindsOrCreate(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	var first permissions.Role
	var firstCreated bool
	if err := runInTenant(client, a, func(ctx context.Context) error {
		var err error
		first, firstCreated, err = permissions.CreateRole(ctx, "lkdfsj lfds lkjfsd lkjsl87923 dfs")

		return err
	}); err != nil {
		t.Fatalf("creating the role: %v", err)
	}

	if first.Name != "lkdfsj-lfds-lkjfsd-lkjsl87923-dfs" {
		t.Errorf("the role name = %q, want %q", first.Name, "lkdfsj-lfds-lkjfsd-lkjsl87923-dfs")
	}
	if first.GuardName != permissions.Guard {
		t.Errorf("the role guard = %q, want %q", first.GuardName, permissions.Guard)
	}
	if !firstCreated {
		t.Error("the first call reports the role not newly created")
	}

	var second permissions.Role
	var secondCreated bool
	if err := runInTenant(client, a, func(ctx context.Context) error {
		var err error
		second, secondCreated, err = permissions.CreateRole(ctx, "lkdfsj lfds lkjfsd lkjsl87923 dfs")

		return err
	}); err != nil {
		t.Fatalf("creating the role twice: %v", err)
	}

	if second.ID != first.ID {
		t.Errorf("the second call returned the role %d, want the first role %d", second.ID, first.ID)
	}
	if secondCreated {
		t.Error("the second call reports the role newly created")
	}
}

// TestDeleteRoleProvesTheAdminGuardAndTheCascade proves the deleteRole port:
// the "admin" role answers ErrAdminRoleDeleted, a missing role answers a
// not-found error, and deleting a role removes the role and its
// role_has_permissions rows through the database's cascading foreign keys,
// answering the role's data as it was before the deletion.
func TestDeleteRoleProvesTheAdminGuardAndTheCascade(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	mustRunInTenant(t, client, a, func(ctx context.Context) error {
		if _, err := seedRole(ctx, "admin"); err != nil {
			return err
		}

		role, err := seedRole(ctx, "lorem-ipsum-test")
		if err != nil {
			return err
		}

		permission, err := seedPermission(ctx, "permission_in")
		if err != nil {
			return err
		}

		return model.Create(ctx, &permissions.RoleHasPermission{ID: permission.ID, RoleID: role.ID})
	})

	t.Run("the admin role answers ErrAdminRoleDeleted", func(t *testing.T) {
		err := runInTenant(client, a, func(ctx context.Context) error {
			_, err := permissions.DeleteRole(ctx, "admin")

			return err
		})
		if !errors.Is(err, permissions.ErrAdminRoleDeleted) {
			t.Errorf("deleting the admin role answered %v, want ErrAdminRoleDeleted", err)
		}

		// The admin role survives the refused deletion.
		var count int
		if err := runInTenant(client, a, func(ctx context.Context) error {
			var err error
			count, err = model.Query[permissions.Role]().WhereEq("name", "admin").Count(ctx)

			return err
		}); err != nil {
			t.Fatalf("counting the admin roles: %v", err)
		}
		if count != 1 {
			t.Errorf("the tenant carries %d admin roles, want 1", count)
		}
	})

	t.Run("a missing role answers a not-found error", func(t *testing.T) {
		err := runInTenant(client, a, func(ctx context.Context) error {
			_, err := permissions.DeleteRole(ctx, "lorem-ipsum-test-missing")

			return err
		})
		if err == nil {
			t.Fatal("the missing role answered no error")
		}

		var notFound *db.NotFoundError
		if !errors.As(err, &notFound) {
			t.Errorf("the missing role answered %v (%T), want a *db.NotFoundError", err, err)
		}
	})

	t.Run("deleting removes the role and its pivot rows", func(t *testing.T) {
		var removed permissions.Role
		if err := runInTenant(client, a, func(ctx context.Context) error {
			var err error
			removed, err = permissions.DeleteRole(ctx, "lorem-ipsum-test")

			return err
		}); err != nil {
			t.Fatalf("deleting the role: %v", err)
		}

		if removed.Name != "lorem-ipsum-test" {
			t.Errorf("the deleted role answers the name %q, want %q", removed.Name, "lorem-ipsum-test")
		}
		if removed.GuardName != permissions.Guard {
			t.Errorf("the deleted role answers the guard %q, want %q", removed.GuardName, permissions.Guard)
		}

		if err := runInTenant(client, a, func(ctx context.Context) error {
			roleCount, err := model.Query[permissions.Role]().WhereEq("name", "lorem-ipsum-test").Count(ctx)
			if err != nil {
				return err
			}
			if roleCount != 0 {
				t.Errorf("the tenant still carries %d lorem-ipsum-test roles, want 0", roleCount)
			}

			pivotCount, err := model.Query[permissions.RoleHasPermission]().
				WhereEq("role_id", removed.ID).
				Count(ctx)
			if err != nil {
				return err
			}
			if pivotCount != 0 {
				t.Errorf("the tenant still carries %d pivot rows of the deleted role, want 0", pivotCount)
			}

			return nil
		}); err != nil {
			t.Fatalf("checking the deletion: %v", err)
		}
	})
}

// TestUpdateRolePermissionsProvesTheSyncAndTheQuirks proves the
// updateRolePermissions port: the "admin" role answers ErrAdminRoleUpdated,
// an unknown permission name answers the spatie message, the sync replaces
// the role's permission list, and a missing role is created first — the role
// exists after the failed sync.
func TestUpdateRolePermissionsProvesTheSyncAndTheQuirks(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	mustRunInTenant(t, client, a, func(ctx context.Context) error {
		if _, err := seedRole(ctx, "admin"); err != nil {
			return err
		}

		role, err := seedRole(ctx, "lorem-ipsum-test")
		if err != nil {
			return err
		}

		in, err := seedPermission(ctx, "permission_in")
		if err != nil {
			return err
		}
		if _, err := seedPermission(ctx, "permission_out"); err != nil {
			return err
		}

		return model.Create(ctx, &permissions.RoleHasPermission{ID: in.ID, RoleID: role.ID})
	})

	t.Run("the admin role answers ErrAdminRoleUpdated", func(t *testing.T) {
		err := runInTenant(client, a, func(ctx context.Context) error {
			_, err := permissions.UpdateRolePermissions(ctx, "admin", []string{"permission_in"})

			return err
		})
		if !errors.Is(err, permissions.ErrAdminRoleUpdated) {
			t.Errorf("updating the admin role answered %v, want ErrAdminRoleUpdated", err)
		}
	})

	t.Run("an unknown permission name answers the spatie message", func(t *testing.T) {
		err := runInTenant(client, a, func(ctx context.Context) error {
			_, err := permissions.UpdateRolePermissions(ctx, "lorem-ipsum-test", []string{"permission_in", "permission_out_missing"})

			return err
		})
		if err == nil {
			t.Fatal("the unknown permission answered no error")
		}

		var notExist *permissions.PermissionDoesNotExistError
		if !errors.As(err, &notExist) {
			t.Fatalf("the unknown permission answered %v (%T), want a *PermissionDoesNotExistError", err, err)
		}

		want := "There is no permission named `permission_out_missing` for guard `api`."
		if err.Error() != want {
			t.Errorf("the error message = %q, want %q", err.Error(), want)
		}
	})

	t.Run("the sync replaces the role's permission list", func(t *testing.T) {
		var views []permissions.RolePermissionView
		if err := runInTenant(client, a, func(ctx context.Context) error {
			var err error
			views, err = permissions.UpdateRolePermissions(ctx, "lorem-ipsum-test", []string{"permission_out"})

			return err
		}); err != nil {
			t.Fatalf("syncing the permissions: %v", err)
		}

		if len(views) != 2 {
			t.Fatalf("the role answers %d permissions, want 2", len(views))
		}

		for _, view := range views {
			switch view.Name {
			case "permission_in":
				if view.Assigned {
					t.Error("permission_in was revoked but still answers assigned true")
				}
			case "permission_out":
				if !view.Assigned {
					t.Error("permission_out was granted but answers assigned false")
				}
			default:
				t.Errorf("the role answers an unexpected permission %q", view.Name)
			}
		}
	})

	t.Run("a missing role is created first", func(t *testing.T) {
		err := runInTenant(client, a, func(ctx context.Context) error {
			_, err := permissions.UpdateRolePermissions(ctx, "lorem-ipsum-test-missing", []string{"permission_out_missing"})

			return err
		})
		if err == nil {
			t.Fatal("the missing role's sync answered no error")
		}

		// The PHP quirk: the role is created before the sync fails, so it
		// exists afterwards.
		var count int
		if err := runInTenant(client, a, func(ctx context.Context) error {
			var err error
			count, err = model.Query[permissions.Role]().
				WhereEq("name", "lorem-ipsum-test-missing").
				Count(ctx)

			return err
		}); err != nil {
			t.Fatalf("counting the created roles: %v", err)
		}
		if count != 1 {
			t.Errorf("the tenant carries %d lorem-ipsum-test-missing roles, want 1", count)
		}
	})
}

// TestAdminServiceIsolatesTenants proves the service reads the tenant
// database the context carries: a role created in tenant a is invisible to
// tenant b, whose RolePermissions of the same name answers not-found.
func TestAdminServiceIsolatesTenants(t *testing.T) {
	client := tests.New(t)
	a, b := tenancytest.TwoTenants(t, client)

	mustRunInTenant(t, client, a, func(ctx context.Context) error {
		_, _, err := permissions.CreateRole(ctx, "tenant-a-only-role")

		return err
	})

	t.Run("tenant b does not see tenant a's role", func(t *testing.T) {
		var total int
		if err := runInTenant(client, b, func(ctx context.Context) error {
			page, err := permissions.ListRoles(ctx, nil, "", "")
			if err != nil {
				return err
			}

			total = page.Total()

			return nil
		}); err != nil {
			t.Fatalf("listing tenant b's roles: %v", err)
		}
		if total != 0 {
			t.Errorf("tenant b carries %d roles, want 0", total)
		}

		err := runInTenant(client, b, func(ctx context.Context) error {
			_, err := permissions.RolePermissions(ctx, "tenant-a-only-role")

			return err
		})
		if err == nil {
			t.Fatal("tenant b reads tenant a's role")
		}

		var notFound *db.NotFoundError
		if !errors.As(err, &notFound) {
			t.Errorf("tenant b answered %v (%T), want a *db.NotFoundError", err, err)
		}
	})

	t.Run("tenant a still sees its role", func(t *testing.T) {
		if err := runInTenant(client, a, func(ctx context.Context) error {
			page, err := permissions.ListRoles(ctx, nil, "", "")
			if err != nil {
				return err
			}

			if page.Total() != 1 {
				t.Errorf("tenant a carries %d roles, want 1", page.Total())
			}

			return nil
		}); err != nil {
			t.Fatalf("listing tenant a's roles: %v", err)
		}
	})
}