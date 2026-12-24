package auth_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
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

// This file proves the login hand-off service (LoginHandoffService, the Go
// port of Ulams\Auth\Services\LoginHandoffService): the state round-trip
// (start → consume, the signature/expiry/replay/provider/host/unknown
// rejections), the code issue and redemption (single use, the verifier
// mismatch, the host and unknown rejections), the prune, and the two-tenant
// isolation of the states: the hand-off states of tenant a are invisible to
// tenant b.

// handoffVerifier is a valid RFC 7636 style verifier: 43 characters of the
// VERIFIER_PATTERN alphabet.
var handoffVerifier = "verifier-0123456789012345678901234567890123"

// handoffChallengeFor answers the S256 challenge of the test verifier.
func handoffChallengeFor(t *testing.T) string {
	t.Helper()

	return auth.ChallengeFor(handoffVerifier)
}

// sha256HexLocal answers the hex SHA-256 the service stores as the state
// and code hashes, so the tests can address the rows directly.
func sha256HexLocal(value string) string {
	sum := sha256.Sum256([]byte(value))

	return hex.EncodeToString(sum[:])
}

// startHandoffState starts a state on the tenant and answers the signed
// state string.
func startHandoffState(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, host string) string {
	t.Helper()

	state, err := runValue(client, tenant, func(ctx context.Context) (string, error) {
		return auth.NewLoginHandoffService().StartState(ctx, "oidc", "google", host,
			"https://"+host+"/callback", handoffChallengeFor(t), map[string]any{"nonce": "abc"})
	})
	if err != nil {
		t.Fatalf("starting the hand-off state: %v", err)
	}

	return state
}

// consumeHandoffState consumes a state on the tenant and answers the row or
// the *auth.LoginHandoffError reason.
func consumeHandoffState(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, state, protocol, provider, host string) (*auth.LoginHandoffState, string) {
	t.Helper()

	row, err := runValue(client, tenant, func(ctx context.Context) (*auth.LoginHandoffState, error) {
		return auth.NewLoginHandoffService().ConsumeState(ctx, &state, protocol, provider, host)
	})
	if err != nil {
		var handoffErr *auth.LoginHandoffError
		if errorsAsLoginHandoff(err, &handoffErr) {
			return nil, handoffErr.Reason
		}
		t.Fatalf("consuming the hand-off state: %v", err)
	}

	return row, ""
}

// errorsAsLoginHandoff answers errors.As for the *auth.LoginHandoffError.
func errorsAsLoginHandoff(err error, target **auth.LoginHandoffError) bool {
	return errors.As(err, target)
}

// TestLoginHandoffStateRoundTrip proves the state round-trip: StartState
// answers a signed nonce.exp.signature string and stores the row with the
// lower-cased host and the encrypted data; ConsumeState answers the row and
// burns it; a second consume is replayed; a wrong provider, a wrong host, a
// tampered signature, a malformed string, an expired row and an unknown
// state answer the PHP reasons.
func TestLoginHandoffStateRoundTrip(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	state := startHandoffState(t, client, a, "A.Test")

	// The state string is nonce.exp.signature, every part base64url or digits.
	parts := strings.Split(state, ".")
	if len(parts) != 3 || len(parts[0]) != 43 || len(parts[2]) != 43 {
		t.Fatalf("the state %q is not a nonce.exp.signature triple", state)
	}

	// The round-trip: the host compares case-insensitively, the data reads
	// back decrypted.
	row, reason := consumeHandoffState(t, client, a, state, "oidc", "google", "a.test")
	if reason != "" {
		t.Fatalf("consuming the fresh state answered %q, want the row", reason)
	}
	if row.Protocol != "oidc" || row.Provider != "google" || row.Host != "a.test" ||
		row.ReturnTo != "https://A.Test/callback" || row.Challenge != handoffChallengeFor(t) {
		t.Errorf("the consumed state row = %+v", row)
	}
	if row.Data == nil || row.Data.Value["nonce"] != "abc" {
		t.Errorf("the consumed state's data = %v, want the encrypted nonce", row.Data)
	}

	// Replay: the row is burned, a second consume is replayed.
	if _, reason := consumeHandoffState(t, client, a, state, "oidc", "google", "a.test"); reason != auth.LoginHandoffReplayed {
		t.Errorf("the second consume answered %q, want %q", reason, auth.LoginHandoffReplayed)
	}

	// The signature covers protocol, provider and host: consuming a state
	// with another provider or host fails the signature check, before any
	// lookup — the PHP order.
	other := startHandoffState(t, client, a, "a.test")
	if _, reason := consumeHandoffState(t, client, a, other, "oidc", "facebook", "a.test"); reason != auth.LoginHandoffBadSignature {
		t.Errorf("the wrong provider consume answered %q, want %q", reason, auth.LoginHandoffBadSignature)
	}

	other = startHandoffState(t, client, a, "a.test")
	if _, reason := consumeHandoffState(t, client, a, other, "oidc", "google", "b.test"); reason != auth.LoginHandoffBadSignature {
		t.Errorf("the wrong host consume answered %q, want %q", reason, auth.LoginHandoffBadSignature)
	}

	// Wrong provider: the signature verifies, but the row carries another
	// provider — the row-level check the PHP consumeState carries behind the
	// signature.
	other = startHandoffState(t, client, a, "a.test")
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		_, err := model.Query[auth.LoginHandoffState]().
			WhereEq("state_hash", sha256HexLocal(strings.Split(other, ".")[0])).
			Update(ctx, db.Values{"provider": "facebook"})

		return err
	}); err != nil {
		t.Fatalf("swapping the state row's provider: %v", err)
	}
	if _, reason := consumeHandoffState(t, client, a, other, "oidc", "google", "a.test"); reason != auth.LoginHandoffWrongProvider {
		t.Errorf("the wrong provider row consume answered %q, want %q", reason, auth.LoginHandoffWrongProvider)
	}

	// Wrong host: the same behind the signature check.
	other = startHandoffState(t, client, a, "a.test")
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		_, err := model.Query[auth.LoginHandoffState]().
			WhereEq("state_hash", sha256HexLocal(strings.Split(other, ".")[0])).
			Update(ctx, db.Values{"host": "b.test"})

		return err
	}); err != nil {
		t.Fatalf("swapping the state row's host: %v", err)
	}
	if _, reason := consumeHandoffState(t, client, a, other, "oidc", "google", "a.test"); reason != auth.LoginHandoffWrongHost {
		t.Errorf("the wrong host row consume answered %q, want %q", reason, auth.LoginHandoffWrongHost)
	}

	// Bad signature: flip the last character of the signature.
	other = startHandoffState(t, client, a, "a.test")
	tampered := other[:len(other)-1]
	if other[len(other)-1] == 'A' {
		tampered += "B"
	} else {
		tampered += "A"
	}
	if _, reason := consumeHandoffState(t, client, a, tampered, "oidc", "google", "a.test"); reason != auth.LoginHandoffBadSignature {
		t.Errorf("the tampered consume answered %q, want %q", reason, auth.LoginHandoffBadSignature)
	}

	// Malformed: empty, two parts, four parts, a non-digit expiry.
	for _, malformed := range []string{"", "only.two", strings.Repeat("a", 43) + ".1." + strings.Repeat("b", 43) + ".x", strings.Repeat("a", 43) + ".x." + strings.Repeat("b", 43)} {
		_, reason := consumeHandoffState(t, client, a, malformed, "oidc", "google", "a.test")
		if reason != auth.LoginHandoffMalformed {
			t.Errorf("the malformed %q consume answered %q, want %q", malformed, reason, auth.LoginHandoffMalformed)
		}
	}

	// Expired: the row's expiry moves to the past, the consume answers expired.
	expired := startHandoffState(t, client, a, "a.test")
	nonce := strings.Split(expired, ".")[0]
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		_, err := model.Query[auth.LoginHandoffState]().
			WhereEq("state_hash", sha256HexLocal(nonce)).
			Update(ctx, db.Values{"expires_at": time.Now().Add(-time.Hour)})

		return err
	}); err != nil {
		t.Fatalf("expiring the state row: %v", err)
	}
	if _, reason := consumeHandoffState(t, client, a, expired, "oidc", "google", "a.test"); reason != auth.LoginHandoffExpired {
		t.Errorf("the expired consume answered %q, want %q", reason, auth.LoginHandoffExpired)
	}
}

// TestLoginHandoffStatesAreInvisibleAcrossTenants proves the two-tenant
// check: the state tenant a started is unknown on tenant b — the signature
// verifies (the key is the shared application key) but the row is not there.
func TestLoginHandoffStatesAreInvisibleAcrossTenants(t *testing.T) {
	client := tests.New(t)
	a, b := tenancytest.TwoTenants(t, client)

	state := startHandoffState(t, client, a, "a.test")

	if _, reason := consumeHandoffState(t, client, b, state, "oidc", "google", "a.test"); reason != auth.LoginHandoffUnknown {
		t.Errorf("tenant b consuming tenant a's state answered %q, want %q", reason, auth.LoginHandoffUnknown)
	}

	// Tenant a still consumes its own state.
	if _, reason := consumeHandoffState(t, client, a, state, "oidc", "google", "a.test"); reason != "" {
		t.Errorf("tenant a consuming its own state answered %q, want the row", reason)
	}
}

// TestLoginHandoffCodeIssueAndRedeem proves the one-time code: IssueCode
// stores only the hash and the encrypted payload; RedeemCode answers the row
// with its decrypted payload; a second redeem is replayed; a wrong verifier,
// a wrong host, an unknown code and a malformed code answer the PHP reasons.
func TestLoginHandoffCodeIssueAndRedeem(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	svc := auth.NewLoginHandoffService()

	state := startHandoffState(t, client, a, "a.test")
	stateRow, reason := consumeHandoffState(t, client, a, state, "oidc", "google", "a.test")
	if reason != "" {
		t.Fatalf("consuming the hand-off state answered %q", reason)
	}

	payload := "the-payload"
	code, err := runValue(client, a, func(ctx context.Context) (string, error) {
		return svc.IssueCode(ctx, stateRow, auth.LoginHandoffKindLogin, nil, &payload, true)
	})
	if err != nil {
		t.Fatalf("issuing the code: %v", err)
	}

	// The row stores the hash, not the code, and the payload encrypted.
	var stored auth.LoginHandoffCode
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		stored, err = model.Query[auth.LoginHandoffCode]().
			WhereEq("code_hash", sha256HexLocal(code)).
			First(ctx)

		return err
	}); err != nil {
		t.Fatalf("reading the code row back: %v", err)
	}
	if stored.Payload == nil || stored.Payload.Value != "the-payload" {
		t.Errorf("the stored code's payload = %v, want the encrypted payload", stored.Payload)
	}

	// The redemption: single use, the payload reads back decrypted.
	codeRow, err := runValue(client, a, func(ctx context.Context) (*auth.LoginHandoffCode, error) {
		return svc.RedeemCode(ctx, &code, &handoffVerifier, "a.test")
	})
	if err != nil {
		t.Fatalf("redeeming the code: %v", err)
	}
	if codeRow.Kind != auth.LoginHandoffKindLogin || codeRow.Host != "a.test" ||
		codeRow.Challenge != handoffChallengeFor(t) || !codeRow.RememberMe ||
		codeRow.Payload == nil || codeRow.Payload.Value != "the-payload" {
		t.Errorf("the redeemed code row = %+v", codeRow)
	}

	// Replay.
	if _, err := runValue(client, a, func(ctx context.Context) (*auth.LoginHandoffCode, error) {
		return svc.RedeemCode(ctx, &code, &handoffVerifier, "a.test")
	}); !isLoginHandoffReason(err, auth.LoginHandoffReplayed) {
		t.Errorf("the second redeem answered %v, want %q", err, auth.LoginHandoffReplayed)
	}

	// Wrong verifier: the row burns before the verifier is looked at.
	otherCode := issueFreshCode(t, client, a, svc, stateRow)
	if _, err := runValue(client, a, func(ctx context.Context) (*auth.LoginHandoffCode, error) {
		wrong := strings.Repeat("w", 43)

		return svc.RedeemCode(ctx, &otherCode, &wrong, "a.test")
	}); !isLoginHandoffReason(err, auth.LoginHandoffBadVerifier) {
		t.Errorf("the wrong verifier redeem answered %v, want %q", err, auth.LoginHandoffBadVerifier)
	}

	// Wrong host.
	otherCode = issueFreshCode(t, client, a, svc, stateRow)
	if _, err := runValue(client, a, func(ctx context.Context) (*auth.LoginHandoffCode, error) {
		return svc.RedeemCode(ctx, &otherCode, &handoffVerifier, "b.test")
	}); !isLoginHandoffReason(err, auth.LoginHandoffWrongHost) {
		t.Errorf("the wrong host redeem answered %v, want %q", err, auth.LoginHandoffWrongHost)
	}

	// Unknown code: a well-formed code that was never issued.
	unknown := strings.Repeat("u", 43)
	if _, err := runValue(client, a, func(ctx context.Context) (*auth.LoginHandoffCode, error) {
		return svc.RedeemCode(ctx, &unknown, &handoffVerifier, "a.test")
	}); !isLoginHandoffReason(err, auth.LoginHandoffUnknown) {
		t.Errorf("the unknown code redeem answered %v, want %q", err, auth.LoginHandoffUnknown)
	}

	// Malformed: a short code and a short verifier.
	shortCode := strings.Repeat("s", 10)
	if _, err := runValue(client, a, func(ctx context.Context) (*auth.LoginHandoffCode, error) {
		return svc.RedeemCode(ctx, &shortCode, &handoffVerifier, "a.test")
	}); !isLoginHandoffReason(err, auth.LoginHandoffMalformed) {
		t.Errorf("the malformed code redeem answered %v, want %q", err, auth.LoginHandoffMalformed)
	}

	shortVerifier := strings.Repeat("v", 10)
	if _, err := runValue(client, a, func(ctx context.Context) (*auth.LoginHandoffCode, error) {
		return svc.RedeemCode(ctx, &code, &shortVerifier, "a.test")
	}); !isLoginHandoffReason(err, auth.LoginHandoffMalformed) {
		t.Errorf("the malformed verifier redeem answered %v, want %q", err, auth.LoginHandoffMalformed)
	}
}

// TestLoginHandoffPrune proves the prune: states and codes that expired more
// than a day ago are deleted and the count answers them; a fresh state
// survives.
func TestLoginHandoffPrune(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	svc := auth.NewLoginHandoffService()

	state := startHandoffState(t, client, a, "a.test")
	stateRow, reason := consumeHandoffState(t, client, a, state, "oidc", "google", "a.test")
	if reason != "" {
		t.Fatalf("consuming the hand-off state answered %q", reason)
	}

	code, err := runValue(client, a, func(ctx context.Context) (string, error) {
		return svc.IssueCode(ctx, stateRow, auth.LoginHandoffKindComplete, nil, nil, false)
	})
	if err != nil {
		t.Fatalf("issuing the code: %v", err)
	}

	fresh := startHandoffState(t, client, a, "a.test")

	// Age the issued state and the code beyond a day.
	old := time.Now().Add(-48 * time.Hour)
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		if _, err := model.Query[auth.LoginHandoffState]().
			WhereEq("state_hash", sha256HexLocal(strings.Split(state, ".")[0])).
			Update(ctx, db.Values{"expires_at": old}); err != nil {
			return err
		}
		_, err := model.Query[auth.LoginHandoffCode]().
			WhereEq("code_hash", sha256HexLocal(code)).
			Update(ctx, db.Values{"expires_at": old})

		return err
	}); err != nil {
		t.Fatalf("ageing the rows: %v", err)
	}

	deleted, err := runValue(client, a, func(ctx context.Context) (int64, error) {
		return svc.Prune(ctx)
	})
	if err != nil {
		t.Fatalf("pruning: %v", err)
	}
	if deleted != 2 {
		t.Errorf("the prune deleted %d rows, want 2", deleted)
	}

	// The fresh state survives.
	if _, reason := consumeHandoffState(t, client, a, fresh, "oidc", "google", "a.test"); reason != "" {
		t.Errorf("the fresh state consume answered %q, want the row", reason)
	}
}

// issueFreshCode consumes nothing and issues a code for the state row.
func issueFreshCode(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, svc *auth.LoginHandoffService, stateRow *auth.LoginHandoffState) string {
	t.Helper()

	code, err := runValue(client, tenant, func(ctx context.Context) (string, error) {
		return svc.IssueCode(ctx, stateRow, auth.LoginHandoffKindLogin, nil, nil, false)
	})
	if err != nil {
		t.Fatalf("issuing the code: %v", err)
	}

	return code
}

// isLoginHandoffReason reports whether err is the *auth.LoginHandoffError
// with the reason.
func isLoginHandoffReason(err error, reason string) bool {
	var handoffErr *auth.LoginHandoffError
	if errorsAsLoginHandoff(err, &handoffErr) {
		return handoffErr.Reason == reason
	}

	return false
}