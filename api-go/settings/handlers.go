package settings

import (
	"context"
	"encoding/json"

	laravel "go.laravel.com"
	"go.laravel.com/web"

	"app/compat"
)

// This file ports the settings package's three public endpoints, the ones
// api/packages/settings/src/routes.php registers without the auth:api
// middleware:
//
//	GET api/settings                SettingsController@index
//	GET api/settings/{group}/{key}  SettingsController@show
//	GET api/config                  ConfigController@list
//
// None of them carries authentication or a permission check: the routes
// register without passport.Auth and permissions.Require, and the
// SettingsAnonymousTest PHPUnit test confirms anonymous access. The tenant
// is already resolved by the global Identify middleware when they run.
//
// The envelopes are the compat envelopes (compat.OK), the PHP
// UlamsBaseController::sendResponse shape. The settings list answers the
// SettingsCollection nested-map shape (data[group][key] = data), not the
// pagination envelope. See port/packages/settings/deviations.md.

// settingResponse is the Go counterpart of the PHP SettingResource
// (api/packages/settings/src/Http/Resources/SettingResource.php): the
// setting's columns plus the computed data field the PHP model appends
// through $appends. The framework has no resource layer, so the handler
// builds this struct and answers it through compat.OK; the json tags carry
// the resource's field names.
type settingResponse struct {
	ID         int64       `json:"id"`
	Key        string      `json:"key"`
	Group      string      `json:"group"`
	Value      string      `json:"value"`
	Public     bool        `json:"public"`
	Enumerable bool        `json:"enumerable"`
	Sort       int         `json:"sort"`
	Type       SettingType `json:"type"`
	Data       any         `json:"data"`
}

// newSettingResponse builds the SettingResource shape for one setting: the
// columns plus the computed data field. The data field is the PHP model's
// getDataAttribute accessor, ported as the Setting.Data method (task
// 101201) — it is not a column or an accessor on the Go model.
func newSettingResponse(ctx context.Context, setting Setting) (settingResponse, error) {
	data, err := setting.Data(ctx)
	if err != nil {
		return settingResponse{}, err
	}

	return settingResponse{
		ID:         setting.ID,
		Key:        setting.Key,
		Group:      setting.Group,
		Value:      setting.Value,
		Public:     setting.Public,
		Enumerable: setting.Enumerable,
		Sort:       setting.Sort,
		Type:       setting.Type,
		Data:       data,
	}, nil
}

// Index is the Go port of SettingsController::index: the public settings
// list. It answers the SettingsCollection nested-map shape —
// data[group][key] = the setting's computed data — through the compat
// envelope, the PHP sendResponse(new SettingsCollection($settings), "index
// success"). Only the public and enumerable settings, ordered by the sort
// column, appear (SettingsService::publicList).
//
// PHP's empty array serializes to [], so an empty list answers data [] the
// way json_encode([]) does; a non-empty list answers the nested object.
func Index(r *web.Request) *web.Response {
	settings, err := PublicList(r)
	if err != nil {
		return web.Fail(err)
	}

	if len(settings) == 0 {
		return compat.OK(json.RawMessage("[]"), "index success")
	}

	nested := make(map[string]map[string]any, len(settings))
	for _, setting := range settings {
		data, err := setting.Data(r)
		if err != nil {
			return web.Fail(err)
		}

		group, ok := nested[setting.Group]
		if !ok {
			group = make(map[string]any)
			nested[setting.Group] = group
		}
		group[setting.Key] = data
	}

	return compat.OK(nested, "index success")
}

// Show is the Go port of SettingsController::show: one setting by its group
// and key, answered as the PHP SettingResource through the compat envelope
// ("show success"). The PHP find($group, $key, true) adds the public-flag
// condition, so a setting that is missing or not public answers the 404 the
// PHP firstOrFail throws — web.Fail renders the *db.NotFoundError Find
// answers.
func Show(r *web.Request) *web.Response {
	public := true
	setting, err := Find(r, r.PathValue("group"), r.PathValue("key"), &public)
	if err != nil {
		return web.Fail(err)
	}

	response, err := newSettingResponse(r, setting)
	if err != nil {
		return web.Fail(err)
	}

	return compat.OK(response, "show success")
}

// ConfigList is the Go port of ConfigController::list: the public config
// keys with their values. The PHP controller answers
// sendResponse(AdministrableConfig::getPublicConfig()) — the envelope
// without a message — so the port answers the same envelope with an empty
// message. The service resolves through laravel.ServicesOf, the Go
// counterpart of the PHP AdministrableConfig facade: the package registers
// it as an application service in Package.Register.
func ConfigList(r *web.Request) *web.Response {
	service := laravel.ServicesOf[*AdministrableConfigService](r)

	public, err := service.GetPublicConfig(r)
	if err != nil {
		return web.Fail(err)
	}

	if len(public) == 0 {
		return compat.OK(json.RawMessage("[]"), "")
	}

	return compat.OK(public, "")
}