package pages_test

import (
	"context"
	"slices"
	"testing"

	"go.laravel.com/model"

	"app/models"
	"app/pages"
	"app/permissions"
	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
)

// The seeder tests prove the two seeders the pages package registers:
// pages:permissions writes the admin role, the five page_* permissions and
// the five role_has_permissions grants, and is idempotent; pages:demo
// writes ten pages, each with its own author user.

// TestPagesPermissionSeederCreatesThePermissionsAndGrants runs the
// pages:permissions seeder and asserts what it writes: the admin role row,
// the five permission rows and the five role_has_permissions rows, all on
// the api guard. Running it twice changes nothing, the way findOrCreate does.
func TestPagesPermissionSeederCreatesThePermissionsAndGrants(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	runSeeder := func() {
		t.Helper()

		if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
			return pages.SeedPermissions(ctx)
		}); err != nil {
			t.Fatalf("running the pages:permissions seeder: %v", err)
		}
	}

	assertSeeded := func() {
		t.Helper()

		var permNames, roleNames []string
		var grants int
		if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
			var err error
			permNames, err = model.Query[permissions.Permission]().
				WhereEq("guard_name", permissions.Guard).
				Pluck[string](ctx, "name")
			if err != nil {
				return err
			}

			roleNames, err = model.Query[permissions.Role]().
				WhereEq("guard_name", permissions.Guard).
				Pluck[string](ctx, "name")
			if err != nil {
				return err
			}

			grants, err = model.Query[permissions.RoleHasPermission]().Count(ctx)

			return err
		}); err != nil {
			t.Fatalf("reading the seeded rows: %v", err)
		}

		slices.Sort(permNames)
		if want := []string{"page_create", "page_delete", "page_list", "page_read", "page_update"}; !slices.Equal(permNames, want) {
			t.Errorf("the permissions on the api guard = %v, want %v", permNames, want)
		}

		slices.Sort(roleNames)
		if want := []string{"admin"}; !slices.Equal(roleNames, want) {
			t.Errorf("the roles on the api guard = %v, want %v", roleNames, want)
		}

		if grants != 5 {
			t.Errorf("role_has_permissions holds %d rows, want 5", grants)
		}
	}

	runSeeder()
	assertSeeded()

	// Running the seeder twice changes nothing.
	runSeeder()
	assertSeeded()
}

// TestPagesDemoSeederCreatesTenPagesWithAuthors runs the pages:demo seeder
// and asserts what it writes: ten pages, each with its own author user —
// the way the PHP DatabaseSeeder's Page::factory()->count(10) nests a user
// factory instance for every page.
func TestPagesDemoSeederCreatesTenPagesWithAuthors(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		return pages.SeedDemo(ctx)
	}); err != nil {
		t.Fatalf("running the pages:demo seeder: %v", err)
	}

	var pageCount, userCount, distinctAuthors, activeCount int
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		pageCount, err = model.Query[pages.Page]().Count(ctx)
		if err != nil {
			return err
		}

		userCount, err = model.Query[models.User]().Count(ctx)
		if err != nil {
			return err
		}

		activeCount, err = model.Query[pages.Page]().WhereEq("active", true).Count(ctx)
		if err != nil {
			return err
		}

		// Every page carries a distinct author id, the way the PHP
		// factory nests a fresh user for every page.
		authors, err := model.Query[pages.Page]().Pluck[int64](ctx, "author_id")
		if err != nil {
			return err
		}

		seen := make(map[int64]struct{}, len(authors))
		for _, id := range authors {
			seen[id] = struct{}{}
		}
		distinctAuthors = len(seen)

		return nil
	}); err != nil {
		t.Fatalf("reading the seeded rows: %v", err)
	}

	if pageCount != 10 {
		t.Errorf("the pages table holds %d rows, want 10", pageCount)
	}

	if userCount != 10 {
		t.Errorf("the users table holds %d rows, want 10", userCount)
	}

	if distinctAuthors != 10 {
		t.Errorf("the pages carry %d distinct authors, want 10", distinctAuthors)
	}

	if activeCount != 10 {
		t.Errorf("%d of the pages are active, want 10", activeCount)
	}
}