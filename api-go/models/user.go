package models

import (
	"context"
	"strconv"
	"time"

	"go.laravel.com/auth"
)

type User struct {
	ID              int64      `json:"id"`
	Name            string     `json:"name"`
	Email           string     `json:"email"`
	// FirstName and LastName are the name columns the PHP users table
	// carries (Ulams\Core\Models\User); the bookmarks UserResource renders
	// them (task 100303). The migration
	// 0001_01_01_000006_add_name_columns_to_users_table adds them.
	FirstName       string     `json:"first_name"`
	LastName        string     `json:"last_name"`
	EmailVerifiedAt *time.Time `json:"email_verified_at"`
	Password        string     `json:"-"`
	RememberToken   *string    `json:"-"`
	CreatedAt       time.Time  `json:"created_at"`
	UpdatedAt       time.Time  `json:"updated_at"`
	// DeletedAt is the soft-delete column the PHP users table carries
	// (Ulams\Core\Models\User uses Eloquent's SoftDeletes trait); the
	// compat package's soft-delete helpers read and write it.
	DeletedAt *time.Time `json:"deleted_at,omitempty"`
}

var _ auth.Authenticatable = User{}

func (u User) AuthIdentifier() string {
	return strconv.FormatInt(u.ID, 10)
}

func (u User) AuthPassword() string {
	return u.Password
}

func (u User) AuthRememberToken() string {
	if u.RememberToken == nil {
		return ""
	}

	return *u.RememberToken
}

func CurrentUser(ctx context.Context) *User {
	return auth.User[User](ctx)
}
