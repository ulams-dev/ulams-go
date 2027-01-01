package permissions

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/pagination"
	"go.laravel.com/str"

	"app/compat"
)

// The admin service holds the queries and writes behind the five
// /api/admin/roles routes of the PHP permissions admin API
// (api/packages/permissions/src/Services/PermissionsService.php): the
// handlers validate and authorize, the service touches the database, the
// handlers shape the response. Every function takes the context the caller
// carries, so its queries run on the tenant's database — the service never
// chooses a connection.

// The six permission names the admin API's routes require, the port of
// Ulams\Permissions\Enums\PermissionsPermissionsEnum. The PHP application
// seeds them with the package's permission seeder; the Go packages declare
// their permissions with Define and the permissions:sync command inserts
// them into the tenant databases.
const (
	PermissionRoleManage = "permission_role_manage"
	PermissionRoleList   = "permission_role_list"
	PermissionRoleRead   = "permission_role_read"
	PermissionRoleCreate = "permission_role_create"
	PermissionRoleUpdate = "permission_role_update"
	PermissionRoleDelete = "permission_role_delete"
)

// The admin-role errors, the Go counterparts of
// Ulams\Permissions\Exceptions\AdminRoleException. The PHP delete handler
// catches the exception first and answers 403; the update handler catches it
// as a generic Exception and answers 404 (sendError's default status). The
// handler tasks map these sentinels onto those statuses.
var (
	// ErrAdminRoleDeleted refuses the deletion of the "admin" role.
	ErrAdminRoleDeleted = errors.New("Admin role cannot be deleted")
	// ErrAdminRoleUpdated refuses the permission sync of the "admin" role.
	ErrAdminRoleUpdated = errors.New("Admin role cannot be updated")
)

// PermissionDoesNotExistError is the Go counterpart of spatie's
// PermissionDoesNotExist, which syncPermissions throws for a permission name
// no permissions row carries on the guard. The PHP controller catches it as
// a generic Exception and answers sendError's default 404 with the message;
// the StatusCode method carries the same status, so web.Fail answers 404 too.
type PermissionDoesNotExistError struct {
	// Name is the permission name that does not exist.
	Name string
	// Guard is the guard name the permission was looked up on.
	Guard string
}

// Error answers the spatie message the PHP endpoint renders.
func (e *PermissionDoesNotExistError) Error() string {
	return fmt.Sprintf("There is no permission named `%s` for guard `%s`.", e.Name, e.Guard)
}

// StatusCode answers the 404 the PHP controller's sendError gives the
// exception.
func (e *PermissionDoesNotExistError) StatusCode() int { return http.StatusNotFound }

// RoleView is the JSON contract of the PHP RoleResource: id, name and
// guard_name. The Role model's json tags also carry created_at and
// updated_at, which the resource hides, so the handlers serialize this view
// and never the model.
type RoleView struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	GuardName string `json:"guard_name"`
}

// RolePermissionView is the JSON contract of the PHP PermissionResource:
// id, name, guard_name and the assigned boolean the PHP service sets as a
// dynamic attribute on each permission. The handlers serialize this view and
// never the Permission model.
type RolePermissionView struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	GuardName string `json:"guard_name"`
	Assigned  bool   `json:"assigned"`
}

// ListRoles returns one page of the tenant's roles, the port of
// PermissionsService::listRoles: a contains condition on name when the
// request carries the name filter (the LikeCriterion of
// RoleFilterCriteriaDto, a case-insensitive LIKE %value%), an optional
// ORDER BY on the given column and direction — the handler validates and
// parses them with compat.Order, and the service applies the order only for
// the "name" and "id" columns the PHP FormRequest allows — and the default
// page size the PHP paginate() uses. The handler maps the items to RoleView.
func ListRoles(ctx context.Context, nameFilter *string, orderBy, order string) (*pagination.Paginator[Role], error) {
	query := model.Query[Role]()

	if nameFilter != nil {
		query = query.WhereLike("name", "%"+*nameFilter+"%", false)
	}

	switch orderBy {
	case "name", "id":
		if strings.EqualFold(order, "desc") {
			query = query.OrderByDesc(orderBy)
		} else {
			query = query.OrderBy(orderBy)
		}
	}

	return query.Paginate(ctx, pagination.Page{Number: 1, Size: compat.DefaultPerPage})
}

// RolePermissions returns every permission of the guard "api" with the
// assigned flag set for the ones the named role holds, the port of
// PermissionsService::rolePermissions: the role is looked up by name and
// guard and a missing role answers a *db.NotFoundError (the PHP
// firstOrFail), the role's permission names come through
// role_has_permissions, and every permission of the guard is answered — the
// PHP maps over Permission::where('guard_name', 'api')->get() and sets a
// dynamic assigned attribute. The handler serializes the views.
func RolePermissions(ctx context.Context, name string) ([]RolePermissionView, error) {
	role, err := model.Query[Role]().
		WhereEq("name", name).
		WhereEq("guard_name", Guard).
		First(ctx)
	if err != nil {
		return nil, err
	}

	permissionIDs, err := model.Query[RoleHasPermission]().
		WhereEq("role_id", role.ID).
		Pluck[int64](ctx, "permission_id")
	if err != nil {
		return nil, err
	}

	assigned := make(map[int64]bool, len(permissionIDs))
	for _, permissionID := range permissionIDs {
		assigned[permissionID] = true
	}

	permissions, err := model.Query[Permission]().
		WhereEq("guard_name", Guard).
		Get(ctx)
	if err != nil {
		return nil, err
	}

	views := make([]RolePermissionView, 0, len(permissions))
	for _, permission := range permissions {
		views = append(views, RolePermissionView{
			ID:        permission.ID,
			Name:      permission.Name,
			GuardName: permission.GuardName,
			Assigned:  assigned[permission.ID],
		})
	}

	return views, nil
}

// CreateRole returns the role with the slugified name on the guard "api",
// creating it when it does not exist: the port of
// PermissionsService::createRole (Role::findOrCreate(Str::slug($name),
// 'api')). The bool reports whether the role was newly created, the Go
// counterpart of PHP's wasRecentlyCreated signal; the create endpoint
// answers 200 either way.
func CreateRole(ctx context.Context, name string) (Role, bool, error) {
	return model.FirstOrCreate[Role](ctx, db.Values{
		"name":       str.Slug(name),
		"guard_name": Guard,
	}, nil)
}

// DeleteRole deletes the role with the given name on the guard "api" and
// returns the role's data as it was before the deletion, the port of
// PermissionsService::deleteRole: the "admin" role answers
// ErrAdminRoleDeleted, a missing role answers a *db.NotFoundError (the PHP
// firstOrFail), and the role_has_permissions pivot rows go with the role
// through the database's cascading foreign keys (task 101501). PHP clones
// the role before deleting it for the PermissionRoleRemoved event; the
// handler dispatches the event with the returned copy.
func DeleteRole(ctx context.Context, name string) (Role, error) {
	if name == "admin" {
		return Role{}, ErrAdminRoleDeleted
	}

	role, err := model.Query[Role]().
		WhereEq("name", name).
		WhereEq("guard_name", Guard).
		First(ctx)
	if err != nil {
		return Role{}, err
	}

	// Copy the role's data before deleting it, the PHP clone.
	removed := role

	if err := model.Delete(ctx, &role); err != nil {
		return Role{}, err
	}

	return removed, nil
}

// UpdateRolePermissions syncs the role's permissions and answers the role's
// permission views, the port of PermissionsService::updateRolePermissions:
// the "admin" role answers ErrAdminRoleUpdated, CreateRole runs first — a
// PATCH on a missing role creates the role, the PHP quirk
// (Role::findOrCreate inside updateRolePermissions) — every requested name
// resolves against the permissions of the guard "api" and an unknown name
// answers a *PermissionDoesNotExistError, the role's pivot rows are deleted
// and one row inserted per resolved permission, and the answer is
// RolePermissions of the role.
func UpdateRolePermissions(ctx context.Context, name string, permissionNames []string) ([]RolePermissionView, error) {
	if name == "admin" {
		return nil, ErrAdminRoleUpdated
	}

	role, _, err := CreateRole(ctx, name)
	if err != nil {
		return nil, err
	}

	permissions, err := model.Query[Permission]().
		WhereEq("guard_name", Guard).
		Get(ctx)
	if err != nil {
		return nil, err
	}

	byName := make(map[string]Permission, len(permissions))
	for _, permission := range permissions {
		byName[permission.Name] = permission
	}

	resolved := make([]Permission, 0, len(permissionNames))
	for _, permissionName := range permissionNames {
		permission, ok := byName[permissionName]
		if !ok {
			return nil, &PermissionDoesNotExistError{Name: permissionName, Guard: Guard}
		}

		resolved = append(resolved, permission)
	}

	err = db.Transaction(ctx, func(ctx context.Context) error {
		if _, err := model.Query[RoleHasPermission]().
			WhereEq("role_id", role.ID).
			Delete(ctx); err != nil {
			return err
		}

		for _, permission := range resolved {
			if err := model.Create(ctx, &RoleHasPermission{ID: permission.ID, RoleID: role.ID}); err != nil {
				return err
			}
		}

		return nil
	})
	if err != nil {
		return nil, err
	}

	return RolePermissions(ctx, name)
}