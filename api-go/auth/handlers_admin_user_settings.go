package auth

import (
	"net/http"

	"go.laravel.com/model"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/compat"
	"app/models"
)

// This file ports the auth package's admin user settings handlers
// (task 101328): UserSettingsController@listUserSettings,
// @patchUserSettings and @putUserSettings
// (api/packages/auth/src/Http/Controllers/Admin/UserSettingsController.php),
// with the UserSettingsListRequest and the admin UserSettingsUpdateRequest
// rules and the UserPolicy@view and @updateSettings checks the PHP
// requests' authorize() methods carry. The user repository's settings
// helpers (PatchSettingsUsingDto, PutSettingsUsingDto) are task 101302,
// the policies task 101309 and the UserSetting model and the
// UserSettingValueCast task 101301; this file only wires them to the
// routes. The responses go through the compat envelopes with the PHP
// "User settings" message; the resource shape lives in resources.go
// (newUserSettingCollection). See port/packages/auth/deviations.md.
//
// The PHP FormRequests carry the policy checks in their authorize()
// methods; the Go port runs the same checks through the package's policy
// functions (UserCanView, UserCanUpdateSettings) before the validation
// step, answering the same 403 the PHP exception handler renders. Both
// requests resolve the route user before the policy check — the PHP
// AbstractUserIdInRouteRequest::getRouteUser() runs inside authorize() —
// so a missing or soft-deleted user answers the UserNotFoundException's
// 422 "User Not Found" before the Gate check runs.

// --- the request input ---------------------------------------------------------

// adminUserSetting is one entry of the settings body's list: a key and its
// value, the UserUpdateSettingsDto plucks the value out of each by its
// key. The PHP admin UserSettingsUpdateRequest validates
// settings.*.key (required, string) and settings.*.value (required,
// nullable, string); the port validates the key and lets the value carry
// a string or null, the way the admin create's settings entry does (see
// port/packages/auth/deviations.md).
type adminUserSetting struct {
	Key   string  `json:"key"`
	Value *string `json:"value"`
}

// Rules validates the settings entry the way the admin
// UserSettingsUpdateRequest's settings.*.key and settings.*.value rules
// do: the key a required string, the value a nullable string.
func (f *adminUserSetting) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Key, rule.Required, rule.String),
	)
}

// AdminUserSettingsUpdateRequest is the input the admin
// UserSettingsUpdateRequest validates into, the Go counterpart of
// Ulams\Auth\Http\Requests\Admin\UserSettingsUpdateRequest: the settings
// list the request writes onto the route user. The PHP request's
// authorize() checks the UserPolicy@updateSettings against the route
// user; the handler runs the same check before the validation. The PHP
// rules carry settings (required, array) and settings.* (array); the Go
// port's slice type rejects a non-array value at decode time, so the
// field carries the required rule alone. The parent request's id rules
// (required, exists:users,id) are covered by the handler's route-user
// lookup, which answers the same 422 for a missing id.
type AdminUserSettingsUpdateRequest struct {
	Settings []adminUserSetting `json:"settings"`
}

// Rules validates the input the way the admin UserSettingsUpdateRequest's
// settings rule does: the settings a required list.
func (f *AdminUserSettingsUpdateRequest) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Settings, rule.Required),
	)
}

// --- GET api/admin/users/{id}/settings -----------------------------------------

// AdminListUserSettings answers GET api/admin/users/{id}/settings, the Go
// port of UserSettingsController@listUserSettings: the route user's
// settings behind the PHP success envelope with the "User settings"
// message. The PHP answers the UserSettingCollection of the refreshed
// user's settings relation — the collection flattens the user's settings
// into one object of key → value pairs, every value read through the
// UserSettingValueCast; the port builds the same flat object
// (newUserSettingCollection).
func AdminListUserSettings(r *web.Request) *web.Response {
	user := models.CurrentUser(r)

	// The PHP UserSettingsListRequest::authorize() resolves the route
	// user (getRouteUser, the UserNotFoundException's 422 for a missing
	// one) and then checks the UserPolicy@view against it.
	target, err := findAdminUser(r)
	if err != nil {
		return web.Fail(err)
	}

	allowed, err := UserCanView(r, user, &target)
	if err != nil {
		return web.Fail(err)
	}
	if !allowed {
		return unauthorized()
	}

	// The PHP generateUserSettingsCollectionResponse refreshes the user
	// and answers its settings relation; the port reads the same rows.
	settings, err := model.Query[UserSetting]().
		WhereEq("user_id", target.ID).
		Get(r)
	if err != nil {
		return web.Fail(err)
	}

	return compat.OK(newUserSettingCollection(settings), compat.T(r.Context(), "User settings", nil))
}

// --- PATCH api/admin/users/{id}/settings ---------------------------------------

// AdminPatchUserSettings answers PATCH api/admin/users/{id}/settings, the
// Go port of UserSettingsController@patchUserSettings: it merges the
// request's settings into the route user's existing ones (the repository's
// patchSettingsUsingDto — one row per key, created when absent and updated
// when present; the settings the body does not name stay) and answers the
// user's settings behind the PHP success envelope with the "User settings"
// message. The PHP controller catches the repository's exception and
// answers the 400 {"error": message} (badRequest); the Go port answers the
// write's error the same way.
func AdminPatchUserSettings(r *web.Request) *web.Response {
	user := models.CurrentUser(r)

	// The PHP admin UserSettingsUpdateRequest::authorize() resolves the
	// route user (getRouteUser) and then checks the UserPolicy@
	// updateSettings against it.
	target, err := findAdminUser(r)
	if err != nil {
		return web.Fail(err)
	}

	allowed, err := UserCanUpdateSettings(r, user, &target)
	if err != nil {
		return web.Fail(err)
	}
	if !allowed {
		return unauthorized()
	}

	if _, err := r.Validate[AdminUserSettingsUpdateRequest](); err != nil {
		return web.Fail(err)
	}

	// The PHP UserUpdateSettingsDto::instantiateFromRequest plucks the
	// value out of each entry of the request's settings list by its key.
	dto, err := UserUpdateSettingsFromRequest(r)
	if err != nil {
		return web.Fail(err)
	}

	// The PHP patchSettingsUsingDto merges the DTO's settings into the
	// user's; the repository answers the user's settings, the rows the
	// PHP $user->refresh() + settings relation read.
	settings, err := NewUserRepository().PatchSettingsUsingDto(r, &target, dto)
	if err != nil {
		return badRequest(err)
	}

	return compat.OK(newUserSettingCollection(settings), compat.T(r.Context(), "User settings", nil))
}

// --- PUT api/admin/users/{id}/settings -----------------------------------------

// AdminPutUserSettings answers PUT api/admin/users/{id}/settings, the Go
// port of UserSettingsController@putUserSettings: it replaces the route
// user's settings with the request's (the repository's
// putSettingsUsingDto — the settings the body does not name are deleted)
// and answers the user's settings behind the PHP success envelope with
// the "User settings" message. The PHP controller catches the
// repository's exception and answers the 400 {"error": message}
// (badRequest); the Go port answers the write's error the same way.
func AdminPutUserSettings(r *web.Request) *web.Response {
	user := models.CurrentUser(r)

	// The PHP admin UserSettingsUpdateRequest::authorize() resolves the
	// route user (getRouteUser) and then checks the UserPolicy@
	// updateSettings against it.
	target, err := findAdminUser(r)
	if err != nil {
		return web.Fail(err)
	}

	allowed, err := UserCanUpdateSettings(r, user, &target)
	if err != nil {
		return web.Fail(err)
	}
	if !allowed {
		return unauthorized()
	}

	if _, err := r.Validate[AdminUserSettingsUpdateRequest](); err != nil {
		return web.Fail(err)
	}

	// The PHP UserUpdateSettingsDto::instantiateFromRequest plucks the
	// value out of each entry of the request's settings list by its key.
	dto, err := UserUpdateSettingsFromRequest(r)
	if err != nil {
		return web.Fail(err)
	}

	// The PHP putSettingsUsingDto replaces the user's settings; the
	// repository answers the user's settings, the rows the PHP
	// $user->refresh() + settings relation read.
	settings, err := NewUserRepository().PutSettingsUsingDto(r, &target, dto)
	if err != nil {
		return badRequest(err)
	}

	return compat.OK(newUserSettingCollection(settings), compat.T(r.Context(), "User settings", nil))
}

// badRequest answers the 400 the PHP controller's catch branch renders:
// JsonResponse(['error' => $ex->getMessage()], 400) — the {"error":
// message} shape, not the compat error envelope.
func badRequest(err error) *web.Response {
	return web.JSON(map[string]string{"error": err.Error()}).
		WithStatus(http.StatusBadRequest)
}