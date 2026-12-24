package auth

import (
	"context"

	"app/models"
	"app/permissions"
)

// This file ports the package's four policies
// (api/packages/auth/src/Policies/): UserPolicy, GroupPolicy,
// ApiTokenPolicy and DeviceAuthorizationPolicy. The Go framework has no
// policy abstraction, so each PHP policy method becomes a plain Go
// function here; the handlers and the route middleware call them, or use
// permissions.Require/permissions.RequireAny where the check is a plain
// permission. See port/packages/auth/deviations.md.
//
// The PHP policies receive the authenticated user
// (Illuminate\Foundation\Auth\User) and call $user->can($permission);
// the Go port receives the authenticated *models.User and checks through
// permissions.Can, the Go shape of $user->can. The policy targets keep
// their PHP model types (User, Group, ApiTokenMeta, DeviceAuthorization).
// The checks that need no permission (DeviceAuthorizationPolicy) and the
// checks that always answer true (ApiTokenPolicy's viewAny and create)
// drop the parameters the PHP signatures carry but never read.

// anyCan answers whether user holds any of the named permissions, the
// PHP $user->can(a) || $user->can(b) chain: it stops at the first
// permission the user holds and answers the first error it meets.
func anyCan(ctx context.Context, user *models.User, names ...string) (bool, error) {
	for _, name := range names {
		allowed, err := permissions.Can(ctx, user, name)
		if err != nil {
			return false, err
		}
		if allowed {
			return true, nil
		}
	}

	return false, nil
}

// can answers whether user holds the named permission, the PHP
// $user->can($permission).
func can(ctx context.Context, user *models.User, name string) (bool, error) {
	return permissions.Can(ctx, user, name)
}

// --- UserPolicy ------------------------------------------------------------
//
// The port of api/packages/auth/src/Policies/UserPolicy.php. The PHP
// policy carries a create, a restore and a forceDelete method beyond the
// ones the task inventory names; they are ported too. The PHP
// UserPolicy::isOwned is a TODO stub answering false — the port keeps it
// false (userIsOwned).

// UserCanViewAny is the PHP UserPolicy::viewAny: the user may list users
// when it holds user_list or user_list_course-authored.
func UserCanViewAny(ctx context.Context, user *models.User) (bool, error) {
	return anyCan(ctx, user, string(PermissionUserList), string(PermissionUserListOwned))
}

// UserCanView is the PHP UserPolicy::view: the user may read the target
// user when it holds user_read, or user_read_course-authored and the
// target is one of its course-authored users (the PHP isOwned stub,
// always false), or user_read_self and the target is the user itself.
func UserCanView(ctx context.Context, user *models.User, target *User) (bool, error) {
	allowed, err := can(ctx, user, string(PermissionUserRead))
	if err != nil || allowed {
		return allowed, err
	}

	owned, err := can(ctx, user, string(PermissionUserReadOwned))
	if err != nil {
		return false, err
	}
	if owned && userIsOwned(user, target) {
		return true, nil
	}

	self, err := can(ctx, user, string(PermissionUserReadSelf))
	if err != nil {
		return false, err
	}

	return self && user.ID == target.ID, nil
}

// userIsOwned is the PHP UserPolicy::isOwned: the TODO stub that checks
// whether a tutor has access to the target user's data. The PHP method
// answers false with a TODO comment; the port keeps it false.
func userIsOwned(user *models.User, target *User) bool {
	// TODO: implement checking if tutor has access to target user data
	return false
}

// UserCanCreate is the PHP UserPolicy::create: the user may create users
// when it holds user_create.
func UserCanCreate(ctx context.Context, user *models.User) (bool, error) {
	return can(ctx, user, string(PermissionUserCreate))
}

// UserCanUpdate is the PHP UserPolicy::update: the user may update the
// target when it holds user_update, or user_update_self and the target
// is the user itself.
func UserCanUpdate(ctx context.Context, user *models.User, target *User) (bool, error) {
	allowed, err := can(ctx, user, string(PermissionUserUpdate))
	if err != nil || allowed {
		return allowed, err
	}

	self, err := can(ctx, user, string(PermissionUserUpdateSelf))
	if err != nil {
		return false, err
	}

	return self && user.ID == target.ID, nil
}

// UserCanDelete is the PHP UserPolicy::delete: the user may delete the
// target when it holds user_delete, or user_delete_self and the target
// is the user itself.
func UserCanDelete(ctx context.Context, user *models.User, target *User) (bool, error) {
	allowed, err := can(ctx, user, string(PermissionUserDelete))
	if err != nil || allowed {
		return allowed, err
	}

	self, err := can(ctx, user, string(PermissionUserDeleteSelf))
	if err != nil {
		return false, err
	}

	return self && user.ID == target.ID, nil
}

// UserCanRestore is the PHP UserPolicy::restore: the user may restore
// the target when it holds user_manage.
func UserCanRestore(ctx context.Context, user *models.User, target *User) (bool, error) {
	return can(ctx, user, string(PermissionUserManage))
}

// UserCanForceDelete is the PHP UserPolicy::forceDelete: the user may
// permanently delete the target when it holds user_manage.
func UserCanForceDelete(ctx context.Context, user *models.User, target *User) (bool, error) {
	return can(ctx, user, string(PermissionUserManage))
}

// UserCanUpdateInterests is the PHP UserPolicy::updateInterests: the
// user may update the target's interests when it holds
// user-interest_update, or user-interest_update_self and the target is
// the user itself.
func UserCanUpdateInterests(ctx context.Context, user *models.User, target *User) (bool, error) {
	allowed, err := can(ctx, user, string(PermissionUserInterestUpdate))
	if err != nil || allowed {
		return allowed, err
	}

	self, err := can(ctx, user, string(PermissionUserInterestUpdateSelf))
	if err != nil {
		return false, err
	}

	return self && user.ID == target.ID, nil
}

// UserCanUpdateSettings is the PHP UserPolicy::updateSettings: the user
// may update the target's settings when it holds
// user-setting_update, or user-setting_update_self and the target is the
// user itself.
func UserCanUpdateSettings(ctx context.Context, user *models.User, target *User) (bool, error) {
	allowed, err := can(ctx, user, string(PermissionUserSettingUpdate))
	if err != nil || allowed {
		return allowed, err
	}

	self, err := can(ctx, user, string(PermissionUserSettingUpdateSelf))
	if err != nil {
		return false, err
	}

	return self && user.ID == target.ID, nil
}

// UserCanImpersonate is the PHP UserPolicy::impersonate: the user may
// impersonate another user when it holds user_impersonate.
func UserCanImpersonate(ctx context.Context, user *models.User) (bool, error) {
	return can(ctx, user, string(PermissionUserImpersonate))
}

// --- GroupPolicy -------------------------------------------------------------
//
// The port of api/packages/auth/src/Policies/GroupPolicy.php. The PHP
// policy carries restore and forceDelete methods beyond the ones the
// task inventory names; they are ported too. The checks that are a plain
// permission (create, update, delete, addMember, removeMember) are also
// expressible as permissions.Require middleware; the functions exist so
// the handlers can call them where the route carries no single
// permission.

// GroupCanViewAny is the PHP GroupPolicy::viewAny: the user may list
// groups when it holds user-group_list or user-group_list_self.
func GroupCanViewAny(ctx context.Context, user *models.User) (bool, error) {
	return anyCan(ctx, user, string(PermissionUserGroupList), string(PermissionUserGroupListSelf))
}

// GroupCanView is the PHP GroupPolicy::view: the user may read the group
// when it holds user-group_read, or user-group_read_self and the user is
// a member of the group (the PHP Group::belongsToUser).
func GroupCanView(ctx context.Context, user *models.User, group *Group) (bool, error) {
	allowed, err := can(ctx, user, string(PermissionUserGroupRead))
	if err != nil || allowed {
		return allowed, err
	}

	self, err := can(ctx, user, string(PermissionUserGroupReadSelf))
	if err != nil {
		return false, err
	}
	if !self {
		return false, nil
	}

	return group.BelongsToUser(ctx, user.ID)
}

// GroupCanCreate is the PHP GroupPolicy::create: the user may create
// groups when it holds user-group_create.
func GroupCanCreate(ctx context.Context, user *models.User) (bool, error) {
	return can(ctx, user, string(PermissionUserGroupCreate))
}

// GroupCanUpdate is the PHP GroupPolicy::update: the user may update the
// group when it holds user-group_update.
func GroupCanUpdate(ctx context.Context, user *models.User, group *Group) (bool, error) {
	return can(ctx, user, string(PermissionUserGroupUpdate))
}

// GroupCanDelete is the PHP GroupPolicy::delete: the user may delete the
// group when it holds user-group_delete.
func GroupCanDelete(ctx context.Context, user *models.User, group *Group) (bool, error) {
	return can(ctx, user, string(PermissionUserGroupDelete))
}

// GroupCanRestore is the PHP GroupPolicy::restore: the user may restore
// the group when it holds user-group_delete.
func GroupCanRestore(ctx context.Context, user *models.User, group *Group) (bool, error) {
	return can(ctx, user, string(PermissionUserGroupDelete))
}

// GroupCanForceDelete is the PHP GroupPolicy::forceDelete: the user may
// permanently delete the group when it holds user-group_delete.
func GroupCanForceDelete(ctx context.Context, user *models.User, group *Group) (bool, error) {
	return can(ctx, user, string(PermissionUserGroupDelete))
}

// GroupCanAddMember is the PHP GroupPolicy::addMember: the user may add
// members to the group when it holds user-group_member-add.
func GroupCanAddMember(ctx context.Context, user *models.User, group *Group) (bool, error) {
	return can(ctx, user, string(PermissionUserGroupMemberAdd))
}

// GroupCanRemoveMember is the PHP GroupPolicy::removeMember: the user
// may remove members from the group when it holds
// user-group_member-remove.
func GroupCanRemoveMember(ctx context.Context, user *models.User, group *Group) (bool, error) {
	return can(ctx, user, string(PermissionUserGroupMemberRemove))
}

// --- ApiTokenPolicy ----------------------------------------------------------
//
// The port of api/packages/auth/src/Policies/ApiTokenPolicy.php. Everyone
// manages their own scoped tokens; token_manage (admins) lists and
// revokes everybody's and reads the agent audit log. Whether a token may
// be used is decided by its scopes, not here. The PHP policy carries no
// view method — the task inventory names one; the port answers the PHP
// file.

// ApiTokenCanViewAny is the PHP ApiTokenPolicy::viewAny: every signed-in
// user lists their own tokens; the check needs no permission, so the
// function answers true and takes no parameters.
func ApiTokenCanViewAny() bool {
	return true
}

// ApiTokenCanCreate is the PHP ApiTokenPolicy::create: every signed-in
// user creates their own tokens; the check needs no permission, so the
// function answers true and takes no parameters.
func ApiTokenCanCreate() bool {
	return true
}

// ApiTokenCanManage is the PHP ApiTokenPolicy::manage: the user may list
// every user's tokens and read the agent audit log when it holds
// token_manage.
func ApiTokenCanManage(ctx context.Context, user *models.User) (bool, error) {
	return can(ctx, user, string(PermissionTokenManage))
}

// apiTokenOwned is the PHP ApiTokenPolicy::owns: whether the token the
// metadata belongs to is the user's. The PHP compares the stringified
// user ids and answers false when the token relation is null; the port
// answers false when the relation or its user id is nil. The caller
// loads the Token relation (the PHP lazily loads it).
func apiTokenOwned(user *models.User, meta *ApiTokenMeta) bool {
	return meta.Token != nil &&
		meta.Token.UserID != nil &&
		*meta.Token.UserID == user.ID
}

// ApiTokenCanDelete is the PHP ApiTokenPolicy::delete: the user may
// revoke the token when it owns it or holds token_manage.
func ApiTokenCanDelete(ctx context.Context, user *models.User, meta *ApiTokenMeta) (bool, error) {
	return apiTokenPolicyOwnsOrManage(ctx, user, meta)
}

// ApiTokenCanUpdate is the PHP ApiTokenPolicy::update: the user may
// change the token's per-minute rate limit when it owns it or holds
// token_manage.
func ApiTokenCanUpdate(ctx context.Context, user *models.User, meta *ApiTokenMeta) (bool, error) {
	return apiTokenPolicyOwnsOrManage(ctx, user, meta)
}

// ApiTokenCanViewUsage is the PHP ApiTokenPolicy::viewUsage: the user
// may read the token's usage counters when it owns it or holds
// token_manage.
func ApiTokenCanViewUsage(ctx context.Context, user *models.User, meta *ApiTokenMeta) (bool, error) {
	return apiTokenPolicyOwnsOrManage(ctx, user, meta)
}

// ApiTokenCanViewAudit is the PHP ApiTokenPolicy::viewAudit: the user
// may read the token's agent audit log when it owns it or holds
// token_manage.
func ApiTokenCanViewAudit(ctx context.Context, user *models.User, meta *ApiTokenMeta) (bool, error) {
	return apiTokenPolicyOwnsOrManage(ctx, user, meta)
}

// apiTokenPolicyOwnsOrManage is the PHP $this->owns($user, $meta) ||
// $this->manage($user) chain the ApiTokenPolicy's per-token methods run.
func apiTokenPolicyOwnsOrManage(ctx context.Context, user *models.User, meta *ApiTokenMeta) (bool, error) {
	if apiTokenOwned(user, meta) {
		return true, nil
	}

	return can(ctx, user, string(PermissionTokenManage))
}

// --- DeviceAuthorizationPolicy -----------------------------------------------
//
// The port of api/packages/auth/src/Policies/DeviceAuthorizationPolicy.php.
// Any signed-in user may approve or deny a pending device request for
// their own account: the resulting token belongs to the approver and is
// limited by the approver's own permissions. Whether a request can still
// be answered is the request's own state, not a role — the checks need
// neither the user nor a permission, so the functions take only the
// authorization.

// DeviceAuthorizationCanView is the PHP DeviceAuthorizationPolicy::view:
// the authorization may be read while it is pending and not expired.
func DeviceAuthorizationCanView(authorization *DeviceAuthorization) bool {
	return authorization.IsPending()
}

// DeviceAuthorizationCanApprove is the PHP DeviceAuthorizationPolicy::
// approve: the authorization may be approved while it is pending and not
// expired.
func DeviceAuthorizationCanApprove(authorization *DeviceAuthorization) bool {
	return authorization.IsPending()
}

// DeviceAuthorizationCanDeny is the PHP DeviceAuthorizationPolicy::deny:
// the authorization may be denied while it is pending and not expired.
func DeviceAuthorizationCanDeny(authorization *DeviceAuthorization) bool {
	return authorization.IsPending()
}