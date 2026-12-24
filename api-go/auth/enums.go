package auth

import "app/core"

// The auth package's enums, the Go ports of the Ulams\Auth\Enums classes.
// The PHP enums extend Ulams\Core\Enums\BasicEnum; the framework has no
// enum package, so — the way api-go/core/enums.go ports the core enums —
// the members are typed Go constants and the BasicEnum helpers live on the
// core.EnumSet values below. See port/packages/auth/deviations.md.

// Permission is a member of the AuthPermissionsEnum set, the Go port of
// Ulams\Auth\Enums\AuthPermissionsEnum: the permission names the
// AuthPermissionSeeder seeds on the admin, tutor and student roles and the
// routes guard with. The PHP enum declares 28 constants; the package
// inventory counts 27 because it misses user_list_course-authored
// (USER_LIST_OWNED), which the seeder inserts through asArray() like every
// other constant. All 28 are declared here.
type Permission string

// The AuthPermissionsEnum members, in the PHP declaration order.
const (
	PermissionUserManage        Permission = "user_manage"
	PermissionUserCreate        Permission = "user_create"
	PermissionUserDelete        Permission = "user_delete"
	PermissionUserDeleteSelf    Permission = "user_delete_self"
	PermissionUserUpdate        Permission = "user_update"
	PermissionUserUpdateSelf    Permission = "user_update_self"
	PermissionUserRead          Permission = "user_read"
	PermissionUserReadSelf      Permission = "user_read_self"
	PermissionUserReadOwned     Permission = "user_read_course-authored"
	PermissionUserList          Permission = "user_list"
	PermissionUserListOwned     Permission = "user_list_course-authored"
	PermissionUserVerifyAccount Permission = "user_verify_account"

	PermissionUserGroupCreate       Permission = "user-group_create"
	PermissionUserGroupDelete       Permission = "user-group_delete"
	PermissionUserGroupList         Permission = "user-group_list"
	PermissionUserGroupListSelf     Permission = "user-group_list_self" // list groups Student belongs to / Tutor courses belong to
	PermissionUserGroupMemberAdd    Permission = "user-group_member-add"
	PermissionUserGroupMemberRemove Permission = "user-group_member-remove"
	PermissionUserGroupRead         Permission = "user-group_read"
	PermissionUserGroupReadSelf     Permission = "user-group_read_self" // get details about group Student belongs to / Tutor courses belong to
	PermissionUserGroupUpdate       Permission = "user-group_update"

	PermissionUserInterestUpdate     Permission = "user-interest_update"
	PermissionUserInterestUpdateSelf Permission = "user-interest_update_self"

	PermissionUserSettingUpdate     Permission = "user-setting_update"
	PermissionUserSettingUpdateSelf Permission = "user-setting_update_self"

	PermissionUserImpersonate Permission = "user_impersonate"

	// PermissionTokenManage lists and revokes every user's scoped API tokens
	// and reads the agent audit log (ADR 0074).
	PermissionTokenManage Permission = "token_manage"

	// PermissionPlatformAdmin manages tenants over the platform API
	// (ADR 0078); only effective on a platform host with
	// TENANCY_PLATFORM_API=true.
	PermissionPlatformAdmin Permission = "platform_admin"
)

// AuthPermissionsEnum is the Go counterpart of
// Ulams\Auth\Enums\AuthPermissionsEnum.
var AuthPermissionsEnum = core.NewEnumSet[Permission](
	core.EnumMember[Permission]{Name: "USER_MANAGE", Value: PermissionUserManage},
	core.EnumMember[Permission]{Name: "USER_CREATE", Value: PermissionUserCreate},
	core.EnumMember[Permission]{Name: "USER_DELETE", Value: PermissionUserDelete},
	core.EnumMember[Permission]{Name: "USER_DELETE_SELF", Value: PermissionUserDeleteSelf},
	core.EnumMember[Permission]{Name: "USER_UPDATE", Value: PermissionUserUpdate},
	core.EnumMember[Permission]{Name: "USER_UPDATE_SELF", Value: PermissionUserUpdateSelf},
	core.EnumMember[Permission]{Name: "USER_READ", Value: PermissionUserRead},
	core.EnumMember[Permission]{Name: "USER_READ_SELF", Value: PermissionUserReadSelf},
	core.EnumMember[Permission]{Name: "USER_READ_OWNED", Value: PermissionUserReadOwned},
	core.EnumMember[Permission]{Name: "USER_LIST", Value: PermissionUserList},
	core.EnumMember[Permission]{Name: "USER_LIST_OWNED", Value: PermissionUserListOwned},
	core.EnumMember[Permission]{Name: "USER_VERIFY_ACCOUNT", Value: PermissionUserVerifyAccount},
	core.EnumMember[Permission]{Name: "USER_GROUP_CREATE", Value: PermissionUserGroupCreate},
	core.EnumMember[Permission]{Name: "USER_GROUP_DELETE", Value: PermissionUserGroupDelete},
	core.EnumMember[Permission]{Name: "USER_GROUP_LIST", Value: PermissionUserGroupList},
	core.EnumMember[Permission]{Name: "USER_GROUP_LIST_SELF", Value: PermissionUserGroupListSelf},
	core.EnumMember[Permission]{Name: "USER_GROUP_MEMBER_ADD", Value: PermissionUserGroupMemberAdd},
	core.EnumMember[Permission]{Name: "USER_GROUP_MEMBER_REMOVE", Value: PermissionUserGroupMemberRemove},
	core.EnumMember[Permission]{Name: "USER_GROUP_READ", Value: PermissionUserGroupRead},
	core.EnumMember[Permission]{Name: "USER_GROUP_READ_SELF", Value: PermissionUserGroupReadSelf},
	core.EnumMember[Permission]{Name: "USER_GROUP_UPDATE", Value: PermissionUserGroupUpdate},
	core.EnumMember[Permission]{Name: "USER_INTEREST_UPDATE", Value: PermissionUserInterestUpdate},
	core.EnumMember[Permission]{Name: "USER_INTEREST_UPDATE_SELF", Value: PermissionUserInterestUpdateSelf},
	core.EnumMember[Permission]{Name: "USER_SETTING_UPDATE", Value: PermissionUserSettingUpdate},
	core.EnumMember[Permission]{Name: "USER_SETTING_UPDATE_SELF", Value: PermissionUserSettingUpdateSelf},
	core.EnumMember[Permission]{Name: "USER_IMPERSONATE", Value: PermissionUserImpersonate},
	core.EnumMember[Permission]{Name: "TOKEN_MANAGE", Value: PermissionTokenManage},
	core.EnumMember[Permission]{Name: "PLATFORM_ADMIN", Value: PermissionPlatformAdmin},
)

// TokenExpiration is a member of the TokenExpirationEnum set, the Go port
// of Ulams\Auth\Enums\TokenExpirationEnum: how long a short-lived token
// stays valid, in minutes.
type TokenExpiration int

// The TokenExpirationEnum members.
const (
	TokenExpirationShortTime TokenExpiration = 5
)

// TokenExpirationEnum is the Go counterpart of
// Ulams\Auth\Enums\TokenExpirationEnum.
var TokenExpirationEnum = core.NewEnumSet[TokenExpiration](
	core.EnumMember[TokenExpiration]{Name: "SHORT_TIME_IN_MINUTES", Value: TokenExpirationShortTime},
)

// Gender is a member of the GenderType set, the Go port of
// Ulams\Auth\Enums\GenderType: the two values of the users.gender column.
type Gender int

// The GenderType members.
const (
	GenderMale   Gender = 1
	GenderFemale Gender = 2
)

// GenderTypeEnum is the Go counterpart of Ulams\Auth\Enums\GenderType.
var GenderTypeEnum = core.NewEnumSet[Gender](
	core.EnumMember[Gender]{Name: "MALE", Value: GenderMale},
	core.EnumMember[Gender]{Name: "FEMALE", Value: GenderFemale},
)

// OnboardingStatus is a member of the OnboardingStatus set, the Go port of
// Ulams\Auth\Enums\OnboardingStatus: whether a user finished the
// onboarding (added at least one interest).
type OnboardingStatus int

// The OnboardingStatus members.
const (
	OnboardingWaiting  OnboardingStatus = 0
	OnboardingComplete OnboardingStatus = 1
)

// OnboardingStatusEnum is the Go counterpart of
// Ulams\Auth\Enums\OnboardingStatus.
var OnboardingStatusEnum = core.NewEnumSet[OnboardingStatus](
	core.EnumMember[OnboardingStatus]{Name: "WAITING", Value: OnboardingWaiting},
	core.EnumMember[OnboardingStatus]{Name: "COMPLETE", Value: OnboardingComplete},
)

// SettingStatus is a member of the SettingStatusEnum set, the Go port of
// Ulams\Auth\Enums\SettingStatusEnum: the two values of the
// admin-editable settings.
type SettingStatus string

// The SettingStatusEnum members.
const (
	SettingEnabled  SettingStatus = "enabled"
	SettingDisabled SettingStatus = "disabled"
)

// SettingStatusEnum is the Go counterpart of
// Ulams\Auth\Enums\SettingStatusEnum.
var SettingStatusEnum = core.NewEnumSet[SettingStatus](
	core.EnumMember[SettingStatus]{Name: "ENABLED", Value: SettingEnabled},
	core.EnumMember[SettingStatus]{Name: "DISABLED", Value: SettingDisabled},
)

// SocialiteProvider is a member of the SocialiteProvidersEnum set, the Go
// port of Ulams\Auth\Enums\SocialiteProvidersEnum: the social login
// providers the package supports.
type SocialiteProvider string

// The SocialiteProvidersEnum members.
const (
	SocialiteGoogle   SocialiteProvider = "google"
	SocialiteFacebook SocialiteProvider = "facebook"
)

// SocialiteProvidersEnum is the Go counterpart of
// Ulams\Auth\Enums\SocialiteProvidersEnum.
var SocialiteProvidersEnum = core.NewEnumSet[SocialiteProvider](
	core.EnumMember[SocialiteProvider]{Name: "GOOGLE", Value: SocialiteGoogle},
	core.EnumMember[SocialiteProvider]{Name: "FACEBOOK", Value: SocialiteFacebook},
)
