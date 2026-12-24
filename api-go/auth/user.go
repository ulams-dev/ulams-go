package auth

import (
	"context"

	"go.laravel.com/model"

	"app/models"
)

// User is the auth package's user model, the Go port of
// Ulams\Auth\Models\User (api/packages/auth/src/Models/User.php). The PHP
// model extends Ulams\Core\Models\User — already ported as app/models.User,
// which carries every PHP column, the Roles relation and the
// FullName/EmailVerified/AvatarURL methods — and adds the auth relations:
// groups() (the HasGroups trait) and settings() (the UserHasSettings trait).
// The Go port embeds models.User and adds the two relation fields; the
// framework's reflection flattens the embedded struct's columns and key,
// the round-trip test in models_test.go proves it.
//
// The interests relation (the categories package's HasInterests trait, via
// the category_user pivot) and the onboarding-status accessor that counts
// the interests land with task 101302, once the contracts.Categories
// interface exists. The PHP model events — deleting dispatches
// AccountDeleted, updated dispatches AccountBlocked when is_active turns
// false — become model-event listeners registered in task 101308; the event
// types live in events.go. See port/packages/auth/deviations.md.
type User struct {
	models.User

	// Groups is the PHP User's groups relation (the HasGroups trait): the
	// groups the user belongs to through the group_user pivot. The default
	// pivot names match the PHP table: group_user, user_id and group_id.
	Groups []Group `json:"groups,omitzero" model:"belongs_to_many"`

	// Settings is the PHP User's settings relation (the UserHasSettings
	// trait): the user's rows of the user_settings table.
	Settings []UserSetting `json:"settings,omitzero" model:"has_many"`
}

// PasswordRules is the Go counterpart of the PHP User's PASSWORD_RULES
// constant: the validation rules a user password must pass. The framework
// has no rule-list constant; the validation turns them into rules where the
// PHP FormRequests carry them.
var PasswordRules = []string{"required", "string", "min:6"}

// BelongsToGroup is the Go counterpart of the HasGroups trait's
// belongsToGroup: whether the user is a member of the group. PHP checks the
// loaded groups relation first and falls back to a pivot query; the
// framework has no lazy loading, so the port always queries the pivot.
func (u User) BelongsToGroup(ctx context.Context, groupID int64) (bool, error) {
	return model.Query[GroupUser]().
		WhereEq("user_id", u.ID).
		WhereEq("group_id", groupID).
		Exists(ctx)
}
