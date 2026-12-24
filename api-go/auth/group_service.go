package auth

import (
	"context"
	"encoding/json"
	"net/url"
	"strconv"

	"go.laravel.com/event"
	"go.laravel.com/model"
	"go.laravel.com/pagination"

	"app/compat"
	"app/core"
)

// This file ports Ulams\Auth\Services\UserGroupService
// (api/packages/auth/src/Services/UserGroupService.php), the group service
// the HTTP handlers call: the group CRUD, the member attach and detach with
// the UserAddedToGroup/UserRemovedFromGroup events, the bulk variants, the
// registration flows and the criteria-driven group listing. The PHP service
// takes the UserGroupRepositoryContract by injection; the Go port holds the
// package's UserGroupRepository. Every function takes context.Context first,
// so the tenant's database flows through. See
// port/packages/auth/deviations.md.

// UserGroupService is the Go port of Ulams\Auth\Services\UserGroupService.
type UserGroupService struct {
	repo *UserGroupRepository
}

// NewUserGroupService builds the group service over the package's group
// repository, the Go counterpart of the container's injection.
func NewUserGroupService() *UserGroupService {
	return &UserGroupService{repo: NewUserGroupRepository()}
}

// Create is the Go port of UserGroupService::create: it stores the group the
// DTO describes and answers it.
func (s *UserGroupService) Create(ctx context.Context, dto UserGroupDto) (Group, error) {
	return s.repo.Create(ctx, dto.attributes())
}

// Update is the Go port of UserGroupService::update: it writes the DTO's
// attributes onto the group and answers the refreshed row, the PHP
// $group->refresh().
func (s *UserGroupService) Update(ctx context.Context, group *Group, dto UserGroupDto) (Group, error) {
	return s.repo.Update(ctx, dto.attributes(), group.ID)
}

// Delete is the Go port of UserGroupService::delete: it removes the group —
// the PHP Group soft-deletes, so the repository stamps deleted_at — and
// answers whether a row was removed.
func (s *UserGroupService) Delete(ctx context.Context, group *Group) (bool, error) {
	return s.repo.Delete(ctx, group.ID)
}

// AddMember is the Go port of UserGroupService::addMember: it attaches the
// user to the group, dispatches UserAddedToGroup and answers the group's
// members, the PHP $group->refresh()->users. The framework has no lazy
// loading, so the port reads the users relation back.
func (s *UserGroupService) AddMember(ctx context.Context, group *Group, user *User) ([]User, error) {
	if err := model.AttachTo(ctx, group, "users", user.ID); err != nil {
		return nil, err
	}

	event.Dispatch(ctx, UserAddedToGroup{User: user.User})

	return s.members(ctx, group)
}

// AddMembers is the Go port of UserGroupService::addMembers: it attaches
// several users at once — the PHP syncWithoutDetaching — and dispatches
// UserAddedToGroup for each user that was added, answering how many were
// added. Members already in the group stay and fire no event.
func (s *UserGroupService) AddMembers(ctx context.Context, group *Group, users []*User) (int, error) {
	byId, ids := usersById(users)
	if len(ids) == 0 {
		return 0, nil
	}

	changes, err := model.AttachMissingTo(ctx, group, "users", ids...)
	if err != nil {
		return 0, err
	}

	for _, id := range changes.Attached {
		event.Dispatch(ctx, UserAddedToGroup{User: byId[id].User})
	}

	return len(changes.Attached), nil
}

// RemoveMembers is the Go port of UserGroupService::removeMembers: it
// detaches several users at once and dispatches UserRemovedFromGroup for
// each user that was a member, answering how many were removed. The PHP
// version reads the present members through the users relation, which
// excludes the soft-deleted users; the port reads the relation back the same
// way.
func (s *UserGroupService) RemoveMembers(ctx context.Context, group *Group, users []*User) (int, error) {
	byId, ids := usersById(users)
	if len(ids) == 0 {
		return 0, nil
	}

	members, err := s.members(ctx, group)
	if err != nil {
		return 0, err
	}

	present := make([]int64, 0, len(members))
	for _, member := range members {
		if _, ok := byId[member.ID]; ok {
			present = append(present, member.ID)
		}
	}

	if len(present) > 0 {
		if _, err := model.DetachFrom(ctx, group, "users", present...); err != nil {
			return 0, err
		}
	}

	for _, id := range present {
		event.Dispatch(ctx, UserRemovedFromGroup{User: byId[id].User})
	}

	return len(present), nil
}

// AddMemberToMultipleGroups is the Go port of
// UserGroupService::addMemberToMultipleGroups: it adds the user to every
// group of the list. The PHP list carries group ids or Group instances; the
// Go port takes []any and resolves each entry the same way — a numeric entry
// resolves through the repository (a missing group is skipped), a Group is
// used as it is, and anything else is skipped.
func (s *UserGroupService) AddMemberToMultipleGroups(ctx context.Context, groups []any, user *User) error {
	for _, entry := range groups {
		group, err := s.resolveGroup(ctx, entry)
		if err != nil {
			return err
		}

		if group == nil {
			continue
		}

		if _, err := s.AddMember(ctx, group, user); err != nil {
			return err
		}
	}

	return nil
}

// RegisterMemberToMultipleGroups is the Go port of
// UserGroupService::registerMemberToMultipleGroups: it adds the user to
// every registerable group of the list, the registration flow's variant of
// AddMemberToMultipleGroups.
func (s *UserGroupService) RegisterMemberToMultipleGroups(ctx context.Context, groups []any, user *User) error {
	for _, entry := range groups {
		group, err := s.resolveGroup(ctx, entry)
		if err != nil {
			return err
		}

		if group == nil {
			continue
		}

		if _, err := s.AddMemberIfGroupIsRegisterable(ctx, group, user); err != nil {
			return err
		}
	}

	return nil
}

// AddMemberIfGroupIsRegisterable is the Go port of
// UserGroupService::addMemberIfGroupIsRegisterable: it adds the user to the
// group when the group is registerable and answers whether it did.
func (s *UserGroupService) AddMemberIfGroupIsRegisterable(ctx context.Context, group *Group, user *User) (bool, error) {
	if !group.Registerable {
		return false, nil
	}

	if _, err := s.AddMember(ctx, group, user); err != nil {
		return false, err
	}

	return true, nil
}

// RemoveMember is the Go port of UserGroupService::removeMember: it
// detaches the user from the group, dispatches UserRemovedFromGroup and
// answers the group's remaining members.
func (s *UserGroupService) RemoveMember(ctx context.Context, group *Group, user *User) ([]User, error) {
	if _, err := model.DetachFrom(ctx, group, "users", user.ID); err != nil {
		return nil, err
	}

	event.Dispatch(ctx, UserRemovedFromGroup{User: user.User})

	return s.members(ctx, group)
}

// SearchAndPaginate is the Go port of UserGroupService::searchAndPaginate:
// one page of the groups the criteria match, with the children relation
// eager-loaded and the appends carried into the paginator's page URLs. A
// perPage or page of -1 answers the whole collection, the PHP
// paginate($query->count()) branch. The orderDto orders the query through
// the repository's OrderBy when it is not nil.
func (s *UserGroupService) SearchAndPaginate(ctx context.Context, criteria core.CriteriaDto[Group], appends url.Values, perPage, page int, orderDto *core.OrderDto) (*pagination.Paginator[Group], error) {
	q := s.repo.QueryWithAppliedCriteria(criteria.Criteria).
		With("children")

	if orderDto != nil {
		q = s.repo.OrderBy(q, *orderDto)
	}

	if perPage == -1 || page == -1 {
		total, err := q.Count(ctx)
		if err != nil {
			return nil, err
		}

		paginator, err := q.Paginate(ctx, pagination.Page{Number: 1, Size: int(total)})
		if err != nil {
			return nil, err
		}

		return paginator.Appends(appends), nil
	}

	paginator, err := q.Paginate(ctx, pagination.Page{Number: page, Size: perPage})
	if err != nil {
		return nil, err
	}

	return paginator.Appends(appends), nil
}

// GetRegisterableGroups is the Go port of UserGroupService::
// getRegisterableGroups: every registerable group, the PHP
// EqualCriterion('registerable', true) query.
func (s *UserGroupService) GetRegisterableGroups(ctx context.Context) ([]Group, error) {
	return s.repo.QueryWithAppliedCriteria([]core.Criterion[Group]{
		core.NewEqualCriterion[Group]("registerable", true),
	}).Get(ctx)
}

// resolveGroup answers the group a list entry names: a Group is used as it
// is, a numeric entry resolves through the repository (nil for a missing
// group, the PHP find answering null), and anything else answers nil — the
// PHP skips an entry that is neither numeric nor a Group.
func (s *UserGroupService) resolveGroup(ctx context.Context, entry any) (*Group, error) {
	switch typed := entry.(type) {
	case *Group:
		return typed, nil
	case Group:
		return &typed, nil
	}

	id, ok := numericGroupId(entry)
	if !ok {
		return nil, nil
	}

	return s.repo.Find(ctx, id)
}

// numericGroupId answers the integer a list entry carries, the Go counterpart
// of the PHP is_numeric check: the integer kinds, the floats JSON decodes
// ids into, a json.Number and a numeric string.
func numericGroupId(entry any) (int64, bool) {
	switch typed := entry.(type) {
	case int:
		return int64(typed), true
	case int32:
		return int64(typed), true
	case int64:
		return typed, true
	case float32:
		return int64(typed), true
	case float64:
		return int64(typed), true
	case json.Number:
		if id, err := typed.Int64(); err == nil {
			return id, true
		}
	case string:
		if id, err := strconv.ParseInt(typed, 10, 64); err == nil {
			return id, true
		}
	}

	return 0, false
}

// members answers the group's members, the PHP $group->refresh()->users: the
// users of the group through the pivot. The PHP relation query excludes the
// soft-deleted users the way Eloquent's SoftDeletes trait does; the port
// carries the scope.
func (s *UserGroupService) members(ctx context.Context, group *Group) ([]User, error) {
	return model.Related[User](group, "users").
		Scope(compat.NotDeleted[User]()).
		Get(ctx)
}

// usersById indexes the users by their key and answers the index with the
// keys in first-seen order, the Go counterpart of the PHP $byId map and
// array_keys($byId). A repeated user keeps the last instance the way the PHP
// map assignment does, and appears once in the keys.
func usersById(users []*User) (map[int64]*User, []int64) {
	byId := make(map[int64]*User, len(users))
	ids := make([]int64, 0, len(users))

	for _, user := range users {
		if _, seen := byId[user.ID]; !seen {
			ids = append(ids, user.ID)
		}

		byId[user.ID] = user
	}

	return byId, ids
}