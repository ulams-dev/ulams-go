package auth_test

import (
	"context"
	"regexp"
	"strings"
	"testing"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/auth"
	"app/passport"
	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
)

// This file proves the RFC 8628 device authorization service
// (DeviceAuthorizationService, the Go port of
// Ulams\Auth\Services\DeviceAuthorizationService): the codes Start answers,
// the poll semantics (authorization_pending, slow_down, access_denied,
// expired_token and the token delivered exactly once), the approve and deny
// transitions, the prune and the two-tenant isolation of the codes.

var deviceUserCodePattern = regexp.MustCompile(`^[BCDFGHJKLMNPQRSTVWXZ]{4}-[BCDFGHJKLMNPQRSTVWXZ]{4}$`)

// runValue runs fn in tenant's context and answers its value and error, the
// capture pattern tenancy.Run needs for a call that answers a value.
func runValue[T any](client *laraveltest.Client, tenant tenancy.Tenant, fn func(ctx context.Context) (T, error)) (T, error) {
	var value T
	var callErr error

	err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		var err error
		value, callErr = fn(ctx)
		return err
	})
	if err != nil {
		var zero T
		return zero, err
	}

	return value, callErr
}

// TestDeviceAuthorizationServiceRunsTheDeviceFlow proves the whole device
// login: Start answers the plaintext device code and the XXXX-XXXX user code
// while only their hashes are stored; FindPendingByUserCode finds the pending
// authorization for a code typed in any case, with or without the dash;
// polling a pending authorization answers authorization_pending and, polled
// again too fast, slow_down; Approve mints the scoped token and stores it
// encrypted; the next poll delivers the token exactly once and marks the row
// consumed; a second poll and an unknown code answer expired_token.
func TestDeviceAuthorizationServiceRunsTheDeviceFlow(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	setupTokenTenant(t, client, &a)

	user := createUser(t, client, a, "Alice")
	ip := "127.0.0.1"
	userAgent := "ulams-cli/1.0"
	svc := auth.NewDeviceAuthorizationService()

	var start auth.DeviceStartResult
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		start, err = svc.Start(ctx, "a.test", "ulams-cli", []string{"users:read", "courses:read"}, nil, &ip, &userAgent)
		return err
	}); err != nil {
		t.Fatalf("starting the device authorization: %v", err)
	}

	if len(start.DeviceCode) != 64 {
		t.Errorf("the device code = %q, want 64 hex characters", start.DeviceCode)
	}
	if !deviceUserCodePattern.MatchString(start.UserCode) {
		t.Errorf("the user code = %q, want the XXXX-XXXX device-alphabet form", start.UserCode)
	}
	if start.Authorization.ID == 0 || start.Authorization.Status != auth.DeviceAuthorizationPending {
		t.Errorf("the authorization = %+v, want a pending row", start.Authorization)
	}
	if want := time.Now().Add(time.Duration(auth.DeviceTTLSeconds) * time.Second); start.Authorization.ExpiresAt.Sub(want) > time.Minute || start.Authorization.ExpiresAt.Sub(want) < -time.Minute {
		t.Errorf("the authorization expires at %s, want about %d seconds out", start.Authorization.ExpiresAt, auth.DeviceTTLSeconds)
	}

	// Only the keyed hashes are stored, never the plaintext codes.
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		row, err := model.Find[auth.DeviceAuthorization](ctx, start.Authorization.ID)
		if err != nil {
			return err
		}
		if row.DeviceCodeHash == start.DeviceCode || row.UserCodeHash == start.UserCode {
			t.Error("the row stores a plaintext code")
		}
		if row.IP == nil || *row.IP != ip || row.UserAgent == nil || *row.UserAgent != userAgent {
			t.Errorf("the row's ip/user agent = %v/%v, want %s/%s", row.IP, row.UserAgent, ip, userAgent)
		}

		return nil
	}); err != nil {
		t.Fatalf("reading the authorization back: %v", err)
	}

	// The user code is found in any case, with or without the dash.
	for _, typed := range []string{
		strings.ToLower(start.UserCode),
		strings.ReplaceAll(start.UserCode, "-", ""),
		strings.ToUpper(start.UserCode),
	} {
		found, err := runValue(client, a, func(ctx context.Context) (*auth.DeviceAuthorization, error) {
			return svc.FindPendingByUserCode(ctx, typed)
		})
		if err != nil {
			t.Fatalf("finding the pending authorization for %q: %v", typed, err)
		}
		if found == nil || found.ID != start.Authorization.ID {
			t.Errorf("FindPendingByUserCode(%q) = %v, want the pending authorization", typed, found)
		}
	}

	// An unknown user code finds nothing.
	found, err := runValue(client, a, func(ctx context.Context) (*auth.DeviceAuthorization, error) {
		return svc.FindPendingByUserCode(ctx, "ZZZZ-ZZZZ")
	})
	if err != nil {
		t.Fatalf("finding an unknown user code: %v", err)
	}
	if found != nil {
		t.Errorf("FindPendingByUserCode for an unknown code = %+v, want nil", found)
	}

	// Polling the pending authorization answers authorization_pending, and
	// polled again too fast, slow_down.
	poll, err := runValue(client, a, func(ctx context.Context) (auth.DevicePollResult, error) {
		return svc.Poll(ctx, start.DeviceCode)
	})
	if err != nil {
		t.Fatalf("polling the pending authorization: %v", err)
	}
	if poll.Error != "authorization_pending" {
		t.Errorf("the first poll = %q, want authorization_pending", poll.Error)
	}

	poll, err = runValue(client, a, func(ctx context.Context) (auth.DevicePollResult, error) {
		return svc.Poll(ctx, start.DeviceCode)
	})
	if err != nil {
		t.Fatalf("polling the pending authorization again: %v", err)
	}
	if poll.Error != "slow_down" {
		t.Errorf("the immediate second poll = %q, want slow_down", poll.Error)
	}

	// Approve with a subset of the requested scopes: the token is minted
	// with the intersection and stored encrypted in the row.
	var approved *auth.DeviceAuthorization
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		approved, err = svc.Approve(ctx, "a.test", &start.Authorization, &user, []string{"users:read"}, 30)
		return err
	}); err != nil {
		t.Fatalf("approving the device authorization: %v", err)
	}

	if approved.Status != auth.DeviceAuthorizationApproved {
		t.Errorf("the approved status = %q, want approved", approved.Status)
	}
	if approved.UserID == nil || *approved.UserID != user.ID {
		t.Errorf("the approved user = %v, want %d", approved.UserID, user.ID)
	}
	if approved.TokenID == nil || *approved.TokenID == "" {
		t.Error("the approved row carries no token id")
	}
	if approved.ApprovedScopes == nil || len(approved.ApprovedScopes.V) != 1 || approved.ApprovedScopes.V[0] != "users:read" {
		t.Errorf("the approved scopes = %v, want [users:read]", approved.ApprovedScopes)
	}
	if approved.AccessTokenEncrypted == nil || !strings.HasPrefix(approved.AccessTokenEncrypted.Value, auth.Prefix) {
		t.Errorf("the stored secret = %v, want the ulams_pat_ prefixed token", approved.AccessTokenEncrypted)
	}

	// The next poll delivers the token exactly once.
	poll, err = runValue(client, a, func(ctx context.Context) (auth.DevicePollResult, error) {
		return svc.Poll(ctx, start.DeviceCode)
	})
	if err != nil {
		t.Fatalf("polling the approved authorization: %v", err)
	}
	if poll.Error != "" {
		t.Errorf("the poll error = %q, want none", poll.Error)
	}
	if !strings.HasPrefix(poll.AccessToken, auth.Prefix) {
		t.Errorf("the collected token = %q, want the ulams_pat_ prefixed secret", poll.AccessToken)
	}
	if poll.TokenType != "Bearer" {
		t.Errorf("the token type = %q, want Bearer", poll.TokenType)
	}
	if poll.TokenID != *approved.TokenID {
		t.Errorf("the collected token id = %q, want %q", poll.TokenID, *approved.TokenID)
	}
	if poll.ExpiresAt == nil {
		t.Error("the collected token carries no expiry")
	}
	if len(poll.Scopes) != 1 || poll.Scopes[0] != "users:read" {
		t.Errorf("the collected scopes = %v, want [users:read]", poll.Scopes)
	}

	// The row is consumed and the secret cleared; a second poll answers
	// expired_token, and so does an unknown code.
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		row, err := model.Find[auth.DeviceAuthorization](ctx, start.Authorization.ID)
		if err != nil {
			return err
		}
		if row.Status != auth.DeviceAuthorizationConsumed {
			t.Errorf("the consumed status = %q, want consumed", row.Status)
		}
		if row.AccessTokenEncrypted != nil {
			t.Errorf("the consumed row still stores the secret: %v", row.AccessTokenEncrypted)
		}

		return nil
	}); err != nil {
		t.Fatalf("reading the consumed row: %v", err)
	}

	poll, err = runValue(client, a, func(ctx context.Context) (auth.DevicePollResult, error) {
		return svc.Poll(ctx, start.DeviceCode)
	})
	if err != nil {
		t.Fatalf("polling the consumed authorization: %v", err)
	}
	if poll.Error != "expired_token" {
		t.Errorf("the poll after the collection = %q, want expired_token", poll.Error)
	}

	poll, err = runValue(client, a, func(ctx context.Context) (auth.DevicePollResult, error) {
		return svc.Poll(ctx, "0123456789abcdef")
	})
	if err != nil {
		t.Fatalf("polling an unknown device code: %v", err)
	}
	if poll.Error != "expired_token" {
		t.Errorf("the poll of an unknown code = %q, want expired_token", poll.Error)
	}
}

// TestDeviceAuthorizationServiceDeniesAndRejects proves the deny transition
// and the rejections: a denied authorization answers access_denied, a second
// deny or approve on a consumed row answers 422, an approval whose scopes do
// not intersect the requested ones and an invalid approved scope answer 422.
func TestDeviceAuthorizationServiceDeniesAndRejects(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	setupTokenTenant(t, client, &a)

	user := createUser(t, client, a, "Alice")
	svc := auth.NewDeviceAuthorizationService()

	var start auth.DeviceStartResult
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		start, err = svc.Start(ctx, "a.test", "ulams-cli", []string{"users:read"}, nil, nil, nil)
		return err
	}); err != nil {
		t.Fatalf("starting the device authorization: %v", err)
	}

	// Deny: the row turns denied and the poll answers access_denied.
	var denied *auth.DeviceAuthorization
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		denied, err = svc.Deny(ctx, &start.Authorization)
		return err
	}); err != nil {
		t.Fatalf("denying the device authorization: %v", err)
	}
	if denied.Status != auth.DeviceAuthorizationDenied {
		t.Errorf("the denied status = %q, want denied", denied.Status)
	}

	poll, err := runValue(client, a, func(ctx context.Context) (auth.DevicePollResult, error) {
		return svc.Poll(ctx, start.DeviceCode)
	})
	if err != nil {
		t.Fatalf("polling the denied authorization: %v", err)
	}
	if poll.Error != "access_denied" {
		t.Errorf("the poll of the denied authorization = %q, want access_denied", poll.Error)
	}

	// A second deny on the denied row is refused.
	err = tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		_, err := svc.Deny(ctx, &start.Authorization)
		return err
	})
	if status, message := serviceError(t, err); status != 422 || message != "This request is no longer pending." {
		t.Errorf("the second deny = %d %q, want 422 %q", status, message, "This request is no longer pending.")
	}

	// An approval whose scopes do not intersect the requested ones.
	var other auth.DeviceStartResult
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		other, err = svc.Start(ctx, "a.test", "ulams-cli", []string{"users:read"}, nil, nil, nil)
		return err
	}); err != nil {
		t.Fatalf("starting the second device authorization: %v", err)
	}

	err = tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		_, err := svc.Approve(ctx, "a.test", &other.Authorization, &user, []string{"courses:read"}, 30)
		return err
	})
	if status, message := serviceError(t, err); status != 422 || message != "None of the approved scopes was requested by the client." {
		t.Errorf("the disjoint approval = %d %q, want 422 %q", status, message, "None of the approved scopes was requested by the client.")
	}

	// An invalid approved scope is refused.
	err = tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		_, err := svc.Approve(ctx, "a.test", &other.Authorization, &user, []string{"bogus:read"}, 30)
		return err
	})
	if status, message := serviceError(t, err); status != 422 || message != "Unknown scope bogus:read." {
		t.Errorf("the invalid approval = %d %q, want 422 %q", status, message, "Unknown scope bogus:read.")
	}

	// Approving twice: the second approval finds the row no longer pending.
	var approved *auth.DeviceAuthorization
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		approved, err = svc.Approve(ctx, "a.test", &other.Authorization, &user, []string{"users:read"}, 30)
		return err
	}); err != nil {
		t.Fatalf("approving the device authorization: %v", err)
	}
	if approved.Status != auth.DeviceAuthorizationApproved {
		t.Fatalf("the status = %q, want approved", approved.Status)
	}

	err = tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		_, err := svc.Approve(ctx, "a.test", &other.Authorization, &user, []string{"users:read"}, 30)
		return err
	})
	if status, message := serviceError(t, err); status != 422 || message != "This request is no longer pending." {
		t.Errorf("the second approval = %d %q, want 422 %q", status, message, "This request is no longer pending.")
	}
}

// TestDeviceAuthorizationServiceExpiresPendingAuthorizations proves an
// expired pending authorization: the poll answers expired_token and the user
// code finds nothing any more.
func TestDeviceAuthorizationServiceExpiresPendingAuthorizations(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	setupTokenTenant(t, client, &a)

	svc := auth.NewDeviceAuthorizationService()

	var start auth.DeviceStartResult
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		start, err = svc.Start(ctx, "a.test", "ulams-cli", []string{"users:read"}, nil, nil, nil)
		return err
	}); err != nil {
		t.Fatalf("starting the device authorization: %v", err)
	}

	// Age the row past its expiry.
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		return model.Update(ctx, &start.Authorization, db.Values{
			"expires_at": time.Now().Add(-time.Second),
		})
	}); err != nil {
		t.Fatalf("aging the authorization: %v", err)
	}

	poll, err := runValue(client, a, func(ctx context.Context) (auth.DevicePollResult, error) {
		return svc.Poll(ctx, start.DeviceCode)
	})
	if err != nil {
		t.Fatalf("polling the expired authorization: %v", err)
	}
	if poll.Error != "expired_token" {
		t.Errorf("the poll of the expired authorization = %q, want expired_token", poll.Error)
	}

	found, err := runValue(client, a, func(ctx context.Context) (*auth.DeviceAuthorization, error) {
		return svc.FindPendingByUserCode(ctx, start.UserCode)
	})
	if err != nil {
		t.Fatalf("finding the expired authorization: %v", err)
	}
	if found != nil {
		t.Errorf("FindPendingByUserCode after the expiry = %+v, want nil", found)
	}
}

// TestDeviceAuthorizationServicePrune proves the prune: the tokens of
// approved-but-uncollected authorizations are revoked and their rows expired,
// the stale pending rows are expired, the rows that expired more than a day
// ago are deleted and the fresh ones survive.
func TestDeviceAuthorizationServicePrune(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	setupTokenTenant(t, client, &a)

	user := createUser(t, client, a, "Alice")
	svc := auth.NewDeviceAuthorizationService()

	// 1. Approved but expired: start, approve, age the row.
	var staleApproved auth.DeviceStartResult
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		staleApproved, err = svc.Start(ctx, "a.test", "ulams-cli", []string{"users:read"}, nil, nil, nil)
		return err
	}); err != nil {
		t.Fatalf("starting the first device authorization: %v", err)
	}

	var approvedRow *auth.DeviceAuthorization
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		approvedRow, err = svc.Approve(ctx, "a.test", &staleApproved.Authorization, &user, []string{"users:read"}, 30)
		return err
	}); err != nil {
		t.Fatalf("approving the first device authorization: %v", err)
	}

	// 2. Stale pending: start, age the row within the day.
	var stalePending auth.DeviceStartResult
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		stalePending, err = svc.Start(ctx, "a.test", "ulams-cli", []string{"users:read"}, nil, nil, nil)
		return err
	}); err != nil {
		t.Fatalf("starting the second device authorization: %v", err)
	}

	// 3. Old row: start, age the row beyond the day.
	var old auth.DeviceStartResult
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		old, err = svc.Start(ctx, "a.test", "ulams-cli", []string{"users:read"}, nil, nil, nil)
		return err
	}); err != nil {
		t.Fatalf("starting the third device authorization: %v", err)
	}

	// 4. Fresh pending: starts now, expires in ten minutes.
	var fresh auth.DeviceStartResult
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		fresh, err = svc.Start(ctx, "a.test", "ulams-cli", []string{"users:read"}, nil, nil, nil)
		return err
	}); err != nil {
		t.Fatalf("starting the fourth device authorization: %v", err)
	}

	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		if err := model.Update(ctx, &staleApproved.Authorization, db.Values{
			"expires_at": time.Now().Add(-time.Hour),
		}); err != nil {
			return err
		}
		if err := model.Update(ctx, &stalePending.Authorization, db.Values{
			"expires_at": time.Now().Add(-2 * time.Hour),
		}); err != nil {
			return err
		}

		return model.Update(ctx, &old.Authorization, db.Values{
			"expires_at": time.Now().Add(-48 * time.Hour),
		})
	}); err != nil {
		t.Fatalf("aging the authorizations: %v", err)
	}

	var result auth.DevicePruneResult
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		result, err = svc.Prune(ctx)
		return err
	}); err != nil {
		t.Fatalf("pruning: %v", err)
	}

	if result.Revoked != 1 {
		t.Errorf("the prune revoked %d tokens, want 1", result.Revoked)
	}
	if result.Deleted != 1 {
		t.Errorf("the prune deleted %d rows, want 1", result.Deleted)
	}

	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		// The approved-but-uncollected token is revoked, its row expired
		// and its secret cleared.
		if approvedRow.TokenID == nil {
			t.Fatal("the approved row carries no token id")
		}
		token, err := model.Find[passport.AccessToken](ctx, *approvedRow.TokenID)
		if err != nil {
			return err
		}
		if !token.Revoked {
			t.Error("the pruned approved token is not revoked")
		}

		row, err := model.Find[auth.DeviceAuthorization](ctx, approvedRow.ID)
		if err != nil {
			return err
		}
		if row.Status != auth.DeviceAuthorizationExpired || row.AccessTokenEncrypted != nil {
			t.Errorf("the pruned approved row = %q with secret %v, want expired without a secret", row.Status, row.AccessTokenEncrypted)
		}

		// The stale pending row is expired but not deleted.
		row, err = model.Find[auth.DeviceAuthorization](ctx, stalePending.Authorization.ID)
		if err != nil {
			return err
		}
		if row.Status != auth.DeviceAuthorizationExpired {
			t.Errorf("the stale pending row = %q, want expired", row.Status)
		}

		// The old row is deleted.
		if _, err := model.Find[auth.DeviceAuthorization](ctx, old.Authorization.ID); !db.IsNotFound(err) {
			t.Errorf("the old row = %v, want it deleted", err)
		}

		// The fresh pending row survives.
		row, err = model.Find[auth.DeviceAuthorization](ctx, fresh.Authorization.ID)
		if err != nil {
			return err
		}
		if row.Status != auth.DeviceAuthorizationPending {
			t.Errorf("the fresh row = %q, want pending", row.Status)
		}

		return nil
	}); err != nil {
		t.Fatalf("reading the pruned rows: %v", err)
	}
}

// TestDeviceAuthorizationServiceValidatesStart proves the Start
// validations: an invalid scope and a platform scope off the platform host
// answer 400, a platform scope on the platform host is accepted, and the
// client name is tag-stripped and truncated to 100 characters.
func TestDeviceAuthorizationServiceValidatesStart(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	setupTokenTenant(t, client, &a)

	svc := auth.NewDeviceAuthorizationService()

	// An invalid scope.
	err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		_, err := svc.Start(ctx, "a.test", "ulams-cli", []string{"bogus:read"}, nil, nil, nil)
		return err
	})
	if status, message := serviceError(t, err); status != 400 || message != "Unknown scope bogus:read." {
		t.Errorf("the invalid scope = %d %q, want 400 %q", status, message, "Unknown scope bogus:read.")
	}

	// A platform scope off the platform host.
	err = tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		_, err := svc.Start(ctx, "a.test", "ulams-cli", []string{"platform:read"}, nil, nil, nil)
		return err
	})
	if status, message := serviceError(t, err); status != 400 || message != "Platform scopes can only be requested on a platform host." {
		t.Errorf("the platform scope off the platform = %d %q, want 400 %q", status, message, "Platform scopes can only be requested on a platform host.")
	}

	// A platform scope on the platform host is accepted.
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		_, err := svc.Start(ctx, "example.com", "ulams-cli", []string{"platform:read"}, nil, nil, nil)
		return err
	}); err != nil {
		t.Errorf("the platform scope on the platform host: %v", err)
	}

	// The client name is tag-stripped and truncated to 100 characters.
	longName := "<b>ulams-cli</b>" + strings.Repeat("x", 120)
	var start auth.DeviceStartResult
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		start, err = svc.Start(ctx, "a.test", longName, []string{"users:read"}, nil, nil, nil)
		return err
	}); err != nil {
		t.Fatalf("starting the device authorization: %v", err)
	}
	if len(start.Authorization.ClientName) != 100 || strings.Contains(start.Authorization.ClientName, "<") {
		t.Errorf("the client name = %q, want the tag-stripped 100 characters", start.Authorization.ClientName)
	}
	if !strings.HasPrefix(start.Authorization.ClientName, "ulams-cli") {
		t.Errorf("the client name = %q, want it to start with ulams-cli", start.Authorization.ClientName)
	}
}

// TestDeviceAuthorizationsAndTokensAreInvisibleAcrossTenants is the
// isolation test: the tokens and the device authorizations of tenant a are
// invisible to tenant b — the user code finds nothing, the device code
// answers expired_token, the token services come back empty — and the other
// way round.
func TestDeviceAuthorizationsAndTokensAreInvisibleAcrossTenants(t *testing.T) {
	client := tests.New(t)
	a, b := tenancytest.TwoTenants(t, client)
	setupTokenTenant(t, client, &a)
	setupTokenTenant(t, client, &b)

	aliceA := createUser(t, client, a, "Alice")
	aliceB := createUser(t, client, b, "Alice")

	tokens := auth.NewPersonalAccessTokenService()
	devices := auth.NewDeviceAuthorizationService()

	// On tenant a: a scoped token and a pending device authorization.
	var issued auth.IssuedToken
	var start auth.DeviceStartResult
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		issued, err = tokens.Issue(ctx, "a.test", &aliceA, "Alice's token",
			[]string{"users:read"}, 30, auth.ApiTokenKindCli, nil, "cli", nil, nil, nil)
		if err != nil {
			return err
		}

		start, err = devices.Start(ctx, "a.test", "ulams-cli", []string{"users:read"}, nil, nil, nil)

		return err
	}); err != nil {
		t.Fatalf("preparing tenant a: %v", err)
	}

	// On tenant b: none of it is visible.
	if err := tenancy.Run(client.Context(), b, func(ctx context.Context) error {
		meta, err := tokens.Find(ctx, issued.Meta.TokenID)
		if err != nil {
			return err
		}
		if meta != nil {
			t.Errorf("Find on tenant b = %+v, want nil", meta)
		}

		metas, err := tokens.ListFor(ctx, &aliceB, true)
		if err != nil {
			return err
		}
		if len(metas) != 0 {
			t.Errorf("ListFor on tenant b = %d tokens, want none", len(metas))
		}

		page, err := tokens.PaginateAll(ctx, nil, nil, true, 10, 1)
		if err != nil {
			return err
		}
		if len(page.Items()) != 0 {
			t.Errorf("PaginateAll on tenant b = %d items, want none", len(page.Items()))
		}

		found, err := devices.FindPendingByUserCode(ctx, start.UserCode)
		if err != nil {
			return err
		}
		if found != nil {
			t.Errorf("FindPendingByUserCode on tenant b = %+v, want nil", found)
		}

		poll, err := devices.Poll(ctx, start.DeviceCode)
		if err != nil {
			return err
		}
		if poll.Error != "expired_token" {
			t.Errorf("Poll on tenant b = %q, want expired_token", poll.Error)
		}

		return nil
	}); err != nil {
		t.Fatalf("checking tenant b: %v", err)
	}

	// A device authorization started on tenant b is invisible on tenant a.
	var startB auth.DeviceStartResult
	if err := tenancy.Run(client.Context(), b, func(ctx context.Context) error {
		var err error
		startB, err = devices.Start(ctx, "b.test", "ulams-cli", []string{"users:read"}, nil, nil, nil)
		return err
	}); err != nil {
		t.Fatalf("starting the device authorization on tenant b: %v", err)
	}

	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		found, err := devices.FindPendingByUserCode(ctx, startB.UserCode)
		if err != nil {
			return err
		}
		if found != nil {
			t.Errorf("FindPendingByUserCode on tenant a = %+v, want nil", found)
		}

		poll, err := devices.Poll(ctx, startB.DeviceCode)
		if err != nil {
			return err
		}
		if poll.Error != "expired_token" {
			t.Errorf("Poll on tenant a = %q, want expired_token", poll.Error)
		}

		return nil
	}); err != nil {
		t.Fatalf("checking tenant a: %v", err)
	}
}