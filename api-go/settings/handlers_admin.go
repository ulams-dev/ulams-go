package settings

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"

	"go.laravel.com/db"
	"go.laravel.com/pagination"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/compat"
)

// This file ports the settings package's three admin read endpoints, the
// ones api/packages/settings/src/routes.php registers behind the auth:api
// middleware under the api/admin prefix:
//
//	GET api/admin/settings/groups    Admin\SettingsController@groups
//	GET api/admin/settings           Admin\SettingsController@index
//	GET api/admin/settings/{setting} Admin\SettingsController@show
//
// The policy checks ride on the routes as permissions middleware (see
// routes.go): the list policy allows settings_list OR
// settings_list_readonly (permissions.RequireAny), the view policy allows
// settings_read (permissions.Require). The envelopes are the compat
// envelopes: the index answers the pagination envelope (compat.Paginated)
// or, for per_page of zero or less, the plain envelope (compat.OK) the PHP
// sendResponseForResource answers for a Collection; the show and the groups
// answer compat.OK; a missing setting answers the sendError envelope the PHP
// controller builds for its 404.
//
// The write endpoints — store, update and destroy — are ported below (task
// 101208); they carry the policy create/update/delete checks as permissions
// middleware on the routes (see routes.go).

// SettingsList is the Go counterpart of SettingsListRequest
// (api/packages/settings/src/Http/Requests/Admin/SettingsListRequest.php):
// the request the admin settings list and the groups endpoint resolve. The
// PHP FormRequest carries no rules (rules() returns an empty array) and
// reads the group and key query parameters through $request->only and
// per_page through $request->input('per_page', 15); the struct carries those
// fields and the handler applies the PHP default. The authorize() policy
// check (the list policy) rides on the route as permissions middleware.
type SettingsList struct {
	Group   string `json:"group"`
	Key     string `json:"key"`
	PerPage *int   `json:"per_page"`
}

// Rules validates the input the way SettingsListRequest::rules does: no
// rules. The typed fields carry the types the binder enforces; a bad per_page
// value is dropped the way the PHP $request->input default drops it.
func (f *SettingsList) Rules() validation.Rules {
	return validation.For(f)
}

// SettingsRead is the Go counterpart of SettingsReadRequest
// (api/packages/settings/src/Http/Requests/Admin/SettingsReadRequest.php):
// the request the admin settings show resolves. The PHP FormRequest carries
// no rules and no input — its authorize() runs the view policy — so the
// struct carries no fields; the permission check rides on the route as
// permissions middleware.
type SettingsRead struct{}

// Rules validates the input the way SettingsReadRequest::rules does: no
// rules.
func (f *SettingsRead) Rules() validation.Rules {
	return validation.For(f)
}

// AdminIndex is the Go port of Admin\SettingsController::index: the admin
// settings list. The group and key query parameters filter the settings
// (SettingsService::searchAndPaginate), and per_page paginates the answer —
// the PHP $request->input('per_page', 15) default of 15 when the parameter
// is absent, and the full list when it is zero or less (the PHP service
// answers a Collection and sendResponseForResource answers the plain
// envelope without the meta key). The items carry the SettingResource
// fields, the computed data included.
func AdminIndex(r *web.Request) *web.Response {
	filters, err := r.Query[SettingsList]()
	if err != nil {
		return web.Fail(err)
	}

	// PHP reads per_page with $request->input('per_page', 15): an absent
	// parameter answers the default, a present one is used as it is — zero
	// or less answers the full list.
	perPage := compat.DefaultPerPage
	if filters.PerPage != nil {
		perPage = *filters.PerPage
	}

	result, err := SearchAndPaginate(r, map[string]string{
		"group": filters.Group,
		"key":   filters.Key,
	}, perPage)
	if err != nil {
		return web.Fail(err)
	}

	switch page := result.(type) {
	case []Setting:
		// per_page of zero or less: the PHP service answers a Collection
		// and sendResponseForResource answers the plain envelope.
		items := make([]settingResponse, 0, len(page))
		for _, setting := range page {
			response, err := newSettingResponse(r, setting)
			if err != nil {
				return web.Fail(err)
			}

			items = append(items, response)
		}

		return compat.OK(items, "Order search results")

	case *pagination.Paginator[Setting]:
		items := make([]settingResponse, 0, len(page.Items()))
		for _, setting := range page.Items() {
			response, err := newSettingResponse(r, setting)
			if err != nil {
				return web.Fail(err)
			}

			items = append(items, response)
		}

		// The paginator carries the Setting models; the answer carries the
		// SettingResource shapes. pagination.New keeps the page metadata
		// and the navigation links the service's paginator computed.
		return compat.Paginated(r, pagination.New(items, page.Total(), r.Page(perPage)), "Order search results")
	}

	return web.Fail(fmt.Errorf("settings.SearchAndPaginate answered %T", result))
}

// AdminShow is the Go port of Admin\SettingsController::show: one setting by
// its id, answered as the PHP SettingResource through the compat envelope
// ("Setting retrieved successfully"). The repository's find answers nil for
// a missing row — the PHP empty($setting) check — and the controller answers
// the sendError envelope with the 404. The PHP resource route carries no
// numeric constraint, so a non-numeric id reaches the find and answers the
// same 404; the port answers it for the unparseable parameter.
func AdminShow(r *web.Request) *web.Response {
	if _, err := r.Query[SettingsRead](); err != nil {
		return web.Fail(err)
	}

	id, err := r.PathInt("setting")
	if err != nil {
		return compat.Error(http.StatusNotFound, "Setting not found", nil)
	}

	setting, err := NewSettingsRepository().Find(r, id)
	if err != nil {
		return web.Fail(err)
	}
	if setting == nil {
		return compat.Error(http.StatusNotFound, "Setting not found", nil)
	}

	response, err := newSettingResponse(r, *setting)
	if err != nil {
		return web.Fail(err)
	}

	return compat.OK(response, "Setting retrieved successfully")
}

// AdminGroups is the Go port of Admin\SettingsController::groups: the
// distinct group values of the settings table (SettingsService::groups),
// answered through the compat envelope ("Settings groups retrieved
// successfully"). An empty table answers the empty array the PHP pluck
// serializes to, not a missing data key.
func AdminGroups(r *web.Request) *web.Response {
	groups, err := Groups(r)
	if err != nil {
		return web.Fail(err)
	}

	if groups == nil {
		groups = []string{}
	}

	return compat.OK(groups, "Settings groups retrieved successfully")
}

// SettingsCreate is the Go counterpart of SettingsCreateRequest
// (api/packages/settings/src/Http/Requests/Admin/SettingsCreateRequest.php):
// the input the admin store endpoint validates. key, group, type and value are
// required; public, enumerable and sort are optional. The type must be one of
// the nine SettingTypes. The ThemeSettings and DefaultLanguage hooks (theme.go)
// fold into Rules: they add rules to value when the group/key is a theme or
// the default language setting.
type SettingsCreate struct {
	Key        string                     `json:"key"`
	Group      string                     `json:"group"`
	Value      any                        `json:"value"`
	Type       SettingType                `json:"type"`
	Public     validation.Sometimes[bool] `json:"public"`
	Enumerable validation.Sometimes[bool] `json:"enumerable"`
	Sort       validation.Sometimes[int]  `json:"sort"`
}

// Rules validates the input the way SettingsCreateRequest::rules and
// withValidator do: key, group and type are required, type is one of the nine
// SettingTypes, and value is required and typed by type — numeric for number,
// boolean for boolean, an array for array, a string otherwise. The theme and
// language hooks add their rules to value for the theme group and
// global.language.
func (f *SettingsCreate) Rules() validation.Rules {
	rules := []validation.FieldRules{
		rule.Field(&f.Key, rule.Required, rule.String),
		rule.Field(&f.Group, rule.Required, rule.String),
		rule.Field(&f.Type, rule.Required, rule.In(SettingTypes...)),
		rule.Field(&f.Public, rule.Boolean),
		rule.Field(&f.Enumerable, rule.Boolean),
		rule.Field(&f.Sort, rule.Integer),
	}

	valueRules := []validation.Rule{rule.Required}
	valueRules = append(valueRules, valueRulesFor(f.Type)...)
	valueRules = append(valueRules, themeSettingsRules(f.Group, f.Key)...)
	valueRules = append(valueRules, defaultLanguageRules(f.Group, f.Key)...)
	rules = append(rules, rule.Field(&f.Value, valueRules...))

	return validation.For(f, rules...)
}

// SettingsUpdate is the Go counterpart of SettingsUpdateRequest
// (api/packages/settings/src/Http/Requests/Admin/SettingsUpdateRequest.php):
// the input the admin update endpoint validates. Every field is optional
// (the PHP rules are all "sometimes"); the fields the request sends are the
// ones written. The ThemeSettings and DefaultLanguage hooks fold into Rules
// and read the stored row's group and key when the request omits them.
type SettingsUpdate struct {
	Key        validation.Sometimes[string]      `json:"key"`
	Group      validation.Sometimes[string]      `json:"group"`
	Value      validation.Sometimes[any]         `json:"value"`
	Type       validation.Sometimes[SettingType] `json:"type"`
	Public     validation.Sometimes[bool]        `json:"public"`
	Enumerable validation.Sometimes[bool]        `json:"enumerable"`
	Sort       validation.Sometimes[int]         `json:"sort"`
}

// Rules validates the input the way SettingsUpdateRequest::rules and
// withValidator do. The value rules depend on the type the request sends (the
// stored row's type is not consulted — the PHP reads $input->type), and the
// theme and language hooks read the group and key of the request, else those
// of the stored row (SettingsUpdateRequest::withValidator).
func (f *SettingsUpdate) Rules(r *web.Request) (validation.Rules, error) {
	// The effective group and key: the request's, else the stored row's.
	group, key := f.Group.Value, f.Key.Value
	if !f.Group.Present || !f.Key.Present {
		if stored := storedSettingForUpdate(r); stored != nil {
			if !f.Group.Present {
				group = stored.Group
			}
			if !f.Key.Present {
				key = stored.Key
			}
		}
	}

	rules := []validation.FieldRules{
		rule.Field(&f.Key, rule.String),
		rule.Field(&f.Group, rule.String),
		rule.Field(&f.Type, rule.In(SettingTypes...)),
		rule.Field(&f.Public, rule.Boolean),
		rule.Field(&f.Enumerable, rule.Boolean),
		rule.Field(&f.Sort, rule.Integer),
	}

	valueRules := valueRulesFor(f.Type.Value)
	valueRules = append(valueRules, themeSettingsRules(group, key)...)
	valueRules = append(valueRules, defaultLanguageRules(group, key)...)
	rules = append(rules, rule.Field(&f.Value, valueRules...))

	return validation.For(f, rules...), nil
}

// SettingsDelete is the Go counterpart of SettingsDeleteRequest
// (api/packages/settings/src/Http/Requests/Admin/SettingsDeleteRequest.php):
// the input the admin destroy endpoint resolves. The PHP FormRequest carries no
// rules (rules() returns an empty array) and its authorize() runs the delete
// policy, which rides on the route as permissions middleware; the struct
// carries no fields.
type SettingsDelete struct{}

// Rules validates the input the way SettingsDeleteRequest::rules does: no
// rules.
func (f *SettingsDelete) Rules() validation.Rules {
	return validation.For(f)
}

// storedSettingForUpdate answers the setting the update route names, or nil
// when the parameter is unparseable or no row matches. The PHP
// SettingsUpdateRequest::withValidator reads the stored row the same way
// (Setting::query()->find($this->route('setting'))), answering null for a
// missing row.
func storedSettingForUpdate(r *web.Request) *Setting {
	id, err := r.PathInt("setting")
	if err != nil {
		return nil
	}

	stored, err := NewSettingsRepository().Find(r, id)
	if err != nil {
		return nil
	}

	return stored
}

// valueRulesFor is the Go counterpart of the SettingsCreateRequest/
// SettingsUpdateRequest withValidator type-dependent value rules: numeric for
// the number type, boolean for boolean, an array for array, and a string for
// every other type (the PHP !in_array check answers the string rule for an
// absent type too, the "" case).
func valueRulesFor(typ SettingType) []validation.Rule {
	switch typ {
	case SettingTypeNumber:
		return []validation.Rule{rule.Numeric}
	case SettingTypeBoolean:
		return []validation.Rule{rule.Boolean}
	case SettingTypeArray:
		return []validation.Rule{arrayRule{}}
	default:
		return []validation.Rule{rule.String}
	}
}

// settingValueString is the Go counterpart of the PHP model's (string) cast on
// the value column, applied after the array type's json_encode
// (SettingsCreateRequest::passedValidation). The value column is text, so the
// incoming value — a string, number, boolean or array — is stored as its text
// form: strings verbatim, booleans as "1"/"0" (the way PDO binds them), numbers
// by their shortest representation, and arrays and maps as JSON (the array
// type's json_encode).
func settingValueString(value any) (string, error) {
	switch v := value.(type) {
	case nil:
		return "", nil
	case string:
		return v, nil
	case bool:
		if v {
			return "1", nil
		}

		return "0", nil
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64), nil
	case float32:
		return strconv.FormatFloat(float64(v), 'f', -1, 32), nil
	case int:
		return strconv.FormatInt(int64(v), 10), nil
	case int64:
		return strconv.FormatInt(v, 10), nil
	case json.Number:
		return v.String(), nil
	default:
		encoded, err := json.Marshal(v)
		if err != nil {
			return "", err
		}

		return string(encoded), nil
	}
}

// Store is the Go port of Admin\SettingsController::store: it find-or-creates
// the setting the input names (SettingsRepository::findOrCreate) and answers
// the SettingResource of the created setting. The PHP sendResponse answers 200
// with "Setting saved successfully"; the port answers 201 per the task's JSON
// shape, matching the house example's create (see deviations.md).
func Store(r *web.Request) *web.Response {
	form, err := r.Validate[SettingsCreate]()
	if err != nil {
		return web.Fail(err)
	}

	value, err := settingValueString(form.Value)
	if err != nil {
		return web.Fail(err)
	}

	input := db.Values{
		"key":   form.Key,
		"group": form.Group,
		"type":  form.Type,
		"value": value,
	}
	if form.Public.Present {
		input["public"] = form.Public.Value
	}
	if form.Enumerable.Present {
		input["enumerable"] = form.Enumerable.Value
	}
	if form.Sort.Present {
		input["sort"] = form.Sort.Value
	}

	setting, err := NewSettingsRepository().FindOrCreate(r, input)
	if err != nil {
		return web.Fail(err)
	}

	response, err := newSettingResponse(r, setting)
	if err != nil {
		return web.Fail(err)
	}

	return compat.OK(response, "Setting saved successfully").WithStatus(compat.StatusCreated)
}

// Update is the Go port of Admin\SettingsController::update: it finds the
// setting, answers the sendError 404 when none matches, writes the input's
// present fields (SettingsRepository::update) and answers the SettingResource
// of the updated setting ("Setting updated successfully").
func Update(r *web.Request) *web.Response {
	form, err := r.Validate[SettingsUpdate]()
	if err != nil {
		return web.Fail(err)
	}

	id, err := r.PathInt("setting")
	if err != nil {
		return compat.Error(http.StatusNotFound, "Setting not found", nil)
	}

	repo := NewSettingsRepository()
	stored, err := repo.Find(r, id)
	if err != nil {
		return web.Fail(err)
	}
	if stored == nil {
		return compat.Error(http.StatusNotFound, "Setting not found", nil)
	}

	input := db.Values{}
	if form.Key.Present {
		input["key"] = form.Key.Value
	}
	if form.Group.Present {
		input["group"] = form.Group.Value
	}
	if form.Type.Present {
		input["type"] = form.Type.Value
	}
	if form.Public.Present {
		input["public"] = form.Public.Value
	}
	if form.Enumerable.Present {
		input["enumerable"] = form.Enumerable.Value
	}
	if form.Sort.Present {
		input["sort"] = form.Sort.Value
	}
	if form.Value.Present {
		value, err := settingValueString(form.Value.Value)
		if err != nil {
			return web.Fail(err)
		}

		input["value"] = value
	}

	setting, err := repo.Update(r, input, id)
	if err != nil {
		return web.Fail(err)
	}

	response, err := newSettingResponse(r, setting)
	if err != nil {
		return web.Fail(err)
	}

	return compat.OK(response, "Setting updated successfully")
}

// Destroy is the Go port of Admin\SettingsController::destroy: it finds the
// setting, answers the sendError 404 when none matches, deletes it
// (SettingsRepository::delete) and answers the sendSuccess body without a data
// key ("Setting deleted successfully").
func Destroy(r *web.Request) *web.Response {
	if _, err := r.Validate[SettingsDelete](); err != nil {
		return web.Fail(err)
	}

	id, err := r.PathInt("setting")
	if err != nil {
		return compat.Error(http.StatusNotFound, "Setting not found", nil)
	}

	repo := NewSettingsRepository()
	stored, err := repo.Find(r, id)
	if err != nil {
		return web.Fail(err)
	}
	if stored == nil {
		return compat.Error(http.StatusNotFound, "Setting not found", nil)
	}

	if _, err := repo.Delete(r, id); err != nil {
		return web.Fail(err)
	}

	return compat.OK(nil, "Setting deleted successfully")
}
