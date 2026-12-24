package settings

import (
	"context"

	"go.laravel.com/model"

	"app/contracts"
)

// settingsService is the package's implementation of the contracts.Settings
// interface: the tenancy demo seeder (ulams:tenant:seed-demo, task 101114)
// calls it through the contract to check and write the public settings the
// front reads. The package registers it in Package.Register with
// contracts.Provide[contracts.Settings].
type settingsService struct{}

// Has reports whether the tenant database holds the setting with the given
// group and key, the PHP Setting::query()->where([...])->exists().
func (settingsService) Has(ctx context.Context, group, key string) (bool, error) {
	return model.Query[Setting]().
		WhereEq("group", group).
		WhereEq("key", key).
		Exists(ctx)
}

// Put upserts the public, enumerable setting with the PHP
// SettingsService::put defaults: type text, public true, enumerable true
// and sort 0. It delegates to the package's Put, which leaves the sort
// column alone — a created row takes the column default 0 and an updated
// row keeps its sort, the way the PHP updateOrCreate does. See
// port/packages/settings/deviations.md.
func (settingsService) Put(ctx context.Context, group, key, value string) error {
	_, err := Put(ctx, group, key, value, SettingTypeText, true)

	return err
}

// administrableConfigProvider adapts the package's
// AdministrableConfigService to the contracts.AdministrableConfig
// interface: the Go counterpart of the PHP AdministrableConfig facade the
// other ported packages call. The package registers it in
// Package.Register with contracts.Provide[contracts.AdministrableConfig];
// the auth package's settings provider (task 101309) registers its
// admin-editable config keys through it, and the auth config reads them
// back. The adapter carries only the two operations the contract names;
// the service's remaining methods (Set, StoreConfig, SetConfig, ...) stay
// package-internal, called by the settings package's own handlers.
type administrableConfigProvider struct {
	service *AdministrableConfigService
}

// RegisterConfig registers one administrable config key on the service,
// the PHP registerConfig.
func (p administrableConfigProvider) RegisterConfig(key string, rules []string, public, readonly bool) {
	p.service.RegisterConfig(key, rules, public, readonly)
}

// GetConfig answers the registered config entry for the key on the
// service, the PHP getConfig.
func (p administrableConfigProvider) GetConfig(ctx context.Context, key string) (map[string]any, error) {
	return p.service.GetConfig(ctx, key)
}

// compile-time proof the adapter satisfies the contract.
var _ contracts.AdministrableConfig = administrableConfigProvider{}