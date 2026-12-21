package permissions

import (
	"context"
	"sync"

	"go.laravel.com/model"

	"app/models"
)

// cacheKey is the context key the Require middleware stores the per-request
// cache under.
type cacheKey struct{}

// requestCache holds the permissions and roles loaded for each user during one
// request, so a request that checks several permissions queries the database
// once per user instead of once per check. The PHP side caches the same data
// in its cache store (Spatie's PermissionRegistrar); the Go port caches it for
// the request only, because a request is the unit the port's checks share.
type requestCache struct {
	mu     sync.Mutex
	byUser map[int64]*userData
}

// userData is what one user's checks loaded: the permission names the user
// holds and the role names the user holds, each nil until a check loads it.
type userData struct {
	permissions map[string]bool
	roles       map[string]bool
}

// withCache returns ctx carrying a fresh per-request cache. The Require
// middleware calls it so every request it guards shares one cache.
func withCache(ctx context.Context) context.Context {
	return context.WithValue(ctx, cacheKey{}, &requestCache{byUser: map[int64]*userData{}})
}

// cacheFrom returns the per-request cache ctx carries, or nil when the request
// did not install one; checks then query the database on every call.
func cacheFrom(ctx context.Context) *requestCache {
	cache, _ := ctx.Value(cacheKey{}).(*requestCache)

	return cache
}

// invalidate drops the user's cached data, so the next check in the same
// request loads it again. Assign, Remove, SyncRoles and GivePermission call
// it after they change the user's roles or permissions.
func invalidate(ctx context.Context, userID int64) {
	cache := cacheFrom(ctx)
	if cache == nil {
		return
	}

	cache.mu.Lock()
	delete(cache.byUser, userID)
	cache.mu.Unlock()
}

// Can reports whether user holds the named permission, directly or through a
// role, on the guard the PHP application uses (Guard). It is the Go shape of
// the PHP $user->can($permission) the policies call.
//
// The check reads the user's permissions through the request's cache when the
// Require middleware installed one, and queries the database directly
// otherwise.
func Can(ctx context.Context, user *models.User, permission string) (bool, error) {
	names, err := userPermissions(ctx, user)
	if err != nil {
		return false, err
	}

	return names[permission], nil
}

// HasRole reports whether user holds the named role on the Guard, the Go shape
// of the PHP $user->hasRole($role).
func HasRole(ctx context.Context, user *models.User, role string) (bool, error) {
	names, err := userRoles(ctx, user)
	if err != nil {
		return false, err
	}

	return names[role], nil
}

// userPermissions returns the set of permission names the user holds, loading
// and caching them on first use.
func userPermissions(ctx context.Context, user *models.User) (map[string]bool, error) {
	cache := cacheFrom(ctx)
	if cache == nil {
		return loadPermissions(ctx, user.ID)
	}

	cache.mu.Lock()
	defer cache.mu.Unlock()

	data := cache.byUser[user.ID]
	if data == nil {
		data = &userData{}
		cache.byUser[user.ID] = data
	}
	if data.permissions == nil {
		permissions, err := loadPermissions(ctx, user.ID)
		if err != nil {
			return nil, err
		}
		data.permissions = permissions
	}

	return data.permissions, nil
}

// userRoles returns the set of role names the user holds, loading and caching
// them on first use.
func userRoles(ctx context.Context, user *models.User) (map[string]bool, error) {
	cache := cacheFrom(ctx)
	if cache == nil {
		return loadRoles(ctx, user.ID)
	}

	cache.mu.Lock()
	defer cache.mu.Unlock()

	data := cache.byUser[user.ID]
	if data == nil {
		data = &userData{}
		cache.byUser[user.ID] = data
	}
	if data.roles == nil {
		roles, err := loadRoles(ctx, user.ID)
		if err != nil {
			return nil, err
		}
		data.roles = roles
	}

	return data.roles, nil
}

// loadPermissions reads the names of the permissions the user holds: the ones
// granted directly (model_has_permissions) and the ones the user's roles carry
// (model_has_roles through role_has_permissions), on the Guard.
func loadPermissions(ctx context.Context, userID int64) (map[string]bool, error) {
	roleIDs, err := model.Query[ModelHasRole]().
		WhereEq("model_type", ModelType).
		WhereEq("model_id", userID).
		Pluck[int64](ctx, "role_id")
	if err != nil {
		return nil, err
	}

	permissionIDs, err := model.Query[ModelHasPermission]().
		WhereEq("model_type", ModelType).
		WhereEq("model_id", userID).
		Pluck[int64](ctx, "permission_id")
	if err != nil {
		return nil, err
	}

	if len(roleIDs) > 0 {
		viaRoles, err := model.Query[RoleHasPermission]().
			WhereIn("role_id", roleIDs).
			Pluck[int64](ctx, "permission_id")
		if err != nil {
			return nil, err
		}
		permissionIDs = append(permissionIDs, viaRoles...)
	}

	if len(permissionIDs) == 0 {
		return map[string]bool{}, nil
	}

	names, err := model.Query[Permission]().
		WhereIn("id", permissionIDs).
		WhereEq("guard_name", Guard).
		Pluck[string](ctx, "name")
	if err != nil {
		return nil, err
	}

	return setOf(names), nil
}

// loadRoles reads the names of the roles the user holds, on the Guard.
func loadRoles(ctx context.Context, userID int64) (map[string]bool, error) {
	roleIDs, err := model.Query[ModelHasRole]().
		WhereEq("model_type", ModelType).
		WhereEq("model_id", userID).
		Pluck[int64](ctx, "role_id")
	if err != nil {
		return nil, err
	}

	if len(roleIDs) == 0 {
		return map[string]bool{}, nil
	}

	names, err := model.Query[Role]().
		WhereIn("id", roleIDs).
		WhereEq("guard_name", Guard).
		Pluck[string](ctx, "name")
	if err != nil {
		return nil, err
	}

	return setOf(names), nil
}

// setOf turns a list of names into the set the checks read.
func setOf(names []string) map[string]bool {
	set := make(map[string]bool, len(names))
	for _, name := range names {
		set[name] = true
	}

	return set
}