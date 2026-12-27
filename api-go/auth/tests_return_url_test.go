package auth_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/eventtest"
	"go.laravel.com/laraveltest"
	"go.laravel.com/notificationtest"

	"app/auth"
	"app/contracts"
	"app/models"
	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
)

// This file ports the auth package's return-URL validation tests 1:1 from
// api/packages/auth/tests/API/ReturnUrlValidationTest.php (12 methods): the
// return-URL allow-list on every redirect-login entry point — the password
// forgot, the registration, the e-mail resend, the profile-deletion request
// and the admin user creation. Every link the API puts into an e-mail is
// built from a return URL the caller sends, so only the tenant's own apps
// (the front end, the admin app and the configured trusted origins) may be
// named there; every other URL answers the 422 validation shape and
// dispatches nothing.
//
// The PHP tests configure the allow-list with Config::set in setUp; the Go
// port reads the same values from the environment at registration
// (FRONTEND_URL, ADMIN_URL, TRUSTED_ORIGINS), so returnUrlClient builds the
// client with the PHP test's allow-list. The PHP DataProviders become Go
// table loops. The PHP Event::fake / Notification::fake become eventtest and
// notificationtest. The PHP actingAs session auth becomes an explicit bearer
// token (the Go routes run the passport guard). See
// port/packages/auth/deviations.md.

const (
	// returnUrlFront and returnUrlAdmin are the PHP test's FRONT and ADMIN
	// constants: the tenant's front end and admin app origins.
	returnUrlFront = "https://learn.tenant-a.example"
	returnUrlAdmin = "https://admin.tenant-a.example"
)

// returnUrlClient builds the test client the ReturnUrlValidationTest ports
// need: the tenant's front end, admin app and trusted origin the PHP test's
// setUp configures, plus the administrable-config and model-fields fakes the
// registration and admin-creation flows read. A nil values map answers an
// empty administrable config, so every admin-editable key falls back to its
// PHP default.
func returnUrlValidationClient(t *testing.T, values map[string]any) *laraveltest.Client {
	t.Helper()

	if values == nil {
		values = map[string]any{}
	}

	return tests.New(t,
		laraveltest.Env(map[string]string{
			"FRONTEND_URL":    returnUrlFront + "/email",
			"ADMIN_URL":       returnUrlAdmin,
			"TRUSTED_ORIGINS": "https://partner.example",
		}),
		laraveltest.OptionFunc(func(t testing.TB, options *laravel.Options) {
			options.Packages = append(options.Packages,
				fakeAdministrableConfigPackage{values: values},
				fakeModelFieldsPackage{fieldTypes: map[string]contracts.FieldMeta{}},
			)
		}),
	)
}

// returnUrlAuthUser prepares tenant for an authenticated return-URL test:
// the Passport key pair, the personal access client, a user with the given
// verified flag carrying the given permissions, and a bearer token issued
// for it. It answers the user and the token.
func returnUrlAuthUser(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, name, email string, verified bool, permissions ...string) (models.User, string) {
	t.Helper()

	setupTokenTenant(t, client, &tenant)

	user := createServiceUser(t, client, tenant, name, email, "secret", verified, true)
	for _, permission := range permissions {
		grantPolicyPermission(t, client, tenant, &user.User, permission)
	}

	return user.User, issueProfileToken(t, client, tenant, &user.User)
}

// allowedReturnUrls answers the URLs the PHP test's allowed data provider
// names: the tenant's front end, the front end with a port (localhost is
// trusted outside production), the admin app and the configured trusted
// origin.
func allowedReturnUrls() []string {
	return []string{
		returnUrlFront + "/reset-password",
		"http://localhost:1000/reset-password",
		returnUrlAdmin + "/user/reset-password",
		"https://partner.example/set-password",
	}
}

// rejectedReturnUrls answers the URLs the PHP test's rejected data provider
// names: every URL the allow-list must refuse — another site, a look-alike
// subdomain, the userinfo and backslash tricks, a scheme mismatch, another
// port, a non-http scheme, a protocol-relative URL, a content origin and an
// over-long URL.
func rejectedReturnUrls() []string {
	return []string{
		"https://evil.example/reset-password",
		returnUrlFront + ".evil.example/reset",
		"https://learn.tenant-a.example@evil.example/reset",
		"https://evil.example\\@learn.tenant-a.example/reset",
		"http://learn.tenant-a.example/reset",
		"https://learn.tenant-a.example:8443/reset",
		"javascript:alert(1)",
		"//evil.example/reset",
		"https://tenant-a.content.ulams.app/reset",
		returnUrlFront + "/" + strings.Repeat("a", 2100),
	}
}

// --- POST api/auth/password/forgot --------------------------------------------

// TestForgotPasswordAcceptsTheTenantsOwnApps ports
// ReturnUrlValidationTest::testForgotPasswordAcceptsTheTenantsOwnApps: the
// forgot-password endpoint accepts a return URL on one of the tenant's own
// apps, answers 200 and dispatches the ForgotPassword event carrying it.
func TestForgotPasswordAcceptsTheTenantsOwnApps(t *testing.T) {
	client := returnUrlValidationClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	dispatched := eventtest.New(client, eventtest.Only(auth.ForgotPasswordEvent{}))

	user := createSocialUser(t, client, a, "Student", "student@a.test", true)

	for _, url := range allowedReturnUrls() {
		res := client.Do(apiRequest(http.MethodPost, "/api/auth/password/forgot", tenancytest.HostA, "", map[string]any{
			"email":      *user.Email,
			"return_url": url,
		}))
		res.AssertOK()
	}

	for _, url := range allowedReturnUrls() {
		dispatched.AssertDispatched(func(e auth.ForgotPasswordEvent) bool {
			return e.ReturnURL == url
		})
	}
}

// TestForgotPasswordRefusesOtherUrls ports
// ReturnUrlValidationTest::testForgotPasswordRefusesOtherUrls: the
// forgot-password endpoint refuses a return URL outside the allow-list with
// the 422 validation shape, dispatches no event and sends no notification.
func TestForgotPasswordRefusesOtherUrls(t *testing.T) {
	client := returnUrlValidationClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	dispatched := eventtest.New(client, eventtest.Only(auth.ForgotPasswordEvent{}))
	sent := notificationtest.New(client)

	user := createSocialUser(t, client, a, "Student", "student@a.test", true)

	for _, url := range rejectedReturnUrls() {
		res := client.Do(apiRequest(http.MethodPost, "/api/auth/password/forgot", tenancytest.HostA, "", map[string]any{
			"email":      *user.Email,
			"return_url": url,
		}))
		res.AssertUnprocessable()
		res.AssertJSONPathWhere("errors.return_url", func(messages []string) bool { return len(messages) > 0 })
	}

	dispatched.AssertNotDispatched[auth.ForgotPasswordEvent]()
	sent.AssertNothingSent()
}

// TestForgotPasswordRefusesAMissingUrl ports
// ReturnUrlValidationTest::testForgotPasswordRefusesAMissingUrl: the
// forgot-password endpoint refuses a request that carries no return URL with
// the 422 validation shape.
func TestForgotPasswordRefusesAMissingUrl(t *testing.T) {
	client := returnUrlValidationClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)

	user := createSocialUser(t, client, a, "Student", "student@a.test", true)

	res := client.Do(apiRequest(http.MethodPost, "/api/auth/password/forgot", tenancytest.HostA, "", map[string]any{
		"email": *user.Email,
	}))
	res.AssertUnprocessable()
	res.AssertJSONPathWhere("errors.return_url", func(messages []string) bool { return len(messages) > 0 })
}

// --- POST api/auth/register ---------------------------------------------------

// TestRegisterRefusesOtherUrls ports
// ReturnUrlValidationTest::testRegisterRefusesOtherUrls: the registration
// endpoint refuses a return URL outside the allow-list with the 422
// validation shape, creates no user and dispatches no event.
func TestRegisterRefusesOtherUrls(t *testing.T) {
	client := returnUrlValidationClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	dispatched := eventtest.New(client, eventtest.Only(auth.AccountRegistered{}))

	for _, url := range rejectedReturnUrls() {
		res := client.Do(apiRequest(http.MethodPost, "/api/auth/register", tenancytest.HostA, "", map[string]any{
			"email":                 "new@tenant-a.example",
			"first_name":            "New",
			"last_name":             "User",
			"password":              "testtest",
			"password_confirmation": "testtest",
			"return_url":            url,
		}))
		res.AssertUnprocessable()
		res.AssertJSONPathWhere("errors.return_url", func(messages []string) bool { return len(messages) > 0 })
	}

	if count := countUsers(t, client, a, "new@tenant-a.example"); count != 0 {
		t.Errorf("the refused registrations created %d users, want 0", count)
	}
	dispatched.AssertNotDispatched[auth.AccountRegistered]()
}

// TestRegisterAcceptsTheFrontEnd ports
// ReturnUrlValidationTest::testRegisterAcceptsTheFrontEnd: the registration
// endpoint accepts a return URL on the tenant's front end, answers
// successfully and dispatches the AccountRegistered event carrying it.
func TestRegisterAcceptsTheFrontEnd(t *testing.T) {
	client := returnUrlValidationClient(t, nil)
	_, _ = tenancytest.TwoTenants(t, client)
	dispatched := eventtest.New(client, eventtest.Only(auth.AccountRegistered{}))

	returnURL := returnUrlFront + "/email/verify"
	res := client.Do(apiRequest(http.MethodPost, "/api/auth/register", tenancytest.HostA, "", map[string]any{
		"email":                 "new@tenant-a.example",
		"first_name":            "New",
		"last_name":             "User",
		"password":              "testtest",
		"password_confirmation": "testtest",
		"return_url":            returnURL,
	}))
	res.AssertSuccessful()

	dispatched.AssertDispatched(func(e auth.AccountRegistered) bool {
		return e.ReturnURL != nil && *e.ReturnURL == returnURL
	})
}

// --- POST api/auth/email/resend ------------------------------------------------

// TestResendVerificationRefusesOtherUrls ports
// ReturnUrlValidationTest::testResendVerificationRefusesOtherUrls: the e-mail
// resend endpoint refuses a return URL outside the allow-list with the 422
// validation shape and dispatches no event. Each iteration signs in as its
// own user, the way the PHP data-provider run does, so the route's
// throttle:6,1 limiter never sees more than one request per user.
func TestResendVerificationRefusesOtherUrls(t *testing.T) {
	client := returnUrlValidationClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	dispatched := eventtest.New(client, eventtest.Only(auth.AccountRegistered{}))
	setupTokenTenant(t, client, &a)

	for i, url := range rejectedReturnUrls() {
		user := createServiceUser(t, client, a, fmt.Sprintf("User%d", i), fmt.Sprintf("user%d@a.test", i), "secret", false, true)
		token := issueProfileToken(t, client, a, &user.User)

		res := client.Do(apiRequest(http.MethodPost, "/api/auth/email/resend", tenancytest.HostA, "Bearer "+token, map[string]any{
			"email":      *user.Email,
			"return_url": url,
		}))
		res.AssertUnprocessable()
		res.AssertJSONPathWhere("errors.return_url", func(messages []string) bool { return len(messages) > 0 })
	}

	dispatched.AssertNotDispatched[auth.AccountRegistered]()
}

// TestResendVerificationAcceptsTheTenantsOwnApps ports
// ReturnUrlValidationTest::testResendVerificationAcceptsTheTenantsOwnApps:
// the e-mail resend endpoint accepts a return URL on one of the tenant's own
// apps, answers 200 and dispatches the AccountRegistered event carrying it.
// Each iteration signs in as its own unconfirmed user, the way the PHP
// data-provider run does, so the route's throttle:6,1 limiter never sees more
// than one request per user.
func TestResendVerificationAcceptsTheTenantsOwnApps(t *testing.T) {
	client := returnUrlValidationClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	dispatched := eventtest.New(client, eventtest.Only(auth.AccountRegistered{}))
	setupTokenTenant(t, client, &a)

	for i, url := range allowedReturnUrls() {
		user := createServiceUser(t, client, a, fmt.Sprintf("User%d", i), fmt.Sprintf("user%d@a.test", i), "secret", false, true)
		token := issueProfileToken(t, client, a, &user.User)

		res := client.Do(apiRequest(http.MethodPost, "/api/auth/email/resend", tenancytest.HostA, "Bearer "+token, map[string]any{
			"email":      *user.Email,
			"return_url": url,
		}))
		res.AssertOK()
	}

	for _, url := range allowedReturnUrls() {
		dispatched.AssertDispatched(func(e auth.AccountRegistered) bool {
			return e.ReturnURL != nil && *e.ReturnURL == url
		})
	}
}

// --- POST api/profile/delete/init ----------------------------------------------

// TestAccountDeletionRefusesOtherUrls ports
// ReturnUrlValidationTest::testAccountDeletionRefusesOtherUrls: the profile
// deletion request refuses a return URL outside the allow-list with the 422
// validation shape and dispatches no event.
func TestAccountDeletionRefusesOtherUrls(t *testing.T) {
	client := returnUrlValidationClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	dispatched := eventtest.New(client, eventtest.Only(auth.AccountDeletionRequested{}))

	_, token := returnUrlAuthUser(t, client, a, "Student", "student@a.test", true, string(auth.PermissionUserDeleteSelf))

	for _, url := range rejectedReturnUrls() {
		res := client.Do(apiRequest(http.MethodPost, "/api/profile/delete/init", tenancytest.HostA, "Bearer "+token, map[string]any{
			"return_url": url,
		}))
		res.AssertUnprocessable()
		res.AssertJSONPathWhere("errors.return_url", func(messages []string) bool { return len(messages) > 0 })
	}

	dispatched.AssertNotDispatched[auth.AccountDeletionRequested]()
}

// TestAccountDeletionAcceptsTheFrontEnd ports
// ReturnUrlValidationTest::testAccountDeletionAcceptsTheFrontEnd: the profile
// deletion request accepts a return URL on the tenant's front end, answers 200
// and dispatches the AccountDeletionRequested event.
func TestAccountDeletionAcceptsTheFrontEnd(t *testing.T) {
	client := returnUrlValidationClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	dispatched := eventtest.New(client, eventtest.Only(auth.AccountDeletionRequested{}))

	_, token := returnUrlAuthUser(t, client, a, "Student", "student@a.test", true, string(auth.PermissionUserDeleteSelf))

	res := client.Do(apiRequest(http.MethodPost, "/api/profile/delete/init", tenancytest.HostA, "Bearer "+token, map[string]any{
		"return_url": returnUrlFront + "/delete-account",
	}))
	res.AssertOK()

	dispatched.AssertDispatched[auth.AccountDeletionRequested]()
}

// --- POST api/admin/users ------------------------------------------------------

// adminCreateBody builds the admin user-creation body the PHP test's newUser
// helper carries: the created user's names, e-mail, password and student
// role, plus the return URL under test.
func adminCreateBody(returnURL string) map[string]any {
	return map[string]any{
		"first_name": "Created",
		"last_name":  "User",
		"email":      "created@tenant-a.example",
		"password":   "secret",
		"roles":      []string{"student"},
		"return_url": returnURL,
	}
}

// TestAdminUserCreationRefusesOtherUrls ports
// ReturnUrlValidationTest::testAdminUserCreationRefusesOtherUrls: the admin
// user creation refuses a return URL outside the allow-list with the 422
// validation shape, creates no user and dispatches no event.
func TestAdminUserCreationRefusesOtherUrls(t *testing.T) {
	client := returnUrlValidationClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	dispatched := eventtest.New(client, eventtest.Only(auth.AccountRegistered{}))

	_, token := returnUrlAuthUser(t, client, a, "Admin", "admin@a.test", true, string(auth.PermissionUserCreate))

	for _, url := range rejectedReturnUrls() {
		res := client.Do(apiRequest(http.MethodPost, "/api/admin/users", tenancytest.HostA, "Bearer "+token, adminCreateBody(url)))
		res.AssertUnprocessable()
		res.AssertJSONPathWhere("errors.return_url", func(messages []string) bool { return len(messages) > 0 })
	}

	if count := countUsers(t, client, a, "created@tenant-a.example"); count != 0 {
		t.Errorf("the refused creations created %d users, want 0", count)
	}
	dispatched.AssertNotDispatched[auth.AccountRegistered]()
}

// TestAdminUserCreationAcceptsTheAdminApp ports
// ReturnUrlValidationTest::testAdminUserCreationAcceptsTheAdminApp: the admin
// user creation accepts a return URL on the admin app, answers 201 and
// dispatches the AccountRegistered event carrying it.
func TestAdminUserCreationAcceptsTheAdminApp(t *testing.T) {
	client := returnUrlValidationClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	dispatched := eventtest.New(client, eventtest.Only(auth.AccountRegistered{}))

	_, token := returnUrlAuthUser(t, client, a, "Admin", "admin@a.test", true, string(auth.PermissionUserCreate))

	returnURL := returnUrlAdmin + "/user/reset-password"
	res := client.Do(apiRequest(http.MethodPost, "/api/admin/users", tenancytest.HostA, "Bearer "+token, adminCreateBody(returnURL)))
	res.AssertCreated()

	dispatched.AssertDispatched(func(e auth.AccountRegistered) bool {
		return e.ReturnURL != nil && *e.ReturnURL == returnURL
	})
}

// --- the allow-list follows the configuration ----------------------------------

// TestOneTenantsUrlsAreNotAcceptedByAnother and
// TestOneTenantsUrlsAreNotAcceptedByAnotherWithTheOtherConfiguration port
// ReturnUrlValidationTest::testOneTenantsUrlsAreNotAcceptedByAnother: the
// return-URL allow-list follows the tenant's configuration — the front end,
// admin app and trusted origins the configuration names are accepted, and
// another tenant's URLs are not.
//
// The PHP test rewrites the global config mid-test with Config::set and keeps
// one client; the Go port reads the configuration from the environment at
// registration, so each configuration needs its own client. Two clients in one
// Go test share the RefreshDatabase platform copy and their overlapping
// transactions make the second client's tenant registration wait on the first
// client's open transaction, so the port splits the PHP method into two tests,
// one per configuration. Each proves its allow-list accepts its own URLs and
// refuses the other's (see port/packages/auth/deviations.md).
func TestOneTenantsUrlsAreNotAcceptedByAnother(t *testing.T) {
	// The tenant-a configuration: the tenant-a front end, admin app and the
	// partner origin are accepted; the tenant-b front end is not.
	client := returnUrlValidationClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	student := createSocialUser(t, client, a, "Student", "student@a.test", true)

	send := func(url string) int {
		res := client.Do(apiRequest(http.MethodPost, "/api/auth/password/forgot", tenancytest.HostA, "", map[string]any{
			"email":      *student.Email,
			"return_url": url,
		}))

		return res.Status
	}

	if got := send("https://learn.tenant-a.example/reset"); got != http.StatusOK {
		t.Errorf("the tenant-a configuration accepted %q with %d, want 200", "https://learn.tenant-a.example/reset", got)
	}
	if got := send("https://learn.tenant-b.example/reset"); got != http.StatusUnprocessableEntity {
		t.Errorf("the tenant-a configuration accepted %q with %d, want 422", "https://learn.tenant-b.example/reset", got)
	}
}

// TestOneTenantsUrlsAreNotAcceptedByAnotherWithTheOtherConfiguration is the
// second half of testOneTenantsUrlsAreNotAcceptedByAnother: under the
// tenant-b configuration the tenant-b front end is accepted, and the
// tenant-a front end, the tenant-a admin app and the partner origin are all
// refused.
func TestOneTenantsUrlsAreNotAcceptedByAnotherWithTheOtherConfiguration(t *testing.T) {
	// The tenant-b configuration: the tenant-b front end and admin app, no
	// trusted origins.
	client := tests.New(t,
		laraveltest.Env(map[string]string{
			"FRONTEND_URL":    "https://learn.tenant-b.example/email",
			"ADMIN_URL":       "https://admin.tenant-b.example",
			"TRUSTED_ORIGINS": "",
		}),
		laraveltest.OptionFunc(func(t testing.TB, options *laravel.Options) {
			options.Packages = append(options.Packages,
				fakeAdministrableConfigPackage{values: map[string]any{}},
				fakeModelFieldsPackage{fieldTypes: map[string]contracts.FieldMeta{}},
			)
		}),
	)
	a, _ := tenancytest.TwoTenants(t, client)
	student := createSocialUser(t, client, a, "Student", "student@a.test", true)

	send := func(url string) int {
		res := client.Do(apiRequest(http.MethodPost, "/api/auth/password/forgot", tenancytest.HostA, "", map[string]any{
			"email":      *student.Email,
			"return_url": url,
		}))

		return res.Status
	}

	if got := send("https://learn.tenant-b.example/reset"); got != http.StatusOK {
		t.Errorf("the tenant-b configuration accepted %q with %d, want 200", "https://learn.tenant-b.example/reset", got)
	}
	if got := send("https://learn.tenant-a.example/reset"); got != http.StatusUnprocessableEntity {
		t.Errorf("the tenant-b configuration accepted %q with %d, want 422", "https://learn.tenant-a.example/reset", got)
	}
	if got := send("https://admin.tenant-a.example/reset"); got != http.StatusUnprocessableEntity {
		t.Errorf("the tenant-b configuration accepted %q with %d, want 422", "https://admin.tenant-a.example/reset", got)
	}
	if got := send("https://partner.example/reset"); got != http.StatusUnprocessableEntity {
		t.Errorf("the tenant-b configuration accepted %q with %d, want 422", "https://partner.example/reset", got)
	}
}