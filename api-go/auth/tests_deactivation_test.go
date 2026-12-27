package auth_test

import (
	"context"
	"fmt"
	"net/http"
	"testing"
	"time"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/auth"
	"app/compat"
	"app/tenancy"
	"app/tenancy/tenancytest"
)

// This file ports api/packages/auth/tests/API/DeactivationRevokesTokensTest.php
// (89 lines, 4 methods) 1:1: deactivating or deleting a user ends every
// session and token of theirs (ADR 0121). The RevokeUserTokens listener
// (listeners.go) revokes the user's Passport tokens and clears their
// approved-but-uncollected device login; the AccountBlocked event fires on the
// is_active false transition and the AccountDeleted event on the soft delete.
//
// The PHP tests trigger the deactivation through the admin HTTP endpoint (the
// first test) and through direct Eloquent operations ($user->update(),
// $user->delete()) for the rest; the Go port carries the admin endpoint for
// the first and the model.Update / compat.SoftDelete calls for the others, the
// way the framework's model-event bridges fire the listeners. The PHP
// createToken() calls map onto the Go issueProfileToken / issueScopedToken
// helpers, which issue real Passport tokens the auth middleware resolves. The
// tests carry no eventtest fake, so the in-process RevokeUserTokens listener
// runs for real.

// TestDeactivationRevokesEveryTokenOfTheUserAndOnlyHis ports
// DeactivationRevokesTokensTest::testDeactivationRevokesEveryTokenOfTheUserAndOnlyHis:
// an admin deactivating a user revokes every one of their tokens — the login
// token and the scoped token alike — and leaves the other users' tokens live.
func TestDeactivationRevokesEveryTokenOfTheUserAndOnlyHis(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	_, adminToken := setupAdminUsersTenant(t, client, &a)

	target := createServiceUser(t, client, a, "Target", "target@a.test", "secret", true, true)
	// The Me endpoint's UserPolicy@view (self) branch checks the
	// user_read_self permission; the PHP test's makeStudent carries it.
	grantPolicyPermission(t, client, a, &target.User, string(auth.PermissionUserReadSelf))
	login := issueProfileToken(t, client, a, &target.User)
	scoped := issueScopedToken(t, client, a, &target.User, []string{"courses:read"}, "agent", nil, nil, nil)

	other := createServiceUser(t, client, a, "Other", "other@a.test", "secret", true, true)
	grantPolicyPermission(t, client, a, &other.User, string(auth.PermissionUserReadSelf))
	otherToken := issueProfileToken(t, client, a, &other.User)

	// The target's tokens work before the deactivation.
	client.Do(apiRequest(http.MethodGet, "/api/profile/me", tenancytest.HostA, "Bearer "+login, nil)).AssertOK()
	client.Do(apiRequest(http.MethodGet, "/api/profile/me", tenancytest.HostA, "Bearer "+scoped, nil)).AssertOK()

	// The admin deactivates the target.
	blocked := client.Do(apiRequest(http.MethodPut, fmt.Sprintf("/api/admin/users/%d", target.ID), tenancytest.HostA, "Bearer "+adminToken, map[string]any{
		"first_name": "Target",
		"last_name":  "User",
		"is_active":  false,
	}))
	blocked.AssertOK()

	// Every one of the target's tokens is revoked; the other's stay live.
	if count := countLiveTokens(t, client, a, target.ID); count != 0 {
		t.Errorf("the target's live tokens = %d, want 0", count)
	}
	if count := countLiveTokens(t, client, a, other.ID); count != 1 {
		t.Errorf("the other's live tokens = %d, want 1", count)
	}

	// The target's tokens are refused; the other's still work.
	client.Do(apiRequest(http.MethodGet, "/api/profile/me", tenancytest.HostA, "Bearer "+login, nil)).AssertUnauthorized()
	client.Do(apiRequest(http.MethodGet, "/api/profile/me", tenancytest.HostA, "Bearer "+scoped, nil)).AssertUnauthorized()
	client.Do(apiRequest(http.MethodGet, "/api/profile/me", tenancytest.HostA, "Bearer "+otherToken, nil)).AssertOK()
}

// TestReactivatingDoesNotBringOldTokensBack ports
// DeactivationRevokesTokensTest::testReactivatingDoesNotBringOldTokensBack:
// deactivating then reactivating a user does not bring the old tokens back —
// they stay revoked.
func TestReactivatingDoesNotBringOldTokensBack(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	setupUserTokensTenant(t, client, &a)

	user := createServiceUser(t, client, a, "Sam", "sam@a.test", "secret", true, true)
	token := issueProfileToken(t, client, a, &user.User)

	// Deactivate, then reactivate.
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		if err := model.Update(ctx, &user, db.Values{"is_active": false}); err != nil {
			return err
		}

		return model.Update(ctx, &user, db.Values{"is_active": true})
	}); err != nil {
		t.Fatalf("deactivating and reactivating the user: %v", err)
	}

	// The old token stays revoked.
	client.Do(apiRequest(http.MethodGet, "/api/profile/me", tenancytest.HostA, "Bearer "+token, nil)).AssertUnauthorized()
}

// TestDeletingAUserRevokesTheirTokens ports
// DeactivationRevokesTokensTest::testDeletingAUserRevokesTheirTokens:
// deleting a user revokes their tokens and their session ends.
func TestDeletingAUserRevokesTheirTokens(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	setupUserTokensTenant(t, client, &a)

	user := createServiceUser(t, client, a, "Sam", "sam@a.test", "secret", true, true)
	token := issueProfileToken(t, client, a, &user.User)

	// The soft delete fires the AccountDeleted event and its listeners.
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		return compat.SoftDelete(ctx, &user)
	}); err != nil {
		t.Fatalf("deleting the user: %v", err)
	}

	if count := countLiveTokens(t, client, a, user.ID); count != 0 {
		t.Errorf("the live tokens = %d, want 0", count)
	}

	client.Do(apiRequest(http.MethodGet, "/api/profile/me", tenancytest.HostA, "Bearer "+token, nil)).AssertUnauthorized()
}

// TestDeactivationClearsAnApprovedButUncollectedDeviceLogin ports
// DeactivationRevokesTokensTest::testDeactivationClearsAnApprovedButUncollectedDeviceLogin:
// deactivating a user clears their approved-but-uncollected device login — the
// encrypted credential goes and the row expires.
func TestDeactivationClearsAnApprovedButUncollectedDeviceLogin(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	setupUserTokensTenant(t, client, &a)

	user := createServiceUser(t, client, a, "Sam", "sam@a.test", "secret", true, true)

	// An approved but uncollected device login.
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		authorization := auth.DeviceAuthorization{
			DeviceCodeHash:       "hash-" + fmt.Sprint(user.ID),
			UserCodeHash:         "code-" + fmt.Sprint(user.ID),
			ClientName:           "ulams cli",
			Status:               auth.DeviceAuthorizationApproved,
			UserID:               &user.ID,
			AccessTokenEncrypted: &crypt.Encrypted[string]{Value: "secret"},
			ExpiresAt:            time.Now().Add(5 * time.Minute),
		}

		return model.Create(ctx, &authorization)
	}); err != nil {
		t.Fatalf("creating the device authorization: %v", err)
	}

	// Deactivate.
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		return model.Update(ctx, &user, db.Values{"is_active": false})
	}); err != nil {
		t.Fatalf("deactivating the user: %v", err)
	}

	// The device login is cleared: no credential, status expired.
	var row auth.DeviceAuthorization
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		row, err = model.Query[auth.DeviceAuthorization]().WhereEq("user_id", user.ID).First(ctx)
		return err
	}); err != nil {
		t.Fatalf("reading the device authorization: %v", err)
	}
	if row.AccessTokenEncrypted != nil {
		t.Error("the device login keeps its credential, want it cleared")
	}
	if row.Status != auth.DeviceAuthorizationExpired {
		t.Errorf("the status = %q, want expired", row.Status)
	}
}