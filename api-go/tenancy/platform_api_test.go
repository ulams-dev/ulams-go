package tenancy_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/queuetest"

	"app/models"
	"app/passport"
	"app/permissions"
	"app/tenancy"
	"app/tests"
)

// The rest of the PHP PlatformApiTest
// (api/packages/tenancy/tests/Feature/PlatformApiTest.php): the coverage the
// handler tasks' feature tests (platform_tenants_test.go,
// platform_tenant_write_test.go, operations_test.go) leave open — every
// route's 404 when the API is off, the write routes' permission refusal, the
// creation's full field set, the failed-tenant resume, the scoped tokens and
// the meta advertisement. The helpers of platform_tenants_test.go
// (generatePlatformKeys, newPlatformClient, platformUser, platformGet) and
// platform_tenant_write_test.go (platformDo, installPlatformKeys, asMap,
// asList) set the platform up; this file adds the scoped-token helpers the
// PHP test's mint() helper needed.

// ensurePlatformClient writes the platform database's personal access client
// — the oauth_clients row `php artisan passport:client --personal` creates —
// when it carries none, the client passport.Issue issues tokens for.
func ensurePlatformClient(ctx context.Context, t *testing.T, client *laraveltest.Client) {
	t.Helper()

	count, err := model.Query[passport.Client]().Count(ctx)
	if err != nil {
		t.Fatalf("counting the oauth clients: %v", err)
	}
	if count > 0 {
		return
	}

	provider := "users"
	secret := "$2y$10$c2VjcmV0c2VjcmV0c2VjcmV0c2VjcmV0c2VjcmV0c2VjcmV0"
	row := passport.Client{
		Name:         "Platform Personal Access Client",
		Secret:       &secret,
		Provider:     &provider,
		RedirectURIs: "[]",
		GrantTypes:   `["personal_access","refresh_token"]`,
	}
	if err := model.Create(ctx, &row); err != nil {
		t.Fatalf("creating the platform personal access client: %v", err)
	}
}

// issuePlatformToken issues a personal access token with the given scopes for
// user through the passport package — the Go counterpart of the PHP test's
// mint() helper, which calls PersonalAccessTokenService::issue. The token is
// signed with the platform's private key (the storage file
// EnsurePlatformApi's platform tenant reads) and its row lands in the
// platform database, so passport.Verify accepts it on platform requests.
func issuePlatformToken(ctx context.Context, t *testing.T, client *laraveltest.Client, user *models.User, scopes []string) string {
	t.Helper()

	ensurePlatformClient(ctx, t, client)

	platformCtx, err := tenancy.PlatformContext(ctx)
	if err != nil {
		t.Fatalf("binding the platform context: %v", err)
	}

	issued, err := passport.Issue(platformCtx, user, "platform test", scopes)
	if err != nil {
		t.Fatalf("issuing the platform token: %v", err)
	}

	return issued.Token
}

// platformScopedUser creates a user in the platform database — holding
// platform_admin when withPermission is true — and answers it with a personal
// access token carrying the given scopes, issued through the passport package.
func platformScopedUser(ctx context.Context, t *testing.T, client *laraveltest.Client, email string, withPermission bool, scopes []string) (models.User, string) {
	t.Helper()

	user := models.User{Name: "Scoped", Email: &email}
	if err := model.Create(ctx, &user); err != nil {
		t.Fatalf("creating the platform user: %v", err)
	}

	if withPermission {
		if err := permissions.GivePermission(ctx, &user, tenancy.PlatformPermission); err != nil {
			t.Fatalf("granting %s: %v", tenancy.PlatformPermission, err)
		}
	}

	return user, issuePlatformToken(ctx, t, client, &user, scopes)
}

// newPlatformClientWithEnv builds a platform client with the platform API on
// and the given extra environment variables, the quota test's
// TENANCY_MAX_DERIVED_PER_PARENT override.
func newPlatformClientWithEnv(t *testing.T, keys platformKeys, env map[string]string) *laraveltest.Client {
	t.Helper()

	client := tests.New(t,
		laraveltest.Env(map[string]string{"TENANCY_PLATFORM_API": "true"}),
		laraveltest.Env(env),
	)
	installPlatformKeys(t, client, keys)

	return client
}

// countTenants answers the number of tenant rows of the platform database.
func countTenants(ctx context.Context, t *testing.T, client *laraveltest.Client) int {
	t.Helper()

	count, err := model.Query[tenancy.Tenant]().Count(ctx)
	if err != nil {
		t.Fatalf("counting the tenants: %v", err)
	}

	return count
}

// TestPlatformApiEveryRouteIs404WhenTheApiIsOff ports the PHP
// testEveryRouteIs404WhenTheApiIsOff: with the platform API off, every
// platform route answers the 404 — even for the platform administrator — and
// an unauthenticated caller learns nothing either.
func TestPlatformApiEveryRouteIs404WhenTheApiIsOff(t *testing.T) {
	keys := generatePlatformKeys(t)
	// No TENANCY_PLATFORM_API: the default installation leaves the platform
	// API off.
	client := tests.New(t)

	ctx, cancel := context.WithTimeout(client.Context(), 60*time.Second)
	defer cancel()

	_, token := platformUser(ctx, t, client, keys, true)

	for _, request := range []struct {
		method string
		path   string
		body   any
	}{
		{http.MethodGet, "/api/platform/tenants", nil},
		{http.MethodPost, "/api/platform/tenants", map[string]any{"slug": "acme", "confirm": "acme"}},
		{http.MethodGet, "/api/platform/operations", nil},
		{http.MethodDelete, "/api/platform/tenants/acme", map[string]any{"confirm": "acme"}},
	} {
		platformDo(t, client, request.method, request.path, platformHost, token, request.body).
			AssertStatus(http.StatusNotFound).
			AssertExactJSON(map[string]any{
				"success": false,
				"message": "Not found.",
			})
	}

	// Not even a 401: unauthenticated callers learn nothing either.
	platformGet(t, client, "/api/platform/tenants", platformHost, "").
		AssertStatus(http.StatusNotFound)
}

// TestPlatformApiNeedsALoginAndThePlatformAdminPermission ports the PHP
// testNeedsALoginAndThePlatformAdminPermission: a request without a token
// answers the 401, and a user without the platform_admin permission is
// refused the read and the write routes alike, with nothing created.
func TestPlatformApiNeedsALoginAndThePlatformAdminPermission(t *testing.T) {
	keys := generatePlatformKeys(t)
	client := newPlatformClient(t, keys)

	ctx, cancel := context.WithTimeout(client.Context(), 60*time.Second)
	defer cancel()

	// Without a login the 401 comes first.
	platformGet(t, client, "/api/platform/tenants", platformHost, "").
		AssertStatus(http.StatusUnauthorized)

	// A user without the permission: only the permission opens the API, on
	// the read and the write routes alike.
	_, token := platformUser(ctx, t, client, keys, false)

	platformGet(t, client, "/api/platform/tenants", platformHost, token).
		AssertStatus(http.StatusForbidden)

	platformDo(t, client, http.MethodPost, "/api/platform/tenants", platformHost, token, map[string]any{
		"slug": "acme",
	}).AssertStatus(http.StatusForbidden)

	if count := countTenants(ctx, t, client); count != 0 {
		t.Errorf("the platform database holds %d tenants, want 0", count)
	}
}

// TestPlatformTenantStoreCarriesTheRequestedFieldsAndTheJobUsers ports the
// PHP testCreateQueuesAJobAndAnOperation: the creation carries the requested
// display name, theme, accent, user count and demo flag onto the tenant row,
// and the queued provisioning job carries the operation id and the user count.
func TestPlatformTenantStoreCarriesTheRequestedFieldsAndTheJobUsers(t *testing.T) {
	keys := generatePlatformKeys(t)
	client := newPlatformClient(t, keys)
	queues := queuetest.New(client)

	ctx, cancel := context.WithTimeout(client.Context(), 60*time.Second)
	defer cancel()

	_, token := platformUser(ctx, t, client, keys, true)

	res := platformDo(t, client, http.MethodPost, "/api/platform/tenants", platformHost, token, map[string]any{
		"slug":   "acme",
		"name":   "Acme Academy",
		"theme":  "coffee",
		"accent": "#C2552D",
		"users":  3,
		"demo":   true,
	})
	res.AssertStatus(http.StatusAccepted)

	body := res.JSON[map[string]any]()
	operation := asMap(t, asMap(t, body["data"], "the envelope data")["operation"], "the operation")
	if operation["status"] != "queued" || operation["kind"] != "create" {
		t.Errorf("the operation is %v, want a queued create", operation)
	}
	opID, _ := operation["id"].(string)

	// The tenant row carries the requested fields.
	tenant, err := model.Query[tenancy.Tenant]().WhereEq("slug", "acme").First(ctx)
	if err != nil {
		t.Fatalf("reloading the tenant: %v", err)
	}
	if tenant.Name != "Acme Academy" {
		t.Errorf("the tenant name is %q, want %q", tenant.Name, "Acme Academy")
	}
	if tenant.Theme == nil || *tenant.Theme != "coffee" {
		t.Errorf("the tenant theme is %v, want coffee", tenant.Theme)
	}
	if tenant.Accent == nil || *tenant.Accent != "#C2552D" {
		t.Errorf("the tenant accent is %v, want #C2552D", tenant.Accent)
	}
	if !tenant.Demo {
		t.Error("the tenant lost its demo flag")
	}

	// The job carries the operation id and the requested user count.
	queues.AssertPushed(func(job queuetest.Job[tenancy.ProvisionTenantJob]) bool {
		return job.Job.OperationID == opID && job.Job.Users == 3
	})
}

// TestPlatformTenantStoreResumesAFailedTenantAndRefusesASecondAsk ports the
// resume half of the PHP testCreateValidationConflictsAndResume: a failed
// tenant is resumed by asking for it again — the 202 carries a fresh queued
// operation — and while that operation runs, a second ask is refused with the
// operation_in_progress conflict naming the running operation.
func TestPlatformTenantStoreResumesAFailedTenantAndRefusesASecondAsk(t *testing.T) {
	keys := generatePlatformKeys(t)
	client := newPlatformClient(t, keys)
	queues := queuetest.New(client)

	ctx, cancel := context.WithTimeout(client.Context(), 60*time.Second)
	defer cancel()

	// A failed tenant: the crash the resume exists for.
	createPlatformTenant(ctx, t, client, "bravo", "bravo.localhost", nil, nil)
	tenant, err := model.Query[tenancy.Tenant]().WhereEq("slug", "bravo").First(ctx)
	if err != nil {
		t.Fatalf("reloading the tenant: %v", err)
	}
	if err := model.Update(ctx, &tenant, db.Values{"status": tenancy.StatusFailed}); err != nil {
		t.Fatalf("failing the tenant: %v", err)
	}

	_, token := platformUser(ctx, t, client, keys, true)

	// The first ask resumes it.
	first := platformDo(t, client, http.MethodPost, "/api/platform/tenants", platformHost, token, map[string]any{
		"slug": "bravo",
	})
	first.AssertStatus(http.StatusAccepted)

	firstBody := first.JSON[map[string]any]()
	firstOperation := asMap(t, asMap(t, firstBody["data"], "the envelope data")["operation"], "the operation")
	firstID, _ := firstOperation["id"].(string)
	if firstOperation["status"] != "queued" {
		t.Errorf("the resumed operation status is %v, want queued", firstOperation["status"])
	}

	queues.AssertPushed(func(job queuetest.Job[tenancy.ProvisionTenantJob]) bool {
		return job.Job.OperationID == firstID
	})

	// While that runs, a second ask is refused with the conflict naming the
	// running operation.
	again := platformDo(t, client, http.MethodPost, "/api/platform/tenants", platformHost, token, map[string]any{
		"slug": "bravo",
	})
	again.AssertStatus(http.StatusConflict)

	againBody := again.JSON[map[string]any]()
	if againBody["code"] != "operation_in_progress" {
		t.Errorf("the conflict code is %v, want operation_in_progress", againBody["code"])
	}
	conflictOperation := asMap(t, asMap(t, againBody["data"], "the conflict data")["operation"], "the conflict operation")
	if conflictOperation["id"] != firstID {
		t.Errorf("the conflict operation is %v, want %s", conflictOperation["id"], firstID)
	}
}

// TestPlatformApiScopedTokensNeedThePlatformScope ports the PHP
// testScopedTokensNeedThePlatformScope: a scoped token needs the platform
// scope for the request's method — platform:read for the reads,
// platform:write for the writes, "*" passes both — and a token of an ordinary
// user with the scope still needs the platform_admin permission.
func TestPlatformApiScopedTokensNeedThePlatformScope(t *testing.T) {
	keys := generatePlatformKeys(t)
	client := newPlatformClient(t, keys)
	queues := queuetest.New(client)

	ctx, cancel := context.WithTimeout(client.Context(), 60*time.Second)
	defer cancel()

	createPlatformTenant(ctx, t, client, "acme", "acme.localhost", nil, nil)

	admin, _ := platformScopedUser(ctx, t, client, "admin@test", true, []string{"*"})
	readToken := issuePlatformToken(ctx, t, client, &admin, []string{"platform:read"})
	writeToken := issuePlatformToken(ctx, t, client, &admin, []string{"platform:write"})
	coursesToken := issuePlatformToken(ctx, t, client, &admin, []string{"courses:write"})

	// The read scope opens the read routes.
	platformGet(t, client, "/api/platform/tenants", platformHost, readToken).
		AssertOK()

	// The write route refuses it with the scope_missing 403.
	denied := platformDo(t, client, http.MethodPost, "/api/platform/tenants", platformHost, readToken, map[string]any{
		"slug": "bravo",
	})
	denied.AssertStatus(http.StatusForbidden)

	deniedBody := denied.JSON[map[string]any]()
	if deniedBody["error"] != "scope_missing" {
		t.Errorf("the denial error is %v, want scope_missing", deniedBody["error"])
	}
	required := asList(t, deniedBody["required"], "the required scopes")
	if len(required) != 1 || required[0] != "platform:write" {
		t.Errorf("the required scopes are %v, want [platform:write]", deniedBody["required"])
	}

	// A token of another area is refused on the read routes too.
	coursesDenied := platformGet(t, client, "/api/platform/tenants", platformHost, coursesToken)
	coursesDenied.AssertStatus(http.StatusForbidden)

	coursesBody := coursesDenied.JSON[map[string]any]()
	if coursesBody["error"] != "scope_missing" {
		t.Errorf("the denial error is %v, want scope_missing", coursesBody["error"])
	}

	// The write scope opens the write route: the 202 carries the queued
	// operation, and its job is pushed.
	accepted := platformDo(t, client, http.MethodPost, "/api/platform/tenants", platformHost, writeToken, map[string]any{
		"slug": "bravo",
	})
	accepted.AssertStatus(http.StatusAccepted)

	acceptedBody := accepted.JSON[map[string]any]()
	bravoOpID, _ := asMap(t, asMap(t, acceptedBody["data"], "the envelope data")["operation"], "the operation")["id"].(string)
	queues.AssertPushed(func(job queuetest.Job[tenancy.ProvisionTenantJob]) bool {
		return job.Job.OperationID == bravoOpID
	})

	// A token of an ordinary user with the scope still needs the permission.
	_, studentToken := platformScopedUser(ctx, t, client, "student@test", false, []string{"platform:read"})

	platformGet(t, client, "/api/platform/tenants", platformHost, studentToken).
		AssertStatus(http.StatusForbidden)
}

// TestMetaAdvertisesTheApiOnlyWhenOnOnThePlatform ports the PHP
// testMetaAdvertisesTheApiOnlyWhenOnOnThePlatform. The PHP test reads the
// data.features.platformApi flag of GET /api/meta; that endpoint belongs to
// the auth package, which is not ported yet, so this test asserts the flag's
// two inputs over the platform routes themselves — the setting and the host —
// which is what the meta endpoint would report (deviations.md).
func TestMetaAdvertisesTheApiOnlyWhenOnOnThePlatform(t *testing.T) {
	keys := generatePlatformKeys(t)

	// On, on a platform host: the platform routes answer, so the meta flag
	// would be true.
	on := newPlatformClient(t, keys)

	onCtx, onCancel := context.WithTimeout(on.Context(), 60*time.Second)
	defer onCancel()

	createPlatformTenant(onCtx, t, on, "acme", "acme.localhost", nil, nil)
	_, token := platformUser(onCtx, t, on, keys, true)

	platformGet(t, on, "/api/platform/tenants", platformHost, token).
		AssertOK()

	// On a tenant host: the 404, so the flag would be false there.
	platformGet(t, on, "/api/platform/tenants", "acme.localhost", token).
		AssertStatus(http.StatusNotFound)

	// Off: the 404 on the platform host too, so the flag would be false.
	off := tests.New(t)
	platformGet(t, off, "/api/platform/tenants", platformHost, "").
		AssertStatus(http.StatusNotFound)
}