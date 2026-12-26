package auth

import (
	"errors"
	"slices"
	"strconv"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/event"
	"go.laravel.com/model"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/compat"
	"app/core"
	"app/models"
	"app/permissions"
)

// This file ports the auth package's admin user read and create handlers
// (task 101326): UserController@listUsers, @createUser and @getUser
// (api/packages/auth/src/Http/Controllers/Admin/UserController.php), with
// the UsersListRequest, UserCreateRequest and UserGetRequest rules and the
// UserPolicy@viewAny, @create and @view checks the PHP requests'
// authorize() methods carry. The user service and repository are tasks
// 101303 and 101302 and the policies task 101309; this file only wires
// them to the routes. The responses go through the compat envelopes with
// the PHP messages; the resource shape lives in resources.go
// (newUserFullResource). See port/packages/auth/deviations.md.
//
// The PHP FormRequests carry the policy checks in their authorize()
// methods; the Go port runs the same checks through the package's policy
// functions (UserCanViewAny, UserCanCreate, UserCanView) before the
// validation step, answering the same 403 the PHP exception handler
// renders. The getUser route resolves the route user before the policy
// check, the way the PHP UserGetRequest::authorize() does: a missing user
// throws the UserNotFoundException the exception handler renders as the
// 422 "User Not Found" before the Gate check runs.

// --- GET api/admin/users -------------------------------------------------------

// usersListOrderBy is the order_by whitelist the UsersListRequest's
// 'in:' rule carries: the columns the admin user list orders by.
var usersListOrderBy = []string{"id", "created_at", "first_name", "last_name", "email", "is_active", "email_verified_at"}

// UsersListRequest is the input UsersListRequest validates into, the Go
// counterpart of Ulams\Auth\Http\Requests\Admin\UsersListRequest: the
// search, role, status, onboarding, from, to and order_by query
// parameters, all nullable. The PHP request's authorize() checks the
// UserPolicy@viewAny against the signed-in user; the handler runs the
// same check before the validation.
type UsersListRequest struct {
	Search     *string `json:"search"`
	Role       *string `json:"role"`
	Status     *string `json:"status"`
	Onboarding *string `json:"onboarding"`
	From       *string `json:"from"`
	To         *string `json:"to"`
	OrderBy    *string `json:"order_by"`
}

// Rules validates the input the way UsersListRequest::rules does: the
// search carries no rule (nullable), the role an existing role name
// (exists:roles,name), the status and the onboarding the StatusEnum and
// OnboardingStatus values (0 and 1, the BenSampo EnumValue rules with the
// non-strict flag), the from and to dates and the order_by one of the
// whitelist columns.
func (f *UsersListRequest) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Role, rule.Exists("roles", "name")),
		rule.Field(&f.Status, rule.In("0", "1")),
		rule.Field(&f.Onboarding, rule.In("0", "1")),
		rule.Field(&f.From, rule.Date),
		rule.Field(&f.To, rule.Date),
		rule.Field(&f.OrderBy, rule.In(usersListOrderBy...)),
	)
}

// ListUsers answers GET api/admin/users, the Go port of
// UserController@listUsers: one page of the tenant's users the criteria
// match, behind the PHP pagination envelope with the "Users search
// results" message. The PHP sendResponseForResource wraps the paginator
// in the sendResponseWithMeta envelope; the port answers the same shape
// through compat.Paginated.
//
// The PHP listUsers hands the fields and relations query parameters to
// the UserFullCollection's columns(): a non-empty column list narrows
// every user's resource to the listed keys. The port narrows the
// resource map the same way (usersListColumns, filterResourceColumns).
func ListUsers(r *web.Request) *web.Response {
	user := models.CurrentUser(r)

	// The PHP UsersListRequest::authorize() checks the UserPolicy@viewAny:
	// the user may list users when it holds user_list or
	// user_list_course-authored.
	allowed, err := UserCanViewAny(r, user)
	if err != nil {
		return web.Fail(err)
	}
	if !allowed {
		return unauthorized()
	}

	// The PHP FormRequest validates the query parameters and answers the
	// 422 for an invalid one; the framework's r.Query is lenient for
	// optional fields — it drops a parameter that fails a rule instead of
	// answering the 422 — so the port checks the raw parameters first, the
	// way the admin token list's checkAdminListQuery does.
	if res := checkUsersListQuery(r); res != nil {
		return res
	}

	if _, err := r.Query[UsersListRequest](); err != nil {
		return web.Fail(err)
	}

	// The PHP UserFilterCriteriaDto::instantiateFromRequest: the service
	// users are always hidden; the search, role, status, onboarding and
	// period parameters add their criteria.
	criteria, err := UserFilterCriteriaFromRequest(r, r)
	if err != nil {
		return web.Fail(err)
	}

	// The PHP OrderDto::instantiateFromRequest and the service's
	// orderBy($orderDto->getOrderBy(), $orderDto->getOrder() ?? 'asc').
	order := core.OrderFromRequest(r)

	// The PHP paginate($perPage, $columns, 'page', $page): the per_page
	// and page parameters, the compat.DefaultPerPage the PHP
	// config('app.paginate_count') carries when the request has none.
	paginator, err := NewUserService().SearchAndPaginate(r, criteria.CriteriaDto,
		compat.PerPage(r, compat.DefaultPerPage), compat.Page(r), &order)
	if err != nil {
		return web.Fail(err)
	}

	columns := usersListColumns(r)

	// The PHP UserFullCollection maps every user through the
	// UserFullResource; the port builds the same resource map per user.
	// The framework's Paginator.Map carries no error, so the mapping
	// records its first failure and the handler answers it after.
	var resourceErr error
	resources := paginator.Map(func(u User) map[string]any {
		if resourceErr != nil {
			return nil
		}

		fields, err := newUserFullResource(r, u)
		if err != nil {
			resourceErr = err

			return nil
		}

		if len(columns) > 0 {
			fields = filterResourceColumns(fields, columns)
		}

		return fields
	})
	if resourceErr != nil {
		return web.Fail(resourceErr)
	}

	return compat.Paginated(r, resources, compat.T(r.Context(), "Users search results", nil))
}

// checkUsersListQuery validates the raw query parameters the way the
// UsersListRequest rules do and answers the 422 the PHP FormRequest does.
// An empty value reads as null, the way the PHP ConvertEmptyStringsToNull
// middleware turns it.
func checkUsersListQuery(r *web.Request) *web.Response {
	query := r.URL.Query()

	// role: nullable, exists:roles,name.
	if raw, ok := query["role"]; ok && raw[0] != "" {
		_, err := model.Query[permissions.Role]().WhereEq("name", raw[0]).First(r)
		if err != nil {
			var notFound *db.NotFoundError
			if errors.As(err, &notFound) {
				return web.Invalid("role", "The selected role is invalid.")
			}

			return web.Fail(err)
		}
	}

	// status and onboarding: nullable, the StatusEnum and the
	// OnboardingStatus values — 0 and 1. The PHP BenSampo EnumValue rule
	// compares the query value with the enum's values loosely; the port
	// parses the number and checks it against the two values.
	for _, name := range []string{"status", "onboarding"} {
		if raw, ok := query[name]; ok && raw[0] != "" {
			value, err := strconv.Atoi(raw[0])
			if err != nil || (value != 0 && value != 1) {
				return web.Invalid(name, "The selected "+name+" is invalid.")
			}
		}
	}

	// from and to: nullable, date.
	for _, name := range []string{"from", "to"} {
		if raw, ok := query[name]; ok && raw[0] != "" {
			if _, err := time.Parse(time.DateOnly, raw[0]); err != nil {
				return web.Invalid(name, "The "+name+" is not a valid date.")
			}
		}
	}

	// order_by: sometimes, in the whitelist.
	if raw, ok := query["order_by"]; ok && raw[0] != "" {
		if !slices.Contains(usersListOrderBy, raw[0]) {
			return web.Invalid("order_by", "The selected order by is invalid.")
		}
	}

	return nil
}

// usersListColumns reads the fields and relations query parameters the
// PHP listUsers hands to the UserFullCollection's columns(): the keys the
// narrowed user resources carry. The PHP reads $request->get('fields')
// and $request->get('relations'); the port reads both the plain and the
// array forms of the two parameters and merges them, the way the PHP
// columns() calls merge.
func usersListColumns(r *web.Request) []string {
	query := r.URL.Query()

	var columns []string
	for _, key := range []string{"fields", "fields[]", "relations", "relations[]"} {
		columns = append(columns, query[key]...)
	}

	return columns
}

// filterResourceColumns narrows a user resource to the listed keys, the
// PHP UserFullResource::getResource's column filter: the resource keeps
// the keys the column list names and drops the rest.
func filterResourceColumns(fields map[string]any, columns []string) map[string]any {
	allowed := make(map[string]bool, len(columns))
	for _, column := range columns {
		allowed[column] = true
	}

	filtered := make(map[string]any, len(columns))
	for name, value := range fields {
		if allowed[name] {
			filtered[name] = value
		}
	}

	return filtered
}

// --- POST api/admin/users ------------------------------------------------------

// adminCreateSetting is one entry of the create body's settings list: a
// key and its value, the UserUpdateSettingsDto plucks the value out of
// each by its key. The PHP request validates settings.*.key (required,
// string) and settings.*.value (required, nullable, string); the port
// validates the key and lets the value carry a string or null, the way
// the register handler's registerSetting does (see
// port/packages/auth/deviations.md).
type adminCreateSetting struct {
	Key   string  `json:"key"`
	Value *string `json:"value"`
}

// Rules validates the settings entry the way UserCreateRequest's
// settings.*.key and settings.*.value rules do: the key a required
// string, the value a nullable string.
func (f *adminCreateSetting) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Key, rule.Required, rule.String),
	)
}

// AdminCreateUserRequest is the input UserCreateRequest validates into,
// the Go counterpart of Ulams\Auth\Http\Requests\Admin\UserCreateRequest:
// the created user's names, roles, email, verified flag, password,
// groups, settings and return URL. The PHP request's authorize() checks
// the UserPolicy@create against the signed-in user; the handler runs the
// same check before the validation. The model-fields metadata rules
// (ModelFields::getFieldsMetadataRules) land with the model-fields
// package; the port validates the fixed rules only (see
// port/packages/auth/deviations.md).
type AdminCreateUserRequest struct {
	FirstName string               `json:"first_name"`
	LastName  string               `json:"last_name"`
	Roles     []string             `json:"roles"`
	Email     string               `json:"email"`
	Verified  *bool                `json:"verified"`
	Password  string               `json:"password"`
	Groups    []int64              `json:"groups"`
	Settings  []adminCreateSetting `json:"settings"`
	ReturnURL string               `json:"return_url"`
}

// Rules validates the input the way UserCreateRequest::rules does: the
// first and last name required strings of at most 255 characters without
// HTML tags, the email a required unique string, the verified flag an
// optional boolean, the password the user's password rules, the groups a
// list of existing group ids and the return_url an allowed URL of at most
// 2048 characters, required while the ulams_auth.return_url config
// carries none (the PHP Rule::requiredIf). The email's unique rule
// ignores the soft-deleted rows, the way the PHP test
// testCreateUserWithDeletedUserEmail expects: a deleted user's email does
// not block a new account.
func (f *AdminCreateUserRequest) Rules(r *web.Request) (validation.Rules, error) {
	return validation.For(f,
		rule.Field(&f.FirstName, rule.Required, rule.String, rule.Max(255), NoHtmlTags{}),
		rule.Field(&f.LastName, rule.Required, rule.String, rule.Max(255), NoHtmlTags{}),
		rule.Field(&f.Email, rule.Required, rule.String, rule.Email, rule.Max(255),
			rule.Unique("users", "email").Where("deleted_at", nil)),
		rule.Field(&f.Verified, rule.Boolean),
		rule.Field(&f.Password, rule.Required, rule.String, rule.Min(6)),
		rule.Field(&f.Groups, rule.Each(rule.Integer, rule.Exists("groups", "id"))),
		rule.Field(&f.ReturnURL, rule.URL, rule.Max(2048), AllowedReturnUrl{},
			rule.When(ReturnURL(r.Context()) == "", rule.Required)),
	), nil
}

// AdminCreateUser answers POST api/admin/users, the Go port of
// UserController@createUser: it creates the user with its settings, roles
// and groups (UserService::createWithSettings,
// UserGroupService::addMemberToMultipleGroups), fires the
// AccountRegistered event for the unverified account and answers the
// UserFullResource's shape behind the PHP success envelope with the
// "Created user" message and the 201 the PHP sendResponseForResource
// answers a recently created model.
func AdminCreateUser(r *web.Request) *web.Response {
	user := models.CurrentUser(r)

	// The PHP UserCreateRequest::authorize() checks the UserPolicy@create:
	// the user may create users when it holds user_create.
	allowed, err := UserCanCreate(r, user)
	if err != nil {
		return web.Fail(err)
	}
	if !allowed {
		return unauthorized()
	}

	form, err := r.Validate[AdminCreateUserRequest]()
	if err != nil {
		return web.Fail(err)
	}

	// The PHP UserSaveDto::instantiateFromRequest and
	// UserUpdateSettingsDto::instantiateFromRequest read the body's user
	// columns and settings.
	userSaveDto, err := UserSaveFromRequest(r)
	if err != nil {
		return web.Fail(err)
	}

	userSettingsDto, err := UserUpdateSettingsFromRequest(r)
	if err != nil {
		return web.Fail(err)
	}

	userService := NewUserService()
	created, err := userService.CreateWithSettings(r, userSaveDto, userSettingsDto)
	if err != nil {
		return web.Fail(err)
	}

	// The PHP updateAdditionalFieldsFromRequest reads the request's values
	// for the user's additional fields; the port passes the request body
	// and the service keeps the keys the model-fields metadata names.
	body, err := r.Bind[map[string]any]()
	if err != nil {
		return web.Fail(err)
	}
	if err := userService.UpdateAdditionalFieldsFromRequest(r, &created, body); err != nil {
		return web.Fail(err)
	}

	// The PHP addMemberToMultipleGroups($request->input('groups', []),
	// $user).
	groups := make([]any, len(form.Groups))
	for i, id := range form.Groups {
		groups[i] = id
	}
	if err := NewUserGroupService().AddMemberToMultipleGroups(r, groups, &created); err != nil {
		return web.Fail(err)
	}

	// The PHP fires Illuminate's Registered event and, for a user that
	// must verify its email and has not verified it, the AccountRegistered
	// event carrying the request's return_url or the config's. The Go port
	// carries no separate Registered event: the AccountRegistered
	// listener (SendEmailVerificationNotification) is the Registered
	// listener's counterpart, so the port fires AccountRegistered for the
	// unverified account alone (see port/packages/auth/deviations.md).
	if !created.EmailVerified() {
		returnURL := form.ReturnURL
		if returnURL == "" {
			returnURL = ReturnURL(r.Context())
		}

		event.Dispatch(r, AccountRegistered{User: created.User, ReturnURL: &returnURL})
	}

	fields, err := newUserFullResource(r, created)
	if err != nil {
		return web.Fail(err)
	}

	return compat.OK(fields, compat.T(r.Context(), "Created user", nil)).WithStatus(compat.StatusCreated)
}

// --- GET api/admin/users/{id} --------------------------------------------------

// AdminGetUser answers GET api/admin/users/{id}, the Go port of
// UserController@getUser: it reads one user of the tenant and answers the
// UserFullResource's shape behind the PHP success envelope with the
// "User details" message.
//
// The PHP UserGetRequest::authorize() resolves the route user first —
// getRouteUser()'s User::query()->find carries the SoftDeletes global
// scope and a missing user throws the UserNotFoundException the exception
// handler renders as the 422 "User Not Found" — and only then checks the
// UserPolicy@view against the route user. The port resolves the user the
// same way (the compat NotDeleted scope) and answers the 403 for a denied
// policy. A non-numeric id answers the same 422: the PHP find answers
// null for an id no row carries. See
// port/packages/auth/deviations.md.
func AdminGetUser(r *web.Request) *web.Response {
	user := models.CurrentUser(r)

	id, err := r.PathInt("id")
	if err != nil {
		return web.Fail(NewUserNotFoundError(""))
	}

	target, err := model.Query[User]().
		Scope(compat.NotDeleted[User]()).
		WhereEq("id", id).
		First(r)
	if err != nil {
		var notFound *db.NotFoundError
		if errors.As(err, &notFound) {
			return web.Fail(NewUserNotFoundError(""))
		}

		return web.Fail(err)
	}

	// The PHP UserGetRequest::authorize() checks the UserPolicy@view
	// against the route user.
	allowed, err := UserCanView(r, user, &target)
	if err != nil {
		return web.Fail(err)
	}
	if !allowed {
		return unauthorized()
	}

	fields, err := newUserFullResource(r, target)
	if err != nil {
		return web.Fail(err)
	}

	return compat.OK(fields, compat.T(r.Context(), "User details", nil))
}