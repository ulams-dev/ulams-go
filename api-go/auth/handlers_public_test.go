package auth_test

import (
	"context"
	"net/http"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/eventtest"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/auth"
	"app/contracts"
	"app/models"
	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
)

// This file ports the auth package's public-endpoint tests for the four
// public handlers (task 101313): the capability document (MetaController@
// show), registration (RegisterApiController@register), login (LoginApiController@
// login) and logout (LogoutApiController@logout). It covers the main
// behaviour the PHP AuthApiTest asserts for these routes — a registered
// user, the 403 when registration is disabled, the validation errors, the
// login token, the wrong-password 422, the revoked logout token and the
// capability document — plus the two-tenant isolation test every new
// endpoint gets. The full 1:1 port of tests/API/AuthApiTest.php lands in
// task 101337.
//
// The categories and model-fields packages are not ported, so the tests
// fake them through the contracts registry (the fakeModelFieldsPackage and
// fakeAdministrableConfigPackage helpers the other auth tests define); the
// registration's additional-fields step is then a no-op.

// handlerClient builds the test client the public-handler tests need: an
// administrable-config fake carrying the given values (the registration
// flag, the admin-approval and auto-verification flags and the token
// lifetime) and a model-fields fake with no fields, so the registration's
// additional-fields step is a no-op. A nil values map answers an empty one,
// so every admin-editable key falls back to its PHP default.
func handlerClient(t *testing.T, values map[string]any) *laraveltest.Client {
	t.Helper()

	if values == nil {
		values = map[string]any{}
	}

	return tests.New(t,
		laraveltest.OptionFunc(func(t testing.TB, options *laravel.Options) {
			options.Packages = append(options.Packages,
				fakeAdministrableConfigPackage{values: values},
				fakeModelFieldsPackage{fieldTypes: map[string]contracts.FieldMeta{}},
			)
		}),
	)
}

// registerBody builds a valid registration body: the required first and
// last name, a unique email, a confirmed password and a return URL on a
// trusted origin (localhost is trusted outside production).
func registerBody(email string) map[string]any {
	return map[string]any{
		"first_name":            "Alice",
		"last_name":             "Example",
		"email":                 email,
		"password":              "secret",
		"password_confirmation": "secret",
		"return_url":            "http://localhost:3000/after-register",
	}
}

// loginBody decodes the login response's data: the issued token.
type loginBody struct {
	Data struct {
		Token string `json:"token"`
	} `json:"data"`
}

// countUsers answers how many users of tenant carry the given email.
func countUsers(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, email string) int {
	t.Helper()

	var count int
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		var err error
		count, err = model.Query[models.User]().WhereEq("email", email).Count(ctx)

		return err
	}); err != nil {
		t.Fatalf("counting the users of %s: %v", tenant.Slug, err)
	}

	return count
}

// TestMetaAnswersTheCapabilityDocument ports MetaController@show: the
// capability document answers the app version, the host's kind and the
// feature flags, behind the success envelope.
func TestMetaAnswersTheCapabilityDocument(t *testing.T) {
	client := tests.New(t)
	_, _ = tenancytest.TwoTenants(t, client)

	res := client.Do(apiRequest(http.MethodGet, "/api/meta", tenancytest.HostA, "", nil))
	res.AssertOK()
	res.AssertJSONPath("success", true)
	res.AssertJSONPath("message", "Capabilities")
	res.AssertJSONPath("data.api", "ulams")
	res.AssertJSONPath("data.contract", auth.MetaContract)
	res.AssertJSONPath("data.host", tenancytest.HostA)
	res.AssertJSONPath("data.kind", "tenant")
	res.AssertJSONPath("data.features.scopedTokens", true)
	res.AssertJSONPath("data.features.idempotency", true)
	res.AssertJSONPath("data.features.ai", false)
	res.AssertJSONPath("data.features.demo", false)
	res.AssertJSONPath("data.features.platformApi", false)
	res.AssertJSONPathWhere("data.version", func(version string) bool { return version != "" })
}

// TestRegisterCreatesTheUser ports RegisterApiController@register: a guest
// registers, the account is created in the tenant, the AccountRegistered
// event fires and the response answers the PHP success envelope (no data).
func TestRegisterCreatesTheUser(t *testing.T) {
	client := handlerClient(t, map[string]any{"ulams_auth.registration": "enabled"})
	a, _ := tenancytest.TwoTenants(t, client)
	dispatched := eventtest.New(client)

	res := client.Do(apiRequest(http.MethodPost, "/api/auth/register", tenancytest.HostA, "", registerBody("alice@a.test")))
	res.AssertOK()
	res.AssertJSONPath("success", true)
	res.AssertJSONPath("message", "Registered")
	res.AssertJSONMissingPath("data")

	if count := countUsers(t, client, a, "alice@a.test"); count != 1 {
		t.Errorf("the registered users of tenant a = %d, want 1", count)
	}

	dispatched.AssertDispatched(func(e auth.AccountRegistered) bool {
		return e.User.Email != nil && *e.User.Email == "alice@a.test"
	})
}

// TestRegisterRefusesWhenDisabled ports the RegistrationEnabled middleware
// the register route carries: the endpoint answers 403 while
// ulams_auth.registration carries the disabled value.
func TestRegisterRefusesWhenDisabled(t *testing.T) {
	client := handlerClient(t, map[string]any{"ulams_auth.registration": "disabled"})
	a, _ := tenancytest.TwoTenants(t, client)

	res := client.Do(apiRequest(http.MethodPost, "/api/auth/register", tenancytest.HostA, "", registerBody("alice@a.test")))
	res.AssertForbidden()

	if count := countUsers(t, client, a, "alice@a.test"); count != 0 {
		t.Errorf("the refused registration created %d users, want 0", count)
	}
}

// TestRegisterValidationErrors ports RegisterRequest's rules: a body that
// misses the required fields or carries a mismatched password confirmation
// answers the Laravel validation 422.
func TestRegisterValidationErrors(t *testing.T) {
	client := handlerClient(t, map[string]any{"ulams_auth.registration": "enabled"})
	_, _ = tenancytest.TwoTenants(t, client)

	// A missing first_name and a malformed email.
	invalid := client.Do(apiRequest(http.MethodPost, "/api/auth/register", tenancytest.HostA, "", map[string]any{
		"last_name":             "Example",
		"email":                 "not-an-email",
		"password":              "secret",
		"password_confirmation": "secret",
		"return_url":            "http://localhost:3000/x",
	}))
	invalid.AssertUnprocessable()
	invalid.AssertJSONPathWhere("errors.first_name", func(messages []string) bool { return len(messages) > 0 })
	invalid.AssertJSONPathWhere("errors.email", func(messages []string) bool { return len(messages) > 0 })

	// A mismatched password confirmation.
	mismatch := client.Do(apiRequest(http.MethodPost, "/api/auth/register", tenancytest.HostA, "", map[string]any{
		"first_name":            "Alice",
		"last_name":             "Example",
		"email":                 "alice@a.test",
		"password":              "secret",
		"password_confirmation": "other",
		"return_url":            "http://localhost:3000/x",
	}))
	mismatch.AssertUnprocessable()
	mismatch.AssertJSONPathWhere("errors.password", func(messages []string) bool { return len(messages) > 0 })
}

// TestLoginAnswersTheToken ports LoginApiController@login: valid credentials
// answer the login resource — the token and its expiry — and the Login event
// fires.
func TestLoginAnswersTheToken(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	setupTokenTenant(t, client, &a)
	createServiceUser(t, client, a, "Alice", "alice@a.test", "secret", true, true)
	dispatched := eventtest.New(client)

	res := client.Do(apiRequest(http.MethodPost, "/api/auth/login", tenancytest.HostA, "", map[string]any{
		"email":    "alice@a.test",
		"password": "secret",
	}))
	res.AssertOK()
	res.AssertJSONPath("success", true)
	res.AssertJSONPath("message", "Login successful")
	res.AssertJSONPathWhere("data.token", func(token string) bool { return token != "" })
	res.AssertJSONPathWhere("data.expires_at", func(expiresAt string) bool { return expiresAt != "" })

	dispatched.AssertDispatched(func(e auth.LoginEvent) bool {
		return e.User.Email != nil && *e.User.Email == "alice@a.test"
	})
}

// TestLoginWrongPassword ports the login controller's error branch: a wrong
// password answers the raw 422 {"message": ...} the PHP controller builds
// for every Exception.
func TestLoginWrongPassword(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	setupTokenTenant(t, client, &a)
	createServiceUser(t, client, a, "Alice", "alice@a.test", "secret", true, true)

	// A wrong password of at least six characters, so it passes the
	// password rules and reaches the service's credential check.
	res := client.Do(apiRequest(http.MethodPost, "/api/auth/login", tenancytest.HostA, "", map[string]any{
		"email":    "alice@a.test",
		"password": "wrongpass",
	}))
	res.AssertUnprocessable()
	res.AssertJSONPath("message", "Invalid credentials")
}

// TestLogoutRevokesTheToken ports LogoutApiController@logout: the logout
// endpoint revokes the caller's token, fires the Logout event and answers
// the success message; the revoked token no longer authenticates.
func TestLogoutRevokesTheToken(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	setupTokenTenant(t, client, &a)
	createServiceUser(t, client, a, "Alice", "alice@a.test", "secret", true, true)
	dispatched := eventtest.New(client)

	login := client.Do(apiRequest(http.MethodPost, "/api/auth/login", tenancytest.HostA, "", map[string]any{
		"email":    "alice@a.test",
		"password": "secret",
	}))
	login.AssertOK()
	token := login.JSON[loginBody]().Data.Token

	logout := client.Do(apiRequest(http.MethodPost, "/api/auth/logout", tenancytest.HostA, "Bearer "+token, nil))
	logout.AssertOK()
	logout.AssertJSONPath("success", true)
	logout.AssertJSONPath("message", "You have been successfully logged out!")
	logout.AssertJSONMissingPath("data")

	dispatched.AssertDispatched(func(e auth.LogoutEvent) bool {
		return e.User.Email != nil && *e.User.Email == "alice@a.test"
	})

	// The token is revoked: it no longer authenticates.
	again := client.Do(apiRequest(http.MethodPost, "/api/auth/logout", tenancytest.HostA, "Bearer "+token, nil))
	again.AssertUnauthorized()
}

// TestTenantIsolationForPublicHandlers proves the two-tenant isolation the
// public handlers carry: a user registered in tenant a is invisible to
// tenant b, and tenant b's token does not authenticate on tenant a.
func TestTenantIsolationForPublicHandlers(t *testing.T) {
	// auto_verified_email verifies the registered accounts, so the login
	// below reaches the credential check instead of the unverified-email
	// refusal (the PHP UserService::login throws "Email not validated" for
	// an unverified account).
	client := handlerClient(t, map[string]any{
		"ulams_auth.registration":        "enabled",
		"ulams_auth.auto_verified_email": "enabled",
	})
	a, b := tenancytest.TwoTenants(t, client)
	setupTokenTenant(t, client, &a)
	setupTokenTenant(t, client, &b)

	// Register a user in tenant a.
	reg := client.Do(apiRequest(http.MethodPost, "/api/auth/register", tenancytest.HostA, "", registerBody("alice@a.test")))
	reg.AssertOK()

	// The same email is unknown to tenant b: the login on b fails.
	loginB := client.Do(apiRequest(http.MethodPost, "/api/auth/login", tenancytest.HostB, "", map[string]any{
		"email":    "alice@a.test",
		"password": "secret",
	}))
	loginB.AssertUnprocessable()

	// Register and log in on tenant b.
	regB := client.Do(apiRequest(http.MethodPost, "/api/auth/register", tenancytest.HostB, "", registerBody("bob@b.test")))
	regB.AssertOK()
	loginB2 := client.Do(apiRequest(http.MethodPost, "/api/auth/login", tenancytest.HostB, "", map[string]any{
		"email":    "bob@b.test",
		"password": "secret",
	}))
	loginB2.AssertOK()
	tokenB := loginB2.JSON[loginBody]().Data.Token

	// Tenant b's token does not authenticate on tenant a.
	onA := client.Do(apiRequest(http.MethodPost, "/api/auth/logout", tenancytest.HostA, "Bearer "+tokenB, nil))
	onA.AssertUnauthorized()

	// And tenant a's user is invisible to tenant b's database.
	if count := countUsers(t, client, b, "alice@a.test"); count != 0 {
		t.Errorf("tenant b sees %d of tenant a's users, want 0", count)
	}
}