package auth

import (
	"context"
	"net/http"

	"go.laravel.com/event"
	"go.laravel.com/model"
	"go.laravel.com/urls"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/compat"
	"app/core"
	"app/models"
	"app/passport"
	"app/permissions"
	"app/tenancy"
)

// This file ports the auth package's four public HTTP handlers
// (api/packages/auth/src/Http/Controllers): MetaController@show,
// RegisterApiController@register, LoginApiController@login and
// LogoutApiController@logout. Each is a func(r *web.Request) *web.Response
// the routes register (routes.go); the input structs carry the FormRequest
// rules as Rules() validation. The responses go through the compat
// envelopes with the PHP messages and status codes. See
// port/packages/auth/deviations.md.

// MetaContract is the Go port of MetaController::CONTRACT: the version of
// the capability document's shape.
const MetaContract = 1

// metaFeatures is the features block of the capability document, the Go
// port of MetaController@show's features array. The PHP reads the ai flag
// from the LlmClient contract, courseBuilder from the course-builder
// service provider and livingCourse from the living-course provider; none
// of those packages is ported and no LlmClient contract exists, so the
// three flags answer false until their tasks land (see
// port/packages/auth/deviations.md).
type metaFeatures struct {
	AI            bool `json:"ai"`
	CourseBuilder bool `json:"courseBuilder"`
	LivingCourse  bool `json:"livingCourse"`
	DeviceLogin   bool `json:"deviceLogin"`
	ScopedTokens  bool `json:"scopedTokens"`
	Idempotency   bool `json:"idempotency"`
	PlatformAPI   bool `json:"platformApi"`
	Demo          bool `json:"demo"`
}

// metaDocument is the capability document the meta endpoint answers, the
// Go port of MetaController@show's sendResponse payload.
type metaDocument struct {
	API      string       `json:"api"`
	Version  string       `json:"version"`
	Contract int          `json:"contract"`
	Host     string       `json:"host"`
	Kind     string       `json:"kind"`
	Features metaFeatures `json:"features"`
}

// Meta answers GET api/meta, the Go port of MetaController@show: what this
// host can do, so clients (the CLI, MCP, the SDK) can adapt without trial
// and error. The host's kind is platform on a platform host and tenant
// otherwise; the platformApi flag is the ulams_tenancy.platform_api config
// and a platform host; the demo flag is the ulams_demo.enabled config (the
// DEMO_MODE env, the demo package not being ported). The deviceLogin flag
// is whether the auth.device.code route exists, the PHP Route::has.
func Meta(r *web.Request) *web.Response {
	platform := IsPlatformHost(r.Context(), r.Hostname())

	doc := metaDocument{
		API:      "ulams",
		Version:  Version(),
		Contract: MetaContract,
		Host:     r.Hostname(),
		Kind:     "tenant",
		Features: metaFeatures{
			DeviceLogin:  urls.Has(r.Context(), "auth.device.code"),
			ScopedTokens: true,
			Idempotency:  true,
			PlatformAPI:  tenancy.ConfigFrom(r.Context()).PlatformAPI && platform,
			Demo:         DemoEnabled(),
		},
	}

	if platform {
		doc.Kind = "platform"
	}

	return compat.OK(doc, compat.T(r.Context(), "Capabilities", nil))
}

// RegisterInput is the input RegisterRequest validates into: the register
// body. The verified and roles keys are prohibited (the registration flow
// never sets them); the groups and settings lists are optional.
type RegisterInput struct {
	FirstName            string                        `json:"first_name"`
	LastName             string                        `json:"last_name"`
	Email                string                        `json:"email"`
	Password             string                        `json:"password"`
	PasswordConfirmation string                        `json:"password_confirmation"`
	Verified             *bool                         `json:"verified"`
	Groups               []int64                       `json:"groups"`
	Settings             []registerSetting             `json:"settings"`
	Roles                *[]string                     `json:"roles"`
	ReturnURL            string                        `json:"return_url"`
}

// registerSetting is one entry of the register body's settings list: a key
// and its value, the UserUpdateSettingsDto plucks.
type registerSetting struct {
	Key   string  `json:"key"`
	Value *string `json:"value"`
}

// Rules validates the settings entry the way RegisterRequest's settings.*.key
// and settings.*.value rules do: the key a required string, the value a
// nullable string (the PHP required+nullable pair answers the framework's
// non-implicit rules skipping a null, see port/packages/auth/deviations.md).
func (f *registerSetting) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Key, rule.Required, rule.String),
	)
}

// Rules validates the input the way RegisterRequest::rules does: the first
// and last name required strings of at most 255 characters without HTML
// tags, the email a required unique string, the password the user's password
// rules confirmed by a confirmation field, the verified and roles keys
// prohibited, the groups a list of existing group ids, the settings a list
// of key/value pairs and the return_url a required allowed URL of at most
// 2048 characters. The PHP merges the model-fields metadata rules on top;
// the port leaves them to the model-fields package's task (see
// port/packages/auth/deviations.md).
func (f *RegisterInput) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.FirstName, rule.Required, rule.String, rule.Max(255), NoHtmlTags{}),
		rule.Field(&f.LastName, rule.Required, rule.String, rule.Max(255), NoHtmlTags{}),
		rule.Field(&f.Email, rule.Required, rule.String, rule.Email, rule.Max(255), rule.Unique("users", "email")),
		rule.Field(&f.Password, rule.Required, rule.String, rule.Min(6), rule.Confirmed),
		rule.Field(&f.Verified, rule.Prohibited),
		rule.Field(&f.Groups, rule.Each(rule.Integer, rule.Exists("groups", "id"))),
		rule.Field(&f.Roles, rule.Prohibited),
		rule.Field(&f.ReturnURL, rule.Required, rule.URL, rule.Max(2048), AllowedReturnUrl{}),
	)
}

// Register answers POST api/auth/register, the Go port of
// RegisterApiController@register: it creates the account a guest registers,
// fires the registration event and answers the PHP success envelope. The
// route is guest-only (the PHP authorize() check) and behind the
// RegistrationEnabled middleware (routes.go).
func Register(r *web.Request) *web.Response {
	// The PHP RegisterRequest::authorize() admits only a guest; an
	// authenticated request fails with the authorization 403.
	if r.User[models.User]() != nil {
		return unauthorized()
	}

	form, err := r.Validate[RegisterInput]()
	if err != nil {
		return web.Fail(err)
	}

	mustBeEnabledByAdmin := AccountMustBeEnabledByAdmin(r.Context())
	autoVerifiedEmail := AutoVerifiedEmail(r.Context())

	userSaveDto, err := UserSaveFromRequest(r)
	if err != nil {
		return web.Fail(err)
	}
	userSaveDto.SetRoles([]string{string(core.UserRoleStudent)})
	userSaveDto.SetIsActive(!mustBeEnabledByAdmin)

	userSettingsDto, err := UserUpdateSettingsFromRequest(r)
	if err != nil {
		return web.Fail(err)
	}

	userService := NewUserService()
	user, err := userService.CreateWithSettings(r, userSaveDto, userSettingsDto)
	if err != nil {
		return web.Fail(err)
	}

	// The PHP updateAdditionalFieldsFromRequest reads the request's values
	// for the user's additional fields; the port passes the request body and
	// the service keeps the keys the model-fields metadata names.
	body, err := r.Bind[map[string]any]()
	if err != nil {
		return web.Fail(err)
	}
	if err := userService.UpdateAdditionalFieldsFromRequest(r, &user, body); err != nil {
		return web.Fail(err)
	}

	groupService := NewUserGroupService()
	groups := make([]any, len(form.Groups))
	for i, id := range form.Groups {
		groups[i] = id
	}
	if err := groupService.RegisterMemberToMultipleGroups(r, groups, &user); err != nil {
		return web.Fail(err)
	}

	if mustBeEnabledByAdmin {
		admins, err := usersHoldingPermission(r.Context(), string(PermissionUserVerifyAccount))
		if err != nil {
			return web.Fail(err)
		}
		for _, admin := range admins {
			event.Dispatch(r, AccountMustBeEnableByAdmin{User: admin, RegisteredUser: user.User})
		}

		return compat.OK(nil, compat.T(r.Context(), "Registered, account must be enabled by admin", nil))
	}

	if autoVerifiedEmail {
		if err := userService.markEmailAsVerified(r, &user); err != nil {
			return web.Fail(err)
		}
		event.Dispatch(r, AccountConfirmed{User: user.User})
	} else {
		returnURL := form.ReturnURL
		event.Dispatch(r, AccountRegistered{User: user.User, ReturnURL: &returnURL})
	}

	return compat.OK(nil, compat.T(r.Context(), "Registered", nil))
}

// LoginInput is the input LoginRequest validates into: the login body.
type LoginInput struct {
	Email      string `json:"email"`
	Password   string `json:"password"`
	RememberMe *bool  `json:"remember_me"`
}

// Rules validates the input the way LoginRequest::rules does: the email a
// required string, the password the user's password rules and the remember_me
// a boolean.
func (f *LoginInput) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Email, rule.Required, rule.String, rule.Email, rule.Max(255)),
		rule.Field(&f.Password, rule.Required, rule.String, rule.Min(6)),
		rule.Field(&f.RememberMe, rule.Boolean),
	)
}

// Login answers POST api/auth/login, the Go port of
// LoginApiController@login: it verifies the credentials, issues the personal
// access token and answers the login resource. The route is guest-only (the
// PHP authorize() check). A failed credential answers the PHP controller's
// raw 422 {"message": ...} through the service's *ServiceError.
func Login(r *web.Request) *web.Response {
	// The PHP LoginRequest::authorize() admits only a guest.
	if r.User[models.User]() != nil {
		return unauthorized()
	}

	form, err := r.Validate[LoginInput]()
	if err != nil {
		return web.Fail(err)
	}

	userService := NewUserService()
	user, err := userService.Login(r, form.Email, form.Password)
	if err != nil {
		return web.Fail(err)
	}

	rememberMe := form.RememberMe != nil && *form.RememberMe
	authService := NewAuthService()
	issued, err := authService.CreateTokenForUser(r, &user, rememberMe)
	if err != nil {
		return web.Fail(err)
	}

	return compat.OK(newLoginResource(issued), compat.T(r.Context(), "Login successful", nil))
}

// Logout answers POST api/auth/logout, the Go port of
// LogoutApiController@logout: it revokes the current token and fires the
// Logout event. The route sits behind the auth:api guard (routes.go), so the
// request always carries an authenticated user and a bearer token.
func Logout(r *web.Request) *web.Response {
	user := r.User[models.User]()

	// The PHP $user->token()->revoke() revokes the current access token; the
	// port reads the token's jti from the bearer and revokes the row.
	if jti := jwtClaim(r.BearerToken(), "jti"); jti != "" {
		if err := passport.Revoke(r, jti); err != nil {
			return web.Fail(err)
		}
	}

	event.Dispatch(r, LogoutEvent{User: *user})

	return compat.OK(nil, compat.T(r.Context(), "You have been successfully logged out!", nil))
}

// ImpersonateInput is the input ImpersonateRequest validates into: the
// user_id the signed-in admin impersonates.
type ImpersonateInput struct {
	UserID int64 `json:"user_id"`
}

// Rules validates the input the way ImpersonateRequest::rules does: the
// user_id a required integer that exists in the users table.
func (f *ImpersonateInput) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.UserID, rule.Required, rule.Integer, rule.Exists("users", "id")),
	)
}

// Impersonate answers POST api/admin/auth/impersonate, the Go port of
// LoginApiController@impersonate: the signed-in admin impersonates the user
// with the given id and receives a fresh token for that user. The PHP
// ImpersonateRequest::authorize() checks the UserPolicy@impersonate against
// the signed-in user; the port runs the same check (UserCanImpersonate)
// before the validation step, answering the policy's 403 for a user without
// the impersonate permission. The service finds the user, dispatches the
// Impersonate event and the handler issues the token and answers the login
// resource behind the "Impersonate successful" envelope.
//
// The PHP controller wraps the whole body in a try/catch that answers any
// exception as a raw 422 {"message": ...}; the port relies on the service's
// *ServiceError status through web.Fail, the same decision the login handler
// carries (see port/packages/auth/deviations.md). The exists rule answers
// the missing-user 422 before the service runs, so the two agree.
func Impersonate(r *web.Request) *web.Response {
	user := models.CurrentUser(r)

	// The PHP ImpersonateRequest::authorize() checks the UserPolicy@
	// impersonate against the signed-in user.
	allowed, err := UserCanImpersonate(r, user)
	if err != nil {
		return web.Fail(err)
	}
	if !allowed {
		return unauthorized()
	}

	form, err := r.Validate[ImpersonateInput]()
	if err != nil {
		return web.Fail(err)
	}

	userService := NewUserService()
	impersonated, err := userService.Impersonate(r, form.UserID)
	if err != nil {
		return web.Fail(err)
	}

	authService := NewAuthService()
	issued, err := authService.CreateTokenForUser(r, &impersonated, false)
	if err != nil {
		return web.Fail(err)
	}

	return compat.OK(newLoginResource(issued), compat.T(r.Context(), "Impersonate successful", nil))
}

// unauthorized answers the 403 a denied PHP policy or a failed FormRequest
// authorize() answers: the exception handler renders the AccessDeniedHttpException
// as {"error": "This action is unauthorized."} with a 403.
func unauthorized() *web.Response {
	return web.JSON(map[string]string{"error": "This action is unauthorized."}).
		WithStatus(http.StatusForbidden)
}

// usersHoldingPermission answers the users who hold the named permission,
// directly or through a role, the Go counterpart of the PHP
// User::permission($name)->get() scope the registration's admin-approval
// branch runs. The permissions package carries no exported holder query, so
// the port reads the pivot tables directly.
func usersHoldingPermission(ctx context.Context, name string) ([]models.User, error) {
	permissionIDs, err := model.Query[permissions.Permission]().
		WhereEq("name", name).
		WhereEq("guard_name", permissions.Guard).
		Pluck[int64](ctx, "id")
	if err != nil {
		return nil, err
	}

	if len(permissionIDs) == 0 {
		return nil, nil
	}

	// The direct grants.
	userIDs, err := model.Query[permissions.ModelHasPermission]().
		WhereIn("permission_id", permissionIDs).
		WhereEq("model_type", permissions.ModelType).
		Pluck[int64](ctx, "model_id")
	if err != nil {
		return nil, err
	}

	// The grants carried by a role.
	roleIDs, err := model.Query[permissions.RoleHasPermission]().
		WhereIn("permission_id", permissionIDs).
		Pluck[int64](ctx, "role_id")
	if err != nil {
		return nil, err
	}
	if len(roleIDs) > 0 {
		viaRoles, err := model.Query[permissions.ModelHasRole]().
			WhereIn("role_id", roleIDs).
			WhereEq("model_type", permissions.ModelType).
			Pluck[int64](ctx, "model_id")
		if err != nil {
			return nil, err
		}
		userIDs = append(userIDs, viaRoles...)
	}

	if len(userIDs) == 0 {
		return nil, nil
	}

	return model.Query[models.User]().
		WhereIn("id", userIDs).
		Get(ctx)
}