package auth_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"go.laravel.com/db"
	"go.laravel.com/event"
	"go.laravel.com/hash"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/notificationtest"

	"app/auth"
	"app/compat"
	"app/models"
	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
)

// This file proves the auth package's listeners (listeners.go): the
// model-event bridges dispatch AccountDeleted and AccountBlocked the way the
// PHP User model's boot hooks do, the two durable mail listeners queue the
// verification and reset mails, and the four in-process listeners revoke the
// tokens, anonymise the email, remove the social accounts and mask the user
// data the way the PHP listeners do. The two-tenant check at the end proves
// the listener data of tenant a is invisible to tenant b.

// --- helpers ---------------------------------------------------------------

// newListenerUser creates a user with the hashed password in tenant's
// database and answers it.
func newListenerUser(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, email, password string) auth.User {
	t.Helper()

	var user auth.User
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		hashed, err := hash.Make(ctx, password)
		if err != nil {
			return err
		}

		user = auth.User{User: models.User{
			FirstName: "Legacy",
			LastName:  "User",
			Email:     &email,
			Password:  hashed,
			IsActive:  true,
		}}

		return model.Create(ctx, &user)
	}); err != nil {
		t.Fatalf("creating the listener user: %v", err)
	}

	return user
}

// createAccessTokenRows writes an unrevoked oauth_access_tokens row for the
// user and the oauth_refresh_tokens row that belongs to it, and answers the
// token id.
func createAccessTokenRows(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, userID int64) string {
	t.Helper()

	tokenID := uuid.NewString()

	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		if err := db.Table("oauth_access_tokens").Insert(ctx, db.Values{
			"id":         tokenID,
			"user_id":    userID,
			"client_id":  uuid.NewString(),
			"revoked":    false,
			"created_at": time.Now(),
			"updated_at": time.Now(),
		}); err != nil {
			return err
		}

		return db.Table("oauth_refresh_tokens").Insert(ctx, db.Values{
			"id":              uuid.NewString(),
			"access_token_id": tokenID,
			"revoked":         false,
			"expires_at":      time.Now().Add(time.Hour),
		})
	}); err != nil {
		t.Fatalf("creating the access token rows: %v", err)
	}

	return tokenID
}

// createSocialAccount links a social account to the user.
func createSocialAccount(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, userID int64) {
	t.Helper()

	account := auth.SocialAccount{
		UserID:     userID,
		Provider:   "google",
		ProviderID: "google-" + uuid.NewString(),
	}

	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		return model.Create(ctx, &account)
	}); err != nil {
		t.Fatalf("creating the social account: %v", err)
	}
}

// createDeviceAuthorization writes a device authorization for the user.
func createDeviceAuthorization(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, userID int64, status string, withToken bool) {
	t.Helper()

	authorization := auth.DeviceAuthorization{
		DeviceCodeHash: "hash-" + uuid.NewString(),
		UserCodeHash:   "code-" + uuid.NewString(),
		ClientName:     "cli",
		Status:         status,
		UserID:         &userID,
		ExpiresAt:      time.Now().Add(time.Hour),
	}
	if withToken {
		tokenID := uuid.NewString()
		authorization.TokenID = &tokenID
	}

	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		return model.Create(ctx, &authorization)
	}); err != nil {
		t.Fatalf("creating the device authorization: %v", err)
	}
}

// --- the model-event bridges --------------------------------------------------

// TestAccountDeletedEventFiresOnSoftDelete proves the PHP User model's
// deleting hook: soft-deleting a user dispatches AccountDeleted, and the
// AccountDeleted listeners run — the tokens are revoked, the social account
// is removed, the email is anonymised and the user data is masked.
func TestAccountDeletedEventFiresOnSoftDelete(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	user := newListenerUser(t, client, a, "delete.me@a.test", "secret")
	tokenID := createAccessTokenRows(t, client, a, user.ID)
	createSocialAccount(t, client, a, user.ID)

	originalEmail := "delete.me@a.test"
	originalFirstName := user.FirstName

	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		return compat.SoftDelete(ctx, &user)
	}); err != nil {
		t.Fatalf("soft-deleting the user: %v", err)
	}

	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		// The tokens are revoked, the PHP RevokeUserTokens listener.
		revoked, err := db.Table("oauth_access_tokens").
			WhereEq("id", tokenID).
			Value[bool](ctx, "revoked")
		if err != nil {
			return err
		}
		if !revoked {
			t.Error("the access token is not revoked, want it revoked")
		}

		refreshRevoked, err := db.Table("oauth_refresh_tokens").
			WhereEq("access_token_id", tokenID).
			Value[bool](ctx, "revoked")
		if err != nil {
			return err
		}
		if !refreshRevoked {
			t.Error("the refresh token is not revoked, want it revoked")
		}

		// The social account is removed, the PHP RemoveUserSocialAccounts.
		count, err := model.Query[auth.SocialAccount]().WhereEq("user_id", user.ID).Count(ctx)
		if err != nil {
			return err
		}
		if count != 0 {
			t.Errorf("the social account survived, want it removed (count %d)", count)
		}

		// The email is anonymised and then masked, the PHP
		// EmailAnonymisation and MaskUserData listeners: the original
		// address is gone.
		fresh, err := model.Find[auth.User](ctx, user.ID)
		if err != nil {
			return err
		}
		if fresh.Email != nil && *fresh.Email == originalEmail {
			t.Error("the email kept its original value, want it anonymised and masked")
		}

		// The user data is masked, the PHP MaskUserData: the first name
		// changed and the timestamps, gender and password stayed.
		if fresh.FirstName == originalFirstName {
			t.Error("the first name was not masked")
		}
		if fresh.Password == "" {
			t.Error("the password was masked, want it kept")
		}
		if fresh.Gender != nil {
			t.Error("the gender was masked, want it kept")
		}

		return nil
	}); err != nil {
		t.Fatalf("checking the deleted user: %v", err)
	}
}

// TestAccountBlockedEventFiresOnDeactivation proves the PHP User model's
// updated hook: turning is_active off dispatches AccountBlocked, and the
// RevokeUserTokens listener revokes the user's tokens.
func TestAccountBlockedEventFiresOnDeactivation(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	user := newListenerUser(t, client, a, "block.me@a.test", "secret")
	tokenID := createAccessTokenRows(t, client, a, user.ID)

	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		return model.Update(ctx, &user, db.Values{"is_active": false})
	}); err != nil {
		t.Fatalf("deactivating the user: %v", err)
	}

	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		revoked, err := db.Table("oauth_access_tokens").
			WhereEq("id", tokenID).
			Value[bool](ctx, "revoked")
		if err != nil {
			return err
		}
		if !revoked {
			t.Error("the access token is not revoked, want it revoked")
		}

		return nil
	}); err != nil {
		t.Fatalf("checking the blocked user: %v", err)
	}
}

// --- the durable mail listeners ------------------------------------------------

// TestSendEmailVerificationNotificationSendsTheMail proves the listener: an
// AccountRegistered event for an unverified user queues the verification
// mail, and a verified user or a switched-off listener queues nothing.
func TestSendEmailVerificationNotificationSendsTheMail(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	sent := notificationtest.New(client)

	user := newListenerUser(t, client, a, "verify.me@a.test", "secret")

	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		return event.Dispatch(ctx, auth.AccountRegistered{User: user.User})
	}); err != nil {
		t.Fatalf("dispatching the registration: %v", err)
	}

	sent.AssertSentTo(&user, func(n notificationtest.Sent[auth.VerifyEmailNotification]) bool {
		return strings.Contains(n.Notification.VerifyURL, "verify-email") &&
			strings.Contains(n.Notification.VerifyURL, "id=") &&
			strings.Contains(n.Notification.VerifyURL, "hash=")
	})

	// The verified user gets no mail, the PHP hasVerifiedEmail guard.
	verified := newListenerUser(t, client, a, "verified@a.test", "secret")
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		return model.Update(ctx, &verified, db.Values{"email_verified_at": time.Now()})
	}); err != nil {
		t.Fatalf("verifying the user: %v", err)
	}

	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		return event.Dispatch(ctx, auth.AccountRegistered{User: verified.User})
	}); err != nil {
		t.Fatalf("dispatching the verified registration: %v", err)
	}

	// The switch takes the listener over, the PHP
	// setRunEventEmailVerification: nothing is sent while it answers false.
	auth.SetRunEventEmailVerification(func() bool { return false })
	t.Cleanup(func() { auth.SetRunEventEmailVerification(nil) })

	switched := newListenerUser(t, client, a, "switched@a.test", "secret")
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		return event.Dispatch(ctx, auth.AccountRegistered{User: switched.User})
	}); err != nil {
		t.Fatalf("dispatching the switched registration: %v", err)
	}

	sent.AssertSentTimes[auth.VerifyEmailNotification](1)
}

// TestCreatePasswordResetTokenStoresTokenAndSendsTheMail proves the
// listener: a ForgotPassword event stores the random 32-character
// password_reset_token and sends the ResetPassword mail carrying the reset
// URL, and the switch takes the listener over.
func TestCreatePasswordResetTokenStoresTokenAndSendsTheMail(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	sent := notificationtest.New(client)

	user := newListenerUser(t, client, a, "reset.me@a.test", "secret")
	returnURL := "https://app.example.test/reset"

	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		return event.Dispatch(ctx, auth.ForgotPasswordEvent{User: user.User, ReturnURL: returnURL})
	}); err != nil {
		t.Fatalf("dispatching the forgot password: %v", err)
	}

	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		fresh, err := model.Find[auth.User](ctx, user.ID)
		if err != nil {
			return err
		}

		if fresh.PasswordResetToken == nil || len(*fresh.PasswordResetToken) != 32 {
			t.Errorf("the password reset token is %v, want a 32-character token", fresh.PasswordResetToken)
		}

		return nil
	}); err != nil {
		t.Fatalf("checking the reset token: %v", err)
	}

	sent.AssertSentTo(&user, func(n notificationtest.Sent[auth.ResetPasswordNotification]) bool {
		return n.Notification.ResetURL != "" &&
			strings.HasPrefix(n.Notification.ResetURL, returnURL) &&
			strings.Contains(n.Notification.ResetURL, "email=reset.me@a.test")
	})

	// The switch takes the listener over, the PHP
	// setRunEventForgotPassword: no token is stored while it answers false.
	auth.SetRunEventForgotPassword(func() bool { return false })
	t.Cleanup(func() { auth.SetRunEventForgotPassword(nil) })

	switched := newListenerUser(t, client, a, "switched.reset@a.test", "secret")
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		return event.Dispatch(ctx, auth.ForgotPasswordEvent{User: switched.User})
	}); err != nil {
		t.Fatalf("dispatching the switched forgot password: %v", err)
	}

	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		fresh, err := model.Find[auth.User](ctx, switched.ID)
		if err != nil {
			return err
		}

		if fresh.PasswordResetToken != nil {
			t.Error("the switched listener stored a token, want none")
		}

		return nil
	}); err != nil {
		t.Fatalf("checking the switched user: %v", err)
	}

	sent.AssertSentTimes[auth.ResetPasswordNotification](1)
}

// --- the two-tenant check ------------------------------------------------------

// TestAuthListenerDataIsIsolatedBetweenTenants proves the tenant isolation
// of the listener data: the tokens, social accounts and audit and usage rows
// of tenant a are invisible to tenant b, and the seeded roles of tenant a do
// not appear in tenant b.
func TestAuthListenerDataIsIsolatedBetweenTenants(t *testing.T) {
	client := tests.New(t)
	a, b := tenancytest.TwoTenants(t, client)

	userA := newListenerUser(t, client, a, "isolate.a@a.test", "secret")
	tokenID := createAccessTokenRows(t, client, a, userA.ID)
	createSocialAccount(t, client, a, userA.ID)

	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		if err := auth.SeedAuthPermissions(ctx); err != nil {
			return err
		}

		// The audit and usage rows the prune commands delete. The usage
		// row's token_id points at the access token the test created.
		if err := db.Table("agent_audit_log").Insert(ctx,
			db.Values{"method": "GET", "path": "/api/isolate", "status": 200, "created_at": time.Now()},
		); err != nil {
			return err
		}

		return db.Table("api_token_usage_daily").Insert(ctx,
			db.Values{"token_id": tokenID, "day": time.Now().Format("2006-01-02"), "requests": 1, "created_at": time.Now(), "updated_at": time.Now()},
		)
	}); err != nil {
		t.Fatalf("seeding tenant a: %v", err)
	}

	// Tenant a carries the user, the token, the social account and the
	// seeded roles.
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		count, err := model.Query[auth.SocialAccount]().WhereEq("user_id", userA.ID).Count(ctx)
		if err != nil || count != 1 {
			t.Errorf("tenant a social accounts = %d, %v; want 1", count, err)
		}

		roles, err := db.Table("roles").WhereEq("guard_name", "api").Count(ctx)
		if err != nil || roles != 3 {
			t.Errorf("tenant a roles = %d, %v; want 3", roles, err)
		}

		audit, err := db.Table("agent_audit_log").WhereEq("path", "/api/isolate").Count(ctx)
		if err != nil || audit != 1 {
			t.Errorf("tenant a audit rows = %d, %v; want 1", audit, err)
		}

		usage, err := db.Table("api_token_usage_daily").WhereEq("token_id", tokenID).Count(ctx)
		if err != nil || usage != 1 {
			t.Errorf("tenant a usage rows = %d, %v; want 1", usage, err)
		}

		return nil
	}); err != nil {
		t.Fatalf("checking tenant a: %v", err)
	}

	// Tenant b sees none of it.
	if err := tenancy.Run(client.Context(), b, func(ctx context.Context) error {
		count, err := model.Query[auth.SocialAccount]().WhereEq("user_id", userA.ID).Count(ctx)
		if err != nil || count != 0 {
			t.Errorf("tenant b social accounts = %d, %v; want 0", count, err)
		}

		tokens, err := db.Table("oauth_access_tokens").WhereEq("id", tokenID).Count(ctx)
		if err != nil || tokens != 0 {
			t.Errorf("tenant b tokens = %d, %v; want 0", tokens, err)
		}

		roles, err := db.Table("roles").WhereEq("name", "admin").Count(ctx)
		if err != nil || roles != 0 {
			t.Errorf("tenant b admin roles = %d, %v; want 0", roles, err)
		}

		audit, err := db.Table("agent_audit_log").WhereEq("path", "/api/isolate").Count(ctx)
		if err != nil || audit != 0 {
			t.Errorf("tenant b audit rows = %d, %v; want 0", audit, err)
		}

		usage, err := db.Table("api_token_usage_daily").WhereEq("token_id", tokenID).Count(ctx)
		if err != nil || usage != 0 {
			t.Errorf("tenant b usage rows = %d, %v; want 0", usage, err)
		}

		return nil
	}); err != nil {
		t.Fatalf("checking tenant b: %v", err)
	}
}

