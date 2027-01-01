package models

import (
	"context"
	"strconv"
	"time"

	"go.laravel.com/auth"
	"go.laravel.com/db"
	"go.laravel.com/mail"

	"app/tenancy"
)

// User is the app-level user model, the Go port of Ulams\Core\Models\User
// (api/packages/core/src/Models/User.php). The columns follow the PHP
// schema's naming exactly; nullable columns are pointers. The PHP
// accessors have no framework counterpart, so they are methods below —
// their JSON exposure is the consuming resources' job (the auth package's
// UserResource, not yet ported); see port/packages/core/deviations.md.
type User struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	// Email is nullable in the PHP users table
	// (string('email', 120)->nullable()): users created through a social
	// login may hold no email. The migration
	// 0001_01_01_000007_add_ulams_user_columns aligns the column's
	// nullability and length with the PHP schema.
	Email     *string `json:"email"`
	FirstName string  `json:"first_name"`
	LastName  string  `json:"last_name"`
	// Phone and the columns below complete the PHP users table
	// (Ulams\Core\Models\User); the migration
	// 0001_01_01_000007_add_ulams_user_columns adds them.
	Phone *string `json:"phone"`
	// IsActive carries the PHP column default through db:",default": an
	// insert that leaves it out gets the database default (true), the way
	// the PHP users table's boolean default(true) applies.
	IsActive           bool       `json:"is_active" db:",default"`
	Password           string     `json:"-"`
	RememberToken      *string    `json:"-"`
	PasswordResetToken *string    `json:"-"`
	EmailVerifiedAt    *time.Time `json:"email_verified_at"`
	PathAvatar         *string    `json:"path_avatar"`
	// DeleteUserToken carries the delete_user_token column the auth
	// package's migration 2023_07_05_113318 adds: the encrypted deletion
	// token UserService::initProfileDeletion stores and
	// confirmDeletionProfile verifies. The auth user service reads and
	// writes it, so the model maps it (task 101303).
	DeleteUserToken *string   `json:"-"`
	Gender          *int64    `json:"gender"`
	Age             *int64    `json:"age"`
	Country         *string   `json:"country"`
	City            *string   `json:"city"`
	Street          *string   `json:"street"`
	Postcode        *string   `json:"postcode"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
	// DeletedAt is the soft-delete column the PHP users table carries
	// (Ulams\Core\Models\User uses Eloquent's SoftDeletes trait); the
	// compat package's soft-delete helpers read and write it.
	DeletedAt *time.Time `json:"deleted_at,omitempty"`
	// CurrentTimezone carries the PHP column default through db:",default"
	// the way IsActive carries is_active's: an insert that leaves it out
	// gets the database default ('UTC').
	CurrentTimezone *string `json:"current_timezone" db:",default"`
	// OnboardingCompleted has no PHP migration anywhere in the repository
	// but the auth package reads and writes it; the guarded migration
	// 0001_01_01_000007_add_ulams_user_columns adds it. See
	// port/packages/core/deviations.md.
	OnboardingCompleted bool `json:"onboarding_completed"`

	// AccessToDirectories carries the access_to_directories column the
	// files package's migration 2022_04_05_120000 adds: the JSON array of
	// directory paths the user may access (for example ["avatars/1",
	// "course/5"]). The PHP FileService reads it with json_decode and
	// writes it back with json_encode; the Go files service reads and
	// writes it through this field. No endpoint returns it, so it carries
	// json:"-" (task 101701).
	AccessToDirectories *db.JSON[[]string] `json:"-"`

	// Roles carries the roles the user holds through the model_has_roles
	// pivot, the Go counterpart of the PHP User's HasRoles relation
	// (Spatie's morphToMany to Role under the "model" morph name). The
	// relation reads the pivot's model_id/model_type columns against this
	// user's id and the "user" morph name MorphName answers. The element
	// type is the minimal models.Role because app/models cannot import
	// app/permissions (the permissions package imports app/models); see
	// port/packages/core/deviations.md.
	Roles []Role `json:"roles,omitzero" model:"morph_to_many,name=model,table=model_has_roles"`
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

// FullName is the Go counterpart of the PHP User's getNameAttribute
// accessor: the first and last name joined with a space. The PHP model
// appends it to the JSON through $appends; the consuming resources call it
// (the auth package's UserResource, not yet ported).
func (u User) FullName() string {
	return u.FirstName + " " + u.LastName
}

// EmailVerified is the Go counterpart of the PHP User's
// getEmailVerifiedAttribute accessor: whether the email is verified. The
// consuming resources call it.
func (u User) EmailVerified() bool {
	return u.EmailVerifiedAt != nil
}

// AvatarURL is the Go counterpart of the PHP User's
// getAvatarUrlAttribute accessor: the tenant disk URL of path_avatar, or
// nil when the user has no avatar (PHP answers null for an empty
// path_avatar). The PHP model appends it to the JSON through $appends; the
// consuming resources call it.
func (u User) AvatarURL(ctx context.Context) (*string, error) {
	if u.PathAvatar == nil || *u.PathAvatar == "" {
		return nil, nil
	}

	disk, err := tenancy.Disk(ctx)
	if err != nil {
		return nil, err
	}

	url, err := disk.URL(ctx, *u.PathAvatar)
	if err != nil {
		return nil, err
	}

	return &url, nil
}

// MorphName is the Go counterpart of the PHP User's getMorphClass: every
// user class is the same table, so all of them are stored under the one
// "user" morph alias (Ulams\Core\Support\MorphMap::USER). The permissions
// package stores the same value in model_has_roles.model_type.
func (u User) MorphName() string {
	return "user"
}

// MailAddress makes User a mail.Recipient, the Go counterpart of the PHP
// User being a notifiable the notification mail channel can address: the
// channel routes to the user's email and display name. The auth package's
// mail notifications (ResetPassword, VerifyEmail) send to the user, so the
// user carries the address the mail channel reads.
func (u User) MailAddress() mail.Address {
	email := ""
	if u.Email != nil {
		email = *u.Email
	}

	return mail.Address{Name: u.Name, Email: email}
}

func CurrentUser(ctx context.Context) *User {
	return auth.User[User](ctx)
}
