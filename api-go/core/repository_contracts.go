package core

import (
	"context"

	"go.laravel.com/model"
	"go.laravel.com/pagination"

	"app/models"
)

// This file ports the repository contracts every package repository builds
// on (api/packages/core/src/Repositories/Contracts): BaseRepositoryContract,
// UserableRepositoryContract and ActivationContract. They are core-internal
// interfaces, not api-go/contracts entries — the PHP contracts live in the
// core package too, and the ported packages reach them by importing
// app/core (see port/CONTRACTS.md and port/packages/core/deviations.md).
//
// The PHP contracts are untyped (Eloquent models); the Go port is generic
// over the repository's model type T, the way the PHP BaseRepository is
// generic over the model() it returns. Every method that touches the
// database takes context.Context first, so the tenant's database flows
// through; the pure builder methods (AllQuery, ApplyCriteria,
// QueryWithAppliedCriteria, ApplyPaginationDto, AllInUserContextQuery,
// GetFieldsSearchable) take no context, the way the PHP methods take no
// connection.

// BaseRepositoryContract is the Go port of
// Ulams\Core\Repositories\Contracts\BaseRepositoryContract: the operations
// every package repository offers. The PHP BaseRepository (task 101003)
// implements it as a generic base type the package repositories embed.
type BaseRepositoryContract[T any] interface {
	// Paginate answers one page of the rows, the Go port of
	// paginate(int $perPage, array $columns = ['*']).
	Paginate(ctx context.Context, perPage int, columns ...string) (*pagination.Paginator[T], error)

	// AllQuery answers the query with the searchable-field filters and the
	// pagination applied, the Go port of
	// allQuery(array $search = [], ?int $skip = null, ?int $limit = null).
	// The search keys outside GetFieldsSearchable are ignored, the way the
	// PHP filters them; a search value that is a two-element list compares
	// with an operator (PHP's [$op, $value]), any other value compares with
	// equality through the morph-aware QueryValue.
	AllQuery(search map[string]any, skip, limit *int) *model.Builder[T]

	// All answers every row the search matches, ordered, the Go port of
	// all(array $search = [], ?int $skip = null, ?int $limit = null, array
	// $columns = ['*'], string $orderDirection = 'asc', string $orderColumn
	// = 'id').
	All(ctx context.Context, search map[string]any, skip, limit *int, columns []string, orderDirection, orderColumn string) ([]T, error)

	// AllPaginated answers the rows with the DTO's skip and limit applied,
	// the Go port of allPaginated(PaginationDto $pagination, array $search
	// = [], array $columns = ['*']). The PHP answers a collection with the
	// pagination applied, not a paginator, despite the name; the Go port
	// keeps that behaviour.
	AllPaginated(ctx context.Context, paginationDto PaginationDto, search map[string]any, columns []string) ([]T, error)

	// AllWithOrder answers the rows ordered by an explicit column and
	// direction, the Go port of allWithOrder(array $search = [], ?int $skip
	// = null, ?int $limit = null, ?string $orderBy = null, string $direction
	// = 'asc', array $columns = ['*']). A nil orderBy adds no order clause.
	AllWithOrder(ctx context.Context, search map[string]any, skip, limit *int, orderBy *string, direction string, columns []string) ([]T, error)

	// Create stores a row from an input map, the Go port of
	// create(array $input).
	Create(ctx context.Context, input map[string]any) (T, error)

	// AllIn answers the rows whose column holds one of the list's values,
	// the Go port of allIn(string $column, Collection $list).
	AllIn(ctx context.Context, column string, list any) ([]T, error)

	// CreateUsingModel stores a prepared model, the Go port of
	// createUsingModel(Model $model).
	CreateUsingModel(ctx context.Context, m T) (T, error)

	// SearchByCriteria answers the rows the criteria match, paginated, the
	// Go port of searchByCriteria(array $criteria, ?int $skip = null,
	// ?int $limit = null).
	SearchByCriteria(ctx context.Context, criteria []Criterion[T], skip, limit *int) ([]T, error)

	// ApplyCriteria applies the criteria to a query, the Go port of
	// applyCriteria(Builder $query, array $criteria).
	ApplyCriteria(q *model.Builder[T], criteria []Criterion[T]) *model.Builder[T]

	// QueryWithAppliedCriteria answers a fresh query with the criteria
	// applied, the Go port of queryWithAppliedCriteria(array $criteria).
	QueryWithAppliedCriteria(criteria []Criterion[T]) *model.Builder[T]

	// GetFieldsSearchable answers the columns the search filters read, the
	// Go port of getFieldsSearchable(); the PHP declares it abstract, the
	// Go repository provides it.
	GetFieldsSearchable() []string

	// Remove deletes a row, the Go port of remove(Model $model).
	Remove(ctx context.Context, m T) error

	// GetEmptyColumns answers the table's columns mapped to empty strings,
	// the Go port of getEmptyColumns(): object. The PHP returns a stdClass;
	// the Go port answers a map.
	GetEmptyColumns(ctx context.Context) (map[string]any, error)

	// Find answers the row with an id, or nil when none matches, the Go
	// port of find(int $id, array $columns = ['*']): ?Model.
	Find(ctx context.Context, id int64, columns ...string) (*T, error)

	// Update writes an input map onto a row, the Go port of
	// update(array $input, int $id).
	Update(ctx context.Context, input map[string]any, id int64) (T, error)

	// Delete removes the row with an id, the Go port of delete(int $id):
	// ?bool.
	Delete(ctx context.Context, id int64) (bool, error)

	// DeleteWhere removes the rows a payload matches, the Go port of
	// deleteWhere(array $payload): ?bool.
	DeleteWhere(ctx context.Context, payload map[string]any) (bool, error)

	// Count answers the number of rows, the Go port of count(): int.
	Count(ctx context.Context) (int, error)

	// CountByCriteria answers the number of rows the criteria match, the Go
	// port of countByCriteria(array $criteria).
	CountByCriteria(ctx context.Context, criteria []Criterion[T]) (int, error)

	// LikeParam answers the operator and the pattern a search query uses,
	// the Go port of likeParam(string $query): array. The PHP answers
	// ['ILIKE', '%q%'] on pgsql and ['LIKE', '%q%'] elsewhere; the Go port
	// reads the connection's dialect from the context and answers the same
	// pair.
	LikeParam(ctx context.Context, query string) []any

	// Patch updates the row the DTO identifies, the Go port of
	// patch(CompareDtoContract $dto): the PHP updateOrCreate's the row by
	// the DTO's identifier.
	Patch(ctx context.Context, dto CompareDtoContract) (T, error)

	// ApplyPaginationDto applies a DTO's skip and limit to a query, the Go
	// port of applyPaginationDto($query, PaginationDto $dto).
	ApplyPaginationDto(q *model.Builder[T], dto PaginationDto) *model.Builder[T]
}

// UserableRepositoryContract is the Go port of
// Ulams\Core\Repositories\Contracts\UserableRepositoryContract: the
// operations a repository offers in the context of one user. The PHP takes
// any Authenticatable and reads its key; the Go port takes the app's user
// model, whose ID field carries the key (see
// port/packages/core/deviations.md). The userKey parameter names the column
// that carries the user id, 'user_id' by default in the PHP callers.
type UserableRepositoryContract[T any] interface {
	// AllInUserContextQuery answers the query with the user's rows and the
	// search filters applied, the Go port of
	// allInUserContextQuery(User $user, array $search = [], ?int $skip =
	// null, ?int $limit = null, array $columns = ['*'], string $user_key =
	// 'user_id').
	AllInUserContextQuery(user *models.User, search map[string]any, skip, limit *int, columns []string, userKey string) *model.Builder[T]

	// AllInUserContext answers the user's rows, the Go port of
	// allInUserContext.
	AllInUserContext(ctx context.Context, user *models.User, search map[string]any, skip, limit *int, columns []string, userKey string) ([]T, error)

	// CreateAsUser stores a row owned by the user, the Go port of
	// createAsUser(User $user, array $input, string $user_key = 'user_id').
	CreateAsUser(ctx context.Context, user *models.User, input map[string]any, userKey string) (T, error)

	// UpdateAsUser writes an input map onto the user's row, the Go port of
	// updateAsUser(User $user, array $input, int $id, string $user_key =
	// 'user_id').
	UpdateAsUser(ctx context.Context, user *models.User, input map[string]any, id int64, userKey string) (T, error)

	// DeleteAsUser removes the user's row, the Go port of
	// deleteAsUser(int $id, User $user, string $userKey = 'user_id'): ?bool.
	DeleteAsUser(ctx context.Context, id int64, user *models.User, userKey string) (bool, error)
}

// ActivationContract is the Go port of
// Ulams\Core\Repositories\Contracts\ActivationContract: a repository that
// answers the active rows of its table. The PHP Activationable trait
// (getActive(), is_active = true) is the Go port's GetActive helper in
// activationable.go; a repository that embeds the base type satisfies the
// contract through it.
type ActivationContract[T any] interface {
	// GetActive answers the rows whose is_active column is true, the Go
	// port of getActive(): Collection.
	GetActive(ctx context.Context) ([]T, error)
}