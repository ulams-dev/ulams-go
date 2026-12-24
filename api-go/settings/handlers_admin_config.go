package settings

import (
	"encoding/json"

	laravel "go.laravel.com"
	"go.laravel.com/event"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/compat"
	"app/models"
)

// This file ports the settings package's two admin config endpoints, the
// ones api/packages/settings/src/routes.php registers in the api/admin
// group behind the auth:api middleware:
//
//	GET  api/admin/config  Admin\ConfigController@list
//	POST api/admin/config  Admin\ConfigController@update
//
// The list answers the registered config keys with their current values
// (the PHP sendResponse(AdministrableConfig::getConfig()), the envelope
// without a message); the update stores the submitted values
// (AdministrableConfig::setConfig + storeConfig), dispatches the
// SettingPackageConfigUpdated event and answers the config after the
// change.
//
// The handlers are named AdminConfigList and AdminConfigUpdate: the
// package's admin handlers carry the Admin prefix (AdminGroups, AdminIndex,
// AdminShow) and Update is taken by the settings update handler of task
// 101208.

// ConfigUpdate is the input ConfigUpdateRequest validates into, the Go
// counterpart of the PHP FormRequest: the config list the admin sends,
// each entry a key and a value.
type ConfigUpdate struct {
	Config []ConfigEntry `json:"config"`
}

// Rules validates the input, the PHP ConfigUpdateRequest::rules: the
// config list is required (Laravel's required rule fails an empty array,
// so an empty list fails here too). The config.*.key and config.*.value
// rules ride on ConfigEntry's Rules method, the way the framework validates
// a slice of structs.
func (f *ConfigUpdate) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Config, rule.Required),
	)
}

// ConfigEntry is one entry of the config list the admin update sends, the
// PHP config.* item.
type ConfigEntry struct {
	Key   string `json:"key"`
	Value any    `json:"value"`
}

// Rules validates one entry, the PHP config.*.key and config.*.value
// rules: the key is required text, the value must be present (the PHP
// present rule — the key must be in the input). The PHP nullable rule
// needs no counterpart: the framework's rules skip a null value, and the
// value carries no type rule.
func (e *ConfigEntry) Rules() validation.Rules {
	return validation.For(e,
		rule.Field(&e.Key, rule.Required, rule.String),
		rule.Field(&e.Value, rule.Present),
	)
}

// AdminConfigList is the Go port of Admin\ConfigController@list: the
// registered config keys with their current values. The PHP controller
// answers sendResponse(AdministrableConfig::getConfig()) — the envelope
// without a message — so the port answers the same envelope with an empty
// message. The service resolves through laravel.ServicesOf, the Go
// counterpart of the PHP AdministrableConfig facade.
//
// PHP's getConfig answers undot([]) = [] for no registered keys, and
// json_encode([]) answers [], so the empty case answers a JSON array the
// way the public config endpoint does (deviation 30).
func AdminConfigList(r *web.Request) *web.Response {
	service := laravel.ServicesOf[*AdministrableConfigService](r)

	config, err := service.GetConfig(r, "")
	if err != nil {
		return web.Fail(err)
	}

	if len(config) == 0 {
		return compat.OK(json.RawMessage("[]"), "")
	}

	return compat.OK(config, "")
}

// AdminConfigUpdate is the Go port of Admin\ConfigController@update: it
// stores the submitted config values (AdministrableConfig::setConfig +
// storeConfig), dispatches the SettingPackageConfigUpdated event carrying
// the authenticated user and the config after the change, and answers the
// config after the change (the PHP sendResponse(AdministrableConfig::
// getConfig()), the envelope without a message).
//
// The PHP event is dispatched synchronously and has no listener anywhere
// in api/, so the port dispatches it in-process (notes section 7); the Go
// test asserts the dispatch through eventtest. See
// port/packages/settings/deviations.md.
func AdminConfigUpdate(r *web.Request) *web.Response {
	form, err := r.Validate[ConfigUpdate]()
	if err != nil {
		return web.Fail(err)
	}

	service := laravel.ServicesOf[*AdministrableConfigService](r)

	// The list form the PHP setConfig accepts: [{"key": ..., "value": ...}].
	values := make([]any, len(form.Config))
	for i, entry := range form.Config {
		values[i] = map[string]any{"key": entry.Key, "value": entry.Value}
	}

	if err := service.SetConfig(r, values); err != nil {
		return web.Fail(err)
	}

	if err := service.StoreConfig(r); err != nil {
		return web.Fail(err)
	}

	config, err := service.GetConfig(r, "")
	if err != nil {
		return web.Fail(err)
	}

	if err := event.Dispatch(r, SettingPackageConfigUpdated{
		User:   *models.CurrentUser(r),
		Config: config,
	}); err != nil {
		return web.Fail(err)
	}

	if len(config) == 0 {
		return compat.OK(json.RawMessage("[]"), "")
	}

	return compat.OK(config, "")
}