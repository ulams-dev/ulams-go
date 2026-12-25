package auth

import (
	"context"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/compat"
	"app/contracts"
	"app/models"
)

// This file ports the auth package's profile interests and settings
// handlers (task 101319): ProfileAPIController@interests, @settings and
// @settingsUpdate (api/packages/auth/src/Http/Controllers/
// ProfileAPIController.php), with the two FormRequests' rules
// (UpdateInterests, UserSettingsUpdateRequest). Each handler is a
// func(r *web.Request) *web.Response the routes register (routes.go); the
// responses go through the compat envelopes with the PHP messages and
// status codes.
//
// The PHP FormRequests carry the policy checks in their authorize()
// methods (UserPolicy@updateInterests and @updateSettings against the
// signed-in user themselves); the Go port runs the same checks through the
// package's policy functions (UserCanUpdateInterests,
// UserCanUpdateSettings) before the validation step, answering the same
// 403 the PHP exception handler renders (unauthorized).
//
// The interests' exists:categories,id rule goes through
// contracts.Categories: the categories package is not ported, so the
// validation asks the contract which category ids exist and the tests fake
// it (see port/packages/auth/deviations.md).

// --- PUT api/profile/interests ------------------------------------------------

// UpdateInterests is the input UpdateInterests validates into, the Go
// counterpart of Ulams\Auth\Http\Requests\UpdateInterests: the interests
// (category ids) the request replaces the user's interests with. The PHP
// rules carry interests (required, array, min:1) and interests.* (integer,
// exists:categories,id); the Go port validates the list the same way — the
// list required with at least one item, every item an integer that
// contracts.Categories confirms — and the PHP request's authorize() checks
// the UserPolicy@updateInterests against the signed-in user themselves,
// which the handler runs before the validation step.
type UpdateInterests struct {
	Interests []int64 `json:"interests"`
}

// Rules validates the input the way UpdateInterests::rules does: the
// interests a required list of at least one category id, every id an
// integer the categories contract confirms (the PHP exists:categories,id
// rule, through contracts.Categories — see CategoryExists).
func (f *UpdateInterests) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Interests, rule.Required, rule.Min(1), rule.Each(rule.Integer, CategoryExists{})),
	)
}

// CategoryExists is the Go counterpart of the PHP exists:categories,id
// rule the UpdateInterests request carries for interests.*: the interest
// id must name a row of the tenant's categories table. The categories
// package is not ported, so the port asks contracts.Categories which ids
// exist and fails the rule for an id the map does not confirm — the PHP
// "The selected :attribute is invalid." message. A contract that cannot
// answer (no provider, a failed query) aborts the validation with its
// error instead of failing the rule: the PHP exists rule queries the table
// and a database failure there is a server error, not a 422.
type CategoryExists struct{}

// Validate answers the rule's outcome: the field's value must be a category
// id contracts.Categories confirms.
func (CategoryExists) Validate(ctx context.Context, field validation.Field) error {
	number, ok := field.Number()
	if !ok {
		return field.Fail("The selected :attribute is invalid.")
	}

	categories, err := contracts.Use[contracts.Categories](ctx)
	if err != nil {
		return err
	}

	exists, err := categories.Exists(ctx, []int64{int64(number)})
	if err != nil {
		return err
	}

	if !exists[int64(number)] {
		return field.Fail("The selected :attribute is invalid.")
	}

	return nil
}

// Interests answers PUT api/profile/interests, the Go port of
// ProfileAPIController@interests: it replaces the signed-in user's
// interests with the request's category ids (the repository's
// updateInterests, the pivot sync) and answers the refreshed user's
// UserFullResource shape behind the PHP success envelope with the
// "Updated user interests" message. The PHP refreshes the user model and
// the resource renders its interests through the categories package's
// CategoryResource; the port reloads the user with the interests relation
// and renders the interests through contracts.Categories (see
// port/packages/auth/deviations.md).
func Interests(r *web.Request) *web.Response {
	user := models.CurrentUser(r)

	// The PHP UpdateInterests::authorize() checks the
	// UserPolicy@updateInterests against the signed-in user themselves.
	allowed, err := UserCanUpdateInterests(r, user, &User{User: *user})
	if err != nil {
		return web.Fail(err)
	}
	if !allowed {
		return unauthorized()
	}

	form, err := r.Validate[UpdateInterests]()
	if err != nil {
		return web.Fail(err)
	}

	repo := NewUserRepository()
	if _, err := repo.UpdateInterests(r, &User{User: *user}, form.Interests); err != nil {
		return web.Fail(err)
	}

	// The PHP answers the refreshed user's UserFullResource; the port
	// reloads the user with the interests relation the same way the me
	// handler does.
	profile, err := repo.FindByIdWithRelations(r, user.ID, "interests")
	if err != nil {
		return web.Fail(err)
	}
	if profile == nil {
		// The PHP refresh answers the model and the resource renders it;
		// the port answers the 404 the missing row carries (see
		// port/packages/auth/deviations.md).
		return web.Fail(&db.NotFoundError{Table: "users"})
	}

	fields, err := newUserFullResource(r, *profile)
	if err != nil {
		return web.Fail(err)
	}

	return compat.OK(fields, compat.T(r.Context(), "Updated user interests", nil))
}

// --- GET api/profile/settings -------------------------------------------------

// Settings answers GET api/profile/settings, the Go port of
// ProfileAPIController@settings: the signed-in user's settings behind the
// PHP success envelope with the "User settings" message. The PHP answers
// the UserSettingCollection of the user's settings relation — the
// collection flattens the user's settings into one object of key → value
// pairs, every value read through the UserSettingValueCast; the port
// builds the same flat object (newUserSettingCollection). The PHP route
// carries no policy check.
func Settings(r *web.Request) *web.Response {
	user := models.CurrentUser(r)

	settings, err := model.Query[UserSetting]().
		WhereEq("user_id", user.ID).
		Get(r)
	if err != nil {
		return web.Fail(err)
	}

	return compat.OK(newUserSettingCollection(settings), compat.T(r.Context(), "User settings", nil))
}

// --- PUT api/profile/settings -------------------------------------------------

// UserSettingsUpdateRequest is the input UserSettingsUpdateRequest
// validates into, the Go counterpart of
// Ulams\Auth\Http\Requests\UserSettingsUpdateRequest: the settings body.
// The PHP request carries no rules (rules() returns an empty array — the
// PHP comment calls it pointless) and its authorize() checks the
// UserPolicy@updateSettings against the signed-in user themselves; the
// struct carries no fields, the handler runs the validation step the PHP
// FormRequest does and the policy check before it. The PHP
// getSettingsWithoutAdditionalFields drops the request's
// additional_field:* keys; the port filters them in the handler.
type UserSettingsUpdateRequest struct{}

// Rules validates the input the way UserSettingsUpdateRequest::rules does:
// no rules, the empty array the PHP request returns.
func (f *UserSettingsUpdateRequest) Rules() validation.Rules {
	return validation.For(f)
}

// SettingsUpdate answers PUT api/profile/settings, the Go port of
// ProfileAPIController@settingsUpdate: it writes the request's settings
// onto the signed-in user's rows (the repository's updateSettings — one
// row per key, created when absent and updated when present; the PHP
// settingsUpdate carries no removal of the settings the body does not
// name) and answers the user's settings behind the PHP success envelope
// with the "User interests" message — the PHP message the settingsUpdate
// branch carries, a copy of the interests message. The request's
// additional_field:* keys drop before the write, the PHP
// getSettingsWithoutAdditionalFields.
func SettingsUpdate(r *web.Request) *web.Response {
	user := models.CurrentUser(r)

	// The PHP UserSettingsUpdateRequest::authorize() checks the
	// UserPolicy@updateSettings against the signed-in user themselves.
	allowed, err := UserCanUpdateSettings(r, user, &User{User: *user})
	if err != nil {
		return web.Fail(err)
	}
	if !allowed {
		return unauthorized()
	}

	if _, err := r.Validate[UserSettingsUpdateRequest](); err != nil {
		return web.Fail(err)
	}

	body, err := r.Bind[map[string]any]()
	if err != nil {
		return web.Fail(err)
	}

	// The PHP getSettingsWithoutAdditionalFields: the keys the
	// model-fields additional fields carry drop from the settings write.
	settings := make(map[string]any, len(body))
	for key, value := range body {
		if strings.HasPrefix(key, "additional_field:") {
			continue
		}

		settings[key] = value
	}

	repo := NewUserRepository()
	updated, err := repo.UpdateSettings(r, &User{User: *user}, settings)
	if err != nil {
		return web.Fail(err)
	}

	return compat.OK(newUserSettingCollection(updated), compat.T(r.Context(), "User interests", nil))
}
