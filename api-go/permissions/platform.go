package permissions

import (
	"context"

	"app/passport"
	"app/tenancy"
)

// The platform API's routes live in the tenancy package, which cannot import
// the passport and permissions packages: passport reaches tenancy through
// models (models.User.AvatarURL resolves the tenant disk), and this package
// imports tenancy for its permissions:sync command. The platform route group
// needs passport.Auth, permissions.Require, permissions.Define and the token
// scope verification, so this init installs them into the tenancy package.
//
// init runs when the program starts, before any package Register and before
// the route functions run, so the values are in place by the time the tenancy
// package's Register reads DefinePermission and the router builds the
// platform group. passport.Auth is a package-level value of the passport
// package, which Go initialises before this package's init because this
// package imports it.
func init() {
	tenancy.PlatformAuth = passport.Auth
	tenancy.PlatformRequire = Require
	tenancy.DefinePermission = Define

	// The platform route group's scoped-token gate (tenancy.PlatformScopes)
	// verifies the bearer token through this function: passport.Verify answers
	// the token's scopes, which the middleware checks against the platform
	// area's platform:read|write requirement.
	tenancy.PlatformScopeVerify = func(ctx context.Context, token string) ([]string, error) {
		_, scopes, err := passport.Verify(ctx, token)

		return scopes, err
	}
}