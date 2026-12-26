package auth_test

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/webtest"

	"app/auth"
	"app/tenancy"
	"app/tenancy/tenancytest"
)

// This file proves the three RFC 8628 device login approval handlers
// (DeviceAuthController@show, @approve and @deny, the Go ports in
// handlers_device_approval.go, task 101334, ADR 0075): the show endpoint
// answers the pending request's details behind the compat envelope and a
// non-pending one answers the 404; the approve endpoint mints a scoped token
// for the approver with the approved ∩ requested scopes and answers the row's
// status, scopes and token id, and a non-intersecting scope list answers the
// 422; the deny endpoint denies the request and a later approve answers the
// 404; and the device requests of one tenant are invisible to the other. The
// full 1:1 port of tests/API/DeviceLoginApiTest.php happens in task 101339.

// deviceRequestEnvelope decodes the compat.OK body around the pending device
// request the show endpoint answers.
type deviceRequestEnvelope struct {
	Success bool                   `json:"success"`
	Message string                 `json:"message"`
	Data    deviceRequestShowData  `json:"data"`
}

// deviceRequestShowData is the data the show endpoint answers: the pending
// device request's details.
type deviceRequestShowData struct {
	UserCode             string   `json:"user_code"`
	ClientName           string   `json:"client_name"`
	AgentName            *string  `json:"agent_name"`
	RequestedScopes      []string `json:"requested_scopes"`
	IP                   *string  `json:"ip"`
	UserAgent            *string  `json:"user_agent"`
	CreatedAt            *string  `json:"created_at"`
	ExpiresAt            *string  `json:"expires_at"`
	ExpiresIn            int      `json:"expires_in"`
	ExpiryOptionsDays    []int    `json:"expiry_options_days"`
	DefaultExpiresInDays int      `json:"default_expires_in_days"`
	MaxExpiresInDays     int      `json:"max_expires_in_days"`
}

// deviceApprovalEnvelope decodes the compat.OK body around the approved or
// denied device request the approve and deny endpoints answer.
type deviceApprovalEnvelope struct {
	Success bool               `json:"success"`
	Message string             `json:"message"`
	Data    deviceApprovalData `json:"data"`
}

// deviceApprovalData is the data the approve and deny endpoints answer: the
// row's status, the approved scopes (approve only) and the token id (approve
// only).
type deviceApprovalData struct {
	Status  string   `json:"status"`
	Scopes  []string `json:"scopes"`
	TokenID string   `json:"token_id"`
}

// showDeviceRequest gets the device request at userCode on host with the
// given bearer token and answers the response.
func showDeviceRequest(t *testing.T, client *laraveltest.Client, host, userCode, token string) *webtest.Response {
	t.Helper()

	return client.Do(apiRequest(http.MethodGet, "/api/auth/device/requests/"+userCode, host, "Bearer "+token, nil))
}

// approveDeviceRequest posts the approval for the device request at userCode
// on host with the given bearer token and body, and answers the response.
func approveDeviceRequest(t *testing.T, client *laraveltest.Client, host, userCode, token string, body map[string]any) *webtest.Response {
	t.Helper()

	return client.Do(apiRequest(http.MethodPost, "/api/auth/device/requests/"+userCode+"/approve", host, "Bearer "+token, body))
}

// denyDeviceRequest posts the denial for the device request at userCode on
// host with the given bearer token, and answers the response.
func denyDeviceRequest(t *testing.T, client *laraveltest.Client, host, userCode, token string) *webtest.Response {
	t.Helper()

	return client.Do(apiRequest(http.MethodPost, "/api/auth/device/requests/"+userCode+"/deny", host, "Bearer "+token, nil))
}

// TestShowDeviceRequestShowsThePendingRequest proves the show endpoint: it
// answers the pending request's normalized user code, client and agent names,
// requested scopes, IP and user agent, timestamps, the seconds left until the
// expiry and the expiry options the token lifetime ceiling admits, behind the
// compat envelope with the "Device request" message. A request that is no
// longer pending answers the 404.
func TestShowDeviceRequestShowsThePendingRequest(t *testing.T) {
	client := deviceClient(t)
	a, _ := tenancytest.TwoTenants(t, client)
	setupUserTokensTenant(t, client, &a)
	_, token := newUserTokenUser(t, client, a, "Alice", "alice@test")

	started := startDeviceCode(t, client, tenancytest.HostA)

	res := showDeviceRequest(t, client, tenancytest.HostA, started.UserCode, token)
	res.AssertOK()

	body := res.JSON[deviceRequestEnvelope]()

	if !body.Success {
		t.Errorf("the success flag = %v, want true", body.Success)
	}
	if body.Message != "Device request" {
		t.Errorf("the message = %q, want %q", body.Message, "Device request")
	}
	if body.Data.UserCode != started.UserCode {
		t.Errorf("the user_code = %q, want %q", body.Data.UserCode, started.UserCode)
	}
	if body.Data.ClientName != "ulams-cli" {
		t.Errorf("the client_name = %q, want ulams-cli", body.Data.ClientName)
	}
	if body.Data.AgentName == nil || *body.Data.AgentName != "agent-x" {
		t.Errorf("the agent_name = %v, want agent-x", body.Data.AgentName)
	}
	// The requested scopes are stored normalized (sorted): courses:read,
	// users:read.
	if strings.Join(body.Data.RequestedScopes, ",") != "courses:read,users:read" {
		t.Errorf("the requested_scopes = %v, want [courses:read users:read]", body.Data.RequestedScopes)
	}
	if body.Data.IP == nil || *body.Data.IP == "" {
		t.Error("the ip is null, want the start's IP")
	}
	if body.Data.CreatedAt == nil || body.Data.ExpiresAt == nil {
		t.Error("the created_at or expires_at is null")
	}
	if body.Data.ExpiresIn < 0 || body.Data.ExpiresIn > auth.DeviceTTLSeconds {
		t.Errorf("the expires_in = %d, want 0..%d", body.Data.ExpiresIn, auth.DeviceTTLSeconds)
	}
	// The tenant host is not a platform host: the lifetime ceiling is 365
	// days, so every expiry option is offered and the default is 90.
	if strings.Join(ints(body.Data.ExpiryOptionsDays), ",") != "7,30,90" {
		t.Errorf("the expiry_options_days = %v, want [7 30 90]", body.Data.ExpiryOptionsDays)
	}
	if body.Data.DefaultExpiresInDays != 90 {
		t.Errorf("the default_expires_in_days = %d, want 90", body.Data.DefaultExpiresInDays)
	}
	if body.Data.MaxExpiresInDays != 365 {
		t.Errorf("the max_expires_in_days = %d, want 365", body.Data.MaxExpiresInDays)
	}

	// A request that is no longer pending — approved — answers the 404: the
	// show endpoint resolves the pending request first.
	approveDeviceRequest(t, client, tenancytest.HostA, started.UserCode, token, map[string]any{
		"scopes": []string{"courses:read"},
	}).AssertOK()

	showDeviceRequest(t, client, tenancytest.HostA, started.UserCode, token).AssertNotFound()
}

// TestApproveDeviceRequestMintsTheToken proves the approve endpoint: it
// mints a scoped token for the approver with the approved ∩ requested scopes
// and answers the row's status, the approved scopes and the token id behind
// the compat envelope; the collected token carries those scopes. A scope list
// that does not intersect the requested scopes answers the 422 the service's
// InvalidArgumentException does.
func TestApproveDeviceRequestMintsTheToken(t *testing.T) {
	client := deviceClient(t)
	a, _ := tenancytest.TwoTenants(t, client)
	setupUserTokensTenant(t, client, &a)
	_, token := newUserTokenUser(t, client, a, "Alice", "alice@test")

	started := startDeviceCode(t, client, tenancytest.HostA)

	// A scope list that does not intersect the requested scopes answers the
	// 422.
	approveDeviceRequest(t, client, tenancytest.HostA, started.UserCode, token, map[string]any{
		"scopes": []string{"settings:write"},
	}).AssertUnprocessable()

	// Approve with a subset of the requested scopes and a lifetime.
	res := approveDeviceRequest(t, client, tenancytest.HostA, started.UserCode, token, map[string]any{
		"scopes":          []string{"courses:read", "users:read"},
		"expires_in_days": 30,
	})
	res.AssertOK()

	body := res.JSON[deviceApprovalEnvelope]()

	if !body.Success {
		t.Errorf("the success flag = %v, want true", body.Success)
	}
	if body.Message != "Approved. The CLI collects its token on the next poll." {
		t.Errorf("the message = %q", body.Message)
	}
	if body.Data.Status != auth.DeviceAuthorizationApproved {
		t.Errorf("the status = %q, want approved", body.Data.Status)
	}
	if strings.Join(body.Data.Scopes, ",") != "courses:read,users:read" {
		t.Errorf("the scopes = %v, want [courses:read users:read]", body.Data.Scopes)
	}
	if body.Data.TokenID == "" {
		t.Error("the token_id is empty, want the minted token's id")
	}

	// The collected token is the approver's scoped token with the approved
	// scopes.
	status, poll := pollDeviceToken(t, client, tenancytest.HostA, started.DeviceCode)
	if status != http.StatusOK {
		t.Fatalf("the poll = %d, want 200", status)
	}
	if !strings.HasPrefix(poll.AccessToken, "ulams_pat_") {
		t.Errorf("the access_token = %q, want the ulams_pat_ prefix", poll.AccessToken)
	}
	if strings.Join(poll.Scopes, ",") != "courses:read,users:read" {
		t.Errorf("the token's scopes = %v, want [courses:read users:read]", poll.Scopes)
	}
	if poll.TokenID != body.Data.TokenID {
		t.Errorf("the token_id = %q, want %q", poll.TokenID, body.Data.TokenID)
	}
}

// TestDenyDeviceRequestDeniesTheRequest proves the deny endpoint: it denies
// the pending request behind the compat envelope with the "Denied" message
// and the row's status; the poll then answers access_denied and a later
// approve answers the 404.
func TestDenyDeviceRequestDeniesTheRequest(t *testing.T) {
	client := deviceClient(t)
	a, _ := tenancytest.TwoTenants(t, client)
	setupUserTokensTenant(t, client, &a)
	_, token := newUserTokenUser(t, client, a, "Alice", "alice@test")

	started := startDeviceCode(t, client, tenancytest.HostA)

	res := denyDeviceRequest(t, client, tenancytest.HostA, started.UserCode, token)
	res.AssertOK()

	body := res.JSON[deviceApprovalEnvelope]()

	if !body.Success {
		t.Errorf("the success flag = %v, want true", body.Success)
	}
	if body.Message != "Denied" {
		t.Errorf("the message = %q, want Denied", body.Message)
	}
	if body.Data.Status != auth.DeviceAuthorizationDenied {
		t.Errorf("the status = %q, want denied", body.Data.Status)
	}

	// The poll answers access_denied.
	status, poll := pollDeviceToken(t, client, tenancytest.HostA, started.DeviceCode)
	if status != http.StatusBadRequest {
		t.Fatalf("the poll = %d, want 400", status)
	}
	if poll.Error != "access_denied" {
		t.Errorf("the poll error = %q, want access_denied", poll.Error)
	}

	// A later approve answers the 404: the request is no longer pending.
	approveDeviceRequest(t, client, tenancytest.HostA, started.UserCode, token, map[string]any{
		"scopes": []string{"courses:read"},
	}).AssertNotFound()
}

// TestDeviceApprovalTwoTenantIsolation proves the device requests of one
// tenant are invisible to the other: a request started on tenant a answers
// the 404 on tenant b (the keyed hash is unknown there), a request started on
// tenant b works on tenant b, and each tenant's database holds only its own
// rows.
func TestDeviceApprovalTwoTenantIsolation(t *testing.T) {
	client := deviceClient(t)
	a, b := tenancytest.TwoTenants(t, client)
	setupUserTokensTenant(t, client, &a)
	setupUserTokensTenant(t, client, &b)
	_, tokenA := newUserTokenUser(t, client, a, "Alice", "alice@a.test")
	_, tokenB := newUserTokenUser(t, client, b, "Bob", "bob@b.test")

	startedA := startDeviceCode(t, client, tenancytest.HostA)
	startedB := startDeviceCode(t, client, tenancytest.HostB)

	// Tenant a's request is unknown on tenant b: the show and the approve
	// answer the 404.
	showDeviceRequest(t, client, tenancytest.HostB, startedA.UserCode, tokenB).AssertNotFound()
	approveDeviceRequest(t, client, tenancytest.HostB, startedA.UserCode, tokenB, map[string]any{
		"scopes": []string{"courses:read"},
	}).AssertNotFound()

	// Each tenant's own request works on its own tenant.
	showDeviceRequest(t, client, tenancytest.HostA, startedA.UserCode, tokenA).AssertOK()
	showDeviceRequest(t, client, tenancytest.HostB, startedB.UserCode, tokenB).AssertOK()

	// Each tenant's database holds only its own request.
	for _, tc := range []struct {
		tenant tenancy.Tenant
		host   string
	}{
		{a, tenancytest.HostA},
		{b, tenancytest.HostB},
	} {
		var count int
		if err := tenancy.Run(client.Context(), tc.tenant, func(ctx context.Context) error {
			var err error
			count, err = model.Query[auth.DeviceAuthorization]().Count(ctx)

			return err
		}); err != nil {
			t.Fatalf("counting the %s device requests: %v", tc.tenant.Slug, err)
		}
		if count != 1 {
			t.Errorf("tenant %s holds %d device requests, want 1", tc.tenant.Slug, count)
		}
	}
}

// ints formats a slice of ints for the comparison above.
func ints(values []int) []string {
	out := make([]string, 0, len(values))
	for _, value := range values {
		out = append(out, strconv.Itoa(value))
	}

	return out
}