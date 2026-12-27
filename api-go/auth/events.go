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

// AccountConfirmed is the Go port of Ulams\Auth\Events\AccountConfirmed
// (api/packages/auth/src/Events/AccountConfirmed.php): the event the user
// service dispatches when an account's email turns verified — on create with
// the verified flag, on an admin update that verifies the email, and on the
// superadmin auto-verification in login. The PHP event extends Illuminate's
// Verified, which carries the user; the Go event carries the user record the
// way the other auth events do. The SendEmailVerificationNotification
// listener lands in task 101308. See port/packages/auth/deviations.md.
type AccountConfirmed struct {
	// User is the user whose email just turned verified.
	User models.User
}

// LoginEvent is the Go port of Ulams\Auth\Events\Login
// (api/packages/auth/src/Events/Login.php): the event UserService::login
// dispatches after the credentials verify. The PHP event extends the Auth
// base, which carries the user; the Go event carries the user record the way
// the other auth events do. The Go name carries the Event suffix to keep it
// apart from the package's login HTTP handler, which is named Login; the two
// would otherwise collide (see port/packages/auth/deviations.md).
type LoginEvent struct {
	// User is the user who just logged in.
	User models.User
}

// ImpersonateEvent is the Go port of Ulams\Auth\Events\Impersonate
// (api/packages/auth/src/Events/Impersonate.php): the event
// UserService::impersonate dispatches for the user an admin impersonates.
// The Go name carries the Event suffix to keep it apart from the package's
// impersonate HTTP handler, which is named Impersonate; the two would
// otherwise collide (see port/packages/auth/deviations.md).
type ImpersonateEvent struct {
	// User is the user being impersonated.
	User models.User
}

// LogoutEvent is the Go port of Ulams\Auth\Events\Logout
// (api/packages/auth/src/Events/Logout.php): the event the logout endpoint
// dispatches for the user signing out. The Go name carries the Event suffix
// to keep it apart from the package's logout HTTP handler, which is named
// Logout; the two would otherwise collide (see
// port/packages/auth/deviations.md).
type LogoutEvent struct {
	// User is the user who just logged out.
	User models.User
}

// ResetPasswordEvent is the Go port of Ulams\Auth\Events\ResetPassword
// (api/packages/auth/src/Events/ResetPassword.php): the event
// AuthService::resetPassword dispatches after it writes the new password and
// clears the reset token. The Go name carries the Event suffix to keep it
// apart from the package's password-reset HTTP handler, which is named
// ResetPassword; the two would otherwise collide (see
// port/packages/auth/deviations.md).
type ResetPasswordEvent struct {
	// User is the user whose password just reset.
	User models.User
}

// ForgotPasswordEvent is the Go port of Ulams\Auth\Events\ForgotPassword
// (api/packages/auth/src/Events/ForgotPassword.php): the event
// AuthService::forgotPassword dispatches for the user whose password reset
// was requested. The CreatePasswordResetToken listener — which sets the
// password_reset_token and sends the ResetPassword mail — lands in task
// 101308. The Go name carries the Event suffix to keep it apart from the
// package's forgot-password HTTP handler, which is named ForgotPassword;
// the two would otherwise collide (see
// port/packages/auth/deviations.md). See port/packages/auth/deviations.md.
type ForgotPasswordEvent struct {
	// User is the user whose password reset was requested.
	User models.User
	// ReturnURL is the return_url the request carried: the URL the reset
	// mail's reset link is built from (the PHP event's $returnUrl).
	ReturnURL string
}

// AccountDeletionRequested is the Go port of
// Ulams\Auth\Events\AccountDeletionRequested
// (api/packages/auth/src/Events/AccountDeletionRequested.php): the event
// UserService::initProfileDeletion dispatches after it stores the encrypted
// deletion token. The PHP event's getToken() reads the user's
// delete_user_token; the Go event carries the token it stored, so the
// listener and the mail build the reset link without re-reading the row.
type AccountDeletionRequested struct {
	// User is the user whose profile deletion was requested.
	User models.User
	// ReturnURL is the return_url the request carried: the URL the deletion
	// confirmation mail's link is built from.
	ReturnURL string
	// Token is the encrypted deletion token stored on the user's
	// delete_user_token column.
	Token string
}

// AccountRegistered is the Go port of Ulams\Auth\Events\AccountRegistered
// (api/packages/auth/src/Events/AccountRegistered.php): the event the
// registration endpoints dispatch for a newly registered user. The PHP event
// extends Illuminate's Registered, which carries the user, and adds the
// nullable return URL; the Go event carries the user record and the return
// URL. The SendEmailVerificationNotification listener lands in task 101308.
type AccountRegistered struct {
	// User is the user who just registered.
	User models.User
	// ReturnURL is the return_url the request carried, nil when it carried
	// none (the PHP event's nullable $returnUrl).
	ReturnURL *string
}

// AccountMustBeEnableByAdmin is the Go port of
// Ulams\Auth\Events\AccountMustBeEnableByAdmin
// (api/packages/auth/src/Events/AccountMustBeEnableByAdmin.php): the event
// the registration endpoints dispatch when the account_must_be_enabled_by_admin
// setting holds a newly registered account back until an admin enables it.
// The PHP event carries the admin user and the registered user; the Go event
// carries both user records.
type AccountMustBeEnableByAdmin struct {
	// User is the admin user whose account must be enabled by an admin — the
	// PHP event's $user, typed Ulams\Auth\Models\User.
	User models.User
	// RegisteredUser is the user who just registered and waits for the
	// admin's approval.
	RegisteredUser models.User
}

// UserAddedToGroup is the Go port of
// Ulams\Auth\Events\UserAddedToGroup
// (api/packages/auth/src/Events/UserAddedToGroup.php): the event
// UserGroupService::addMember and addMembers dispatch for each user a group
// gains. The group service lands with the HTTP layer's tasks; the event type
// lives here so every later task can dispatch it.
type UserAddedToGroup struct {
	// User is the user who joined the group.
	User models.User
}

// UserRemovedFromGroup is the Go port of
// Ulams\Auth\Events\UserRemovedFromGroup
// (api/packages/auth/src/Events/UserRemovedFromGroup.php): the event
// UserGroupService::removeMember and removeMembers dispatch for each user a
// group loses.
type UserRemovedFromGroup struct {
	// User is the user who left the group.
	User models.User
}
