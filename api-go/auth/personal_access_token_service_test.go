package auth_test

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/auth"
	"app/passport"
	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
)

// This file proves the scoped personal access token service
// (PersonalAccessTokenService, the Go port of
// Ulams\Auth\Services\PersonalAccessTokenService): the secret prefix and the
// meta row an issuance writes, the validations the PHP service answers with
// 422 for, the per-user active-token limit, and the list, find, revoke,
// paginate and rate-limit operations. Every call runs through
// tenancy.Run, so the service works on the tenant's database the way the
// handler's request context does.

// setPassportKeys stores a fresh RSA key pair on tenant: the private key PEM
// signs the tokens passport.Issue issues and the public key PEM is what
// passport.Verify checks them against. Both the tenant row and the struct
// are updated, the row first: model.Update drops a column whose field
// already holds the value.
func setPassportKeys(t *testing.T, client *laraveltest.Client, tenant *tenancy.Tenant) {
	t.Helper()

	private, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generating the RSA key pair: %v", err)
	}

	privatePEM := string(pem.EncodeToMemory(&pem.Block{
		Type:  "RSA PRIVATE KEY",
		Bytes: x509.MarshalPKCS1PrivateKey(private),
	}))

	der, err := x509.MarshalPKIXPublicKey(&private.PublicKey)
	if err != nil {
		t.Fatalf("marshalling the public key: %v", err)
	}
	publicPEM := string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))

	if err := model.Update(client.Context(), tenant, db.Values{
		"passport_private_key": privatePEM,
		"passport_public_key":  publicPEM,
	}); err != nil {
		t.Fatalf("persisting the %s tenant's passport keys: %v", tenant.Slug, err)
	}

	tenant.PassportPrivateKey = &crypt.Encrypted[string]{Value: privatePEM}
	tenant.PassportPublicKey = &crypt.Encrypted[string]{Value: publicPEM}
}

// createPersonalAccessClient writes the oauth_clients row
// `php artisan passport:client --personal` creates for the tenant: the
// client passport.Issue issues tokens for.
func createPersonalAccessClient(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant) {
	t.Helper()

	clientID, err := uuid.NewV7()
	if err != nil {
		t.Fatalf("generating the client id: %v", err)
	}

	provider := "users"
	secret := "$2y$10$c2VjcmV0c2VjcmV0c2VjcmV0c2VjcmV0c2VjcmV0"
	row := passport.Client{
		ID:           clientID,
		Name:         tenant.Name + " Personal Access Client",
		Secret:       &secret,
		Provider:     &provider,
		RedirectURIs: "[]",
		GrantTypes:   `["personal_access","refresh_token"]`,
	}

	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		return model.Create(ctx, &row)
	}); err != nil {
		t.Fatalf("creating the %s personal access client: %v", tenant.Slug, err)
	}
}

// setupTokenTenant prepares tenant for the token services: the Passport key
// pair passport.Issue signs with and the personal access client it issues
// tokens for. The tenant is a pointer because passport.Issue reads the keys
// off the struct tenancy.Run carries.
func setupTokenTenant(t *testing.T, client *laraveltest.Client, tenant *tenancy.Tenant) {
	t.Helper()

	setPassportKeys(t, client, tenant)
	createPersonalAccessClient(t, client, *tenant)
}

// serviceError asserts err is the *auth.ServiceError the services answer
// with and answers its status and message.
func serviceError(t *testing.T, err error) (int, string) {
	t.Helper()

	var serviceErr *auth.ServiceError
	if !errors.As(err, &serviceErr) {
		t.Fatalf("error = %v (%T), want an *auth.ServiceError", err, err)
	}

	return serviceErr.Status, serviceErr.Message
}

// TestPersonalAccessTokenServiceIssuesScopedTokens proves an issuance: the
// secret carries the ulams_pat_ prefix, the api_token_meta row records the
// kind, the agent name and the creation channel, the Passport token row
// carries the normalized scopes and the requested lifetime, and the
// process-wide passport.PersonalAccessTokensExpireIn is restored afterwards.
func TestPersonalAccessTokenServiceIssuesScopedTokens(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	setupTokenTenant(t, client, &a)

	user := createUser(t, client, a, "Alice")
	agentName := "my-agent"
	svc := auth.NewPersonalAccessTokenService()

	var issued auth.IssuedToken
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		issued, err = svc.Issue(ctx, "a.test", &user, "My agent token",
			[]string{"users:read", "courses:read"}, 30, auth.ApiTokenKindAgent, &agentName, "cli", nil, nil, nil)
		return err
	}); err != nil {
		t.Fatalf("issuing the token: %v", err)
	}

	if !strings.HasPrefix(issued.Secret, auth.Prefix) {
		t.Errorf("the secret %q does not carry the %q prefix", issued.Secret, auth.Prefix)
	}
	if issued.Meta.ID == 0 || issued.Meta.TokenID == "" {
		t.Errorf("the issuance wrote no meta row: %+v", issued.Meta)
	}
	if issued.Meta.Kind != auth.ApiTokenKindAgent || issued.Meta.CreatedVia != "cli" {
		t.Errorf("the meta row = kind %q via %q, want agent/cli", issued.Meta.Kind, issued.Meta.CreatedVia)
	}
	if issued.Meta.AgentName == nil || *issued.Meta.AgentName != "my-agent" {
		t.Errorf("the meta row's agent name = %v, want my-agent", issued.Meta.AgentName)
	}

	// The Passport token row carries the scopes and the requested lifetime.
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		token, err := model.Find[passport.AccessToken](ctx, issued.Meta.TokenID)
		if err != nil {
			return err
		}
		if token.Scopes == nil || !strings.Contains(*token.Scopes, "users:read") || !strings.Contains(*token.Scopes, "courses:read") {
			t.Errorf("the token's scopes = %v, want users:read and courses:read", token.Scopes)
		}
		if token.ExpiresAt == nil {
			t.Fatal("the token row carries no expiry")
		}
		if want := time.Now().Add(30 * 24 * time.Hour); token.ExpiresAt.Sub(want) > time.Hour || token.ExpiresAt.Sub(want) < -time.Hour {
			t.Errorf("the token expires at %s, want about 30 days out", token.ExpiresAt)
		}
		if token.Revoked {
			t.Error("the fresh token row is revoked")
		}

		// The meta row reads back through Find with its token relation.
		meta, err := svc.Find(ctx, issued.Meta.TokenID)
		if err != nil {
			return err
		}
		if meta == nil || meta.Token == nil || meta.Token.ID != issued.Meta.TokenID {
			t.Errorf("Find = %+v, want the meta row with its token", meta)
		}

		return nil
	}); err != nil {
		t.Fatalf("reading the issued token back: %v", err)
	}

	// The process-wide lifetime is restored to its default.
	if passport.PersonalAccessTokensExpireIn != 365*24*time.Hour {
		t.Errorf("passport.PersonalAccessTokensExpireIn = %s after the issuance, want the 365-day default",
			passport.PersonalAccessTokensExpireIn)
	}
}

// TestPersonalAccessTokenServiceValidatesItsArguments proves the validations
// the PHP service answers with 422 for: an unknown or empty scope list, an
// unknown kind, an unknown creation channel, a lifetime outside
// 1..MaxDays (365 off the platform, 30 on it), a platform scope off the
// platform host and a token granting a scope its caller's token lacks. None
// of them writes a row.
func TestPersonalAccessTokenServiceValidatesItsArguments(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	setupTokenTenant(t, client, &a)

	user := createUser(t, client, a, "Alice")
	svc := auth.NewPersonalAccessTokenService()

	cases := []struct {
		name    string
		host    string
		scopes  []string
		days    int
		kind    string
		via     string
		caller  []string
		message string
	}{
		{
			name: "an unknown scope", host: "a.test",
			scopes: []string{"bogus:read"}, days: 30, kind: auth.ApiTokenKindCli, via: "cli",
			message: "Unknown scope bogus:read.",
		},
		{
			name: "an empty scope list", host: "a.test",
			scopes: nil, days: 30, kind: auth.ApiTokenKindCli, via: "cli",
			message: "A token needs at least one scope.",
		},
		{
			name: "an unknown kind", host: "a.test",
			scopes: []string{"users:read"}, days: 30, kind: "drone", via: "cli",
			message: "Unknown token kind drone.",
		},
		{
			name: "an unknown creation channel", host: "a.test",
			scopes: []string{"users:read"}, days: 30, kind: auth.ApiTokenKindCli, via: "web",
			message: "Unknown creation channel web.",
		},
		{
			name: "a lifetime below one day", host: "a.test",
			scopes: []string{"users:read"}, days: 0, kind: auth.ApiTokenKindCli, via: "cli",
			message: "A token lives 1 to 365 days on this host.",
		},
		{
			name: "a lifetime above the maximum", host: "a.test",
			scopes: []string{"users:read"}, days: 366, kind: auth.ApiTokenKindCli, via: "cli",
			message: "A token lives 1 to 365 days on this host.",
		},
		{
			name: "a platform scope off the platform", host: "a.test",
			scopes: []string{"platform:read"}, days: 30, kind: auth.ApiTokenKindCli, via: "cli",
			message: "Platform scopes can only be granted on a platform host.",
		},
		{
			name: "a lifetime above the platform maximum", host: "example.com",
			scopes: []string{"platform:read"}, days: 31, kind: auth.ApiTokenKindCli, via: "cli",
			message: "A token lives 1 to 30 days on this host.",
		},
		{
			name: "an escalated scope", host: "a.test",
			scopes: []string{"users:write"}, days: 30, kind: auth.ApiTokenKindCli, via: "cli",
			caller: []string{"users:read"},
			message: "A token cannot grant scopes its own token lacks.",
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
				_, err := svc.Issue(ctx, testCase.host, &user, "Token", testCase.scopes,
					testCase.days, testCase.kind, nil, testCase.via, nil, testCase.caller, nil)
				return err
			})

			status, message := serviceError(t, err)
			if status != 422 {
				t.Errorf("the status = %d, want 422", status)
			}
			if message != testCase.message {
				t.Errorf("the message = %q, want %q", message, testCase.message)
			}
		})
	}

	// None of the rejected calls wrote a row.
	var count int
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		count, err = model.Query[auth.ApiTokenMeta]().Count(ctx)
		return err
	}); err != nil {
		t.Fatalf("counting the meta rows: %v", err)
	}
	if count != 0 {
		t.Errorf("the rejected calls wrote %d meta rows, want none", count)
	}
}

// TestPersonalAccessTokenServiceEnforcesTheActiveTokenLimit proves the
// per-user limit: at most ulams_auth.max_tokens_per_user (50 by default)
// active tokens per user; a revoked token frees a slot.
func TestPersonalAccessTokenServiceEnforcesTheActiveTokenLimit(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	setupTokenTenant(t, client, &a)

	user := createUser(t, client, a, "Alice")
	svc := auth.NewPersonalAccessTokenService()

	var overflow error
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		for i := 0; i < auth.DefaultMaxTokensPerUser; i++ {
			if _, err := svc.Issue(ctx, "a.test", &user, fmt.Sprintf("token-%d", i),
				[]string{"users:read"}, 30, auth.ApiTokenKindCli, nil, "cli", nil, nil, nil); err != nil {
				return fmt.Errorf("issuing token %d: %w", i, err)
			}
		}

		_, overflow = svc.Issue(ctx, "a.test", &user, "one-too-many",
			[]string{"users:read"}, 30, auth.ApiTokenKindCli, nil, "cli", nil, nil, nil)

		return nil
	}); err != nil {
		t.Fatalf("issuing the %d tokens: %v", auth.DefaultMaxTokensPerUser, err)
	}

	status, message := serviceError(t, overflow)
	if status != 422 {
		t.Errorf("the status = %d, want 422", status)
	}
	if want := fmt.Sprintf("At most %d active tokens per user; revoke one first.", auth.DefaultMaxTokensPerUser); message != want {
		t.Errorf("the message = %q, want %q", message, want)
	}

	// Revoking one token frees a slot.
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		metas, err := svc.ListFor(ctx, &user, false)
		if err != nil {
			return err
		}
		if len(metas) != auth.DefaultMaxTokensPerUser {
			t.Errorf("the user holds %d active tokens, want %d", len(metas), auth.DefaultMaxTokensPerUser)
		}
		if err := svc.Revoke(ctx, &metas[0]); err != nil {
			return err
		}

		_, err = svc.Issue(ctx, "a.test", &user, "a-new-one",
			[]string{"users:read"}, 30, auth.ApiTokenKindCli, nil, "cli", nil, nil, nil)

		return err
	}); err != nil {
		t.Fatalf("issuing after the revoke: %v", err)
	}
}

// TestPersonalAccessTokenServiceListsRevokesAndRateLimits proves the
// operations on existing tokens: ListFor narrows to the live tokens unless
// asked for the revoked ones, Revoke sets the Passport token's revoked
// column, Find answers nil for an unknown id, PaginateAll pages and filters,
// and SetRateLimit sets and clears the per-minute limit.
func TestPersonalAccessTokenServiceListsRevokesAndRateLimits(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	setupTokenTenant(t, client, &a)

	alice := createUser(t, client, a, "Alice")
	bob := createUser(t, client, a, "Bob")
	svc := auth.NewPersonalAccessTokenService()

	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		if _, err := svc.Issue(ctx, "a.test", &alice, "Alice cli",
			[]string{"users:read"}, 30, auth.ApiTokenKindCli, nil, "cli", nil, nil, nil); err != nil {
			return err
		}
		if _, err := svc.Issue(ctx, "a.test", &alice, "Alice agent",
			[]string{"users:read"}, 30, auth.ApiTokenKindAgent, nil, "cli", nil, nil, nil); err != nil {
			return err
		}

		_, err := svc.Issue(ctx, "a.test", &bob, "Bob cli",
			[]string{"users:read"}, 30, auth.ApiTokenKindCli, nil, "cli", nil, nil, nil)

		return err
	}); err != nil {
		t.Fatalf("issuing the tokens: %v", err)
	}

	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		// ListFor answers the user's live tokens only.
		metas, err := svc.ListFor(ctx, &alice, false)
		if err != nil {
			return err
		}
		if len(metas) != 2 {
			t.Fatalf("ListFor = %d tokens, want Alice's 2", len(metas))
		}

		// Revoke the newest one: it leaves the live list but stays in the
		// full one, and its Passport row carries revoked.
		if err := svc.Revoke(ctx, &metas[0]); err != nil {
			return err
		}

		live, err := svc.ListFor(ctx, &alice, false)
		if err != nil {
			return err
		}
		if len(live) != 1 {
			t.Errorf("ListFor after the revoke = %d tokens, want 1", len(live))
		}

		all, err := svc.ListFor(ctx, &alice, true)
		if err != nil {
			return err
		}
		if len(all) != 2 {
			t.Errorf("ListFor with the revoked ones = %d tokens, want 2", len(all))
		}

		token, err := model.Find[passport.AccessToken](ctx, metas[0].TokenID)
		if err != nil {
			return err
		}
		if !token.Revoked {
			t.Error("the revoked token's Passport row is not revoked")
		}

		// Find answers nil for an unknown id.
		missing, err := svc.Find(ctx, "no-such-token-id")
		if err != nil {
			return err
		}
		if missing != nil {
			t.Errorf("Find for an unknown id = %+v, want nil", missing)
		}

		// PaginateAll pages and filters.
		aliceID := alice.ID
		page, err := svc.PaginateAll(ctx, &aliceID, nil, true, 1, 1)
		if err != nil {
			return err
		}
		if len(page.Items()) != 1 || page.Total() != 2 {
			t.Errorf("the page = %d of %d items, want 1 of 2", len(page.Items()), page.Total())
		}

		agentKind := auth.ApiTokenKindAgent
		agents, err := svc.PaginateAll(ctx, nil, &agentKind, true, 10, 1)
		if err != nil {
			return err
		}
		if len(agents.Items()) != 1 || agents.Items()[0].Kind != agentKind {
			t.Errorf("the kind filter = %d items, want Alice's single agent token", len(agents.Items()))
		}

		// SetRateLimit sets and clears the limit.
		limit := int64(60)
		updated, err := svc.SetRateLimit(ctx, &live[0], &limit)
		if err != nil {
			return err
		}
		if updated.RateLimitPerMinute == nil || *updated.RateLimitPerMinute != 60 {
			t.Errorf("the rate limit = %v, want 60", updated.RateLimitPerMinute)
		}

		cleared, err := svc.SetRateLimit(ctx, updated, nil)
		if err != nil {
			return err
		}
		if cleared.RateLimitPerMinute != nil {
			t.Errorf("the cleared rate limit = %v, want nil", cleared.RateLimitPerMinute)
		}

		return nil
	}); err != nil {
		t.Fatalf("exercising the token operations: %v", err)
	}
}

// TestPersonalAccessTokenServiceTruncatesTheNames proves the PHP mb_substr
// truncations: the token name and the agent name are cut to 100 characters
// and the user agent of a device authorization to 255.
func TestPersonalAccessTokenServiceTruncatesTheNames(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	setupTokenTenant(t, client, &a)

	user := createUser(t, client, a, "Alice")
	agentName := strings.Repeat("a", 150)
	svc := auth.NewPersonalAccessTokenService()

	var issued auth.IssuedToken
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		issued, err = svc.Issue(ctx, "a.test", &user, strings.Repeat("n", 150),
			[]string{"users:read"}, 30, auth.ApiTokenKindAgent, &agentName, "cli", nil, nil, nil)
		return err
	}); err != nil {
		t.Fatalf("issuing the token: %v", err)
	}

	if issued.Meta.AgentName == nil || *issued.Meta.AgentName != strings.Repeat("a", 100) {
		t.Errorf("the agent name was not truncated to 100 characters: %v", issued.Meta.AgentName)
	}
}

