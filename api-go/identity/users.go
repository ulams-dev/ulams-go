package identity

import (
	"context"
	"errors"
	"reflect"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/auth"
	"app/compat"
)

// This file ports Ulams\Identity\Support\Users
// (api/packages/identity/src/Support/Users.php): the user model the
// application authenticates with. Tokens can only be issued for that class,
// so every lookup goes through it. The PHP class carries static methods;
// the Go port carries package-level functions named after them.

// UserModel is the Go port of Users::model: the user model the application
// authenticates with, as a name. PHP reads
// config('auth.providers.users.model', Ulams\Auth\Models\User::class) and
// resolves the class string at runtime; the Go application has no config
// files and the user model is fixed at compile time — the auth package's
// User — so UserModel answers the name of that Go type. See
// port/packages/identity/deviations.md.
func UserModel() string {
	return reflect.TypeOf(auth.User{}).String()
}

// WithTrashedUsers is the Go port of Users::withTrashed: a query over the
// user model that includes the soft-deleted rows, the way Eloquent's
// withTrashed() does.
func WithTrashedUsers(ctx context.Context) *model.Builder[auth.User] {
	return model.Query[auth.User]().Scope(compat.WithTrashed[auth.User]())
}

// FindUser is the Go port of Users::find: the user with the given id, or
// nil when no row matches — the PHP null. Soft-deleted users are excluded,
// the PHP SoftDeletes global scope; use WithTrashedUsers to include them.
func FindUser(ctx context.Context, id int64) (*auth.User, error) {
	user, err := model.Query[auth.User]().
		Scope(compat.NotDeleted[auth.User]()).
		Find(ctx, id)
	if err != nil {
		var notFound *db.NotFoundError
		if errors.As(err, &notFound) {
			return nil, nil
		}

		return nil, err
	}

	return &user, nil
}
