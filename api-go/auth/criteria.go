package auth

import (
	"time"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/core"
	"app/permissions"
)

// This file ports the auth package's query criteria
// (api/packages/auth/src/Repositories/Criteria): the six criteria the user
// list filters with and the two the group list filters with. Each applies
// its condition to the query builder the repository passes it, the Go port
// of the PHP Criterion::apply; the core package carries the criterion
// primitives they build on (api-go/core/criteria.go). See
// port/packages/auth/deviations.md.

// loginEventName is the PHP Login event's class name
// (Ulams\Auth\Events\Login): the value the notifications table stores in
// its event column for the login notifications LastLoginCriterion reads.
const loginEventName = `Ulams\Auth\Events\Login`

// AdditionalFieldBooleanCriterion keeps the users whose additional field
// named key holds the boolean value, the Go port of
// AdditionalField\AdditionalFieldBooleanCriterion: PHP's
// whereHas('fields', name = key AND value = (value ? 'true' : '')). The
// model-fields package is not ported yet, so the criterion queries the
// model_fields_values table directly through the ModelFieldValue
// placeholder model instead of the User model's fields() relation (see
// port/packages/auth/deviations.md).
type AdditionalFieldBooleanCriterion struct {
	key   string
	value bool
}

// NewAdditionalFieldBooleanCriterion builds the criterion: the field name
// and the boolean value the field must hold.
func NewAdditionalFieldBooleanCriterion(key string, value bool) *AdditionalFieldBooleanCriterion {
	return &AdditionalFieldBooleanCriterion{key: key, value: value}
}

// Apply adds the condition: the users with a model_fields_values row of the
// "user" morph type carrying the field name and the stored boolean value
// ("true" when the criterion's value is true, the empty string when it is
// false — the storage form the PHP ModelFields trait's convertValueForFill
// writes).
func (c AdditionalFieldBooleanCriterion) Apply(q *model.Builder[User]) *model.Builder[User] {
	stored := ""
	if c.value {
		stored = "true"
	}

	return q.WhereIn("id", additionalFieldQuery(c.key).WhereEq("value", stored))
}

// AdditionalFieldEqualsCriterion keeps the users whose additional field
// named key holds a value, the Go port of
// AdditionalField\AdditionalFieldEqualsCriterion: PHP's
// whereHas('fields', name = key AND value = value).
type AdditionalFieldEqualsCriterion struct {
	key   string
	value any
}

// NewAdditionalFieldEqualsCriterion builds the criterion: the field name
// and the value the field must hold.
func NewAdditionalFieldEqualsCriterion(key string, value any) *AdditionalFieldEqualsCriterion {
	return &AdditionalFieldEqualsCriterion{key: key, value: value}
}

// Apply adds the condition.
func (c AdditionalFieldEqualsCriterion) Apply(q *model.Builder[User]) *model.Builder[User] {
	return q.WhereIn("id", additionalFieldQuery(c.key).WhereEq("value", c.value))
}

// AdditionalFieldLikeCriterion keeps the users whose additional field named
// key contains a text, the Go port of
// AdditionalField\AdditionalFieldLikeCriterion: PHP's
// whereHas('fields', name = key AND value LIKE %value%). The framework's
// WhereLike answers ILIKE on PostgreSQL and a case-insensitive LIKE
// elsewhere, the behaviour the PHP likeParam helper gives the repositories'
// search queries.
type AdditionalFieldLikeCriterion struct {
	key   string
	value string
}

// NewAdditionalFieldLikeCriterion builds the criterion: the field name and
// the text to find anywhere in the field's value.
func NewAdditionalFieldLikeCriterion(key, value string) *AdditionalFieldLikeCriterion {
	return &AdditionalFieldLikeCriterion{key: key, value: value}
}

// Apply adds the condition.
func (c AdditionalFieldLikeCriterion) Apply(q *model.Builder[User]) *model.Builder[User] {
	return q.WhereIn("id", additionalFieldQuery(c.key).WhereLike("value", "%"+c.value+"%", false))
}

// additionalFieldQuery builds the subquery the additional-field criteria
// filter with: the model_fields_values rows of the "user" morph type
// carrying the field named key. The PHP criteria filter through the User
// model's fields() morphMany relation; the Go port queries the table
// directly because the model-fields package is not ported yet (see
// port/packages/auth/deviations.md).
func additionalFieldQuery(key string) *db.Query {
	return model.Query[ModelFieldValue]().
		Select("class_id").
		WhereEq("class_type", core.User).
		WhereEq("name", key)
}

// AssignableByCriterion keeps the users who hold a role carrying a named
// permission, the Go port of AssignableByCriterion: PHP's
// whereHas('roles', whereHas('permissions', name = value)). The Go models
// carry no declared roles-to-permissions relation chain the way the PHP
// models do, so the port filters through the permission package's pivot
// tables: the users whose id appears in model_has_roles on the "user" morph
// type holding a role that carries the permission (see
// port/packages/auth/deviations.md).
type AssignableByCriterion struct {
	value string
}

// NewAssignableByCriterion builds the criterion: the permission name.
func NewAssignableByCriterion(value string) *AssignableByCriterion {
	return &AssignableByCriterion{value: value}
}

// Apply adds the condition.
func (c AssignableByCriterion) Apply(q *model.Builder[User]) *model.Builder[User] {
	permissionIDs := model.Query[permissions.Permission]().
		Select("id").
		WhereEq("name", c.value)

	roleIDs := model.Query[permissions.RoleHasPermission]().
		Select("role_id").
		WhereIn("permission_id", permissionIDs)

	holders := model.Query[permissions.ModelHasRole]().
		Select("model_id").
		WhereEq("model_type", core.User).
		WhereIn("role_id", roleIDs)

	return q.WhereIn("id", holders)
}

// HideServiceUsersCriterion keeps the users who are not service users, the
// Go port of HideServiceUsersCriterion: service users (the passwordless
// owners of SCIM tokens, e-mail `scim+<provider>@identity.invalid`) are not
// people, and the admin user list does not show them. PHP's
// where(email IS NULL OR email NOT LIKE '%@identity.invalid').
type HideServiceUsersCriterion struct{}

// NewHideServiceUsersCriterion builds the criterion.
func NewHideServiceUsersCriterion() *HideServiceUsersCriterion {
	return &HideServiceUsersCriterion{}
}

// Apply adds the grouped condition.
func (c HideServiceUsersCriterion) Apply(q *model.Builder[User]) *model.Builder[User] {
	return q.WhereGroup(func(g *model.Builder[User]) *model.Builder[User] {
		return g.WhereNull("email").
			OrWhereNotLike("email", "%@identity.invalid", true)
	})
}

// LastLoginCriterion keeps the users whose last login is on one side of a
// number of days ago, the Go port of LastLoginCriterion: PHP's
// whereRaw("(SELECT MAX(notifications.created_at) FROM notifications WHERE
// notifiable_id = users.id AND event = 'Ulams\Auth\Events\Login' GROUP BY
// notifiable_id) <operator> '<value>'"). The PHP interpolates the Carbon
// boundary into the SQL string; the Go port binds it as a parameter, the
// same comparison (see port/packages/auth/deviations.md).
type LastLoginCriterion struct {
	key      string
	value    time.Time
	operator string
}

// NewLastLoginCriterion builds the criterion: the number of days and
// optionally the comparison operator, which defaults to ">" the way the PHP
// constructor does. The boundary is now minus the days, the PHP
// Carbon::now()->subDays($days).
func NewLastLoginCriterion(days int, operator ...string) *LastLoginCriterion {
	op := ">"
	if len(operator) > 0 && operator[0] != "" {
		op = operator[0]
	}

	return &LastLoginCriterion{
		key:      "created_at",
		value:    time.Now().AddDate(0, 0, -days),
		operator: op,
	}
}

// Apply adds the condition. The operator comes from the constructor, not
// from user input, so it is safe to embed; the event name and the boundary
// are bound parameters.
func (c LastLoginCriterion) Apply(q *model.Builder[User]) *model.Builder[User] {
	return q.WhereRaw(
		"(SELECT MAX(notifications."+c.key+") FROM notifications WHERE notifiable_id = users.id AND event = ? GROUP BY notifiable_id) "+c.operator+" ?",
		loginEventName, c.value,
	)
}

// groupHierarchySearch is the recursive CTE the group search matches the
// breadcrumb full names with, the Go port of the SQL
// UserGroupSearchCriterion::searchNameWithBreadcrumbs runs: the groups
// hierarchy built from the roots down, each row carrying the ancestors'
// names concatenated with ". " as full_name. Both CTE terms cast full_name
// to varchar(1000), the cast the PHP MySQL branch carries and the type
// match PostgreSQL's recursive CTE requires; the PHP pgsql branch casts to
// an unbounded varchar instead (see port/packages/auth/deviations.md). The
// match is UPPER(...) LIKE UPPER(...), the case-insensitive comparison the
// PHP ILIKE-on-pgsql / LIKE-elsewhere pair gives on both drivers. The
// search value binds as the single parameter.
const groupHierarchySearch = `id in (
	with recursive group_hierarchy as (
		select id, name, parent_id, cast(name as varchar(1000)) as full_name
		from groups
		where parent_id is null
		union all
		select g.id, g.name, g.parent_id, cast(concat(gh.full_name, '. ', g.name) as varchar(1000))
		from groups g
		inner join group_hierarchy gh on g.parent_id = gh.id
	)
	select id from group_hierarchy where upper(full_name) like upper(?)
)`

// UserGroupSearchCriterion keeps the groups whose name or breadcrumb path
// contains a text, the Go port of UserGroupSearchCriterion: PHP's grouped
// where(name ILIKE %value%) or whereIn(id, the CTE's full-name matches). The
// framework's WhereLike answers ILIKE on PostgreSQL and a case-insensitive
// LIKE elsewhere, so the name branch needs no driver check; the breadcrumb
// branch runs the recursive CTE as a raw subquery (see
// groupHierarchySearch).
type UserGroupSearchCriterion struct {
	value string
}

// NewUserGroupSearchCriterion builds the criterion: the text to search for.
func NewUserGroupSearchCriterion(value string) *UserGroupSearchCriterion {
	return &UserGroupSearchCriterion{value: value}
}

// Apply adds the grouped condition.
func (c UserGroupSearchCriterion) Apply(q *model.Builder[Group]) *model.Builder[Group] {
	pattern := "%" + c.value + "%"

	return q.WhereGroup(func(g *model.Builder[Group]) *model.Builder[Group] {
		return g.WhereLike("name", pattern, false).
			OrWhereRaw(groupHierarchySearch, pattern)
	})
}

// UserGroupRootCriterion keeps the groups that have no parent, the Go port
// of UserGroupRootCriterion: PHP's whereNull('parent_id').
type UserGroupRootCriterion struct{}

// NewUserGroupRootCriterion builds the criterion.
func NewUserGroupRootCriterion() *UserGroupRootCriterion {
	return &UserGroupRootCriterion{}
}

// Apply adds the condition.
func (c UserGroupRootCriterion) Apply(q *model.Builder[Group]) *model.Builder[Group] {
	return q.WhereNull("parent_id")
}