package files_test

import (
	"context"
	"slices"
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/files"
	"app/models"
	"app/permissions"
	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
)

// assertAccessToDirectories reads the user's access_to_directories column
// back from the database — the Go counterpart of the PHP test's
// $user->refresh() — and fails the test unless it holds want.
func assertAccessToDirectories(t *testing.T, ctx context.Context, userID int64, want []string) {
	t.Helper()

	user, err := model.Find[models.User](ctx, userID)
	if err != nil {
		t.Fatalf("reading the user back: %v", err)
	}

	got := []string{}
	if user.AccessToDirectories != nil {
		got = user.AccessToDirectories.V
	}

	if !slices.Equal(got, want) {
		t.Errorf("the access_to_directories column holds %v, want %v", got, want)
	}
}

// TestAddUserAccessToDirectory ports FileServiceTest::testAddUserAccessToDirectory:
// the service appends the directory to the user's access list, the saved
// column grows, and an entry that is already in the list is not stored
// twice (the PHP array_unique dedupe).
func TestAddUserAccessToDirectory(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		user := models.User{Name: "Alice", Email: strPtr("alice@a.test")}
		if err := model.Create(ctx, &user); err != nil {
			return err
		}

		if user.AccessToDirectories != nil {
			t.Errorf("the new user's access_to_directories = %v, want nil", user.AccessToDirectories)
		}

		// The first append stores the single directory.
		result, err := files.AddUserAccessToDirectory(ctx, &user, "test/1")
		if err != nil {
			return err
		}
		if !slices.Equal(result, []string{"test/1"}) {
			t.Errorf("the first add returned %v, want [test/1]", result)
		}
		assertAccessToDirectories(t, ctx, user.ID, []string{"test/1"})

		// The second append grows the list.
		result, err = files.AddUserAccessToDirectory(ctx, &user, "test/2")
		if err != nil {
			return err
		}
		if !slices.Equal(result, []string{"test/1", "test/2"}) {
			t.Errorf("the second add returned %v, want [test/1 test/2]", result)
		}
		assertAccessToDirectories(t, ctx, user.ID, []string{"test/1", "test/2"})

		// Re-adding an existing directory does not store it twice: the
		// PHP method returns the pre-dedupe list, the column keeps the
		// deduplicated one.
		if _, err := files.AddUserAccessToDirectory(ctx, &user, "test/1"); err != nil {
			return err
		}
		assertAccessToDirectories(t, ctx, user.ID, []string{"test/1", "test/2"})

		return nil
	}); err != nil {
		t.Fatalf("running in the %s tenant: %v", a.Slug, err)
	}
}

// TestRemoveUserAccessToDirectory ports FileServiceTest::testRemoveUserAccessToDirectory:
// the service removes the one entry equal to the directory and saves the
// rest.
func TestRemoveUserAccessToDirectory(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		user := models.User{
			Name:                "Alice",
			Email:               strPtr("alice@a.test"),
			AccessToDirectories: &db.JSON[[]string]{V: []string{"test/1", "test/2", "test/3"}},
		}
		if err := model.Create(ctx, &user); err != nil {
			return err
		}

		if user.AccessToDirectories == nil || !slices.Equal(user.AccessToDirectories.V, []string{"test/1", "test/2", "test/3"}) {
			t.Fatalf("the user's access_to_directories = %v, want [test/1 test/2 test/3]", user.AccessToDirectories)
		}

		result, err := files.RemoveUserAccessToDirectory(ctx, &user, "test/2")
		if err != nil {
			return err
		}
		if !slices.Equal(result, []string{"test/1", "test/3"}) {
			t.Errorf("the remove returned %v, want [test/1 test/3]", result)
		}
		assertAccessToDirectories(t, ctx, user.ID, []string{"test/1", "test/3"})

		return nil
	}); err != nil {
		t.Fatalf("running in the %s tenant: %v", a.Slug, err)
	}
}

// TestIsOfBounds proves the bounds check the listInfo, findByName and
// delete endpoints guard with: /./ and x/../ segments collapse, and a
// path that still climbs above the disk root after the collapse answers
// the out-of-bounds error (the PHP isOfBounds throws \LogicException,
// which the three methods convert to DirectoryOutsideOfRootException).
func TestIsOfBounds(t *testing.T) {
	// In bounds: the path stays under the disk root, with or without the
	// segments the PHP rule collapses.
	for _, p := range []string{
		"avatars/1",
		"/avatars/1",
		"avatars/./1",
		"avatars/x/../1",
		"a/b/c/../../d",
		"a/./b/../c",
	} {
		if err := files.IsOfBounds(p); err != nil {
			t.Errorf("IsOfBounds(%q) = %v, want nil", p, err)
		}
	}

	// Out of bounds: the path climbs above the disk root. The PHP rule
	// collapses x/../ but never a leading /../, so these keep a ../ and
	// throw.
	for _, p := range []string{
		"../avatars",
		"avatars/../../x",
		"a/../../b",
		"a/./../../b",
	} {
		if err := files.IsOfBounds(p); err == nil {
			t.Errorf("IsOfBounds(%q) = nil, want the out-of-bounds error", p)
		}
	}
}

// TestCheckUserAccessToFile proves the per-user access filter the
// file_list_self endpoints depend on: a user holding the file_list
// permission sees everything; a user without it sees only the entries
// whose path or subdirectories intersect their access_to_directories.
func TestCheckUserAccessToFile(t *testing.T) {
	// The tenant's disk is a local directory beneath the app's storage
	// path; APP_BASE_PATH points it at a temporary directory so the test
	// never touches the repository's storage tree.
	client := tests.New(t, laraveltest.Env(map[string]string{
		"APP_BASE_PATH": t.TempDir(),
	}))
	a, _ := tenancytest.TwoTenants(t, client)

	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		disk, err := tenancy.Disk(ctx)
		if err != nil {
			return err
		}

		// Build the directory tree the access filter works on: the
		// avatars directory holds avatars/1, which holds a file; the
		// course directory holds course/5.
		if err := disk.MakeDirectory(ctx, "avatars/1"); err != nil {
			return err
		}
		if err := disk.MakeDirectory(ctx, "course/5"); err != nil {
			return err
		}
		if err := disk.Put(ctx, "avatars/1/avatar.png", []byte("png")); err != nil {
			return err
		}

		// The file_list user sees everything.
		listing := models.User{Name: "Lister", Email: strPtr("lister@a.test")}
		if err := model.Create(ctx, &listing); err != nil {
			return err
		}
		if err := permissions.GivePermission(ctx, &listing, files.PermissionFileList); err != nil {
			return err
		}

		for _, target := range []struct {
			path  string
			isDir bool
		}{
			{"avatars", true},
			{"avatars/1", true},
			{"course/5", true},
			{"avatars/1/avatar.png", false},
		} {
			seen, err := files.CheckUserAccessToFile(ctx, disk, &listing, target.path, target.isDir)
			if err != nil {
				return err
			}
			if !seen {
				t.Errorf("the file_list user does not see %q", target.path)
			}
		}

		// The file_list_self user holds no file_list permission: the
		// filter reads access_to_directories only.
		self := models.User{
			Name:                "Self",
			Email:               strPtr("self@a.test"),
			AccessToDirectories: &db.JSON[[]string]{V: []string{"avatars/1"}},
		}
		if err := model.Create(ctx, &self); err != nil {
			return err
		}
		if err := permissions.GivePermission(ctx, &self, files.PermissionFileListSelf); err != nil {
			return err
		}

		for _, target := range []struct {
			path  string
			isDir bool
			seen  bool
		}{
			// avatars/1 is the directory in access_to_directories.
			{"avatars/1", true, true},
			// avatars is not in the list itself, but its subdirectory
			// avatars/1 is: the PHP array_intersect of allDirectories
			// and the access list makes it visible.
			{"avatars", true, true},
			// The file under avatars/1: the path contains the access
			// entry (PHP's Str::contains).
			{"avatars/1/avatar.png", false, true},
			// course/5 and its file are outside the access list.
			{"course/5", true, false},
			{"course/5/lesson.png", false, false},
		} {
			seen, err := files.CheckUserAccessToFile(ctx, disk, &self, target.path, target.isDir)
			if err != nil {
				return err
			}
			if seen != target.seen {
				t.Errorf("the file_list_self user sees %q = %v, want %v", target.path, seen, target.seen)
			}
		}

		return nil
	}); err != nil {
		t.Fatalf("running in the %s tenant: %v", a.Slug, err)
	}
}
