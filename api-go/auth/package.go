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
	"go.laravel.com/schedule"

	"app/auth/migrations"
	"app/compat"
	"app/contracts"
	"app/passport"
	"app/permissions"
)

// The package's static config (ulams_auth.superadmins,
// ulams_auth.social_login.trusted_domains and the other env-driven
// values) lives in config.go, the port of api/packages/auth/src/config.php.

// authListeners lists the auth package's event listeners, registered with
// app.Listeners. The PHP EventServiceProvider
// (api/packages/auth/src/Providers/EventServiceProvider.php) maps
// AccountRegistered to SendEmailVerificationNotification, ForgotPassword to
// CreatePasswordResetToken, AccountBlocked to RevokeUserTokens and
// AccountDeleted to RevokeUserTokens, EmailAnonymisation,
// RemoveUserSocialAccounts and MaskUserData. listeners.go fills this list
// with laravel.Listen and laravel.ListenQueued entries; the
// durable/in-process classification of each is recorded in
// port/packages/auth/deviations.md.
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

	// The package's static config (config.go, the port of config.php):
	// the env-driven values the PHP config.php reads at boot.
	loadStaticConfig(app.Env())

	// The package's admin-editable config keys (settings_provider.go, the
	// port of the PHP SettingsServiceProvider): registered through the
	// settings package's contracts.AdministrableConfig implementation.
	registerSettings(app)

	// The package's event listeners (listeners.go): the model-event
	// bridges, the two durable mail listeners and the four in-process
	// account listeners.
	app.Listeners(authListeners...)

	// The package's console commands (commands.go): the admin creator, the
	// legacy social password disarmer, the token scope exporter and the
	// three retention pruners the PHP schedule runs.
	app.Commands(Commands...)

	// The package's seeders (seeders.go): the permission seeder and the
	// development user-and-groups seeder.
	app.Seeders(seeders...)

	// The auth package IS the users package: the PHP Ulams\Auth package
	// carries the User model and the user service, so it provides the
	// contracts.Users interface the other ported packages call (the
	// contracts package documents the arrangement).
	contracts.Provide[contracts.Users](app, usersService{})

	// The HTTP layer: the package's routes (routes.go, the skeleton the
	// handler tasks 101313 onward fill) and the global middleware the PHP
	// UlamsAuthServiceProvider::boot attaches (boot lines 100-127).
	app.API(routes)

	app.Middleware(func(m *laravel.Middleware) {
		// StripTokenPrefix is prepended to the kernel, the PHP
		// $kernel->prependMiddleware(StripTokenPrefix::class): it runs on
		// every request, ahead of the framework defaults, so a scoped
		// token handed out as ulams_pat_<jwt> reaches the guards stripped.
		m.Global.Prepend(StripTokenPrefix{})

		// RecordAgentAudit and EnforceTokenScopes run on every matched
		// route, the Go counterpart of the PHP RouteMatched listener that
		// appends the two to every matched route. The optional passport
		// guard runs before them so the request context always carries an
		// authentication: the framework's auth.User panics on a context no
		// guard has touched, and RecordAgentAudit's token resolution reads
		// the guard's user through passport.User. The optional guard lets
		// guests through, so the public routes stay public; the
		// authenticated routes add the required passport.Auth themselves
		// (AuthedRoute), which answers the 401 the optional guard lets
		// through. See port/packages/auth/deviations.md.
		m.API.Append(passport.Auth.Optional(), RecordAgentAudit{}, EnforceTokenScopes{})
	})

	// The schedule: the three retention pruners the PHP boot schedules
	// (UlamsAuthServiceProvider::boot): the agent audit daily, the device
	// authorizations hourly and the login handoff daily.
	app.Schedule(func(ctx context.Context, s *schedule.Schedule) {
		s.Command("ulams:auth:prune-agent-audit").Daily()
		s.Command("ulams:auth:prune-device-authorizations").Hourly()
		s.Command("ulams:auth:prune-login-handoff").Daily()
	})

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
