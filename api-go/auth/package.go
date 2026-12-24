// Package auth is the Go port of the ULAMS auth package
// (api/packages/auth, namespace Ulams\Auth): the data layer — the sixteen
// migrations, the twelve models, the enums, the UserSettingValueCast and
// the permission declarations — and the user and authentication services
// (task 101303) with the events they dispatch. The handlers, routes, jobs
// and commands land with the later auth tasks.
package auth

import (
	"context"

	laravel "go.laravel.com"
	"go.laravel.com/model"

	"app/auth/migrations"
	"app/compat"
	"app/contracts"
	"app/permissions"
)

// superadminEmails carries the ulams_auth.superadmins config — the env
// AUTH_SUPERADMIN_EMAIL the PHP config (api/packages/auth/src/config.php)
// reads — read at registration the way the compat package reads its
// language settings. UserService::login auto-verifies one of these emails
// (checkIfSuperadmin). See port/packages/auth/deviations.md.
var superadminEmails []string

// socialTrustedDomains carries the ulams_auth.social_login.trusted_domains
// config — the PHP config (api/packages/auth/src/config.php) reads: google
// trusts gmail.com plus the env AUTH_SOCIAL_GOOGLE_TRUSTED_DOMAINS (comma
// separated), facebook trusts none. SocialAccountService links an existing
// local account to a social identity by e-mail only when the provider
// vouches for the address and its domain is listed here for that provider.
// The defaults are the PHP config's values with an empty env; Register
// re-reads the env. See port/packages/auth/deviations.md.
var socialTrustedDomains = map[string][]string{
	"google":   {"gmail.com"},
	"facebook": {},
}

// authListeners lists the auth package's event listeners, registered with
// app.Listeners. The PHP EventServiceProvider
// (api/packages/auth/src/Providers/EventServiceProvider.php) maps
// AccountRegistered to SendEmailVerificationNotification, ForgotPassword to
// CreatePasswordResetToken, AccountBlocked to RevokeUserTokens and
// AccountDeleted to RevokeUserTokens, EmailAnonymisation,
// RemoveUserSocialAccounts and MaskUserData. The listener implementations
// land in task 101308, which fills this list with laravel.Listen and
// laravel.ListenQueued entries; the durable/in-process classification of
// each is recorded in port/packages/auth/deviations.md.
var authListeners []laravel.Listener

// AuthPermissions lists the AuthPermissionsEnum permission names, the Go
// port of Ulams\Auth\Enums\AuthPermissionsEnum. The PHP enum declares 28
// constants and the AuthPermissionSeeder inserts every one of them through
// asArray(); the package inventory counts 27 because it misses
// user_list_course-authored (USER_LIST_OWNED). All 28 are declared here, so
// permissions:sync inserts them into the tenant databases the way the PHP
// seeder does. See port/packages/auth/deviations.md.
var AuthPermissions = []string{
	string(PermissionUserManage),
	string(PermissionUserCreate),
	string(PermissionUserDelete),
	string(PermissionUserDeleteSelf),
	string(PermissionUserUpdate),
	string(PermissionUserUpdateSelf),
	string(PermissionUserRead),
	string(PermissionUserReadSelf),
	string(PermissionUserReadOwned),
	string(PermissionUserList),
	string(PermissionUserListOwned),
	string(PermissionUserVerifyAccount),
	string(PermissionUserGroupCreate),
	string(PermissionUserGroupDelete),
	string(PermissionUserGroupList),
	string(PermissionUserGroupListSelf),
	string(PermissionUserGroupMemberAdd),
	string(PermissionUserGroupMemberRemove),
	string(PermissionUserGroupRead),
	string(PermissionUserGroupReadSelf),
	string(PermissionUserGroupUpdate),
	string(PermissionUserInterestUpdate),
	string(PermissionUserInterestUpdateSelf),
	string(PermissionUserSettingUpdate),
	string(PermissionUserSettingUpdateSelf),
	string(PermissionUserImpersonate),
	string(PermissionTokenManage),
	string(PermissionPlatformAdmin),
}

// Package installs the auth package: its migrations and its permission
// declarations.
type Package struct{}

// New returns the package.
func New() *Package {
	return &Package{}
}

// Register installs the package's components. Laravel may call it more than
// once; every call produces the same registrations — the migrations guard
// on the schema state they change, permissions.Define deduplicates, the
// superadmin list is re-read from the environment and contracts.Provide
// writes to the same registry.
func (p *Package) Register(app *laravel.Registrar) error {
	app.Migrations(migrations.All...)

	// The AuthPermissionsEnum names, so permissions:sync inserts them into
	// the tenant databases the way the PHP AuthPermissionSeeder does.
	permissions.Define(AuthPermissions...)

	// The ulams_auth.superadmins config: the env AUTH_SUPERADMIN_EMAIL the
	// PHP config reads, empty when the variable is unset (the PHP
	// array_filter drops the empty entry).
	superadminEmails = nil
	if email := app.Env().String("AUTH_SUPERADMIN_EMAIL"); email != "" {
		superadminEmails = []string{email}
	}

	// The ulams_auth.social_login.trusted_domains config: google trusts
	// gmail.com plus the env AUTH_SOCIAL_GOOGLE_TRUSTED_DOMAINS (comma
	// separated); facebook trusts none — the PHP config.php.
	socialTrustedDomains = map[string][]string{
		"google":   trustedDomains("gmail.com", app.Env().String("AUTH_SOCIAL_GOOGLE_TRUSTED_DOMAINS")),
		"facebook": {},
	}

	// The package's event listeners; the implementations land in task
	// 101308.
	app.Listeners(authListeners...)

	// The auth package IS the users package: the PHP Ulams\Auth package
	// carries the User model and the user service, so it provides the
	// contracts.Users interface the other ported packages call (the
	// contracts package documents the arrangement).
	contracts.Provide[contracts.Users](app, usersService{})

	return nil
}

// usersService provides contracts.Users over the auth User model: the Go
// counterpart of the PHP users package's find, which every other package
// reaches through the container. Find answers the user's reference; an
// absent id answers the framework's not-found error, the PHP
// ModelNotFoundException.
type usersService struct{}

// Find answers the reference of the user with the given id. It answers the
// framework's *db.NotFoundError when no user carries the id; the soft-deleted
// users stay out, the way Eloquent's SoftDeletes scope does.
func (usersService) Find(ctx context.Context, id int64) (contracts.UserRef, error) {
	user, err := model.Query[User]().
		Scope(compat.NotDeleted[User]()).
		WhereEq("id", id).
		First(ctx)
	if err != nil {
		return contracts.UserRef{}, err
	}

	ref := contracts.UserRef{
		ID:        user.ID,
		FirstName: user.FirstName,
		LastName:  user.LastName,
	}

	if user.Email != nil {
		ref.Email = *user.Email
	}

	return ref, nil
}
