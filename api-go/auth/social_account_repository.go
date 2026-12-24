package auth

import (
	"context"
	"errors"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/core"
)

// This file ports Ulams\Auth\Repositories\SocialAccountRepository
// (api/packages/auth/src/Repositories/SocialAccountRepository.php) and its
// contract (Repositories/Contracts/
// SocialAccountRepositoryContract.php): the repository over the
// social_accounts table, one social login identity of a user. It embeds the
// core BaseRepository over the auth SocialAccount — the way the PHP
// repository inherits from Ulams\Core\Repositories\BaseRepository — and adds
// the provider lookup. The Go port has no interface for the contract: the
// concrete type is the contract (see port/packages/auth/deviations.md).

// SocialAccountRepository is the Go port of
// Ulams\Auth\Repositories\SocialAccountRepository.
type SocialAccountRepository struct {
	core.BaseRepository[SocialAccount]
}

// NewSocialAccountRepository builds the repository.
func NewSocialAccountRepository() *SocialAccountRepository {
	return &SocialAccountRepository{
		BaseRepository: core.BaseRepository[SocialAccount]{
			FieldsSearchable: []string{"user_id", "provider", "provider_id"},
		},
	}
}

// FindByProviderAndProviderId is the Go port of
// SocialAccountRepository::findByProviderAndProviderId: the social account
// of the provider identity, or nil when none matches.
func (r *SocialAccountRepository) FindByProviderAndProviderId(ctx context.Context, provider, providerID string) (*SocialAccount, error) {
	social, err := model.Query[SocialAccount]().
		WhereEq("provider", provider).
		WhereEq("provider_id", providerID).
		First(ctx)
	if err != nil {
		var notFound *db.NotFoundError
		if errors.As(err, &notFound) {
			return nil, nil
		}

		return nil, err
	}

	return &social, nil
}