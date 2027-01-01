package files

// FilePermissions groups the five file_* permission names the PHP
// Ulams\Files\Enums\FilePermissionsEnum carries
// (api/packages/files/src/Enums/FilePermissionsEnum.php). The five names
// are the constants the package already declares with permissions.Define in
// its Register (seeders.go); this group reuses them so a caller can reach
// the names through one namespace instead of five loose constants.
//
// The PHP enum extends Ulams\Core\Enums\BasicEnum; the Go port uses plain
// string constants (see port/packages/files/deviations.md).
var FilePermissions = struct {
	// List is the file_list permission: the holder sees every file.
	List string
	// ListSelf is the file_list_self permission: the holder sees only
	// their own files.
	ListSelf string
	// Create is the file_create permission.
	Create string
	// Delete is the file_delete permission.
	Delete string
	// Update is the file_update permission.
	Update string
}{
	List:     PermissionFileList,
	ListSelf: PermissionFileListSelf,
	Create:   PermissionFileCreate,
	Delete:   PermissionFileDelete,
	Update:   PermissionFileUpdate,
}

// DirectoryNames groups the four directory names the PHP
// Ulams\Files\Enums\DirectoryNamesEnum carries
// (api/packages/files/src/Enums/DirectoryNamesEnum.php): the top-level
// directories the files service organises uploads under.
//
// The PHP enum extends Ulams\Core\Enums\BasicEnum; the Go port uses plain
// string constants (see port/packages/files/deviations.md).
var DirectoryNames = struct {
	// Avatars is the avatars directory.
	Avatars string
	// Course is the course directory.
	Course string
	// Webinar is the webinar directory.
	Webinar string
	// StationaryEvents is the stationary-events directory.
	StationaryEvents string
}{
	Avatars:          "avatars",
	Course:           "course",
	Webinar:          "webinar",
	StationaryEvents: "stationary-events",
}
