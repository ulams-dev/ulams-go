package auth

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"

	"go.laravel.com/db"
	"go.laravel.com/event"
	"go.laravel.com/hash"
	"go.laravel.com/model"
	"go.laravel.com/pagination"

	"app/compat"
	"app/core"
)

// This file ports Ulams\Auth\Repositories\UserRepository
// (api/packages/auth/src/Repositories/UserRepository.php), the repository
// the user service and the user list handlers use. It embeds the core
// BaseRepository over the auth User — Find, Update, Patch and the rest come
// from the base, the way the PHP repository inherits them from
// Ulams\Core\Repositories\BaseRepository — and adds the auth-specific
// lookups, the settings and interests helpers and the password update.
// Every function takes context.Context first, so the tenant's database
// flows through. See port/packages/auth/deviations.md.

// UserRepository is the Go port of Ulams\Auth\Repositories\UserRepository.
// The PHP repository's model() resolves the auth User through the container;
// the Go port is generic over the auth User type. The PHP $fieldSearchable
// is empty; the Go base type carries the same empty list.
type UserRepository struct {
	core.BaseRepository[User]
}

// NewUserRepository builds the repository.
func NewUserRepository() *UserRepository {
	return &UserRepository{
		BaseRepository: core.BaseRepository[User]{
			FieldsSearchable: []string{},
		},
	}
}

// FindByEmail is the Go port of UserRepository::findByEmail: the user with
// the email, or nil when none matches. The PHP model soft-deletes, so the
// query carries the NotDeleted scope the way Eloquent's SoftDeletes trait
// does.
func (r *UserRepository) FindByEmail(ctx context.Context, email string) (*User, error) {
	user, err := model.Query[User]().
		Scope(compat.NotDeleted[User]()).
		WhereEq("email", email).
		First(ctx)
	if err != nil {
		var notFound *db.NotFoundError
		if errors.As(err, &notFound) {
			return nil, nil
		}

		return nil, err
	}

	return &user, nil
}

// FindByEmailOrFail is the Go port of UserRepository::findByEmailOrFail: the
// user with the email, or the framework's *db.NotFoundError when none
// matches — the PHP firstOrFail throws.
func (r *UserRepository) FindByEmailOrFail(ctx context.Context, email string) (*User, error) {
	user, err := model.Query[User]().
		Scope(compat.NotDeleted[User]()).
		WhereEq("email", email).
		First(ctx)
	if err != nil {
		return nil, err
	}

	return &user, nil
}

// FindOrCreate is the Go port of UserRepository::findOrCreate: the user with
// the id, or a fresh empty user when the id is absent, zero or unknown —
// the PHP find($id) ?? new $this->model(). The caller fills the empty user
// and stores it (the PHP UserService does the same).
func (r *UserRepository) FindOrCreate(ctx context.Context, id *int64) (*User, error) {
	if id != nil && *id != 0 {
		user, err := r.Find(ctx, *id)
		if err != nil {
			return nil, err
		}

		if user != nil {
			return user, nil
		}
	}

	empty := r.MakeModel()

	return &empty, nil
}

// Search is the Go port of UserRepository::search: the users whose first
// name, last name or email contains the query, one page of them. The PHP
// version reads the page from the request and the per-page count from
// config('app.paginate_count'); the Go port takes the page from the caller,
// the handler reading it with r.Page (see
// port/packages/auth/deviations.md). An empty query lists every user.
func (r *UserRepository) Search(ctx context.Context, query string, page pagination.Page) (*pagination.Paginator[User], error) {
	q := model.Query[User]().Scope(compat.NotDeleted[User]())

	if query != "" {
		pattern := "%" + query + "%"
		q = q.WhereGroup(func(g *model.Builder[User]) *model.Builder[User] {
			return g.WhereLike("first_name", pattern, false).
				OrWhereLike("last_name", pattern, false).
				OrWhereLike("email", pattern, false)
		})
	}

	return q.Paginate(ctx, page)
}

// PatchSettingsUsingDto is the Go port of
// UserRepository::patchSettingsUsingDto: it merges the DTO's settings into
// the user's existing ones, keeping the settings the DTO does not name.
func (r *UserRepository) PatchSettingsUsingDto(ctx context.Context, user *User, dto UserUpdateSettingsDto) ([]UserSetting, error) {
	return r.UpdateSettings(ctx, user, dto.Settings)
}

// PutSettingsUsingDto is the Go port of
// UserRepository::putSettingsUsingDto: it replaces the user's settings with
// the DTO's, deleting the settings the DTO does not name.
func (r *UserRepository) PutSettingsUsingDto(ctx context.Context, user *User, dto UserUpdateSettingsDto) ([]UserSetting, error) {
	return r.SetSettings(ctx, user, dto.Settings)
}

// SetSettings is the Go port of UserRepository::setSettings: it deletes the
// user's settings the map does not name and writes the map's settings, the
// PHP removeSettingsNotInArray followed by updateSettings.
func (r *UserRepository) SetSettings(ctx context.Context, user *User, settings map[string]any) ([]UserSetting, error) {
	existing, err := model.Query[UserSetting]().
		WhereEq("user_id", user.ID).
		Get(ctx)
	if err != nil {
		return nil, err
	}

	for _, setting := range existing {
		if _, ok := settings[setting.Key]; ok {
			continue
		}

		if _, err := model.Query[UserSetting]().
			WhereEq("user_id", user.ID).
			WhereEq("key", setting.Key).
			Delete(ctx); err != nil {
			return nil, err
		}
	}

	return r.UpdateSettings(ctx, user, settings)
}

// UpdateSettings is the Go port of UserRepository::updateSettings: it
// writes one user_settings row per entry of the map — the row with the key
// is created when it does not exist and its value written when it does —
// and answers the user's settings. The PHP version checks the model uses
// the UserHasSettings trait and throws when it does not; the Go auth User
// carries the Settings relation by type, so the check is a compile-time
// guarantee (see port/packages/auth/deviations.md).
//
// The write goes through the query builder on both key columns rather than
// model.UpdateOrCreate: the UserSetting model's key is the user_id column
// alone (the composite primary key, deviation 5), so an update by the key
// would reach every setting of the user; the find-then-write on
// (user_id, key) addresses the one row the PHP updateOrCreate addresses.
func (r *UserRepository) UpdateSettings(ctx context.Context, user *User, settings map[string]any) ([]UserSetting, error) {
	for key, value := range settings {
		_, err := model.Query[UserSetting]().
			WhereEq("user_id", user.ID).
			WhereEq("key", key).
			First(ctx)
		if err != nil {
			var notFound *db.NotFoundError
			if !errors.As(err, &notFound) {
				return nil, err
			}

			if err := model.Create(ctx, &UserSetting{ID: user.ID, Key: key, Value: settingValue(value)}); err != nil {
				return nil, err
			}

			continue
		}

		if _, err := model.Query[UserSetting]().
			WhereEq("user_id", user.ID).
			WhereEq("key", key).
			Update(ctx, db.Values{"value": settingValue(value)}); err != nil {
			return nil, err
		}
	}

	return model.Query[UserSetting]().
		WhereEq("user_id", user.ID).
		Get(ctx)
}

// settingValue answers the value a settings write stores: the user_settings
// value column is text, so the PHP's mixed value becomes its stored string —
// a string as it is, a boolean as "1"/"0" (the forms UserSettingValue reads
// back), a number formatted without a trailing zero, and anything else
// JSON-encoded (see port/packages/auth/deviations.md).
func settingValue(value any) *string {
	switch typed := value.(type) {
	case nil:
		return nil
	case string:
		return &typed
	case bool:
		stored := "0"
		if typed {
			stored = "1"
		}

		return &stored
	case float64:
		stored := strconv.FormatFloat(typed, 'f', -1, 64)

		return &stored
	case float32:
		stored := strconv.FormatFloat(float64(typed), 'f', -1, 32)

		return &stored
	case int:
		stored := strconv.Itoa(typed)

		return &stored
	case int64:
		stored := strconv.FormatInt(typed, 10)

		return &stored
	default:
		encoded, err := json.Marshal(typed)
		if err != nil {
			return nil
		}

		stored := string(encoded)

		return &stored
	}
}

// AddInterestById is the Go port of UserRepository::addInterestById: it
// links the interest to the user without detaching the others
// (syncWithoutDetaching) and answers the user's interests.
func (r *UserRepository) AddInterestById(ctx context.Context, user *User, interestID int64) ([]CategoryInterest, error) {
	if _, err := model.AttachMissingTo(ctx, user, "interests", interestID); err != nil {
		return nil, err
	}

	return r.interests(ctx, user)
}

// RemoveInterestById is the Go port of UserRepository::removeInterestById:
// it unlinks the interest from the user (detach) and answers the user's
// remaining interests.
func (r *UserRepository) RemoveInterestById(ctx context.Context, user *User, interestID int64) ([]CategoryInterest, error) {
	if _, err := model.DetachFrom(ctx, user, "interests", interestID); err != nil {
		return nil, err
	}

	return r.interests(ctx, user)
}

// UpdateInterestsUsingDto is the Go port of
// UserRepository::updateInterestsUsingDto: it syncs the user's interests to
// the DTO's list.
func (r *UserRepository) UpdateInterestsUsingDto(ctx context.Context, user *User, dto UserUpdateInterestsDto) ([]CategoryInterest, error) {
	return r.UpdateInterests(ctx, user, dto.Interests)
}

// UpdateInterests is the Go port of UserRepository::updateInterests: it
// syncs the user's interests to the list — attaching the new ones and
// detaching the ones the list does not carry — and answers the user's
// interests. An empty list detaches every interest.
func (r *UserRepository) UpdateInterests(ctx context.Context, user *User, interests []int64) ([]CategoryInterest, error) {
	if _, err := model.Sync(ctx, user, "interests", interests); err != nil {
		return nil, err
	}

	return r.interests(ctx, user)
}

// interests answers the user's interests, the PHP $user->interests the
// repository methods answer after their pivot writes: the framework has no
// lazy loading, so the port reads the relation back.
func (r *UserRepository) interests(ctx context.Context, user *User) ([]CategoryInterest, error) {
	return model.Related[CategoryInterest](user, "interests").Get(ctx)
}

// UpdatePassword is the Go port of UserRepository::updatePassword: it hashes
// the new password, writes it onto the user's row and dispatches the
// PasswordChanged event, answering true. The PHP version checks the
// repository update's truthy answer — the PHP BaseRepository::update always
// answers the model (findOrFail throws when the row is missing), so the
// event fires whenever the write succeeds; the Go port fires it after a
// successful write the same way. The PasswordChanged event type lives in
// events.go (see port/packages/auth/deviations.md).
func (r *UserRepository) UpdatePassword(ctx context.Context, user *User, newPassword string) (bool, error) {
	hashed, err := hash.Make(ctx, newPassword)
	if err != nil {
		return false, err
	}

	if _, err := r.Update(ctx, map[string]any{"password": hashed}, user.ID); err != nil {
		return false, err
	}

	event.Dispatch(ctx, PasswordChanged{User: user.User})

	return true, nil
}

// FindByIdWithRelations is the Go port of UserRepository::findByIdWithRelations:
// the user with the id and the named relations loaded, or nil when no user
// matches. The PHP model soft-deletes, so the query carries the NotDeleted
// scope.
func (r *UserRepository) FindByIdWithRelations(ctx context.Context, id int64, relations ...string) (*User, error) {
	q := model.Query[User]().
		Scope(compat.NotDeleted[User]()).
		WhereEq("id", id)

	if len(relations) > 0 {
		q = q.With(relations...)
	}

	user, err := q.First(ctx)
	if err != nil {
		var notFound *db.NotFoundError
		if errors.As(err, &notFound) {
			return nil, nil
		}

		return nil, err
	}

	return &user, nil
}