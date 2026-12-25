package auth_test

import (
	"net/http"
	"strconv"
	"testing"

	"go.laravel.com/laraveltest"

	"app/auth"
	"app/tenancy/tenancytest"
)

// This file ports the admin scoped-token handler tests for the three
// handlers (task 101324): TokenAdminController@index, @destroy and
// @update. It covers the behaviour the PHP ScopedTokensApiTest and
// TokenUsageApiTest assert for these routes — the admin lists every
// user's tokens and the non-admin is denied, the admin revokes a foreign
// token and changes its rate limit — plus the two-tenant isolation test
// every new endpoint gets: the tokens of tenant a are invisible to
// tenant b. The full 1:1 port of tests/API/ScopedTokensApiTest.php
// happens in task 101339.

// adminTokenListEnvelope decodes the compat.Paginated body around the
// admin token list: the items under data, the paginator state under meta.
type adminTokenListEnvelope struct {
	Success bool             `json:"success"`
	Message string           `json:"message"`
	Data    []map[string]any `json:"data"`
	Meta    map[string]any   `json:"meta"`
}

// adminTokenEnvelope decodes the compat.OK body around a single token.
type adminTokenEnvelope struct {
	Success bool           `json:"success"`
	Message string         `json:"message"`
	Data    map[string]any `json:"data"`
}

// adminListTokens gets /api/admin/tokens on host, optionally carrying the
// query string, and answers the decoded envelope.
func adminListTokens(t *testing.T, client *laraveltest.Client, host, token, query string) *adminTokenListEnvelope {
	t.Helper()

	res := client.Do(apiRequest(http.MethodGet, "/api/admin/tokens"+query, host, "Bearer "+token, nil))
	res.AssertOK()

	envelope := res.JSON[adminTokenListEnvelope]()

	return &envelope
}

// TestAdminTokensList ports TokenAdminController@index: the admin
// (token_manage) lists every user's tokens — the two users' tokens both
// land under data with the paginator state under meta — the user_id
// filter narrows to one user, an invalid kind answers the 422, and the
// non-admin is denied (403).
func TestAdminTokensList(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	setupUserTokensTenant(t, client, &a)

	alice, aliceToken := newUserTokenUser(t, client, a, "Alice", "alice@a.test")
	_, bobToken := newUserTokenUser(t, client, a, "Bob", "bob@a.test")

	createScopedToken(t, client, tenancytest.HostA, aliceToken, map[string]any{
		"name":   "Alice's token",
		"scopes": []string{"learner:read"},
	})
	createScopedToken(t, client, tenancytest.HostA, bobToken, map[string]any{
		"name":   "Bob's token",
		"scopes": []string{"learner:read"},
	})

	// The non-admin is denied.
	denied := client.Do(apiRequest(http.MethodGet, "/api/admin/tokens", tenancytest.HostA, "Bearer "+bobToken, nil))
	denied.AssertForbidden()
	denied.AssertJSONPath("error", "This action is unauthorized.")

	// The admin lists every user's tokens.
	grantPolicyPermission(t, client, a, &alice, string(auth.PermissionTokenManage))

	list := adminListTokens(t, client, tenancytest.HostA, aliceToken, "")
	if list.Message != "Token list" {
		t.Errorf("the message = %q, want %q", list.Message, "Token list")
	}
	if len(list.Data) != 2 {
		t.Fatalf("the list = %d tokens, want 2", len(list.Data))
	}
	if total, _ := list.Meta["total"].(float64); total != 2 {
		t.Errorf("the meta total = %v, want 2", list.Meta["total"])
	}

	// The user_id filter narrows to one user.
	filtered := adminListTokens(t, client, tenancytest.HostA, aliceToken,
		"?user_id="+strconv.FormatInt(alice.ID, 10))
	if len(filtered.Data) != 1 {
		t.Fatalf("the user_id-filtered list = %d tokens, want 1", len(filtered.Data))
	}
	if userID, _ := filtered.Data[0]["user_id"].(float64); int64(userID) != alice.ID {
		t.Errorf("the filtered token's user_id = %v, want %d", filtered.Data[0]["user_id"], alice.ID)
	}

	// The invalid kind answers the 422.
	bad := client.Do(apiRequest(http.MethodGet, "/api/admin/tokens?kind=bogus", tenancytest.HostA, "Bearer "+aliceToken, nil))
	bad.AssertUnprocessable()
}

// TestAdminTokensRevoke ports TokenAdminController@destroy: the admin
// (token_manage) revokes a foreign token (200, "Token revoked"), the
// non-admin non-owner is denied (403) and the owner revokes their own
// token through the admin route.
func TestAdminTokensRevoke(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	setupUserTokensTenant(t, client, &a)

	_, ownerToken := newUserTokenUser(t, client, a, "Alice", "alice@a.test")
	admin, adminToken := newUserTokenUser(t, client, a, "Mallory", "mallory@a.test")

	created := createScopedToken(t, client, tenancytest.HostA, ownerToken, map[string]any{
		"name":   "Alice's token",
		"scopes": []string{"learner:read"},
	})
	tokenID, _ := created.Data["id"].(string)

	// The non-admin non-owner is denied.
	denied := client.Do(apiRequest(http.MethodDelete, "/api/admin/tokens/"+tokenID, tenancytest.HostA, "Bearer "+adminToken, nil))
	denied.AssertForbidden()
	denied.AssertJSONPath("error", "This action is unauthorized.")

	// The admin revokes the foreign token.
	grantPolicyPermission(t, client, a, &admin, string(auth.PermissionTokenManage))

	revoked := client.Do(apiRequest(http.MethodDelete, "/api/admin/tokens/"+tokenID, tenancytest.HostA, "Bearer "+adminToken, nil))
	revoked.AssertOK()
	revoked.AssertJSONPath("success", true)
	revoked.AssertJSONPath("message", "Token revoked")

	// The owner revokes their own token through the admin route.
	second := createScopedToken(t, client, tenancytest.HostA, ownerToken, map[string]any{
		"name":   "Alice's second token",
		"scopes": []string{"learner:read"},
	})
	secondID, _ := second.Data["id"].(string)

	own := client.Do(apiRequest(http.MethodDelete, "/api/admin/tokens/"+secondID, tenancytest.HostA, "Bearer "+ownerToken, nil))
	own.AssertOK()
	own.AssertJSONPath("message", "Token revoked")

	// Both tokens left the live list and stay in the revoked one.
	all := adminListTokens(t, client, tenancytest.HostA, adminToken, "?include_revoked=1")
	if len(all.Data) != 2 {
		t.Fatalf("the include_revoked list = %d tokens, want 2", len(all.Data))
	}
	for _, item := range all.Data {
		if revoked, _ := item["revoked"].(bool); !revoked {
			t.Errorf("the listed token %v is not marked revoked", item["id"])
		}
	}
}

// TestAdminTokensUpdate ports TokenAdminController@update: the admin
// (token_manage) changes the token's rate limit (200, the
// ApiTokenResource's shape with the new limit) and clears it with null;
// the invalid limit answers the 422.
func TestAdminTokensUpdate(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	setupUserTokensTenant(t, client, &a)

	_, ownerToken := newUserTokenUser(t, client, a, "Alice", "alice@a.test")
	admin, adminToken := newUserTokenUser(t, client, a, "Mallory", "mallory@a.test")

	created := createScopedToken(t, client, tenancytest.HostA, ownerToken, map[string]any{
		"name":   "Alice's token",
		"scopes": []string{"learner:read"},
	})
	tokenID, _ := created.Data["id"].(string)

	grantPolicyPermission(t, client, a, &admin, string(auth.PermissionTokenManage))

	updated := client.Do(apiRequest(http.MethodPatch, "/api/admin/tokens/"+tokenID, tenancytest.HostA, "Bearer "+adminToken, map[string]any{
		"rate_limit_per_minute": 60,
	}))
	updated.AssertOK()

	envelope := updated.JSON[adminTokenEnvelope]()
	if envelope.Message != "Token updated" {
		t.Errorf("the message = %q, want %q", envelope.Message, "Token updated")
	}
	if limit, _ := envelope.Data["rate_limit_per_minute"].(float64); limit != 60 {
		t.Errorf("the rate_limit_per_minute = %v, want 60", envelope.Data["rate_limit_per_minute"])
	}

	// The null clears the limit.
	cleared := client.Do(apiRequest(http.MethodPatch, "/api/admin/tokens/"+tokenID, tenancytest.HostA, "Bearer "+adminToken, map[string]any{
		"rate_limit_per_minute": nil,
	}))
	cleared.AssertOK()

	clearedEnvelope := cleared.JSON[adminTokenEnvelope]()
	if clearedEnvelope.Data["rate_limit_per_minute"] != nil {
		t.Errorf("the cleared rate_limit_per_minute = %v, want null", clearedEnvelope.Data["rate_limit_per_minute"])
	}

	// The invalid limit answers the 422.
	bad := client.Do(apiRequest(http.MethodPatch, "/api/admin/tokens/"+tokenID, tenancytest.HostA, "Bearer "+adminToken, map[string]any{
		"rate_limit_per_minute": 0,
	}))
	bad.AssertUnprocessable()
}

// TestAdminTokensTwoTenantIsolation proves the two-tenant isolation: the
// tokens of tenant a are invisible to tenant b — tenant b's admin lists
// only tenant b's tokens, and cannot revoke or change tenant a's token
// (404, the token does not exist in tenant b's database).
func TestAdminTokensTwoTenantIsolation(t *testing.T) {
	client := handlerClient(t, nil)
	a, b := tenancytest.TwoTenants(t, client)
	setupUserTokensTenant(t, client, &a)
	setupUserTokensTenant(t, client, &b)

	alice, aliceToken := newUserTokenUser(t, client, a, "Alice", "alice@a.test")
	bob, bobToken := newUserTokenUser(t, client, b, "Bob", "bob@b.test")

	grantPolicyPermission(t, client, a, &alice, string(auth.PermissionTokenManage))
	grantPolicyPermission(t, client, b, &bob, string(auth.PermissionTokenManage))

	createdA := createScopedToken(t, client, tenancytest.HostA, aliceToken, map[string]any{
		"name":   "Alice's token",
		"scopes": []string{"learner:read"},
	})
	tokenIDA, _ := createdA.Data["id"].(string)

	createdB := createScopedToken(t, client, tenancytest.HostB, bobToken, map[string]any{
		"name":   "Bob's token",
		"scopes": []string{"learner:read"},
	})
	tokenIDB, _ := createdB.Data["id"].(string)

	// Tenant b's admin lists only tenant b's tokens.
	listB := adminListTokens(t, client, tenancytest.HostB, bobToken, "")
	if len(listB.Data) != 1 {
		t.Fatalf("tenant b's list = %d tokens, want 1", len(listB.Data))
	}
	if id, _ := listB.Data[0]["id"].(string); id != tokenIDB {
		t.Errorf("tenant b's listed token = %q, want %q", id, tokenIDB)
	}

	// Tenant b's admin cannot revoke tenant a's token.
	deleteB := client.Do(apiRequest(http.MethodDelete, "/api/admin/tokens/"+tokenIDA, tenancytest.HostB, "Bearer "+bobToken, nil))
	deleteB.AssertNotFound()

	// Tenant b's admin cannot change tenant a's token's rate limit.
	updateB := client.Do(apiRequest(http.MethodPatch, "/api/admin/tokens/"+tokenIDA, tenancytest.HostB, "Bearer "+bobToken, map[string]any{
		"rate_limit_per_minute": 5,
	}))
	updateB.AssertNotFound()

	// Tenant a's admin lists tenant a's token.
	listA := adminListTokens(t, client, tenancytest.HostA, aliceToken, "")
	if len(listA.Data) != 1 {
		t.Fatalf("tenant a's list = %d tokens, want 1", len(listA.Data))
	}
	if id, _ := listA.Data[0]["id"].(string); id != tokenIDA {
		t.Errorf("tenant a's listed token = %q, want %q", id, tokenIDA)
	}
}