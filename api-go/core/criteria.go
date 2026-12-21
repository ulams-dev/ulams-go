package core

import (
	"context"
	"time"

	"go.laravel.com/model"

	"app/models"
	"app/permissions"
)

// This file ports the criteria system every package repository builds on
// (api/packages/core/src/Repositories/Criteria): the Criterion contract,
// the primitives under Primitives/ and the domain criteria the packages'
// repositories use. A criterion applies its where clause to the query
// builder the repository passes it; the repositories (task 101003) range
// over a criteria list and apply each one. See
// port/packages/core/deviations.md for the deliberate differences.

// Criterion applies a where clause to the query builder a repository passes
// it, the Go port of the abstract Ulams\Core\Repositories\Criteria\Criterion
// class. PHP's abstract class becomes a Go interface with per-criterion
// types, generic over the model type T the query runs against (see
// port/packages/core/deviations.md).
type Criterion[T any] interface {
	// Apply adds the criterion's condition to q and answers the builder to
	// keep, the way the PHP apply does.
	Apply(*model.Builder[T]) *model.Builder[T]
}

// DateCriterion adds a where-date condition on a column, the Go port of
// Primitives\DateCriterion: PHP's whereDate($key, $operator, $value).
type DateCriterion[T any] struct {
	key      string
	value    any
	operator string
}

// NewDateCriterion builds the criterion, the Go port of the DateCriterion
// constructor: the column, the value to compare and the operator, the PHP
// argument order (key, value, operator).
func NewDateCriterion[T any](key string, value any, operator string) *DateCriterion[T] {
	return &DateCriterion[T]{key: key, value: value, operator: operator}
}

// Apply adds the where-date condition.
func (c DateCriterion[T]) Apply(q *model.Builder[T]) *model.Builder[T] {
	return q.WhereDate(c.key, c.operator, c.value)
}

// DoesntHasCriterion keeps the rows that have no related model matching a
// closure, the Go port of Primitives\DoesntHasCriterion: PHP's
// whereDoesntHave($key, $value). The closure filters the related model R;
// a nil closure keeps the rows that have no related model at all, the way
// Eloquent's whereDoesntHave treats a null callback.
type DoesntHasCriterion[T any, R any] struct {
	relation string
	query    func(*model.Builder[R]) *model.Builder[R]
}

// NewDoesntHasCriterion builds the criterion: the relation name and the
// closure that filters the related models, which may be nil.
func NewDoesntHasCriterion[T any, R any](relation string, query func(*model.Builder[R]) *model.Builder[R]) *DoesntHasCriterion[T, R] {
	return &DoesntHasCriterion[T, R]{relation: relation, query: query}
}

// Apply adds the doesnt-have condition.
func (c DoesntHasCriterion[T, R]) Apply(q *model.Builder[T]) *model.Builder[T] {
	if c.query == nil {
		return q.DoesntHave(c.relation)
	}

	return q.DoesntHaveWhere(c.relation, c.query)
}

// EqualCriterion adds an equality condition, the Go port of
// Primitives\EqualCriterion: PHP's where($key, MorphMap::queryValue($query,
// $key, $value)). The comparison canonicalises a morph column's value the
// way the PHP does — a class name on a "*_type" column matches the rows
// stored as its alias (the core package's QueryValue).
type EqualCriterion[T any] struct {
	key   string
	value any
}

// NewEqualCriterion builds the criterion: the column and the value.
func NewEqualCriterion[T any](key string, value any) *EqualCriterion[T] {
	return &EqualCriterion[T]{key: key, value: value}
}

// Apply adds the equality condition.
func (c EqualCriterion[T]) Apply(q *model.Builder[T]) *model.Builder[T] {
	return q.WhereEq(c.key, QueryValue(c.key, c.value))
}

// HasCriterion keeps the rows that have at least one related model matching
// a closure, the Go port of Primitives\HasCriterion: PHP's
// whereHas($key, $value). The closure filters the related model R; a nil
// closure keeps the rows that have any related model, the way Eloquent's
// whereHas treats a null callback.
type HasCriterion[T any, R any] struct {
	relation string
	query    func(*model.Builder[R]) *model.Builder[R]
}

// NewHasCriterion builds the criterion: the relation name and the closure
// that filters the related models, which may be nil.
func NewHasCriterion[T any, R any](relation string, query func(*model.Builder[R]) *model.Builder[R]) *HasCriterion[T, R] {
	return &HasCriterion[T, R]{relation: relation, query: query}
}

// Apply adds the has condition.
func (c HasCriterion[T, R]) Apply(q *model.Builder[T]) *model.Builder[T] {
	if c.query == nil {
		return q.Has(c.relation)
	}

	return q.HasWhere(c.relation, c.query)
}

// InCriterion adds an in condition, the Go port of Primitives\InCriterion:
// PHP's whereIn($key, $value). The value is a slice or a subquery, the way
// the framework's WhereIn takes it.
type InCriterion[T any] struct {
	key    string
	values any
}

// NewInCriterion builds the criterion: the column and the values.
func NewInCriterion[T any](key string, values any) *InCriterion[T] {
	return &InCriterion[T]{key: key, values: values}
}

// Apply adds the in condition.
func (c InCriterion[T]) Apply(q *model.Builder[T]) *model.Builder[T] {
	return q.WhereIn(c.key, c.values)
}

// IsNullCriterion adds an is-null condition, the Go port of
// Primitives\IsNullCriterion: PHP's whereNull($key). The PHP constructor
// also carries a value it never reads; the Go port drops it.
type IsNullCriterion[T any] struct {
	key string
}

// NewIsNullCriterion builds the criterion: the column.
func NewIsNullCriterion[T any](key string) *IsNullCriterion[T] {
	return &IsNullCriterion[T]{key: key}
}

// Apply adds the is-null condition.
func (c IsNullCriterion[T]) Apply(q *model.Builder[T]) *model.Builder[T] {
	return q.WhereNull(c.key)
}

// LikeCriterion adds a contains condition, the Go port of
// Primitives\LikeCriterion: PHP's where($key, 'LIKE', "%$value%"). The
// framework's WhereLike answers ILIKE on PostgreSQL and a case-insensitive
// LIKE elsewhere, the behaviour the PHP likeParam helper gives the
// repositories' search queries (see port/packages/core/deviations.md).
type LikeCriterion[T any] struct {
	key   string
	value string
}

// NewLikeCriterion builds the criterion: the column and the text to find
// anywhere in it.
func NewLikeCriterion[T any](key, value string) *LikeCriterion[T] {
	return &LikeCriterion[T]{key: key, value: value}
}

// Apply adds the like condition.
func (c LikeCriterion[T]) Apply(q *model.Builder[T]) *model.Builder[T] {
	return q.WhereLike(c.key, "%"+c.value+"%", false)
}

// ModelCriterion adds an equality condition on a model's primary key, the
// Go port of Primitives\ModelCriterion: PHP's where($key,
// $value->getKey()). The framework has no universal model interface that
// exposes the key, so the Go port takes the primary key value the caller
// reads off the model (see port/packages/core/deviations.md).
type ModelCriterion[T any] struct {
	key   string
	value any
}

// NewModelCriterion builds the criterion: the column and the primary key
// value.
func NewModelCriterion[T any](key string, value any) *ModelCriterion[T] {
	return &ModelCriterion[T]{key: key, value: value}
}

// Apply adds the equality condition.
func (c ModelCriterion[T]) Apply(q *model.Builder[T]) *model.Builder[T] {
	return q.WhereEq(c.key, c.value)
}

// NotNullCriterion adds an is-not-null condition, the Go port of
// Primitives\NotNullCriterion: PHP's whereNotNull($key).
type NotNullCriterion[T any] struct {
	key string
}

// NewNotNullCriterion builds the criterion: the column.
func NewNotNullCriterion[T any](key string) *NotNullCriterion[T] {
	return &NotNullCriterion[T]{key: key}
}

// Apply adds the is-not-null condition.
func (c NotNullCriterion[T]) Apply(q *model.Builder[T]) *model.Builder[T] {
	return q.WhereNotNull(c.key)
}

// WhereCriterion adds a condition with an explicit operator, the Go port of
// Primitives\WhereCriterion: PHP's where($key, $operator, $value).
type WhereCriterion[T any] struct {
	key      string
	value    any
	operator string
}

// NewWhereCriterion builds the criterion, the Go port of the WhereCriterion
// constructor: the column, the value and the operator, the PHP argument
// order (key, value, operator).
func NewWhereCriterion[T any](key string, value any, operator string) *WhereCriterion[T] {
	return &WhereCriterion[T]{key: key, value: value, operator: operator}
}

// Apply adds the condition.
func (c WhereCriterion[T]) Apply(q *model.Builder[T]) *model.Builder[T] {
	return q.Where(c.key, c.operator, c.value)
}

// WhereNotInOrIsNullCriterion keeps the rows whose column is not in a list
// or is null, the Go port of Primitives\WhereNotInOrIsNullCriterion: PHP's
// where(fn ($query) { $query->orWhereNotIn(...); $query->orWhereNull(...); }).
// The framework has no OrWhereNull, so the null leg compares with nil, which
// the query builder translates to IS NULL (see
// port/packages/core/deviations.md).
type WhereNotInOrIsNullCriterion[T any] struct {
	key    string
	values any
}

// NewWhereNotInOrIsNullCriterion builds the criterion: the column and the
// values the column must not hold.
func NewWhereNotInOrIsNullCriterion[T any](key string, values any) *WhereNotInOrIsNullCriterion[T] {
	return &WhereNotInOrIsNullCriterion[T]{key: key, values: values}
}

// Apply adds the grouped not-in-or-null condition.
func (c WhereNotInOrIsNullCriterion[T]) Apply(q *model.Builder[T]) *model.Builder[T] {
	return q.WhereGroup(func(g *model.Builder[T]) *model.Builder[T] {
		return g.WhereNotIn(c.key, c.values).OrWhere(c.key, "=", nil)
	})
}

// FileTagCriterion is the Go port of FileTagCriterion: an EqualCriterion on
// the file_tag column, the column the PHP files table carries the tag under.
// The PHP class extends EqualCriterion and defaults the key to 'file_tag';
// the Go port embeds EqualCriterion the same way.
type FileTagCriterion[T any] struct {
	EqualCriterion[T]
}

// NewFileTagCriterion builds the criterion: the tag value, and optionally
// the column, which defaults to file_tag the way the PHP constructor does.
func NewFileTagCriterion[T any](value string, key ...string) *FileTagCriterion[T] {
	column := "file_tag"
	if len(key) > 0 && key[0] != "" {
		column = key[0]
	}

	return &FileTagCriterion[T]{EqualCriterion[T]{key: column, value: value}}
}

// FileTypeCriterion is the Go port of FileTypeCriterion: an InCriterion on
// the file_extension column. The PHP class extends InCriterion and defaults
// the key to 'file_extension'; the Go port embeds InCriterion the same way.
type FileTypeCriterion[T any] struct {
	InCriterion[T]
}

// NewFileTypeCriterion builds the criterion: the extensions to keep, and
// optionally the column, which defaults to file_extension the way the PHP
// constructor does.
func NewFileTypeCriterion[T any](types []string, key ...string) *FileTypeCriterion[T] {
	column := "file_extension"
	if len(key) > 0 && key[0] != "" {
		column = key[0]
	}

	return &FileTypeCriterion[T]{InCriterion[T]{key: column, values: types}}
}

// PeriodCriterion keeps the rows whose date column falls inside a period,
// the Go port of PeriodCriterion: PHP's whereDate($key, '>=',
// $from->startOfDay()) and whereDate($key, '<=', $to->endOfDay()). The
// constructor normalises the boundaries the way the PHP constructor does.
// The framework has no Carbon, so the port holds time.Time values (see
// port/packages/core/deviations.md).
type PeriodCriterion[T any] struct {
	key  string
	from time.Time
	to   time.Time
}

// NewPeriodCriterion builds the criterion: the period boundaries and
// optionally the date column, which defaults to created_at the way the PHP
// constructor does. The from boundary moves to the start of its day and the
// to boundary to the end of its day.
func NewPeriodCriterion[T any](from, to time.Time, dateField ...string) *PeriodCriterion[T] {
	column := "created_at"
	if len(dateField) > 0 && dateField[0] != "" {
		column = dateField[0]
	}

	return &PeriodCriterion[T]{key: column, from: startOfDay(from), to: endOfDay(to)}
}

// Apply adds the two date conditions.
func (c PeriodCriterion[T]) Apply(q *model.Builder[T]) *model.Builder[T] {
	return q.WhereDate(c.key, ">=", c.from).WhereDate(c.key, "<=", c.to)
}

// RoleCriterion keeps the rows whose user holds a named role, the Go port
// of RoleCriterion. The PHP constructor looks the role up
// (Role::where('name', $role)->firstOrFail()) and applies
// whereHas('roles', fn ($q) => $q->where('role_id', $role->getKey())); the
// Go port does the same lookup and filters through the model_has_roles
// pivot, because the Go models carry no declared "roles" relation
// (see port/packages/core/deviations.md). The lookup answers the row whose
// name matches, without a guard filter, the way the PHP firstOrFail does.
type RoleCriterion[T any] struct {
	roleID int64
}

// NewRoleCriterion looks the role up and builds the criterion. It answers
// the lookup's error when no role carries the name, the way the PHP
// firstOrFail throws.
func NewRoleCriterion[T any](ctx context.Context, name string) (*RoleCriterion[T], error) {
	role, err := model.Query[permissions.Role]().WhereEq("name", name).First(ctx)
	if err != nil {
		return nil, err
	}

	return &RoleCriterion[T]{roleID: role.ID}, nil
}

// Apply adds the condition: the rows whose id appears as the model_id of a
// model_has_roles row holding the role on the user morph type.
func (c RoleCriterion[T]) Apply(q *model.Builder[T]) *model.Builder[T] {
	holders := model.Query[permissions.ModelHasRole]().
		Select("model_id").
		WhereEq("model_type", User).
		WhereEq("role_id", c.roleID)

	return q.WhereIn("id", holders)
}

// UserCriterion keeps the rows whose column equals a user's primary key,
// the Go port of UserCriterion: PHP's where($key, $user->getKey()). The PHP
// constructor takes any Authenticatable; the Go port takes the app's user
// model, whose ID field carries the key (see
// port/packages/core/deviations.md).
type UserCriterion[T any] struct {
	key  string
	user *models.User
}

// NewUserCriterion builds the criterion: the column and the user.
func NewUserCriterion[T any](key string, user *models.User) *UserCriterion[T] {
	return &UserCriterion[T]{key: key, user: user}
}

// Apply adds the equality condition.
func (c UserCriterion[T]) Apply(q *model.Builder[T]) *model.Builder[T] {
	return q.WhereEq(c.key, c.user.ID)
}

// UserSearchCriterion keeps the users whose first name, last name or email
// contains a text, the Go port of UserSearchCriterion: PHP's grouped
// where/orWhere on first_name, last_name and email with ILIKE on pgsql and
// LIKE elsewhere. The framework's WhereLike answers ILIKE on PostgreSQL and
// a case-insensitive LIKE elsewhere, so the port needs no driver check (see
// port/packages/core/deviations.md).
type UserSearchCriterion[T any] struct {
	value string
}

// NewUserSearchCriterion builds the criterion: the text to search for.
func NewUserSearchCriterion[T any](value string) *UserSearchCriterion[T] {
	return &UserSearchCriterion[T]{value: value}
}

// Apply adds the grouped search condition.
func (c UserSearchCriterion[T]) Apply(q *model.Builder[T]) *model.Builder[T] {
	pattern := "%" + c.value + "%"

	return q.WhereGroup(func(g *model.Builder[T]) *model.Builder[T] {
		return g.WhereLike("first_name", pattern, false).
			OrWhereLike("last_name", pattern, false).
			OrWhereLike("email", pattern, false)
	})
}