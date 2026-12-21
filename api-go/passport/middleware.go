package passport

import (
	"context"

	"go.laravel.com/auth"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/models"
)

// guard is the request guard passport.Auth runs for every request. It reads
// the Authorization: Bearer header, verifies the token against the tenant's
// Passport public key and the tenant database's oauth_access_tokens table
// (Verify), and loads the user the token names from the tenant's users table.
//
// A request that carries no token, a token Verify rejects, and a token whose
// user no longer exists all return nil, nil, which auth.Via turns into the
// 401 {"message":"Unauthenticated."} the PHP auth:api guard answers. Any
// other error from the user lookup (a database failure, say) is returned so
// the request fails loudly instead of looking unauthenticated.
func guard(r *web.Request) (*models.User, error) {
	token := r.BearerToken()
	if token == "" {
		return nil, nil
	}

	userID, _, err := Verify(r, token)
	if err != nil {
		return nil, nil
	}

	user, err := model.Find[models.User](r, userID)

	return auth.Found(&user, err)
}

// Auth is the middleware routes attach to accept the bearer tokens Laravel
// Passport issues today, so the frontends work against the Go and the PHP API
// at the same time. It is auth.Via over guard: an unauthenticated request
// fails with the framework's 401 {"message":"Unauthenticated."}, and an
// authenticated one reaches the handler with the token's user available to
// r.User[models.User](), auth.User[models.User](ctx) and User(ctx).
var Auth = auth.Via(guard)

// User returns the user passport.Auth authenticated the request as, or nil
// when the request carries no valid token. It reads the user the request guard
// stored, the same user r.User[models.User]() and auth.User[models.User](ctx)
// return; the framework's current-user helpers see a user a request guard
// authenticated.
func User(ctx context.Context) *models.User {
	return auth.User[models.User](ctx)
}
