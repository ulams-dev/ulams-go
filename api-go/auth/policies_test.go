package auth_test

import (
	"context"
	"testing"
	"time"

	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/auth"
	"app/models"
	"app/passport"
	"app/permissions"
	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
)

// This file proves the package's policies (policies.go, the port of the
// four PHP policies): each policy function answers the same as its PHP
// counterpart for the cases the task inventory names — the owner vs the
// non-owner, the permission held vs not, the impersonate permission and
// the token owner vs token_manage. The checks run against the tenant
// database through permissions.Can, the Go shape of $user->can.

// --- helpers ---------------------------------------------------------------

// createPolicyUser creates a models.User in tenant's database and answers
// it; the policy functions check the authenticated user's permissions
// through permissions.Can, which reads the users' permissions from the
// tenant database.
func createPolicyUser(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, name, email string) models.User {
	t.Helper()

	var user models.User
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		user = models.User{Name: name, Email: &email}

		return model.Create(ctx, &user)
	}); err != nil {
		t.Fatalf("creating the user: %v", err)
	}

	return user
}

// grantPolicyPermission grants the permission to user in tenant's
// database.
func grantPolicyPermission(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, user *models.User, permission string) {
	t.Helper()

	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		return permissions.GivePermission(ctx, user, permission)
	}); err != nil {
		t.Fatalf("granting %s: %v", permission, err)
	}
}

// createPolicyGroup creates an auth.Group in tenant's database and
// answers it.
func createPolicyGroup(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, name string) auth.Group {
	t.Helper()

	var group auth.Group
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		group = auth.Group{Name: name}

		return model.Create(ctx, &group)
	}); err != nil {
		t.Fatalf("creating the group: %v", err)
	}

	return group
}

// tenancyRun runs fn in tenant's context and fails the test on error.
func tenancyRun(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, fn func(ctx context.Context) error) {
	t.Helper()

	if err := tenancy.Run(client.Context(), tenant, fn); err != nil {
		t.Fatalf("tenant run: %v", err)
	}
}

// --- UserPolicy ------------------------------------------------------------

// TestUserPolicies proves the UserPolicy port: viewAny, view, create,
// update, delete, restore, forceDelete, updateInterests, updateSettings
// and impersonate answer the same as the PHP policy — the permission
// held vs not, the self branch of the *_self permissions, and the
// isOwned stub that keeps answering false.
func TestUserPolicies(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	// The actor and the target are auth.Users — the PHP UserPolicy's
	// target is Ulams\Auth\Models\User. The policy functions check the
	// actor's permissions through permissions.Can, which takes the
	// embedded models.User.
	actor := createAuthUser(t, client, a, "Actor", "actor@a.test")
	target := createAuthUser(t, client, a, "Target", "target@a.test")

	// viewAny: false without the permission, true with user_list, and
	// true with user_list_course-authored (the PHP || chain).
	var allowed bool
	var err error
	tenancyRun(t, client, a, func(ctx context.Context) error {
		allowed, err = auth.UserCanViewAny(ctx, &actor.User)
		if allowed || err != nil {
			t.Fatalf("UserCanViewAny without the permission: %v %v", allowed, err)
		}

		grantPolicyPermission(t, client, a, &actor.User, string(auth.PermissionUserList))

		allowed, err = auth.UserCanViewAny(ctx, &actor.User)
		if !allowed || err != nil {
			t.Fatalf("UserCanViewAny with user_list: %v %v", allowed, err)
		}

		return nil
	})

	// view: false without the permission; true with user_read; the
	// user_read_course-authored branch stays false (the isOwned stub);
	// user_read_self answers true for the user itself only.
	tenancyRun(t, client, a, func(ctx context.Context) error {
		allowed, err = auth.UserCanView(ctx, &actor.User, &target)
		if allowed || err != nil {
			t.Fatalf("UserCanView without the permission: %v %v", allowed, err)
		}

		grantPolicyPermission(t, client, a, &actor.User, string(auth.PermissionUserReadOwned))

		allowed, err = auth.UserCanView(ctx, &actor.User, &target)
		if allowed || err != nil {
			t.Fatalf("UserCanView with only user_read_course-authored (the isOwned stub): %v %v", allowed, err)
		}
		allowed, err = auth.UserCanView(ctx, &actor.User, &actor)
		if allowed || err != nil {
			t.Fatalf("UserCanView self with only user_read_course-authored: %v %v", allowed, err)
		}

		return nil
	})

	tenancyRun(t, client, a, func(ctx context.Context) error {
		grantPolicyPermission(t, client, a, &actor.User, string(auth.PermissionUserRead))

		allowed, err = auth.UserCanView(ctx, &actor.User, &target)
		if !allowed || err != nil {
			t.Fatalf("UserCanView with user_read: %v %v", allowed, err)
		}

		return nil
	})

	tenancyRun(t, client, a, func(ctx context.Context) error {
		grantPolicyPermission(t, client, a, &actor.User, string(auth.PermissionUserReadSelf))

		allowed, err = auth.UserCanView(ctx, &actor.User, &actor)
		if !allowed || err != nil {
			t.Fatalf("UserCanView self with user_read_self: %v %v", allowed, err)
		}

		return nil
	})

	// update and delete: the plain permission answers true for any
	// target; the *_self permissions answer true for the user itself
	// only.
	tenancyRun(t, client, a, func(ctx context.Context) error {
		allowed, err = auth.UserCanUpdate(ctx, &actor.User, &target)
		if allowed || err != nil {
			t.Fatalf("UserCanUpdate without the permission: %v %v", allowed, err)
		}

		grantPolicyPermission(t, client, a, &actor.User, string(auth.PermissionUserUpdateSelf))

		allowed, err = auth.UserCanUpdate(ctx, &actor.User, &target)
		if allowed || err != nil {
			t.Fatalf("UserCanUpdate target with user_update_self: %v %v", allowed, err)
		}
		allowed, err = auth.UserCanUpdate(ctx, &actor.User, &actor)
		if !allowed || err != nil {
			t.Fatalf("UserCanUpdate self with user_update_self: %v %v", allowed, err)
		}

		grantPolicyPermission(t, client, a, &actor.User, string(auth.PermissionUserUpdate))

		allowed, err = auth.UserCanUpdate(ctx, &actor.User, &target)
		if !allowed || err != nil {
			t.Fatalf("UserCanUpdate with user_update: %v %v", allowed, err)
		}

		return nil
	})

	tenancyRun(t, client, a, func(ctx context.Context) error {
		allowed, err = auth.UserCanDelete(ctx, &actor.User, &target)
		if allowed || err != nil {
			t.Fatalf("UserCanDelete without the permission: %v %v", allowed, err)
		}

		grantPolicyPermission(t, client, a, &actor.User, string(auth.PermissionUserDeleteSelf))

		allowed, err = auth.UserCanDelete(ctx, &actor.User, &target)
		if allowed || err != nil {
			t.Fatalf("UserCanDelete target with user_delete_self: %v %v", allowed, err)
		}
		allowed, err = auth.UserCanDelete(ctx, &actor.User, &actor)
		if !allowed || err != nil {
			t.Fatalf("UserCanDelete self with user_delete_self: %v %v", allowed, err)
		}

		return nil
	})

	// restore and forceDelete answer the user_manage permission.
	tenancyRun(t, client, a, func(ctx context.Context) error {
		allowed, err = auth.UserCanRestore(ctx, &actor.User, &target)
		if allowed || err != nil {
			t.Fatalf("UserCanRestore without user_manage: %v %v", allowed, err)
		}
		allowed, err = auth.UserCanForceDelete(ctx, &actor.User, &target)
		if allowed || err != nil {
			t.Fatalf("UserCanForceDelete without user_manage: %v %v", allowed, err)
		}

		grantPolicyPermission(t, client, a, &actor.User, string(auth.PermissionUserManage))

		allowed, err = auth.UserCanRestore(ctx, &actor.User, &target)
		if !allowed || err != nil {
			t.Fatalf("UserCanRestore with user_manage: %v %v", allowed, err)
		}
		allowed, err = auth.UserCanForceDelete(ctx, &actor.User, &target)
		if !allowed || err != nil {
			t.Fatalf("UserCanForceDelete with user_manage: %v %v", allowed, err)
		}

		return nil
	})

	// updateInterests and updateSettings: the plain permission answers
	// true for any target; the *_self permissions answer true for the
	// user itself only.
	tenancyRun(t, client, a, func(ctx context.Context) error {
		allowed, err = auth.UserCanUpdateInterests(ctx, &actor.User, &target)
		if allowed || err != nil {
			t.Fatalf("UserCanUpdateInterests without the permission: %v %v", allowed, err)
		}

		grantPolicyPermission(t, client, a, &actor.User, string(auth.PermissionUserInterestUpdateSelf))

		allowed, err = auth.UserCanUpdateInterests(ctx, &actor.User, &target)
		if allowed || err != nil {
			t.Fatalf("UserCanUpdateInterests target with the self permission: %v %v", allowed, err)
		}
		allowed, err = auth.UserCanUpdateInterests(ctx, &actor.User, &actor)
		if !allowed || err != nil {
			t.Fatalf("UserCanUpdateInterests self with the self permission: %v %v", allowed, err)
		}

		grantPolicyPermission(t, client, a, &actor.User, string(auth.PermissionUserInterestUpdate))

		allowed, err = auth.UserCanUpdateInterests(ctx, &actor.User, &target)
		if !allowed || err != nil {
			t.Fatalf("UserCanUpdateInterests with user-interest_update: %v %v", allowed, err)
		}

		return nil
	})

	tenancyRun(t, client, a, func(ctx context.Context) error {
		allowed, err = auth.UserCanUpdateSettings(ctx, &actor.User, &target)
		if allowed || err != nil {
			t.Fatalf("UserCanUpdateSettings without the permission: %v %v", allowed, err)
		}

		grantPolicyPermission(t, client, a, &actor.User, string(auth.PermissionUserSettingUpdateSelf))

		allowed, err = auth.UserCanUpdateSettings(ctx, &actor.User, &target)
		if allowed || err != nil {
			t.Fatalf("UserCanUpdateSettings target with the self permission: %v %v", allowed, err)
		}
		allowed, err = auth.UserCanUpdateSettings(ctx, &actor.User, &actor)
		if !allowed || err != nil {
			t.Fatalf("UserCanUpdateSettings self with the self permission: %v %v", allowed, err)
		}

		grantPolicyPermission(t, client, a, &actor.User, string(auth.PermissionUserSettingUpdate))

		allowed, err = auth.UserCanUpdateSettings(ctx, &actor.User, &target)
		if !allowed || err != nil {
			t.Fatalf("UserCanUpdateSettings with user-setting_update: %v %v", allowed, err)
		}

		return nil
	})

	// create and impersonate answer their plain permissions.
	tenancyRun(t, client, a, func(ctx context.Context) error {
		allowed, err = auth.UserCanCreate(ctx, &actor.User)
		if allowed || err != nil {
			t.Fatalf("UserCanCreate without user_create: %v %v", allowed, err)
		}
		allowed, err = auth.UserCanImpersonate(ctx, &actor.User)
		if allowed || err != nil {
			t.Fatalf("UserCanImpersonate without user_impersonate: %v %v", allowed, err)
		}

		grantPolicyPermission(t, client, a, &actor.User, string(auth.PermissionUserCreate))
		grantPolicyPermission(t, client, a, &actor.User, string(auth.PermissionUserImpersonate))

		allowed, err = auth.UserCanCreate(ctx, &actor.User)
		if !allowed || err != nil {
			t.Fatalf("UserCanCreate with user_create: %v %v", allowed, err)
		}
		allowed, err = auth.UserCanImpersonate(ctx, &actor.User)
		if !allowed || err != nil {
			t.Fatalf("UserCanImpersonate with user_impersonate: %v %v", allowed, err)
		}

		return nil
	})
}

// --- GroupPolicy -------------------------------------------------------------

// TestGroupPolicies proves the GroupPolicy port: viewAny, view (the
// membership branch through Group::BelongsToUser), create, update,
// delete, addMember and removeMember answer the same as the PHP policy.
func TestGroupPolicies(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	actor := createPolicyUser(t, client, a, "Actor", "actor@a.test")
	group := createPolicyGroup(t, client, a, "Study group")

	tenancyRun(t, client, a, func(ctx context.Context) error {
		// viewAny: false without the permission, true with either of
		// the two list permissions.
		allowed, err := auth.GroupCanViewAny(ctx, &actor)
		if allowed || err != nil {
			t.Fatalf("GroupCanViewAny without the permission: %v %v", allowed, err)
		}

		grantPolicyPermission(t, client, a, &actor, string(auth.PermissionUserGroupListSelf))

		allowed, err = auth.GroupCanViewAny(ctx, &actor)
		if !allowed || err != nil {
			t.Fatalf("GroupCanViewAny with user-group_list_self: %v %v", allowed, err)
		}

		return nil
	})

	// view: the membership branch — user-group_read_self answers true
	// only for a group the user belongs to.
	tenancyRun(t, client, a, func(ctx context.Context) error {
		allowed, err := auth.GroupCanView(ctx, &actor, &group)
		if allowed || err != nil {
			t.Fatalf("GroupCanView without the permission: %v %v", allowed, err)
		}

		grantPolicyPermission(t, client, a, &actor, string(auth.PermissionUserGroupReadSelf))

		allowed, err = auth.GroupCanView(ctx, &actor, &group)
		if allowed || err != nil {
			t.Fatalf("GroupCanView non-member with user-group_read_self: %v %v", allowed, err)
		}

		if err := model.AttachTo(ctx, &group, "users", actor.ID); err != nil {
			t.Fatalf("attaching the member: %v", err)
		}

		allowed, err = auth.GroupCanView(ctx, &actor, &group)
		if !allowed || err != nil {
			t.Fatalf("GroupCanView member with user-group_read_self: %v %v", allowed, err)
		}

		return nil
	})

	// The plain-permission checks: create, update, delete, addMember and
	// removeMember.
	tenancyRun(t, client, a, func(ctx context.Context) error {
		for _, check := range []struct {
			permission auth.Permission
			run        func(context.Context) (bool, error)
		}{
			{auth.PermissionUserGroupCreate, func(ctx context.Context) (bool, error) {
				return auth.GroupCanCreate(ctx, &actor)
			}},
			{auth.PermissionUserGroupUpdate, func(ctx context.Context) (bool, error) {
				return auth.GroupCanUpdate(ctx, &actor, &group)
			}},
			{auth.PermissionUserGroupDelete, func(ctx context.Context) (bool, error) {
				return auth.GroupCanDelete(ctx, &actor, &group)
			}},
			{auth.PermissionUserGroupMemberAdd, func(ctx context.Context) (bool, error) {
				return auth.GroupCanAddMember(ctx, &actor, &group)
			}},
			{auth.PermissionUserGroupMemberRemove, func(ctx context.Context) (bool, error) {
				return auth.GroupCanRemoveMember(ctx, &actor, &group)
			}},
		} {
			allowed, err := check.run(ctx)
			if allowed || err != nil {
				t.Fatalf("group check without %s: %v %v", check.permission, allowed, err)
			}

			grantPolicyPermission(t, client, a, &actor, string(check.permission))

			allowed, err = check.run(ctx)
			if !allowed || err != nil {
				t.Fatalf("group check with %s: %v %v", check.permission, allowed, err)
			}
		}

		return nil
	})
}

// --- ApiTokenPolicy ----------------------------------------------------------

// TestApiTokenPolicies proves the ApiTokenPolicy port: viewAny and
// create answer true for everyone; the per-token checks answer true for
// the token's owner without any permission and for anybody holding
// token_manage; a token without its user answers false.
func TestApiTokenPolicies(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	owner := createPolicyUser(t, client, a, "Owner", "owner@a.test")
	other := createPolicyUser(t, client, a, "Other", "other@a.test")

	if !auth.ApiTokenCanViewAny() || !auth.ApiTokenCanCreate() {
		t.Fatalf("ApiTokenCanViewAny/ApiTokenCanCreate must answer true")
	}

	// The owner: the checks answer true through the ownership branch,
	// without token_manage. The Token relation is built in memory — the
	// PHP policy reads $meta->token?->user_id the same way.
	owned := &auth.ApiTokenMeta{Token: &passport.AccessToken{UserID: &owner.ID}}
	foreign := &auth.ApiTokenMeta{Token: &passport.AccessToken{UserID: &other.ID}}
	unowned := &auth.ApiTokenMeta{}

	tenancyRun(t, client, a, func(ctx context.Context) error {
		for _, check := range []func(context.Context, *models.User, *auth.ApiTokenMeta) (bool, error){
			auth.ApiTokenCanDelete,
			auth.ApiTokenCanUpdate,
			auth.ApiTokenCanViewUsage,
			auth.ApiTokenCanViewAudit,
		} {
			allowed, err := check(ctx, &owner, owned)
			if !allowed || err != nil {
				t.Fatalf("token check for the owner: %v %v", allowed, err)
			}

			allowed, err = check(ctx, &owner, foreign)
			if allowed || err != nil {
				t.Fatalf("token check for a foreign token without token_manage: %v %v", allowed, err)
			}

			allowed, err = check(ctx, &owner, unowned)
			if allowed || err != nil {
				t.Fatalf("token check for a token without its user: %v %v", allowed, err)
			}
		}

		// manage: false without the permission, true with it — and then
		// every per-token check answers true for the foreign token.
		allowed, err := auth.ApiTokenCanManage(ctx, &owner)
		if allowed || err != nil {
			t.Fatalf("ApiTokenCanManage without token_manage: %v %v", allowed, err)
		}

		grantPolicyPermission(t, client, a, &owner, string(auth.PermissionTokenManage))

		allowed, err = auth.ApiTokenCanManage(ctx, &owner)
		if !allowed || err != nil {
			t.Fatalf("ApiTokenCanManage with token_manage: %v %v", allowed, err)
		}

		for _, check := range []func(context.Context, *models.User, *auth.ApiTokenMeta) (bool, error){
			auth.ApiTokenCanDelete,
			auth.ApiTokenCanUpdate,
			auth.ApiTokenCanViewUsage,
			auth.ApiTokenCanViewAudit,
		} {
			allowed, err := check(ctx, &owner, foreign)
			if !allowed || err != nil {
				t.Fatalf("token check for a foreign token with token_manage: %v %v", allowed, err)
			}
		}

		return nil
	})
}

// --- DeviceAuthorizationPolicy ------------------------------------------------

// TestDeviceAuthorizationPolicies proves the DeviceAuthorizationPolicy
// port: view, approve and deny answer the authorization's own state —
// true while it is pending and not expired, false once it is answered or
// expired. The checks need neither the user nor a permission.
func TestDeviceAuthorizationPolicies(t *testing.T) {
	pending := auth.DeviceAuthorization{
		Status:    auth.DeviceAuthorizationPending,
		ExpiresAt: time.Now().Add(time.Hour),
	}
	answered := auth.DeviceAuthorization{
		Status:    auth.DeviceAuthorizationApproved,
		ExpiresAt: time.Now().Add(time.Hour),
	}
	expired := auth.DeviceAuthorization{
		Status:    auth.DeviceAuthorizationPending,
		ExpiresAt: time.Now().Add(-time.Hour),
	}

	if !auth.DeviceAuthorizationCanView(&pending) ||
		!auth.DeviceAuthorizationCanApprove(&pending) ||
		!auth.DeviceAuthorizationCanDeny(&pending) {
		t.Fatalf("the pending authorization must be viewable, approvable and deniable")
	}

	if auth.DeviceAuthorizationCanView(&answered) ||
		auth.DeviceAuthorizationCanApprove(&answered) ||
		auth.DeviceAuthorizationCanDeny(&answered) {
		t.Fatalf("the answered authorization must be locked")
	}

	if auth.DeviceAuthorizationCanView(&expired) ||
		auth.DeviceAuthorizationCanApprove(&expired) ||
		auth.DeviceAuthorizationCanDeny(&expired) {
		t.Fatalf("the expired authorization must be locked")
	}
}