package settings

import "app/models"

// SettingPackageConfigUpdated is the Go port of
// Ulams\Settings\Events\SettingPackageConfigUpdated: the event the admin
// config controller dispatches after it stores a config change, carrying the
// user who made it and the config after the change.
//
// The PHP event is dispatched synchronously in Admin\ConfigController@update
// and has no listener anywhere in api/, so the port classifies it in-process
// (notes section 7): nothing about it must survive a restart. The dispatch
// itself lands with the controller in task 101209; this file carries the
// event type. See port/packages/settings/deviations.md.
type SettingPackageConfigUpdated struct {
	// User is the authenticated user who changed the config, the PHP
	// Authenticatable $user.
	User models.User

	// Config is the administrable config after the change, the PHP
	// AdministrableConfig::getConfig() answer the controller passes.
	Config map[string]any
}