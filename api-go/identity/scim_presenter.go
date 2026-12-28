package identity

import (
	"context"
	"errors"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/auth"
)

// This file ports Ulams\Identity\Services\Scim\ScimPresenter
// (api/packages/identity/src/Services/Scim/ScimPresenter.php): it builds the
// SCIM representation of a user (with the groups and the manager the provider
// knows about) and of a group (with the members the provider provisioned).
// The PHP class carries methods; the Go port carries package-level functions
// named after them. The PHP queries the group_user pivot through DB::table
// and feeds the result to a whereIn subquery; the Go port reads the pivot
// ids first and filters with them, the framework having no lazy loading.

// ScimPresentUser is the Go port of ScimPresenter::user: the SCIM
// representation of a user, with the groups of this provider the user is in
// and the manager the provider knows about (the external id row's meta
// carries the manager's id).
func ScimPresentUser(ctx context.Context, provider *IdentityProvider, user *auth.User, ext *ExternalId, base string) (map[string]any, error) {
	var manager *auth.User
	if ext.Meta != nil {
		if managerID, ok := ext.Meta.V["manager"]; ok && managerID != nil {
			found, err := ScimUsers(provider).WhereEq("users.id", scimInt(managerID)).First(ctx)
			if err != nil {
				var notFound *db.NotFoundError
				if !errors.As(err, &notFound) {
					return nil, err
				}
			} else {
				manager = &found
			}
		}
	}

	groups, err := scimGroupsOf(ctx, provider, user)
	if err != nil {
		return nil, err
	}

	return UserToScim(user, ext, base, groups, manager), nil
}

// ScimPresentGroup is the Go port of ScimPresenter::group: the SCIM
// representation of a group, with the members of this provider in it, ordered
// by their id.
func ScimPresentGroup(ctx context.Context, provider *IdentityProvider, group *auth.Group, ext *ExternalId, base string) (map[string]any, error) {
	ids, err := model.Query[auth.GroupUser]().
		WhereEq("group_id", group.ID).
		Pluck[int64](ctx, "user_id")
	if err != nil {
		return nil, err
	}

	var members []ScimMemberRef
	if len(ids) > 0 {
		users, err := ScimUsers(provider).
			WhereIn("users.id", ids).
			OrderBy("users.id").
			Get(ctx)
		if err != nil {
			return nil, err
		}
		members = make([]ScimMemberRef, 0, len(users))
		for _, user := range users {
			members = append(members, ScimMemberRef{
				ID:   user.ID,
				Name: strings.TrimSpace(user.FirstName + " " + user.LastName),
			})
		}
	}

	return GroupToScim(group, ext, base, members), nil
}

// scimGroupsOf is the Go port of ScimPresenter::groupsOf: the groups of this
// provider the user is in, ordered by their id, as [id, name] pairs.
func scimGroupsOf(ctx context.Context, provider *IdentityProvider, user *auth.User) ([]ScimMemberRef, error) {
	ids, err := model.Query[auth.GroupUser]().
		WhereEq("user_id", user.ID).
		Pluck[int64](ctx, "group_id")
	if err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return nil, nil
	}

	groups, err := ScimGroups(provider).
		WhereIn("groups.id", ids).
		OrderBy("groups.id").
		Get(ctx)
	if err != nil {
		return nil, err
	}

	refs := make([]ScimMemberRef, 0, len(groups))
	for _, group := range groups {
		refs = append(refs, ScimMemberRef{ID: group.ID, Name: group.Name})
	}

	return refs, nil
}