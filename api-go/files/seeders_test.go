package files_test

import (
	"context"
	"slices"
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/schema"

	"app/files"
	"app/models"
	"app/permissions"
	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
)

// allFilePermissions lists the five permission names the seeder creates,
// the way the PHP PermissionTableSeeder's $permissions array carries them.
var allFilePermissions = []string{
	files.PermissionFileList,
	files.PermissionFileListSelf,
	files.PermissionFileDelete,
	files.PermissionFileUpdate,
	files.PermissionFileCreate,
}

// TestSeedFilePermissionsCreatesTheFivePermissionsAndGrantsThem proves the
// seeder on a provisioned tenant: the five file_* permissions exist on the
// api guard, the admin and tutor roles exist, and both roles hold all five
// permissions through role_has_permissions.
func TestSeedFilePermissionsCreatesTheFivePermissionsAndGrantsThem(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	if err := tenancy.Run(client.Context(), a, files.SeedFilePermissions); err != nil {
		t.Fatalf("seeding the file permissions: %v", err)
	}

	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		// The five permissions exist on the api guard, one row each.
		for _, name := range allFilePermissions {
			count, err := model.Query[permissions.Permission]().
				WhereEq("name", name).
				WhereEq("guard_name", permissions.Guard).
				Count(ctx)
			if err != nil {
				return err
			}
			if count != 1 {
				t.Errorf("the permission %q holds %d rows on guard %q, want 1", name, count, permissions.Guard)
			}
		}

		// The admin and tutor roles exist, one row each.
		for _, role := range []string{"admin", "tutor"} {
			count, err := model.Query[permissions.Role]().
				WhereEq("name", role).
				WhereEq("guard_name", permissions.Guard).
				Count(ctx)
			if err != nil {
				return err
			}
			if count != 1 {
				t.Errorf("the role %q holds %d rows on guard %q, want 1", role, count, permissions.Guard)
			}
		}

		// Both roles hold all five permissions.
		for _, role := range []string{"admin", "tutor"} {
			row, err := model.Query[permissions.Role]().
				WhereEq("name", role).
				WhereEq("guard_name", permissions.Guard).
				First(ctx)
			if err != nil {
				return err
			}

			granted, err := model.Query[permissions.RoleHasPermission]().
				WhereEq("role_id", row.ID).
				Get(ctx)
			if err != nil {
				return err
			}
			if len(granted) != len(allFilePermissions) {
				t.Errorf("the role %q holds %d permissions, want %d", role, len(granted), len(allFilePermissions))
				continue
			}

			names := make([]string, 0, len(granted))
			for _, grant := range granted {
				permission, err := model.Find[permissions.Permission](ctx, grant.ID)
				if err != nil {
					return err
				}
				names = append(names, permission.Name)
			}
			got := slices.Clone(names)
			slices.Sort(got)
			want := slices.Clone(allFilePermissions)
			slices.Sort(want)
			if !slices.Equal(got, want) {
				t.Errorf("the role %q holds %v, want the five file_* permissions", role, names)
			}
		}

		return nil
	}); err != nil {
		t.Fatalf("reading the seeded rows: %v", err)
	}
}

// TestSeedFilePermissionsIsIdempotent proves running the seeder twice
// changes nothing: the same rows, no duplicates.
func TestSeedFilePermissionsIsIdempotent(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	if err := tenancy.Run(client.Context(), a, files.SeedFilePermissions); err != nil {
		t.Fatalf("seeding the file permissions: %v", err)
	}

	// Record the permission ids the first run created.
	before := map[string]int64{}
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		for _, name := range allFilePermissions {
			row, err := model.Query[permissions.Permission]().
				WhereEq("name", name).
				WhereEq("guard_name", permissions.Guard).
				First(ctx)
			if err != nil {
				return err
			}
			before[name] = row.ID
		}

		return nil
	}); err != nil {
		t.Fatalf("reading the seeded permissions: %v", err)
	}

	// The second run changes nothing.
	if err := tenancy.Run(client.Context(), a, files.SeedFilePermissions); err != nil {
		t.Fatalf("seeding the file permissions a second time: %v", err)
	}

	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		for _, name := range allFilePermissions {
			rows, err := model.Query[permissions.Permission]().
				WhereEq("name", name).
				WhereEq("guard_name", permissions.Guard).
				Get(ctx)
			if err != nil {
				return err
			}
			if len(rows) != 1 {
				t.Errorf("the permission %q holds %d rows after the second run, want 1", name, len(rows))
				continue
			}
			if rows[0].ID != before[name] {
				t.Errorf("the permission %q id changed from %d to %d", name, before[name], rows[0].ID)
			}
		}

		// The grants stay at one row per role and permission.
		for _, role := range []string{"admin", "tutor"} {
			row, err := model.Query[permissions.Role]().
				WhereEq("name", role).
				WhereEq("guard_name", permissions.Guard).
				First(ctx)
			if err != nil {
				return err
			}

			count, err := model.Query[permissions.RoleHasPermission]().
				WhereEq("role_id", row.ID).
				Count(ctx)
			if err != nil {
				return err
			}
			if count != len(allFilePermissions) {
				t.Errorf("the role %q holds %d grants after the second run, want %d", role, count, len(allFilePermissions))
			}
		}

		return nil
	}); err != nil {
		t.Fatalf("reading the rows after the second run: %v", err)
	}
}

// TestFilesMigrationAddsTheAccessToDirectoriesColumn proves the migration
// ran on the provisioned tenant databases: the users table carries the
// nullable access_to_directories column, and a models.User round-trip
// stores and reads back the JSON array of directory paths.
func TestFilesMigrationAddsTheAccessToDirectoriesColumn(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		has, err := schema.HasColumns(ctx, "users", "access_to_directories")
		if err != nil {
			return err
		}
		if !has {
			t.Error("the users table is missing access_to_directories")
		}

		return nil
	}); err != nil {
		t.Fatalf("checking the users columns: %v", err)
	}

	// The column round-trips through models.User: a user without the
	// column value reads back nil, a user with it reads back the same
	// directory paths.
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		bare := models.User{Name: "Bare", Email: strPtr("bare@a.test")}
		if err := model.Create(ctx, &bare); err != nil {
			return err
		}

		gotBare, err := model.Find[models.User](ctx, bare.ID)
		if err != nil {
			return err
		}
		if gotBare.AccessToDirectories != nil {
			t.Errorf("the user without the column value reads back %v, want nil", gotBare.AccessToDirectories)
		}

		dirs := []string{"avatars/1", "course/5"}
		user := models.User{
			Name:                "Alice",
			Email:               strPtr("alice@a.test"),
			AccessToDirectories: &db.JSON[[]string]{V: dirs},
		}
		if err := model.Create(ctx, &user); err != nil {
			return err
		}

		got, err := model.Find[models.User](ctx, user.ID)
		if err != nil {
			return err
		}
		if got.AccessToDirectories == nil || !slices.Equal(got.AccessToDirectories.V, dirs) {
			t.Errorf("the user's access_to_directories = %v, want %v", got.AccessToDirectories, dirs)
		}

		return nil
	}); err != nil {
		t.Fatalf("round-tripping the access_to_directories column: %v", err)
	}
}

func strPtr(s string) *string { return &s }
