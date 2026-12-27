package auth_test

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/webtest"

	"app/auth"
	"app/tenancy"
	"app/tenancy/tenancytest"
)

// This file ports api/packages/auth/tests/API/DeviceLoginApiTest.php (291
// lines, 18 methods) 1:1: the RFC 8628 device login flow of ADR 0075 — the
// authorization start, the keyed-hash storage, the code validation and its
// per-IP throttle, the poll errors, the full approve-then-collect flow, the
// scope intersection, the denial, the ten-minute expiry, the uncollected
// token revocation, the prune command, the forgiving user-code matching, the
// login requirement, the per-user approval throttle, the expiry validation,
// the cross-tenant code isolation and the meta announcement. It shares the
// device helpers of handlers_device_public_test.go (deviceClient,
// pollDeviceToken) and handlers_device_approval_test.go (showDeviceRequest,
// approveDeviceRequest, denyDeviceRequest, the envelopes) and the role-user
// and mint helpers of tests_scoped_tokens_test.go.
//
// The PHP setUp rewrites app.frontend_url to https://coffee.app.example; the
// Go deviceClient carries FRONTEND_URL=https://front.test, so the
// verification-URI assertions name that host (see
// port/packages/auth/deviations.md). The PHP later() helper moves the test
// clock; the Go port moves it through client.Travel, which accumulates the
// way the PHP setTestNow(now()->addSeconds(…)) does. The PHP makeInstructor
// assigns the TUTOR role (CreatesUsers), so the port uses the tutor role.

// deviceStartStartScopes is the PHP start() default scope list.
var deviceStartScopes = []string{"courses:write", "builder:write"}

// deviceStart posts a device authorization start for scopes to host with the
// PHP start() client name and answers the decoded RFC 8628 response.
func deviceStart(t *testing.T, client *laraveltest.Client, host string, scopes []string) deviceCodeResponse {
	t.Helper()

	res := deviceCodePost(t, client, host, map[string]any{
		"client_name": "ulams-cli on mateusz-mbp",
		"scopes":      scopes,
	})
	res.AssertOK()

	return res.JSON[deviceCodeResponse]()
}

// deviceCodePost posts the device authorization start body to host and
// answers the response without asserting.
func deviceCodePost(t *testing.T, client *laraveltest.Client, host string, body map[string]any) *webtest.Response {
	t.Helper()

	return client.Do(apiRequest(http.MethodPost, "/api/auth/device/code", host, "", body))
}

// deviceLater moves the test clock forward by the seconds, the PHP later()
// helper's Carbon::setTestNow(now()->addSeconds($seconds)).
func deviceLater(t *testing.T, client *laraveltest.Client, seconds int) {
	t.Helper()

	client.Travel(time.Duration(seconds) * time.Second)
}

// deviceExpire moves every device authorization row of the tenant's expiry to
// before, the way the PHP test's later() moves the clock past the ten-minute
// lifetime. The Go DeviceAuthorization.IsExpired reads the wall clock — the
// framework's test clock does not reach it — so the port moves the stored
// expiry instead of the clock (see port/packages/auth/deviations.md).
func deviceExpire(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, before time.Time) {
	t.Helper()

	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		_, err := model.Query[auth.DeviceAuthorization]().Update(ctx, db.Values{"expires_at": before})
		return err
	}); err != nil {
		t.Fatalf("expiring the device authorizations: %v", err)
	}
}

// deviceFirstRow answers the tenant's first device authorization row.
func deviceFirstRow(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant) auth.DeviceAuthorization {
	t.Helper()

	var row auth.DeviceAuthorization
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		var err error
		row, err = model.Query[auth.DeviceAuthorization]().First(ctx)
		return err
	}); err != nil {
		t.Fatalf("reading the device authorization: %v", err)
	}

	return row
}

// TestCodeResponseFollowsRfc8628 ports
// DeviceLoginApiTest::testCodeResponseFollowsRfc8628: the start answers the
// device-alphabet user code, the 600-second expiry, the 5-second interval,
// the verification URIs built from the front end URL and the 64-character
// device code, and the response carries exactly the RFC 8628 keys.
func TestCodeResponseFollowsRfc8628(t *testing.T) {
	client := deviceClient(t)
	tenancytest.TwoTenants(t, client)

	res := deviceCodePost(t, client, tenancytest.HostA, map[string]any{
		"client_name": "ulams-cli on mateusz-mbp",
		"scopes":      deviceStartScopes,
	})
	res.AssertOK()

	body := res.JSON[deviceCodeResponse]()
	if !deviceUserCodePattern.MatchString(body.UserCode) {
		t.Errorf("the user code = %q, want the XXXX-XXXX device-alphabet form", body.UserCode)
	}
	if body.ExpiresIn != 600 {
		t.Errorf("the expires_in = %d, want 600", body.ExpiresIn)
	}
	if body.Interval != 5 {
		t.Errorf("the interval = %d, want 5", body.Interval)
	}
	if body.VerificationURI != "https://front.test/cli/authorize" {
		t.Errorf("the verification URI = %q, want the front end's /cli/authorize", body.VerificationURI)
	}
	if want := "https://front.test/cli/authorize?code=" + body.UserCode; body.VerificationURIComplete != want {
		t.Errorf("the complete verification URI = %q, want %q", body.VerificationURIComplete, want)
	}
	if len(body.DeviceCode) != 64 {
		t.Errorf("the device code = %q, want 64 characters", body.DeviceCode)
	}

	// The response carries exactly the RFC 8628 keys, sorted.
	raw := res.JSON[map[string]any]()
	names := make([]string, 0, len(raw))
	for name := range raw {
		names = append(names, name)
	}
	slices.Sort(names)
	want := []string{"device_code", "expires_in", "interval", "user_code", "verification_uri", "verification_uri_complete"}
	if !slices.Equal(names, want) {
		t.Errorf("the response keys = %v, want %v", names, want)
	}
}

// TestCodesAreStoredOnlyAsKeyedHashes ports
// DeviceLoginApiTest::testCodesAreStoredOnlyAsKeyedHashes: the database keeps
// only the HMAC-SHA256 keyed hashes of the codes — never the plaintext — and
// the pending row carries the normalized scopes and the ten-minute expiry.
func TestCodesAreStoredOnlyAsKeyedHashes(t *testing.T) {
	client := deviceClient(t)
	a, _ := tenancytest.TwoTenants(t, client)

	res := deviceCodePost(t, client, tenancytest.HostA, map[string]any{
		"client_name": "ulams-cli on mateusz-mbp",
		"scopes":      deviceStartScopes,
	})
	res.AssertOK()
	started := res.JSON[deviceCodeResponse]()

	var (
		rows   []auth.DeviceAuthorization
		appKey string
	)
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		rows, err = model.Query[auth.DeviceAuthorization]().Get(ctx)
		appKey = config.From(ctx).App.Key

		return err
	}); err != nil {
		t.Fatalf("reading the device authorizations: %v", err)
	}

	dump, _ := json.Marshal(rows)
	if strings.Contains(string(dump), started.DeviceCode) {
		t.Error("the device_authorizations dump carries the plaintext device code")
	}
	if strings.Contains(string(dump), strings.ReplaceAll(started.UserCode, "-", "")) {
		t.Error("the device_authorizations dump carries the plaintext user code")
	}

	row := rows[0]
	mac := hmac.New(sha256.New, []byte(appKey))
	mac.Write([]byte(started.DeviceCode))
	if row.DeviceCodeHash != hex.EncodeToString(mac.Sum(nil)) {
		t.Errorf("the device_code_hash = %q, want the keyed HMAC of the device code", row.DeviceCodeHash)
	}
	if row.Status != auth.DeviceAuthorizationPending {
		t.Errorf("the status = %q, want pending", row.Status)
	}
	if strings.Join(row.RequestedScopes.V, ",") != "builder:write,courses:write" {
		t.Errorf("the requested_scopes = %v, want [builder:write courses:write]", row.RequestedScopes.V)
	}

	// The row expires in ten minutes (the PHP's 2-second delta).
	if delta := row.ExpiresAt.Sub(client.Now().Add(600 * time.Second)); delta > 2*time.Second || delta < -2*time.Second {
		t.Errorf("the row expires at %s, want about 600 seconds out (delta %s)", row.ExpiresAt, delta)
	}
}

// TestCodeValidation ports DeviceLoginApiTest::testCodeValidation: the start
// validates the client name and the scopes, refuses a platform scope on a
// tenant host with the RFC 8628 invalid_scope error, and strips the HTML
// tags from the client name while storing the agent name.
func TestCodeValidation(t *testing.T) {
	client := deviceClient(t)
	a, _ := tenancytest.TwoTenants(t, client)

	deviceCodePost(t, client, tenancytest.HostA, map[string]any{
		"scopes": []string{"courses:read"},
	}).AssertStatus(http.StatusUnprocessableEntity)
	deviceCodePost(t, client, tenancytest.HostA, map[string]any{
		"client_name": "x", "scopes": []any{},
	}).AssertStatus(http.StatusUnprocessableEntity)
	deviceCodePost(t, client, tenancytest.HostA, map[string]any{
		"client_name": "x", "scopes": []string{"nope:read"},
	}).AssertStatus(http.StatusUnprocessableEntity)

	platform := deviceCodePost(t, client, tenancytest.HostA, map[string]any{
		"client_name": "x", "scopes": []string{"platform:read"},
	})
	platform.AssertStatus(http.StatusBadRequest)
	platform.AssertJSONPath("error", "invalid_scope")

	ok := deviceCodePost(t, client, tenancytest.HostA, map[string]any{
		"client_name": "<b>x</b>", "scopes": []string{"@author"}, "agent": "claude-code",
	})
	ok.AssertOK()

	row := deviceFirstRow(t, client, a)
	if row.ClientName != "x" {
		t.Errorf("the client_name = %q, want x (the HTML tags stripped)", row.ClientName)
	}
	if row.AgentName == nil || *row.AgentName != "claude-code" {
		t.Errorf("the agent_name = %v, want claude-code", row.AgentName)
	}
}

// TestCodeEndpointIsThrottledPerIp ports
// DeviceLoginApiTest::testCodeEndpointIsThrottledPerIp: ten starts per minute
// per IP pass; the eleventh answers the 429.
func TestCodeEndpointIsThrottledPerIp(t *testing.T) {
	client := deviceClient(t)
	tenancytest.TwoTenants(t, client)

	for i := 0; i < 10; i++ {
		deviceCodePost(t, client, tenancytest.HostA, map[string]any{
			"client_name": "x", "scopes": []string{"courses:read"},
		}).AssertOK()
	}

	deviceCodePost(t, client, tenancytest.HostA, map[string]any{
		"client_name": "x", "scopes": []string{"courses:read"},
	}).AssertStatus(http.StatusTooManyRequests)
}

// TestPollingDoesNotUseUpTheCodeBudget ports
// DeviceLoginApiTest::testPollingDoesNotUseUpTheCodeBudget: the token polls
// carry their own throttle; thirty of them leave the code endpoint's budget
// untouched.
func TestPollingDoesNotUseUpTheCodeBudget(t *testing.T) {
	client := deviceClient(t)
	tenancytest.TwoTenants(t, client)

	started := deviceStart(t, client, tenancytest.HostA, deviceStartScopes)

	for i := 0; i < 30; i++ {
		status, _ := pollDeviceToken(t, client, tenancytest.HostA, started.DeviceCode)
		if status != http.StatusBadRequest {
			t.Fatalf("the poll %d = %d, want 400", i, status)
		}
	}

	for i := 0; i < 8; i++ {
		deviceCodePost(t, client, tenancytest.HostA, map[string]any{
			"client_name": "x", "scopes": []string{"courses:read"},
		}).AssertOK()
	}
}

// TestPollingErrorsAreRfcErrorsWithHttp400 ports
// DeviceLoginApiTest::testPollingErrorsAreRfcErrorsWithHttp400: the pending
// poll answers authorization_pending, the second poll within the interval
// answers slow_down, the poll after the interval answers
// authorization_pending again, the unknown code answers expired_token and the
// malformed polls answer the 422.
func TestPollingErrorsAreRfcErrorsWithHttp400(t *testing.T) {
	client := deviceClient(t)
	tenancytest.TwoTenants(t, client)

	started := deviceStart(t, client, tenancytest.HostA, deviceStartScopes)

	status, poll := pollDeviceToken(t, client, tenancytest.HostA, started.DeviceCode)
	if status != http.StatusBadRequest || poll.Error != "authorization_pending" {
		t.Errorf("the first poll = %d %q, want 400 authorization_pending", status, poll.Error)
	}

	status, poll = pollDeviceToken(t, client, tenancytest.HostA, started.DeviceCode)
	if status != http.StatusBadRequest || poll.Error != "slow_down" {
		t.Errorf("the second poll = %d %q, want 400 slow_down", status, poll.Error)
	}

	deviceLater(t, client, 6)

	status, poll = pollDeviceToken(t, client, tenancytest.HostA, started.DeviceCode)
	if status != http.StatusBadRequest || poll.Error != "authorization_pending" {
		t.Errorf("the poll after the interval = %d %q, want 400 authorization_pending", status, poll.Error)
	}

	status, poll = pollDeviceToken(t, client, tenancytest.HostA, strings.Repeat("a", 64))
	if status != http.StatusBadRequest || poll.Error != "expired_token" {
		t.Errorf("the unknown code poll = %d %q, want 400 expired_token", status, poll.Error)
	}

	client.Do(apiRequest(http.MethodPost, "/api/auth/device/token", tenancytest.HostA, "", map[string]any{})).
		AssertStatus(http.StatusUnprocessableEntity)
	client.Do(apiRequest(http.MethodPost, "/api/auth/device/token", tenancytest.HostA, "", map[string]any{
		"device_code": "x", "grant_type": "password",
	})).AssertStatus(http.StatusUnprocessableEntity)
}

// TestFullFlowApproveThenOneShotToken ports
// DeviceLoginApiTest::testFullFlowApproveThenOneShotToken: the instructor
// reads the pending request, approves a subset of the scopes with a 30-day
// lifetime, the CLI collects the one-shot scoped token, the row keeps no
// credential afterwards, and the token is a real scoped token of the
// approver — visible in the token list under the client name.
func TestFullFlowApproveThenOneShotToken(t *testing.T) {
	client := deviceClient(t)
	a, _ := tenancytest.TwoTenants(t, client)
	setupScopedTokensTenant(t, client, &a)

	user, loginUser := makeRoleUser(t, client, a, "Morgan", "morgan@a.test", "tutor")
	started := deviceStart(t, client, tenancytest.HostA, []string{"courses:write", "builder:write", "reports:read"})
	code := started.UserCode

	// The pending request's details.
	show := showDeviceRequest(t, client, tenancytest.HostA, code, loginUser)
	show.AssertOK()
	showBody := show.JSON[deviceRequestEnvelope]()
	if showBody.Data.ClientName != "ulams-cli on mateusz-mbp" {
		t.Errorf("the client_name = %q", showBody.Data.ClientName)
	}
	if strings.Join(showBody.Data.RequestedScopes, ",") != "builder:write,courses:write,reports:read" {
		t.Errorf("the requested_scopes = %v", showBody.Data.RequestedScopes)
	}
	if strings.Join(ints(showBody.Data.ExpiryOptionsDays), ",") != "7,30,90" {
		t.Errorf("the expiry_options_days = %v, want [7 30 90]", showBody.Data.ExpiryOptionsDays)
	}
	if showBody.Data.DefaultExpiresInDays != 90 {
		t.Errorf("the default_expires_in_days = %d, want 90", showBody.Data.DefaultExpiresInDays)
	}
	if showBody.Data.MaxExpiresInDays != 365 {
		t.Errorf("the max_expires_in_days = %d, want 365", showBody.Data.MaxExpiresInDays)
	}
	if showBody.Data.UserCode != code {
		t.Errorf("the user_code = %q, want %q", showBody.Data.UserCode, code)
	}
	if showBody.Data.IP == nil || *showBody.Data.IP == "" {
		t.Error("the data.ip is null, want the start's IP")
	}

	// The poll while pending.
	status, poll := pollDeviceToken(t, client, tenancytest.HostA, started.DeviceCode)
	if status != http.StatusBadRequest || poll.Error != "authorization_pending" {
		t.Fatalf("the pending poll = %d %q, want 400 authorization_pending", status, poll.Error)
	}

	// The approval with a subset of the scopes and a 30-day lifetime.
	approval := approveDeviceRequest(t, client, tenancytest.HostA, code, loginUser, map[string]any{
		"scopes":          []string{"courses:write", "reports:read"},
		"expires_in_days": 30,
	})
	approval.AssertOK()
	approvalBody := approval.JSON[deviceApprovalEnvelope]()
	if approvalBody.Data.Status != auth.DeviceAuthorizationApproved {
		t.Errorf("the status = %q, want approved", approvalBody.Data.Status)
	}
	if strings.Join(approvalBody.Data.Scopes, ",") != "courses:write,reports:read" {
		t.Errorf("the approved scopes = %v", approvalBody.Data.Scopes)
	}

	// The collection: the one-shot scoped token.
	deviceLater(t, client, 6)
	status, poll = pollDeviceToken(t, client, tenancytest.HostA, started.DeviceCode)
	if status != http.StatusOK {
		t.Fatalf("the collection poll = %d, want 200", status)
	}
	if !strings.HasPrefix(poll.AccessToken, auth.Prefix) {
		t.Errorf("the access_token = %q, want the ulams_pat_ prefix", poll.AccessToken)
	}
	if poll.TokenType != "Bearer" {
		t.Errorf("the token_type = %q, want Bearer", poll.TokenType)
	}
	if strings.Join(poll.Scopes, ",") != "courses:write,reports:read" {
		t.Errorf("the collected scopes = %v", poll.Scopes)
	}
	if poll.ExpiresAt == nil || *poll.ExpiresAt == "" {
		t.Fatal("the collected token carries no expiry")
	}
	expiresAt, err := time.Parse(time.RFC3339, *poll.ExpiresAt)
	if err != nil {
		t.Fatalf("parsing the expires_at %q: %v", *poll.ExpiresAt, err)
	}
	if days := expiresAt.Sub(client.Now()).Hours() / 24; days < 29 || days > 31 {
		t.Errorf("the token lives %.1f days, want about 30", days)
	}
	if poll.TokenID == "" {
		t.Error("the token_id is empty, want the minted token's id")
	}

	// The one-shot token is kept aside: the poll below reassigns poll with
	// the expired_token answer, which carries no credential.
	collectedToken := poll.AccessToken
	collectedTokenID := poll.TokenID

	// Collected once; the row keeps no credential afterwards.
	row := deviceFirstRow(t, client, a)
	if row.Status != auth.DeviceAuthorizationConsumed {
		t.Errorf("the row status = %q, want consumed", row.Status)
	}
	if row.AccessTokenEncrypted != nil {
		t.Error("the consumed row keeps the encrypted credential")
	}

	deviceLater(t, client, 6)
	status, poll = pollDeviceToken(t, client, tenancytest.HostA, started.DeviceCode)
	if status != http.StatusBadRequest || poll.Error != "expired_token" {
		t.Errorf("the poll after the collection = %d %q, want 400 expired_token", status, poll.Error)
	}

	// The token is a real scoped token of the approver.
	me := client.Do(apiRequest(http.MethodGet, "/api/auth/tokens/current", tenancytest.HostA, "Bearer "+collectedToken, nil))
	me.AssertOK()
	me.AssertJSONPath("data.user.id", user.ID)
	me.AssertJSONPath("data.scopes.0", "courses:write")
	me.AssertJSONPath("data.created_via", "device")
	me.AssertJSONPath("data.kind", "cli")

	// …visible in the token list under the client name.
	list := client.Do(apiRequest(http.MethodGet, "/api/auth/tokens", tenancytest.HostA, "Bearer "+loginUser, nil))
	list.AssertOK()
	listEnvelope := list.JSON[tokenListEnvelope]()
	if len(listEnvelope.Data) != 1 {
		t.Fatalf("the token list = %d tokens, want 1", len(listEnvelope.Data))
	}
	if got, _ := listEnvelope.Data[0]["id"].(string); got != collectedTokenID {
		t.Errorf("the listed id = %v, want %v", listEnvelope.Data[0]["id"], collectedTokenID)
	}
	if got, _ := listEnvelope.Data[0]["created_via"].(string); got != "device" {
		t.Errorf("the listed created_via = %v, want device", listEnvelope.Data[0]["created_via"])
	}
	if got, _ := listEnvelope.Data[0]["name"].(string); got != "ulams-cli on mateusz-mbp" {
		t.Errorf("the listed name = %v, want the client name", listEnvelope.Data[0]["name"])
	}
}

// TestApprovedScopesAreIntersectedWithRequested ports
// DeviceLoginApiTest::testApprovedScopesAreIntersectedWithRequested: a
// non-intersecting approval answers the 422, the intersecting one answers the
// intersection, and the @admin preset's expansion intersects like any other.
func TestApprovedScopesAreIntersectedWithRequested(t *testing.T) {
	client := deviceClient(t)
	a, _ := tenancytest.TwoTenants(t, client)
	setupScopedTokensTenant(t, client, &a)

	_, loginUser := makeRoleUser(t, client, a, "Morgan", "morgan@a.test", "tutor")

	started := deviceStart(t, client, tenancytest.HostA, []string{"courses:read"})

	approveDeviceRequest(t, client, tenancytest.HostA, started.UserCode, loginUser, map[string]any{
		"scopes": []string{"users:read", "settings:write"},
	}).AssertStatus(http.StatusUnprocessableEntity)

	intersect := approveDeviceRequest(t, client, tenancytest.HostA, started.UserCode, loginUser, map[string]any{
		"scopes": []string{"courses:write", "courses:read", "users:read"},
	})
	intersect.AssertOK()
	if body := intersect.JSON[deviceApprovalEnvelope](); strings.Join(body.Data.Scopes, ",") != "courses:read" {
		t.Errorf("the approved scopes = %v, want [courses:read]", body.Data.Scopes)
	}

	star := deviceStart(t, client, tenancytest.HostA, []string{"@admin"})
	starApprove := approveDeviceRequest(t, client, tenancytest.HostA, star.UserCode, loginUser, map[string]any{
		"scopes": []string{"courses:read"},
	})
	starApprove.AssertOK()
	if body := starApprove.JSON[deviceApprovalEnvelope](); strings.Join(body.Data.Scopes, ",") != "courses:read" {
		t.Errorf("the @admin approved scopes = %v, want [courses:read]", body.Data.Scopes)
	}
}

// TestDenyAnswersAccessDenied ports DeviceLoginApiTest::testDenyAnswersAccessDenied:
// the denial answers the denied status, the poll answers access_denied, a
// later approve answers the 404 and no token meta row was minted.
func TestDenyAnswersAccessDenied(t *testing.T) {
	client := deviceClient(t)
	a, _ := tenancytest.TwoTenants(t, client)
	setupScopedTokensTenant(t, client, &a)

	_, loginUser := makeRoleUser(t, client, a, "Sam", "sam@a.test", "student")
	started := deviceStart(t, client, tenancytest.HostA, deviceStartScopes)

	denied := denyDeviceRequest(t, client, tenancytest.HostA, started.UserCode, loginUser)
	denied.AssertOK()
	if body := denied.JSON[deviceApprovalEnvelope](); body.Data.Status != auth.DeviceAuthorizationDenied {
		t.Errorf("the status = %q, want denied", body.Data.Status)
	}

	deviceLater(t, client, 6)
	status, poll := pollDeviceToken(t, client, tenancytest.HostA, started.DeviceCode)
	if status != http.StatusBadRequest || poll.Error != "access_denied" {
		t.Errorf("the denied poll = %d %q, want 400 access_denied", status, poll.Error)
	}

	approveDeviceRequest(t, client, tenancytest.HostA, started.UserCode, loginUser, map[string]any{
		"scopes": []string{"courses:write"},
	}).AssertNotFound()

	var count int
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		count, err = model.Query[auth.ApiTokenMeta]().Count(ctx)
		return err
	}); err != nil {
		t.Fatalf("counting the token meta rows: %v", err)
	}
	if count != 0 {
		t.Errorf("the api_token_meta rows = %d, want 0", count)
	}
}

// TestCodesExpireAfterTenMinutes ports
// DeviceLoginApiTest::testCodesExpireAfterTenMinutes: past the ten-minute
// expiry the show and the approve answer the 404 and the poll answers
// expired_token.
func TestCodesExpireAfterTenMinutes(t *testing.T) {
	client := deviceClient(t)
	a, _ := tenancytest.TwoTenants(t, client)
	setupScopedTokensTenant(t, client, &a)

	_, loginUser := makeRoleUser(t, client, a, "Sam", "sam@a.test", "student")
	started := deviceStart(t, client, tenancytest.HostA, deviceStartScopes)

	deviceExpire(t, client, a, time.Now().Add(-time.Hour))

	showDeviceRequest(t, client, tenancytest.HostA, started.UserCode, loginUser).AssertNotFound()
	approveDeviceRequest(t, client, tenancytest.HostA, started.UserCode, loginUser, map[string]any{
		"scopes": []string{"courses:write"},
	}).AssertNotFound()

	status, poll := pollDeviceToken(t, client, tenancytest.HostA, started.DeviceCode)
	if status != http.StatusBadRequest || poll.Error != "expired_token" {
		t.Errorf("the expired poll = %d %q, want 400 expired_token", status, poll.Error)
	}
}

// TestAnApprovedTokenThatIsNotCollectedInTimeIsRevoked ports
// DeviceLoginApiTest::testAnApprovedTokenThatIsNotCollectedInTimeIsRevoked:
// the poll past the expiry revokes the approved token nobody collected and
// the row keeps no credential.
func TestAnApprovedTokenThatIsNotCollectedInTimeIsRevoked(t *testing.T) {
	client := deviceClient(t)
	a, _ := tenancytest.TwoTenants(t, client)
	setupScopedTokensTenant(t, client, &a)

	_, loginUser := makeRoleUser(t, client, a, "Sam", "sam@a.test", "student")
	started := deviceStart(t, client, tenancytest.HostA, []string{"learner:read"})

	approveDeviceRequest(t, client, tenancytest.HostA, started.UserCode, loginUser, map[string]any{
		"scopes": []string{"learner:read"},
	}).AssertOK()

	tokenID := deviceFirstRow(t, client, a).TokenID
	if tokenID == nil || *tokenID == "" {
		t.Fatal("the approved row carries no token id")
	}

	deviceExpire(t, client, a, time.Now().Add(-time.Hour))

	status, poll := pollDeviceToken(t, client, tenancytest.HostA, started.DeviceCode)
	if status != http.StatusBadRequest || poll.Error != "expired_token" {
		t.Fatalf("the expired poll = %d %q, want 400 expired_token", status, poll.Error)
	}

	// The uncollected token is revoked and the row keeps no credential.
	var revoked bool
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		meta, err := auth.NewPersonalAccessTokenService().Find(ctx, *tokenID)
		if err != nil {
			return err
		}
		if meta == nil || meta.Token == nil {
			t.Fatal("the token meta row is gone")
		}
		revoked = meta.Token.Revoked

		return nil
	}); err != nil {
		t.Fatalf("finding the token: %v", err)
	}
	if !revoked {
		t.Error("the uncollected token is not revoked")
	}
	if row := deviceFirstRow(t, client, a); row.AccessTokenEncrypted != nil {
		t.Error("the expired row keeps the encrypted credential")
	}
}

// TestPruneRevokesUncollectedTokensAndDeletesOldRows ports
// DeviceLoginApiTest::testPruneRevokesUncollectedTokensAndDeletesOldRows: the
// prune command revokes the approved token nobody collected, marks the
// expired rows and, past the retention, deletes them.
func TestPruneRevokesUncollectedTokensAndDeletesOldRows(t *testing.T) {
	client := deviceClient(t)
	a, _ := tenancytest.TwoTenants(t, client)
	setupScopedTokensTenant(t, client, &a)

	_, loginUser := makeRoleUser(t, client, a, "Sam", "sam@a.test", "student")
	started := deviceStart(t, client, tenancytest.HostA, []string{"learner:read"})

	approveDeviceRequest(t, client, tenancytest.HostA, started.UserCode, loginUser, map[string]any{
		"scopes": []string{"learner:read"},
	}).AssertOK()

	tokenID := deviceFirstRow(t, client, a).TokenID
	if tokenID == nil || *tokenID == "" {
		t.Fatal("the approved row carries no token id")
	}

	deviceStart(t, client, tenancytest.HostA, deviceStartScopes) // stays pending

	deviceExpire(t, client, a, time.Now().Add(-time.Hour))
	runAuthCommand(t, client, a, &auth.PruneDeviceAuthorizationsCommand{}, "")

	var revoked bool
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		meta, err := auth.NewPersonalAccessTokenService().Find(ctx, *tokenID)
		if err != nil {
			return err
		}
		if meta == nil || meta.Token == nil {
			t.Fatal("the token meta row is gone")
		}
		revoked = meta.Token.Revoked

		return nil
	}); err != nil {
		t.Fatalf("finding the token: %v", err)
	}
	if !revoked {
		t.Error("the pruned uncollected token is not revoked")
	}

	var rows []auth.DeviceAuthorization
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		rows, err = model.Query[auth.DeviceAuthorization]().Get(ctx)
		return err
	}); err != nil {
		t.Fatalf("reading the device authorizations: %v", err)
	}
	statuses := make([]string, 0, len(rows))
	for _, row := range rows {
		statuses = append(statuses, row.Status)
	}
	slices.Sort(statuses)
	if !slices.Equal(statuses, []string{"expired", "expired"}) {
		t.Errorf("the row statuses = %v, want [expired expired]", statuses)
	}

	deviceExpire(t, client, a, time.Now().Add(-48*time.Hour))
	runAuthCommand(t, client, a, &auth.PruneDeviceAuthorizationsCommand{}, "")

	var count int
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		count, err = model.Query[auth.DeviceAuthorization]().Count(ctx)
		return err
	}); err != nil {
		t.Fatalf("counting the device authorizations: %v", err)
	}
	if count != 0 {
		t.Errorf("the device authorization rows = %d, want 0", count)
	}
}

// TestUserCodesAreMatchedForgivingly ports
// DeviceLoginApiTest::testUserCodesAreMatchedForgivingly: the user code
// matches case-insensitively and without the dash; the spaces are not valid
// route characters and the unknown code answers the 404.
func TestUserCodesAreMatchedForgivingly(t *testing.T) {
	client := deviceClient(t)
	a, _ := tenancytest.TwoTenants(t, client)
	setupScopedTokensTenant(t, client, &a)

	_, loginUser := makeRoleUser(t, client, a, "Sam", "sam@a.test", "student")
	started := deviceStart(t, client, tenancytest.HostA, deviceStartScopes)

	typed := strings.ToLower(strings.ReplaceAll(started.UserCode, "-", " "))
	client.Do(apiRequest(http.MethodGet, "/api/auth/device/requests/"+url.PathEscape(typed), tenancytest.HostA, "Bearer "+loginUser, nil)).
		AssertNotFound()

	showDeviceRequest(t, client, tenancytest.HostA, strings.ToLower(started.UserCode), loginUser).AssertOK()
	showDeviceRequest(t, client, tenancytest.HostA, strings.ReplaceAll(started.UserCode, "-", ""), loginUser).AssertOK()
	showDeviceRequest(t, client, tenancytest.HostA, "AAAA-AAAA", loginUser).AssertNotFound()
}

// TestApprovalNeedsALoginAndNeverWorksWithAScopedToken ports
// DeviceLoginApiTest::testApprovalNeedsALoginAndNeverWorksWithAScopedToken:
// the guest is refused with the 401 and the scoped token — even a '*' one —
// with the 403 scope_forbidden; the row stays pending.
func TestApprovalNeedsALoginAndNeverWorksWithAScopedToken(t *testing.T) {
	client := deviceClient(t)
	a, _ := tenancytest.TwoTenants(t, client)
	setupScopedTokensTenant(t, client, &a)

	user, _ := makeRoleUser(t, client, a, "Morgan", "morgan@a.test", "tutor")
	started := deviceStart(t, client, tenancytest.HostA, deviceStartScopes)
	uri := "/api/auth/device/requests/" + started.UserCode

	client.Do(apiRequest(http.MethodGet, uri, tenancytest.HostA, "", nil)).AssertUnauthorized()
	client.Do(apiRequest(http.MethodPost, uri+"/approve", tenancytest.HostA, "", map[string]any{
		"scopes": []string{"courses:write"},
	})).AssertUnauthorized()
	client.Do(apiRequest(http.MethodPost, uri+"/deny", tenancytest.HostA, "", nil)).AssertUnauthorized()

	secret, _ := mint(t, client, a, &user, []string{"*"}, 30)
	scoped := client.Do(apiRequest(http.MethodPost, uri+"/approve", tenancytest.HostA, "Bearer "+secret, map[string]any{
		"scopes": []string{"courses:write"},
	}))
	scoped.AssertStatus(http.StatusForbidden)
	scoped.AssertJSONPath("error", "scope_forbidden")

	if row := deviceFirstRow(t, client, a); row.Status != auth.DeviceAuthorizationPending {
		t.Errorf("the row status = %q, want pending", row.Status)
	}
}

// TestApprovalIsThrottledPerUser ports
// DeviceLoginApiTest::testApprovalIsThrottledPerUser: the approval routes are
// throttled per user — five requests per minute, the bucket keyed by the
// signed-in user, so another user's budget is untouched.
func TestApprovalIsThrottledPerUser(t *testing.T) {
	client := deviceClient(t)
	a, _ := tenancytest.TwoTenants(t, client)
	setupScopedTokensTenant(t, client, &a)

	_, loginA := makeRoleUser(t, client, a, "Sam", "sam@a.test", "student")
	_, loginB := makeRoleUser(t, client, a, "Other", "other@a.test", "student")

	for i := 0; i < 5; i++ {
		showDeviceRequest(t, client, tenancytest.HostA, "BBBB-BBBB", loginA).AssertNotFound()
	}
	showDeviceRequest(t, client, tenancytest.HostA, "BBBB-BBBB", loginA).AssertStatus(http.StatusTooManyRequests)
	showDeviceRequest(t, client, tenancytest.HostA, "BBBB-BBBB", loginB).AssertNotFound()
}

// TestExpiryIsValidated ports DeviceLoginApiTest::testExpiryIsValidated: the
// approval validates the lifetime — 366 and 0 days and the empty and unknown
// scope lists answer the 422 — and the default lifetime is 90 days.
func TestExpiryIsValidated(t *testing.T) {
	client := deviceClient(t)
	a, _ := tenancytest.TwoTenants(t, client)
	setupScopedTokensTenant(t, client, &a)

	_, loginUser := makeRoleUser(t, client, a, "Sam", "sam@a.test", "student")
	started := deviceStart(t, client, tenancytest.HostA, deviceStartScopes)

	approveDeviceRequest(t, client, tenancytest.HostA, started.UserCode, loginUser, map[string]any{
		"scopes": []string{"courses:write"}, "expires_in_days": 366,
	}).AssertStatus(http.StatusUnprocessableEntity)
	approveDeviceRequest(t, client, tenancytest.HostA, started.UserCode, loginUser, map[string]any{
		"scopes": []string{"courses:write"}, "expires_in_days": 0,
	}).AssertStatus(http.StatusUnprocessableEntity)
	approveDeviceRequest(t, client, tenancytest.HostA, started.UserCode, loginUser, map[string]any{
		"scopes": []any{},
	}).AssertStatus(http.StatusUnprocessableEntity)
	approveDeviceRequest(t, client, tenancytest.HostA, started.UserCode, loginUser, map[string]any{
		"scopes": []string{"bogus:read"},
	}).AssertStatus(http.StatusUnprocessableEntity)

	approveDeviceRequest(t, client, tenancytest.HostA, started.UserCode, loginUser, map[string]any{
		"scopes": []string{"courses:write"},
	}).AssertOK() // the default 90 days

	deviceLater(t, client, 6)
	status, poll := pollDeviceToken(t, client, tenancytest.HostA, started.DeviceCode)
	if status != http.StatusOK {
		t.Fatalf("the collection poll = %d, want 200", status)
	}
	if poll.ExpiresAt == nil || *poll.ExpiresAt == "" {
		t.Fatal("the collected token carries no expiry")
	}
	expiresAt, err := time.Parse(time.RFC3339, *poll.ExpiresAt)
	if err != nil {
		t.Fatalf("parsing the expires_at %q: %v", *poll.ExpiresAt, err)
	}
	if days := expiresAt.Sub(client.Now()).Hours() / 24; days < 89 || days > 91 {
		t.Errorf("the token lives %.1f days, want about 90", days)
	}
}

// TestACodeOfAnotherTenantIsUnknown ports
// DeviceLoginApiTest::testACodeOfAnotherTenantIsUnknown. The PHP rewrites the
// app key so the keyed hash of a code made under another key never resolves;
// the Go port carries the per-tenant databases, so the same isolation shows
// across the two tenants: the code started on tenant a is unknown on tenant b
// (see port/packages/auth/deviations.md).
func TestACodeOfAnotherTenantIsUnknown(t *testing.T) {
	client := deviceClient(t)
	a, b := tenancytest.TwoTenants(t, client)
	setupScopedTokensTenant(t, client, &a)
	setupScopedTokensTenant(t, client, &b)

	_, loginA := makeRoleUser(t, client, a, "Alice", "alice@a.test", "student")
	_, loginB := makeRoleUser(t, client, b, "Bob", "bob@b.test", "student")

	started := deviceStart(t, client, tenancytest.HostA, deviceStartScopes)

	showDeviceRequest(t, client, tenancytest.HostA, started.UserCode, loginA).AssertOK()

	// The code is unknown on the other tenant: the show and the approve
	// answer the 404 and the poll answers expired_token.
	showDeviceRequest(t, client, tenancytest.HostB, started.UserCode, loginB).AssertNotFound()
	approveDeviceRequest(t, client, tenancytest.HostB, started.UserCode, loginB, map[string]any{
		"scopes": []string{"courses:write"},
	}).AssertNotFound()

	status, poll := pollDeviceToken(t, client, tenancytest.HostB, started.DeviceCode)
	if status != http.StatusBadRequest || poll.Error != "expired_token" {
		t.Errorf("the cross-tenant poll = %d %q, want 400 expired_token", status, poll.Error)
	}
}

// TestMetaAnnouncesDeviceLogin ports
// DeviceLoginApiTest::testMetaAnnouncesDeviceLogin: the capability document
// announces the device login feature.
func TestMetaAnnouncesDeviceLogin(t *testing.T) {
	client := deviceClient(t)
	tenancytest.TwoTenants(t, client)

	res := client.Do(apiRequest(http.MethodGet, "/api/meta", tenancytest.HostA, "", nil))
	res.AssertOK()
	res.AssertJSONPath("data.features.deviceLogin", true)
}