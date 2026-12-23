package settings

// This file ports the settings package's two enums:
// Ulams\Settings\Enums\SettingTypes and
// Ulams\Settings\Enums\SettingsPermissionsEnum. The PHP enums extend
// Ulams\Core\Enums\BasicEnum (bensampo/laravel-enum); the framework has no
// enum package, so — the way the core package ports StatusEnum and UserRole
// in core/enums.go — the members are typed Go constants and the ordered
// slices below carry the PHP enum's order. See
// port/packages/settings/deviations.md.

// SettingType is a member of the SettingTypes set, the Go port of
// Ulams\Settings\Enums\SettingTypes: the nine values the settings.type
// column accepts. The PHP enum starts at six values (text, markdown, json,
// image, file, config); the migrations of 2023-03-23, 2023-03-24 and
// 2023-05-29 widen it with boolean, number and array. The Go migration
// creates the column with all nine at once (see migrations and
// port/packages/settings/deviations.md).
type SettingType string

// The SettingTypes members, in the PHP enum's order.
const (
	SettingTypeText     SettingType = "text"
	SettingTypeMarkdown SettingType = "markdown"
	SettingTypeJSON     SettingType = "json"
	SettingTypeImage    SettingType = "image"
	SettingTypeFile     SettingType = "file"
	SettingTypeConfig   SettingType = "config"
	SettingTypeBoolean  SettingType = "boolean"
	SettingTypeNumber   SettingType = "number"
	SettingTypeArray    SettingType = "array"
)

// SettingTypes lists the nine type values in the PHP enum's order, the
// counterpart of BasicEnum's member list.
var SettingTypes = []SettingType{
	SettingTypeText,
	SettingTypeMarkdown,
	SettingTypeJSON,
	SettingTypeImage,
	SettingTypeFile,
	SettingTypeConfig,
	SettingTypeBoolean,
	SettingTypeNumber,
	SettingTypeArray,
}

// SettingsPermission is a member of the SettingsPermissions set, the Go port
// of Ulams\Settings\Enums\SettingsPermissionsEnum: the nine permission names
// the package's routes require, declared on the api guard.
type SettingsPermission string

// The SettingsPermissionsEnum members, in the PHP enum's order.
const (
	PermissionSettingsManage       SettingsPermission = "settings_manage"
	PermissionSettingsCreate       SettingsPermission = "settings_create"
	PermissionSettingsDelete       SettingsPermission = "settings_delete"
	PermissionSettingsUpdate       SettingsPermission = "settings_update"
	PermissionSettingsRead         SettingsPermission = "settings_read"
	PermissionSettingsList         SettingsPermission = "settings_list"
	PermissionSettingsListReadonly SettingsPermission = "settings_list_readonly"
	PermissionSettingsConfigList   SettingsPermission = "settings_config_list"
	PermissionSettingsConfigUpdate SettingsPermission = "settings_config_update"
)

// SettingsPermissions lists the nine permission names in the PHP enum's
// order, the counterpart of BasicEnum's member list. The package declares
// all nine with permissions.Define and the permission seeder grants them to
// the admin and tutor roles.
var SettingsPermissions = []SettingsPermission{
	PermissionSettingsManage,
	PermissionSettingsCreate,
	PermissionSettingsDelete,
	PermissionSettingsUpdate,
	PermissionSettingsRead,
	PermissionSettingsList,
	PermissionSettingsListReadonly,
	PermissionSettingsConfigList,
	PermissionSettingsConfigUpdate,
}