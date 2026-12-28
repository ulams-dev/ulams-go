package identity

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/str"

	"app/auth"
)

// This file ports Ulams\Identity\Services\Scim\ScimTokenService
// (api/packages/identity/src/Services/Scim/ScimTokenService.php): the SCIM
// bearer tokens (ADR 0121). They are Passport personal access tokens of kind
// `scim` and scope `scim:write`, held by one passwordless service user per
// provider. The user never signs in (no password, not verified, inactive), the
// token is the only credential, it is shown once, lives at most 365 days and
// at most two are active at a time, so a secret can be rotated without a gap:
// create the second, switch the client, revoke the first.
//
// The PHP class is a service the container injects; the Go port is a struct
// with a constructor. The PHP issue() reads the request host from
// request()->getHost(); the Go port takes it as an argument — the handler
// passes tenancy.ResolveHost(r). See port/packages/identity/deviations.md.

// ScimTokenMaxActive is the PHP ScimTokenService::MAX_ACTIVE constant: the
// most SCIM tokens one provider may hold active at a time, so a secret can be
// rotated without a gap.
const ScimTokenMaxActive = 2

// ScimTokenScope is the PHP ScimTokenService::SCOPE constant: the only scope
// a SCIM token carries.
const ScimTokenScope = "scim:write"

// ScimTokenService is the Go port of
// Ulams\Identity\Services\Scim\ScimTokenService.
type ScimTokenService struct{}

// NewScimTokenService builds the SCIM token service, the Go counterpart of
// the container's injection.
func NewScimTokenService() *ScimTokenService {
	return &ScimTokenService{}
}

// Issue is the Go port of ScimTokenService::issue: it mints a SCIM token for
// the provider's service user. At most ScimTokenMaxActive tokens may be
// active; when two already are it answers the *auth.ServiceError the PHP
// InvalidArgumentException answers with 422 (rotation: create the new token,
// switch the client, then revoke the old one). The secret is in the response
// only: the audit row names the token, never its value.
//
// host is the request's host, the Go counterpart of the request()->getHost()
// the PHP TokenScopes reads; the handler passes tenancy.ResolveHost(r).
func (s *ScimTokenService) Issue(ctx context.Context, host string, provider *IdentityProvider, name string, days int) (auth.IssuedToken, error) {
	user, err := s.serviceUser(ctx, provider)
	if err != nil {
		return auth.IssuedToken{}, err
	}

	active, err := s.active(ctx, user)
	if err != nil {
		return auth.IssuedToken{}, err
	}
	if len(active) >= ScimTokenMaxActive {
		return auth.IssuedToken{}, &auth.ServiceError{
			Message: "At most " + strconv.Itoa(ScimTokenMaxActive) +
				" SCIM tokens can be active for a provider; revoke one first " +
				"(rotation: create the new token, switch the client, then revoke the old one).",
			Status: http.StatusUnprocessableEntity,
		}
	}

	issued, err := auth.NewPersonalAccessTokenService().Issue(
		ctx, host, &user.User, name, []string{ScimTokenScope}, days,
		auth.ApiTokenKindScim, nil, "admin", nil, nil, nil,
	)
	if err != nil {
		return auth.IssuedToken{}, err
	}

	// The secret is in the response only: the audit row names the token,
	// never its value. The PHP record carries no actor, so the row's actor
	// falls back to the authenticated user or "system".
	var expiresAt any
	if issued.Token.ExpiresAt != nil {
		expiresAt = issued.Token.ExpiresAt.UTC().Format("2006-01-02T15:04:05-07:00")
	}
	subjectType := "token"
	subjectID := strconv.FormatInt(issued.Meta.ID, 10)
	providerID := provider.ID
	if _, err := Record(ctx, "scim.token_created", AuditContext{
		ProviderID:  &providerID,
		SubjectType: &subjectType,
		SubjectID:   &subjectID,
		Data: map[string]any{
			"token_id":   issued.Meta.TokenID,
			"name":       str.Take(name, 100),
			"expires_at": expiresAt,
		},
	}); err != nil {
		return auth.IssuedToken{}, err
	}

	return issued, nil
}

// List is the Go port of ScimTokenService::list: the provider's SCIM tokens,
// active and revoked, newest first. An empty list when the provider has no
// service user.
func (s *ScimTokenService) List(ctx context.Context, provider *IdentityProvider) ([]auth.ApiTokenMeta, error) {
	if provider.ScimUserID == nil {
		return nil, nil
	}

	user, err := FindUser(ctx, *provider.ScimUserID)
	if err != nil {
		return nil, err
	}
	if user == nil {
		return nil, nil
	}

	return auth.NewPersonalAccessTokenService().ListFor(ctx, &user.User, true)
}

// Find is the Go port of ScimTokenService::find: the SCIM token with the
// given id when it belongs to this provider's service user, nil otherwise.
func (s *ScimTokenService) Find(ctx context.Context, provider *IdentityProvider, tokenID string) (*auth.ApiTokenMeta, error) {
	meta, err := auth.NewPersonalAccessTokenService().Find(ctx, tokenID)
	if err != nil {
		return nil, err
	}
	if meta == nil || meta.Kind != auth.ApiTokenKindScim || provider.ScimUserID == nil {
		return nil, nil
	}

	// The PHP (int) $meta->token?->user_id !== (int) $provider->scim_user_id:
	// a token without a user counts as 0.
	var tokenUserID int64
	if meta.Token != nil && meta.Token.UserID != nil {
		tokenUserID = *meta.Token.UserID
	}
	if tokenUserID != *provider.ScimUserID {
		return nil, nil
	}

	return meta, nil
}

// Revoke is the Go port of ScimTokenService::revoke: the token stops working
// and the revocation is an audit row.
func (s *ScimTokenService) Revoke(ctx context.Context, provider *IdentityProvider, meta *auth.ApiTokenMeta) error {
	if err := auth.NewPersonalAccessTokenService().Revoke(ctx, meta); err != nil {
		return err
	}

	subjectType := "token"
	subjectID := strconv.FormatInt(meta.ID, 10)
	providerID := provider.ID
	_, err := Record(ctx, "scim.token_revoked", AuditContext{
		ProviderID:  &providerID,
		SubjectType: &subjectType,
		SubjectID:   &subjectID,
		Data:        map[string]any{"token_id": meta.TokenID},
	})

	return err
}

// RevokeAll is the Go port of ScimTokenService::revokeAll: every token of the
// provider stops working (the provider is deleted). It answers how many were
// active.
func (s *ScimTokenService) RevokeAll(ctx context.Context, provider *IdentityProvider) (int, error) {
	if provider.ScimUserID == nil {
		return 0, nil
	}

	user, err := FindUser(ctx, *provider.ScimUserID)
	if err != nil || user == nil {
		return 0, err
	}

	active, err := s.active(ctx, user)
	if err != nil {
		return 0, err
	}

	service := auth.NewPersonalAccessTokenService()
	for i := range active {
		if err := service.Revoke(ctx, &active[i]); err != nil {
			return 0, err
		}
	}

	return len(active), nil
}

// active answers the provider's service user's tokens that are neither
// revoked nor expired, the PHP ScimTokenService::active.
func (s *ScimTokenService) active(ctx context.Context, user *auth.User) ([]auth.ApiTokenMeta, error) {
	return auth.NewPersonalAccessTokenService().ListFor(ctx, &user.User, false)
}

// serviceUser is the Go port of ScimTokenService::serviceUser: the
// passwordless service user that owns the provider's SCIM tokens. It is
// created on first use — no password, no verified address, inactive, so it
// cannot sign in by any method, it only owns tokens — and the provider's
// scim_user_id is set to it.
func (s *ScimTokenService) serviceUser(ctx context.Context, provider *IdentityProvider) (*auth.User, error) {
	if provider.ScimUserID != nil {
		user, err := FindUser(ctx, *provider.ScimUserID)
		if err != nil {
			return nil, err
		}
		if user != nil {
			return user, nil
		}
	}

	email := "scim+" + provider.Slug + "@identity.invalid"
	found, err := WithTrashedUsers(ctx).
		WhereRaw("LOWER(email) = ?", email).
		First(ctx)

	var user *auth.User
	if err == nil {
		user = &found
	} else {
		var notFound *db.NotFoundError
		if !errors.As(err, &notFound) {
			return nil, err
		}
	}

	if user == nil {
		created, err := auth.NewUserService().Create(ctx, auth.UserSaveDto{
			FirstName: "SCIM",
			LastName:  str.Take(provider.Slug, 100),
			Email:     &email,
			IsActive:  false,
			Roles:     []string{},
			Verified:  false,
		})
		if err != nil {
			return nil, err
		}
		user = &created
	}

	provider.ScimUserID = &user.ID
	if err := model.Save(ctx, provider); err != nil {
		return nil, err
	}

	return user, nil
}