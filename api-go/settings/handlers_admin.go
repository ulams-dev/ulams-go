package settings

import (
	"fmt"
	"net/http"

	"go.laravel.com/pagination"
	"go.laravel.com/validation"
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
// The write endpoints (store, update, destroy) belong to task 101208.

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