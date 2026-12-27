package contracts_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/laraveltest"

	"app/contracts"
	"app/tests"
)

// fakeUsers stands in for the users package port: it answers the refs it
// holds and an error for every other id.
type fakeUsers struct {
	refs map[int64]contracts.UserRef
}

func (f fakeUsers) Find(ctx context.Context, id int64) (contracts.UserRef, error) {
	ref, ok := f.refs[id]
	if !ok {
		return contracts.UserRef{}, fmt.Errorf("user %d not found", id)
	}

	return ref, nil
}

// fakeUsersPackage provides the fake the way a ported package provides its
// implementation: contracts.Provide in Register.
type fakeUsersPackage struct {
	refs map[int64]contracts.UserRef
}

func (p fakeUsersPackage) Register(app *laravel.Registrar) error {
	contracts.Provide[contracts.Users](app, fakeUsers{refs: p.refs})

	return nil
}

// withFakeUsers installs a package that provides the fake Users for refs.
// Every test builds its own application, so the fake never leaks between
// tests.
func withFakeUsers(refs map[int64]contracts.UserRef) laraveltest.Option {
	return laraveltest.OptionFunc(func(t testing.TB, options *laravel.Options) {
		options.Packages = append(options.Packages, fakeUsersPackage{refs: refs})
	})
}

// displayName is how a ported package calls another package through a
// contract: it imports contracts only, never the provider.
func displayName(ctx context.Context, id int64) (string, error) {
	users, err := contracts.Use[contracts.Users](ctx)
	if err != nil {
		return "", err
	}

	ref, err := users.Find(ctx, id)
	if err != nil {
		return "", err
	}

	return ref.FirstName + " " + ref.LastName, nil
}

func TestProvideAndUseRoundTrip(t *testing.T) {
	ref := contracts.UserRef{ID: 7, Email: "ada@example.test", FirstName: "Ada", LastName: "Lovelace"}
	client := tests.New(t, withFakeUsers(map[int64]contracts.UserRef{ref.ID: ref}))

	users, err := contracts.Use[contracts.Users](client.Context())
	if err != nil {
		t.Fatalf("Use: %v", err)
	}

	got, err := users.Find(client.Context(), ref.ID)
	if err != nil {
		t.Fatalf("Find: %v", err)
	}

	if got != ref {
		t.Errorf("Find = %+v, want %+v", got, ref)
	}
}

// TestUseAnswersTheMissingProviderError ports the missing-provider check:
// Use answers the *contracts.MissingError when no package provides the
// interface. It probes contracts.Categories — the categories package is not
// ported, so no package in the full test application provides it. The probe
// was contracts.Users until the auth package started providing it
// (contracts.Provide[contracts.Users] in auth's Register), which made the
// full application answer a provider for Users.
func TestUseAnswersTheMissingProviderError(t *testing.T) {
	client := tests.New(t)

	_, err := contracts.Use[contracts.Categories](client.Context())
	if err == nil {
		t.Fatal("Use: want an error, got nil")
	}

	var missing *contracts.MissingError
	if !errors.As(err, &missing) {
		t.Fatalf("Use error = %v, want *contracts.MissingError", err)
	}

	if !strings.Contains(missing.Error(), "contracts.Categories") {
		t.Errorf("error = %q, want it to name contracts.Categories", missing.Error())
	}
}

func TestUseWithoutAnApplicationDoesNotPanic(t *testing.T) {
	_, err := contracts.Use[contracts.Users](context.Background())
	if err == nil {
		t.Fatal("Use: want an error, got nil")
	}
}

func TestAFakeServesAConsumer(t *testing.T) {
	ref := contracts.UserRef{ID: 3, Email: "grace@example.test", FirstName: "Grace", LastName: "Hopper"}
	client := tests.New(t, withFakeUsers(map[int64]contracts.UserRef{ref.ID: ref}))

	name, err := displayName(client.Context(), ref.ID)
	if err != nil {
		t.Fatalf("displayName: %v", err)
	}

	if name != "Grace Hopper" {
		t.Errorf("displayName = %q, want %q", name, "Grace Hopper")
	}

	// The same consumer answers the missing-provider error, not a panic,
	// when no package provided the interface.
	bare := tests.New(t)
	if _, err := displayName(bare.Context(), ref.ID); err == nil {
		t.Fatal("displayName: want an error, got nil")
	}
}
