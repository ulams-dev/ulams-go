package core

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/pagination"

	"app/models"
)

// This file ports Ulams\Core\Repositories\BaseRepository
// (api/packages/core/src/Repositories/BaseRepository.php), the abstract
// repository every package repository extends. The PHP class is abstract and
// resolves its model through the container (makeModel reads the model() the
// subclass names); the Go port is a generic base type over the model type T,
// so a package repository embeds BaseRepository[T] and the framework's
// generics carry the model — there is no container lookup and no makeModel
// instantiation to perform (see port/packages/core/deviations.md).
//
// Every method that touches the database takes context.Context first, so the
// tenant's database flows through; the pure builder methods (AllQuery,
// ApplyCriteria, QueryWithAppliedCriteria, ApplyPaginationDto,
// AllInUserContextQuery, GetFieldsSearchable, MakeModel, ApplyPagination)
// take no context, the way the PHP methods take no connection.
//
// The PHP BaseRepository reads its searchable columns from the abstract
// getFieldsSearchable(); the Go base type carries them in the exported
// FieldsSearchable field a repository sets when it builds the base type, and
// GetFieldsSearchable answers it.

// BaseRepository is the Go port of Ulams\Core\Repositories\BaseRepository:
// the generic base type the package repositories embed. T is the repository's
// model type. A repository that embeds it satisfies
// BaseRepositoryContract[T] and UserableRepositoryContract[T] through the
// promoted methods below; a repository that also needs the ActivationContract
// exposes GetActive through the core.GetActive helper (activationable.go).
type BaseRepository[T any] struct {
	// FieldsSearchable names the columns the search filters read, the Go
	// counterpart of the PHP abstract getFieldsSearchable(). A repository
	// sets it when it builds the base type; GetFieldsSearchable answers it.
	FieldsSearchable []string
}

// The base type satisfies the two contracts the PHP BaseRepository implements.
var (
	_ BaseRepositoryContract[models.User]    = BaseRepository[models.User]{}
	_ UserableRepositoryContract[models.User] = BaseRepository[models.User]{}
)

// GetFieldsSearchable is the Go port of BaseRepository::getFieldsSearchable:
// the columns the search filters read. The PHP declares it abstract; the Go
// base type answers the FieldsSearchable field the repository sets.
func (r BaseRepository[T]) GetFieldsSearchable() []string {
	return slices.Clone(r.FieldsSearchable)
}

// MakeModel is the Go port of BaseRepository::makeModel. The PHP resolves the
// model through the container and answers a fresh instance; the Go port
// answers the zero value of T, the model's empty instance (the framework has
// no container, so there is nothing to resolve). It is not part of the
// contract; the base type carries it for the callers that build a model before
// filling it.
func (r BaseRepository[T]) MakeModel() T {
	var m T

	return m
}

// Paginate is the Go port of BaseRepository::paginate: one page of the rows.
// The PHP paginate($perPage, $columns) resolves the page from the request; the
// contract takes no page, so the port reads the first page (see
// port/packages/core/deviations.md). The columns parameter is accepted for the
// contract's shape; the framework hydrates the full model, so it cannot
// restrict the selected columns (see port/packages/core/deviations.md).
func (r BaseRepository[T]) Paginate(ctx context.Context, perPage int, columns ...string) (*pagination.Paginator[T], error) {
	q := r.AllQuery(nil, nil, nil)

	return q.Paginate(ctx, pagination.Page{Number: 1, Size: perPage})
}

// AllQuery is the Go port of BaseRepository::allQuery: the query with the
// searchable-field filters and the pagination applied. A search key outside
// FieldsSearchable is ignored, the way the PHP filters it. A search value that
// is a two-element list whose first element is an operator compares with that
// operator (PHP's where($key, $value[0], $value[1])); any other value compares
// with equality through the morph-aware QueryValue.
func (r BaseRepository[T]) AllQuery(search map[string]any, skip, limit *int) *model.Builder[T] {
	q := model.Query[T]()

	for key, value := range search {
		if !slices.Contains(r.FieldsSearchable, key) {
			continue
		}

		if operator, operand, ok := operatorPair(value); ok {
			q = q.Where(key, operator, operand)

			continue
		}

		q = q.Where(key, "=", QueryValue(key, value))
	}

	return r.ApplyPagination(q, skip, limit)
}

// ApplyPagination is the Go port of BaseRepository::applyPagination: the
// query with the skip and limit applied. A nil skip or limit adds no clause.
// It is not part of the contract; the base type carries it for AllQuery and
// the search methods.
func (r BaseRepository[T]) ApplyPagination(q *model.Builder[T], skip, limit *int) *model.Builder[T] {
	if skip != nil {
		q = q.Offset(*skip)
	}

	if limit != nil {
		q = q.Limit(*limit)
	}

	return q
}

// ApplyPaginationDto is the Go port of BaseRepository::applyPaginationDto: the
// query with the DTO's skip and limit applied. A nil skip or limit adds no
// clause.
func (r BaseRepository[T]) ApplyPaginationDto(q *model.Builder[T], dto PaginationDto) *model.Builder[T] {
	if dto.Skip != nil {
		q = q.Offset(*dto.Skip)
	}

	if dto.Limit != nil {
		q = q.Limit(*dto.Limit)
	}

	return q
}

// All is the Go port of BaseRepository::all: every row the search matches,
// ordered by the order column and direction. The PHP defaults are orderColumn
// 'id' and orderDirection 'asc'; the port keeps them. The columns parameter is
// accepted for the contract's shape; the framework hydrates the full model, so
// it cannot restrict the selected columns (see
// port/packages/core/deviations.md).
func (r BaseRepository[T]) All(ctx context.Context, search map[string]any, skip, limit *int, columns []string, orderDirection, orderColumn string) ([]T, error) {
	q := r.AllQuery(search, skip, limit)
	q = applyOrder(q, orderColumn, orderDirection)

	return q.Get(ctx)
}

// AllPaginated is the Go port of BaseRepository::allPaginated: the rows with
// the DTO's skip and limit applied, ordered by id ascending. The PHP answers a
// collection with the pagination applied, not a paginator, despite the name;
// the Go port keeps that behaviour.
func (r BaseRepository[T]) AllPaginated(ctx context.Context, paginationDto PaginationDto, search map[string]any, columns []string) ([]T, error) {
	return r.All(ctx, search, paginationDto.Skip, paginationDto.Limit, columns, "asc", "id")
}

// AllWithOrder is the Go port of BaseRepository::allWithOrder: the rows
// ordered by an explicit column and direction. A nil orderBy adds no order
// clause, the way the PHP orderBy(null) does.
func (r BaseRepository[T]) AllWithOrder(ctx context.Context, search map[string]any, skip, limit *int, orderBy *string, direction string, columns []string) ([]T, error) {
	q := r.AllQuery(search, skip, limit)
	if orderBy != nil && *orderBy != "" {
		q = applyOrder(q, *orderBy, direction)
	}

	return q.Get(ctx)
}

// AllInUserContextQuery is the Go port of BaseRepository::allInUserContextQuery:
// the query with the user's rows and the search filters applied. The userKey
// names the column that carries the user id.
func (r BaseRepository[T]) AllInUserContextQuery(user *models.User, search map[string]any, skip, limit *int, columns []string, userKey string) *model.Builder[T] {
	return r.AllQuery(search, skip, limit).WhereEq(userKey, user.ID)
}

// AllInUserContext is the Go port of BaseRepository::allInUserContext: the
// user's rows.
func (r BaseRepository[T]) AllInUserContext(ctx context.Context, user *models.User, search map[string]any, skip, limit *int, columns []string, userKey string) ([]T, error) {
	q := r.AllInUserContextQuery(user, search, skip, limit, columns, userKey)

	return q.Get(ctx)
}

// AllIn is the Go port of BaseRepository::allIn: the rows whose column holds
// one of the list's values. The PHP takes a Collection; the Go port takes any
// slice or subquery, the way the framework's WhereIn does.
func (r BaseRepository[T]) AllIn(ctx context.Context, column string, list any) ([]T, error) {
	return model.Query[T]().
		WhereIn(column, list).
		Get(ctx)
}

// Create is the Go port of BaseRepository::create: it stores a row from an
// input map. The PHP newInstance($input)->save() fills the model with the
// input's keys and inserts it; the Go port assigns the input's known columns
// onto a zero T and inserts it with model.Create. The framework's Create
// writes every column, so a column the input omits is written as its zero
// value rather than left out (see port/packages/core/deviations.md).
func (r BaseRepository[T]) Create(ctx context.Context, input map[string]any) (T, error) {
	m, err := modelFromMap[T](input)
	if err != nil {
		var zero T

		return zero, err
	}

	if err := model.Create(ctx, &m); err != nil {
		return m, err
	}

	return m, nil
}

// CreateAsUser is the Go port of BaseRepository::createAsUser: it stores a row
// owned by the user. The input carries the user's key under userKey, the way
// the PHP sets $input[$user_key] = $user->getKey().
func (r BaseRepository[T]) CreateAsUser(ctx context.Context, user *models.User, input map[string]any, userKey string) (T, error) {
	owned := make(map[string]any, len(input)+1)
	for key, value := range input {
		owned[key] = value
	}
	owned[userKey] = user.ID

	return r.Create(ctx, owned)
}

// CreateUsingModel is the Go port of BaseRepository::createUsingModel: it
// stores a prepared model. The PHP $model->save() inserts when the model has no
// key and updates when it does; the Go port answers model.Create for a zero ID
// and model.Save otherwise (see port/packages/core/deviations.md).
func (r BaseRepository[T]) CreateUsingModel(ctx context.Context, m T) (T, error) {
	if primaryKeyOf(m) == 0 {
		if err := model.Create(ctx, &m); err != nil {
			return m, err
		}

		return m, nil
	}

	if err := model.Save(ctx, &m); err != nil {
		return m, err
	}

	return m, nil
}

// SearchByCriteria is the Go port of BaseRepository::searchByCriteria: the
// rows the criteria match, paginated.
func (r BaseRepository[T]) SearchByCriteria(ctx context.Context, criteria []Criterion[T], skip, limit *int) ([]T, error) {
	q := r.QueryWithAppliedCriteria(criteria)
	q = r.ApplyPagination(q, skip, limit)

	return q.Get(ctx)
}

// QueryWithAppliedCriteria is the Go port of
// BaseRepository::queryWithAppliedCriteria: a fresh query with the criteria
// applied.
func (r BaseRepository[T]) QueryWithAppliedCriteria(criteria []Criterion[T]) *model.Builder[T] {
	return r.ApplyCriteria(model.Query[T](), criteria)
}

// ApplyCriteria is the Go port of BaseRepository::applyCriteria: the criteria
// applied to a query, in order. The PHP skips an entry that is not a Criterion;
// the Go interface carries every entry as a criterion, so the port applies each
// one.
func (r BaseRepository[T]) ApplyCriteria(q *model.Builder[T], criteria []Criterion[T]) *model.Builder[T] {
	for _, criterion := range criteria {
		if criterion == nil {
			continue
		}

		q = criterion.Apply(q)
	}

	return q
}

// Remove is the Go port of BaseRepository::remove: it deletes a row.
func (r BaseRepository[T]) Remove(ctx context.Context, m T) error {
	return model.Delete(ctx, &m)
}

// GetEmptyColumns is the Go port of BaseRepository::getEmptyColumns: the
// table's columns mapped to empty strings. The PHP answers a stdClass; the Go
// port answers a map. The listing comes from the SchemaColumns memo, the way
// the PHP reads it.
func (r BaseRepository[T]) GetEmptyColumns(ctx context.Context) (map[string]any, error) {
	listing, err := SchemaColumnsListing(ctx, tableNameOf[T]())
	if err != nil {
		return nil, err
	}

	columns := make(map[string]any, len(listing))
	for _, column := range listing {
		columns[column] = ""
	}

	return columns, nil
}

// Find is the Go port of BaseRepository::find: the row with an id, or nil when
// none matches. The PHP answers null for a missing row; the Go port answers nil
// for the framework's NotFoundError. The columns parameter is accepted for the
// contract's shape; the framework hydrates the full model, so it cannot restrict
// the selected columns (see port/packages/core/deviations.md).
func (r BaseRepository[T]) Find(ctx context.Context, id int64, columns ...string) (*T, error) {
	m, err := model.Find[T](ctx, id)
	if err != nil {
		var notFound *db.NotFoundError
		if errors.As(err, &notFound) {
			return nil, nil
		}

		return nil, err
	}

	return &m, nil
}

// Update is the Go port of BaseRepository::update: it writes an input map onto
// the row with an id. The PHP findOrFail's the row, fills it and saves it; the
// Go port finds it (the NotFoundError propagates, the way findOrFail throws),
// writes the input's known columns with model.Update and answers the refreshed
// row. The framework's Update writes only the columns whose value differs from
// the row's current value, the way Eloquent's save writes only dirty
// attributes.
func (r BaseRepository[T]) Update(ctx context.Context, input map[string]any, id int64) (T, error) {
	m, err := model.Find[T](ctx, id)
	if err != nil {
		return m, err
	}

	if err := model.Update(ctx, &m, toValues(input, modelColumns[T]())); err != nil {
		return m, err
	}

	return m, nil
}

// UpdateUsingDto is the Go port of BaseRepository::updateUsingDto: it writes
// the DTO's data onto a row. The PHP filters the DTO's toArray by
// !empty($value) unless $ignoreEmpty, then updates by the model's key; the Go
// port keeps the filter (isEmpty answers the PHP empty) and updates by the
// model's primary key. It is not part of the contract; the base type carries
// it for the repositories that update through a DTO.
func (r BaseRepository[T]) UpdateUsingDto(ctx context.Context, dto DtoContract, m T, ignoreEmpty bool) (T, error) {
	attributes, ok := dto.ToArray().(map[string]any)
	if !ok {
		var zero T

		return zero, fmt.Errorf("core: the DTO's toArray is not a map")
	}

	payload := make(map[string]any, len(attributes))
	for key, value := range attributes {
		if !isEmpty(value) || ignoreEmpty {
			payload[key] = value
		}
	}

	return r.Update(ctx, payload, primaryKeyOf(m))
}

// UpdateAsUser is the Go port of BaseRepository::updateAsUser: it writes an
// input map onto the user's row. The input carries the user's key under
// userKey, the way the PHP sets $input[$user_key] = $user->getKey().
func (r BaseRepository[T]) UpdateAsUser(ctx context.Context, user *models.User, input map[string]any, id int64, userKey string) (T, error) {
	owned := make(map[string]any, len(input)+1)
	for key, value := range input {
		owned[key] = value
	}
	owned[userKey] = user.ID

	return r.Update(ctx, owned, id)
}

// Delete is the Go port of BaseRepository::delete: it removes the row with an
// id and answers whether a row was removed. The PHP findOrFail's the row and
// deletes it; the Go port finds it (the NotFoundError propagates) and deletes
// it, answering true. The framework deletes hard; the PHP User's SoftDeletes
// trait would set deleted_at instead (see
// port/packages/core/deviations.md).
func (r BaseRepository[T]) Delete(ctx context.Context, id int64) (bool, error) {
	m, err := model.Find[T](ctx, id)
	if err != nil {
		return false, err
	}

	if err := model.Delete(ctx, &m); err != nil {
		return false, err
	}

	return true, nil
}

// DeleteAsUser is the Go port of BaseRepository::deleteAsUser: it removes the
// user's row. The PHP finds the row by the user key and the id, then deletes
// it; the Go port does the same and answers true.
func (r BaseRepository[T]) DeleteAsUser(ctx context.Context, id int64, user *models.User, userKey string) (bool, error) {
	m, err := model.Query[T]().
		WhereEq(userKey, user.ID).
		Find(ctx, id)
	if err != nil {
		return false, err
	}

	if err := model.Delete(ctx, &m); err != nil {
		return false, err
	}

	return true, nil
}

// Patch is the Go port of BaseRepository::patch: it updates the row the DTO
// identifies. The PHP updateOrCreate's the row by the DTO's identifier; the Go
// port does the same with model.UpdateOrCreate.
func (r BaseRepository[T]) Patch(ctx context.Context, dto CompareDtoContract) (T, error) {
	attributes, ok := dto.ToArray().(map[string]any)
	if !ok {
		var zero T

		return zero, fmt.Errorf("core: the patch DTO's toArray is not a map")
	}

	m, _, err := model.UpdateOrCreate[T](ctx,
		toValues(dto.Identifier(), modelColumns[T]()),
		toValues(attributes, modelColumns[T]()),
	)

	return m, err
}

// DeleteWhere is the Go port of BaseRepository::deleteWhere: it removes the
// rows a payload matches and answers whether any row was removed. The PHP
// where($payload)->delete() answers the deleted count coerced to bool; the Go
// port adds an equality condition per entry and answers deleted > 0.
func (r BaseRepository[T]) DeleteWhere(ctx context.Context, payload map[string]any) (bool, error) {
	q := model.Query[T]()
	for column, value := range payload {
		q = q.WhereEq(column, value)
	}

	deleted, err := q.Delete(ctx)

	return deleted > 0, err
}

// Count is the Go port of BaseRepository::count: the number of rows.
func (r BaseRepository[T]) Count(ctx context.Context) (int, error) {
	return model.Query[T]().Count(ctx)
}

// CountByCriteria is the Go port of BaseRepository::countByCriteria: the
// number of rows the criteria match.
func (r BaseRepository[T]) CountByCriteria(ctx context.Context, criteria []Criterion[T]) (int, error) {
	q := r.QueryWithAppliedCriteria(criteria)

	return q.Count(ctx)
}

// LikeParam is the Go port of BaseRepository::likeParam: the operator and the
// pattern a search query uses. The PHP reads the PDO driver name and answers
// ['ILIKE', '%q%'] on pgsql and ['LIKE', '%q%'] elsewhere; the Go port reads
// the connection's dialect from the context and answers the same pair (see
// port/packages/core/deviations.md).
func (r BaseRepository[T]) LikeParam(ctx context.Context, query string) []any {
	operator := "LIKE"
	if db.From(ctx).Dialect() == db.Postgres {
		operator = "ILIKE"
	}

	return []any{operator, "%" + query + "%"}
}

// applyOrder orders q by column and direction, the Go counterpart of the PHP
// orderBy($column, $direction). A direction of "desc" (any case) orders
// descending; any other direction orders ascending, the way Eloquent treats an
// unrecognised direction. An empty column adds no clause.
func applyOrder[T any](q *model.Builder[T], column, direction string) *model.Builder[T] {
	if column == "" {
		return q
	}

	if strings.EqualFold(direction, "desc") {
		return q.OrderByDesc(column)
	}

	return q.OrderBy(column)
}

// operatorPair reads a search value that is a two-element list whose first
// element is an operator, the Go counterpart of the PHP is_array($value)
// branch that reads where($key, $value[0], $value[1]). It answers false for a
// value that is not such a list, which compares with equality instead.
func operatorPair(value any) (string, any, bool) {
	rv := reflect.ValueOf(value)
	if !rv.IsValid() {
		return "", nil, false
	}

	switch rv.Kind() {
	case reflect.Slice, reflect.Array:
	default:
		return "", nil, false
	}

	if rv.Len() < 2 {
		return "", nil, false
	}

	operator := rv.Index(0)
	if operator.Kind() != reflect.String {
		return "", nil, false
	}

	return operator.String(), rv.Index(1).Interface(), true
}

// isEmpty answers the PHP empty(): a nil, a false, a zero number, an empty
// string, the string "0" and an empty slice or map are empty.
func isEmpty(value any) bool {
	if value == nil {
		return true
	}

	rv := reflect.ValueOf(value)
	switch rv.Kind() {
	case reflect.Bool:
		return !rv.Bool()
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
		reflect.Float32, reflect.Float64:
		return rv.Float() == 0 && rv.Int() == 0
	case reflect.String:
		text := rv.String()

		return text == "" || text == "0"
	case reflect.Slice, reflect.Map, reflect.Array:
		return rv.Len() == 0
	case reflect.Pointer, reflect.Interface:
		return rv.IsNil()
	default:
		return false
	}
}

// modelColumns answers the model type's column mappings keyed by column name.
// db.Fields computes the mappings once per type and shares them, so the lookup
// is cheap after the first call.
func modelColumns[T any]() map[string]db.Field {
	fields := db.Fields(reflect.TypeOf((*T)(nil)).Elem())
	columns := make(map[string]db.Field, len(fields))
	for _, field := range fields {
		columns[field.Column] = field
	}

	return columns
}

// toValues builds the db.Values an update writes from an input map, keeping
// only the model's known columns (an unknown column would panic the write's
// column check) and normalising a nil pointer to an untyped nil, the PHP null
// the write stores as SQL NULL.
func toValues(input map[string]any, columns map[string]db.Field) db.Values {
	values := db.Values{}
	for column, value := range input {
		if _, ok := columns[column]; !ok {
			continue
		}

		values[column] = normaliseValue(value)
	}

	return values
}

// normaliseValue answers the value an update writes: a nil pointer becomes an
// untyped nil, the SQL NULL the PHP writes; any other value passes through.
func normaliseValue(value any) any {
	if value == nil {
		return nil
	}

	rv := reflect.ValueOf(value)
	if rv.Kind() == reflect.Pointer && rv.IsNil() {
		return nil
	}

	return value
}

// modelFromMap builds a zero T with the input map's known columns assigned
// onto it, the Go counterpart of the PHP newInstance($input) fill. A column the
// model does not carry is skipped; a value is assigned the way the framework's
// fill assigns it (assignValue below).
func modelFromMap[T any](input map[string]any) (T, error) {
	var m T
	v := reflect.ValueOf(&m).Elem()

	columns := modelColumns[T]()
	for column, value := range input {
		field, ok := columns[column]
		if !ok {
			continue
		}

		if err := assignValue(v.FieldByIndex(field.Index), value); err != nil {
			var zero T

			return zero, fmt.Errorf("core: column %s: %w", column, err)
		}
	}

	return m, nil
}

// assignValue assigns a value onto a struct field, replicating the framework's
// unexported assign (model/hooks.go): a nil value leaves the field zero; an
// assignable value is set; a pointer value is unwrapped; a number or string
// converts between the matching kinds; a pointer field allocates and assigns.
func assignValue(field reflect.Value, value any) error {
	if value == nil {
		return nil
	}

	v := reflect.ValueOf(value)
	t := field.Type()

	switch {
	case v.Type().AssignableTo(t):
		field.Set(v)
	case v.Kind() == reflect.Pointer:
		if !v.IsNil() {
			return assignValue(field, v.Elem().Interface())
		}
	case (isNumberKind(v.Kind()) && isNumberKind(t.Kind())) ||
		(v.Kind() == reflect.String && t.Kind() == reflect.String):
		field.Set(v.Convert(t))
	case t.Kind() == reflect.Pointer:
		p := reflect.New(t.Elem())
		if err := assignValue(p.Elem(), value); err != nil {
			return err
		}
		field.Set(p)
	default:
		return fmt.Errorf("a %s isn't a %s", v.Type(), t)
	}

	return nil
}

// isNumberKind reports whether kind is an integer or float kind.
func isNumberKind(kind reflect.Kind) bool {
	switch kind {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
		reflect.Float32, reflect.Float64:
		return true
	default:
		return false
	}
}

// primaryKeyOf answers a model's primary key, the value the framework's schema
// reads from its ID field. It answers 0 for a model with no ID field or a zero
// ID, the way the framework treats a missing key as "no key yet".
func primaryKeyOf(m any) int64 {
	v := reflect.ValueOf(m)
	for v.Kind() == reflect.Pointer || v.Kind() == reflect.Interface {
		if v.IsNil() {
			return 0
		}
		v = v.Elem()
	}

	id := v.FieldByName("ID")
	if !id.IsValid() || !id.CanInt() {
		return 0
	}

	return id.Int()
}

// tableNameOf answers a model type's table name: the TableName method when the
// model carries one, the framework's convention otherwise. The PHP reads
// $this->model->getTable(); the Go port reads the same name.
func tableNameOf[T any]() string {
	t := reflect.TypeOf((*T)(nil)).Elem()
	if named, ok := reflect.New(t).Interface().(interface{ TableName() string }); ok {
		return named.TableName()
	}

	return db.TableName(t.Name())
}