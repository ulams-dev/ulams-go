package auth_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/eventtest"
	"go.laravel.com/hash"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/auth"
	"app/contracts"
	"app/models"
	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
)

// This file proves the auth package's user and authentication services: the
// user create, update and admin patch (the AccountConfirmed dispatch on the
// auto-verified email change), the login (the wrong password fails, the Login
// event fires, the unverified and deactivated accounts are rejected, the
// superadmin's email auto-verifies), the impersonate, the forgot/reset
// password flow (the token is set and cleared), the profile-deletion
// round-trip (the delete_user_token, the soft delete) and the two-tenant
// isolation of the user data through the contracts.Users provider. The
// services are called directly with the tenant-bound context; the dispatched
// events are asserted with eventtest.

// --- helpers ---------------------------------------------------------------

// createServiceUser creates an auth.User in tenant's database with the given
// plain-text password (hashed), verified flag and active flag, and answers it.
// The login and the password tests need a user whose credentials and state
// the test controls.
func createServiceUser(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, name, email, password string, verified, active bool) auth.User {
	t.Helper()

	var user auth.User
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		hashed, err := hash.Make(ctx, password)
		if err != nil {
			return err
		}

		user = auth.User{User: models.User{
			Name:     name,
			Email:    &email,
			Password: hashed,
			IsActive: active,
		}}
		if verified {
			now := time.Now()
			user.EmailVerifiedAt = &now
		}

		if err := model.Create(ctx, &user); err != nil {
			return err
		}

		// The is_active column carries the PHP default true through
		// db:",default": an insert that leaves a false value out gets the
		// database default, so an inactive user needs the explicit update.
		if !active {
			if _, err := db.Exec(ctx, "update users set is_active = false where id = ?", user.ID); err != nil {
				return err
			}
			user.IsActive = false
		}

		return nil
	}); err != nil {
		t.Fatalf("creating the service user: %v", err)
	}

	return user
}

// serviceErrorOf answers the *auth.ServiceError an error carries, reporting
// whether the error is one.
func serviceErrorOf(err error) (*auth.ServiceError, bool) {
	var serviceErr *auth.ServiceError
	ok := errors.As(err, &serviceErr)

	return serviceErr, ok
}

// --- user service tests ----------------------------------------------------

// TestUserServiceCreateVerifiesAndConfirms proves the create: the user is
// stored, the verified flag stamps email_verified_at and dispatches the
// AccountConfirmed event, the way the PHP create marks the email verified.
func TestUserServiceCreateVerifiesAndConfirms(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	dispatched := eventtest.New(client)
	service := auth.NewUserService()

	email := "new@a.test"
	password := "secret"
	dto := auth.UserSaveDto{
		FirstName: "New",
		LastName:  "User",
		Email:     &email,
		Password:  &password,
		IsActive:  true,
		Verified:  true,
	}

	created, err := tenancyRun2(t, client, a, func(ctx context.Context) (auth.User, error) {
		return service.Create(ctx, dto)
	})
	if err != nil {
		t.Fatalf("creating the user: %v", err)
	}
	if created.ID == 0 {
		t.Fatal("Create did not set the user's id")
	}
	if !created.EmailVerified() {
		t.Error("the created user's email is not verified, want it verified")
	}

	dispatched.AssertDispatched(func(e auth.AccountConfirmed) bool {
		return e.User.ID == created.ID
	})
}

// TestUserServiceUpdate proves the update: the DTO's attributes are written
// onto the user and the row keeps its key.
func TestUserServiceUpdate(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	user := createAuthUser(t, client, a, "Alice", "alice@a.test")
	service := auth.NewUserService()

	email := "alice@a.test"
	dto := auth.UserSaveDto{
		FirstName: "Alicia",
		LastName:  "Updated",
		Email:     &email,
		IsActive:  true,
	}

	updated, err := tenancyRun2(t, client, a, func(ctx context.Context) (auth.User, error) {
		return service.Update(ctx, &user, dto)
	})
	if err != nil {
		t.Fatalf("updating the user: %v", err)
	}
	if updated.ID != user.ID {
		t.Errorf("the update changed the id to %d, want %d", updated.ID, user.ID)
	}
	if updated.FirstName != "Alicia" {
		t.Errorf("the user's first_name after the update = %q, want %q", updated.FirstName, "Alicia")
	}
}

// TestUserServicePatchUsingDtoVerifiesEmail proves the admin patch: the
// email_verified flag verifies the user's email and dispatches the
// AccountConfirmed event, the way the PHP patchUsingDto's admin branch does.
func TestUserServicePatchUsingDtoVerifiesEmail(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	user := createAuthUser(t, client, a, "Alice", "alice@a.test")
	dispatched := eventtest.New(client)
	service := auth.NewUserService()

	verified := true
	dto := auth.AdminUserUpdateDto{EmailVerified: &verified}

	updated, err := tenancyRun2(t, client, a, func(ctx context.Context) (auth.User, error) {
		return service.PatchUsingDto(ctx, dto, auth.AdminUserUpdateKeysDto{}, user.ID)
	})
	if err != nil {
		t.Fatalf("patching the user: %v", err)
	}
	if !updated.EmailVerified() {
		t.Error("the user's email is not verified after the patch, want it verified")
	}

	dispatched.AssertDispatched(func(e auth.AccountConfirmed) bool {
		return e.User.ID == user.ID
	})
}

// TestUserServiceLogin proves the login: the correct credentials answer the
// user and dispatch the Login event, and a wrong password fails with the
// invalid-credentials error.
func TestUserServiceLogin(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	user := createServiceUser(t, client, a, "Alice", "alice@a.test", "secret", true, true)
	dispatched := eventtest.New(client)
	service := auth.NewUserService()

	loggedIn, err := tenancyRun2(t, client, a, func(ctx context.Context) (auth.User, error) {
		return service.Login(ctx, "alice@a.test", "secret")
	})
	if err != nil {
		t.Fatalf("logging in: %v", err)
	}
	if loggedIn.ID != user.ID {
		t.Errorf("the logged-in user = %d, want %d", loggedIn.ID, user.ID)
	}
	dispatched.AssertDispatched(func(e auth.LoginEvent) bool {
		return e.User.ID == user.ID
	})

	// A wrong password fails with the invalid-credentials error.
	_, err = tenancyRun2(t, client, a, func(ctx context.Context) (auth.User, error) {
		return service.Login(ctx, "alice@a.test", "wrong")
	})
	serviceErr, ok := serviceErrorOf(err)
	if !ok || serviceErr.Message != "Invalid credentials" {
		t.Errorf("the wrong-password login error = %v, want the invalid-credentials error", err)
	}
}

// TestUserServiceLoginRejectsUnverifiedAndDeactivated proves the login's
// guards: an unverified account answers the email-not-validated error and a
// deactivated one the deactivated error.
func TestUserServiceLoginRejectsUnverifiedAndDeactivated(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	createServiceUser(t, client, a, "Unverified", "unverified@a.test", "secret", false, true)
	createServiceUser(t, client, a, "Deactivated", "deactivated@a.test", "secret", true, false)

	service := auth.NewUserService()

	_, err := tenancyRun2(t, client, a, func(ctx context.Context) (auth.User, error) {
		return service.Login(ctx, "unverified@a.test", "secret")
	})
	serviceErr, ok := serviceErrorOf(err)
	if !ok || serviceErr.Message != "Email not validated" {
		t.Errorf("the unverified login error = %v, want the email-not-validated error", err)
	}

	_, err = tenancyRun2(t, client, a, func(ctx context.Context) (auth.User, error) {
		return service.Login(ctx, "deactivated@a.test", "secret")
	})
	serviceErr, ok = serviceErrorOf(err)
	if !ok || serviceErr.Message != "User account has been deactivated" {
		t.Errorf("the deactivated login error = %v, want the deactivated error", err)
	}
}

// TestUserServiceLoginAutoVerifiesSuperadmin proves the login's superadmin
// branch: an unverified superadmin email turns verified on login and
// dispatches the AccountConfirmed event, the PHP checkIfSuperadmin branch.
func TestUserServiceLoginAutoVerifiesSuperadmin(t *testing.T) {
	// The auth package reads AUTH_SUPERADMIN_EMAIL from the environment at
	// registration; the process environment is what every registration — the
	// test app's and the bootstrap migrations' — reads, so the test sets it
	// there rather than through a laraveltest.Env option.
	t.Setenv("AUTH_SUPERADMIN_EMAIL", "super@a.test")
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	user := createServiceUser(t, client, a, "Super", "super@a.test", "secret", false, true)
	dispatched := eventtest.New(client)
	service := auth.NewUserService()

	loggedIn, err := tenancyRun2(t, client, a, func(ctx context.Context) (auth.User, error) {
		return service.Login(ctx, "super@a.test", "secret")
	})
	if err != nil {
		t.Fatalf("logging in as the superadmin: %v", err)
	}
	if !loggedIn.EmailVerified() {
		t.Error("the superadmin's email is not verified after the login, want it auto-verified")
	}

	dispatched.AssertDispatched(func(e auth.AccountConfirmed) bool {
		return e.User.ID == user.ID
	})
}

// TestUserServiceImpersonate proves the impersonate: the user with the id is
// answered and the Impersonate event fires; an absent id answers the
// not-found error.
func TestUserServiceImpersonate(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	user := createAuthUser(t, client, a, "Alice", "alice@a.test")
	dispatched := eventtest.New(client)
	service := auth.NewUserService()

	impersonated, err := tenancyRun2(t, client, a, func(ctx context.Context) (auth.User, error) {
		return service.Impersonate(ctx, user.ID)
	})
	if err != nil {
		t.Fatalf("impersonating: %v", err)
	}
	if impersonated.ID != user.ID {
		t.Errorf("the impersonated user = %d, want %d", impersonated.ID, user.ID)
	}
	dispatched.AssertDispatched(func(e auth.ImpersonateEvent) bool {
		return e.User.ID == user.ID
	})

	_, err = tenancyRun2(t, client, a, func(ctx context.Context) (auth.User, error) {
		return service.Impersonate(ctx, 999999)
	})
	if err == nil {
		t.Error("impersonating an absent id succeeded, want the not-found error")
	}
}

// TestUserServiceProfileDeletion proves the profile-deletion round-trip: the
// initProfileDeletion stores the encrypted deletion token and dispatches the
// AccountDeletionRequested event, and the confirmDeletionProfile verifies the
// token and soft-deletes the user; a wrong token fails with the 401 error.
func TestUserServiceProfileDeletion(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	user := createAuthUser(t, client, a, "Alice", "alice@a.test")
	dispatched := eventtest.New(client)
	service := auth.NewUserService()

	var initiated *auth.User
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		initiated, err = service.InitProfileDeletion(ctx, &user, "https://return.url")
		return err
	}); err != nil {
		t.Fatalf("initProfileDeletion: %v", err)
	}
	if initiated.DeleteUserToken == nil || *initiated.DeleteUserToken == "" {
		t.Fatal("initProfileDeletion did not store the deletion token")
	}

	dispatched.AssertDispatched(func(e auth.AccountDeletionRequested) bool {
		return e.User.ID == user.ID && e.Token == *initiated.DeleteUserToken && e.ReturnURL == "https://return.url"
	})

	// The confirmation with the stored token soft-deletes the user.
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		return service.ConfirmDeletionProfile(ctx, user.ID, *initiated.DeleteUserToken)
	}); err != nil {
		t.Fatalf("confirmDeletionProfile: %v", err)
	}

	trashed, err := tenancyRun2(t, client, a, func(ctx context.Context) (int, error) {
		return db.SelectOne[int](ctx, "select count(*) from users where id = ? and deleted_at is not null", user.ID)
	})
	if err != nil {
		t.Fatalf("counting the trashed user: %v", err)
	}
	if trashed != 1 {
		t.Errorf("the user's deleted_at count = %d after the confirmation, want 1 (the soft delete)", trashed)
	}

	// A wrong token fails with the 401 deletion-token error.
	other := createAuthUser(t, client, a, "Bob", "bob@a.test")
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		_, err := service.InitProfileDeletion(ctx, &other, "")
		return err
	}); err != nil {
		t.Fatalf("initProfileDeletion for the second user: %v", err)
	}

	err = tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		return service.ConfirmDeletionProfile(ctx, other.ID, "not-the-token")
	})
	serviceErr, ok := serviceErrorOf(err)
	if !ok || serviceErr.Status != 401 {
		t.Errorf("the wrong-token confirmation error = %v, want the 401 deletion-token error", err)
	}
}

// --- auth service tests ----------------------------------------------------

// TestAuthServiceForgotPassword proves the forgotPassword: a known email
// dispatches the ForgotPassword event with the return URL, and an unknown
// email answers no error (the timing equalisation).
func TestAuthServiceForgotPassword(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	user := createAuthUser(t, client, a, "Alice", "alice@a.test")
	dispatched := eventtest.New(client)
	service := auth.NewAuthService()

	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		return service.ForgotPassword(ctx, "alice@a.test", "https://return.url")
	}); err != nil {
		t.Fatalf("forgotPassword: %v", err)
	}
	dispatched.AssertDispatched(func(e auth.ForgotPasswordEvent) bool {
		return e.User.ID == user.ID && e.ReturnURL == "https://return.url"
	})

	// An unknown email answers no error, the PHP timing equalisation.
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		return service.ForgotPassword(ctx, "nobody@a.test", "")
	}); err != nil {
		t.Errorf("forgotPassword for an unknown email = %v, want no error", err)
	}
}

// TestAuthServiceResetPassword proves the resetPassword: the token is set,
// the reset changes the password, clears the token and dispatches the
// ResetPassword event; a wrong token fails with the 401 error.
func TestAuthServiceResetPassword(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	user := createAuthUser(t, client, a, "Alice", "alice@a.test")

	// Set the password reset token the way the CreatePasswordResetToken
	// listener (task 101308) would.
	resetToken := "reset-token-123"
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		_, err := db.Exec(ctx, "update users set password_reset_token = ? where id = ?", resetToken, user.ID)
		return err
	}); err != nil {
		t.Fatalf("setting the reset token: %v", err)
	}

	dispatched := eventtest.New(client)
	service := auth.NewAuthService()

	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		return service.ResetPassword(ctx, "alice@a.test", resetToken, "new-secret")
	}); err != nil {
		t.Fatalf("resetPassword: %v", err)
	}

	var stored auth.User
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var inner error
		stored, inner = model.Query[auth.User]().Find(ctx, user.ID)
		return inner
	}); err != nil {
		t.Fatalf("reading the user back: %v", err)
	}
	if !hash.Check("new-secret", stored.Password) {
		t.Error("the stored password does not verify against new-secret")
	}
	if stored.PasswordResetToken != nil {
		t.Errorf("the password_reset_token = %q after the reset, want it cleared", *stored.PasswordResetToken)
	}
	dispatched.AssertDispatched(func(e auth.ResetPasswordEvent) bool {
		return e.User.ID == user.ID
	})

	// A wrong token fails with the 401 error.
	err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		return service.ResetPassword(ctx, "alice@a.test", "wrong-token", "another")
	})
	serviceErr, ok := serviceErrorOf(err)
	if !ok || serviceErr.Message != "Wrong password reset token" {
		t.Errorf("the wrong-token reset error = %v, want the wrong-token error", err)
	}
}

// --- two-tenant isolation --------------------------------------------------

// TestUserServiceTwoTenantIsolation is the isolation test: a user created in
// tenant a is found by the contracts.Users provider in tenant a and not found
// in tenant b.
func TestUserServiceTwoTenantIsolation(t *testing.T) {
	client := tests.New(t)
	a, b := tenancytest.TwoTenants(t, client)

	user := createAuthUser(t, client, a, "Alice", "alice@a.test")

	users, err := contracts.Use[contracts.Users](client.Context())
	if err != nil {
		t.Fatalf("resolving the contracts.Users provider: %v", err)
	}

	ref, err := tenancyRun2(t, client, a, func(ctx context.Context) (contracts.UserRef, error) {
		return users.Find(ctx, user.ID)
	})
	if err != nil {
		t.Fatalf("finding the user in tenant a: %v", err)
	}
	if ref.ID != user.ID {
		t.Errorf("the user ref = %+v, want the user %d", ref, user.ID)
	}

	// The same id is not found in tenant b's database.
	_, err = tenancyRun2(t, client, b, func(ctx context.Context) (contracts.UserRef, error) {
		return users.Find(ctx, user.ID)
	})
	if err == nil {
		t.Error("finding the tenant a user in tenant b succeeded, want the not-found error")
	}
}