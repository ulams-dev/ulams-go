package auth_test

import (
	"context"
	"net/http"
	"testing"

	"go.laravel.com/eventtest"
	"go.laravel.com/hash"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/auth"
	"app/models"
	"app/passport"
	"app/tenancy"
	"app/tenancy/tenancytest"
)

// This file ports the profile self-management handler tests for the four
// handlers (task 101318): ProfileAPIController@me, @update, @updateAuthData
// and @updatePassword. It covers the behaviour the PHP ProfileApiTest
// asserts for these routes — the signed-in user's profile, the profile
// fields changing, the e-mail change firing AccountConfirmed while the
// auto-verification config carries the enabled flag, the old password having
// to match and the new password being set — plus the two-tenant isolation
// test every new endpoint gets. The full 1:1 port of
// tests/API/ProfileApiTest.php lands in task 101337.
//
// The categories and model-fields packages are not ported, so the tests
// fake them through the contracts registry (the handlerClient and
// fakeModelFieldsPackage helpers the other auth tests define) and create
// the categories table the interests relation's eager load reads; the user
// holds no interests, so the interests data never reaches the categories
// contract, and the model-fields fake carries no fields, so the
// additional-fields step is a no-op.
//
// The tokens are plain passport tokens without an api_token_meta row, the
// login tokens: the EnforceTokenScopes middleware maps the profile
// me-auth and password endpoints to the "none" area, which only a login
// token reaches (the PHP token-scopes map carries the same areas).

// issueProfileToken issues a plain passport token for user in tenant's
// context — no api_token_meta row, the login-token shape the profile
// endpoints' token-scopes area admits.
func issueProfileToken(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, user *models.User) string {
	t.Helper()

	var issued passport.IssuedToken
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		var err error
		issued, err = passport.Issue(ctx, user, "test", []string{"*"})

		return err
	}); err != nil {
		t.Fatalf("issuing the token: %v", err)
	}

	return issued.Token
}

// setupProfileUser prepares tenant for the profile-handler tests: the
// Passport key pair, the personal access client, the categories table the
// interests relation's eager load reads, a user with the password, the
// user_read_self and user_update_self permissions the UserPolicy's self
// branches check, and a bearer token issued for the user. It answers the
// user and the token.
func setupProfileUser(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, name, email, password string) (models.User, string) {
	t.Helper()

	setupTokenTenant(t, client, &tenant)
	ensureTable(t, client, tenant, "categories", categoriesDDL)

	user := createServiceUser(t, client, tenant, name, email, password, true, true)

	grantPolicyPermission(t, client, tenant, &user.User, string(auth.PermissionUserReadSelf))
	grantPolicyPermission(t, client, tenant, &user.User, string(auth.PermissionUserUpdateSelf))

	token := issueProfileToken(t, client, tenant, &user.User)

	return user.User, token
}

// findProfileUser reads the user back from tenant's database and answers it.
func findProfileUser(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, id int64) models.User {
	t.Helper()

	var user models.User
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		var err error
		user, err = model.Find[models.User](ctx, id)

		return err
	}); err != nil {
		t.Fatalf("reading the user back: %v", err)
	}

	return user
}

// TestProfileMeReturnsTheSignedInUser ports ProfileAPIController@me: the
// signed-in user's own profile answers the UserFullResource's shape behind
// the success envelope with the "My profile" message.
func TestProfileMeReturnsTheSignedInUser(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)

	user, token := setupProfileUser(t, client, a, "Alice", "alice@a.test", "secret")

	res := client.Do(apiRequest(http.MethodGet, "/api/profile/me", tenancytest.HostA, "Bearer "+token, nil))
	res.AssertOK()
	res.AssertJSONPath("success", true)
	res.AssertJSONPath("message", "My profile")
	res.AssertJSONPath("data.id", user.ID)
	res.AssertJSONPath("data.first_name", user.FirstName)
	res.AssertJSONPath("data.last_name", user.LastName)
	res.AssertJSONPath("data.email", "alice@a.test")
	res.AssertJSONPath("data.onboarding_completed", user.OnboardingCompleted)
	res.AssertJSONPath("data.email_verified", true)
}

// TestProfileUpdateChangesTheFields ports ProfileAPIController@update: the
// profile columns the request carries are written onto the user's row and
// the updated profile answers behind the success envelope with the
// "Updated profile" message.
func TestProfileUpdateChangesTheFields(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)

	user, token := setupProfileUser(t, client, a, "Alice", "alice@a.test", "secret")

	res := client.Do(apiRequest(http.MethodPut, "/api/profile/me", tenancytest.HostA, "Bearer "+token, map[string]any{
		"first_name": "Janusz",
		"last_name":  "Claus",
		"gender":     2,
		"age":        28,
		"country":    "Poland",
		"city":       "Gdańsk",
		"street":     "Strzelecka",
		"phone":      "+48600600600",
	}))
	res.AssertOK()
	res.AssertJSONPath("success", true)
	res.AssertJSONPath("message", "Updated profile")
	res.AssertJSONPath("data.first_name", "Janusz")
	res.AssertJSONPath("data.last_name", "Claus")

	updated := findProfileUser(t, client, a, user.ID)
	if updated.FirstName != "Janusz" {
		t.Errorf("the user's first_name after the update = %q, want %q", updated.FirstName, "Janusz")
	}
	if updated.LastName != "Claus" {
		t.Errorf("the user's last_name after the update = %q, want %q", updated.LastName, "Claus")
	}
	if updated.Gender == nil || *updated.Gender != 2 {
		t.Errorf("the user's gender after the update = %v, want 2", updated.Gender)
	}
	if updated.Age == nil || *updated.Age != 28 {
		t.Errorf("the user's age after the update = %v, want 28", updated.Age)
	}
	if updated.Phone == nil || *updated.Phone != "+48600600600" {
		t.Errorf("the user's phone after the update = %v, want +48600600600", updated.Phone)
	}
}

// TestProfileUpdateAuthDataFiresAccountConfirmed ports
// ProfileAPIController@updateAuthData: the e-mail change writes the new
// address and, while the tenant's auto_verified_email config carries the
// enabled flag, verifies the new e-mail and fires the AccountConfirmed
// event.
func TestProfileUpdateAuthDataFiresAccountConfirmed(t *testing.T) {
	client := handlerClient(t, map[string]any{
		"ulams_auth.auto_verified_email": "enabled",
	})
	a, _ := tenancytest.TwoTenants(t, client)

	setupTokenTenant(t, client, &a)

	// An unverified user: the auto-verification has something to confirm.
	user := createServiceUser(t, client, a, "Alice", "alice@a.test", "secret", false, true)
	grantPolicyPermission(t, client, a, &user.User, string(auth.PermissionUserUpdateSelf))
	token := issueProfileToken(t, client, a, &user.User)

	dispatched := eventtest.New(client)

	res := client.Do(apiRequest(http.MethodPut, "/api/profile/me-auth", tenancytest.HostA, "Bearer "+token, map[string]any{
		"email": "janusz@a.test",
	}))
	res.AssertOK()
	res.AssertJSONPath("success", true)
	res.AssertJSONPath("message", "Updated email")
	res.AssertJSONPath("data.email", "janusz@a.test")
	res.AssertJSONPath("data.email_verified", true)

	updated := findProfileUser(t, client, a, user.ID)
	if updated.Email == nil || *updated.Email != "janusz@a.test" {
		t.Errorf("the user's email after the update = %v, want janusz@a.test", updated.Email)
	}
	if !updated.EmailVerified() {
		t.Error("the user's email is not verified after the update, want it verified")
	}

	dispatched.AssertDispatched(func(e auth.AccountConfirmed) bool {
		return e.User.ID == user.ID
	})
}

// TestProfileUpdatePassword ports ProfileAPIController@updatePassword: the
// old password must match (the MatchOldPassword rule) and the new password
// is set on the user's row.
func TestProfileUpdatePassword(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)

	user, token := setupProfileUser(t, client, a, "Alice", "alice@a.test", "secret")

	// The wrong old password fails the MatchOldPassword rule: the 422 the
	// validation answers and the password left alone.
	wrong := client.Do(apiRequest(http.MethodPut, "/api/profile/password", tenancytest.HostA, "Bearer "+token, map[string]any{
		"current_password":     "wrongpass",
		"new_password":         "newsecret",
		"new_confirm_password": "newsecret",
	}))
	wrong.AssertUnprocessable()

	unchanged := findProfileUser(t, client, a, user.ID)
	if hash.Check("newsecret", unchanged.Password) {
		t.Error("the user's password changed although the old password did not match")
	}

	// The correct old password changes it.
	res := client.Do(apiRequest(http.MethodPut, "/api/profile/password", tenancytest.HostA, "Bearer "+token, map[string]any{
		"current_password":     "secret",
		"new_password":         "newsecret",
		"new_confirm_password": "newsecret",
	}))
	res.AssertOK()
	res.AssertJSONPath("success", true)
	res.AssertJSONPath("message", "Password updated")

	updated := findProfileUser(t, client, a, user.ID)
	if !hash.Check("newsecret", updated.Password) {
		t.Error("the user's password is not the new one after the update")
	}
	if hash.Check("secret", updated.Password) {
		t.Error("the user's password is still the old one after the update")
	}
}

// TestTenantIsolationForProfileHandlers proves the two-tenant isolation the
// profile handlers carry: tenant a's profile is invisible to tenant b, and
// tenant b's token does not read tenant a's user.
func TestTenantIsolationForProfileHandlers(t *testing.T) {
	client := handlerClient(t, nil)
	a, b := tenancytest.TwoTenants(t, client)

	userA, tokenA := setupProfileUser(t, client, a, "Alice", "alice@a.test", "secret")
	userB, tokenB := setupProfileUser(t, client, b, "Bob", "bob@b.test", "secret")

	// Tenant a's token reads tenant a's profile.
	onA := client.Do(apiRequest(http.MethodGet, "/api/profile/me", tenancytest.HostA, "Bearer "+tokenA, nil))
	onA.AssertOK()
	onA.AssertJSONPath("data.id", userA.ID)
	onA.AssertJSONPath("data.email", "alice@a.test")

	// Tenant b's token reads tenant b's profile — not tenant a's user.
	onB := client.Do(apiRequest(http.MethodGet, "/api/profile/me", tenancytest.HostB, "Bearer "+tokenB, nil))
	onB.AssertOK()
	onB.AssertJSONPath("data.id", userB.ID)
	onB.AssertJSONPath("data.email", "bob@b.test")

	// Tenant b's token does not authenticate on tenant a: the guard on a
	// knows no such token.
	foreign := client.Do(apiRequest(http.MethodGet, "/api/profile/me", tenancytest.HostA, "Bearer "+tokenB, nil))
	foreign.AssertUnauthorized()

	// And tenant a's user is invisible to tenant b's database.
	if count := countUsers(t, client, b, "alice@a.test"); count != 0 {
		t.Errorf("tenant b sees %d of tenant a's users, want 0", count)
	}
}