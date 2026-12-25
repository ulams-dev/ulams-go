package auth_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/auth"
	"app/models"
	"app/tenancy"
	"app/tenancy/tenancytest"
)

// This file ports the user scoped-token handler tests for the three
// handlers (task 101322): TokenController@index, @store and @current. It
// covers the behaviour the PHP ScopedTokensApiTest asserts for these routes
// — the list answers the user's scoped tokens, the create shows the secret
// once, the scope validation and the escalation rejection, the current
// description — plus the two-tenant isolation test every new endpoint gets:
// the tokens of tenant a are invisible to tenant b. The full 1:1 port of
// tests/API/ScopedTokensApiTest.php (347 lines, 24 methods) happens in
// task 101339.

// tokenCreatedEnvelope decodes the compat.OK body around the created token.
type tokenCreatedEnvelope struct {
	Success bool           `json:"success"`
	Message string         `json:"message"`
	Data    map[string]any `json:"data"`
}

// tokenListEnvelope decodes the compat.OK body around the token list.
type tokenListEnvelope struct {
	Success bool             `json:"success"`
	Message string           `json:"message"`
	Data    []map[string]any `json:"data"`
}

// currentTokenEnvelope decodes the compat.OK body around the current token.
type currentTokenEnvelope struct {
	Success bool           `json:"success"`
	Message string         `json:"message"`
	Data    map[string]any `json:"data"`
}

// setupUserTokensTenant prepares tenant for the user-token handler tests:
// the Passport key pair, the personal access client and the categories table
// the user model's interests relation reads.
func setupUserTokensTenant(t *testing.T, client *laraveltest.Client, tenant *tenancy.Tenant) {
	t.Helper()

	setupTokenTenant(t, client, tenant)
	ensureTable(t, client, *tenant, "categories", categoriesDDL)
}

// newUserTokenUser creates a user in the prepared tenant and answers the
// user with a plain login token issued for it (the ["*"] scopes the
// profile endpoints' tests use). setupUserTokensTenant must have run for
// tenant first.
func newUserTokenUser(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, name, email string) (models.User, string) {
	t.Helper()

	user := createServiceUser(t, client, tenant, name, email, "secret", true, true)
	token := issueProfileToken(t, client, tenant, &user.User)

	return user.User, token
}

// createScopedToken posts the token creation to /api/auth/tokens on host
// with the given body and answers the decoded envelope.
func createScopedToken(t *testing.T, client *laraveltest.Client, host, token string, body map[string]any) *tokenCreatedEnvelope {
	t.Helper()

	res := client.Do(apiRequest(http.MethodPost, "/api/auth/tokens", host, "Bearer "+token, body))
	res.AssertCreated()

	envelope := res.JSON[tokenCreatedEnvelope]()

	return &envelope
}

// listScopedTokens gets /api/auth/tokens on host, optionally carrying the
// query string, and answers the decoded envelope.
func listScopedTokens(t *testing.T, client *laraveltest.Client, host, token, query string) *tokenListEnvelope {
	t.Helper()

	res := client.Do(apiRequest(http.MethodGet, "/api/auth/tokens"+query, host, "Bearer "+token, nil))
	res.AssertOK()

	envelope := res.JSON[tokenListEnvelope]()

	return &envelope
}

// getCurrentToken gets /api/auth/tokens/current on host and answers the
// decoded envelope.
func getCurrentToken(t *testing.T, client *laraveltest.Client, host, token string) *currentTokenEnvelope {
	t.Helper()

	res := client.Do(apiRequest(http.MethodGet, "/api/auth/tokens/current", host, "Bearer "+token, nil))
	res.AssertOK()

	envelope := res.JSON[currentTokenEnvelope]()

	return &envelope
}

// revokeTokenById revokes the scoped token with the given id through the
// service, the way the DELETE endpoint does.
func revokeTokenById(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, tokenID string) {
	t.Helper()

	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		meta, err := model.Query[auth.ApiTokenMeta]().
			WhereEq("token_id", tokenID).
			First(ctx)
		if err != nil {
			return err
		}

		return auth.NewPersonalAccessTokenService().Revoke(ctx, &meta)
	}); err != nil {
		t.Fatalf("revoking the token: %v", err)
	}
}

// TestUserTokensCreateShowsTheSecretOnce ports TokenController@store: the
// signed-in user's scoped token creation answers the 201, the
// ApiTokenCreatedResource's shape — the token list item plus the secret
// carrying the ulams_pat_ prefix — and the "Token created. Copy it now: it
// is shown only once." message. The secret is shown once: the list answers
// the token without it.
func TestUserTokensCreateShowsTheSecretOnce(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	setupUserTokensTenant(t, client, &a)

	user, token := newUserTokenUser(t, client, a, "Alice", "alice@a.test")

	created := createScopedToken(t, client, tenancytest.HostA, token, map[string]any{
		"name":            "My CLI token",
		"scopes":          []string{"users:read"},
		"expires_in_days": 30,
		"kind":            "cli",
		"agent_name":      "my-agent",
	})

	if !created.Success {
		t.Errorf("the envelope's success = %v, want true", created.Success)
	}
	if want := "Token created. Copy it now: it is shown only once."; created.Message != want {
		t.Errorf("the message = %q, want %q", created.Message, want)
	}

	secret, _ := created.Data["token"].(string)
	if !strings.HasPrefix(secret, auth.Prefix) {
		t.Errorf("the secret %q does not carry the %q prefix", secret, auth.Prefix)
	}
	if name, _ := created.Data["name"].(string); name != "My CLI token" {
		t.Errorf("the created token's name = %v, want My CLI token", created.Data["name"])
	}
	if kind, _ := created.Data["kind"].(string); kind != "cli" {
		t.Errorf("the created token's kind = %v, want cli", created.Data["kind"])
	}
	if created.Data["id"] == nil || created.Data["id"] == "" {
		t.Errorf("the created token carries no id: %v", created.Data["id"])
	}
	if via, _ := created.Data["created_via"].(string); via != "admin" {
		t.Errorf("the created token's created_via = %v, want admin (no X-Ulams-Client header)", created.Data["created_via"])
	}
	if agent, _ := created.Data["agent_name"].(string); agent != "my-agent" {
		t.Errorf("the created token's agent_name = %v, want my-agent", created.Data["agent_name"])
	}

	// The list answers the token without the secret: the create response
	// is the only one that carries it.
	list := listScopedTokens(t, client, tenancytest.HostA, token, "")
	if len(list.Data) != 1 {
		t.Fatalf("the list = %d tokens, want 1", len(list.Data))
	}
	if _, ok := list.Data[0]["token"]; ok {
		t.Error("the list item carries the secret; the create response is the only one that shows it")
	}
	if list.Data[0]["id"] != created.Data["id"] {
		t.Errorf("the listed token's id = %v, want %v", list.Data[0]["id"], created.Data["id"])
	}

	// The user row is the token's owner.
	if userID, ok := list.Data[0]["user_id"].(float64); !ok || int64(userID) != user.ID {
		t.Errorf("the listed token's user_id = %v, want %d", list.Data[0]["user_id"], user.ID)
	}
}

// TestUserTokensListShowsTheUsersTokens ports TokenController@index: the
// list answers the signed-in user's scoped tokens behind the success
// envelope with the "Token list" message, and the include_revoked parameter
// admits the revoked ones.
func TestUserTokensListShowsTheUsersTokens(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	setupUserTokensTenant(t, client, &a)

	_, token := newUserTokenUser(t, client, a, "Alice", "alice@a.test")

	created := createScopedToken(t, client, tenancytest.HostA, token, map[string]any{
		"name":   "My CLI token",
		"scopes": []string{"users:read", "courses:read"},
	})

	list := listScopedTokens(t, client, tenancytest.HostA, token, "")
	if !list.Success {
		t.Errorf("the envelope's success = %v, want true", list.Success)
	}
	if want := "Token list"; list.Message != want {
		t.Errorf("the message = %q, want %q", list.Message, want)
	}
	if len(list.Data) != 1 {
		t.Fatalf("the list = %d tokens, want 1", len(list.Data))
	}

	item := list.Data[0]
	if item["id"] != created.Data["id"] {
		t.Errorf("the listed token's id = %v, want %v", item["id"], created.Data["id"])
	}
	if scopes, _ := item["scopes"].([]any); len(scopes) != 2 {
		t.Errorf("the listed token's scopes = %v, want two", item["scopes"])
	}
	if revoked, _ := item["revoked"].(bool); revoked {
		t.Error("the fresh token is listed as revoked")
	}

	// The revoke leaves the live list but stays in the one that asks for
	// the revoked tokens.
	tokenID, _ := created.Data["id"].(string)
	revokeTokenById(t, client, a, tokenID)

	live := listScopedTokens(t, client, tenancytest.HostA, token, "")
	if len(live.Data) != 0 {
		t.Errorf("the live list = %d tokens, want 0 after the revoke", len(live.Data))
	}

	all := listScopedTokens(t, client, tenancytest.HostA, token, "?include_revoked=true")
	if len(all.Data) != 1 {
		t.Fatalf("the include_revoked list = %d tokens, want 1", len(all.Data))
	}
	if revoked, _ := all.Data[0]["revoked"].(bool); !revoked {
		t.Error("the include_revoked list does not mark the revoked token")
	}
}

// TestUserTokensCreateValidatesItsInput ports the CreateTokenRequest rules:
// an unknown scope, a missing name, an unknown kind, a lifetime below one
// day and a malformed resource id each answer the 422 the PHP exception
// handler renders, and no token is issued.
func TestUserTokensCreateValidatesItsInput(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	setupUserTokensTenant(t, client, &a)

	_, token := newUserTokenUser(t, client, a, "Alice", "alice@a.test")

	cases := []struct {
		name string
		body map[string]any
	}{
		{
			name: "an unknown scope",
			body: map[string]any{"name": "Token", "scopes": []string{"bogus:read"}},
		},
		{
			name: "a missing name",
			body: map[string]any{"scopes": []string{"users:read"}},
		},
		{
			name: "an unknown kind",
			body: map[string]any{"name": "Token", "scopes": []string{"users:read"}, "kind": "drone"},
		},
		{
			name: "a lifetime below one day",
			body: map[string]any{"name": "Token", "scopes": []string{"users:read"}, "expires_in_days": 0},
		},
		{
			name: "a malformed resource id",
			body: map[string]any{"name": "Token", "scopes": []string{"users:read"}, "resource_ids": []string{"short"}},
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			res := client.Do(apiRequest(http.MethodPost, "/api/auth/tokens", tenancytest.HostA, "Bearer "+token, testCase.body))
			res.AssertUnprocessable()

			// The 422 the PHP exception handler renders carries the
			// errors under the errors key.
			body := res.JSON[map[string]any]()
			errors, _ := body["errors"].(map[string]any)
			if len(errors) == 0 {
				t.Errorf("the 422 body carries no errors: %v", body)
			}
		})
	}

	// None of the rejected calls issued a token.
	list := listScopedTokens(t, client, tenancytest.HostA, token, "")
	if len(list.Data) != 0 {
		t.Errorf("the rejected calls issued %d tokens, want none", len(list.Data))
	}
}

// TestUserTokensCreateRejectsEscalation ports the escalation check: a
// scoped token cannot grant a scope its own token lacks. The calling token
// carries users:read and tokens:write; asking for users:write answers the
// 422 the PHP sendError carries.
func TestUserTokensCreateRejectsEscalation(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	setupUserTokensTenant(t, client, &a)

	user, _ := newUserTokenUser(t, client, a, "Alice", "alice@a.test")

	agentName := "escalator"
	caller := issueScopedToken(t, client, a, &user,
		[]string{"users:read", "tokens:write"}, auth.ApiTokenKindAgent, &agentName, nil, nil)

	res := client.Do(apiRequest(http.MethodPost, "/api/auth/tokens", tenancytest.HostA, "Bearer "+caller, map[string]any{
		"name":   "Escalated",
		"scopes": []string{"users:write"},
	}))
	res.AssertUnprocessable()
	res.AssertJSONPath("success", false)
	res.AssertJSONPath("message", "A token cannot grant scopes its own token lacks.")

	// The same request from the login token (["*"]) passes the check.
	_, loginToken := newUserTokenUser(t, client, a, "Bob", "bob@a.test")
	created := createScopedToken(t, client, tenancytest.HostA, loginToken, map[string]any{
		"name":   "Escalated",
		"scopes": []string{"users:write"},
	})
	if scopes, _ := created.Data["scopes"].([]any); len(scopes) != 1 || scopes[0] != "users:write" {
		t.Errorf("the created token's scopes = %v, want [users:write]", created.Data["scopes"])
	}
}

// TestUserTokensCurrentDescribesTheToken ports TokenController@current: the
// current token description answers the token's id, name, scoped flag,
// scopes, metadata, the signed-in user and the request's host. A login
// token is unscoped; a scoped token carries its metadata.
func TestUserTokensCurrentDescribesTheToken(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	setupUserTokensTenant(t, client, &a)

	user, token := newUserTokenUser(t, client, a, "Alice", "alice@a.test")

	// The login token: unscoped, the ["*"] scopes, the token's id and
	// name, the user and the host.
	envelope := getCurrentToken(t, client, tenancytest.HostA, token)

	if !envelope.Success {
		t.Errorf("the envelope's success = %v, want true", envelope.Success)
	}
	if want := "Current token"; envelope.Message != want {
		t.Errorf("the message = %q, want %q", envelope.Message, want)
	}
	if scoped, _ := envelope.Data["scoped"].(bool); scoped {
		t.Error("the login token is described as scoped")
	}
	if scopes, _ := envelope.Data["scopes"].([]any); len(scopes) != 1 || scopes[0] != "*" {
		t.Errorf("the login token's scopes = %v, want [*]", envelope.Data["scopes"])
	}
	if id, _ := envelope.Data["id"].(string); id == "" {
		t.Error("the current token carries no id")
	}
	if name, _ := envelope.Data["name"].(string); name != "test" {
		t.Errorf("the current token's name = %v, want test", envelope.Data["name"])
	}
	if envelope.Data["kind"] != nil {
		t.Errorf("the login token's kind = %v, want null", envelope.Data["kind"])
	}
	if envelope.Data["agent_name"] != nil {
		t.Errorf("the login token's agent_name = %v, want null", envelope.Data["agent_name"])
	}
	if envelope.Data["created_via"] != nil {
		t.Errorf("the login token's created_via = %v, want null", envelope.Data["created_via"])
	}
	if host, _ := envelope.Data["host"].(string); host != tenancytest.HostA {
		t.Errorf("the host = %v, want %s", envelope.Data["host"], tenancytest.HostA)
	}
	if hostKind, _ := envelope.Data["host_kind"].(string); hostKind != "tenant" {
		t.Errorf("the host_kind = %v, want tenant", envelope.Data["host_kind"])
	}
	userData, _ := envelope.Data["user"].(map[string]any)
	if userData == nil {
		t.Fatalf("the current token carries no user: %v", envelope.Data["user"])
	}
	if id, _ := userData["id"].(float64); int64(id) != user.ID {
		t.Errorf("the user's id = %v, want %d", userData["id"], user.ID)
	}
	if name, _ := userData["name"].(string); name != "Alice" {
		t.Errorf("the user's name = %v, want Alice", userData["name"])
	}
	if email, _ := userData["email"].(string); email != "alice@a.test" {
		t.Errorf("the user's email = %v, want alice@a.test", userData["email"])
	}

	// The scoped token: scoped, its scopes and its metadata.
	agentName := "my-agent"
	scoped := issueScopedToken(t, client, a, &user,
		[]string{"users:read"}, auth.ApiTokenKindAgent, &agentName, nil, nil)

	scopedEnvelope := getCurrentToken(t, client, tenancytest.HostA, scoped)

	if scoped, _ := scopedEnvelope.Data["scoped"].(bool); !scoped {
		t.Error("the scoped token is described as unscoped")
	}
	if scopes, _ := scopedEnvelope.Data["scopes"].([]any); len(scopes) != 1 || scopes[0] != "users:read" {
		t.Errorf("the scoped token's scopes = %v, want [users:read]", scopedEnvelope.Data["scopes"])
	}
	if kind, _ := scopedEnvelope.Data["kind"].(string); kind != auth.ApiTokenKindAgent {
		t.Errorf("the scoped token's kind = %v, want agent", scopedEnvelope.Data["kind"])
	}
	if agent, _ := scopedEnvelope.Data["agent_name"].(string); agent != "my-agent" {
		t.Errorf("the scoped token's agent_name = %v, want my-agent", scopedEnvelope.Data["agent_name"])
	}
	if via, _ := scopedEnvelope.Data["created_via"].(string); via != "cli" {
		t.Errorf("the scoped token's created_via = %v, want cli", scopedEnvelope.Data["created_via"])
	}
}

// TestUserTokensTwoTenantIsolation proves the two-tenant isolation: the
// tokens of tenant a are invisible to tenant b — tenant b's user lists no
// tokens, the current description answers tenant b's user and host, and
// tenant a's token does not appear in tenant b's list.
func TestUserTokensTwoTenantIsolation(t *testing.T) {
	client := handlerClient(t, nil)
	a, b := tenancytest.TwoTenants(t, client)
	setupUserTokensTenant(t, client, &a)
	setupUserTokensTenant(t, client, &b)

	userA, tokenA := newUserTokenUser(t, client, a, "Alice", "alice@a.test")
	userB, tokenB := newUserTokenUser(t, client, b, "Bob", "bob@b.test")

	// Tenant a's user creates a scoped token.
	created := createScopedToken(t, client, tenancytest.HostA, tokenA, map[string]any{
		"name":   "Alice's token",
		"scopes": []string{"users:read"},
	})
	tokenID, _ := created.Data["id"].(string)
	if tokenID == "" {
		t.Fatal("the created token carries no id")
	}

	// Tenant a's list shows it.
	listA := listScopedTokens(t, client, tenancytest.HostA, tokenA, "")
	if len(listA.Data) != 1 {
		t.Fatalf("tenant a's list = %d tokens, want 1", len(listA.Data))
	}

	// Tenant b's user holds no tokens: the list is empty and tenant a's
	// token does not appear in it.
	listB := listScopedTokens(t, client, tenancytest.HostB, tokenB, "")
	if len(listB.Data) != 0 {
		t.Fatalf("tenant b's list = %d tokens, want 0", len(listB.Data))
	}

	// Tenant b's current description answers tenant b's user and host.
	envelope := getCurrentToken(t, client, tenancytest.HostB, tokenB)
	userData, _ := envelope.Data["user"].(map[string]any)
	if userData == nil {
		t.Fatalf("the current token carries no user: %v", envelope.Data["user"])
	}
	if id, _ := userData["id"].(float64); int64(id) != userB.ID {
		t.Errorf("the user's id = %v, want %d", userData["id"], userB.ID)
	}
	if host, _ := envelope.Data["host"].(string); host != tenancytest.HostB {
		t.Errorf("the host = %v, want %s", envelope.Data["host"], tenancytest.HostB)
	}

	// Tenant a's current description answers tenant a's user.
	envelopeA := getCurrentToken(t, client, tenancytest.HostA, tokenA)
	userDataA, _ := envelopeA.Data["user"].(map[string]any)
	if userDataA == nil {
		t.Fatalf("the current token carries no user: %v", envelopeA.Data["user"])
	}
	if id, _ := userDataA["id"].(float64); int64(id) != userA.ID {
		t.Errorf("the user's id = %v, want %d", userDataA["id"], userA.ID)
	}
}
