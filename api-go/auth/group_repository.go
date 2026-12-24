package auth

import (
	"context"
	"errors"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/compat"
	"app/core"
)

// This file ports Ulams\Auth\Repositories\UserGroupRepository
// (api/packages/auth/src/Repositories/UserGroupRepository.php), the
// repository the group service uses. It embeds the core BaseRepository over
// the auth Group — Create, Update, Delete and the rest come from the base,
// the way the PHP repository inherits them from
// Ulams\Core\Repositories\BaseRepository — and adds the repository's own
// orderBy plus the soft-delete scoping the PHP Group's SoftDeletes trait
// gives every Eloquent query automatically. Every function takes
// context.Context first, so the tenant's database flows through. See
// port/packages/auth/deviations.md.

// UserGroupRepository is the Go port of
// Ulams\Auth\Repositories\UserGroupRepository. The PHP repository's model()
// resolves the auth Group through the container; the Go port is generic over
// the auth Group type. The PHP $fieldSearchable is empty; the Go base type
// carries the same empty list.
type UserGroupRepository struct {
	core.BaseRepository[Group]
}

// NewUserGroupRepository builds the repository.
func NewUserGroupRepository() *UserGroupRepository {
	return &UserGroupRepository{
		BaseRepository: core.BaseRepository[Group]{
			FieldsSearchable: []string{},
		},
	}
}

// Query builds a fresh query over the tenant's groups carrying the
// soft-delete scope the PHP Group's SoftDeletes trait adds to every Eloquent
// query automatically. The base repository's queries run unscoped; every
// read path below goes through this builder so a soft-deleted group stays
// invisible, the way the PHP queries never see one.
func (r *UserGroupRepository) Query() *model.Builder[Group] {
	return model.Query[Group]().Scope(compat.NotDeleted[Group]())
}

// QueryWithAppliedCriteria shadows the base method: a fresh scoped query
// with the criteria applied, the Go port of BaseRepository::
// queryWithAppliedCriteria over the soft-deleting Group model.
func (r *UserGroupRepository) QueryWithAppliedCriteria(criteria []core.Criterion[Group]) *model.Builder[Group] {
	return r.ApplyCriteria(r.Query(), criteria)
}

// Find shadows the base method: the group with the id, or nil when none
// matches. The scoped query keeps a soft-deleted group out, the way the PHP
// Eloquent find never answers one.
func (r *UserGroupRepository) Find(ctx context.Context, id int64, columns ...string) (*Group, error) {
	group, err := r.Query().
		WhereEq("id", id).
		First(ctx)
	if err != nil {
		var notFound *db.NotFoundError
		if errors.As(err, &notFound) {
			return nil, nil
		}

		return nil, err
	}

	return &group, nil
}

// Update shadows the base method: it writes an input map onto the group with
// an id. The scoped find answers the *db.NotFoundError for a missing or
// soft-deleted group first, the way the PHP BaseRepository::update's
// findOrFail throws; the write then goes through the base method.
func (r *UserGroupRepository) Update(ctx context.Context, input map[string]any, id int64) (Group, error) {
	group, err := r.Find(ctx, id)
	if err != nil {
		return Group{}, err
	}

	if group == nil {
		return Group{}, &db.NotFoundError{Table: "groups"}
	}

	return r.BaseRepository.Update(ctx, input, id)
}

// Delete shadows the base method: it removes the group with an id and
// answers whether a row was removed. The PHP Group soft-deletes — Eloquent's
// delete stamps deleted_at — so the port stamps deleted_at through
// compat.SoftDelete instead of the base method's hard delete.
func (r *UserGroupRepository) Delete(ctx context.Context, id int64) (bool, error) {
	group, err := r.Find(ctx, id)
	if err != nil {
		return false, err
	}

	if group == nil {
		return false, &db.NotFoundError{Table: "groups"}
	}

	if err := compat.SoftDelete(ctx, group); err != nil {
		return false, err
	}

	return true, nil
}

// OrderBy is the Go port of UserGroupRepository::orderBy: the query ordered
// by the order column and direction. The "parent_name" column orders by the
// aggregated parent name — the PHP withAggregate('parent', 'name'); the
// framework has no WithAggregate, so the port orders by a correlated
// subquery selecting the parent's name. Any other column orders by the
// column itself, defaulting to "id" ascending the way the PHP defaults do.
func (r *UserGroupRepository) OrderBy(q *model.Builder[Group], orderDto core.OrderDto) *model.Builder[Group] {
	column := "id"
	if orderDto.OrderBy != nil && *orderDto.OrderBy != "" {
		column = *orderDto.OrderBy
	}

	desc := orderDto.Order != nil && strings.EqualFold(*orderDto.Order, "desc")

	if column == "parent_name" {
		expr := "(select parent_groups.name from groups parent_groups where parent_groups.id = groups.parent_id)"
		if desc {
			return q.OrderByRaw(expr + " desc")
		}

		return q.OrderByRaw(expr)
	}

	if desc {
		return q.OrderByDesc(column)
	}

	return q.OrderBy(column)
}