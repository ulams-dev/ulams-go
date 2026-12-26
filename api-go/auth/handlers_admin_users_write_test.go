package auth_test

import (
	"context"
	"fmt"
	"net/http"
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/eventtest"
	"go.laravel.com/model"

	"app/auth"
	"app/tenancy/tenancytest"
)

// This file ports the admin user update and delete handler tests (task
// 101327): the partial update (UserController@partialUpdateUser), the full
// update (@updateUser) and the delete (@deleteUser) behind the admin user
// routes. It covers the behaviour the PHP UserApiTest asserts for these
// routes — the partial update writing only the keys the request carried,
// the full update's required names, the email_verified flag firing
// AccountConfirmed, the soft delete firing AccountDeleted and the
// UserNotFoundException's 422 — plus the two-tenant isolation test every
// new endpoint gets. The full 1:1 port of tests/API/Admin/UserApiTest.php
// lands in task 101335.
//
// The categories and model-fields packages are not ported, so the tests
// fake them through the contracts registry (the handlerClient helper); the
// additional-fields steps are then no-ops.

// --- PATCH api/admin/users/{id} ------------------------------------------------

// TestAdminUsersPartialUpdate ports UserController@partialUpdateUser: the
// admin writes only the columns the request carried (the keys change), the
// absent columns keep their value, a null email answers the 422, a missing
// user answers the UserNotFoundException's 422 and a user without
// user_update is refused.
func TestAdminUsersPartialUpdate(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	setupUserTokensTenant(t, client, &a)

	admin, adminToken := newUserTokenUser(t, client, a, "Admin", "admin@a.test")
	grantPolicyPermission(t, client, a, &admin, string(auth.PermissionUserUpdate))

	// The target carries a first and a last name, so the partial update's
	// keys-change semantics are observable.
	target := createServiceUser(t, client, a, "Target", "target@a.test", "secret", true, true)
	tenancyRun(t, client, a, func(ctx context.Context) error {
		return model.Update(ctx, &target, db.Values{"first_name": "Old", "last_name": "Name"})
	})

	// The partial update: only the first name changes, the last name the
	// request left out keeps its value.
	res := client.Do(apiRequest(http.MethodPatch, fmt.Sprintf("/api/admin/users/%d", target.ID), tenancytest.HostA, "Bearer "+adminToken, map[string]any{
		"first_name": "New",
	}))
	res.AssertOK()

	updated := res.JSON[userEnvelope]()
	if !updated.Success {
		t.Errorf("the update's success = %v, want true", updated.Success)
	}
	if updated.Message != "Updated user" {
		t.Errorf("the update's message = %q, want %q", updated.Message, "Updated user")
	}
	if updated.Data["first_name"] != "New" {
		t.Errorf("the updated user's first_name = %v, want New", updated.Data["first_name"])
	}
	if updated.Data["last_name"] != "Name" {
		t.Errorf("the updated user's last_name = %v, want the untouched Name", updated.Data["last_name"])
	}
	if updated.Data["email"] != "target@a.test" {
		t.Errorf("the updated user's email = %v, want the untouched target@a.test", updated.Data["email"])
	}

	// The email change: a new email lands, the unique rule ignores the
	// route user's own row.
	emailRes := client.Do(apiRequest(http.MethodPatch, fmt.Sprintf("/api/admin/users/%d", target.ID), tenancytest.HostA, "Bearer "+adminToken, map[string]any{
		"email": "new@a.test",
	}))
	emailRes.AssertOK()

	if emailRes.JSON[userEnvelope]().Data["email"] != "new@a.test" {
		t.Errorf("the updated user's email = %v, want new@a.test", emailRes.JSON[userEnvelope]().Data["email"])
	}

	// The null email: the PHP 'sometimes, required' pair answers the 422
	// (the PHP test testCanNotSetEmailToNull).
	nullEmail := client.Do(apiRequest(http.MethodPatch, fmt.Sprintf("/api/admin/users/%d", target.ID), tenancytest.HostA, "Bearer "+adminToken, map[string]any{
		"email": nil,
	}))
	nullEmail.AssertUnprocessable()
	nullEmail.AssertJSONPathWhere("errors.email", func(messages []string) bool { return len(messages) > 0 })

	// The missing user: the PHP UserNotFoundException's 422.
	missing := client.Do(apiRequest(http.MethodPatch, "/api/admin/users/999999", tenancytest.HostA, "Bearer "+adminToken, map[string]any{
		"first_name": "Ghost",
	}))
	missing.AssertUnprocessable()
	missing.AssertJSONPath("message", "User Not Found")

	// The permission: a user without user_update is refused.
	_, plainToken := newUserTokenUser(t, client, a, "Plain", "plain@a.test")

	refused := client.Do(apiRequest(http.MethodPatch, fmt.Sprintf("/api/admin/users/%d", target.ID), tenancytest.HostA, "Bearer "+plainToken, map[string]any{
		"first_name": "Nope",
	}))
	refused.AssertForbidden()
}

// --- PUT api/admin/users/{id} --------------------------------------------------

// TestAdminUsersFullUpdate ports UserController@updateUser: the admin
// writes the user's fields, the first and last name are required on PUT,
// the email_verified flag verifies the account and fires AccountConfirmed,
// a null email answers the 422 and a user without user_update is refused.
func TestAdminUsersFullUpdate(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	setupUserTokensTenant(t, client, &a)

	admin, adminToken := newUserTokenUser(t, client, a, "Admin", "admin@a.test")
	grantPolicyPermission(t, client, a, &admin, string(auth.PermissionUserUpdate))

	// The full update: the fields change, the email the request left out
	// keeps its value.
	target := createServiceUser(t, client, a, "Target", "target@a.test", "secret", true, true)

	res := client.Do(apiRequest(http.MethodPut, fmt.Sprintf("/api/admin/users/%d", target.ID), tenancytest.HostA, "Bearer "+adminToken, map[string]any{
		"first_name": "New",
		"last_name":  "Name",
		"phone":      "+48600600600",
	}))
	res.AssertOK()

	updated := res.JSON[userEnvelope]()
	if !updated.Success {
		t.Errorf("the update's success = %v, want true", updated.Success)
	}
	if updated.Message != "Updated user" {
		t.Errorf("the update's message = %q, want %q", updated.Message, "Updated user")
	}
	if updated.Data["first_name"] != "New" {
		t.Errorf("the updated user's first_name = %v, want New", updated.Data["first_name"])
	}
	if updated.Data["last_name"] != "Name" {
		t.Errorf("the updated user's last_name = %v, want Name", updated.Data["last_name"])
	}
	if updated.Data["email"] != "target@a.test" {
		t.Errorf("the updated user's email = %v, want the untouched target@a.test", updated.Data["email"])
	}

	// The required names: a PUT without the last name answers the 422 the
	// PHP requiredIfPut() rule does (testFailValidationTryingToPutUser...).
	noLastName := client.Do(apiRequest(http.MethodPut, fmt.Sprintf("/api/admin/users/%d", target.ID), tenancytest.HostA, "Bearer "+adminToken, map[string]any{
		"first_name": "New",
	}))
	noLastName.AssertUnprocessable()
	noLastName.AssertJSONPathWhere("errors.last_name", func(messages []string) bool { return len(messages) > 0 })

	// The null email answers the 422 (testCanNotSetEmailToNull).
	nullEmail := client.Do(apiRequest(http.MethodPut, fmt.Sprintf("/api/admin/users/%d", target.ID), tenancytest.HostA, "Bearer "+adminToken, map[string]any{
		"first_name": "New",
		"last_name":  "Name",
		"email":      nil,
	}))
	nullEmail.AssertUnprocessable()
	nullEmail.AssertJSONPathWhere("errors.email", func(messages []string) bool { return len(messages) > 0 })

	// The permission: a user without user_update is refused.
	_, plainToken := newUserTokenUser(t, client, a, "Plain", "plain@a.test")

	refused := client.Do(apiRequest(http.MethodPut, fmt.Sprintf("/api/admin/users/%d", target.ID), tenancytest.HostA, "Bearer "+plainToken, map[string]any{
		"first_name": "Nope",
		"last_name":  "Nope",
	}))
	refused.AssertForbidden()
}

// TestAdminUsersVerifyFiresAccountConfirmed ports the PHP testVerifyUser:
// an admin update that turns the email_verified flag on verifies the
// account and fires the AccountConfirmed event.
func TestAdminUsersVerifyFiresAccountConfirmed(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	setupUserTokensTenant(t, client, &a)

	admin, adminToken := newUserTokenUser(t, client, a, "Admin", "admin@a.test")
	grantPolicyPermission(t, client, a, &admin, string(auth.PermissionUserUpdate))

	// The target is unverified, so the flag turns its email verified.
	target := createServiceUser(t, client, a, "Target", "target@a.test", "secret", false, true)

	// The fake records AccountConfirmed only; every other event still runs
	// its listeners.
	dispatched := eventtest.New(client, eventtest.Only(auth.AccountConfirmed{}))

	res := client.Do(apiRequest(http.MethodPut, fmt.Sprintf("/api/admin/users/%d", target.ID), tenancytest.HostA, "Bearer "+adminToken, map[string]any{
		"first_name":     "Target",
		"last_name":      "Verified",
		"email_verified": true,
	}))
	res.AssertOK()

	// The AccountConfirmed event fires for the verified account.
	dispatched.AssertDispatched(func(e auth.AccountConfirmed) bool {
		return e.User.Email != nil && *e.User.Email == "target@a.test"
	})

	// The account holds its verified timestamp.
	var verified bool
	tenancyRun(t, client, a, func(ctx context.Context) error {
		row, err := model.Query[auth.User]().WhereEq("id", target.ID).First(ctx)
		if err != nil {
			return err
		}

		verified = row.EmailVerifiedAt != nil

		return nil
	})
	if !verified {
		t.Errorf("the verified user's email_verified_at = nil, want a timestamp")
	}
}

// --- DELETE api/admin/users/{id} -----------------------------------------------

// TestAdminUsersDelete ports UserController@deleteUser and the PHP tests
// testDeleteUser and testDeleteUserDispatchEvent: the admin's delete
// soft-deletes the user, fires the AccountDeleted event carrying the user
// and leaves the user invisible to a subsequent read.
func TestAdminUsersDelete(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	setupUserTokensTenant(t, client, &a)

	admin, adminToken := newUserTokenUser(t, client, a, "Admin", "admin@a.test")
	grantPolicyPermission(t, client, a, &admin, string(auth.PermissionUserDelete))

	target, _ := newUserTokenUser(t, client, a, "Target", "target@a.test")

	// The fake records AccountDeleted only; the soft delete's model.Updated
	// bridge still runs and dispatches it.
	dispatched := eventtest.New(client, eventtest.Only(auth.AccountDeleted{}))

	res := client.Do(apiRequest(http.MethodDelete, fmt.Sprintf("/api/admin/users/%d", target.ID), tenancytest.HostA, "Bearer "+adminToken, nil))
	res.AssertOK()

	deleted := res.JSON[userEnvelope]()
	if !deleted.Success {
		t.Errorf("the delete's success = %v, want true", deleted.Success)
	}
	if deleted.Message != "User deleted" {
		t.Errorf("the delete's message = %q, want %q", deleted.Message, "User deleted")
	}

	// The AccountDeleted event fires for the deleted user.
	dispatched.AssertDispatched(func(e auth.AccountDeleted) bool {
		return e.User.Email != nil && *e.User.Email == "target@a.test"
	})

	// The row soft-deletes: deleted_at holds a timestamp.
	var softDeleted bool
	tenancyRun(t, client, a, func(ctx context.Context) error {
		row, err := model.Query[auth.User]().WhereEq("id", target.ID).First(ctx)
		if err != nil {
			return err
		}

		softDeleted = row.DeletedAt != nil

		return nil
	})
	if !softDeleted {
		t.Errorf("the deleted user's deleted_at = nil, want a timestamp")
	}

	// The soft-deleted user is invisible to a subsequent read.
	gone := client.Do(apiRequest(http.MethodGet, fmt.Sprintf("/api/admin/users/%d", target.ID), tenancytest.HostA, "Bearer "+adminToken, nil))
	gone.AssertUnprocessable()
	gone.AssertJSONPath("message", "User Not Found")

	// The permission: a user without user_delete is refused.
	other, _ := newUserTokenUser(t, client, a, "Other", "other@a.test")
	_, plainToken := newUserTokenUser(t, client, a, "Plain", "plain@a.test")

	refused := client.Do(apiRequest(http.MethodDelete, fmt.Sprintf("/api/admin/users/%d", other.ID), tenancytest.HostA, "Bearer "+plainToken, nil))
	refused.AssertForbidden()
}

// --- tenant isolation ----------------------------------------------------------

// TestAdminUsersWriteAreInvisibleAcrossTenants proves the tenant isolation
// the admin user write endpoints carry: the users of tenant a are
// invisible to tenant b — updating or deleting tenant a's user id from
// tenant b answers the UserNotFoundException's 422.
func TestAdminUsersWriteAreInvisibleAcrossTenants(t *testing.T) {
	client := handlerClient(t, nil)
	a, b := tenancytest.TwoTenants(t, client)
	setupUserTokensTenant(t, client, &a)
	setupUserTokensTenant(t, client, &b)

	adminA, tokenA := newUserTokenUser(t, client, a, "Admin", "admin@a.test")
	grantPolicyPermission(t, client, a, &adminA, string(auth.PermissionUserUpdate))
	grantPolicyPermission(t, client, a, &adminA, string(auth.PermissionUserDelete))
	grantPolicyPermission(t, client, a, &adminA, string(auth.PermissionUserRead))
	studentA, _ := newUserTokenUser(t, client, a, "Student", "student@a.test")

	adminB, tokenB := newUserTokenUser(t, client, b, "Admin", "admin@b.test")
	grantPolicyPermission(t, client, b, &adminB, string(auth.PermissionUserUpdate))
	grantPolicyPermission(t, client, b, &adminB, string(auth.PermissionUserDelete))

	// Tenant b cannot update the user of tenant a.
	missing := client.Do(apiRequest(http.MethodPatch, fmt.Sprintf("/api/admin/users/%d", studentA.ID), tenancytest.HostB, "Bearer "+tokenB, map[string]any{
		"first_name": "Ghost",
	}))
	missing.AssertUnprocessable()
	missing.AssertJSONPath("message", "User Not Found")

	// Tenant b cannot delete the user of tenant a.
	missingDelete := client.Do(apiRequest(http.MethodDelete, fmt.Sprintf("/api/admin/users/%d", studentA.ID), tenancytest.HostB, "Bearer "+tokenB, nil))
	missingDelete.AssertUnprocessable()
	missingDelete.AssertJSONPath("message", "User Not Found")

	// The student of tenant a is untouched: tenant a's admin still reads
	// it (the tenant resolves from the host, so tenant a's token reads
	// tenant a's database).
	alive := client.Do(apiRequest(http.MethodGet, fmt.Sprintf("/api/admin/users/%d", studentA.ID), tenancytest.HostA, "Bearer "+tokenA, nil))
	alive.AssertOK()

	if alive.JSON[userEnvelope]().Data["email"] != "student@a.test" {
		t.Errorf("tenant a's student = %v, want student@a.test", alive.JSON[userEnvelope]().Data["email"])
	}
}