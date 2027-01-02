package files_test

import (
	"context"
	"strconv"
	"testing"

	"go.laravel.com/event"
	"go.laravel.com/eventtest"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/queuetest"

	"app/auth"
	"app/models"
	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
)

// This file proves the files package's event listeners (listeners.go): the
// AccountConfirmed listener adds avatars/<userId> to the user's
// access_to_directories, the listener runs in-process (no queue job), and
// the listener data of tenant a is invisible to tenant b. The six
// listeners whose events belong to the courses, webinar and
// stationary-events packages are not ported yet; their tests land with
// those packages (port/packages/files/deviations.md).

// newListenerUser creates a user in the tenant's database and answers it.
func newListenerUser(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, name, email string) models.User {
	t.Helper()

	var user models.User
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		user = models.User{Name: name, Email: strPtr(email)}
		return model.Create(ctx, &user)
	}); err != nil {
		t.Fatalf("creating the listener user: %v", err)
	}

	return user
}

// TestAccountConfirmedAddsAvatarDirectory proves the PHP
// EventServiceProvider's AccountConfirmed closure listener: the event for
// a user adds avatars/<userId> to that user's access_to_directories.
//
// The eventtest fake records every event except AccountConfirmed, so the
// AccountConfirmed listener runs (the fake records instead of running the
// listeners of the events it records) and the dispatch stays observable
// through the fake's scope; the column assertion is the proof.
func TestAccountConfirmedAddsAvatarDirectory(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	user := newListenerUser(t, client, a, "Alice", "alice@a.test")

	dispatched := eventtest.New(client, eventtest.Except(auth.AccountConfirmed{}))

	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		return event.Dispatch(ctx, auth.AccountConfirmed{User: user})
	}); err != nil {
		t.Fatalf("dispatching the account confirmation: %v", err)
	}

	// The listener runs after the dispatch (in-process), so the column
	// holds the avatars directory once the dispatch returned.
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		assertAccessToDirectories(t, ctx, user.ID, []string{"avatars/" + itoa(user.ID)})
		return nil
	}); err != nil {
		t.Fatalf("checking the confirmed user: %v", err)
	}

	// The only event the fake records is the model.Updated event the
	// listener's user write fires: the AccountConfirmed event itself ran
	// its listener (the Except option), and nothing else dispatched.
	dispatched.AssertDispatched[model.Updated[models.User]]()
}

// TestAccountConfirmedListenerRunsInProcessNotQueued proves the listener's
// durable/in-process classification (port/LARAVEL-GO-NOTES.md §7): the
// AccountConfirmed listener registers with laravel.ListenAtDispatch and
// runs in-process — the queue carries no job for it — and the column
// update still lands.
func TestAccountConfirmedListenerRunsInProcessNotQueued(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	user := newListenerUser(t, client, a, "Alice", "alice@a.test")

	queued := queuetest.New(client)

	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		return event.Dispatch(ctx, auth.AccountConfirmed{User: user})
	}); err != nil {
		t.Fatalf("dispatching the account confirmation: %v", err)
	}

	// The listener is not queued: no job was pushed.
	queued.AssertNothingPushed()

	// The listener ran in-process: the column holds the avatars directory.
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		assertAccessToDirectories(t, ctx, user.ID, []string{"avatars/" + itoa(user.ID)})
		return nil
	}); err != nil {
		t.Fatalf("checking the confirmed user: %v", err)
	}
}

// TestAccountConfirmedListenerDataIsIsolatedBetweenTenants proves the
// tenant isolation of the listener data: the access_to_directories entry
// the AccountConfirmed listener writes for tenant a's user is invisible to
// tenant b, whose users table does not even carry the user.
func TestAccountConfirmedListenerDataIsIsolatedBetweenTenants(t *testing.T) {
	client := tests.New(t)
	a, b := tenancytest.TwoTenants(t, client)

	user := newListenerUser(t, client, a, "Alice", "alice@a.test")

	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		return event.Dispatch(ctx, auth.AccountConfirmed{User: user})
	}); err != nil {
		t.Fatalf("dispatching the account confirmation: %v", err)
	}

	// Tenant a carries the user with the avatars directory.
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		assertAccessToDirectories(t, ctx, user.ID, []string{"avatars/" + itoa(user.ID)})
		return nil
	}); err != nil {
		t.Fatalf("checking tenant a: %v", err)
	}

	// Tenant b sees none of it: the user the listener wrote for tenant a
	// does not exist in tenant b's users table, so no access entry of it
	// can appear there either.
	if err := tenancy.Run(client.Context(), b, func(ctx context.Context) error {
		count, err := model.Query[models.User]().WhereEq("id", user.ID).Count(ctx)
		if err != nil {
			return err
		}
		if count != 0 {
			t.Errorf("tenant b users with the id = %d, want 0", count)
		}

		return nil
	}); err != nil {
		t.Fatalf("checking tenant b: %v", err)
	}
}

// itoa formats the user id the way the directory path carries it.
func itoa(id int64) string {
	return strconv.FormatInt(id, 10)
}
