package core

import (
	"context"

	"go.laravel.com/model"
)

// This file ports the Activationable trait
// (api/packages/core/src/Repositories/Traits/Activationable.php). The PHP
// trait mixes getActive() into a repository and reads the repository's
// model; the Go port is a generic helper over the model type, and a
// repository that embeds the base type exposes it as the
// ActivationContract's GetActive method (repository_contracts.go).

// GetActive answers the active rows of a model's table, the Go port of the
// Activationable trait's getActive(): the rows whose is_active column is
// true. The context carries the tenant's database, the way every query of
// the port does.
func GetActive[T any](ctx context.Context) ([]T, error) {
	return model.Query[T]().
		WhereEq("is_active", true).
		Get(ctx)
}