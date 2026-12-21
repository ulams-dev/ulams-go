package passport_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/passport"
	"app/tests"
	"app/tenancy"
	"app/tenancy/tenancytest"
)

// TestModelsRoundTripInTenantDatabases proves the oauth migrations run in
// both tenant databases and that the passport models map every column of the
// PHP tables: it inserts an AccessToken and a Client through the models in
// tenant a's context, reads them back and asserts the values, then checks
// tenant b's database holds the tables but none of tenant a's rows.
func TestModelsRoundTripInTenantDatabases(t *testing.T) {
	client := tests.New(t)
	a, b := tenancytest.TwoTenants(t, client)

	ctx := client.Context()

	clientID, err := uuid.NewV7()
	if err != nil {
		t.Fatalf("generating the client id: %v", err)
	}
	tokenID := "eyJ0eXAiOiJKV1QiLCJhbGciOiJSUzI1NiJ9.jwt-id-of-a-test-token"
	tokenName := "Test token"
	scopes := "*"
	expiresAt := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	secret := "$2y$10$ZXhhbXBsZS5jb21leGFtcGxlLmNvbQ"
	provider := "users"
	clientName := "Test client"
	redirectURIs := `["https://a.test/callback"]`
	grantTypes := `["personal_access","refresh_token"]`

	err = tenancy.Run(ctx, a, func(ctx context.Context) error {
		clientRow := passport.Client{
			ID:           clientID,
			Name:         clientName,
			Secret:       &secret,
			Provider:     &provider,
			RedirectURIs: redirectURIs,
			GrantTypes:   grantTypes,
		}
		if err := model.Create(ctx, &clientRow); err != nil {
			return fmt.Errorf("creating the client: %w", err)
		}

		token := passport.AccessToken{
			ID:        tokenID,
			ClientID:  clientID,
			Name:      &tokenName,
			Scopes:    &scopes,
			ExpiresAt: &expiresAt,
		}
		if err := model.Create(ctx, &token); err != nil {
			return fmt.Errorf("creating the access token: %w", err)
		}

		gotToken, err := model.Find[passport.AccessToken](ctx, tokenID)
		if err != nil {
			return fmt.Errorf("reading the access token back: %w", err)
		}
		if gotToken.ID != tokenID {
			t.Errorf("token id = %q, want %q", gotToken.ID, tokenID)
		}
		if gotToken.ClientID != clientID {
			t.Errorf("token client_id = %s, want %s", gotToken.ClientID, clientID)
		}
		if gotToken.UserID != nil {
			t.Errorf("token user_id = %d, want NULL", *gotToken.UserID)
		}
		if gotToken.Name == nil || *gotToken.Name != tokenName {
			t.Errorf("token name = %v, want %q", gotToken.Name, tokenName)
		}
		if gotToken.Scopes == nil || *gotToken.Scopes != scopes {
			t.Errorf("token scopes = %v, want %q", gotToken.Scopes, scopes)
		}
		if gotToken.Revoked {
			t.Error("token revoked = true, want false")
		}
		if gotToken.ExpiresAt == nil || !gotToken.ExpiresAt.UTC().Equal(expiresAt) {
			t.Errorf("token expires_at = %v, want %s", gotToken.ExpiresAt, expiresAt)
		}
		if gotToken.CreatedAt.IsZero() || gotToken.UpdatedAt.IsZero() {
			t.Errorf("token timestamps = %s / %s, want both set", gotToken.CreatedAt, gotToken.UpdatedAt)
		}

		gotClient, err := model.Find[passport.Client](ctx, clientID)
		if err != nil {
			return fmt.Errorf("reading the client back: %w", err)
		}
		if gotClient.ID != clientID {
			t.Errorf("client id = %s, want %s", gotClient.ID, clientID)
		}
		if gotClient.OwnerType != nil || gotClient.OwnerID != nil {
			t.Errorf("client owner = %v / %v, want NULL / NULL", gotClient.OwnerType, gotClient.OwnerID)
		}
		if gotClient.Name != clientName {
			t.Errorf("client name = %q, want %q", gotClient.Name, clientName)
		}
		if gotClient.Secret == nil || *gotClient.Secret != secret {
			t.Errorf("client secret = %v, want %q", gotClient.Secret, secret)
		}
		if gotClient.Provider == nil || *gotClient.Provider != provider {
			t.Errorf("client provider = %v, want %q", gotClient.Provider, provider)
		}
		if gotClient.RedirectURIs != redirectURIs {
			t.Errorf("client redirect_uris = %q, want %q", gotClient.RedirectURIs, redirectURIs)
		}
		if gotClient.GrantTypes != grantTypes {
			t.Errorf("client grant_types = %q, want %q", gotClient.GrantTypes, grantTypes)
		}
		if gotClient.Revoked {
			t.Error("client revoked = true, want false")
		}
		if gotClient.CreatedAt.IsZero() || gotClient.UpdatedAt.IsZero() {
			t.Errorf("client timestamps = %s / %s, want both set", gotClient.CreatedAt, gotClient.UpdatedAt)
		}

		return nil
	})
	if err != nil {
		t.Fatalf("tenant a: %v", err)
	}

	// Tenant b's database was migrated by the same migrations, so the tables
	// exist there, but tenant a's rows must not be visible.
	err = tenancy.Run(ctx, b, func(ctx context.Context) error {
		if _, err := model.Find[passport.AccessToken](ctx, tokenID); !db.IsNotFound(err) {
			return fmt.Errorf("tenant b sees the token %q: %v", tokenID, err)
		}
		if _, err := model.Find[passport.Client](ctx, clientID); !db.IsNotFound(err) {
			return fmt.Errorf("tenant b sees the client %s: %v", clientID, err)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("tenant b: %v", err)
	}
}