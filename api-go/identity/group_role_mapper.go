package identity

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/auth"
	"app/core"
	"app/permissions"
)

// This file ports Ulams\Identity\Services\Scim\GroupRoleMapper
// (api/packages/identity/src/Services/Scim/GroupRoleMapper.php): the roles a
// SCIM group membership grants. The provider maps the display name of a group
// it manages to `student` or `tutor`; a member of such a group has the role
// for as long as they are a member. Only roles this mapping added are ever
// taken away again (a role the person had before stays), `admin` can never be
// mapped or touched, and every grant and revocation is an audit row.
//
// The PHP class is a service the container injects; the Go port is a struct
// with a constructor. The implementation lived in provider_service.go until
// task 101409 moved it here and exported it, the way the task names it.

// GroupRoleMappable are the roles the SCIM group mapping may grant or take
// away, the PHP GroupRoleMapper::MAPPABLE constant. admin can never be mapped
// or touched.
var GroupRoleMappable = []string{string(core.UserRoleStudent), string(core.UserRoleTutor)}

// GroupRoleMapper is the Go port of
// Ulams\Identity\Services\Scim\GroupRoleMapper.
type GroupRoleMapper struct{}

// NewGroupRoleMapper builds the group-role mapper, the Go counterpart of the
// container's injection.
func NewGroupRoleMapper() *GroupRoleMapper {
	return &GroupRoleMapper{}
}

// Sync is the Go port of GroupRoleMapper::sync: it brings the user's roles in
// line with the groups they are in at this provider. Only roles this mapping
// added are ever taken away again; admin is never mapped or touched; every
// grant and revocation is an audit row.
func (m *GroupRoleMapper) Sync(ctx context.Context, provider *IdentityProvider, user *auth.User) error {
	ext, err := model.Query[ExternalId]().
		WhereEq("provider_id", provider.ID).
		WhereEq("resource_type", ExternalIdUser).
		WhereEq("local_id", user.ID).
		First(ctx)
	if err != nil {
		var notFound *db.NotFoundError
		if errors.As(err, &notFound) {
			return nil
		}

		return err
	}

	// the mapping, narrowed to the mappable roles
	mapping := map[string]string{}
	if provider.ScimGroupRoles != nil {
		for name, role := range provider.ScimGroupRoles.V {
			if slices.Contains(GroupRoleMappable, role) {
				mapping[name] = role
			}
		}
	}

	// the roles the mapping granted before, narrowed to the mappable roles
	var trackedRaw []any
	meta := map[string]any{}
	if ext.Meta != nil {
		meta = ext.Meta.V
	}
	if value, ok := meta["mapped_roles"].([]any); ok {
		trackedRaw = value
	}
	tracked := make([]string, 0, len(trackedRaw))
	for _, raw := range trackedRaw {
		if role, ok := raw.(string); ok && slices.Contains(GroupRoleMappable, role) {
			tracked = append(tracked, role)
		}
	}

	if len(mapping) == 0 && len(tracked) == 0 {
		return nil
	}

	isAdmin, err := permissions.HasRole(ctx, &user.User, string(core.UserRoleAdmin))
	if err != nil {
		return err
	}
	if isAdmin {
		return nil
	}

	// the roles the user's group membership wants
	wantedSet := map[string]bool{}
	if len(mapping) > 0 {
		names, err := providerGroupNames(ctx, provider, user.ID)
		if err != nil {
			return err
		}
		for _, name := range names {
			if role, ok := mapping[strings.ToLower(name)]; ok {
				wantedSet[role] = true
			}
		}
	}
	wanted := make([]string, 0, len(wantedSet))
	for role := range wantedSet {
		wanted = append(wanted, role)
	}
	slices.Sort(wanted)

	current, err := userRoleNames(ctx, user.ID)
	if err != nil {
		return err
	}
	currentSet := setOfStrings(current)

	for _, role := range wanted {
		if !currentSet[role] {
			if err := permissions.Assign(ctx, &user.User, role); err != nil {
				return err
			}
			tracked = append(tracked, role)
			if err := recordGroupRoleAudit(ctx, "role.granted_by_mapping", provider, user, role); err != nil {
				return err
			}
		}
	}
	for _, role := range tracked {
		if !slices.Contains(wanted, role) && currentSet[role] {
			if err := permissions.Remove(ctx, &user.User, role); err != nil {
				return err
			}
			if err := recordGroupRoleAudit(ctx, "role.revoked_by_mapping", provider, user, role); err != nil {
				return err
			}
		}
	}

	// the tracked roles are narrowed to the wanted ones and stored back
	newTracked := make([]string, 0, len(tracked))
	seen := map[string]bool{}
	for _, role := range tracked {
		if wantedSet[role] && !seen[role] {
			seen[role] = true
			newTracked = append(newTracked, role)
		}
	}
	slices.Sort(newTracked)

	if !equalStrings(newTracked, trackedRawStrings(meta["mapped_roles"])) {
		roles := make([]any, 0, len(newTracked))
		for _, role := range newTracked {
			roles = append(roles, role)
		}
		meta["mapped_roles"] = roles
		ext.Meta = &db.JSON[map[string]any]{V: meta}
		if err := model.Save(ctx, &ext); err != nil {
			return err
		}
	}

	return nil
}

// ResyncProvider is the Go port of GroupRoleMapper::resyncProvider: after the
// mapping of a provider changed, every user it provisioned is brought in line
// with the groups they are in.
func (m *GroupRoleMapper) ResyncProvider(ctx context.Context, provider *IdentityProvider) error {
	rows, err := model.Query[ExternalId]().
		WhereEq("provider_id", provider.ID).
		WhereEq("resource_type", ExternalIdUser).
		WhereNull("deleted_at").
		Get(ctx)
	if err != nil {
		return err
	}

	for _, row := range rows {
		user, err := FindUser(ctx, row.LocalID)
		if err != nil {
			return err
		}
		if user != nil {
			if err := m.Sync(ctx, provider, user); err != nil {
				return err
			}
		}
	}

	return nil
}

// providerGroupNames answers the display names of the groups the user is in at
// this provider: the user's groups that are not deleted and that the provider
// manages (an external id of resource type group points at them). It is the Go
// counterpart of the PHP GroupRoleMapper::sync group query.
func providerGroupNames(ctx context.Context, provider *IdentityProvider, userID int64) ([]string, error) {
	userGroupIDs, err := model.Query[auth.GroupUser]().
		WhereEq("user_id", userID).
		Pluck[int64](ctx, "group_id")
	if err != nil {
		return nil, err
	}
	if len(userGroupIDs) == 0 {
		return nil, nil
	}

	providerGroupIDs, err := model.Query[ExternalId]().
		WhereEq("provider_id", provider.ID).
		WhereEq("resource_type", ExternalIdGroup).
		WhereNull("deleted_at").
		Pluck[int64](ctx, "local_id")
	if err != nil {
		return nil, err
	}
	if len(providerGroupIDs) == 0 {
		return nil, nil
	}

	providerSet := setOfInt64(providerGroupIDs)
	relevant := make([]int64, 0, len(userGroupIDs))
	for _, groupID := range userGroupIDs {
		if providerSet[groupID] {
			relevant = append(relevant, groupID)
		}
	}
	if len(relevant) == 0 {
		return nil, nil
	}

	return model.Query[auth.Group]().
		WhereIn("id", relevant).
		WhereNull("deleted_at").
		Pluck[string](ctx, "name")
}

// userRoleNames answers the names of the roles the user holds, on the api
// guard, the Go counterpart of the PHP getRoleNames.
func userRoleNames(ctx context.Context, userID int64) ([]string, error) {
	roleIDs, err := model.Query[permissions.ModelHasRole]().
		WhereEq("model_type", permissions.ModelType).
		WhereEq("model_id", userID).
		Pluck[int64](ctx, "role_id")
	if err != nil {
		return nil, err
	}
	if len(roleIDs) == 0 {
		return nil, nil
	}

	return model.Query[permissions.Role]().
		WhereIn("id", roleIDs).
		WhereEq("guard_name", permissions.Guard).
		Pluck[string](ctx, "name")
}

// recordGroupRoleAudit records a role.granted_by_mapping or
// role.revoked_by_mapping audit row, the PHP GroupRoleMapper::record.
func recordGroupRoleAudit(ctx context.Context, action string, provider *IdentityProvider, user *auth.User, role string) error {
	providerID := provider.ID
	subjectType := "user"
	subjectID := strconv.FormatInt(user.ID, 10)
	actor := ActorScim
	_, err := Record(ctx, action, AuditContext{
		Actor:       &actor,
		ActorID:     provider.ScimUserID,
		ProviderID:  &providerID,
		SubjectType: &subjectType,
		SubjectID:   &subjectID,
		Data:        map[string]any{"role": role},
	})

	return err
}