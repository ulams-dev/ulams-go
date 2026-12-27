package identity_test

import (
	"context"
	"testing"

	"go.laravel.com/model"

	"app/auth"
	"app/compat"
	"app/identity"
	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
)

// TestUsersFindResolvesTheAuthUser proves the Users support helper: the
// model name is the auth package's user, FindUser resolves a live user,
// excludes a soft-deleted one (the PHP SoftDeletes global scope) and answers
// nil for a missing id, and WithTrashedUsers includes the deleted row.
func TestUsersFindResolvesTheAuthUser(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	if name := identity.UserModel(); name != "auth.User" {
		t.Errorf("UserModel() = %q, want the auth package's user type", name)
	}

	err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		email := "alice@a.test"
		user := auth.User{}
		user.Name = "Alice"
		user.Email = &email
		if err := model.Create(ctx, &user); err != nil {
			return err
		}

		// FindUser resolves the live user.
		found, err := identity.FindUser(ctx, user.ID)
		if err != nil {
			return err
		}
		if found == nil || found.ID != user.ID {
			t.Fatalf("FindUser = %v, want the user", found)
		}

		// A missing id answers nil, the PHP null.
		missing, err := identity.FindUser(ctx, user.ID+1000)
		if err != nil {
			return err
		}
		if missing != nil {
			t.Errorf("FindUser on a missing id = %v, want nil", missing)
		}

		// Soft-deleting the user takes it out of FindUser but keeps it in
		// WithTrashedUsers, the PHP SoftDeletes scope.
		if err := compat.SoftDelete(ctx, &user); err != nil {
			return err
		}

		trashed, err := identity.FindUser(ctx, user.ID)
		if err != nil {
			return err
		}
		if trashed != nil {
			t.Errorf("FindUser on a soft-deleted user = %v, want nil", trashed)
		}

		withTrashed, err := identity.WithTrashedUsers(ctx).WhereEq("id", user.ID).First(ctx)
		if err != nil {
			return err
		}
		if withTrashed.ID != user.ID {
			t.Errorf("WithTrashedUsers = %v, want the soft-deleted user", withTrashed)
		}

		// The soft-delete stamp is a time, the PHP deleted_at.
		if withTrashed.DeletedAt == nil || withTrashed.DeletedAt.IsZero() {
			t.Error("the soft delete did not stamp deleted_at")
		}

		return nil
	})
	if err != nil {
		t.Fatalf("testing the users helper: %v", err)
	}
}
