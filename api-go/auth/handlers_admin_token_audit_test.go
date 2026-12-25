package auth_test

import (
	"context"
	"net/http"
	"strconv"
	"testing"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/laraveltest"

	"app/auth"
	"app/tenancy"
	"app/tenancy/tenancytest"
)

// This file ports the admin token audit handler tests for the three
// handlers (task 101325): TokenAdminController@usage, @audit and
// @agentAudit. It covers the behaviour the PHP ScopedTokensApiTest and
// TokenUsageApiTest assert for these routes — the admin reads the token's
// usage counters and its audit rows, the whole agent audit log with its
// filters, the non-admin is denied — plus the two-tenant isolation test
// every new endpoint gets: the audit rows of tenant a are invisible to
// tenant b. The full 1:1 port of tests/API/TokenUsageApiTest.php happens
// in task 101339.

// agentAuditListEnvelope decodes the compat.Paginated body around the
// agent audit log list: the items under data, the paginator state under
// meta.
type agentAuditListEnvelope struct {
	Success bool             `json:"success"`
	Message string           `json:"message"`
	Data    []map[string]any `json:"data"`
	Meta    map[string]any   `json:"meta"`
}

// adminUsageOf gets the admin usage endpoint of the token with the given
// id on host, optionally carrying the query string, and answers the
// decoded envelope.
func adminUsageOf(t *testing.T, client *laraveltest.Client, host, token, tokenID, query string) *tokenUsageEnvelope {
	t.Helper()

	res := client.Do(apiRequest(http.MethodGet, "/api/admin/tokens/"+tokenID+"/usage"+query, host, "Bearer "+token, nil))
	res.AssertOK()

	envelope := res.JSON[tokenUsageEnvelope]()

	return &envelope
}

// agentAuditOf gets the audit endpoint of the token with the given id on
// host, optionally carrying the query string, and answers the decoded
// envelope.
func agentAuditOf(t *testing.T, client *laraveltest.Client, host, token, tokenID, query string) *agentAuditListEnvelope {
	t.Helper()

	res := client.Do(apiRequest(http.MethodGet, "/api/admin/tokens/"+tokenID+"/audit"+query, host, "Bearer "+token, nil))
	res.AssertOK()

	envelope := res.JSON[agentAuditListEnvelope]()

	return &envelope
}

// wholeAgentAudit gets the whole agent audit log endpoint on host,
// optionally carrying the query string, and answers the decoded envelope.
func wholeAgentAudit(t *testing.T, client *laraveltest.Client, host, token, query string) *agentAuditListEnvelope {
	t.Helper()

	res := client.Do(apiRequest(http.MethodGet, "/api/admin/agent-audit"+query, host, "Bearer "+token, nil))
	res.AssertOK()

	envelope := res.JSON[agentAuditListEnvelope]()

	return &envelope
}

// insertAuditRows writes agent audit log rows in tenant's database, in
// the order given — the ids follow it, and the endpoints order by id.
func insertAuditRows(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, rows ...db.Values) {
	t.Helper()

	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		for _, row := range rows {
			if err := db.Table("agent_audit_log").Insert(ctx, row); err != nil {
				return err
			}
		}

		return nil
	}); err != nil {
		t.Fatalf("inserting the audit rows: %v", err)
	}
}

// TestAdminTokenUsage ports TokenAdminController@usage: the admin
// (token_manage) reads the token's usage summary — the daily counters of
// the window, their totals — behind the "Token usage" envelope; the
// non-admin non-owner is denied (403); the owner reads their own token
// through the admin route; the days parameter validates (500 answers the
// 422) and the summary honours it (days=7).
func TestAdminTokenUsage(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	setupUserTokensTenant(t, client, &a)

	owner, ownerToken := newUserTokenUser(t, client, a, "Alice", "alice@a.test")
	admin, adminToken := newUserTokenUser(t, client, a, "Mallory", "mallory@a.test")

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

	// The non-admin non-owner is denied.
	denied := client.Do(apiRequest(http.MethodGet, "/api/admin/tokens/"+tokenID+"/usage", tenancytest.HostA, "Bearer "+adminToken, nil))
	denied.AssertForbidden()
	denied.AssertJSONPath("error", "This action is unauthorized.")

	grantPolicyPermission(t, client, a, &admin, string(auth.PermissionTokenManage))

	// The admin reads the usage summary: the token's id, the default
	// 30-day window and the totals of the two counted requests.
	envelope := adminUsageOf(t, client, tenancytest.HostA, adminToken, tokenID, "")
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
	if envelope.Data.Totals.Requests != 2 {
		t.Errorf("the totals' requests = %d, want 2", envelope.Data.Totals.Requests)
	}
	if len(envelope.Data.Daily) != 1 {
		t.Fatalf("the daily rows = %d, want 1", len(envelope.Data.Daily))
	}

	// The days parameter: 7 honours the window, 500 answers the 422.
	week := adminUsageOf(t, client, tenancytest.HostA, adminToken, tokenID, "?days=7")
	if week.Data.Days != 7 {
		t.Errorf("the days=7 summary's days = %d, want 7", week.Data.Days)
	}

	bad := client.Do(apiRequest(http.MethodGet, "/api/admin/tokens/"+tokenID+"/usage?days=500", tenancytest.HostA, "Bearer "+adminToken, nil))
	bad.AssertUnprocessable()

	// The owner reads their own token through the admin route.
	own := adminUsageOf(t, client, tenancytest.HostA, ownerToken, tokenID, "")
	if own.Data.TokenID != tokenID {
		t.Errorf("the owner's summary token_id = %q, want %q", own.Data.TokenID, tokenID)
	}
}

// TestAdminTokenAudit ports TokenAdminController@audit: the admin
// (token_manage) reads the token's agent audit rows — newest first, only
// the token's rows — behind the "Token audit log" envelope with the
// AgentAuditResource's shape; the per_page filter narrows the page; the
// non-admin non-owner is denied (403); the owner reads their own token's
// audit through the admin route.
func TestAdminTokenAudit(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	setupUserTokensTenant(t, client, &a)

	owner, ownerToken := newUserTokenUser(t, client, a, "Alice", "alice@a.test")
	admin, adminToken := newUserTokenUser(t, client, a, "Mallory", "mallory@a.test")

	created := createScopedToken(t, client, tenancytest.HostA, ownerToken, map[string]any{
		"name":   "Audited token",
		"scopes": []string{"learner:read"},
	})
	tokenID, _ := created.Data["id"].(string)

	// Two audit rows of the token and one of another token. The rows
	// carry no route_params and no dry_run, the nullable columns.
	insertAuditRows(t, client, a,
		db.Values{"token_id": tokenID, "user_id": owner.ID, "method": "POST", "path": "/api/admin/users", "status": 201, "created_at": time.Now()},
		db.Values{"token_id": tokenID, "user_id": owner.ID, "method": "GET", "path": "/api/admin/reports", "status": 200, "created_at": time.Now()},
		db.Values{"token_id": "other-token", "user_id": owner.ID, "method": "POST", "path": "/api/admin/courses", "status": 201, "created_at": time.Now()},
	)

	// The non-admin non-owner is denied.
	denied := client.Do(apiRequest(http.MethodGet, "/api/admin/tokens/"+tokenID+"/audit", tenancytest.HostA, "Bearer "+adminToken, nil))
	denied.AssertForbidden()
	denied.AssertJSONPath("error", "This action is unauthorized.")

	grantPolicyPermission(t, client, a, &admin, string(auth.PermissionTokenManage))

	// The admin reads the token's audit rows: only the token's two rows,
	// newest first (the endpoints order by id), the other token's row
	// left out.
	envelope := agentAuditOf(t, client, tenancytest.HostA, adminToken, tokenID, "")
	if !envelope.Success {
		t.Errorf("the envelope's success = %v, want true", envelope.Success)
	}
	if want := "Token audit log"; envelope.Message != want {
		t.Errorf("the message = %q, want %q", envelope.Message, want)
	}
	if len(envelope.Data) != 2 {
		t.Fatalf("the audit rows = %d, want 2", len(envelope.Data))
	}
	if total, _ := envelope.Meta["total"].(float64); total != 2 {
		t.Errorf("the meta total = %v, want 2", envelope.Meta["total"])
	}
	if method, _ := envelope.Data[0]["method"].(string); method != "GET" {
		t.Errorf("the newest row's method = %q, want %q", method, "GET")
	}
	if id, _ := envelope.Data[0]["token_id"].(string); id != tokenID {
		t.Errorf("the newest row's token_id = %q, want %q", id, tokenID)
	}
	if status, _ := envelope.Data[0]["status"].(float64); status != 200 {
		t.Errorf("the newest row's status = %v, want 200", envelope.Data[0]["status"])
	}
	if envelope.Data[0]["created_at"] == nil {
		t.Error("the newest row's created_at = null, want the ISO stamp")
	}
	if envelope.Data[0]["route_params"] != nil {
		t.Errorf("the newest row's route_params = %v, want null", envelope.Data[0]["route_params"])
	}
	if dryRun, _ := envelope.Data[0]["dry_run"].(bool); dryRun {
		t.Error("the newest row's dry_run = true, want false")
	}

	// The per_page filter narrows the page; the invalid one answers the
	// 422.
	first := agentAuditOf(t, client, tenancytest.HostA, adminToken, tokenID, "?per_page=1")
	if len(first.Data) != 1 {
		t.Fatalf("the per_page=1 list = %d rows, want 1", len(first.Data))
	}
	if total, _ := first.Meta["total"].(float64); total != 2 {
		t.Errorf("the per_page=1 meta total = %v, want 2", first.Meta["total"])
	}

	bad := client.Do(apiRequest(http.MethodGet, "/api/admin/tokens/"+tokenID+"/audit?per_page=abc", tenancytest.HostA, "Bearer "+adminToken, nil))
	bad.AssertUnprocessable()

	// The owner reads their own token's audit through the admin route.
	own := agentAuditOf(t, client, tenancytest.HostA, ownerToken, tokenID, "")
	if len(own.Data) != 2 {
		t.Errorf("the owner's audit rows = %d, want 2", len(own.Data))
	}
}

// TestAdminAgentAudit ports TokenAdminController@agentAudit: the admin
// (token_manage) reads the whole agent audit log — newest first — behind
// the "Agent audit log" envelope; the token_id, user_id, from and to
// filters narrow it; an unknown token id answers an empty list; the
// reversed window answers the 422; the non-admin is denied (403).
func TestAdminAgentAudit(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	setupUserTokensTenant(t, client, &a)

	owner, ownerToken := newUserTokenUser(t, client, a, "Alice", "alice@a.test")
	admin, adminToken := newUserTokenUser(t, client, a, "Mallory", "mallory@a.test")

	created := createScopedToken(t, client, tenancytest.HostA, ownerToken, map[string]any{
		"name":   "Audited token",
		"scopes": []string{"learner:read"},
	})
	tokenID, _ := created.Data["id"].(string)

	insertAuditRows(t, client, a,
		db.Values{"token_id": tokenID, "user_id": owner.ID, "method": "POST", "path": "/api/admin/users", "status": 201, "created_at": time.Now()},
		db.Values{"token_id": "other-token", "user_id": owner.ID, "method": "GET", "path": "/api/admin/reports", "status": 200, "created_at": time.Now()},
	)

	// The non-admin is denied.
	denied := client.Do(apiRequest(http.MethodGet, "/api/admin/agent-audit", tenancytest.HostA, "Bearer "+ownerToken, nil))
	denied.AssertForbidden()
	denied.AssertJSONPath("error", "This action is unauthorized.")

	grantPolicyPermission(t, client, a, &admin, string(auth.PermissionTokenManage))

	// The whole log, newest first.
	envelope := wholeAgentAudit(t, client, tenancytest.HostA, adminToken, "")
	if !envelope.Success {
		t.Errorf("the envelope's success = %v, want true", envelope.Success)
	}
	if want := "Agent audit log"; envelope.Message != want {
		t.Errorf("the message = %q, want %q", envelope.Message, want)
	}
	if len(envelope.Data) != 2 {
		t.Fatalf("the audit rows = %d, want 2", len(envelope.Data))
	}
	if method, _ := envelope.Data[0]["method"].(string); method != "GET" {
		t.Errorf("the newest row's method = %q, want %q", method, "GET")
	}

	// The token_id filter narrows to one token's rows.
	filtered := wholeAgentAudit(t, client, tenancytest.HostA, adminToken, "?token_id="+tokenID)
	if len(filtered.Data) != 1 {
		t.Fatalf("the token_id-filtered list = %d rows, want 1", len(filtered.Data))
	}
	if id, _ := filtered.Data[0]["token_id"].(string); id != tokenID {
		t.Errorf("the filtered row's token_id = %q, want %q", id, tokenID)
	}

	// An unknown token id answers an empty list.
	none := wholeAgentAudit(t, client, tenancytest.HostA, adminToken, "?token_id=zzz")
	if len(none.Data) != 0 {
		t.Errorf("the unknown token's list = %d rows, want 0", len(none.Data))
	}

	// The user_id, from and to filters keep the rows inside the window.
	window := wholeAgentAudit(t, client, tenancytest.HostA, adminToken,
		"?user_id="+strconv.FormatInt(owner.ID, 10)+"&from=2000-01-01&to=2100-01-01")
	if len(window.Data) != 2 {
		t.Errorf("the window-filtered list = %d rows, want 2", len(window.Data))
	}

	// The reversed window answers the 422, and so does the invalid
	// user_id.
	reversed := client.Do(apiRequest(http.MethodGet, "/api/admin/agent-audit?from=2100-01-01&to=2000-01-01", tenancytest.HostA, "Bearer "+adminToken, nil))
	reversed.AssertUnprocessable()

	badUser := client.Do(apiRequest(http.MethodGet, "/api/admin/agent-audit?user_id=abc", tenancytest.HostA, "Bearer "+adminToken, nil))
	badUser.AssertUnprocessable()
}

// TestAdminTokenAuditTwoTenantIsolation proves the two-tenant isolation:
// the audit rows of tenant a are invisible to tenant b — tenant b's admin
// lists only tenant b's rows, and cannot read tenant a's token's audit or
// usage (404, the token does not exist in tenant b's database).
func TestAdminTokenAuditTwoTenantIsolation(t *testing.T) {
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

	insertAuditRows(t, client, a,
		db.Values{"token_id": tokenIDA, "user_id": alice.ID, "method": "POST", "path": "/api/admin/users", "status": 201, "created_at": time.Now()},
	)
	insertAuditRows(t, client, b,
		db.Values{"token_id": tokenIDB, "user_id": bob.ID, "method": "POST", "path": "/api/admin/users", "status": 201, "created_at": time.Now()},
	)

	// Tenant b's admin lists only tenant b's audit rows.
	listB := wholeAgentAudit(t, client, tenancytest.HostB, bobToken, "")
	if len(listB.Data) != 1 {
		t.Fatalf("tenant b's list = %d rows, want 1", len(listB.Data))
	}
	if id, _ := listB.Data[0]["token_id"].(string); id != tokenIDB {
		t.Errorf("tenant b's listed row's token_id = %q, want %q", id, tokenIDB)
	}

	// Tenant b's admin cannot read tenant a's token's audit.
	auditB := client.Do(apiRequest(http.MethodGet, "/api/admin/tokens/"+tokenIDA+"/audit", tenancytest.HostB, "Bearer "+bobToken, nil))
	auditB.AssertNotFound()

	// Tenant b's admin cannot read tenant a's token's usage.
	usageB := client.Do(apiRequest(http.MethodGet, "/api/admin/tokens/"+tokenIDA+"/usage", tenancytest.HostB, "Bearer "+bobToken, nil))
	usageB.AssertNotFound()

	// Tenant a's admin lists tenant a's rows.
	listA := wholeAgentAudit(t, client, tenancytest.HostA, aliceToken, "")
	if len(listA.Data) != 1 {
		t.Fatalf("tenant a's list = %d rows, want 1", len(listA.Data))
	}
	if id, _ := listA.Data[0]["token_id"].(string); id != tokenIDA {
		t.Errorf("tenant a's listed row's token_id = %q, want %q", id, tokenIDA)
	}
}