// Package auth is the Go port of the ULAMS auth package
// (api/packages/auth, namespace Ulams\Auth): the data layer of this task —
// the sixteen migrations, the twelve models, the enums, the
// UserSettingValueCast and the permission declarations. The services,
// handlers, routes, jobs and commands land with the later auth tasks.
package auth

import (
	laravel "go.laravel.com"

	"app/auth/migrations"
	"app/permissions"
)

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
// on the schema state they change and permissions.Define deduplicates.
func (p *Package) Register(app *laravel.Registrar) error {
	app.Migrations(migrations.All...)

	// The AuthPermissionsEnum names, so permissions:sync inserts them into
	// the tenant databases the way the PHP AuthPermissionSeeder does.
	permissions.Define(AuthPermissions...)

	return nil
}
