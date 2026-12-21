package compat_test

import (
	"testing"
	"time"

	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/compat"
	"app/models"
	"app/tests"
)

// The tests below pin the compat soft-delete helpers to the behaviour the
// PHP models get from Eloquent's SoftDeletes trait: deleted rows stay in the
// table with a deleted_at stamp, queries exclude them unless they mean to
// include them, and restore clears the stamp.

// createUser makes one user row and returns it.
func createUser(t *testing.T, client *laraveltest.Client, name, email string) models.User {
	t.Helper()

	user := models.User{Name: name, Email: &email, Password: "secret"}
	if err := model.Create(client.Context(), &user); err != nil {
		t.Fatalf("creating the user: %v", err)
	}

	return user
}

// countNotDeleted counts the user rows the NotDeleted scope sees.
func countNotDeleted(t *testing.T, client *laraveltest.Client) int {
	t.Helper()

	users, err := model.Query[models.User]().
		Scope(compat.NotDeleted[models.User]()).
		Get(client.Context())
	if err != nil {
		t.Fatalf("querying the users: %v", err)
	}

	return len(users)
}

func TestSoftDeleteStampsDeletedAtAndKeepsTheRow(t *testing.T) {
	client := tests.New(t)

	user := createUser(t, client, "Alice", "alice@example.com")

	if err := compat.SoftDelete(client.Context(), &user); err != nil {
		t.Fatalf("soft-deleting the user: %v", err)
	}

	// The row is still there, stamped with a deleted_at.
	stored, err := model.Find[models.User](client.Context(), user.ID)
	if err != nil {
		t.Fatalf("finding the soft-deleted user: %v", err)
	}
	if stored.DeletedAt == nil {
		t.Fatal("the soft-deleted user carries no deleted_at")
	}
	if time.Until(*stored.DeletedAt) > time.Minute {
		t.Errorf("the deleted_at %s lies in the future", stored.DeletedAt)
	}

	// The in-memory model carries the stamp too, the way Eloquent leaves it.
	if user.DeletedAt == nil {
		t.Error("compat.SoftDelete did not stamp the model's DeletedAt")
	}
}

func TestNotDeletedExcludesSoftDeletedRows(t *testing.T) {
	client := tests.New(t)

	kept := createUser(t, client, "Alice", "alice@example.com")
	gone := createUser(t, client, "Bob", "bob@example.com")

	if err := compat.SoftDelete(client.Context(), &gone); err != nil {
		t.Fatalf("soft-deleting the user: %v", err)
	}

	// The unscoped query sees both rows; the scoped one sees only the kept.
	all, err := model.Query[models.User]().Get(client.Context())
	if err != nil {
		t.Fatalf("querying the users: %v", err)
	}
	if len(all) != 2 {
		t.Fatalf("the unscoped query sees %d users, want 2", len(all))
	}

	if count := countNotDeleted(t, client); count != 1 {
		t.Errorf("the NotDeleted scope sees %d users, want 1", count)
	}

	// The kept row is the one the scope answers.
	users, err := model.Query[models.User]().
		Scope(compat.NotDeleted[models.User]()).
		Get(client.Context())
	if err != nil {
		t.Fatalf("querying the users: %v", err)
	}
	if users[0].ID != kept.ID {
		t.Errorf("the NotDeleted scope answers %d, want the kept user %d", users[0].ID, kept.ID)
	}
}

func TestOnlyTrashedSeesJustTheSoftDeletedRows(t *testing.T) {
	client := tests.New(t)

	createUser(t, client, "Alice", "alice@example.com")
	gone := createUser(t, client, "Bob", "bob@example.com")

	if err := compat.SoftDelete(client.Context(), &gone); err != nil {
		t.Fatalf("soft-deleting the user: %v", err)
	}

	users, err := model.Query[models.User]().
		Scope(compat.OnlyTrashed[models.User]()).
		Get(client.Context())
	if err != nil {
		t.Fatalf("querying the users: %v", err)
	}

	if len(users) != 1 {
		t.Fatalf("the OnlyTrashed scope sees %d users, want 1", len(users))
	}
	if users[0].ID != gone.ID {
		t.Errorf("the OnlyTrashed scope answers %d, want the trashed user %d", users[0].ID, gone.ID)
	}
}

func TestWithTrashedIncludesEveryRow(t *testing.T) {
	client := tests.New(t)

	createUser(t, client, "Alice", "alice@example.com")
	gone := createUser(t, client, "Bob", "bob@example.com")

	if err := compat.SoftDelete(client.Context(), &gone); err != nil {
		t.Fatalf("soft-deleting the user: %v", err)
	}

	// WithTrashed is the default scope: it changes nothing.
	users, err := model.Query[models.User]().
		Scope(compat.WithTrashed[models.User]()).
		Get(client.Context())
	if err != nil {
		t.Fatalf("querying the users: %v", err)
	}

	if len(users) != 2 {
		t.Errorf("the WithTrashed scope sees %d users, want 2", len(users))
	}
}

func TestRestoreClearsDeletedAt(t *testing.T) {
	client := tests.New(t)

	user := createUser(t, client, "Alice", "alice@example.com")

	if err := compat.SoftDelete(client.Context(), &user); err != nil {
		t.Fatalf("soft-deleting the user: %v", err)
	}
	if count := countNotDeleted(t, client); count != 0 {
		t.Fatalf("after the soft delete the NotDeleted scope sees %d users, want 0", count)
	}

	if err := compat.Restore(client.Context(), &user); err != nil {
		t.Fatalf("restoring the user: %v", err)
	}

	stored, err := model.Find[models.User](client.Context(), user.ID)
	if err != nil {
		t.Fatalf("finding the restored user: %v", err)
	}
	if stored.DeletedAt != nil {
		t.Errorf("the restored user still carries deleted_at %s", stored.DeletedAt)
	}
	if user.DeletedAt != nil {
		t.Error("compat.Restore did not clear the model's DeletedAt")
	}

	// The restored row is visible to the NotDeleted scope again.
	if count := countNotDeleted(t, client); count != 1 {
		t.Errorf("after the restore the NotDeleted scope sees %d users, want 1", count)
	}
}
