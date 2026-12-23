package settings

import (
	"context"

	"go.laravel.com/model"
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