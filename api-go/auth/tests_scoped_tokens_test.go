package auth_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/webtest"

	"app/auth"
	"app/models"
	"app/passport"
	"app/permissions"
	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
)

// This file ports api/packages/auth/tests/API/ScopedTokensApiTest.php (347
// lines, 24 methods) 1:1: the scoped personal access token issue, list,
// revoke and update, the scope enforcement through the EnforceTokenScopes
// middleware, the resource limits, the per-token rate limit, the token
// presets, the agent audit log and its prune command, the capability document
// and the request id. It also holds the helpers the other three API-test
// ports of task 101339 share: the tenant setup that seeds the auth
// permissions, the role-user factory the PHP makeStudent/makeAdmin/
// makeInstructor helpers map onto, the service-level mint the PHP mint
// helpers map onto, and the audit-row and token-count readers.
//
// The PHP tests run through the Laravel HTTP kernel with actingAs($user,
// 'api') for the signed-in requests and a bearer header for the scoped ones;
// the Go port carries no actingAs, so every signed-in request carries the
// user's login token as a bearer token (issueProfileToken's plain passport
// token) and every scoped request carries the minted secret. The PHP
// $this->app['auth']->forgetGuards() calls reset the guard between requests;
// the Go requests are independent, so the port drops them.

// --- shared helpers ------------------------------------------------------------

// setupScopedTokensTenant prepares tenant for the scoped-token API tests: the
// Passport key pair, the personal access client, the categories table and the
// seeded auth permissions — the admin, tutor and student roles with their
// permission grants, the PHP AuthPermissionSeeder the makeStudent, makeAdmin
// and makeInstructor helpers rely on for their role permissions.
func setupScopedTokensTenant(t *testing.T, client *laraveltest.Client, tenant *tenancy.Tenant) {
	t.Helper()

	setupUserTokensTenant(t, client, tenant)

	if err := tenancy.Run(client.Context(), *tenant, func(ctx context.Context) error {
		return auth.SeedAuthPermissions(ctx)
	}); err != nil {
		t.Fatalf("seeding the auth permissions: %v", err)
	}
}

// makeRoleUser creates a user in the tenant, syncs the named role onto it —
// the PHP makeStudent, makeAdmin and makeInstructor helpers — and answers the
// user with a plain login token issued for it, the bearer token the
// actingAs($user, 'api') requests carry. setupScopedTokensTenant must have run
// for the tenant first, so the role carries its permissions.
func makeRoleUser(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, name, email, role string) (models.User, string) {
	t.Helper()

	user, token := newUserTokenUser(t, client, tenant, name, email)

	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		return permissions.SyncRoles(ctx, &user, role)
	}); err != nil {
		t.Fatalf("syncing the %s role: %v", role, err)
	}

	return user, token
}

// mintScoped issues a scoped personal access token for the user through the
// service — the Go counterpart of the PersonalAccessTokenServiceContract::issue
// the PHP test mint helpers call — and answers the secret carrying the
// ulams_pat_ prefix and the token's id.
func mintScoped(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, user *models.User, name string, scopes []string, days int, kind, agent, createdVia string, rateLimit *int64) (string, string) {
	t.Helper()

	var issued auth.IssuedToken
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		var err error
		issued, err = auth.NewPersonalAccessTokenService().Issue(ctx, tenant.APIHost, user, name, scopes, days, kind, &agent, createdVia, rateLimit, nil, nil)
		return err
	}); err != nil {
		t.Fatalf("issuing the scoped token: %v", err)
	}

	return issued.Secret, issued.Token.ID
}

// mint is the ScopedTokensApiTest mint helper with its defaults: the kind
// 'agent', the agent name 'tester' and the creation channel 'admin'. It
// answers the secret and the token id.
func mint(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, user *models.User, scopes []string, days int) (string, string) {
	t.Helper()

	return mintScoped(t, client, tenant, user, "test token", scopes, days, "agent", "tester", "admin", nil)
}

// mintWith is the mint helper for the calls that pass the $extra array: an
// explicit kind, agent name and per-minute rate limit.
func mintWith(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, user *models.User, scopes []string, days int, kind, agent string, rateLimit *int64) (string, string) {
	t.Helper()

	return mintScoped(t, client, tenant, user, "test token", scopes, days, kind, agent, "admin", rateLimit)
}

// apiRequestWith builds a request to path on host carrying the authorization
// header and the extra headers — the way the PHP audit test carries the
// X-Ulams-Client, Idempotency-Key and X-Request-Id headers.
func apiRequestWith(method, path, host, authorization string, headers map[string]string, body any) *http.Request {
	request := apiRequest(method, path, host, authorization, body)
	for name, value := range headers {
		request.Header.Set(name, value)
	}

	return request
}

// auditRowsOf answers the tenant's agent audit log rows ordered by id.
func auditRowsOf(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant) []auth.AgentAuditLog {
	t.Helper()

	var rows []auth.AgentAuditLog
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		var err error
		rows, err = model.Query[auth.AgentAuditLog]().OrderBy("id").Get(ctx)
		return err
	}); err != nil {
		t.Fatalf("reading the audit rows: %v", err)
	}

	return rows
}

// countLiveTokens answers the number of the user's non-revoked Passport
// tokens, the PHP $user->tokens()->where('revoked', false)->count().
func countLiveTokens(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, userID int64) int {
	t.Helper()

	var count int
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		var err error
		count, err = model.Query[passport.AccessToken]().
			WhereEq("user_id", userID).
			WhereEq("revoked", false).
			Count(ctx)
		return err
	}); err != nil {
		t.Fatalf("counting the live tokens: %v", err)
	}

	return count
}

// scopesEqual reports whether the decoded JSON scope list equals want.
func scopesEqual(got []any, want ...string) bool {
	if len(got) != len(want) {
		return false
	}
	for i, w := range want {
		g, ok := got[i].(string)
		if !ok || g != w {
			return false
		}
	}

	return true
}

// --- the 24 ported test methods --------------------------------------------------

// TestCreateReturnsThePrefixedSecretOnceAndStoresNoSecret ports
// ScopedTokensApiTest::testCreateReturnsThePrefixedSecretOnceAndStoresNoSecret:
// the create answers the 201 with the ulams_pat_-prefixed secret shown once,
// the secret's JWT is stored in neither the token nor the meta table, and the
// list answers the token without the secret.
func TestCreateReturnsThePrefixedSecretOnceAndStoresNoSecret(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	setupScopedTokensTenant(t, client, &a)

	user, loginUser := makeRoleUser(t, client, a, "Alice", "alice@a.test", "student")

	created := client.Do(apiRequest(http.MethodPost, "/api/auth/tokens", tenancytest.HostA, "Bearer "+loginUser, map[string]any{
		"name":             "laptop",
		"scopes":           []string{"learner:read"},
		"expires_in_days":  30,
		"kind":             "cli",
	}))
	created.AssertCreated()

	data := created.JSON[tokenCreatedEnvelope]().Data
	secret, _ := data["token"].(string)
	if !strings.HasPrefix(secret, auth.Prefix) {
		t.Fatalf("the secret %q does not carry the %q prefix", secret, auth.Prefix)
	}
	if scopes, _ := data["scopes"].([]any); !scopesEqual(scopes, "learner:read") {
		t.Errorf("the created scopes = %v, want [learner:read]", data["scopes"])
	}
	if kind, _ := data["kind"].(string); kind != "cli" {
		t.Errorf("the created kind = %v, want cli", data["kind"])
	}
	if revoked, _ := data["revoked"].(bool); revoked {
		t.Error("the created token is revoked, want false")
	}

	// The secret's JWT is stored in neither table: the database keeps the
	// token id and the meta row, never the signed JWT.
	jwt := strings.TrimPrefix(secret, auth.Prefix)
	var tokenRows []passport.AccessToken
	var metaRows []auth.ApiTokenMeta
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		if tokenRows, err = model.Query[passport.AccessToken]().Get(ctx); err != nil {
			return err
		}
		metaRows, err = model.Query[auth.ApiTokenMeta]().Get(ctx)

		return err
	}); err != nil {
		t.Fatalf("reading the token tables: %v", err)
	}
	tokenDump, _ := json.Marshal(tokenRows)
	metaDump, _ := json.Marshal(metaRows)
	if strings.Contains(string(tokenDump), jwt) {
		t.Error("the oauth_access_tokens dump carries the secret's JWT")
	}
	if strings.Contains(string(metaDump), jwt) {
		t.Error("the api_token_meta dump carries the secret's JWT")
	}

	// The list answers the token without the secret.
	list := client.Do(apiRequest(http.MethodGet, "/api/auth/tokens", tenancytest.HostA, "Bearer "+loginUser, nil))
	list.AssertOK()
	if strings.Contains(list.Body, "ulams_pat_") {
		t.Error("the list body carries the ulams_pat_ prefix")
	}

	listEnvelope := list.JSON[tokenListEnvelope]()
	if len(listEnvelope.Data) != 1 {
		t.Fatalf("the list = %d tokens, want 1", len(listEnvelope.Data))
	}
	if _, ok := listEnvelope.Data[0]["token"]; ok {
		t.Error("the list item carries the token secret")
	}

	_ = user
}

// TestCreateValidation ports ScopedTokensApiTest::testCreateValidation: the
// create validates the scopes, the lifetime and the kind, refuses a platform
// scope on a tenant host, refuses a guest, and expands the @author preset and
// the '*' scope.
func TestCreateValidation(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	setupScopedTokensTenant(t, client, &a)

	_, loginUser := makeRoleUser(t, client, a, "Alice", "alice@a.test", "student")

	post := func(body map[string]any) *webtest.Response {
		body["name"] = "x"
		return client.Do(apiRequest(http.MethodPost, "/api/auth/tokens", tenancytest.HostA, "Bearer "+loginUser, body))
	}

	post(map[string]any{"scopes": []string{"nope:read"}}).AssertStatus(http.StatusUnprocessableEntity)
	post(map[string]any{"scopes": []any{}}).AssertStatus(http.StatusUnprocessableEntity)
	post(map[string]any{"scopes": []string{"courses:read"}, "expires_in_days": 366}).AssertStatus(http.StatusUnprocessableEntity)
	post(map[string]any{"scopes": []string{"courses:read"}, "expires_in_days": 0}).AssertStatus(http.StatusUnprocessableEntity)
	post(map[string]any{"scopes": []string{"courses:read"}, "kind": "weird"}).AssertStatus(http.StatusUnprocessableEntity)

	platform := post(map[string]any{"scopes": []string{"platform:read"}})
	platform.AssertStatus(http.StatusUnprocessableEntity)
	platform.AssertJSONPath("message", "Platform scopes can only be granted on a platform host.")

	// A guest is refused.
	client.Do(apiRequest(http.MethodPost, "/api/auth/tokens", tenancytest.HostA, "", map[string]any{
		"name": "x", "scopes": []string{"courses:read"},
	})).AssertUnauthorized()

	// The @author preset expands to its scope list.
	author := post(map[string]any{"scopes": []string{"@author"}})
	author.AssertCreated()
	if scopes, _ := author.JSON[tokenCreatedEnvelope]().Data["scopes"].([]any); !scopesEqual(scopes, "builder:write", "courses:write", "living-course:write", "reports:read") {
		t.Errorf("the @author scopes = %v, want the author preset", author.JSON[tokenCreatedEnvelope]().Data["scopes"])
	}

	// '*' collapses the list to just '*'.
	star := post(map[string]any{"scopes": []string{"courses:read", "*"}})
	star.AssertCreated()
	if scopes, _ := star.JSON[tokenCreatedEnvelope]().Data["scopes"].([]any); !scopesEqual(scopes, "*") {
		t.Errorf("the '*' scopes = %v, want [*]", star.JSON[tokenCreatedEnvelope]().Data["scopes"])
	}
}

// TestTokenLimitPerUser ports ScopedTokensApiTest::testTokenLimitPerUser: the
// ulams_auth.max_tokens_per_user config caps the user's active tokens.
func TestTokenLimitPerUser(t *testing.T) {
	t.Setenv("AUTH_MAX_TOKENS_PER_USER", "2")

	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	setupScopedTokensTenant(t, client, &a)

	user, loginUser := makeRoleUser(t, client, a, "Alice", "alice@a.test", "student")

	mint(t, client, a, &user, []string{"learner:read"}, 30)
	mint(t, client, a, &user, []string{"learner:read"}, 30)

	client.Do(apiRequest(http.MethodPost, "/api/auth/tokens", tenancytest.HostA, "Bearer "+loginUser, map[string]any{
		"name": "x", "scopes": []string{"learner:read"},
	})).AssertStatus(http.StatusUnprocessableEntity)
}

// TestScopesAreEnforcedPerAreaAndMethod ports
// ScopedTokensApiTest::testScopesAreEnforcedPerAreaAndMethod: the scope
// middleware enforces the area and the read/write level per route.
func TestScopesAreEnforcedPerAreaAndMethod(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	setupScopedTokensTenant(t, client, &a)

	admin, _ := makeRoleUser(t, client, a, "Audrey", "admin@a.test", "admin")

	read, _ := mint(t, client, a, &admin, []string{"users:read"}, 30)
	none, _ := mint(t, client, a, &admin, []string{"courses:write"}, 30)
	all, _ := mint(t, client, a, &admin, []string{"*"}, 30)

	// users:read covers the GET of the users area.
	client.Do(apiRequest(http.MethodGet, "/api/admin/users", tenancytest.HostA, "Bearer "+read, nil)).AssertOK()

	// The POST needs users:write; the token carries users:read.
	denied := client.Do(apiRequest(http.MethodPost, "/api/admin/users", tenancytest.HostA, "Bearer "+read, map[string]any{"email": "a@example.com"}))
	denied.AssertStatus(http.StatusForbidden)
	denied.AssertJSONPath("error", "scope_missing")
	denied.AssertJSONPath("required.0", "users:write")

	// The GET needs users:read; the token carries courses:write.
	missing := client.Do(apiRequest(http.MethodGet, "/api/admin/users", tenancytest.HostA, "Bearer "+none, nil))
	missing.AssertStatus(http.StatusForbidden)
	missing.AssertJSONPath("required.0", "users:read")

	// The profile settings need learner:read.
	settings := client.Do(apiRequest(http.MethodGet, "/api/profile/settings", tenancytest.HostA, "Bearer "+read, nil))
	settings.AssertStatus(http.StatusForbidden)
	settings.AssertJSONPath("required.0", "learner:read")

	// '*' covers everything.
	client.Do(apiRequest(http.MethodGet, "/api/admin/users", tenancytest.HostA, "Bearer "+all, nil)).AssertOK()
}

// TestWriteImpliesRead ports ScopedTokensApiTest::testWriteImpliesRead: a
// write scope covers the read of the same area.
func TestWriteImpliesRead(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	setupScopedTokensTenant(t, client, &a)

	admin, _ := makeRoleUser(t, client, a, "Audrey", "admin@a.test", "admin")

	write, _ := mint(t, client, a, &admin, []string{"users:write"}, 30)

	client.Do(apiRequest(http.MethodGet, "/api/admin/users", tenancytest.HostA, "Bearer "+write, nil)).AssertOK()
}

// TestIdentityEndpointsAreOpenToEveryScopedToken ports
// ScopedTokensApiTest::testIdentityEndpointsAreOpenToEveryScopedToken: the
// identity endpoints (profile me) are open to every scoped token, while the
// token list still needs its own scope.
func TestIdentityEndpointsAreOpenToEveryScopedToken(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	setupScopedTokensTenant(t, client, &a)

	user, _ := makeRoleUser(t, client, a, "Alice", "alice@a.test", "student")

	secret, _ := mint(t, client, a, &user, []string{"courses:read"}, 30)

	client.Do(apiRequest(http.MethodGet, "/api/profile/me", tenancytest.HostA, "Bearer "+secret, nil)).AssertOK()

	denied := client.Do(apiRequest(http.MethodGet, "/api/auth/tokens", tenancytest.HostA, "Bearer "+secret, nil))
	denied.AssertStatus(http.StatusForbidden)
	denied.AssertJSONPath("required.0", "tokens:read")
}

// TestCurrentIsPublicAndDescribesTheToken ports
// ScopedTokensApiTest::testCurrentIsPublicAndDescribesTheToken: the current
// endpoint describes the scoped token — its id, the scoped flag, the scopes,
// the kind, the agent name and the owner.
func TestCurrentIsPublicAndDescribesTheToken(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	setupScopedTokensTenant(t, client, &a)

	user, _ := makeRoleUser(t, client, a, "Alice", "alice@a.test", "student")

	secret, id := mintWith(t, client, a, &user, []string{"courses:read"}, 10, "ci", "robot", nil)

	res := client.Do(apiRequest(http.MethodGet, "/api/auth/tokens/current", tenancytest.HostA, "Bearer "+secret, nil))
	res.AssertOK()
	res.AssertJSONPath("data.id", id)
	res.AssertJSONPath("data.scoped", true)
	res.AssertJSONPath("data.scopes.0", "courses:read")
	res.AssertJSONPath("data.kind", "ci")
	res.AssertJSONPath("data.agent_name", "robot")
	res.AssertJSONPath("data.user.id", user.ID)
}

// TestUnmappedRoutesAreDeniedFailClosed ports
// ScopedTokensApiTest::testUnmappedRoutesAreDeniedFailClosed: a route the
// scope map does not name is denied a scoped token (fail closed).
func TestUnmappedRoutesAreDeniedFailClosed(t *testing.T) {
	client := tests.New(t, withMiddlewareTestRoutes())
	a, _ := tenancytest.TwoTenants(t, client)
	setupScopedTokensTenant(t, client, &a)

	user, _ := makeRoleUser(t, client, a, "Alice", "alice@a.test", "student")

	secret, _ := mint(t, client, a, &user, []string{"*"}, 30)

	res := client.Do(apiRequest(http.MethodGet, "/api/unmapped", tenancytest.HostA, "Bearer "+secret, nil))
	res.AssertStatus(http.StatusForbidden)
	res.AssertJSONPath("error", "scope_unmapped")
}

// TestRoutesThatMintUnscopedCredentialsAreNeverAvailable ports
// ScopedTokensApiTest::testRoutesThatMintUnscopedCredentialsAreNeverAvailable:
// the refresh and the password endpoints (the "none" area) are refused to
// every scoped token, even a '*' one.
func TestRoutesThatMintUnscopedCredentialsAreNeverAvailable(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	setupScopedTokensTenant(t, client, &a)

	user, _ := makeRoleUser(t, client, a, "Alice", "alice@a.test", "student")

	secret, _ := mint(t, client, a, &user, []string{"*"}, 30)

	refresh := client.Do(apiRequest(http.MethodGet, "/api/auth/refresh", tenancytest.HostA, "Bearer "+secret, nil))
	refresh.AssertStatus(http.StatusForbidden)
	refresh.AssertJSONPath("error", "scope_forbidden")

	password := client.Do(apiRequest(http.MethodPut, "/api/profile/password", tenancytest.HostA, "Bearer "+secret, map[string]any{}))
	password.AssertStatus(http.StatusForbidden)
	password.AssertJSONPath("error", "scope_forbidden")
}

// TestUnscopedLoginTokensAreUnaffected ports
// ScopedTokensApiTest::testUnscopedLoginTokensAreUnaffected: a plain login
// token reaches every route, and the current endpoint describes it as
// unscoped with the '*' scopes.
func TestUnscopedLoginTokensAreUnaffected(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	setupScopedTokensTenant(t, client, &a)

	user, login := makeRoleUser(t, client, a, "Alice", "alice@a.test", "student")

	client.Do(apiRequest(http.MethodGet, "/api/profile/settings", tenancytest.HostA, "Bearer "+login, nil)).AssertOK()

	current := client.Do(apiRequest(http.MethodGet, "/api/auth/tokens/current", tenancytest.HostA, "Bearer "+login, nil))
	current.AssertOK()
	current.AssertJSONPath("data.scoped", false)
	current.AssertJSONPath("data.scopes.0", "*")

	_ = user
}

// TestBareJwtAndPrefixedTokensBothAuthenticate ports
// ScopedTokensApiTest::testBareJwtAndPrefixedTokensBothAuthenticate: the
// prefixed secret and the bare JWT both authenticate.
func TestBareJwtAndPrefixedTokensBothAuthenticate(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	setupScopedTokensTenant(t, client, &a)

	user, _ := makeRoleUser(t, client, a, "Alice", "alice@a.test", "student")

	secret, _ := mint(t, client, a, &user, []string{"learner:read"}, 30)

	client.Do(apiRequest(http.MethodGet, "/api/profile/settings", tenancytest.HostA, "Bearer "+secret, nil)).AssertOK()
	client.Do(apiRequest(http.MethodGet, "/api/profile/settings", tenancytest.HostA, "Bearer "+strings.TrimPrefix(secret, auth.Prefix), nil)).AssertOK()
}

// TestScopesNeverWidenThePermissionsOfTheUser ports
// ScopedTokensApiTest::testScopesNeverWidenThePermissionsOfTheUser: a '*'
// token of a student still fails the admin route's policy — the scopes only
// narrow, the user's permissions still apply.
func TestScopesNeverWidenThePermissionsOfTheUser(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	setupScopedTokensTenant(t, client, &a)

	student, _ := makeRoleUser(t, client, a, "Sam", "student@a.test", "student")

	secret, _ := mint(t, client, a, &student, []string{"*"}, 30)

	client.Do(apiRequest(http.MethodGet, "/api/admin/users", tenancytest.HostA, "Bearer "+secret, nil)).AssertForbidden()
}

// TestRevokedTokensAreRefusedAndOwnersCanRevoke ports
// ScopedTokensApiTest::testRevokedTokensAreRefusedAndOwnersCanRevoke: the
// owner revokes their own token, the revoked token is refused, and the
// include_revoked list carries it as revoked.
func TestRevokedTokensAreRefusedAndOwnersCanRevoke(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	setupScopedTokensTenant(t, client, &a)

	user, loginUser := makeRoleUser(t, client, a, "Alice", "alice@a.test", "student")

	secret, id := mint(t, client, a, &user, []string{"tokens:write", "learner:read"}, 30)

	client.Do(apiRequest(http.MethodGet, "/api/profile/settings", tenancytest.HostA, "Bearer "+secret, nil)).AssertOK()

	client.Do(apiRequest(http.MethodDelete, "/api/auth/tokens/"+id, tenancytest.HostA, "Bearer "+secret, map[string]any{})).AssertOK()

	client.Do(apiRequest(http.MethodGet, "/api/profile/settings", tenancytest.HostA, "Bearer "+secret, nil)).AssertUnauthorized()

	live := client.Do(apiRequest(http.MethodGet, "/api/auth/tokens", tenancytest.HostA, "Bearer "+loginUser, nil))
	live.AssertOK()
	live.AssertJSONCount("data", 0)

	withRevoked := client.Do(apiRequest(http.MethodGet, "/api/auth/tokens?include_revoked=1", tenancytest.HostA, "Bearer "+loginUser, nil))
	withRevoked.AssertOK()
	withRevoked.AssertJSONPath("data.0.revoked", true)
}

// TestUsersCannotSeeOrRevokeEachOthersTokens ports
// ScopedTokensApiTest::testUsersCannotSeeOrRevokeEachOthersTokens: one user's
// tokens are invisible and irrevocable to another; an unknown id answers the
// 404 and a malformed one the 404 too.
func TestUsersCannotSeeOrRevokeEachOthersTokens(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	setupScopedTokensTenant(t, client, &a)

	userA, _ := makeRoleUser(t, client, a, "Alice", "alice@a.test", "student")
	_, loginB := makeRoleUser(t, client, a, "Bob", "bob@a.test", "student")

	_, idA := mint(t, client, a, &userA, []string{"learner:read"}, 30)

	empty := client.Do(apiRequest(http.MethodGet, "/api/auth/tokens", tenancytest.HostA, "Bearer "+loginB, nil))
	empty.AssertOK()
	empty.AssertJSONCount("data", 0)

	client.Do(apiRequest(http.MethodDelete, "/api/auth/tokens/"+idA, tenancytest.HostA, "Bearer "+loginB, nil)).AssertForbidden()
	client.Do(apiRequest(http.MethodDelete, "/api/auth/tokens/"+strings.Repeat("a", 80), tenancytest.HostA, "Bearer "+loginB, nil)).AssertNotFound()
	client.Do(apiRequest(http.MethodDelete, "/api/auth/tokens/not%20valid!", tenancytest.HostA, "Bearer "+loginB, nil)).AssertNotFound()

	// The token A minted is still live: the PHP asserts the specific token
	// is not revoked (assertFalse(find($idA)->token->revoked)), not that the
	// user holds exactly one token — the user also carries the plain login
	// token makeRoleUser issues for it.
	if tokenRevoked(t, client, a, idA) {
		t.Error("the token A minted is revoked, want it live")
	}
}

// TestAdminListsAndRevokesEverythingStudentsAndGuestsCannot ports
// ScopedTokensApiTest::testAdminListsAndRevokesEverythingStudentsAndGuestsCannot:
// the admin lists and revokes every token; a student sees only their own and
// may revoke their own through the admin route; a guest is refused.
func TestAdminListsAndRevokesEverythingStudentsAndGuestsCannot(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	setupScopedTokensTenant(t, client, &a)

	student, loginStudent := makeRoleUser(t, client, a, "Sam", "student@a.test", "student")
	_, loginAdmin := makeRoleUser(t, client, a, "Audrey", "admin@a.test", "admin")

	_, id := mint(t, client, a, &student, []string{"learner:read"}, 30)

	// The student lacks token_manage: the admin list and the audit are refused.
	client.Do(apiRequest(http.MethodGet, "/api/admin/tokens", tenancytest.HostA, "Bearer "+loginStudent, nil)).AssertForbidden()

	// The owner may revoke their own token through the admin route.
	client.Do(apiRequest(http.MethodDelete, "/api/admin/tokens/"+id, tenancytest.HostA, "Bearer "+loginStudent, nil)).AssertOK()

	client.Do(apiRequest(http.MethodGet, "/api/admin/agent-audit", tenancytest.HostA, "Bearer "+loginStudent, nil)).AssertForbidden()

	// A guest is refused.
	client.Do(apiRequest(http.MethodGet, "/api/admin/tokens", tenancytest.HostA, "", nil)).AssertUnauthorized()

	_, id2 := mint(t, client, a, &student, []string{"learner:read"}, 30)

	list := client.Do(apiRequest(http.MethodGet, "/api/admin/tokens?user_id="+itoa(student.ID), tenancytest.HostA, "Bearer "+loginAdmin, nil))
	list.AssertOK()
	listEnvelope := list.JSON[tokenListEnvelope]()
	if len(listEnvelope.Data) != 1 {
		t.Fatalf("the admin list = %d tokens, want 1", len(listEnvelope.Data))
	}
	if got, _ := listEnvelope.Data[0]["id"].(string); got != id2 {
		t.Errorf("the listed id = %v, want %v", listEnvelope.Data[0]["id"], id2)
	}

	client.Do(apiRequest(http.MethodDelete, "/api/admin/tokens/"+id2, tenancytest.HostA, "Bearer "+loginAdmin, nil)).AssertOK()

	both := client.Do(apiRequest(http.MethodGet, "/api/admin/tokens?include_revoked=1&kind=agent", tenancytest.HostA, "Bearer "+loginAdmin, nil))
	both.AssertOK()
	both.AssertJSONCount("data", 2)

	client.Do(apiRequest(http.MethodGet, "/api/admin/tokens?kind=bogus", tenancytest.HostA, "Bearer "+loginAdmin, nil)).AssertStatus(http.StatusUnprocessableEntity)
}

// TestATokenCannotGrantMoreThanItHas ports
// ScopedTokensApiTest::testATokenCannotGrantMoreThanItHas: a token mints a
// child token whose scopes it covers — an uncovered scope and '*' are refused.
func TestATokenCannotGrantMoreThanItHas(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	setupScopedTokensTenant(t, client, &a)

	user, _ := makeRoleUser(t, client, a, "Taylor", "taylor@a.test", "tutor")

	secret, _ := mint(t, client, a, &user, []string{"tokens:write", "courses:read"}, 30)

	client.Do(apiRequest(http.MethodPost, "/api/auth/tokens", tenancytest.HostA, "Bearer "+secret, map[string]any{
		"name": "child", "scopes": []string{"courses:write"},
	})).AssertStatus(http.StatusUnprocessableEntity)

	client.Do(apiRequest(http.MethodPost, "/api/auth/tokens", tenancytest.HostA, "Bearer "+secret, map[string]any{
		"name": "child", "scopes": []string{"courses:read"},
	})).AssertCreated()

	client.Do(apiRequest(http.MethodPost, "/api/auth/tokens", tenancytest.HostA, "Bearer "+secret, map[string]any{
		"name": "child", "scopes": []string{"*"},
	})).AssertStatus(http.StatusUnprocessableEntity)
}

// TestMutationsAndPersonalDataReadsAreAudited ports
// ScopedTokensApiTest::testMutationsAndPersonalDataReadsAreAudited: the
// mutations and the personal-data reads (the users and reports areas) are
// audited; the learner read is not; the audit row carries the token, the
// user, the agent, the client, the idempotency key, the path and the
// duration, and never the request body.
func TestMutationsAndPersonalDataReadsAreAudited(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	setupScopedTokensTenant(t, client, &a)

	admin, _ := makeRoleUser(t, client, a, "Audrey", "admin@a.test", "admin")

	secret, id := mintWith(t, client, a, &admin, []string{"users:write", "learner:read"}, 30, "agent", "claude-code", nil)
	headers := map[string]string{
		"X-Ulams-Client":  "cli",
		"Idempotency-Key": "k-1",
		"X-Request-Id":    "01JABCDEFGHJKMNPQRSTVWXYZ0",
	}
	bearer := "Bearer " + secret

	// The learner read is not audited.
	client.Do(apiRequestWith(http.MethodGet, "/api/profile/settings", tenancytest.HostA, bearer, headers, nil)).AssertOK()
	if count := len(auditRowsOf(t, client, a)); count != 0 {
		t.Fatalf("the audit rows after the learner read = %d, want 0", count)
	}

	// The users read is audited.
	client.Do(apiRequestWith(http.MethodGet, "/api/admin/users", tenancytest.HostA, bearer, headers, nil)).AssertOK()

	// The write is audited (its body fails validation, the row stays).
	client.Do(apiRequestWith(http.MethodPost, "/api/admin/users", tenancytest.HostA, bearer, headers, map[string]any{
		"email":    "secret-body@example.com",
		"password": "hunter2hunter2",
	}))

	rows := auditRowsOf(t, client, a)
	if len(rows) != 2 {
		t.Fatalf("the audit rows = %d, want 2", len(rows))
	}
	if rows[0].Method != "GET" || rows[1].Method != "POST" {
		t.Errorf("the audited methods = %s, %s, want GET, POST", rows[0].Method, rows[1].Method)
	}

	post := rows[1]
	if post.TokenID == nil || *post.TokenID != id {
		t.Errorf("the audit token_id = %v, want %v", post.TokenID, id)
	}
	if post.UserID == nil || *post.UserID != admin.ID {
		t.Errorf("the audit user_id = %v, want %d", post.UserID, admin.ID)
	}
	if post.AgentName == nil || *post.AgentName != "claude-code" {
		t.Errorf("the audit agent_name = %v, want claude-code", post.AgentName)
	}
	if post.Client == nil || *post.Client != "cli" {
		t.Errorf("the audit client = %v, want cli", post.Client)
	}
	if post.IdempotencyKey == nil || *post.IdempotencyKey != "k-1" {
		t.Errorf("the audit idempotency_key = %v, want k-1", post.IdempotencyKey)
	}
	if post.Path != "/api/admin/users" {
		t.Errorf("the audit path = %v, want /api/admin/users", post.Path)
	}
	if post.DurationMs == nil {
		t.Error("the audit duration_ms is null")
	}

	dump, _ := json.Marshal(rows)
	if strings.Contains(string(dump), "secret-body") {
		t.Error("the audit dump carries the request body's email")
	}
	if strings.Contains(string(dump), "hunter2") {
		t.Error("the audit dump carries the request body's password")
	}

	// The meta row's last_used_at is set.
	var meta auth.ApiTokenMeta
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		meta, err = model.Query[auth.ApiTokenMeta]().WhereEq("token_id", id).First(ctx)
		return err
	}); err != nil {
		t.Fatalf("reading the meta row: %v", err)
	}
	if meta.LastUsedAt == nil {
		t.Error("the meta last_used_at is null")
	}

	// A failed write is logged too.
	client.Do(apiRequestWith(http.MethodDelete, "/api/admin/users/999999", tenancytest.HostA, bearer, headers, map[string]any{})).
		AssertStatus(http.StatusUnprocessableEntity)

	rows = auditRowsOf(t, client, a)
	if len(rows) != 3 {
		t.Fatalf("the audit rows = %d, want 3", len(rows))
	}
	if rows[2].Status != 422 {
		t.Errorf("the last audit status = %d, want 422", rows[2].Status)
	}
}

// TestScopeDenialsAreAuditedToo ports
// ScopedTokensApiTest::testScopeDenialsAreAuditedToo: a scope denial (403) is
// audited too.
func TestScopeDenialsAreAuditedToo(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	setupScopedTokensTenant(t, client, &a)

	admin, _ := makeRoleUser(t, client, a, "Audrey", "admin@a.test", "admin")

	secret, _ := mint(t, client, a, &admin, []string{"users:read"}, 30)

	client.Do(apiRequest(http.MethodPost, "/api/admin/users", tenancytest.HostA, "Bearer "+secret, map[string]any{})).
		AssertStatus(http.StatusForbidden)

	rows := auditRowsOf(t, client, a)
	if len(rows) == 0 {
		t.Fatal("the audit log is empty, want the denial")
	}
	if rows[len(rows)-1].Status != 403 {
		t.Errorf("the last audit status = %d, want 403", rows[len(rows)-1].Status)
	}
}

// TestAdminReadsTheAuditLogWithFilters ports
// ScopedTokensApiTest::testAdminReadsTheAuditLogWithFilters: the admin reads
// the token's audit and the whole agent audit log with its filters; the
// non-admin is refused; a bad date range is a 422.
func TestAdminReadsTheAuditLogWithFilters(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	setupScopedTokensTenant(t, client, &a)

	admin, loginAdmin := makeRoleUser(t, client, a, "Audrey", "admin@a.test", "admin")
	_, loginOther := makeRoleUser(t, client, a, "Taylor", "taylor@a.test", "tutor")

	secret1, id1 := mint(t, client, a, &admin, []string{"users:write"}, 30)

	// The write creates an audit row.
	client.Do(apiRequest(http.MethodPost, "/api/admin/users", tenancytest.HostA, "Bearer "+secret1, map[string]any{}))

	tokenAudit := client.Do(apiRequest(http.MethodGet, "/api/admin/tokens/"+id1+"/audit", tenancytest.HostA, "Bearer "+loginAdmin, nil))
	tokenAudit.AssertOK()
	tokenAudit.AssertJSONPath("data.0.method", "POST")

	byToken := client.Do(apiRequest(http.MethodGet, "/api/admin/agent-audit?token_id="+id1, tenancytest.HostA, "Bearer "+loginAdmin, nil))
	byToken.AssertOK()
	byToken.AssertJSONCount("data", 1)

	unknown := client.Do(apiRequest(http.MethodGet, "/api/admin/agent-audit?token_id=zzz", tenancytest.HostA, "Bearer "+loginAdmin, nil))
	unknown.AssertOK()
	unknown.AssertJSONCount("data", 0)

	byUser := client.Do(apiRequest(http.MethodGet, "/api/admin/agent-audit?user_id="+itoa(admin.ID)+"&from=2000-01-01&to=2100-01-01", tenancytest.HostA, "Bearer "+loginAdmin, nil))
	byUser.AssertOK()
	byUser.AssertJSONCount("data", 1)

	client.Do(apiRequest(http.MethodGet, "/api/admin/agent-audit?from=2100-01-01&to=2000-01-01", tenancytest.HostA, "Bearer "+loginAdmin, nil)).
		AssertStatus(http.StatusUnprocessableEntity)

	client.Do(apiRequest(http.MethodGet, "/api/admin/tokens/"+id1+"/audit", tenancytest.HostA, "Bearer "+loginOther, nil)).AssertForbidden()
	client.Do(apiRequest(http.MethodGet, "/api/admin/agent-audit", tenancytest.HostA, "Bearer "+loginOther, nil)).AssertForbidden()
}

// TestAuditRowsArePrunedAfterTheRetentionPeriod ports
// ScopedTokensApiTest::testAuditRowsArePrunedAfterTheRetentionPeriod: the
// prune command deletes the audit rows older than the retention period.
func TestAuditRowsArePrunedAfterTheRetentionPeriod(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	setupScopedTokensTenant(t, client, &a)

	insertAuditRows(t, client, a,
		map[string]any{"method": "POST", "path": "/x", "status": 200, "created_at": client.Now().AddDate(0, 0, -400)},
		map[string]any{"method": "POST", "path": "/y", "status": 200, "created_at": client.Now()},
	)

	// The prune runs in the tenant's context, the way the PHP artisan call
	// runs in the test's current tenant; runAuthCommand is the suite's
	// pattern for the tenant-bound pruners (commands_test.go).
	runAuthCommand(t, client, a, &auth.PruneAgentAuditCommand{}, "")

	rows := auditRowsOf(t, client, a)
	if len(rows) != 1 || rows[0].Path != "/y" {
		paths := make([]string, 0, len(rows))
		for _, row := range rows {
			paths = append(paths, row.Path)
		}
		t.Errorf("the remaining audit paths = %v, want [/y]", paths)
	}
}

// TestPerTokenRateLimit ports ScopedTokensApiTest::testPerTokenRateLimit: the
// per-token rate limit allows two requests per minute; the third is refused
// with the rate_limited envelope.
func TestPerTokenRateLimit(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	setupScopedTokensTenant(t, client, &a)

	user, _ := makeRoleUser(t, client, a, "Alice", "alice@a.test", "student")

	limit := int64(2)
	secret, _ := mintWith(t, client, a, &user, []string{"learner:read"}, 30, "agent", "tester", &limit)

	bearer := "Bearer " + secret
	client.Do(apiRequest(http.MethodGet, "/api/profile/settings", tenancytest.HostA, bearer, nil)).AssertOK()
	client.Do(apiRequest(http.MethodGet, "/api/profile/settings", tenancytest.HostA, bearer, nil)).AssertOK()

	limited := client.Do(apiRequest(http.MethodGet, "/api/profile/settings", tenancytest.HostA, bearer, nil))
	limited.AssertStatus(http.StatusTooManyRequests)
	limited.AssertJSONPath("error", "rate_limited")
}

// TestMetaDescribesTheHost ports ScopedTokensApiTest::testMetaDescribesTheHost:
// the capability document answers the api, the contract, the host's kind and
// the feature flags; on a platform host the kind is platform.
func TestMetaDescribesTheHost(t *testing.T) {
	client := handlerClient(t, nil)
	tenancytest.TwoTenants(t, client)

	res := client.Do(apiRequest(http.MethodGet, "/api/meta", tenancytest.HostA, "", nil))
	res.AssertOK()
	res.AssertJSONPath("data.api", "ulams")
	res.AssertJSONPath("data.contract", 1)
	res.AssertJSONPath("data.kind", "tenant")
	res.AssertJSONPath("data.features.scopedTokens", true)
	res.AssertJSONPath("data.features.idempotency", true)
	res.AssertJSONPath("data.features.platformApi", false)
	res.AssertJSONPathWhere("data.features.deviceLogin", func(v bool) bool { return true })

	// On a platform host the kind is platform. The test environment carries
	// localhost among the platform hosts, so a request to it answers the
	// platform kind without a config rewrite.
	platform := client.Do(apiRequest(http.MethodGet, "/api/meta", "localhost", "", nil))
	platform.AssertOK()
	platform.AssertJSONPath("data.kind", "platform")
}

// TestPlatformHostsCapLifetimeAtThirtyDays ports
// ScopedTokensApiTest::testPlatformHostsCapLifetimeAtThirtyDays: on a
// platform host a token lives at most 30 days. The PHP rewrites the platform
// hosts and posts through the HTTP kernel; the Go port exercises the same
// lifetime ceiling through the service with the platform host, the per-tenant
// databases leaving the platform host no tenant to post into.
func TestPlatformHostsCapLifetimeAtThirtyDays(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	setupScopedTokensTenant(t, client, &a)

	admin, _ := makeRoleUser(t, client, a, "Audrey", "admin@a.test", "admin")

	issue := func(days int) error {
		var err error
		if runErr := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
			_, err = auth.NewPersonalAccessTokenService().Issue(ctx, "localhost", &admin, "p",
				[]string{"platform:read"}, days, "agent", strPtr("tester"), "admin", nil, nil, nil)
			return nil
		}); runErr != nil {
			return runErr
		}
		return err
	}

	if err := issue(31); err == nil {
		t.Error("the 31-day platform token was accepted, want a 422")
	} else if status, _ := serviceError(t, err); status != http.StatusUnprocessableEntity {
		t.Errorf("the 31-day platform token status = %d, want 422", status)
	}

	if err := issue(30); err != nil {
		t.Errorf("the 30-day platform token was refused: %v", err)
	}
}

// TestRequestIdIsEchoedOrGenerated ports
// ScopedTokensApiTest::testRequestIdIsEchoedOrGenerated: the request id is
// echoed when it is a ULID, and replaced with a generated ULID otherwise.
func TestRequestIdIsEchoedOrGenerated(t *testing.T) {
	client := handlerClient(t, nil)
	tenancytest.TwoTenants(t, client)

	id := "01JABCDEFGHJKMNPQRSTVWXYZ0"
	echoed := client.Do(apiRequestWith(http.MethodGet, "/api/meta", tenancytest.HostA, "", map[string]string{"X-Request-Id": id}, nil))
	echoed.AssertOK()
	if got := echoed.Header.Get("X-Request-Id"); got != id {
		t.Errorf("the echoed request id = %q, want %q", got, id)
	}

	generated := client.Do(apiRequestWith(http.MethodGet, "/api/meta", tenancytest.HostA, "", map[string]string{"X-Request-Id": "not valid"}, nil))
	generated.AssertOK()
	value := generated.Header.Get("X-Request-Id")
	if value == "not valid" {
		t.Error("the invalid request id was echoed, want a generated one")
	}
	if len(value) != 26 {
		t.Errorf("the generated request id %q is not a 26-character ULID", value)
	}
}

// strPtr answers a pointer to the string.
func strPtr(s string) *string { return &s }

// itoa answers the decimal string of the int64, the way the PHP string
// concatenation of the user id does.
func itoa(v int64) string {
	return strconv.FormatInt(v, 10)
}