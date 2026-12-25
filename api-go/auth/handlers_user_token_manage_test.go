package auth_test

import (
	"net/http"
	"testing"

	"go.laravel.com/laraveltest"

	"app/auth"
	"app/tenancy/tenancytest"
)

// This file ports the user scoped-token management handler tests for the
// three handlers (task 101323): TokenController@destroy, @update and
// @usage. It covers the behaviour the PHP ScopedTokensApiTest and
// TokenUsageApiTest assert for these routes — the owner revokes and the
// non-owner without token_manage is denied, the rate-limit change and its
// validation, the usage counters and the summary — plus the two-tenant
// isolation test every new endpoint gets: the tokens and their usage of
// tenant a are invisible to tenant b. The full 1:1 port of
// tests/API/ScopedTokensApiTest.php and tests/API/TokenUsageApiTest.php
// (131 lines, 6 methods) happens in task 101339.

// tokenUsageEnvelope decodes the compat.OK body around the usage summary.
type tokenUsageEnvelope struct {
	Success bool                   `json:"success"`
	Message string                 `json:"message"`
	Data    auth.TokenUsageSummary `json:"data"`
}

// usageOf gets the usage endpoint of the token with the given id on host
// with the given bearer token and answers the decoded envelope.
func usageOf(t *testing.T, client *laraveltest.Client, host, token, tokenID, query string) *tokenUsageEnvelope {
	t.Helper()

	res := client.Do(apiRequest(http.MethodGet, "/api/auth/tokens/"+tokenID+"/usage"+query, host, "Bearer "+token, nil))
	res.AssertOK()

	envelope := res.JSON[tokenUsageEnvelope]()

	return &envelope
}

// TestUserTokenManageRevoke ports TokenController@destroy: the owner
// revokes their own token (200, "Token revoked"); a non-owner without
// token_manage is denied (403); a holder of token_manage revokes a
// foreign token. The revoked token leaves the live list and stays in the
// include_revoked list.
func TestUserTokenManageRevoke(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	setupUserTokensTenant(t, client, &a)

	_, ownerToken := newUserTokenUser(t, client, a, "Alice", "alice@a.test")
	other, otherToken := newUserTokenUser(t, client, a, "Bob", "bob@a.test")

	first := createScopedToken(t, client, tenancytest.HostA, ownerToken, map[string]any{
		"name":   "Alice's first token",
		"scopes": []string{"learner:read"},
	})
	second := createScopedToken(t, client, tenancytest.HostA, ownerToken, map[string]any{
		"name":   "Alice's second token",
		"scopes": []string{"learner:read"},
	})
	firstID, _ := first.Data["id"].(string)
	secondID, _ := second.Data["id"].(string)

	// The non-owner without token_manage is denied.
	denied := client.Do(apiRequest(http.MethodDelete, "/api/auth/tokens/"+firstID, tenancytest.HostA, "Bearer "+otherToken, nil))
	denied.AssertForbidden()
	denied.AssertJSONPath("error", "This action is unauthorized.")

	// The owner revokes their own token.
	revoked := client.Do(apiRequest(http.MethodDelete, "/api/auth/tokens/"+firstID, tenancytest.HostA, "Bearer "+ownerToken, nil))
	revoked.AssertOK()
	revoked.AssertJSONPath("success", true)
	revoked.AssertJSONPath("message", "Token revoked")

	// The holder of token_manage revokes the foreign token.
	grantPolicyPermission(t, client, a, &other, string(auth.PermissionTokenManage))
	managed := client.Do(apiRequest(http.MethodDelete, "/api/auth/tokens/"+secondID, tenancytest.HostA, "Bearer "+otherToken, nil))
	managed.AssertOK()
	managed.AssertJSONPath("message", "Token revoked")

	// Both tokens left the live list and stay in the revoked one.
	live := listScopedTokens(t, client, tenancytest.HostA, ownerToken, "")
	if len(live.Data) != 0 {
		t.Errorf("the live list = %d tokens, want 0 after the revokes", len(live.Data))
	}

	all := listScopedTokens(t, client, tenancytest.HostA, ownerToken, "?include_revoked=true")
	if len(all.Data) != 2 {
		t.Fatalf("the include_revoked list = %d tokens, want 2", len(all.Data))
	}
	for _, item := range all.Data {
		if revoked, _ := item["revoked"].(bool); !revoked {
			t.Errorf("the listed token %v is not marked revoked", item["id"])
		}
	}
}

// TestUserTokenManageUpdate ports TokenController@update: the owner
// changes the token's rate limit (200, the ApiTokenResource's shape with
// the new limit and the name and scopes unchanged), clears it with null,
// and the validation — 0, 6001 and a missing field each answer the 422
// the PHP exception handler renders. The non-owner without token_manage
// is denied (403).
func TestUserTokenManageUpdate(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	setupUserTokensTenant(t, client, &a)

	_, ownerToken := newUserTokenUser(t, client, a, "Alice", "alice@a.test")
	_, otherToken := newUserTokenUser(t, client, a, "Bob", "bob@a.test")

	created := createScopedToken(t, client, tenancytest.HostA, ownerToken, map[string]any{
		"name":                  "Alice's token",
		"scopes":                []string{"learner:read"},
		"rate_limit_per_minute": 10,
	})
	tokenID, _ := created.Data["id"].(string)

	// The non-owner without token_manage is denied.
	denied := client.Do(apiRequest(http.MethodPatch, "/api/auth/tokens/"+tokenID, tenancytest.HostA, "Bearer "+otherToken, map[string]any{
		"rate_limit_per_minute": 5,
	}))
	denied.AssertForbidden()

	// The owner changes the rate limit; the name and the scopes stay.
	updated := client.Do(apiRequest(http.MethodPatch, "/api/auth/tokens/"+tokenID, tenancytest.HostA, "Bearer "+ownerToken, map[string]any{
		"rate_limit_per_minute": 30,
	}))
	updated.AssertOK()
	updated.AssertJSONPath("success", true)
	updated.AssertJSONPath("message", "Token updated")
	updated.AssertJSONPath("data.rate_limit_per_minute", 30)
	updated.AssertJSONPath("data.name", "Alice's token")
	updated.AssertJSONPath("data.id", tokenID)
	updatedEnvelope := updated.JSON[tokenCreatedEnvelope]()
	if scopes, _ := updatedEnvelope.Data["scopes"].([]any); len(scopes) != 1 || scopes[0] != "learner:read" {
		t.Errorf("the updated token's scopes = %v, want [learner:read]", scopes)
	}

	// The validation: below one, above 6000 and a missing field.
	for name, body := range map[string]map[string]any{
		"below one":       {"rate_limit_per_minute": 0},
		"above 6000":      {"rate_limit_per_minute": 6001},
		"a missing field": {},
	} {
		res := client.Do(apiRequest(http.MethodPatch, "/api/auth/tokens/"+tokenID, tenancytest.HostA, "Bearer "+ownerToken, body))
		res.AssertUnprocessable()

		// The 422 the PHP exception handler renders carries the errors
		// under the errors key.
		invalid := res.JSON[map[string]any]()
		errors, _ := invalid["errors"].(map[string]any)
		if len(errors) == 0 {
			t.Errorf("the %s 422 body carries no errors: %v", name, invalid)
		}
	}

	// The limit stayed at 30 through the rejected calls.
	list := listScopedTokens(t, client, tenancytest.HostA, ownerToken, "")
	if len(list.Data) != 1 {
		t.Fatalf("the list = %d tokens, want 1", len(list.Data))
	}
	if limit, _ := list.Data[0]["rate_limit_per_minute"].(float64); limit != 30 {
		t.Errorf("the token's rate limit = %v, want 30", list.Data[0]["rate_limit_per_minute"])
	}

	// null clears the limit.
	cleared := client.Do(apiRequest(http.MethodPatch, "/api/auth/tokens/"+tokenID, tenancytest.HostA, "Bearer "+ownerToken, map[string]any{
		"rate_limit_per_minute": nil,
	}))
	cleared.AssertOK()
	cleared.AssertJSONPath("data.rate_limit_per_minute", nil)
}

// TestUserTokenManageUsage ports TokenController@usage: the daily
// counters and the summary. The requests made with a scoped token count
// against its daily row; the usage endpoint answers the token's id, the
// window (30 days by default), the totals, the daily rows and the
// last-used stamp. The days parameter validates (500 answers the 422)
// and the summary honours it (days=7). A token with a rate limit answers
// the current window of that limiter, and the rate-limited request counts
// as rate_limited, not as an error.
func TestUserTokenManageUsage(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	setupUserTokensTenant(t, client, &a)

	owner, ownerToken := newUserTokenUser(t, client, a, "Alice", "alice@a.test")

	// The Me endpoint's UserPolicy@view (self) branch checks the
	// user_read_self permission; the PHP test's makeStudent carries it.
	grantPolicyPermission(t, client, a, &owner, string(auth.PermissionUserReadSelf))

	created := createScopedToken(t, client, tenancytest.HostA, ownerToken, map[string]any{
		"name":   "Usage token",
		"scopes": []string{"learner:read", "tokens:read"},
	})
	tokenID, _ := created.Data["id"].(string)
	secret, _ := created.Data["token"].(string)

	// Two counted requests with the scoped token.
	for range 2 {
		res := client.Do(apiRequest(http.MethodGet, "/api/profile/me", tenancytest.HostA, "Bearer "+secret, nil))
		res.AssertOK()
	}

	// The usage summary: the token's id, the default 30-day window, the
	// totals of the two counted requests and their daily row. The usage
	// call itself counts after its response, so it is not in this read.
	envelope := usageOf(t, client, tenancytest.HostA, secret, tokenID, "")
	if !envelope.Success {
		t.Errorf("the envelope's success = %v, want true", envelope.Success)
	}
	if want := "Token usage"; envelope.Message != want {
		t.Errorf("the message = %q, want %q", envelope.Message, want)
	}
	if envelope.Data.TokenID != tokenID {
		t.Errorf("the summary's token_id = %q, want %q", envelope.Data.TokenID, tokenID)
	}
	if envelope.Data.Days != 30 {
		t.Errorf("the summary's days = %d, want 30", envelope.Data.Days)
	}
	if envelope.Data.Window != nil {
		t.Errorf("the unlimited token's window = %v, want null", envelope.Data.Window)
	}
	if envelope.Data.Totals.Requests != 2 {
		t.Errorf("the totals' requests = %d, want 2", envelope.Data.Totals.Requests)
	}
	if envelope.Data.Totals.Errors != 0 {
		t.Errorf("the totals' errors = %d, want 0", envelope.Data.Totals.Errors)
	}
	if envelope.Data.Totals.RateLimited != 0 {
		t.Errorf("the totals' rate_limited = %d, want 0", envelope.Data.Totals.RateLimited)
	}
	if len(envelope.Data.Daily) != 1 {
		t.Fatalf("the daily rows = %d, want 1", len(envelope.Data.Daily))
	}
	if envelope.Data.Daily[0].Date == "" {
		t.Error("the daily row carries no date")
	}
	if envelope.Data.Daily[0].Requests != 2 {
		t.Errorf("the daily row's requests = %d, want 2", envelope.Data.Daily[0].Requests)
	}
	if envelope.Data.LastUsedAt == nil {
		t.Error("the summary's last_used_at = null, want the touch stamp")
	}

	// The days parameter: 7 honours the window, 500 answers the 422.
	week := usageOf(t, client, tenancytest.HostA, secret, tokenID, "?days=7")
	if week.Data.Days != 7 {
		t.Errorf("the days=7 summary's days = %d, want 7", week.Data.Days)
	}

	bad := client.Do(apiRequest(http.MethodGet, "/api/auth/tokens/"+tokenID+"/usage?days=500", tenancytest.HostA, "Bearer "+secret, nil))
	bad.AssertUnprocessable()

	// The rate-limited token: the window of its limiter, and the 429
	// counts as rate_limited, not as an error. The usage read goes
	// through the owner's login token — the scoped token's bucket is
	// exhausted.
	limited := createScopedToken(t, client, tenancytest.HostA, ownerToken, map[string]any{
		"name":                  "Limited token",
		"scopes":                []string{"learner:read", "tokens:read"},
		"rate_limit_per_minute": 2,
	})
	limitedID, _ := limited.Data["id"].(string)
	limitedSecret, _ := limited.Data["token"].(string)

	for range 2 {
		res := client.Do(apiRequest(http.MethodGet, "/api/profile/me", tenancytest.HostA, "Bearer "+limitedSecret, nil))
		res.AssertOK()
	}
	refused := client.Do(apiRequest(http.MethodGet, "/api/profile/me", tenancytest.HostA, "Bearer "+limitedSecret, nil))
	refused.AssertStatus(http.StatusTooManyRequests)

	limitedEnvelope := usageOf(t, client, tenancytest.HostA, ownerToken, limitedID, "")
	if limitedEnvelope.Data.RateLimitPerMinute == nil || *limitedEnvelope.Data.RateLimitPerMinute != 2 {
		t.Fatalf("the limited token's rate_limit_per_minute = %v, want 2", limitedEnvelope.Data.RateLimitPerMinute)
	}
	if limitedEnvelope.Data.Window == nil {
		t.Fatal("the limited token's window = null, want the limiter's window")
	}
	if limitedEnvelope.Data.Window.Limit != 2 {
		t.Errorf("the window's limit = %d, want 2", limitedEnvelope.Data.Window.Limit)
	}
	if limitedEnvelope.Data.Window.Used != 2 {
		t.Errorf("the window's used = %d, want 2", limitedEnvelope.Data.Window.Used)
	}
	if limitedEnvelope.Data.Window.Remaining != 0 {
		t.Errorf("the window's remaining = %d, want 0", limitedEnvelope.Data.Window.Remaining)
	}
	if limitedEnvelope.Data.Window.ResetsInSeconds <= 0 {
		t.Errorf("the window's resets_in_seconds = %d, want above 0", limitedEnvelope.Data.Window.ResetsInSeconds)
	}
	if limitedEnvelope.Data.Totals.Requests != 3 {
		t.Errorf("the limited totals' requests = %d, want 3", limitedEnvelope.Data.Totals.Requests)
	}
	if limitedEnvelope.Data.Totals.Errors != 0 {
		t.Errorf("the limited totals' errors = %d, want 0 (the 429 counts as rate_limited)", limitedEnvelope.Data.Totals.Errors)
	}
	if limitedEnvelope.Data.Totals.RateLimited != 1 {
		t.Errorf("the limited totals' rate_limited = %d, want 1", limitedEnvelope.Data.Totals.RateLimited)
	}
}

// TestUserTokenManageTwoTenantIsolation proves the two-tenant isolation:
// the tokens and their usage of tenant a are invisible to tenant b —
// tenant b's user cannot read, change or revoke tenant a's token (404,
// the token does not exist in tenant b's database) — and tenant b's own
// token works on its own.
func TestUserTokenManageTwoTenantIsolation(t *testing.T) {
	client := handlerClient(t, nil)
	a, b := tenancytest.TwoTenants(t, client)
	setupUserTokensTenant(t, client, &a)
	setupUserTokensTenant(t, client, &b)

	_, tokenA := newUserTokenUser(t, client, a, "Alice", "alice@a.test")
	_, tokenB := newUserTokenUser(t, client, b, "Bob", "bob@b.test")

	created := createScopedToken(t, client, tenancytest.HostA, tokenA, map[string]any{
		"name":   "Alice's token",
		"scopes": []string{"learner:read"},
	})
	tokenID, _ := created.Data["id"].(string)

	// Tenant b cannot read tenant a's token's usage.
	usageB := client.Do(apiRequest(http.MethodGet, "/api/auth/tokens/"+tokenID+"/usage", tenancytest.HostB, "Bearer "+tokenB, nil))
	usageB.AssertNotFound()

	// Tenant b cannot change tenant a's token's rate limit.
	updateB := client.Do(apiRequest(http.MethodPatch, "/api/auth/tokens/"+tokenID, tenancytest.HostB, "Bearer "+tokenB, map[string]any{
		"rate_limit_per_minute": 5,
	}))
	updateB.AssertNotFound()

	// Tenant b cannot revoke tenant a's token.
	deleteB := client.Do(apiRequest(http.MethodDelete, "/api/auth/tokens/"+tokenID, tenancytest.HostB, "Bearer "+tokenB, nil))
	deleteB.AssertNotFound()

	// Tenant a reads its own token's usage.
	envelopeA := usageOf(t, client, tenancytest.HostA, tokenA, tokenID, "")
	if envelopeA.Data.TokenID != tokenID {
		t.Errorf("tenant a's summary token_id = %q, want %q", envelopeA.Data.TokenID, tokenID)
	}

	// Tenant b's own token works on its own.
	createdB := createScopedToken(t, client, tenancytest.HostB, tokenB, map[string]any{
		"name":   "Bob's token",
		"scopes": []string{"learner:read"},
	})
	tokenIDB, _ := createdB.Data["id"].(string)

	envelopeB := usageOf(t, client, tenancytest.HostB, tokenB, tokenIDB, "")
	if envelopeB.Data.TokenID != tokenIDB {
		t.Errorf("tenant b's summary token_id = %q, want %q", envelopeB.Data.TokenID, tokenIDB)
	}
}

