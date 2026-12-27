package auth_test

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"testing"
	"time"

	"go.laravel.com/eventtest"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/auth"
	"app/models"
	"app/passport"
	"app/tenancy"
	"app/tenancy/tenancytest"
)

// This file ports the profile self-deletion handler tests for the three
// handlers (task 101320): ProfileAPIController@delete, @initProfileDeletion
// and @confirmDeletionProfile. It covers the behaviour the PHP ProfileApiTest
// asserts for these routes — the deletion request storing the
// delete_user_token and dispatching AccountDeletionRequested, the return_url
// validation and the policy check, the signed-in user's soft deletion firing
// AccountDeleted, and the confirmation verifying the token (a valid token
// confirms, an invalid or expired token fails with the 401
// DeletionTokenExpired error) — plus the two-tenant isolation test every new
// endpoint gets. The full 1:1 port of tests/API/ProfileApiTest.php lands in
// task 101337.
//
// The confirmation e-mail the AccountDeletionRequested event triggers is the
// templates-email package's listener, that package not being ported yet; the
// tests assert the event the handler dispatches, the PHP tests'
// Event::assertDispatched equivalent. The event fakes carry the Only option,
// the PHP Event::fake([Event::class]) scoping: the recorded event's listeners
// stay off, every other event — the model events the soft-delete bridge
// listens to — runs its listeners as usual.
//
// The tokens are plain passport tokens without an api_token_meta row, the
// login tokens: the EnforceTokenScopes middleware maps the profile and the
// profile deletion endpoints to the "none" area, which only a login token
// reaches (the PHP token-scopes map carries the same areas).

// setupDeletionUser prepares tenant for the profile-deletion tests: the
// Passport key pair, the personal access client, a user with the
// user_delete_self permission the UserPolicy@delete self branch checks, and
// a bearer token issued for the user. It answers the user and the token.
func setupDeletionUser(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, name, email string) (models.User, string) {
	t.Helper()

	setupTokenTenant(t, client, &tenant)

	user := createServiceUser(t, client, tenant, name, email, "secret", true, true)

	grantPolicyPermission(t, client, tenant, &user.User, string(auth.PermissionUserDeleteSelf))

	token := issueProfileToken(t, client, tenant, &user.User)

	return user.User, token
}

// confirmURL builds the public confirmation route's URL for the user and the
// deletion token. The token is an encrypted payload whose base64 carries
// slashes and padding, so it goes into the path percent-encoded — the way
// the confirmation e-mail's link carries it — and the router decodes it back
// before the service compares it.
func confirmURL(userID int64, token string) string {
	return "/api/profile/delete/" + strconv.FormatInt(userID, 10) + "/" + url.PathEscape(token)
}

// countRevokedTokens answers how many of the user's access tokens are
// revoked in tenant's database.
func countRevokedTokens(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, userID int64) int {
	t.Helper()

	var count int
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		var err error
		count, err = model.Query[passport.AccessToken]().
			WhereEq("user_id", userID).
			WhereEq("revoked", true).
			Count(ctx)

		return err
	}); err != nil {
		t.Fatalf("counting the revoked tokens of %d: %v", userID, err)
	}

	return count
}

// TestInitProfileDeletionStoresTheTokenAndDispatchesTheEvent ports
// ProfileAPIController@initProfileDeletion: the deletion request stores the
// encrypted deletion token on the user's delete_user_token column and
// dispatches AccountDeletionRequested carrying the token and the return URL
// — the confirmation e-mail the templates-email package's listener sends.
func TestInitProfileDeletionStoresTheTokenAndDispatchesTheEvent(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)

	user, token := setupDeletionUser(t, client, a, "Alice", "alice@a.test")

	dispatched := eventtest.New(client, eventtest.Only(auth.AccountDeletionRequested{}))

	res := client.Do(apiRequest(http.MethodPost, "/api/profile/delete/init", tenancytest.HostA, "Bearer "+token, map[string]any{
		"return_url": "http://localhost:3000/delete-account",
	}))
	res.AssertOK()
	res.AssertJSONPath("success", true)
	res.AssertJSONPath("message", "User deletion request created")

	// The delete_user_token is set on the user's row.
	stored := findProfileUser(t, client, a, user.ID)
	if stored.DeleteUserToken == nil || *stored.DeleteUserToken == "" {
		t.Fatal("the deletion request did not store the delete_user_token")
	}

	// The AccountDeletionRequested event carries the stored token and the
	// return URL, the PHP Event::assertDispatched pair.
	dispatched.AssertDispatched(func(e auth.AccountDeletionRequested) bool {
		return e.User.ID == user.ID &&
			e.Token == *stored.DeleteUserToken &&
			e.ReturnURL == "http://localhost:3000/delete-account"
	})
}

// TestInitProfileDeletionValidatesTheReturnURL ports the
// InitProfileDeletionRequest validation: the return_url is required, and a
// request without it answers the 422 the PHP exception handler renders.
func TestInitProfileDeletionValidatesTheReturnURL(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)

	_, token := setupDeletionUser(t, client, a, "Alice", "alice@a.test")

	dispatched := eventtest.New(client, eventtest.Only(auth.AccountDeletionRequested{}))

	res := client.Do(apiRequest(http.MethodPost, "/api/profile/delete/init", tenancytest.HostA, "Bearer "+token, map[string]any{
		"return_url": nil,
	}))
	res.AssertUnprocessable()
	res.AssertJSONPathWhere("errors.return_url", func(messages []string) bool {
		return len(messages) > 0
	})

	// The invalid request dispatches nothing, the PHP
	// Event::assertNotDispatched.
	dispatched.AssertNotDispatched[auth.AccountDeletionRequested]()
}

// TestInitProfileDeletionForbiddenWithoutThePermission ports the
// InitProfileDeletionRequest authorize(): a user without the
// user_delete_self permission is refused the 403 the PHP exception handler
// renders, and the deletion request is not created.
func TestInitProfileDeletionForbiddenWithoutThePermission(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)

	setupTokenTenant(t, client, &a)

	// A user without the delete-self permission.
	user := createServiceUser(t, client, a, "Mallory", "mallory@a.test", "secret", true, true)
	token := issueProfileToken(t, client, a, &user.User)

	res := client.Do(apiRequest(http.MethodPost, "/api/profile/delete/init", tenancytest.HostA, "Bearer "+token, map[string]any{
		"return_url": "http://localhost:3000/delete-account",
	}))
	res.AssertForbidden()
	res.AssertExactJSON(map[string]string{"error": "This action is unauthorized."})

	// The token is left alone.
	unchanged := findProfileUser(t, client, a, user.ID)
	if unchanged.DeleteUserToken != nil {
		t.Error("the forbidden request stored a delete_user_token")
	}
}

// TestDeleteProfileSoftDeletesTheUser ports ProfileAPIController@delete: the
// signed-in user's deletion soft-deletes the user's row, fires the
// AccountDeleted event and revokes the user's tokens, the PHP controller's
// explicit revocation.
func TestDeleteProfileSoftDeletesTheUser(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)

	user, token := setupDeletionUser(t, client, a, "Alice", "alice@a.test")

	dispatched := eventtest.New(client, eventtest.Only(auth.AccountDeleted{}))

	res := client.Do(apiRequest(http.MethodDelete, "/api/profile", tenancytest.HostA, "Bearer "+token, nil))
	res.AssertOK()
	res.AssertJSONPath("success", true)
	res.AssertJSONPath("message", "User deleted")

	// The user is soft-deleted: the row stays, deleted_at is stamped.
	updated := findProfileUser(t, client, a, user.ID)
	if updated.DeletedAt == nil {
		t.Error("the user is not soft-deleted after DELETE /api/profile")
	}

	// The AccountDeleted event fired, the PHP Event::assertDispatched.
	dispatched.AssertDispatched(func(e auth.AccountDeleted) bool {
		return e.User.ID == user.ID
	})

	// The user's tokens are revoked, the PHP controller's
	// tokens()->get()->each(revoke).
	if countRevokedTokens(t, client, a, user.ID) == 0 {
		t.Error("the user's tokens are not revoked after the deletion")
	}
}

// TestDeleteProfileForbiddenWithoutThePermission ports the
// ProfileDeleteRequest authorize(): a user without the user_delete_self
// permission is refused the 403 and the user stays.
func TestDeleteProfileForbiddenWithoutThePermission(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)

	setupTokenTenant(t, client, &a)

	user := createServiceUser(t, client, a, "Mallory", "mallory@a.test", "secret", true, true)
	token := issueProfileToken(t, client, a, &user.User)

	res := client.Do(apiRequest(http.MethodDelete, "/api/profile", tenancytest.HostA, "Bearer "+token, nil))
	res.AssertForbidden()
	res.AssertExactJSON(map[string]string{"error": "This action is unauthorized."})

	unchanged := findProfileUser(t, client, a, user.ID)
	if unchanged.DeletedAt != nil {
		t.Error("the forbidden request deleted the user")
	}
}

// TestConfirmDeletionProfileWithAValidToken ports
// ProfileAPIController@confirmDeletionProfile: the public confirmation route
// verifies the deletion token and soft-deletes the user, firing the
// AccountDeleted event. The route is public — the user id and the token in
// the URL are the credential — so the request carries no bearer token.
func TestConfirmDeletionProfileWithAValidToken(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)

	user, token := setupDeletionUser(t, client, a, "Alice", "alice@a.test")

	init := client.Do(apiRequest(http.MethodPost, "/api/profile/delete/init", tenancytest.HostA, "Bearer "+token, map[string]any{
		"return_url": "http://localhost:3000/delete-account",
	}))
	init.AssertOK()

	stored := findProfileUser(t, client, a, user.ID)

	dispatched := eventtest.New(client, eventtest.Only(auth.AccountDeleted{}))

	res := client.Do(apiRequest(http.MethodGet, confirmURL(user.ID, *stored.DeleteUserToken), tenancytest.HostA, "", nil))
	res.AssertOK()
	res.AssertJSONPath("success", true)
	res.AssertJSONPath("message", "User deleted")

	updated := findProfileUser(t, client, a, user.ID)
	if updated.DeletedAt == nil {
		t.Error("the user is not soft-deleted after the confirmation")
	}

	dispatched.AssertDispatched(func(e auth.AccountDeleted) bool {
		return e.User.ID == user.ID
	})
}

// TestConfirmDeletionProfileWithAnExpiredToken ports the token expiry: the
// deletion token carries the current time plus one hour, and a confirmation
// after the hour fails with the 401 DeletionTokenExpired error the PHP
// exception renders. The test client travels the clock past the expiry.
func TestConfirmDeletionProfileWithAnExpiredToken(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)

	user, token := setupDeletionUser(t, client, a, "Alice", "alice@a.test")

	init := client.Do(apiRequest(http.MethodPost, "/api/profile/delete/init", tenancytest.HostA, "Bearer "+token, map[string]any{
		"return_url": "http://localhost:3000/delete-account",
	}))
	init.AssertOK()

	stored := findProfileUser(t, client, a, user.ID)

	// Travel past the one-hour expiry the token carries.
	client.Travel(2 * time.Hour)

	res := client.Do(apiRequest(http.MethodGet, confirmURL(user.ID, *stored.DeleteUserToken), tenancytest.HostA, "", nil))
	res.AssertUnauthorized()
	res.AssertJSONPath("message", "Deletion token has expired")

	// The user is left alone.
	unchanged := findProfileUser(t, client, a, user.ID)
	if unchanged.DeletedAt != nil {
		t.Error("the user is soft-deleted although the token expired")
	}
}

// TestConfirmDeletionProfileWithAnInvalidToken ports the invalid-token
// branch: a token that is not the stored one — an unencrypted string, an
// encryption of another value — fails with the 401 "Deletion token is
// invalid" the PHP exception renders.
func TestConfirmDeletionProfileWithAnInvalidToken(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)

	user, token := setupDeletionUser(t, client, a, "Alice", "alice@a.test")

	init := client.Do(apiRequest(http.MethodPost, "/api/profile/delete/init", tenancytest.HostA, "Bearer "+token, map[string]any{
		"return_url": "http://localhost:3000/delete-account",
	}))
	init.AssertOK()

	// A token that is not encrypted at all.
	plain := client.Do(apiRequest(http.MethodGet, confirmURL(user.ID, "not-a-token"), tenancytest.HostA, "", nil))
	plain.AssertUnauthorized()
	plain.AssertJSONPath("message", "Deletion token is invalid")

	// An encrypted token that is not the stored one.
	other := client.Do(apiRequest(http.MethodGet, confirmURL(user.ID, "eyJpdiI6Im90aGVyIn0%3D"), tenancytest.HostA, "", nil))
	other.AssertUnauthorized()
	other.AssertJSONPath("message", "Deletion token is invalid")

	unchanged := findProfileUser(t, client, a, user.ID)
	if unchanged.DeletedAt != nil {
		t.Error("the user is soft-deleted although the token is invalid")
	}
}

// TestConfirmDeletionProfileRejectsANonNumericUserId ports the route's
// whereNumber('userId') constraint: a non-numeric user id answers the 404
// the route mismatch does, before the handler runs. The descriptive name
// keeps the exact PHP method name (TestConfirmDeletionProfileStringUserId)
// free for the 1:1 ProfileApiTest port in tests_profile_test.go (task
// 101337); see port/packages/auth/deviations.md.
func TestConfirmDeletionProfileRejectsANonNumericUserId(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)

	setupDeletionUser(t, client, a, "Alice", "alice@a.test")

	res := client.Do(apiRequest(http.MethodGet, "/api/profile/delete/123a/not-a-token", tenancytest.HostA, "", nil))
	res.AssertNotFound()
}

// TestTenantIsolationForProfileDeletion proves the two-tenant isolation the
// deletion handlers carry: tenant a's deletion request and confirmation
// touch tenant a's users only — the same confirmation on tenant b's host
// fails, and tenant b's user stays.
func TestTenantIsolationForProfileDeletion(t *testing.T) {
	client := handlerClient(t, nil)
	a, b := tenancytest.TwoTenants(t, client)

	userA, tokenA := setupDeletionUser(t, client, a, "Alice", "alice@a.test")
	userB, _ := setupDeletionUser(t, client, b, "Bob", "bob@b.test")

	// Tenant a requests the deletion.
	initA := client.Do(apiRequest(http.MethodPost, "/api/profile/delete/init", tenancytest.HostA, "Bearer "+tokenA, map[string]any{
		"return_url": "http://localhost:3000/delete-account",
	}))
	initA.AssertOK()

	storedA := findProfileUser(t, client, a, userA.ID)

	// The same confirmation on tenant b's host fails: tenant b's database
	// does not carry the token for that user.
	foreign := client.Do(apiRequest(http.MethodGet, confirmURL(userA.ID, *storedA.DeleteUserToken), tenancytest.HostB, "", nil))
	foreign.AssertUnauthorized()

	// Tenant b's user is untouched by the failed confirmation.
	updatedB := findProfileUser(t, client, b, userB.ID)
	if updatedB.DeletedAt != nil {
		t.Error("tenant b's user was soft-deleted by tenant a's confirmation")
	}

	// The confirmation on tenant a's host deletes tenant a's user...
	confirmA := client.Do(apiRequest(http.MethodGet, confirmURL(userA.ID, *storedA.DeleteUserToken), tenancytest.HostA, "", nil))
	confirmA.AssertOK()

	updatedA := findProfileUser(t, client, a, userA.ID)
	if updatedA.DeletedAt == nil {
		t.Error("tenant a's user is not soft-deleted after the confirmation")
	}

	// ...and tenant b's user is still untouched.
	updatedB = findProfileUser(t, client, b, userB.ID)
	if updatedB.DeletedAt != nil {
		t.Error("tenant b's user was soft-deleted by tenant a's confirmation")
	}
}
