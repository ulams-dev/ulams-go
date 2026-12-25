package auth

import (
	"context"
	"net/http"
	"path"
	"strconv"
	"strings"

	"go.laravel.com/str"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/compat"
	"app/models"
	"app/tenancy"
)

// This file ports the auth package's avatar handlers (task 101321): the
// profile upload and deletion (ProfileAPIController@uploadAvatar and
// @deleteAvatar, api/packages/auth/src/Http/Controllers/
// ProfileAPIController.php) and the admin upload and deletion of another
// user's avatar (Admin\UserController@uploadAvatar and @deleteAvatar), with
// the three FormRequests' rules (UploadAvatarRequest,
// Admin\UserAvatarUploadRequest, Admin\UserAvatarDeleteRequest) and the
// files package's FileOrStringRule. The storage calls run on the tenant's
// disk (tenancy.Disk, notes §8) through UserService::UploadAvatar and
// DeleteAvatar; the responses go through the compat envelopes with the PHP
// messages and status codes. See port/packages/auth/deviations.md.
//
// The PHP FormRequests carry the policy checks in their authorize() methods
// (UserPolicy@update against the signed-in user for the profile routes and
// against the route user for the admin routes); the Go port runs the same
// checks through the package's policy function (UserCanUpdate) before the
// validation step, answering the same 403 the PHP exception handler renders.
// The profile deletion route carries no policy check — the PHP route takes
// a plain Request.

// avatarMimes are the extensions the avatar upload accepts, the PHP
// 'mimes:png,jpg,jpeg,svg,gif' rule of UploadAvatarRequest and
// UserAvatarUploadRequest.
var avatarMimes = []string{"png", "jpg", "jpeg", "svg", "gif"}

// --- POST api/profile/upload-avatar ------------------------------------------

// UploadAvatarRequest is the input UploadAvatarRequest validates into, the
// Go counterpart of Ulams\Auth\Http\Requests\UploadAvatarRequest: the
// avatar upload, required, a file and one of the avatar mimes. The PHP
// request's authorize() checks the UserPolicy@update against the signed-in
// user themselves; the handler runs the same check before the validation.
type UploadAvatarRequest struct {
	Avatar *web.Upload `json:"avatar"`
}

// Rules validates the input the way UploadAvatarRequest::rules does: the
// avatar a required uploaded file of one of the avatar mimes.
func (f *UploadAvatarRequest) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Avatar, rule.Required, rule.File, rule.Mimes(avatarMimes...)),
	)
}

// UploadAvatar answers POST api/profile/upload-avatar, the Go port of
// ProfileAPIController@uploadAvatar: it stores the uploaded avatar on the
// tenant's disk (UserService::UploadAvatar, the FileHelper::getFilePath
// behaviour) and answers the UserFullResource's shape behind the PHP success
// envelope with the "Avatar uploaded" message. The PHP sendError branch —
// the service answers null only for a value that is neither a file nor an
// existing string, which the request's rules rule out — answers the 422 the
// PHP sendError carries (see port/packages/auth/deviations.md).
func UploadAvatar(r *web.Request) *web.Response {
	user := models.CurrentUser(r)

	// The PHP UploadAvatarRequest::authorize() checks the UserPolicy@update
	// against the signed-in user themselves.
	allowed, err := UserCanUpdate(r, user, &User{User: *user})
	if err != nil {
		return web.Fail(err)
	}
	if !allowed {
		return unauthorized()
	}

	form, err := r.Validate[UploadAvatarRequest]()
	if err != nil {
		return web.Fail(err)
	}

	userService := NewUserService()
	updated, err := userService.UploadAvatar(r, &User{User: *user}, form.Avatar)
	if err != nil {
		return web.Fail(err)
	}

	if updated.PathAvatar == nil || *updated.PathAvatar == "" {
		return compat.Error(http.StatusUnprocessableEntity, compat.T(r.Context(), "Avatar not uploaded", nil), nil)
	}

	fields, err := newUserFullResource(r, updated)
	if err != nil {
		return web.Fail(err)
	}

	return compat.OK(fields, compat.T(r.Context(), "Avatar uploaded", nil))
}

// --- DELETE api/profile/delete-avatar ----------------------------------------

// DeleteAvatar answers DELETE api/profile/delete-avatar, the Go port of
// ProfileAPIController@deleteAvatar: it removes the signed-in user's avatar
// file and clears path_avatar (UserService::DeleteAvatar) and answers the
// PHP success envelope with the "Avatar deleted" message. The PHP route
// carries no policy check — it takes a plain Request — and the service
// answers false when the user holds no avatar, the 422 "Avatar not deleted"
// the PHP sendError carries.
func DeleteAvatar(r *web.Request) *web.Response {
	user := models.CurrentUser(r)

	userService := NewUserService()
	success, err := userService.DeleteAvatar(r, &User{User: *user})
	if err != nil {
		return web.Fail(err)
	}

	if success {
		return compat.OK(nil, compat.T(r.Context(), "Avatar deleted", nil))
	}

	return compat.Error(http.StatusUnprocessableEntity, compat.T(r.Context(), "Avatar not deleted", nil), nil)
}

// --- POST api/admin/users/{id}/avatar ----------------------------------------

// AdminUserAvatarUploadRequest is the input UserAvatarUploadRequest
// validates into, the Go counterpart of
// Ulams\Auth\Http\Requests\Admin\UserAvatarUploadRequest: the avatar is
// either an uploaded file — required, a file and one of the avatar mimes —
// or the path string of a file already on the tenant's disk, the
// FileOrStringRule the PHP request carries. The parent request's id rules
// (required, exists:users) run against the route's user id, which the
// handler reads and resolves before the validation (see
// port/packages/auth/deviations.md).
//
// The pathPrefix is the avatars/<id> prefix the string avatar must carry,
// the $pathPrefix the PHP request builds from the route's id; the handler
// sets it from the route before the validation. The binder skips
// unexported fields, so a client cannot set it.
type AdminUserAvatarUploadRequest struct {
	Avatar any `json:"avatar"`

	pathPrefix string
}

// Rules validates the input the way UserAvatarUploadRequest::rules does:
// the avatar a required file or an existing path under the request's
// avatars/<id> prefix, the FileOrStringRule.
func (f *AdminUserAvatarUploadRequest) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Avatar, rule.Required, FileOrString{PathPrefix: f.pathPrefix}),
	)
}

// FileOrString is the Go counterpart of Ulams\Files\Rules\FileOrStringRule
// (api/packages/files/src/Rules/FileOrStringRule.php): the field accepts an
// uploaded file — validated with the file rules it carries — or the path
// string of a file that exists on the tenant's disk and starts with the
// PathPrefix. A value that is neither a file nor a string passes, the way
// the PHP rule passes it (it checks is_a UploadedFile and is_string only);
// the controller's file ?? get lookup then answers the value and
// FileHelper::getFilePath turns it into a null path.
type FileOrString struct {
	// PathPrefix is the prefix the string path must start with, the PHP
	// rule's $pathPrefix ('avatars/<route id>' for the admin avatar
	// request). An empty prefix accepts any path.
	PathPrefix string
}

// Validate checks the field the way FileOrStringRule::passes does: an
// uploaded file must pass the avatar mimes rule, a string must name a file
// on the tenant's disk under the prefix.
func (r FileOrString) Validate(ctx context.Context, field validation.Field) error {
	if _, ok := field.File(); ok {
		// The file case: the PHP rule validates the upload with the file
		// rules it carries ('file', 'mimes:png,jpg,jpeg,svg,gif').
		return rule.Mimes(avatarMimes...).Validate(ctx, field)
	}

	value, ok := field.Value.(string)
	if !ok {
		// Neither a file nor a string: the PHP rule passes it.
		return nil
	}

	disk, err := tenancy.Disk(ctx)
	if err != nil {
		return err
	}

	exists, err := disk.Exists(ctx, value)
	if err != nil {
		return err
	}
	if !exists {
		return field.Fail("File not exist")
	}

	if r.PathPrefix != "" && !strings.HasPrefix(value, r.PathPrefix) {
		return &validation.Failure{
			Rule:    "file_or_string",
			Message: "Path must start with :pathPrefix",
			Replace: map[string]string{"pathPrefix": r.PathPrefix},
		}
	}

	return nil
}

// AdminUserAvatarUpload answers POST api/admin/users/{id}/avatar, the Go
// port of Admin\UserController@uploadAvatar: it stores the uploaded avatar
// of the route's user on the tenant's disk — or points the user's
// path_avatar at an existing file under the avatars/<id> prefix, the
// FileOrStringRule's string branch — and answers the UserFullResource's
// shape behind the PHP success envelope with the "Avatar uploaded" message.
// The PHP sendError branch — an empty path_avatar — answers the 422 the PHP
// sendError carries.
//
// The PHP request's authorize() checks the UserPolicy@update against the
// route user and its parent rules carry the id (required, exists:users);
// the handler resolves the route user first, answering the 422
// UserNotFoundException the PHP authorize() throws for a missing user, then
// runs the policy check (see port/packages/auth/deviations.md).
func AdminUserAvatarUpload(r *web.Request) *web.Response {
	current := models.CurrentUser(r)

	id, err := r.PathInt("id")
	if err != nil {
		return web.Fail(err)
	}

	repo := NewUserRepository()
	target, err := repo.Find(r, id)
	if err != nil {
		return web.Fail(err)
	}
	if target == nil {
		return web.Fail(NewUserNotFoundError(""))
	}

	allowed, err := UserCanUpdate(r, current, target)
	if err != nil {
		return web.Fail(err)
	}
	if !allowed {
		return unauthorized()
	}

	form := AdminUserAvatarUploadRequest{pathPrefix: avatarDirectory(id)}
	if err := r.ValidateInto(&form); err != nil {
		return web.Fail(err)
	}

	userService := NewUserService()
	updated, err := userService.UploadAvatar(r, target, form.Avatar)
	if err != nil {
		return web.Fail(err)
	}

	if updated.PathAvatar == nil || *updated.PathAvatar == "" {
		return compat.Error(http.StatusUnprocessableEntity, compat.T(r.Context(), "Avatar not uploaded", nil), nil)
	}

	fields, err := newUserFullResource(r, updated)
	if err != nil {
		return web.Fail(err)
	}

	return compat.OK(fields, compat.T(r.Context(), "Avatar uploaded", nil))
}

// --- DELETE api/admin/users/{id}/avatar --------------------------------------

// AdminUserAvatarDeleteRequest is the input UserAvatarDeleteRequest
// validates into, the Go counterpart of
// Ulams\Auth\Http\Requests\Admin\UserAvatarDeleteRequest: the request
// carries no body rules — its parent's id rules (required, exists:users)
// run against the route's user id, which the handler reads and resolves
// before the validation — and its authorize() checks the UserPolicy@update
// against the route user, which the handler runs.
type AdminUserAvatarDeleteRequest struct{}

// Rules validates the input the way UserAvatarDeleteRequest::rules does: no
// rules beyond the parent's id rules, the empty array the PHP request
// inherits.
func (f *AdminUserAvatarDeleteRequest) Rules() validation.Rules {
	return validation.For(f)
}

// AdminUserAvatarDelete answers DELETE api/admin/users/{id}/avatar, the Go
// port of Admin\UserController@deleteAvatar: it removes the route user's
// avatar file and clears path_avatar (UserService::DeleteAvatar) and
// answers the PHP success envelope with the "Avatar deleted" message. The
// service answers false when the user holds no avatar, the 422 "Avatar not
// deleted" the PHP sendError carries.
func AdminUserAvatarDelete(r *web.Request) *web.Response {
	current := models.CurrentUser(r)

	id, err := r.PathInt("id")
	if err != nil {
		return web.Fail(err)
	}

	repo := NewUserRepository()
	target, err := repo.Find(r, id)
	if err != nil {
		return web.Fail(err)
	}
	if target == nil {
		return web.Fail(NewUserNotFoundError(""))
	}

	allowed, err := UserCanUpdate(r, current, target)
	if err != nil {
		return web.Fail(err)
	}
	if !allowed {
		return unauthorized()
	}

	if _, err := r.Validate[AdminUserAvatarDeleteRequest](); err != nil {
		return web.Fail(err)
	}

	userService := NewUserService()
	success, err := userService.DeleteAvatar(r, target)
	if err != nil {
		return web.Fail(err)
	}

	if success {
		return compat.OK(nil, compat.T(r.Context(), "Avatar deleted", nil))
	}

	return compat.Error(http.StatusUnprocessableEntity, compat.T(r.Context(), "Avatar not deleted", nil), nil)
}

// avatarDirectory is the directory FileHelper::getFilePath stores the
// avatar under and the admin string avatar must carry: avatars/<user id>.
func avatarDirectory(userID int64) string {
	return "avatars/" + strconv.FormatInt(userID, 10)
}

// avatarFileName is the Go counterpart of the name
// FileHelper::getFilePath stores an uploaded avatar under:
// Str::slug(pathinfo(clientName, PATHINFO_FILENAME)) . '.' . extension.
// The PHP version appends the client-supplied extension; the Go port
// appends the extension detected from the file's content, the way the
// framework reads uploads (see port/packages/auth/deviations.md).
func avatarFileName(avatar *web.Upload) string {
	name := avatar.Name
	if extension := path.Ext(name); extension != "" {
		name = strings.TrimSuffix(name, extension)
	}

	return str.Slug(name) + "." + avatar.Extension()
}