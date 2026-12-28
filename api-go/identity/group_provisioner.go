package identity

import (
	"context"
	"strconv"
	"strings"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/auth"
	"app/compat"
)

// This file ports Ulams\Identity\Services\Scim\GroupProvisioner
// (api/packages/identity/src/Services/Scim/GroupProvisioner.php): the SCIM
// group writes. Every change goes through UserGroupService. A group a client
// creates is flagged as managed by it (an identity_external_ids row): only
// that provider sees it, and only the members that provider provisioned are
// shown, added or removed (members an administrator added by hand are never
// touched or revealed). A client never sees, renames, fills or deletes a group
// it did not create, and a display name already used by any other group is a
// 409. Members are users of the same provider; groups cannot be nested.
//
// The PHP class is a service the container injects; the Go port is a struct
// with a constructor.

// GroupProvisioner is the Go port of
// Ulams\Identity\Services\Scim\GroupProvisioner.
type GroupProvisioner struct {
	roles *GroupRoleMapper
}

// NewGroupProvisioner builds the group provisioner over the group-role
// mapper, the Go counterpart of the container's injection.
func NewGroupProvisioner() *GroupProvisioner {
	return &GroupProvisioner{roles: NewGroupRoleMapper()}
}

// Create is the Go port of GroupProvisioner::create: it provisions the group
// the parsed document describes, flags it as managed by the provider and adds
// its members. It answers the group and its external id row.
func (p *GroupProvisioner) Create(ctx context.Context, provider *IdentityProvider, in GroupParse) (auth.Group, ExternalId, error) {
	var resultGroup auth.Group
	var resultExt ExternalId

	err := db.Transaction(ctx, func(ctx context.Context) error {
		if err := p.assertFree(ctx, provider, in.DisplayName, in.ExternalID, nil, nil); err != nil {
			return err
		}

		members, err := p.resolveMembers(ctx, provider, in.Members)
		if err != nil {
			return err
		}

		group, err := auth.NewUserGroupService().Create(ctx, auth.NewUserGroupDto(in.DisplayName, false, nil))
		if err != nil {
			return err
		}

		ext := ExternalId{
			ProviderID:   provider.ID,
			ResourceType: ExternalIdGroup,
			LocalID:      group.ID,
			ExternalID:   in.ExternalID,
			Source:       "scim",
		}
		if err := model.Create(ctx, &ext); err != nil {
			return err
		}

		added, err := auth.NewUserGroupService().AddMembers(ctx, &group, members)
		if err != nil {
			return err
		}

		if err := p.resync(ctx, provider, members); err != nil {
			return err
		}

		if err := p.record(ctx, "scim.group_created", provider, &group, map[string]any{"members": added}); err != nil {
			return err
		}

		storedGroup, err := findGroupByID(ctx, group.ID)
		if err != nil {
			return err
		}
		storedExt, err := findExternalByID(ctx, ext.ID)
		if err != nil {
			return err
		}

		resultGroup = *storedGroup
		resultExt = *storedExt

		return nil
	})
	if err != nil {
		if db.IsUniqueViolation(err) {
			return auth.Group{}, ExternalId{}, ScimUniqueness("The displayName or externalId is already in use.")
		}

		return auth.Group{}, ExternalId{}, err
	}

	return resultGroup, resultExt, nil
}

// Update is the Go port of GroupProvisioner::update: PUT and PATCH. A null
// `members` (not sent) leaves the membership alone, so a replace that only
// renames cannot empty a group. It answers the refreshed group.
func (p *GroupProvisioner) Update(ctx context.Context, provider *IdentityProvider, group *auth.Group, ext *ExternalId, in GroupParse) (auth.Group, error) {
	var result auth.Group

	err := db.Transaction(ctx, func(ctx context.Context) error {
		if err := p.assertFree(ctx, provider, in.DisplayName, in.ExternalID, group, ext); err != nil {
			return err
		}

		changed := []string{}
		affected := []*auth.User{}

		if group.Name != in.DisplayName {
			updated, err := auth.NewUserGroupService().Update(ctx, group, auth.NewUserGroupDto(in.DisplayName, group.Registerable, group.ParentID))
			if err != nil {
				return err
			}
			*group = updated
			changed = append(changed, "displayName")
			// a different name can mean a different role mapping for everybody
			// in the group
			members, err := p.VisibleMembers(ctx, provider, group)
			if err != nil {
				return err
			}
			affected = members
		}

		if !scimPtrEqual(ext.ExternalID, in.ExternalID) {
			ext.ExternalID = in.ExternalID
			if err := model.Save(ctx, ext); err != nil {
				return err
			}
			changed = append(changed, "externalId")
		}

		if in.Members != nil {
			wanted, err := p.resolveMembers(ctx, provider, in.Members)
			if err != nil {
				return err
			}
			current, err := p.VisibleMembers(ctx, provider, group)
			if err != nil {
				return err
			}

			wantedIds := map[int64]bool{}
			for _, user := range wanted {
				wantedIds[user.ID] = true
			}
			currentIds := map[int64]bool{}
			for _, user := range current {
				currentIds[user.ID] = true
			}

			toAdd := make([]*auth.User, 0, len(wanted))
			for _, user := range wanted {
				if !currentIds[user.ID] {
					toAdd = append(toAdd, user)
				}
			}
			toRemove := make([]*auth.User, 0, len(current))
			for _, user := range current {
				if !wantedIds[user.ID] {
					toRemove = append(toRemove, user)
				}
			}

			added, err := auth.NewUserGroupService().AddMembers(ctx, group, toAdd)
			if err != nil {
				return err
			}
			removed, err := auth.NewUserGroupService().RemoveMembers(ctx, group, toRemove)
			if err != nil {
				return err
			}

			if added+removed > 0 {
				if err := p.record(ctx, "scim.group_members_changed", provider, group, map[string]any{"added": added, "removed": removed}); err != nil {
					return err
				}
				affected = append(affected, wanted...)
				affected = append(affected, current...)
			}
		}

		if len(changed) > 0 || len(affected) > 0 {
			now := date.Now(ctx)
			ext.UpdatedAt = now
			if _, err := model.Query[ExternalId]().
				WhereEq("id", ext.ID).
				Update(ctx, db.Values{"updated_at": now}); err != nil {
				return err
			}
		}

		if err := p.resync(ctx, provider, affected); err != nil {
			return err
		}

		if len(changed) > 0 {
			if err := p.record(ctx, "scim.group_updated", provider, group, map[string]any{"changed": changed}); err != nil {
				return err
			}
		}

		stored, err := findGroupByID(ctx, group.ID)
		if err != nil {
			return err
		}
		result = *stored

		return nil
	})
	if err != nil {
		if db.IsUniqueViolation(err) {
			return auth.Group{}, ScimUniqueness("The displayName or externalId is already in use.")
		}

		return auth.Group{}, err
	}

	return result, nil
}

// Delete is the Go port of GroupProvisioner::delete: DELETE /Groups/{id}. The
// group goes (soft delete, as in the admin API) and so does the access it
// gave; the people stay.
func (p *GroupProvisioner) Delete(ctx context.Context, provider *IdentityProvider, group *auth.Group, ext *ExternalId) error {
	return db.Transaction(ctx, func(ctx context.Context) error {
		members, err := p.VisibleMembers(ctx, provider, group)
		if err != nil {
			return err
		}

		if _, err := auth.NewUserGroupService().Delete(ctx, group); err != nil {
			return err
		}

		// The PHP ExternalId model carries no SoftDeletes trait, so
		// $ext->delete() is a hard delete.
		if _, err := model.Query[ExternalId]().
			WhereEq("id", ext.ID).
			Delete(ctx); err != nil {
			return err
		}

		if err := p.resync(ctx, provider, members); err != nil {
			return err
		}

		return p.record(ctx, "scim.group_deleted", provider, group, map[string]any{"members": len(members)})
	})
}

// LeaveAll is the Go port of GroupProvisioner::leaveAll: a user deprovisioned
// by DELETE leaves the groups this provider manages (and the roles they gave).
func (p *GroupProvisioner) LeaveAll(ctx context.Context, provider *IdentityProvider, user *auth.User) error {
	groupIDs, err := model.Query[auth.GroupUser]().
		WhereEq("user_id", user.ID).
		Pluck[int64](ctx, "group_id")
	if err != nil {
		return err
	}
	if len(groupIDs) == 0 {
		return nil
	}

	groups, err := ScimGroups(provider).
		WhereIn("groups.id", groupIDs).
		Get(ctx)
	if err != nil {
		return err
	}

	for i := range groups {
		if _, err := auth.NewUserGroupService().RemoveMembers(ctx, &groups[i], []*auth.User{user}); err != nil {
			return err
		}
	}

	if len(groups) > 0 {
		return p.roles.Sync(ctx, provider, user)
	}

	return nil
}

// VisibleMembers is the Go port of GroupProvisioner::visibleMembers: the
// members of the group that this provider provisioned.
func (p *GroupProvisioner) VisibleMembers(ctx context.Context, provider *IdentityProvider, group *auth.Group) ([]*auth.User, error) {
	memberIDs, err := model.Query[auth.GroupUser]().
		WhereEq("group_id", group.ID).
		Pluck[int64](ctx, "user_id")
	if err != nil {
		return nil, err
	}
	if len(memberIDs) == 0 {
		return nil, nil
	}

	users, err := ScimUsers(provider).
		WhereIn("users.id", memberIDs).
		Get(ctx)
	if err != nil {
		return nil, err
	}

	out := make([]*auth.User, 0, len(users))
	for i := range users {
		out = append(out, &users[i])
	}

	return out, nil
}

// resolveMembers is the Go port of GroupProvisioner::resolveMembers: the
// users the member ids name, in the order the ids came. An id that is not a
// user of this provider answers the invalidValue the PHP throws. The query
// uses the PHP intval of each id, the lookup the raw id, so an id with a
// leading zero is not a member (the PHP keyBy edge).
func (p *GroupProvisioner) resolveMembers(ctx context.Context, provider *IdentityProvider, ids []string) ([]*auth.User, error) {
	if len(ids) == 0 {
		return nil, nil
	}

	localIDs := make([]int64, 0, len(ids))
	for _, id := range ids {
		localIDs = append(localIDs, scimInt(id))
	}

	users, err := ScimUsers(provider).
		WhereIn("users.id", localIDs).
		Get(ctx)
	if err != nil {
		return nil, err
	}

	byKey := make(map[string]*auth.User, len(users))
	for i := range users {
		byKey[strconv.FormatInt(users[i].ID, 10)] = &users[i]
	}

	out := make([]*auth.User, 0, len(ids))
	for _, id := range ids {
		user, ok := byKey[id]
		if !ok {
			return nil, ScimInvalidValue("Member " + id + " is not a user of this identity provider.")
		}
		out = append(out, user)
	}

	return out, nil
}

// assertFree is the Go port of GroupProvisioner::assertFree: the display name
// is not used by any other group and the externalId is not used by another
// external id row of the provider.
func (p *GroupProvisioner) assertFree(ctx context.Context, provider *IdentityProvider, name string, externalID *string, self *auth.Group, selfExt *ExternalId) error {
	query := model.Query[auth.Group]().
		Scope(compat.NotDeleted[auth.Group]()).
		WhereRaw("LOWER(name) = ?", strings.ToLower(name))
	if self != nil {
		query = query.WhereNe("id", self.ID)
	}

	taken, err := query.Exists(ctx)
	if err != nil {
		return err
	}
	if taken {
		return ScimUniqueness("A group with this displayName already exists.")
	}

	if externalID != nil {
		byExternal := model.Query[ExternalId]().
			WhereEq("provider_id", provider.ID).
			WhereEq("resource_type", ExternalIdGroup).
			WhereEq("external_id", *externalID)
		if selfExt != nil {
			byExternal = byExternal.WhereNe("id", selfExt.ID)
		}

		extTaken, err := byExternal.Exists(ctx)
		if err != nil {
			return err
		}
		if extTaken {
			return ScimUniqueness("The externalId is already in use.")
		}
	}

	return nil
}

// resync is the Go port of GroupProvisioner::resync: every distinct user's
// roles are brought in line with the groups they are in.
func (p *GroupProvisioner) resync(ctx context.Context, provider *IdentityProvider, users []*auth.User) error {
	seen := map[int64]bool{}
	for _, user := range users {
		if seen[user.ID] {
			continue
		}
		seen[user.ID] = true

		refreshed, err := FindUser(ctx, user.ID)
		if err != nil {
			return err
		}
		if refreshed == nil {
			continue
		}

		if err := p.roles.Sync(ctx, provider, refreshed); err != nil {
			return err
		}
	}

	return nil
}

// record is the Go port of GroupProvisioner::record: one identity audit row
// with the scim actor.
func (p *GroupProvisioner) record(ctx context.Context, action string, provider *IdentityProvider, group *auth.Group, data map[string]any) error {
	actor := ActorScim
	subjectType := "group"
	subjectID := strconv.FormatInt(group.ID, 10)
	providerID := provider.ID
	_, err := Record(ctx, action, AuditContext{
		Actor:       &actor,
		ActorID:     provider.ScimUserID,
		ProviderID:  &providerID,
		SubjectType: &subjectType,
		SubjectID:   &subjectID,
		Data:        data,
	})

	return err
}

// findGroupByID answers the group with the id.
func findGroupByID(ctx context.Context, id int64) (*auth.Group, error) {
	group, err := model.Query[auth.Group]().
		WhereEq("id", id).
		First(ctx)
	if err != nil {
		return nil, err
	}

	return &group, nil
}