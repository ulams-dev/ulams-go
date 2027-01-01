package permissions

import (
	"app/models"
)

// The two events the admin API dispatches, the Go ports of
// Ulams\Permissions\Events\PermissionRoleChanged and
// PermissionRoleRemoved. The PHP base event (Events/Permission.php) stores
// the authenticated user and the role with getUser()/getRole() getters; the
// Go structs carry the same two fields. PHP dispatches the changed event in
// the create controller and the update service, and the removed event in the
// delete service; the Go handler tasks dispatch both from the handlers with
// event.Dispatch and models.CurrentUser — same events, same payloads, same
// timing within the request (port/packages/permissions/deviations.md).
//
// No listener subscribes to either event in the PHP application, so both
// are in-process: a dispatch that a crash loses costs nothing.

// PermissionRoleChanged is dispatched when a role is created or its
// permissions are synced: the Go counterpart of
// Ulams\Permissions\Events\PermissionRoleChanged.
type PermissionRoleChanged struct {
	// User is the authenticated user the change belongs to, the PHP
	// event's getUser().
	User *models.User
	// Role is the created or updated role, the PHP event's getRole().
	Role Role
}

// PermissionRoleRemoved is dispatched when a role is deleted: the Go
// counterpart of Ulams\Permissions\Events\PermissionRoleRemoved.
type PermissionRoleRemoved struct {
	// User is the authenticated user the deletion belongs to, the PHP
	// event's getUser().
	User *models.User
	// Role is the deleted role's data as it was before the deletion, the
	// PHP event's getRole() (PHP clones the role for the event).
	Role Role
}