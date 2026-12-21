package permissions

import (
	"net/http"

	"go.laravel.com/web"

	"app/passport"
)

// unauthorizedMessage is the message the PHP application answers a denied
// permission check with. Its policies call $user->can($permission); the Gate
// denies with "This action is unauthorized.", and the application's exception
// handler (App\Exceptions\Handler) renders the resulting
// AccessDeniedHttpException as {"error": <message>} with a 403.
const unauthorizedMessage = "This action is unauthorized."

// Require returns middleware that lets a request through only when the user
// passport.Auth authenticated holds the named permission, directly or through
// a role. A request whose user lacks the permission — and a request with no
// user at all — gets the 403 the PHP application answers a denied check with:
// {"error": "This action is unauthorized."}.
//
// Attach it after passport.Auth on a route group:
//
//	route.Middleware(passport.Auth, permissions.Require("tags_create")).
//		Post("/admin/tags", handlers.Store)
//
// The middleware installs the per-request cache of the user's permissions, so
// a request that checks several permissions queries the database once per
// user.
func Require(name string) web.Middleware {
	return web.MiddlewareFunc(func(r *web.Request, next web.Next) *web.Response {
		r = r.WithContext(withCache(r.Context()))

		user := passport.User(r)
		if user == nil {
			return forbidden()
		}

		allowed, err := Can(r, user, name)
		if err != nil {
			return web.Fail(err)
		}
		if !allowed {
			return forbidden()
		}

		return next(r)
	})
}

// forbidden answers the 403 the PHP application's exception handler renders
// for a denied permission check.
func forbidden() *web.Response {
	return web.JSON(map[string]string{"error": unauthorizedMessage}).
		WithStatus(http.StatusForbidden)
}