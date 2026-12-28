package identity_test

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/auth"
	identitytest "app/identity/testing"
	"app/tenancy"
	"app/tenancy/tenancytest"
)

// This file ports the PHP StateTest
// (api/packages/identity/tests/Feature/StateTest.php): the login state is
// signed, single use, short lived, and bound to the provider and the tenant
// host. The state is the signed nonce.exp.signature the start redirect
// carries; the callback consumes it exactly once.
//
// The deliberate differences from the PHP assertions are recorded in
// port/packages/identity/deviations.md. The host-binding test rides the two
// registered Go tenancy hosts (a.test and b.test) instead of the PHP test's
// arbitrary tenant-a.example.test and tenant-b.example.test, because the Go
// Identify middleware resolves a tenant from a registered host; the state's
// HMAC key is the global application key, so the host mismatch alone is what
// refuses the callback.

// TestStateAStateWorksOnce ports testAStateWorksOnce: a state works exactly
// once. The first callback signs the user in; replaying the same state answers
// the 400, records the state_replayed audit reason, and never reaches the
// provider a second time.
func TestStateAStateWorksOnce(t *testing.T) {
	client, a, h := oidcTenant(t)
	host := a.APIHost

	h.OIDC.NewVerifier()
	result := h.OIDC.SignIn(nil, identitytest.SignInOptions{Slug: "acme", StartHost: &host, Host: &host})
	h.OIDC.Returned(result.Response)

	replay := h.OIDC.AnswerCallback("acme", result.State, identitytest.SignInOptions{Host: &host})

	replay.AssertStatus(http.StatusBadRequest)
	if reason := latestAuditReason(t, client, a); reason != "state_replayed" {
		t.Errorf("the audit reason = %q, want %q", reason, "state_replayed")
	}
	if count := userCount(t, client, a, "ada@example.com"); count != 1 {
		t.Errorf("the user count = %d, want 1", count)
	}
	// the second callback did not even reach the provider
	if tokens := h.IdP.RequestsTo("/token"); len(tokens) != 1 {
		t.Errorf("the token requests = %d, want 1", len(tokens))
	}
}

// TestStateAnExpiredStateIsRefused ports testAnExpiredStateIsRefused: a state
// past its ten-minute lifetime answers the 400 and never reaches the provider.
func TestStateAnExpiredStateIsRefused(t *testing.T) {
	client, a, h := oidcTenant(t)
	host := a.APIHost

	started := h.OIDC.Start("acme", nil, &host)
	started.AssertStatus(http.StatusFound)
	authQuery := identitytest.QueryOf(started.Header.Get("Location"))

	client.Travel(11 * time.Minute)

	h.OIDC.AnswerCallback("acme", authQuery["state"], identitytest.SignInOptions{Host: &host}).
		AssertStatus(http.StatusBadRequest)

	if tokens := h.IdP.RequestsTo("/token"); len(tokens) != 0 {
		t.Errorf("the token requests = %d, want 0", len(tokens))
	}
}

// TestStateAStateOfAnotherProviderIsRefused ports
// testAStateOfAnotherProviderIsRefused: a state started for one provider is
// signed over that provider, so answering the callback under another provider
// fails the signature and answers the 400 without reaching the provider.
func TestStateAStateOfAnotherProviderIsRefused(t *testing.T) {
	_, a, h := oidcTenant(t)
	host := a.APIHost

	h.ProviderWith(t, "other", nil)

	started := h.OIDC.Start("acme", nil, &host)
	started.AssertStatus(http.StatusFound)
	authQuery := identitytest.QueryOf(started.Header.Get("Location"))

	h.OIDC.AnswerCallback("other", authQuery["state"], identitytest.SignInOptions{Host: &host}).
		AssertStatus(http.StatusBadRequest)

	if tokens := h.IdP.RequestsTo("/token"); len(tokens) != 0 {
		t.Errorf("the token requests = %d, want 0", len(tokens))
	}
}

// TestStateAForgedOrMalformedStateIsRefusedAndNotWorthAnAuditRow ports
// testAForgedOrMalformedStateIsRefusedAndNotWorthAnAuditRow: a forged or
// malformed state answers the 400, and because garbage and forged states are
// noise anybody can send, none of them is worth an audit row.
func TestStateAForgedOrMalformedStateIsRefusedAndNotWorthAnAuditRow(t *testing.T) {
	client, a, h := oidcTenant(t)
	host := a.APIHost

	started := h.OIDC.Start("acme", nil, &host)
	started.AssertStatus(http.StatusFound)
	authQuery := identitytest.QueryOf(started.Header.Get("Location"))

	parts := strings.Split(authQuery["state"], ".")
	if len(parts) != 3 {
		t.Fatalf("the state %q has %d segments, want 3", authQuery["state"], len(parts))
	}
	nonce, exp, signature := parts[0], parts[1], parts[2]

	// strrev the signature
	reversed := []byte(signature)
	for i, j := 0, len(reversed)-1; i < j; i, j = i+1, j-1 {
		reversed[i], reversed[j] = reversed[j], reversed[i]
	}

	expNum, err := strconv.Atoi(exp)
	if err != nil {
		t.Fatalf("parsing the state exp %q: %v", exp, err)
	}

	for _, state := range []string{
		nonce + "." + exp + "." + string(reversed),
		nonce + "." + strconv.Itoa(expNum+10000) + "." + signature,
		"garbage",
		"",
		strings.Repeat("a", 300),
	} {
		h.OIDC.AnswerCallback("acme", state, identitytest.SignInOptions{Host: &host}).
			AssertStatus(http.StatusBadRequest)
	}
	// a callback without a state at all
	h.OIDC.AnswerCallback("acme", "", identitytest.SignInOptions{Host: &host}).
		AssertStatus(http.StatusBadRequest)

	if count := countAuditRows(t, client, a, "sso.login_failed"); count != 0 {
		t.Errorf("the audit rows = %d, want 0", count)
	}
	if tokens := h.IdP.RequestsTo("/token"); len(tokens) != 0 {
		t.Errorf("the token requests = %d, want 0", len(tokens))
	}
}

// TestStateAStateStartedOnAnotherTenantHostIsRefused ports
// testAStateStartedOnAnotherTenantHostIsRefused: the state is signed over the
// tenant host it started on, so a callback that arrives on another tenant host
// fails the signature and answers the 400 without creating an account. The PHP
// test uses the arbitrary hosts tenant-a.example.test and
// tenant-b.example.test; the Go port rides the two registered tenancy hosts,
// because the Go Identify middleware resolves a tenant from a registered host
// (deviations.md).
func TestStateAStateStartedOnAnotherTenantHostIsRefused(t *testing.T) {
	client, a, h := oidcTenant(t)
	startHost := a.APIHost
	callbackHost := tenancytest.HostB

	started := h.OIDC.Start("acme", nil, &startHost)
	started.AssertStatus(http.StatusFound)
	authQuery := identitytest.QueryOf(started.Header.Get("Location"))

	h.OIDC.AnswerCallback("acme", authQuery["state"], identitytest.SignInOptions{Host: &callbackHost}).
		AssertStatus(http.StatusBadRequest)

	if tokens := h.IdP.RequestsTo("/token"); len(tokens) != 0 {
		t.Errorf("the token requests = %d, want 0", len(tokens))
	}
	if count := userCount(t, client, a, "ada@example.com"); count != 0 {
		t.Errorf("the user count = %d, want 0", count)
	}
}

// TestStateTheStateRowKeepsTheVerifierAndNonceEncrypted ports
// testTheStateRowKeepsTheVerifierAndNonceEncrypted: the state row's data
// column is encrypted, so the raw column carries neither the PKCE code
// verifier nor the nonce in the clear.
func TestStateTheStateRowKeepsTheVerifierAndNonceEncrypted(t *testing.T) {
	client, a, h := oidcTenant(t)
	host := a.APIHost

	h.OIDC.Start("acme", nil, &host).AssertStatus(http.StatusFound)

	var raw string
	var row auth.LoginHandoffState
	err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		raw, err = db.Table("login_handoff_states").OrderByDesc("id").Value[string](ctx, "data")
		if err != nil {
			return err
		}
		row, err = model.Query[auth.LoginHandoffState]().OrderByDesc("id").First(ctx)
		return err
	})
	if err != nil {
		t.Fatalf("reading the state row: %v", err)
	}

	if row.Data == nil {
		t.Fatal("the state row carries no data")
	}
	codeVerifier, _ := row.Data.Value["code_verifier"].(string)
	nonce, _ := row.Data.Value["nonce"].(string)
	if codeVerifier == "" || nonce == "" {
		t.Fatalf("the state data is missing the code verifier or the nonce: %v", row.Data.Value)
	}

	if strings.Contains(raw, codeVerifier) {
		t.Error("the raw data column contains the code verifier in the clear")
	}
	if strings.Contains(raw, nonce) {
		t.Error("the raw data column contains the nonce in the clear")
	}
}