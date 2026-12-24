package auth

import "app/models"

// AccountDeleted is the Go port of Ulams\Auth\Events\AccountDeleted
// (api/packages/auth/src/Events/AccountDeleted.php): the event the User
// model dispatches from its deleting hook. The PHP event extends the Auth
// base, which carries the user (SerializesModels serializes its key); the
// Go event carries the user record the way the settings package's events
// do. The PHP listeners — RevokeUserTokens, EmailAnonymisation,
// RemoveUserSocialAccounts and MaskUserData — become model-event listeners
// registered in task 101308; this file carries the event type only, and the
// dispatch hook lands with them. See port/packages/auth/deviations.md.
type AccountDeleted struct {
	// User is the user whose account is being deleted, the PHP
	// Authenticatable $user.
	User models.User
}

// AccountBlocked is the Go port of Ulams\Auth\Events\AccountBlocked
// (api/packages/auth/src/Events/AccountBlocked.php): the event the User
// model dispatches from its updated hook when is_active turns false. As
// AccountDeleted, its listener (RevokeUserTokens) lands in task 101308.
type AccountBlocked struct {
	// User is the user whose account was just blocked.
	User models.User
}

// PasswordChanged is the Go port of Ulams\Auth\Events\PasswordChanged
// (api/packages/auth/src/Events/PasswordChanged.php): the event
// UserRepository::updatePassword dispatches after it writes the new password
// hash. The PHP event extends the Auth base, which carries the user; the Go
// event carries the user record the way the other auth events do. The
// repository (task 101302) dispatches it; the listeners land with the HTTP
// layer's tasks. See port/packages/auth/deviations.md.
type PasswordChanged struct {
	// User is the user whose password just changed.
	User models.User
}
