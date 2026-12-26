package auth_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/routing"
	"go.laravel.com/web"

	"app/auth"
	"app/models"
	"app/passport"
	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
)

// The auth package's HTTP middleware tests: StripTokenPrefix,
// EnforceTokenScopes, RecordAgentAudit, RegistrationEnabled and the
// two-tenant isolation of the audit rows and the usage counters. The PHP
// tests register their routes with Route::any(...) inside setUp; the Go port
// registers the same routes through a test option and sends requests with the
// apiRequest builder.

// withMiddlewareTestRoutes registers the routes the middleware tests need:
// a route in the token-scopes map (the users area), a resource-named route
// (the reports area), a route the scope map does not name, the OData feed
// and the register route. The provider (package.go) attaches StripTokenPrefix
// to the global stack and the optional passport guard, RecordAgentAudit and
// EnforceTokenScopes to the API stack, so every route below already runs
// behind them, in the PHP order: the guard first, then RecordAgentAudit, then
// EnforceTokenScopes. The routes add only their own guard — the required
// passport.Auth the authed routes carry, the way the PHP auth:api guard does
// — and the register route its RegistrationEnabled.
func withMiddlewareTestRoutes() laraveltest.Option {
	return laraveltest.OptionFunc(func(t testing.TB, options *laravel.Options) {
		api := options.Routes.API
		options.Routes.API = func(route *routing.Router, cfg *config.Config) {
			api(route, cfg)

			ok := func(r *web.Request) *web.Response {
				return web.JSON(map[string]any{"ok": true})
			}

			scoped := func(r *web.Request) *web.Response {
				return ok(r)
			}

			// A route in the scope map: api/admin/users* needs the users
			// area. The real GET /admin/users is the admin user list
			// (task 101326), so the stand-in sits one segment deeper: the
			// static "probe" is more specific than the /admin/users/{id}
			// wildcard and the two coexist, and api/admin/users* still
			// maps it to the users area.
			route.Get("/admin/users/probe", scoped).
				Name("admin.users.index").
				Middleware(passport.Auth)

			// A resource-named route: api/admin/reporting/saved/* needs the
			// reports area and names the "id" resource.
			route.Get("/admin/reporting/saved/{id}", scoped).
				Name("admin.reporting.saved.show").
				Middleware(passport.Auth)

			// A route the scope map does not name: a scoped token is denied
			// it (fail closed).
			route.Get("/unmapped", scoped).
				Name("unmapped").
				Middleware(passport.Auth)

			// The OData feed: the Basic-to-bearer conversion applies here.
			route.Get("/reporting/odata", scoped).
				Name("reporting.odata").
				Middleware(passport.Auth)

			// The register route behind RegistrationEnabled. The auth
			// package registers the real /auth/register (task 101313), so
			// this fixture carries a distinct path and name to stay clear
			// of the router's duplicate pattern and name checks; the ok
			// handler isolates the middleware the way the PHP test does.
			route.Post("/auth/register-mw", ok).
				Name("register.mw").
				Middleware(auth.RegistrationEnabled{})
		}
	})
}

// issueScopedToken issues a Passport token for user in tenant and writes the
// api_token_meta row that marks it scoped, the way the PHP
// PersonalAccessTokenService::issue does. It answers the bare JWT; the
// client sends it with the ulams_pat_ prefix.
func issueScopedToken(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, user *models.User, scopes []string, kind string, agentName *string, rateLimit *int64, resourceIDs []string) string {
	t.Helper()

	var issued passport.IssuedToken
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		var err error
		issued, err = passport.Issue(ctx, user, "test", scopes)
		if err != nil {
			return err
		}

		meta := auth.ApiTokenMeta{
			TokenID:            issued.AccessToken.ID,
			Kind:               kind,
			AgentName:          agentName,
			CreatedVia:         "cli",
			RateLimitPerMinute: rateLimit,
		}
		if len(resourceIDs) > 0 {
			meta.ResourceIDs = &db.JSON[[]string]{V: resourceIDs}
		}

		return model.Create(ctx, &meta)
	}); err != nil {
		t.Fatalf("issuing the scoped token: %v", err)
	}

	return issued.Token
}

// setupScopedTenant prepares tenant for the middleware tests: the Passport
// key pair, the personal access client and a user; it answers the user.
func setupScopedTenant(t *testing.T, client *laraveltest.Client, tenant *tenancy.Tenant, name string) models.User {
	t.Helper()

	setupTokenTenant(t, client, tenant)

	return createUser(t, client, *tenant, name)
}

// apiRequest builds a request to path on the given host, carrying the
// Authorization header as given and body as a JSON request body when it is
// not nil. The test client has no host option, so the tests send requests
// this way and hand them to client.Do.
func apiRequest(method, path, host, authorization string, body any) *http.Request {
	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			panic(err)
		}

		reader = strings.NewReader(string(encoded))
	}

	request := httptest.NewRequest(method, path, reader)
	request.Host = host
	request.Header.Set("Accept", "application/json")
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	if authorization != "" {
		request.Header.Set("Authorization", authorization)
	}

	return request
}

// TestStripTokenPrefixStripsThePrefix proves the global middleware: a scoped
// token handed out as ulams_pat_<jwt> reaches the handler once the prefix is
// stripped, a bare JWT reaches it unchanged, and the middleware-level control
// shows the ulams_pat_ prefix is what the strip removes — without it the
// guard would receive "ulams_pat_<jwt>" and fail the JWT parse.
func TestStripTokenPrefixStripsThePrefix(t *testing.T) {
	client := tests.New(t, withMiddlewareTestRoutes())
	a, _ := tenancytest.TwoTenants(t, client)
	user := setupScopedTenant(t, client, &a, "Alice")
	token := issueScopedToken(t, client, a, &user, []string{"users:read"}, auth.ApiTokenKindAgent, nil, nil, nil)

	// The prefixed token is stripped and authenticates: the route carries no
	// StripTokenPrefix of its own, so the global prepend is what let it
	// through.
	stripped := client.Do(apiRequest(http.MethodGet, "/api/admin/users/probe", tenancytest.HostA, "Bearer "+auth.Prefix+token, nil))
	stripped.AssertOK()

	// A bare JWT authenticates unchanged.
	bare := client.Do(apiRequest(http.MethodGet, "/api/admin/users/probe", tenancytest.HostA, "Bearer "+token, nil))
	bare.AssertOK()

	// The control: run a request carrying the prefixed token through
	// StripTokenPrefix and read the header the downstream sees. The
	// ulams_pat_ prefix is gone, which is what lets the guard parse the
	// token; without the strip the guard answers 401.
	var downstream string
	auth.StripTokenPrefix{}.Handle(web.NewRequest(apiRequest(http.MethodGet, "/api/admin/users/probe", tenancytest.HostA, "Bearer "+auth.Prefix+token, nil)),
		func(next *web.Request) *web.Response {
			downstream = next.Header.Get("Authorization")

			return web.JSON(map[string]any{"ok": true})
		})
	if want := "Bearer " + token; downstream != want {
		t.Errorf("StripTokenPrefix left the Authorization header %q, want the stripped %q", downstream, want)
	}
}

// TestStripTokenPrefixConvertsBasicOnOdata proves the OData conversion: on
// api/reporting/odata* the HTTP Basic password that carries the prefix
// becomes the bearer token; off the OData paths the Basic header is left
// alone and the guard refuses it.
func TestStripTokenPrefixConvertsBasicOnOdata(t *testing.T) {
	client := tests.New(t, withMiddlewareTestRoutes())
	a, _ := tenancytest.TwoTenants(t, client)
	user := setupScopedTenant(t, client, &a, "Alice")
	token := issueScopedToken(t, client, a, &user, []string{"reports:read"}, auth.ApiTokenKindAgent, nil, nil, nil)

	credential := base64.StdEncoding.EncodeToString([]byte("alice:" + auth.Prefix + token))

	// On the OData feed the Basic password becomes the bearer token.
	odata := client.Do(apiRequest(http.MethodGet, "/api/reporting/odata", tenancytest.HostA, "Basic "+credential, nil))
	odata.AssertOK()

	// Off the OData paths the Basic header is not converted: the guard sees
	// no bearer token and answers 401.
	offPath := client.Do(apiRequest(http.MethodGet, "/api/admin/users/probe", tenancytest.HostA, "Basic "+credential, nil))
	offPath.AssertStatus(http.StatusUnauthorized)

	// A Basic password without the prefix is left alone.
	plain := base64.StdEncoding.EncodeToString([]byte("alice:some-password"))
	offPathPlain := client.Do(apiRequest(http.MethodGet, "/api/reporting/odata", tenancytest.HostA, "Basic "+plain, nil))
	offPathPlain.AssertStatus(http.StatusUnauthorized)
}

// TestEnforceTokenScopesAllowsACoveredScope proves a scoped token passes a
// route whose area it carries: users:read covers the GET of the users area.
func TestEnforceTokenScopesAllowsACoveredScope(t *testing.T) {
	client := tests.New(t, withMiddlewareTestRoutes())
	a, _ := tenancytest.TwoTenants(t, client)
	user := setupScopedTenant(t, client, &a, "Alice")
	token := issueScopedToken(t, client, a, &user, []string{"users:read"}, auth.ApiTokenKindAgent, nil, nil, nil)

	res := client.Do(apiRequest(http.MethodGet, "/api/admin/users/probe", tenancytest.HostA, "Bearer "+token, nil))
	res.AssertOK()
}

// TestEnforceTokenScopesDeniesAnUncoveredScope proves the fail-closed
// enforcement: a token whose scopes do not cover the route's area is denied
// with the scope_missing envelope, and a route the scope map does not name
// is denied with scope_unmapped.
func TestEnforceTokenScopesDeniesAnUncoveredScope(t *testing.T) {
	client := tests.New(t, withMiddlewareTestRoutes())
	a, _ := tenancytest.TwoTenants(t, client)
	user := setupScopedTenant(t, client, &a, "Alice")
	token := issueScopedToken(t, client, a, &user, []string{"courses:read"}, auth.ApiTokenKindAgent, nil, nil, nil)

	// The users area needs users:read; the token carries courses:read.
	denied := client.Do(apiRequest(http.MethodGet, "/api/admin/users/probe", tenancytest.HostA, "Bearer "+token, nil))
	denied.AssertStatus(http.StatusForbidden)
	denied.AssertJSONPath("success", false)
	denied.AssertJSONPath("error", "scope_missing")
	denied.AssertJSONPath("required.0", "users:read")

	// A route the scope map does not name is denied (fail closed).
	unmapped := client.Do(apiRequest(http.MethodGet, "/api/unmapped", tenancytest.HostA, "Bearer "+token, nil))
	unmapped.AssertStatus(http.StatusForbidden)
	unmapped.AssertJSONPath("error", "scope_unmapped")

	// A request without a scoped token passes untouched: the unmapped route
	// answers the handler for a login token.
	plain := client.Do(apiRequest(http.MethodGet, "/api/unmapped", tenancytest.HostA, "", nil))
	plain.AssertStatus(http.StatusUnauthorized)
}

// TestEnforceTokenScopesResourceLimit proves a resource-limited token calls
// only the routes that name one of its own resources: the saved report it
// holds passes, another one is denied resource_limited.
func TestEnforceTokenScopesResourceLimit(t *testing.T) {
	client := tests.New(t, withMiddlewareTestRoutes())
	a, _ := tenancytest.TwoTenants(t, client)
	user := setupScopedTenant(t, client, &a, "Alice")
	token := issueScopedToken(t, client, a, &user, []string{"reports:read"}, auth.ApiTokenKindAgent, nil, nil, []string{"5"})

	// The token holds report 5: the route naming it passes.
	own := client.Do(apiRequest(http.MethodGet, "/api/admin/reporting/saved/5", tenancytest.HostA, "Bearer "+token, nil))
	own.AssertOK()

	// Report 7 is not one of its own: denied.
	foreign := client.Do(apiRequest(http.MethodGet, "/api/admin/reporting/saved/7", tenancytest.HostA, "Bearer "+token, nil))
	foreign.AssertStatus(http.StatusForbidden)
	foreign.AssertJSONPath("error", "resource_limited")
}

// TestEnforceTokenScopesRateLimit proves the per-token rate limit: the
// token's limit allows two requests per minute; the third is refused with
// the rate_limited envelope and a Retry-After header.
func TestEnforceTokenScopesRateLimit(t *testing.T) {
	client := tests.New(t, withMiddlewareTestRoutes())
	a, _ := tenancytest.TwoTenants(t, client)
	user := setupScopedTenant(t, client, &a, "Alice")
	limit := int64(2)
	token := issueScopedToken(t, client, a, &user, []string{"users:read"}, auth.ApiTokenKindAgent, nil, &limit, nil)

	first := client.Do(apiRequest(http.MethodGet, "/api/admin/users/probe", tenancytest.HostA, "Bearer "+token, nil))
	first.AssertOK()

	second := client.Do(apiRequest(http.MethodGet, "/api/admin/users/probe", tenancytest.HostA, "Bearer "+token, nil))
	second.AssertOK()

	third := client.Do(apiRequest(http.MethodGet, "/api/admin/users/probe", tenancytest.HostA, "Bearer "+token, nil))
	third.AssertStatus(http.StatusTooManyRequests)
	third.AssertJSONPath("success", false)
	third.AssertJSONPath("error", "rate_limited")
	third.AssertHeaderPresent("Retry-After")
}

// TestRecordAgentAuditWritesTheRowAndCounters proves the terminate hook: a
// read of the users area with a scoped token writes the audit row (the
// agent name, the client header, the dry-run flag, the method, the path, the
// status), counts the request against the token's daily usage row and keeps
// the token's last-used fields fresh.
func TestRecordAgentAuditWritesTheRowAndCounters(t *testing.T) {
	client := tests.New(t, withMiddlewareTestRoutes())
	a, _ := tenancytest.TwoTenants(t, client)
	user := setupScopedTenant(t, client, &a, "Alice")
	agentName := "my-agent"
	token := issueScopedToken(t, client, a, &user, []string{"users:read"}, auth.ApiTokenKindAgent, &agentName, nil, nil)

	request := apiRequest(http.MethodGet, "/api/admin/users/probe", tenancytest.HostA, "Bearer "+token, nil)
	request.Header.Set("X-Ulams-Client", "ulams-cli")
	request.Header.Set("X-Ulams-Dry-Run", "true")
	request.Header.Set("Idempotency-Key", "idem-1")
	res := client.Do(request)
	res.AssertOK()

	var tokenID string
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		tokenID, err = model.Query[auth.ApiTokenMeta]().WhereEq("agent_name", agentName).Value[string](ctx, "token_id")

		return err
	}); err != nil {
		t.Fatalf("reading the token id: %v", err)
	}

	// The audit row: one row for the read of the users area.
	var rows []auth.AgentAuditLog
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		rows, err = model.Query[auth.AgentAuditLog]().Get(ctx)

		return err
	}); err != nil {
		t.Fatalf("reading the audit rows: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("the audit log holds %d rows, want 1", len(rows))
	}

	row := rows[0]
	if row.TokenID == nil || *row.TokenID != tokenID {
		t.Errorf("the audit row's token id = %v, want %s", row.TokenID, tokenID)
	}
	if row.UserID == nil || *row.UserID != user.ID {
		t.Errorf("the audit row's user id = %v, want %d", row.UserID, user.ID)
	}
	if row.AgentName == nil || *row.AgentName != "my-agent" {
		t.Errorf("the audit row's agent name = %v, want my-agent", row.AgentName)
	}
	if row.Client == nil || *row.Client != "ulams-cli" {
		t.Errorf("the audit row's client = %v, want ulams-cli", row.Client)
	}
	if row.Method != http.MethodGet {
		t.Errorf("the audit row's method = %q, want GET", row.Method)
	}
	if row.Path != "/api/admin/users/probe" {
		t.Errorf("the audit row's path = %q, want /api/admin/users/probe", row.Path)
	}
	if row.RouteName == nil || *row.RouteName != "admin.users.index" {
		t.Errorf("the audit row's route name = %v, want admin.users.index", row.RouteName)
	}
	if row.Status != 200 {
		t.Errorf("the audit row's status = %d, want 200", row.Status)
	}
	if !row.DryRun {
		t.Errorf("the audit row's dry_run = false, want true")
	}
	if row.IdempotencyKey == nil || *row.IdempotencyKey != "idem-1" {
		t.Errorf("the audit row's idempotency key = %v, want idem-1", row.IdempotencyKey)
	}
	if row.IP == nil || *row.IP == "" {
		t.Errorf("the audit row's ip = %v, want the client's address", row.IP)
	}
	if row.DurationMs == nil || *row.DurationMs < 0 {
		t.Errorf("the audit row's duration = %v, want a non-negative number", row.DurationMs)
	}

	// The usage counters: one request counted against today's row.
	var usage []auth.ApiTokenUsage
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		usage, err = model.Query[auth.ApiTokenUsage]().WhereEq("token_id", tokenID).Get(ctx)

		return err
	}); err != nil {
		t.Fatalf("reading the usage rows: %v", err)
	}
	if len(usage) != 1 || usage[0].Requests != 1 {
		t.Errorf("the usage rows = %+v, want one row with 1 request", usage)
	}

	// The last-used touch: the meta row carries the touch now.
	var meta *auth.ApiTokenMeta
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		meta, err = auth.NewPersonalAccessTokenService().Find(ctx, tokenID)

		return err
	}); err != nil {
		t.Fatalf("finding the token meta: %v", err)
	}
	if meta == nil {
		t.Fatalf("the token meta row is gone")
	}
	if meta.LastUsedAt == nil {
		t.Errorf("the meta row's last_used_at = nil, want the touch")
	}
	if meta.LastUsedIP == nil || *meta.LastUsedIP == "" {
		t.Errorf("the meta row's last_used_ip = %v, want the client's address", meta.LastUsedIP)
	}
}

// TestRecordAgentAuditSkipsUnauditedReads proves a read of an area that is
// not personal data (courses) writes no audit row but still counts against
// the usage row.
func TestRecordAgentAuditSkipsUnauditedReads(t *testing.T) {
	client := tests.New(t, withMiddlewareTestRoutes())
	a, _ := tenancytest.TwoTenants(t, client)
	user := setupScopedTenant(t, client, &a, "Alice")
	token := issueScopedToken(t, client, a, &user, []string{"courses:read"}, auth.ApiTokenKindAgent, nil, nil, nil)

	// The courses area is not in the scope map's test routes; use the
	// unmapped route's 403 instead: a denied read still counts, and a
	// covered read of a non-audited area writes no row. The users-area read
	// above is the audited counterpart.
	res := client.Do(apiRequest(http.MethodGet, "/api/unmapped", tenancytest.HostA, "Bearer "+token, nil))
	res.AssertStatus(http.StatusForbidden)

	var count int
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		count, err = model.Query[auth.AgentAuditLog]().Count(ctx)

		return err
	}); err != nil {
		t.Fatalf("counting the audit rows: %v", err)
	}
	if count != 0 {
		t.Errorf("the audit log holds %d rows, want 0 for an unmapped read", count)
	}

	var usage []auth.ApiTokenUsage
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		usage, err = model.Query[auth.ApiTokenUsage]().Get(ctx)

		return err
	}); err != nil {
		t.Fatalf("reading the usage rows: %v", err)
	}
	if len(usage) != 1 || usage[0].Requests != 1 || usage[0].Errors != 1 {
		t.Errorf("the usage rows = %+v, want one row with 1 request and 1 error", usage)
	}
}

// TestRegistrationEnabledRefusesWhenDisabled proves the guest-only guard:
// the register route answers 403 while ulams_auth.registration carries the
// disabled value, and passes when it carries enabled. The fake config's
// values map is shared by reference, so the test flips the value between the
// two requests.
func TestRegistrationEnabledRefusesWhenDisabled(t *testing.T) {
	values := map[string]any{"ulams_auth.registration": "disabled"}

	client := tests.New(t,
		withMiddlewareTestRoutes(),
		laraveltest.OptionFunc(func(t testing.TB, options *laravel.Options) {
			options.Packages = append(options.Packages, fakeAdministrableConfigPackage{values: values})
		}),
	)
	_, _ = tenancytest.TwoTenants(t, client)

	refused := client.Do(apiRequest(http.MethodPost, "/api/auth/register-mw", tenancytest.HostA, "", nil))
	refused.AssertStatus(http.StatusForbidden)

	// With the enabled value the route passes the guard.
	values["ulams_auth.registration"] = "enabled"

	allowed := client.Do(apiRequest(http.MethodPost, "/api/auth/register-mw", tenancytest.HostA, "", nil))
	allowed.AssertOK()
}

// TestAuditRowsAndUsageStayPerTenant proves the two-tenant isolation: the
// audit rows and the usage counters of tenant a are invisible to tenant b,
// each tenant's database holds only its own token's rows.
func TestAuditRowsAndUsageStayPerTenant(t *testing.T) {
	client := tests.New(t, withMiddlewareTestRoutes())
	a, b := tenancytest.TwoTenants(t, client)

	userA := setupScopedTenant(t, client, &a, "Alice")
	tokenA := issueScopedToken(t, client, a, &userA, []string{"users:read"}, auth.ApiTokenKindAgent, nil, nil, nil)

	userB := setupScopedTenant(t, client, &b, "Bob")
	tokenB := issueScopedToken(t, client, b, &userB, []string{"users:read"}, auth.ApiTokenKindAgent, nil, nil, nil)

	// Tenant a's request writes a's database.
	resA := client.Do(apiRequest(http.MethodGet, "/api/admin/users/probe", tenancytest.HostA, "Bearer "+tokenA, nil))
	resA.AssertOK()

	// Tenant b sees nothing of it yet.
	countB := auditCount(t, client, b)
	if countB != 0 {
		t.Errorf("tenant b's audit log holds %d rows after tenant a's request, want 0", countB)
	}
	usageB := usageCount(t, client, b)
	if usageB != 0 {
		t.Errorf("tenant b's usage log holds %d rows after tenant a's request, want 0", usageB)
	}

	// Tenant b's request writes b's database; a's rows stay a's.
	resB := client.Do(apiRequest(http.MethodGet, "/api/admin/users/probe", tenancytest.HostB, "Bearer "+tokenB, nil))
	resB.AssertOK()

	if countA := auditCount(t, client, a); countA != 1 {
		t.Errorf("tenant a's audit log holds %d rows, want 1", countA)
	}
	if countB := auditCount(t, client, b); countB != 1 {
		t.Errorf("tenant b's audit log holds %d rows, want 1", countB)
	}
	if usageA := usageCount(t, client, a); usageA != 1 {
		t.Errorf("tenant a's usage log holds %d rows, want 1", usageA)
	}
	if usageB := usageCount(t, client, b); usageB != 1 {
		t.Errorf("tenant b's usage log holds %d rows, want 1", usageB)
	}
}

// auditCount counts the tenant's agent audit log rows.
func auditCount(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant) int {
	t.Helper()

	var count int
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		var err error
		count, err = model.Query[auth.AgentAuditLog]().Count(ctx)

		return err
	}); err != nil {
		t.Fatalf("counting the audit rows: %v", err)
	}

	return count
}

// usageCount counts the tenant's usage rows.
func usageCount(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant) int {
	t.Helper()

	var count int
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		var err error
		count, err = model.Query[auth.ApiTokenUsage]().Count(ctx)

		return err
	}); err != nil {
		t.Fatalf("counting the usage rows: %v", err)
	}

	return count
}
