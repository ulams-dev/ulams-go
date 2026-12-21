package bookmarksnotes_test

import (
	"context"
	"slices"
	"testing"

	"go.laravel.com/model"

	"app/bookmarksnotes"
	"app/permissions"
	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
)

// The seeder test ports the seeder behaviour the PHP package's API tests
// depend on: every PHP test file calls BookmarkPermissionSeeder in setUp,
// and the Go tests grant the permissions directly via
// permissions.GivePermission in the setup helpers (tasks 100303 and 100304
// ported all 45 test methods that way). This test proves the seeder itself:
// the roles, the permissions and the grants it writes, and that running it
// twice changes nothing.

// TestBookmarkPermissionSeederCreatesTheRolesPermissionsAndGrants runs the
// bookmarksnotes:permissions seeder and asserts what it writes: the two role
// rows, the eight permission rows and the eight role_has_permissions rows,
// all on the api guard, with the four admin permissions granted to the admin
// role and the four -own permissions to the student role. Running it twice
// changes nothing, the way findOrCreate does.
func TestBookmarkPermissionSeederCreatesTheRolesPermissionsAndGrants(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	runSeeder := func() {
		t.Helper()

		if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
			return bookmarksnotes.SeedPermissions(ctx)
		}); err != nil {
			t.Fatalf("running the bookmarksnotes:permissions seeder: %v", err)
		}
	}

	assertSeeded := func() {
		t.Helper()

		var perms []permissions.Permission
		var roles []permissions.Role
		var grants []permissions.RoleHasPermission
		if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
			var err error
			perms, err = model.Query[permissions.Permission]().
				WhereEq("guard_name", permissions.Guard).
				Get(ctx)
			if err != nil {
				return err
			}

			roles, err = model.Query[permissions.Role]().
				WhereEq("guard_name", permissions.Guard).
				Get(ctx)
			if err != nil {
				return err
			}

			grants, err = model.Query[permissions.RoleHasPermission]().Get(ctx)

			return err
		}); err != nil {
			t.Fatalf("reading the seeded rows: %v", err)
		}

		permNames := make([]string, 0, len(perms))
		permIDs := make(map[int64]string, len(perms))
		for _, permission := range perms {
			permNames = append(permNames, permission.Name)
			permIDs[permission.ID] = permission.Name
		}
		slices.Sort(permNames)
		if want := []string{
			"bookmark_create", "bookmark_create-own", "bookmark_delete",
			"bookmark_delete-own", "bookmark_list", "bookmark_list-own",
			"bookmark_update", "bookmark_update-own",
		}; !slices.Equal(permNames, want) {
			t.Errorf("the permissions on the api guard = %v, want %v", permNames, want)
		}

		roleNames := make([]string, 0, len(roles))
		roleIDs := make(map[int64]string, len(roles))
		for _, role := range roles {
			roleNames = append(roleNames, role.Name)
			roleIDs[role.ID] = role.Name
		}
		slices.Sort(roleNames)
		if want := []string{"admin", "student"}; !slices.Equal(roleNames, want) {
			t.Errorf("the roles on the api guard = %v, want %v", roleNames, want)
		}

		if len(grants) != 8 {
			t.Fatalf("role_has_permissions holds %d rows, want 8", len(grants))
		}

		// The grant split: the admin role carries the four admin
		// permissions and the student role the four -own permissions,
		// the way the PHP seeder's givePermissionTo calls do.
		wantGrants := map[string]map[string]bool{
			"admin": {
				"bookmark_create": true, "bookmark_update": true,
				"bookmark_delete": true, "bookmark_list": true,
			},
			"student": {
				"bookmark_create-own": true, "bookmark_update-own": true,
				"bookmark_delete-own": true, "bookmark_list-own": true,
			},
		}
		gotGrants := make(map[string]map[string]bool, 2)
		for _, grant := range grants {
			roleName := roleIDs[grant.RoleID]
			permName := permIDs[grant.ID]
			if gotGrants[roleName] == nil {
				gotGrants[roleName] = make(map[string]bool)
			}
			gotGrants[roleName][permName] = true
		}
		for roleName, wantPerms := range wantGrants {
			if got := gotGrants[roleName]; !mapsEqual(got, wantPerms) {
				t.Errorf("the %s role's permissions = %v, want %v", roleName, got, wantPerms)
			}
		}
	}

	runSeeder()
	assertSeeded()

	// Running the seeder twice changes nothing.
	runSeeder()
	assertSeeded()
}

// mapsEqual reports whether two permission-name sets are equal.
func mapsEqual(got, want map[string]bool) bool {
	if len(got) != len(want) {
		return false
	}
	for name := range want {
		if !got[name] {
			return false
		}
	}
	return true
}