package auth_test

import (
	"net/http"
	"testing"
	"time"

	"go.laravel.com/laraveltest"

	"app/tenancy/tenancytest"
)

// This file ports the auth package's token-refresh and registerable-groups
// endpoint tests for the two handlers (task 101317): AuthApiController@
// refresh and @registerableGroups. It covers the refresh — a signed-in user
// gets a new token, the remember-me flag inferred from the current token's
// lifetime — and the public registerable-groups list, empty when no group
// carries the flag, plus the two-tenant isolation test every new endpoint
// gets: the tokens and the registerable groups of tenant a are invisible to
// tenant b. The full 1:1 port of the refresh part of tests/API/AuthApiTest.php
// happens in task 101337.

// refreshBody decodes the refresh response's envelope: the login resource
// under data, the Go counterpart of LoginResource.
type refreshBody struct {
	Success bool   `json:"success"`
	Message string `json:"message"`
	Data    struct {
		Token     string     `json:"token"`
		ExpiresAt *time.Time `json:"expires_at"`
	} `json:"data"`
}

// loginHTTP logs in on the given host and answers the issued token.
func loginHTTP(t *testing.T, client *laraveltest.Client, host, email, password string, rememberMe bool) string {
	t.Helper()

	body := map[string]any{"email": email, "password": password}
	if rememberMe {
		body["remember_me"] = true
	}

	res := client.Do(apiRequest(http.MethodPost, "/api/auth/login", host, "", body))
	res.AssertOK()

	return res.JSON[loginBody]().Data.Token
}

// TestRefreshAnswersANewToken ports AuthApiController@refresh: a signed-in
// user gets a new token behind the PHP success envelope, and the new token
// authenticates. The old token carries the configured expiration's lifetime,
// so the inference answers no remember-me and the new token carries the same
// short lifetime.
func TestRefreshAnswersANewToken(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	setupTokenTenant(t, client, &a)
	createServiceUser(t, client, a, "Alice", "alice@a.test", "secret", true, true)

	token := loginHTTP(t, client, tenancytest.HostA, "alice@a.test", "secret", false)

	res := client.Do(apiRequest(http.MethodGet, "/api/auth/refresh", tenancytest.HostA, "Bearer "+token, nil))
	res.AssertOK()
	res.AssertJSONPath("success", true)
	res.AssertJSONPath("message", "Token refreshed")

	body := res.JSON[refreshBody]()
	if body.Data.Token == "" {
		t.Error("the refreshed token is empty, want a new JWT")
	}
	if body.Data.Token == token {
		t.Error("the refreshed token equals the old one, want a new JWT")
	}
	if body.Data.ExpiresAt == nil {
		t.Fatal("the refreshed token carries no expiry, want a timestamp")
	}

	// The configured expiration is 5 minutes by default, far below an hour;
	// a remember-me token would outlive it by a month.
	if lifetime := body.Data.ExpiresAt.Sub(time.Now()); lifetime <= 0 || lifetime > time.Hour {
		t.Errorf("the refreshed token's lifetime = %v, want about the configured 5 minutes", lifetime)
	}

	// The new token authenticates: a second refresh succeeds.
	again := client.Do(apiRequest(http.MethodGet, "/api/auth/refresh", tenancytest.HostA, "Bearer "+body.Data.Token, nil))
	again.AssertOK()
	again.AssertJSONPath("message", "Token refreshed")
}

// TestRefreshInfersRememberMeFromTheTokenLifetime ports the remember-me
// inference of AuthService::refreshToken: a token that outlives the
// configured expiration was a remember-me token, and the refreshed token
// carries the remember-me lifetime (a month) instead of the short one.
func TestRefreshInfersRememberMeFromTheTokenLifetime(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	setupTokenTenant(t, client, &a)
	createServiceUser(t, client, a, "Alice", "alice@a.test", "secret", true, true)

	// A remember-me login issues a token that outlives the configured
	// expiration by a month.
	token := loginHTTP(t, client, tenancytest.HostA, "alice@a.test", "secret", true)

	res := client.Do(apiRequest(http.MethodGet, "/api/auth/refresh", tenancytest.HostA, "Bearer "+token, nil))
	res.AssertOK()

	body := res.JSON[refreshBody]()
	if body.Data.ExpiresAt == nil {
		t.Fatal("the refreshed token carries no expiry, want a timestamp")
	}

	if lifetime := body.Data.ExpiresAt.Sub(time.Now()); lifetime < 24*time.Hour {
		t.Errorf("the refreshed token's lifetime = %v, want about a month (the remember-me inference)", lifetime)
	}
}

// TestRegisterableGroupsListsTheRegisterableGroups ports
// AuthApiController@registerableGroups: the public list answers the groups
// carrying the registerable flag, each as the UserGroupResource renders it —
// the id, the name, the parent_id, the registerable flag and the
// name_with_breadcrumbs accessor — and drops the closed ones.
func TestRegisterableGroupsListsTheRegisterableGroups(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	setupTokenTenant(t, client, &a)

	open := createGroup(t, client, a, "Open group", true, nil)
	createGroup(t, client, a, "Closed group", false, nil)
	createGroup(t, client, a, "Sub group", true, &open.ID)

	res := client.Do(apiRequest(http.MethodGet, "/api/auth/registerable-groups", tenancytest.HostA, "", nil))
	res.AssertOK()
	res.AssertJSONPath("success", true)
	res.AssertJSONPath("message", "Registerable groups list")

	res.AssertJSONPathWhere("data", func(items []map[string]any) bool {
		if len(items) != 2 {
			return false
		}

		open, sub := false, false
		for _, item := range items {
			name, _ := item["name"].(string)
			registerable, _ := item["registerable"].(bool)
			breadcrumbs, _ := item["name_with_breadcrumbs"].(string)

			switch name {
			case "Open group":
				open = registerable && item["parent_id"] == nil
			case "Sub group":
				sub = registerable && breadcrumbs == "Open group. Sub group"
			}
		}

		return open && sub
	})
}

// TestRegisterableGroupsAnswersEmptyWhenNone ports the empty list: a tenant
// without a registerable group answers the success envelope with an empty
// data array — the PHP sendResponse keeps the data key for an empty array.
func TestRegisterableGroupsAnswersEmptyWhenNone(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	setupTokenTenant(t, client, &a)

	// A non-registerable group does not appear.
	createGroup(t, client, a, "Closed group", false, nil)

	res := client.Do(apiRequest(http.MethodGet, "/api/auth/registerable-groups", tenancytest.HostA, "", nil))
	res.AssertOK()
	res.AssertJSONPath("success", true)
	res.AssertJSONPath("message", "Registerable groups list")

	res.AssertJSONPathWhere("data", func(items []map[string]any) bool {
		return len(items) == 0
	})
}

// TestTenantIsolationForRefreshHandlers proves the two-tenant isolation the
// refresh and registerable-groups handlers carry: the registerable groups of
// tenant a are invisible to tenant b and vice versa, and the tokens of one
// tenant do not authenticate on the other.
func TestTenantIsolationForRefreshHandlers(t *testing.T) {
	client := handlerClient(t, nil)
	a, b := tenancytest.TwoTenants(t, client)
	setupTokenTenant(t, client, &a)
	setupTokenTenant(t, client, &b)

	createServiceUser(t, client, a, "Alice", "alice@a.test", "secret", true, true)
	createServiceUser(t, client, b, "Bob", "bob@b.test", "secret", true, true)

	createGroup(t, client, a, "A group", true, nil)
	createGroup(t, client, b, "B group", true, nil)

	// Each tenant's registerable list names its own group only.
	listA := client.Do(apiRequest(http.MethodGet, "/api/auth/registerable-groups", tenancytest.HostA, "", nil))
	listA.AssertOK()
	listA.AssertJSONPathWhere("data", func(items []map[string]any) bool {
		if len(items) != 1 {
			return false
		}

		name, _ := items[0]["name"].(string)

		return name == "A group"
	})

	listB := client.Do(apiRequest(http.MethodGet, "/api/auth/registerable-groups", tenancytest.HostB, "", nil))
	listB.AssertOK()
	listB.AssertJSONPathWhere("data", func(items []map[string]any) bool {
		if len(items) != 1 {
			return false
		}

		name, _ := items[0]["name"].(string)

		return name == "B group"
	})

	tokenA := loginHTTP(t, client, tenancytest.HostA, "alice@a.test", "secret", false)
	tokenB := loginHTTP(t, client, tenancytest.HostB, "bob@b.test", "secret", false)

	// Tenant a's token does not authenticate on tenant b, and tenant b's
	// token does not authenticate on tenant a.
	onB := client.Do(apiRequest(http.MethodGet, "/api/auth/refresh", tenancytest.HostB, "Bearer "+tokenA, nil))
	onB.AssertUnauthorized()

	onA := client.Do(apiRequest(http.MethodGet, "/api/auth/refresh", tenancytest.HostA, "Bearer "+tokenB, nil))
	onA.AssertUnauthorized()

	// And each tenant's own token refreshes on its own host.
	refreshA := client.Do(apiRequest(http.MethodGet, "/api/auth/refresh", tenancytest.HostA, "Bearer "+tokenA, nil))
	refreshA.AssertOK()

	refreshB := client.Do(apiRequest(http.MethodGet, "/api/auth/refresh", tenancytest.HostB, "Bearer "+tokenB, nil))
	refreshB.AssertOK()
}