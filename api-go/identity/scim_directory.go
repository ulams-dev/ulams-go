package identity

import (
	"context"
	"errors"
	"regexp"
	"strconv"
	"unicode/utf8"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/auth"
	"app/compat"
)

// This file ports Ulams\Identity\Services\Scim\ScimDirectory
// (api/packages/identity/src/Services/Scim/ScimDirectory.php): what one
// provider's SCIM client can see — only the users and groups that provider
// provisioned (an external id row of that provider, not deprovisioned).
// Everything else in the academy, administrators included, is invisible to
// it and answers 404, so a SCIM token cannot read or change an account it did
// not create or adopt. The PHP class carries static methods; the Go port
// carries package-level functions named after them.

// scimIDPattern is the PHP preg_match('/^[0-9]{1,18}$/') the directory and
// the mappers use to recognise a local id: one to eighteen digits, which
// always fits an int64.
var scimIDPattern = regexp.MustCompile(`^[0-9]{1,18}$`)

// ScimUsers is the Go port of ScimDirectory::users: a query over the users
// this provider provisioned — the users with an external id row of the
// provider (of the user resource type, not deprovisioned). The join keeps
// only the users columns (the PHP select('users.*')); the soft-delete scope
// is the PHP User model's SoftDeletes trait, and the join conditions the PHP
// closure carries are equivalent in the WHERE of an inner join.
func ScimUsers(provider *IdentityProvider) *model.Builder[auth.User] {
	return model.Query[auth.User]().
		Join("identity_external_ids as x", "x.local_id", "=", "users.id").
		Scope(compat.NotDeleted[auth.User]()).
		WhereEq("x.provider_id", provider.ID).
		WhereEq("x.resource_type", ExternalIdUser).
		WhereNull("x.deleted_at")
}

// ScimGroups is the Go port of ScimDirectory::groups: a query over the groups
// this provider provisioned — the groups with an external id row of the
// provider (of the group resource type, not deprovisioned).
func ScimGroups(provider *IdentityProvider) *model.Builder[auth.Group] {
	return model.Query[auth.Group]().
		Join("identity_external_ids as x", "x.local_id", "=", "groups.id").
		Scope(compat.NotDeleted[auth.Group]()).
		WhereEq("x.provider_id", provider.ID).
		WhereEq("x.resource_type", ExternalIdGroup).
		WhereNull("x.deleted_at")
}

// ScimUser is the Go port of ScimDirectory::user: the user with the given id
// that this provider provisioned, with its external id row. An id that is
// not a local id, or a user the provider did not provision, answers the
// ScimError::notFound the PHP throws.
func ScimUser(ctx context.Context, provider *IdentityProvider, id string) (*auth.User, *ExternalId, error) {
	var user *auth.User
	if scimIDPattern.MatchString(id) {
		localID, err := strconv.ParseInt(id, 10, 64)
		if err == nil {
			found, err := ScimUsers(provider).WhereEq("users.id", localID).First(ctx)
			if err != nil {
				var notFound *db.NotFoundError
				if !errors.As(err, &notFound) {
					return nil, nil, err
				}
			} else {
				user = &found
			}
		}
	}
	if user == nil {
		return nil, nil, ScimNotFound("User", scimTruncate(id, 64))
	}

	ext, err := ScimExternal(ctx, provider, ExternalIdUser, user.ID)
	if err != nil {
		return nil, nil, err
	}

	return user, ext, nil
}

// ScimGroup is the Go port of ScimDirectory::group: the group with the given
// id that this provider provisioned, with its external id row. An id that is
// not a local id, or a group the provider did not provision, answers the
// ScimError::notFound the PHP throws.
func ScimGroup(ctx context.Context, provider *IdentityProvider, id string) (*auth.Group, *ExternalId, error) {
	var group *auth.Group
	if scimIDPattern.MatchString(id) {
		localID, err := strconv.ParseInt(id, 10, 64)
		if err == nil {
			found, err := ScimGroups(provider).WhereEq("groups.id", localID).First(ctx)
			if err != nil {
				var notFound *db.NotFoundError
				if !errors.As(err, &notFound) {
					return nil, nil, err
				}
			} else {
				group = &found
			}
		}
	}
	if group == nil {
		return nil, nil, ScimNotFound("Group", scimTruncate(id, 64))
	}

	ext, err := ScimExternal(ctx, provider, ExternalIdGroup, group.ID)
	if err != nil {
		return nil, nil, err
	}

	return group, ext, nil
}

// ScimExternal is the Go port of ScimDirectory::external: the external id row
// of the provider for one local resource. The PHP firstOrFail answers a
// ModelNotFoundException when no row matches; the framework's First answers
// the db.NotFoundError that renders as the same 404. Unlike the directory
// queries, the row is not filtered on deleted_at (the PHP ExternalId model
// carries no SoftDeletes trait): a deprovisioned resource keeps its row.
func ScimExternal(ctx context.Context, provider *IdentityProvider, resourceType string, localID int64) (*ExternalId, error) {
	ext, err := model.Query[ExternalId]().
		WhereEq("provider_id", provider.ID).
		WhereEq("resource_type", resourceType).
		WhereEq("local_id", localID).
		First(ctx)
	if err != nil {
		return nil, err
	}

	return &ext, nil
}

// scimTruncate is the Go port of the PHP mb_substr($id, 0, $max): the first
// max runes of the id, the length cap the notFound detail carries.
func scimTruncate(id string, max int) string {
	if utf8.RuneCountInString(id) <= max {
		return id
	}

	runes := []rune(id)

	return string(runes[:max])
}