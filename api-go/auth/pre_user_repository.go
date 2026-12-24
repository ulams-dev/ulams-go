package auth

import (
	"context"

	"go.laravel.com/model"

	"app/core"
)

// This file ports Ulams\Auth\Repositories\PreUserRepository
// (api/packages/auth/src/Repositories/PreUserRepository.php) and its
// contract (Repositories/Contracts/PreUserRepositoryContract.php): the
// repository over the pre_users table, a social login identity that has not
// claimed an account yet. It embeds the core BaseRepository over the auth
// PreUser — the way the PHP repository inherits from
// Ulams\Core\Repositories\BaseRepository — and adds the token lookup. The
// Go port has no interface for the contract: the concrete type is the
// contract (see port/packages/auth/deviations.md).

// PreUserRepository is the Go port of
// Ulams\Auth\Repositories\PreUserRepository.
type PreUserRepository struct {
	core.BaseRepository[PreUser]
}

// NewPreUserRepository builds the repository.
func NewPreUserRepository() *PreUserRepository {
	return &PreUserRepository{
		BaseRepository: core.BaseRepository[PreUser]{
			FieldsSearchable: []string{"token", "first_name", "last_name", "email"},
		},
	}
}

// FindByToken is the Go port of PreUserRepository::findByToken: the pre user
// with the token. The PHP version answers firstOrFail, so an unknown token
// answers the framework's *db.NotFoundError — the PHP
// ModelNotFoundException's counterpart.
func (r *PreUserRepository) FindByToken(ctx context.Context, token string) (*PreUser, error) {
	preUser, err := model.Query[PreUser]().
		WhereEq("token", token).
		First(ctx)
	if err != nil {
		return nil, err
	}

	return &preUser, nil
}