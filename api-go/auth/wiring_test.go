package auth_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/laraveltest"
	"go.laravel.com/routing"
	"go.laravel.com/web"

	"app/auth"
	"app/contracts"
	"app/models"
	"app/passport"
	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
)

// The auth package's wiring tests (task 101312): the package registers
// idempotently, the five named rate limiters carry the PHP limits, the
// schedule lists the three retention pruners at the PHP frequencies, and the
// rate-limit counters stay per tenant. The global middleware on a request —
// the audit row and the token prefix strip — is proved in
// middleware_test.go.

// withThrottleTestRoutes registers one route per named rate limiter: the
// four per-IP limiters on routes without a guard, and the per-user
// ulams-device-approve limiter behind the required passport guard, the way
// the PHP routes.php attaches the named limiters. The provider attaches the
// global middleware (StripTokenPrefix, the optional passport guard,
// RecordAgentAudit, EnforceTokenScopes), so every route below already runs
// behind it; a request without a scoped token passes EnforceTokenScopes
// untouched and RecordAgentAudit records nothing for it.
func withThrottleTestRoutes() laraveltest.Option {
	return laraveltest.OptionFunc(func(t testing.TB, options *laravel.Options) {
		api := options.Routes.API
		options.Routes.API = func(route *routing.Router, cfg *config.Config) {
			api(route, cfg)

			ok := func(r *web.Request) *web.Response {
				return web.JSON(map[string]any{"ok": true})
			}

			route.Get("/throttle/device-code", ok).
				Name("throttle.device-code").
				Middleware(auth.DeviceCodeThrottle())

			route.Get("/throttle/device-token", ok).
				Name("throttle.device-token").
				Middleware(auth.DeviceTokenThrottle())

			route.Get("/throttle/social-login", ok).
				Name("throttle.social-login").
				Middleware(auth.SocialLoginThrottle())

			route.Get("/throttle/social-exchange", ok).
				Name("throttle.social-exchange").
				Middleware(auth.SocialExchangeThrottle())

			route.Get("/throttle/device-approve", ok).
				Name("throttle.device-approve").
				Middleware(passport.Auth, auth.DeviceApproveThrottle())
		}
	})
}

// issueLoginToken issues a Passport token for user in tenant without an
// api_token_meta row: a login token, which EnforceTokenScopes lets through
// untouched and RecordAgentAudit records nothing for. It answers the bare
// JWT.
func issueLoginToken(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, user *models.User) string {
	t.Helper()

	var issued passport.IssuedToken
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		var err error
		issued, err = passport.Issue(ctx, user, "test", nil)

		return err
	}); err != nil {
		t.Fatalf("issuing the login token: %v", err)
	}

	return issued.Token
}

// burst sends count GET requests to path on host, carrying the Authorization
// header as given, and answers the statuses in order.
func burst(t *testing.T, client *laraveltest.Client, host, path, authorization string, count int) []int {
	t.Helper()

	statuses := make([]int, 0, count)
	for range count {
		res := client.Do(apiRequest(http.MethodGet, path, host, authorization, nil))
		statuses = append(statuses, res.Status)
	}

	return statuses
}

// TestAuthRateLimitersAnswerThePHPLimits proves the four per-IP named rate
// limiters carry the PHP limits (UlamsAuthServiceProvider::boot,
// RateLimiter::for): a burst over the limit answers 429 with a Retry-After
// header. The clock is frozen so the framework's token bucket does not refill
// between the requests — the bucket starts full at the limit, the limit-th
// request drains it and the next is refused. The device-token burst also
// proves the buckets stay apart: the exhausted device-code counter does not
// touch it.
func TestAuthRateLimitersAnswerThePHPLimits(t *testing.T) {
	client := tests.New(t, withThrottleTestRoutes())
	_, _ = tenancytest.TwoTenants(t, client)
	client.Freeze()

	// ulams-device-code: 10 per minute per IP.
	codes := burst(t, client, tenancytest.HostA, "/api/throttle/device-code", "", 11)
	for i, status := range codes[:10] {
		if status != http.StatusOK {
			t.Fatalf("device-code request %d = %d, want 200", i+1, status)
		}
	}
	if codes[10] != http.StatusTooManyRequests {
		t.Fatalf("device-code request 11 = %d, want 429", codes[10])
	}

	// The 429 carries the Retry-After header.
	refused := client.Do(apiRequest(http.MethodGet, "/api/throttle/device-code", tenancytest.HostA, "", nil))
	refused.AssertStatus(http.StatusTooManyRequests)
	refused.AssertHeaderPresent("Retry-After")

	// ulams-device-token: 60 per minute per IP. The first request of this
	// burst also proves the isolation: device-code is exhausted above and
	// this bucket still answers 60.
	tokens := burst(t, client, tenancytest.HostA, "/api/throttle/device-token", "", 61)
	for i, status := range tokens[:60] {
		if status != http.StatusOK {
			t.Fatalf("device-token request %d = %d, want 200", i+1, status)
		}
	}
	if tokens[60] != http.StatusTooManyRequests {
		t.Fatalf("device-token request 61 = %d, want 429", tokens[60])
	}

	// ulams-social-login: 30 per minute per IP (ADR 0121).
	logins := burst(t, client, tenancytest.HostA, "/api/throttle/social-login", "", 31)
	for i, status := range logins[:30] {
		if status != http.StatusOK {
			t.Fatalf("social-login request %d = %d, want 200", i+1, status)
		}
	}
	if logins[30] != http.StatusTooManyRequests {
		t.Fatalf("social-login request 31 = %d, want 429", logins[30])
	}

	// ulams-social-exchange: 30 per minute per IP, its own bucket.
	exchanges := burst(t, client, tenancytest.HostA, "/api/throttle/social-exchange", "", 31)
	for i, status := range exchanges[:30] {
		if status != http.StatusOK {
			t.Fatalf("social-exchange request %d = %d, want 200", i+1, status)
		}
	}
	if exchanges[30] != http.StatusTooManyRequests {
		t.Fatalf("social-exchange request 31 = %d, want 429", exchanges[30])
	}
}

// TestAuthDeviceApproveThrottleCountsPerUser proves the ulams-device-approve
// limiter counts per signed-in user, not per IP: the config default allows 5
// per minute, user Alice's 6th request is refused while user Bob's 5 go
// through — both from the same test client address, so the counter follows
// the authenticated user the way the PHP limiter's
// ->by('device-approve:' . ($r->user('api')?->getAuthIdentifier() ??
// $r->ip())) does.
func TestAuthDeviceApproveThrottleCountsPerUser(t *testing.T) {
	client := tests.New(t, withThrottleTestRoutes())
	a, _ := tenancytest.TwoTenants(t, client)
	setupTokenTenant(t, client, &a)
	client.Freeze()

	alice := createUser(t, client, a, "Alice")
	bob := createUser(t, client, a, "Bob")
	aliceToken := issueLoginToken(t, client, a, &alice)
	bobToken := issueLoginToken(t, client, a, &bob)

	aliceStatuses := burst(t, client, tenancytest.HostA, "/api/throttle/device-approve", "Bearer "+aliceToken, 6)
	for i, status := range aliceStatuses[:5] {
		if status != http.StatusOK {
			t.Fatalf("alice's device-approve request %d = %d, want 200", i+1, status)
		}
	}
	if aliceStatuses[5] != http.StatusTooManyRequests {
		t.Fatalf("alice's device-approve request 6 = %d, want 429", aliceStatuses[5])
	}

	// Bob's counter is his own: the same 5 go through from the same IP.
	bobStatuses := burst(t, client, tenancytest.HostA, "/api/throttle/device-approve", "Bearer "+bobToken, 5)
	for i, status := range bobStatuses {
		if status != http.StatusOK {
			t.Fatalf("bob's device-approve request %d = %d, want 200", i+1, status)
		}
	}
}

// TestRateLimitCountersStayPerTenant is the two-tenant check: the
// rate-limit counters of tenant a are invisible to tenant b. Both tenants
// answer from the same test client address, so a shared counter would show
// tenant b the exhausted bucket; the counters live in each tenant's cache
// instead.
func TestRateLimitCountersStayPerTenant(t *testing.T) {
	client := tests.New(t, withThrottleTestRoutes())
	_, _ = tenancytest.TwoTenants(t, client)
	client.Freeze()

	// Tenant a exhausts the device-code bucket: 10 through, the 11th refused.
	aStatuses := burst(t, client, tenancytest.HostA, "/api/throttle/device-code", "", 11)
	for i, status := range aStatuses[:10] {
		if status != http.StatusOK {
			t.Fatalf("tenant a's device-code request %d = %d, want 200", i+1, status)
		}
	}
	if aStatuses[10] != http.StatusTooManyRequests {
		t.Fatalf("tenant a's device-code request 11 = %d, want 429", aStatuses[10])
	}

	// Tenant b's first request goes through: its own counter, full.
	bRes := client.Do(apiRequest(http.MethodGet, "/api/throttle/device-code", tenancytest.HostB, "", nil))
	bRes.AssertOK()

	// Tenant a is still refused: its own exhausted counter.
	aRes := client.Do(apiRequest(http.MethodGet, "/api/throttle/device-code", tenancytest.HostA, "", nil))
	aRes.AssertStatus(http.StatusTooManyRequests)
}

// TestAuthScheduleListsThePruneEntries proves the schedule the PHP boot
// registers (UlamsAuthServiceProvider::boot): the three retention pruners at
// the PHP frequencies — the agent audit daily, the device authorizations
// hourly and the login handoff daily — each listed exactly once.
func TestAuthScheduleListsThePruneEntries(t *testing.T) {
	client := tests.New(t)

	result := client.Command("schedule:list --json").AssertSuccessful()

	var rows []struct {
		Expression string `json:"expression"`
		Command    string `json:"command"`
	}
	if err := json.Unmarshal([]byte(result.Stdout), &rows); err != nil {
		t.Fatalf("parsing the schedule JSON: %v\n%s", err, result.Stdout)
	}

	// The PHP frequencies as five-field UTC cron expressions: daily at
	// midnight is "0 0 * * *", hourly at the top of the hour "0 * * * *".
	want := map[string]string{
		"ulams:auth:prune-agent-audit":           "0 0 * * *",
		"ulams:auth:prune-device-authorizations": "0 * * * *",
		"ulams:auth:prune-login-handoff":         "0 0 * * *",
	}

	counts := map[string]int{}
	expressions := map[string]string{}
	for _, row := range rows {
		for command := range want {
			if strings.Contains(row.Command, command) {
				counts[command]++
				expressions[command] = row.Expression
			}
		}
	}

	for command, expression := range want {
		if counts[command] != 1 {
			t.Errorf("the schedule lists %s %d times, want exactly 1", command, counts[command])

			continue
		}
		if expressions[command] != expression {
			t.Errorf("%s runs with %q, want %q", command, expressions[command], expression)
		}
	}
}

// TestAuthPackageWiringIsIdempotent proves the package registers
// idempotently: the application build runs the auth package's Register more
// than once — the migration collection (laraveltest's refresh) and the
// application build — and the registrations come out the same. The
// contracts.Users provider resolves and works (the second Provide replaced
// the first, the way the PHP container's last binding wins), the static
// config reloads to its defaults, and the schedule lists each prune command
// exactly once.
func TestAuthPackageWiringIsIdempotent(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	// The contracts.Users provider: it resolves after the double
	// registration and finds the user.
	user := createUser(t, client, a, "Alice")

	users, err := contracts.Use[contracts.Users](client.Context())
	if err != nil {
		t.Fatalf("resolving the contracts.Users provider: %v", err)
	}

	ref, err := tenancyRun2(t, client, a, func(ctx context.Context) (contracts.UserRef, error) {
		return users.Find(ctx, user.ID)
	})
	if err != nil {
		t.Fatalf("finding the user through the contracts.Users provider: %v", err)
	}
	if ref.ID != user.ID {
		t.Errorf("the user ref = %+v, want the user %d", ref, user.ID)
	}

	// The static config reloaded to its defaults on every registration.
	if got := auth.DeviceApprovePerMinute(); got != 5 {
		t.Errorf("DeviceApprovePerMinute() = %d, want the default 5", got)
	}
	if got := auth.AgentAuditDays(); got != 365 {
		t.Errorf("AgentAuditDays() = %d, want the default 365", got)
	}

	// The schedule lists each prune command exactly once: the migration
	// collection's registration did not leak a second set of tasks into the
	// application's schedule.
	result := client.Command("schedule:list --json").AssertSuccessful()

	var rows []struct {
		Command string `json:"command"`
	}
	if err := json.Unmarshal([]byte(result.Stdout), &rows); err != nil {
		t.Fatalf("parsing the schedule JSON: %v\n%s", err, result.Stdout)
	}

	counts := map[string]int{}
	for _, row := range rows {
		for _, command := range []string{
			"ulams:auth:prune-agent-audit",
			"ulams:auth:prune-device-authorizations",
			"ulams:auth:prune-login-handoff",
		} {
			if strings.Contains(row.Command, command) {
				counts[command]++
			}
		}
	}
	for command, count := range counts {
		if count != 1 {
			t.Errorf("the schedule lists %s %d times, want exactly 1", command, count)
		}
	}
}