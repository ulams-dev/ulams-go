package auth

import (
	"context"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/validation"
	"go.laravel.com/web"

	"app/compat"
	"app/models"
	"app/passport"
)

// This file ports the auth package's token-refresh and registerable-groups
// handlers (task 101317): AuthApiController@refresh and
// @registerableGroups (api/packages/auth/src/Http/Controllers/
// AuthApiController.php), with the RefreshTokenRequest's rules and the
// UserGroupResource's JSON shape. Each handler is a
// func(r *web.Request) *web.Response the routes register (routes.go); the
// responses go through the compat envelopes with the PHP messages and status
// codes. See port/packages/auth/deviations.md.

// --- GET api/auth/refresh ----------------------------------------------------

// RefreshTokenRequest is the input RefreshTokenRequest validates into, the
// Go counterpart of Ulams\Auth\Http\Requests\RefreshTokenRequest: the PHP
// request carries no rules (rules() returns an empty array) and its
// authorize() admits only a signed-in user. The struct carries no fields;
// the handler runs the validation step the PHP FormRequest does and answers
// the authorize() 403 for a guest.
type RefreshTokenRequest struct{}

// Rules validates the input the way RefreshTokenRequest::rules does: no
// rules, the empty array the PHP request returns.
func (f *RefreshTokenRequest) Rules() validation.Rules {
	return validation.For(f)
}

// Refresh answers GET api/auth/refresh, the Go port of
// AuthApiController@refresh: it mints a new token for the signed-in user —
// the remember-me flag inferred from the current token's lifetime — and
// answers the login resource behind the PHP success envelope. The route
// sits behind the auth:api guard (routes.go), so the request always carries
// an authenticated user and a bearer token.
func Refresh(r *web.Request) *web.Response {
	// The PHP RefreshTokenRequest::authorize() admits only a signed-in
	// user; the route's auth:api guard already answers 401 for a guest, so
	// this check never fires in practice, but it keeps the port faithful.
	if r.User[models.User]() == nil {
		return unauthorized()
	}

	if _, err := r.Validate[RefreshTokenRequest](); err != nil {
		return web.Fail(err)
	}

	// The PHP $user->token() reads the request's current access token; the
	// port resolves the bearer token's jti to its oauth_access_tokens row
	// and passes it to the service, which infers the remember-me flag from
	// the token's lifetime (see port/packages/auth/deviations.md). A token
	// without a jti — one the guard accepted but carries no claim — leaves
	// the service no current token, and it infers no remember-me.
	var current *passport.AccessToken
	if jti := jwtClaim(r.BearerToken(), "jti"); jti != "" {
		row, err := model.Find[passport.AccessToken](r, jti)
		if err != nil {
			return web.Fail(err)
		}

		current = &row
	}

	user := r.User[models.User]()
	authService := NewAuthService()
	issued, err := authService.RefreshToken(r, &User{User: *user}, current)
	if err != nil {
		return web.Fail(err)
	}

	return compat.OK(newLoginResource(issued), compat.T(r.Context(), "Token refreshed", nil))
}

// --- GET api/auth/registerable-groups ----------------------------------------

// RegisterableGroups answers GET api/auth/registerable-groups, the Go port
// of AuthApiController@registerableGroups: the public list of the groups
// carrying the registerable flag, each as the UserGroupResource renders it.
// The route carries no auth middleware (routes.go), so a guest sees the
// list. The PHP sendResponseForResource answers a Collection through the
// plain success envelope — the items under data, no meta key.
func RegisterableGroups(r *web.Request) *web.Response {
	groupService := NewUserGroupService()
	groups, err := groupService.GetRegisterableGroups(r)
	if err != nil {
		return web.Fail(err)
	}

	// The empty slice keeps the data key in the envelope the way PHP keeps
	// an empty array (sendResponse adds data for anything but null).
	resources := make([]map[string]any, 0, len(groups))
	for _, group := range groups {
		resource, err := newUserGroupResource(r, group)
		if err != nil {
			return web.Fail(err)
		}

		resources = append(resources, resource)
	}

	return compat.OK(resources, compat.T(r.Context(), "Registerable groups list", nil))
}

// newUserGroupResource is the Go port of UserGroupResource::toArray
// (api/packages/auth/src/Http/Resources/UserGroupResource.php): the group's
// id, name, parent_id, registerable flag and the name_with_breadcrumbs
// accessor. The PHP accessor lazy-loads the parent relation up the chain;
// the framework has no lazy loading, so the port loads the ancestors before
// rendering (loadParentChain).
func newUserGroupResource(ctx context.Context, group Group) (map[string]any, error) {
	if err := loadParentChain(ctx, &group); err != nil {
		return nil, err
	}

	return map[string]any{
		"id":                    group.ID,
		"name":                  group.Name,
		"parent_id":             group.ParentID,
		"registerable":          group.Registerable,
		"name_with_breadcrumbs": group.NameWithBreadcrumbs(),
	}, nil
}

// loadParentChain loads the group's ancestors into its Parent relation, the
// Go counterpart of the PHP accessor's lazy $this->parent loads: PHP walks
// the parent relation up the chain at render time, the port walks it here.
// Trashed ancestors are skipped the way the SoftDeletes relation excludes
// them, and the walk stops at a group it already included, the cycle safety
// generateBreadcrumbs carries.
func loadParentChain(ctx context.Context, group *Group) error {
	included := map[int64]bool{group.ID: true}

	for group.ParentID != nil {
		if included[*group.ParentID] {
			return nil
		}
		included[*group.ParentID] = true

		parent, err := model.Query[Group]().
			Scope(compat.NotDeleted[Group]()).
			WhereEq("id", *group.ParentID).
			First(ctx)
		if err != nil {
			if db.IsNotFound(err) {
				return nil
			}

			return err
		}

		group.Parent = &parent
		group = &parent
	}

	return nil
}