package settings

import (
	"context"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/core"
)

// SettingsRepository is the Go port of
// Ulams\Settings\Repositories\SettingsRepository
// (api/packages/settings/src/Repositories/SettingsRepository.php): the
// repository the admin settings controller uses for its find, update,
// delete and findOrCreate calls (Admin/SettingsController.php). It embeds
// the core BaseRepository over the Setting model — Find, Update and Delete
// come from the base, the way the PHP repository inherits them from
// Ulams\Core\Repositories\BaseRepository — and adds FindOrCreate. The
// searchable fields are key and group, the PHP $fieldSearchable.
//
// The PHP split between the service and the repository exists only because
// the container binds SettingsRepositoryContract; the Go port keeps the
// split anyway so the admin handlers reach the same methods the PHP
// controller calls, and the service keeps querying directly the way the PHP
// service does. See port/packages/settings/deviations.md.
type SettingsRepository struct {
	core.BaseRepository[Setting]
}

// NewSettingsRepository builds the repository with the key and group
// searchable fields, the Go counterpart of the PHP $fieldSearchable.
func NewSettingsRepository() *SettingsRepository {
	return &SettingsRepository{
		BaseRepository: core.BaseRepository[Setting]{
			FieldsSearchable: []string{"key", "group"},
		},
	}
}

// FindOrCreate is the Go port of SettingsRepository::findOrCreate: it
// answers the setting with the input's key and group, creating it with the
// input's attributes when no row matches (firstOrCreate). The admin store
// endpoint (POST api/admin/settings) calls it with the request's input.
func (r *SettingsRepository) FindOrCreate(ctx context.Context, input db.Values) (Setting, error) {
	setting, _, err := model.FirstOrCreate[Setting](ctx,
		db.Values{"key": input["key"], "group": input["group"]},
		input,
	)

	return setting, err
}