package auth_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/auth"
	"app/models"
	"app/tenancy"
	"app/tenancy/tenancytest"
)

// This file ports api/packages/auth/tests/API/TokenUsageApiTest.php (131
// lines, 6 methods) 1:1: the per-day usage counters of every request made
// with a scoped token, the requests without a scoped token staying uncounted,
// the rate-limited requests counted separately with the limiter window
// reported, the owner-or-admin access rules of the usage endpoints, the rate
// limit being changed and removed after issue, and a token not raising its
// own limit without the tokens:write scope. It shares the usage helpers of
// handlers_user_token_manage_test.go (usageOf, adminUsageOf,
// tokenUsageEnvelope) and the role-user and mint helpers of
// tests_scoped_tokens_test.go.
//
// The PHP mint helper issues through the service with the name 'usage token',
// the kind 'agent', the agent name 'tester' and the creation channel 'admin';
// the Go mintScoped helper carries the same arguments. The PHP
// travelTo(now()->setTime(12, 0)) moves the test clock to midday; the Go port
// moves it through client.TravelTo. The PHP actingAs($user, 'api') requests
// carry the user's login token as a bearer token in the Go port.

// mintUsage issues the PHP mint helper's token — the name 'usage token', the
// kind 'agent', the agent name 'tester', the creation channel 'admin' — and
// answers the secret and the token id.
func mintUsage(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, user *models.User, scopes []string, limit *int64) (string, string) {
	t.Helper()

	return mintScoped(t, client, tenant, user, "usage token", scopes, 30, "agent", "tester", "admin", limit)
}

// TestEveryRequestWithAScopedTokenIsCountedPerDay ports
// TokenUsageApiTest::testEveryRequestWithAScopedTokenIsCountedPerDay: every
// request made with a scoped token counts in the token's per-day bucket —
// including the refused ones — and the usage summary reports the totals, the
// single day and the last use. The usage call itself counts after its
// response, so it shows up in the next read.
func TestEveryRequestWithAScopedTokenIsCountedPerDay(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	setupScopedTokensTenant(t, client, &a)

	// Midday: the per-day bucket must not depend on a request crossing
	// midnight.
	now := client.Now()
	client.TravelTo(time.Date(now.Year(), now.Month(), now.Day(), 12, 0, 0, 0, now.Location()))

	user, _ := makeRoleUser(t, client, a, "Sam", "sam@a.test", "student")
	secret, id := mintUsage(t, client, a, &user, []string{"learner:read", "tokens:read"}, nil)

	bearer := "Bearer " + secret

	client.Do(apiRequest(http.MethodGet, "/api/profile/me", tenancytest.HostA, bearer, nil)).AssertOK()
	client.Do(apiRequest(http.MethodGet, "/api/profile/me", tenancytest.HostA, bearer, nil)).AssertOK()
	client.Do(apiRequest(http.MethodGet, "/api/admin/users", tenancytest.HostA, bearer, nil)).AssertStatus(http.StatusForbidden)

	usage := usageOf(t, client, tenancytest.HostA, secret, id, "")

	if usage.Data.TokenID != id {
		t.Errorf("the token_id = %q, want %q", usage.Data.TokenID, id)
	}
	if usage.Data.Days != 30 {
		t.Errorf("the days = %d, want 30", usage.Data.Days)
	}
	if usage.Data.Window != nil {
		t.Errorf("the window = %v, want null", usage.Data.Window)
	}
	if usage.Data.Totals.Requests != 3 || usage.Data.Totals.Errors != 1 || usage.Data.Totals.RateLimited != 0 {
		t.Errorf("the totals = %+v, want {3 1 0}", usage.Data.Totals)
	}
	if len(usage.Data.Daily) != 1 {
		t.Fatalf("the daily = %d days, want 1", len(usage.Data.Daily))
	}
	if want := client.Now().Format("2006-01-02"); usage.Data.Daily[0].Date != want {
		t.Errorf("the daily date = %q, want %q", usage.Data.Daily[0].Date, want)
	}
	if usage.Data.LastUsedAt == nil {
		t.Error("the last_used_at is null")
	}
}

// TestRequestsWithoutAScopedTokenAreNotCounted ports
// TokenUsageApiTest::testRequestsWithoutAScopedTokenAreNotCounted: a request
// made with the plain login token counts in no token's bucket.
func TestRequestsWithoutAScopedTokenAreNotCounted(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	setupScopedTokensTenant(t, client, &a)

	_, loginUser := makeRoleUser(t, client, a, "Sam", "sam@a.test", "student")

	client.Do(apiRequest(http.MethodGet, "/api/profile/me", tenancytest.HostA, "Bearer "+loginUser, nil)).AssertOK()

	var count int
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		count, err = model.Query[auth.ApiTokenUsage]().Count(ctx)
		return err
	}); err != nil {
		t.Fatalf("counting the usage rows: %v", err)
	}
	if count != 0 {
		t.Errorf("the api_token_usage rows = %d, want 0", count)
	}
}

// TestRateLimitedRequestsAreCountedSeparatelyAndTheWindowIsReported ports
// TokenUsageApiTest::testRateLimitedRequestsAreCountedSeparatelyAndTheWindowIsReported:
// the rate-limited requests count in their own counter and the usage summary
// reports the limiter's current window.
func TestRateLimitedRequestsAreCountedSeparatelyAndTheWindowIsReported(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	setupScopedTokensTenant(t, client, &a)

	user, loginUser := makeRoleUser(t, client, a, "Sam", "sam@a.test", "student")
	limit := int64(2)
	secret, id := mintUsage(t, client, a, &user, []string{"learner:read", "tokens:read"}, &limit)

	bearer := "Bearer " + secret
	for _, expected := range []int{http.StatusOK, http.StatusOK, http.StatusTooManyRequests} {
		client.Do(apiRequest(http.MethodGet, "/api/profile/me", tenancytest.HostA, bearer, nil)).AssertStatus(expected)
	}

	usage := usageOf(t, client, tenancytest.HostA, loginUser, id, "")

	if usage.Data.Totals.Requests != 3 || usage.Data.Totals.Errors != 0 || usage.Data.Totals.RateLimited != 1 {
		t.Errorf("the totals = %+v, want {3 0 1}", usage.Data.Totals)
	}
	if usage.Data.RateLimitPerMinute == nil || *usage.Data.RateLimitPerMinute != 2 {
		t.Errorf("the rate_limit_per_minute = %v, want 2", usage.Data.RateLimitPerMinute)
	}
	if usage.Data.Window == nil {
		t.Fatal("the window is null, want the limiter's window")
	}
	if usage.Data.Window.Limit != 2 || usage.Data.Window.Used != 2 || usage.Data.Window.Remaining != 0 {
		t.Errorf("the window = %+v, want {limit 2 used 2 remaining 0}", usage.Data.Window)
	}
	if usage.Data.Window.ResetsInSeconds <= 0 {
		t.Errorf("the resets_in_seconds = %d, want above 0", usage.Data.Window.ResetsInSeconds)
	}
}

// TestOnlyTheOwnerOrAnAdminReadsUsage ports
// TokenUsageApiTest::testOnlyTheOwnerOrAnAdminReadsUsage: the owner reads
// their own token's usage, a stranger is refused on both routes, the admin
// reads any token's usage with the days parameter, an unknown token answers
// the 404, an out-of-range days answers the 422 and a guest the 401.
func TestOnlyTheOwnerOrAnAdminReadsUsage(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	setupScopedTokensTenant(t, client, &a)

	owner, ownerLogin := makeRoleUser(t, client, a, "Sam", "sam@a.test", "student")
	_, otherLogin := makeRoleUser(t, client, a, "Other", "other@a.test", "student")
	_, adminLogin := makeRoleUser(t, client, a, "Audrey", "audrey@a.test", "admin")

	_, id := mintUsage(t, client, a, &owner, []string{"learner:read"}, nil)

	usageOf(t, client, tenancytest.HostA, ownerLogin, id, "")

	other := client.Do(apiRequest(http.MethodGet, "/api/auth/tokens/"+id+"/usage", tenancytest.HostA, "Bearer "+otherLogin, nil))
	other.AssertForbidden()

	otherAdmin := client.Do(apiRequest(http.MethodGet, "/api/admin/tokens/"+id+"/usage", tenancytest.HostA, "Bearer "+otherLogin, nil))
	otherAdmin.AssertForbidden()

	admin := adminUsageOf(t, client, tenancytest.HostA, adminLogin, id, "?days=7")
	if admin.Data.Days != 7 {
		t.Errorf("the days = %d, want 7", admin.Data.Days)
	}

	unknown := client.Do(apiRequest(http.MethodGet, "/api/auth/tokens/does-not-exist/usage", tenancytest.HostA, "Bearer "+ownerLogin, nil))
	unknown.AssertNotFound()

	tooMany := client.Do(apiRequest(http.MethodGet, "/api/auth/tokens/"+id+"/usage?days=500", tenancytest.HostA, "Bearer "+ownerLogin, nil))
	tooMany.AssertStatus(http.StatusUnprocessableEntity)

	guest := client.Do(apiRequest(http.MethodGet, "/api/auth/tokens/"+id+"/usage", tenancytest.HostA, "", nil))
	guest.AssertUnauthorized()
}

// TestTheRateLimitCanBeChangedAndRemoved ports
// TokenUsageApiTest::testTheRateLimitCanBeChangedAndRemoved: the owner and
// the admin change the per-minute rate limit after issue, null removes it,
// the validation refuses 0, 6001 and a missing field, a stranger is refused
// and the current pseudo-token answers the 404.
func TestTheRateLimitCanBeChangedAndRemoved(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	setupScopedTokensTenant(t, client, &a)

	owner, ownerLogin := makeRoleUser(t, client, a, "Sam", "sam@a.test", "student")
	_, otherLogin := makeRoleUser(t, client, a, "Other", "other@a.test", "student")
	_, adminLogin := makeRoleUser(t, client, a, "Audrey", "audrey@a.test", "admin")

	limit := int64(10)
	_, id := mintUsage(t, client, a, &owner, []string{"learner:read"}, &limit)

	ownerPatch := client.Do(apiRequest(http.MethodPatch, "/api/auth/tokens/"+id, tenancytest.HostA, "Bearer "+ownerLogin, map[string]any{
		"rate_limit_per_minute": 30,
	}))
	ownerPatch.AssertOK()
	ownerPatch.AssertJSONPath("data.rate_limit_per_minute", 30)

	adminPatch := client.Do(apiRequest(http.MethodPatch, "/api/admin/tokens/"+id, tenancytest.HostA, "Bearer "+adminLogin, map[string]any{
		"rate_limit_per_minute": 60,
	}))
	adminPatch.AssertOK()
	adminPatch.AssertJSONPath("data.rate_limit_per_minute", 60)

	cleared := client.Do(apiRequest(http.MethodPatch, "/api/admin/tokens/"+id, tenancytest.HostA, "Bearer "+adminLogin, map[string]any{
		"rate_limit_per_minute": nil,
	}))
	cleared.AssertOK()
	cleared.AssertJSONPath("data.rate_limit_per_minute", nil)

	client.Do(apiRequest(http.MethodPatch, "/api/auth/tokens/"+id, tenancytest.HostA, "Bearer "+ownerLogin, map[string]any{
		"rate_limit_per_minute": 0,
	})).AssertStatus(http.StatusUnprocessableEntity)
	client.Do(apiRequest(http.MethodPatch, "/api/auth/tokens/"+id, tenancytest.HostA, "Bearer "+ownerLogin, map[string]any{
		"rate_limit_per_minute": 6001,
	})).AssertStatus(http.StatusUnprocessableEntity)
	client.Do(apiRequest(http.MethodPatch, "/api/auth/tokens/"+id, tenancytest.HostA, "Bearer "+ownerLogin, map[string]any{})).
		AssertStatus(http.StatusUnprocessableEntity)

	client.Do(apiRequest(http.MethodPatch, "/api/auth/tokens/"+id, tenancytest.HostA, "Bearer "+otherLogin, map[string]any{
		"rate_limit_per_minute": 5,
	})).AssertForbidden()

	client.Do(apiRequest(http.MethodPatch, "/api/auth/tokens/current", tenancytest.HostA, "Bearer "+ownerLogin, map[string]any{
		"rate_limit_per_minute": 5,
	})).AssertNotFound()
}

// TestATokenCannotRaiseItsOwnLimitWithoutTheTokensWriteScope ports
// TokenUsageApiTest::testATokenCannotRaiseItsOwnLimitWithoutTheTokensWriteScope:
// a token carrying only tokens:read is refused the 403 when it raises its own
// limit; the missing scope is tokens:write.
func TestATokenCannotRaiseItsOwnLimitWithoutTheTokensWriteScope(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	setupScopedTokensTenant(t, client, &a)

	user, _ := makeRoleUser(t, client, a, "Sam", "sam@a.test", "student")
	limit := int64(5)
	secret, id := mintUsage(t, client, a, &user, []string{"tokens:read"}, &limit)

	denied := client.Do(apiRequest(http.MethodPatch, "/api/auth/tokens/"+id, tenancytest.HostA, "Bearer "+secret, map[string]any{
		"rate_limit_per_minute": 6000,
	}))
	denied.AssertStatus(http.StatusForbidden)
	denied.AssertJSONPath("required.0", "tokens:write")
}