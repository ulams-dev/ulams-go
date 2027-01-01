package permissions

import (
	"net/http"
	"slices"

	"go.laravel.com/event"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/compat"
	"app/models"
)

// This file ports three of the five /api/admin/roles routes of the PHP
// permissions admin API (task 101503): PermissionsAdminApiController@index,
// @show and @create
// (api/packages/permissions/src/Http/Controllers/PermissionsAdminApiController.php),
// with the RoleListingRequest, RoleReadRequest and RoleCreateRequest rules
// and the Gate::check permission checks the PHP requests' authorize()
// methods carry (the routes carry them as permissions.Require middleware).
// The service functions come from task 101502 (admin_service.go); this file
// only wires them to the routes.
//
// The delete and update routes come with task 101504.

// --- GET api/admin/roles -------------------------------------------------------

// RoleListing is the input the index validates into, the Go counterpart of
// Ulams\Permissions\Http\Requests\RoleListingRequest: the name, order_by and
// order query parameters, all optional. The PHP request's authorize() checks
// the Gate against permission_role_list; the route carries the same check as
// permissions.Require middleware.
type RoleListing struct {
	Name    *string `json:"name"`
	OrderBy *string `json:"order_by"`
	Order   *string `json:"order"`
}

// Rules validates the input the way RoleListingRequest::rules does: the name
// a nullable string (the contains filter), the order_by one of name and id
// and the order one of ASC and DESC.
func (f *RoleListing) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Name, rule.String),
		rule.Field(&f.OrderBy, rule.In("name", "id")),
		rule.Field(&f.Order, rule.In("ASC", "DESC")),
	)
}

// checkRoleListingQuery validates the raw query parameters the way the
// RoleListingRequest rules do and answers the 422 the PHP FormRequest does,
// with the same messages. The framework's r.Query is lenient for optional
// fields — it drops a parameter that fails a rule instead of answering the
// 422 — so the port checks the raw parameters first, the way the auth
// package's admin token list does. An empty value reads as null, the way the
// PHP ConvertEmptyStringsToNull middleware turns it.
func checkRoleListingQuery(r *web.Request) *web.Response {
	query := r.URL.Query()

	// order_by: one of name, id.
	if raw, ok := query["order_by"]; ok && raw[0] != "" {
		if !slices.Contains([]string{"name", "id"}, raw[0]) {
			return web.Invalid("order_by", "The selected order by is invalid.")
		}
	}

	// order: one of ASC, DESC.
	if raw, ok := query["order"]; ok && raw[0] != "" {
		if raw[0] != "ASC" && raw[0] != "DESC" {
			return web.Invalid("order", "The selected order is invalid.")
		}
	}

	return nil
}

// Index answers GET api/admin/roles, the Go port of
// PermissionsAdminApiController@index: one page of the tenant's roles behind
// the PHP pagination envelope with the "roles list retrieved successfully"
// message. The PHP sendResponseForResource wraps the RoleResource collection
// in the sendResponseWithMeta envelope; the port answers the same shape
// through compat.Paginated, mapping the Role rows to the RoleView the
// RoleResource carries (id, name, guard_name — no timestamps).
func Index(r *web.Request) *web.Response {
	if res := checkRoleListingQuery(r); res != nil {
		return res
	}

	form, err := r.Query[RoleListing]()
	if err != nil {
		return web.Fail(err)
	}

	// The PHP OrderDto reads the order_by and order parameters as they
	// come; the validation above guarantees they carry a value the
	// service accepts, and an absent one stays no order.
	var nameFilter *string
	if form.Name != nil && *form.Name != "" {
		nameFilter = form.Name
	}

	orderBy, order := compat.Order(r, []string{"name", "id"}, "", "")

	paginator, err := ListRoles(r, nameFilter, orderBy, order)
	if err != nil {
		return web.Fail(err)
	}

	views := paginator.Map(func(role Role) RoleView {
		return RoleView{ID: role.ID, Name: role.Name, GuardName: role.GuardName}
	})

	return compat.Paginated(r, views, "roles list retrieved successfully")
}

// --- GET api/admin/roles/{name} ------------------------------------------------

// Show answers GET api/admin/roles/{name}, the Go port of
// PermissionsAdminApiController@show: every permission of the guard with the
// assigned flag for the ones the named role holds, in the compat.OK envelope
// with the "role permissions list retrieved successfully" message. The PHP
// controller catches the exception a missing role raises and answers the
// sendError envelope with its default 404; the port answers the same
// envelope through compat.Error. The exact ModelNotFoundException text is
// not asserted by the PHP tests; the Go error text stands in for it
// (port/packages/permissions/deviations.md).
func Show(r *web.Request) *web.Response {
	views, err := RolePermissions(r, r.PathValue("name"))
	if err != nil {
		return compat.Error(http.StatusNotFound, err.Error(), nil)
	}

	return compat.OK(views, "role permissions list retrieved successfully")
}

// --- POST api/admin/roles ------------------------------------------------------

// RoleCreate is the input the create validates into, the Go counterpart of
// Ulams\Permissions\Http\Requests\RoleCreateRequest: the required name. The
// PHP request's authorize() checks the Gate against permission_role_create;
// the route carries the same check as permissions.Require middleware.
type RoleCreate struct {
	Name string `json:"name"`
}

// Rules validates the input the way RoleCreateRequest::rules does: the name
// a required string.
func (f *RoleCreate) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Name, rule.Required, rule.String),
	)
}

// Create answers POST api/admin/roles, the Go port of
// PermissionsAdminApiController@create: the service slugifies the name and
// creates the role on the guard "api", the PermissionRoleChanged event goes
// out with the authenticated user and the created role, and the answer is
// the RoleResource shape in the compat.OK envelope with the "role created
// successfully" message.
//
// The status is 200, never 201: the PHP RoleResource::__construct never
// calls the parent constructor, so sendResponseForResource sees a null
// $resource->resource, never wasRecentlyCreated, and always answers 200; the
// PHPUnit test asserts 200 (port/packages/permissions/deviations.md).
func Create(r *web.Request) *web.Response {
	form, err := r.Validate[RoleCreate]()
	if err != nil {
		return web.Fail(err)
	}

	role, _, err := CreateRole(r, form.Name)
	if err != nil {
		return web.Fail(err)
	}

	// The PHP controller dispatches the event after the create and before
	// the response; no listener subscribes to it, so the dispatch is
	// in-process and its error carries no behaviour.
	event.Dispatch(r, PermissionRoleChanged{User: models.CurrentUser(r), Role: role})

	return compat.OK(RoleView{ID: role.ID, Name: role.Name, GuardName: role.GuardName}, "role created successfully")
}
