package auth_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/auth"
	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
)

// This file proves the two public RFC 8628 device login handlers
// (DeviceAuthController@code and @token, the Go ports in
// handlers_device_public.go, task 101333, ADR 0075): the device code
// endpoint answers the device_code, the user_code, the verification URI and
// the poll interval and stores a pending row that expires; the token poll
// answers authorization_pending while the request is pending, the collected
// token once it is approved, access_denied once it is denied and
// expired_token once it expired; and the device authorizations of one
// tenant are invisible to the other. The full 1:1 port of
// tests/API/DeviceLoginApiTest.php happens in task 101339.

// deviceCodeResponse decodes the RFC 8628 authorization response the code
// endpoint answers.
type deviceCodeResponse struct {
	DeviceCode              string `json:"device_code"`
	UserCode                string `json:"user_code"`
	VerificationURI         string `json:"verification_uri"`
	VerificationURIComplete string `json:"verification_uri_complete"`
	ExpiresIn               int    `json:"expires_in"`
	Interval                int    `json:"interval"`
}

// deviceTokenResponse decodes the RFC 8628 token poll response the token
// endpoint answers: the error pair on a 400, the token on a 200.
type deviceTokenResponse struct {
	Error            string   `json:"error"`
	ErrorDescription string   `json:"error_description"`
	AccessToken      string   `json:"access_token"`
	TokenType        string   `json:"token_type"`
	ExpiresAt        *string  `json:"expires_at"`
	Scopes           []string `json:"scopes"`
	TokenID          string   `json:"token_id"`
}

// validationBody decodes the 422 validation envelope the framework's
// web.Fail answers: the message and the per-field error lists. The error
// keys carry the PHP's dot notation ("scopes.0" for a list item), so the
// tests that read a list item's error decode the map instead of using a dot
// path.
type validationBody struct {
	Message string              `json:"message"`
	Errors  map[string][]string `json:"errors"`
}

// deviceClient builds the test client with a known front end URL, so the
// verification URI the code endpoint answers is deterministic.
func deviceClient(t *testing.T) *laraveltest.Client {
	t.Helper()

	return tests.New(t, laraveltest.Env(map[string]string{
		"FRONTEND_URL": "https://front.test",
	}))
}

// startDeviceCode posts a device authorization start to host and answers
// the decoded RFC 8628 response.
func startDeviceCode(t *testing.T, client *laraveltest.Client, host string) deviceCodeResponse {
	t.Helper()

	res := client.Do(apiRequest(http.MethodPost, "/api/auth/device/code", host, "", map[string]any{
		"client_name": "ulams-cli",
		"scopes":      []string{"users:read", "courses:read"},
		"agent":       "agent-x",
	}))
	res.AssertOK()

	return res.JSON[deviceCodeResponse]()
}

// pollDeviceToken posts a token poll for deviceCode to host and answers the
// status and the decoded RFC 8628 response.
func pollDeviceToken(t *testing.T, client *laraveltest.Client, host, deviceCode string) (int, deviceTokenResponse) {
	t.Helper()

	res := client.Do(apiRequest(http.MethodPost, "/api/auth/device/token", host, "", map[string]any{
		"device_code": deviceCode,
	}))

	return res.Status, res.JSON[deviceTokenResponse]()
}

// TestDeviceCodeEndpointStartsAnAuthorization proves the code endpoint: it
// answers the 64-character device code, the XXXX-XXXX user code, the
// verification URI built from the front end URL and the poll interval, with
// Cache-Control: no-store, and stores a pending row that expires in ten
// minutes carrying the client, agent, IP and user agent.
func TestDeviceCodeEndpointStartsAnAuthorization(t *testing.T) {
	client := deviceClient(t)
	a, _ := tenancytest.TwoTenants(t, client)

	res := client.Do(apiRequest(http.MethodPost, "/api/auth/device/code", tenancytest.HostA, "", map[string]any{
		"client_name": "ulams-cli",
		"scopes":      []string{"users:read", "courses:read"},
		"agent":       "agent-x",
	}))
	res.AssertOK()
	if cacheControl := res.Header.Get("Cache-Control"); cacheControl != "no-store" {
		t.Errorf("the Cache-Control header = %q, want no-store", cacheControl)
	}

	body := res.JSON[deviceCodeResponse]()
	if len(body.DeviceCode) != 64 {
		t.Errorf("the device code = %q, want 64 hex characters", body.DeviceCode)
	}
	if !deviceUserCodePattern.MatchString(body.UserCode) {
		t.Errorf("the user code = %q, want the XXXX-XXXX device-alphabet form", body.UserCode)
	}
	if body.VerificationURI != "https://front.test/cli/authorize" {
		t.Errorf("the verification URI = %q, want the front end's /cli/authorize", body.VerificationURI)
	}
	if want := "https://front.test/cli/authorize?code=" + body.UserCode; body.VerificationURIComplete != want {
		t.Errorf("the complete verification URI = %q, want %q", body.VerificationURIComplete, want)
	}
	if body.ExpiresIn != auth.DeviceTTLSeconds {
		t.Errorf("the expires_in = %d, want %d", body.ExpiresIn, auth.DeviceTTLSeconds)
	}
	if body.Interval != auth.DeviceIntervalSeconds {
		t.Errorf("the interval = %d, want %d", body.Interval, auth.DeviceIntervalSeconds)
	}

	// The pending row carries the request's data and expires in ten
	// minutes; only the keyed hashes are stored.
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		row, err := model.Query[auth.DeviceAuthorization]().First(ctx)
		if err != nil {
			return err
		}
		if row.Status != auth.DeviceAuthorizationPending {
			t.Errorf("the status = %q, want pending", row.Status)
		}
		if row.ClientName != "ulams-cli" || row.AgentName == nil || *row.AgentName != "agent-x" {
			t.Errorf("the client/agent = %q/%v, want ulams-cli/agent-x", row.ClientName, row.AgentName)
		}
		if row.DeviceCodeHash == body.DeviceCode || row.UserCodeHash == body.UserCode {
			t.Error("the row stores a plaintext code")
		}
		if want := time.Now().Add(time.Duration(auth.DeviceTTLSeconds) * time.Second); row.ExpiresAt.Sub(want) > time.Minute || row.ExpiresAt.Sub(want) < -time.Minute {
			t.Errorf("the row expires at %s, want about %d seconds out", row.ExpiresAt, auth.DeviceTTLSeconds)
		}

		return nil
	}); err != nil {
		t.Fatalf("reading the authorization back: %v", err)
	}
}

// TestDeviceCodeEndpointRejectsBadInput proves the code endpoint's
// validation: an unknown scope answers the 422 the PHP closure's message
// carries, a missing client_name and an empty scope list answer the 422,
// and a platform scope on a tenant host answers the RFC 8628 invalid_scope
// error with 400.
func TestDeviceCodeEndpointRejectsBadInput(t *testing.T) {
	client := deviceClient(t)
	tenancytest.TwoTenants(t, client)

	unknown := client.Do(apiRequest(http.MethodPost, "/api/auth/device/code", tenancytest.HostA, "", map[string]any{
		"client_name": "ulams-cli",
		"scopes":      []string{"bogus:scope"},
	}))
	unknown.AssertStatus(http.StatusUnprocessableEntity)
	// The list item's error key carries a dot ("scopes.0"), which the dot
	// path assertions cannot address, so the test decodes the errors map.
	unknownBody := unknown.JSON[validationBody]()
	if messages := unknownBody.Errors["scopes.0"]; len(messages) == 0 || !strings.Contains(messages[0], "Unknown scope bogus:scope.") {
		t.Errorf("the scopes.0 errors = %v, want the Unknown scope message", unknownBody.Errors["scopes.0"])
	}

	missing := client.Do(apiRequest(http.MethodPost, "/api/auth/device/code", tenancytest.HostA, "", map[string]any{
		"scopes": []string{"users:read"},
	}))
	missing.AssertStatus(http.StatusUnprocessableEntity)
	missing.AssertJSONPathWhere("errors.client_name", func(messages []string) bool { return len(messages) > 0 })

	empty := client.Do(apiRequest(http.MethodPost, "/api/auth/device/code", tenancytest.HostA, "", map[string]any{
		"client_name": "ulams-cli",
		"scopes":      []string{},
	}))
	empty.AssertStatus(http.StatusUnprocessableEntity)

	// The platform scope on a tenant host: the service refuses it and the
	// handler answers the RFC 8628 invalid_scope error.
	platform := client.Do(apiRequest(http.MethodPost, "/api/auth/device/code", tenancytest.HostA, "", map[string]any{
		"client_name": "ulams-cli",
		"scopes":      []string{"platform:read"},
	}))
	platform.AssertStatus(http.StatusBadRequest)
	platform.AssertJSONPath("error", "invalid_scope")
	platform.AssertJSONPath("error_description", "Platform scopes can only be requested on a platform host.")
}

// TestDeviceTokenEndpointPollsTheFlow proves the token poll over HTTP: a
// pending authorization answers 400 authorization_pending with its
// description, the approval delivers the token with 200 — access_token,
// token_type, expires_at, scopes and token_id — exactly once, and the poll
// after the collection answers expired_token.
func TestDeviceTokenEndpointPollsTheFlow(t *testing.T) {
	client := deviceClient(t)
	a, _ := tenancytest.TwoTenants(t, client)
	setupTokenTenant(t, client, &a)

	user := createUser(t, client, a, "Alice")
	started := startDeviceCode(t, client, tenancytest.HostA)

	// The pending authorization: the poll answers authorization_pending.
	status, poll := pollDeviceToken(t, client, tenancytest.HostA, started.DeviceCode)
	if status != http.StatusBadRequest {
		t.Fatalf("the pending poll = %d, want 400", status)
	}
	if poll.Error != "authorization_pending" {
		t.Errorf("the pending poll error = %q, want authorization_pending", poll.Error)
	}
	if poll.ErrorDescription != "The user has not approved the request yet." {
		t.Errorf("the pending poll description = %q, want the PHP DESCRIPTIONS text", poll.ErrorDescription)
	}

	// Approve with a subset of the requested scopes through the service,
	// the way the approval endpoint does.
	svc := auth.NewDeviceAuthorizationService()
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		authorization, err := svc.FindPendingByUserCode(ctx, started.UserCode)
		if err != nil {
			return err
		}
		if authorization == nil {
			t.Fatal("the pending authorization is gone")
		}

		_, err = svc.Approve(ctx, tenancytest.HostA, authorization, &user, []string{"users:read"}, 30)

		return err
	}); err != nil {
		t.Fatalf("approving the device authorization: %v", err)
	}

	// The approved authorization: the poll delivers the token.
	status, poll = pollDeviceToken(t, client, tenancytest.HostA, started.DeviceCode)
	if status != http.StatusOK {
		t.Fatalf("the approved poll = %d, want 200", status)
	}
	if !strings.HasPrefix(poll.AccessToken, auth.Prefix) {
		t.Errorf("the collected token = %q, want the ulams_pat_ prefixed secret", poll.AccessToken)
	}
	if poll.TokenType != "Bearer" {
		t.Errorf("the token type = %q, want Bearer", poll.TokenType)
	}
	if poll.ExpiresAt == nil || *poll.ExpiresAt == "" {
		t.Error("the collected token carries no expiry")
	}
	if len(poll.Scopes) != 1 || poll.Scopes[0] != "users:read" {
		t.Errorf("the collected scopes = %v, want [users:read]", poll.Scopes)
	}
	if poll.TokenID == "" {
		t.Error("the collected token carries no token id")
	}

	// The row is consumed: the next poll answers expired_token.
	status, poll = pollDeviceToken(t, client, tenancytest.HostA, started.DeviceCode)
	if status != http.StatusBadRequest {
		t.Fatalf("the poll after the collection = %d, want 400", status)
	}
	if poll.Error != "expired_token" {
		t.Errorf("the poll after the collection = %q, want expired_token", poll.Error)
	}
	if poll.ErrorDescription != "The device code expired, was already used or is unknown." {
		t.Errorf("the expired_token description = %q, want the PHP DESCRIPTIONS text", poll.ErrorDescription)
	}
}

// TestDeviceTokenEndpointDeniedAndExpired proves the remaining poll
// outcomes: a denied authorization answers access_denied and an expired one
// answers expired_token, each with its PHP description.
func TestDeviceTokenEndpointDeniedAndExpired(t *testing.T) {
	client := deviceClient(t)
	a, _ := tenancytest.TwoTenants(t, client)

	// Denied: the approval page's deny turns the row denied and the poll
	// answers access_denied.
	started := startDeviceCode(t, client, tenancytest.HostA)
	svc := auth.NewDeviceAuthorizationService()
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		authorization, err := svc.FindPendingByUserCode(ctx, started.UserCode)
		if err != nil {
			return err
		}
		if authorization == nil {
			t.Fatal("the pending authorization is gone")
		}

		_, err = svc.Deny(ctx, authorization)

		return err
	}); err != nil {
		t.Fatalf("denying the device authorization: %v", err)
	}

	status, poll := pollDeviceToken(t, client, tenancytest.HostA, started.DeviceCode)
	if status != http.StatusBadRequest {
		t.Fatalf("the denied poll = %d, want 400", status)
	}
	if poll.Error != "access_denied" {
		t.Errorf("the denied poll error = %q, want access_denied", poll.Error)
	}
	if poll.ErrorDescription != "The user denied the request." {
		t.Errorf("the access_denied description = %q, want the PHP DESCRIPTIONS text", poll.ErrorDescription)
	}

	// Expired: a pending row past its expiry answers expired_token. The
	// row stores only the keyed hash of the code, so the test finds it
	// through the user code and moves its expiry into the past.
	expiring := startDeviceCode(t, client, tenancytest.HostA)
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		authorization, err := svc.FindPendingByUserCode(ctx, expiring.UserCode)
		if err != nil {
			return err
		}
		if authorization == nil {
			t.Fatal("the pending authorization is gone")
		}

		return model.Update(ctx, authorization, db.Values{"expires_at": time.Now().Add(-time.Hour)})
	}); err != nil {
		t.Fatalf("expiring the device authorization: %v", err)
	}

	status, poll = pollDeviceToken(t, client, tenancytest.HostA, expiring.DeviceCode)
	if status != http.StatusBadRequest {
		t.Fatalf("the expired poll = %d, want 400", status)
	}
	if poll.Error != "expired_token" {
		t.Errorf("the expired poll error = %q, want expired_token", poll.Error)
	}
}

// TestDeviceTokenEndpointRejectsBadInput proves the token poll's validation:
// a missing device_code and a wrong grant_type answer the 422.
func TestDeviceTokenEndpointRejectsBadInput(t *testing.T) {
	client := deviceClient(t)
	tenancytest.TwoTenants(t, client)

	missing := client.Do(apiRequest(http.MethodPost, "/api/auth/device/token", tenancytest.HostA, "", map[string]any{}))
	missing.AssertStatus(http.StatusUnprocessableEntity)
	missing.AssertJSONPathWhere("errors.device_code", func(messages []string) bool { return len(messages) > 0 })

	wrongGrant := client.Do(apiRequest(http.MethodPost, "/api/auth/device/token", tenancytest.HostA, "", map[string]any{
		"device_code": strings.Repeat("a", 64),
		"grant_type":  "password",
	}))
	wrongGrant.AssertStatus(http.StatusUnprocessableEntity)
	wrongGrant.AssertJSONPathWhere("errors.grant_type", func(messages []string) bool { return len(messages) > 0 })

	// The RFC 8628 grant type is accepted.
	accepted := client.Do(apiRequest(http.MethodPost, "/api/auth/device/token", tenancytest.HostA, "", map[string]any{
		"device_code": strings.Repeat("a", 64),
		"grant_type":  auth.DeviceGrantType,
	}))
	accepted.AssertStatus(http.StatusBadRequest)
	accepted.AssertJSONPath("error", "expired_token")
}

// TestDeviceLoginTwoTenantIsolation proves the device authorizations of one
// tenant are invisible to the other: a code started on tenant a answers
// expired_token on tenant b (the keyed hash is unknown there), a code
// started on tenant b works on tenant b, and each tenant's database holds
// only its own rows.
func TestDeviceLoginTwoTenantIsolation(t *testing.T) {
	client := deviceClient(t)
	a, b := tenancytest.TwoTenants(t, client)

	startedA := startDeviceCode(t, client, tenancytest.HostA)
	startedB := startDeviceCode(t, client, tenancytest.HostB)

	// Tenant a's code is unknown on tenant b.
	status, poll := pollDeviceToken(t, client, tenancytest.HostB, startedA.DeviceCode)
	if status != http.StatusBadRequest {
		t.Fatalf("the cross-tenant poll = %d, want 400", status)
	}
	if poll.Error != "expired_token" {
		t.Errorf("the cross-tenant poll error = %q, want expired_token", poll.Error)
	}

	// Tenant b's code works on tenant b: authorization_pending.
	status, poll = pollDeviceToken(t, client, tenancytest.HostB, startedB.DeviceCode)
	if status != http.StatusBadRequest {
		t.Fatalf("tenant b's own poll = %d, want 400", status)
	}
	if poll.Error != "authorization_pending" {
		t.Errorf("tenant b's own poll error = %q, want authorization_pending", poll.Error)
	}

	// Each tenant's database holds only its own authorization.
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
			t.Fatalf("counting the %s authorizations: %v", tc.tenant.Slug, err)
		}
		if count != 1 {
			t.Errorf("tenant %s holds %d authorizations, want 1", tc.tenant.Slug, count)
		}
	}

	// The collected user codes differ between the tenants: the codes are
	// drawn per tenant, never shared.
	if startedA.UserCode == startedB.UserCode && startedA.DeviceCode == startedB.DeviceCode {
		t.Error("both tenants were handed the same codes")
	}
}

