package auth

import (
	"context"
	"errors"
	"math/rand"
	"net/http"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/event"
	"go.laravel.com/hash"

	"app/passport"
)

// This file ports Ulams\Auth\Services\AuthService
// (api/packages/auth/src/Services/AuthService.php), the authentication
// service the HTTP handlers call: the password forgot/reset flow and the
// Passport token issuance. The PHP service takes the
// UserRepositoryContract by injection; the Go port holds the package's
// UserRepository. Every function takes context.Context first, so the
// tenant's database flows through. See port/packages/auth/deviations.md.

// TokenName is the name stored on issued personal access tokens, the Go
// port of AuthService::TOKEN_NAME.
const TokenName = "Personal Access Token"

// AuthService is the Go port of Ulams\Auth\Services\AuthService.
type AuthService struct {
	repo *UserRepository
}

// NewAuthService builds the authentication service over the package's user
// repository, the Go counterpart of the container's injection.
func NewAuthService() *AuthService {
	return &AuthService{repo: NewUserRepository()}
}

// ForgotPassword is the Go port of AuthService::forgotPassword: it finds the
// user by email and dispatches the ForgotPassword event — the
// CreatePasswordResetToken listener (task 101308) sets the
// password_reset_token and sends the ResetPassword mail. An unknown email
// sleeps 200-600 ms instead, the PHP timing equalisation (usleep of
// random_int(200000, 600000)), so the response time does not reveal whether
// the account exists.
func (s *AuthService) ForgotPassword(ctx context.Context, email, returnUrl string) error {
	user, err := s.repo.FindByEmailOrFail(ctx, email)
	if err != nil {
		var notFound *db.NotFoundError
		if errors.As(err, &notFound) {
			time.Sleep(time.Duration(200000+rand.Intn(400001)) * time.Microsecond)

			return nil
		}

		return err
	}

	event.Dispatch(ctx, ForgotPasswordEvent{User: user.User, ReturnURL: returnUrl})

	return nil
}

// ResetPassword is the Go port of AuthService::resetPassword: it verifies
// the password reset token, hashes the new password, clears the token and
// dispatches the ResetPassword event. The PHP version throws
// AuthorizationException for a wrong token; the Go port answers a
// *ServiceError the reset handler renders as the 401 the PHP controller
// answers (AuthApiController maps AuthorizationException to 401).
func (s *AuthService) ResetPassword(ctx context.Context, email, token, password string) error {
	user, err := s.repo.FindByEmailOrFail(ctx, email)
	if err != nil {
		return err
	}

	if user.PasswordResetToken == nil || *user.PasswordResetToken != token {
		return &ServiceError{Message: "Wrong password reset token", Status: http.StatusUnauthorized}
	}

	hashed, err := hash.Make(ctx, password)
	if err != nil {
		return err
	}

	if _, err := s.repo.Update(ctx, map[string]any{
		"password":             hashed,
		"password_reset_token": nil,
	}, user.ID); err != nil {
		return err
	}

	event.Dispatch(ctx, ResetPasswordEvent{User: user.User})

	return nil
}

// CreateTokenForUser is the Go port of AuthService::createTokenForUser: it
// sets the Passport token lifetime — one calendar month for a remember-me
// login, the ulams_auth.token_expiration_minutes default otherwise — and
// issues the personal access token. The PHP version calls
// $user->createToken, which inserts the oauth_access_tokens row and signs
// the JWT; the Go port calls passport.Issue, which does the same, after
// setting passport.PersonalAccessTokensExpireIn the way the passport package
// documents (see port/packages/auth/deviations.md).
func (s *AuthService) CreateTokenForUser(ctx context.Context, user *User, rememberMe bool) (passport.IssuedToken, error) {
	// The PHP passes the expiry to $user->createToken explicitly; the Go
	// passport.Issue reads the process-wide PersonalAccessTokensExpireIn, so
	// the method sets it for the issuance and restores the previous value
	// afterwards under issueMu — the same set-and-restore the
	// PersonalAccessTokenService.Issue holds — so a login never leaks its
	// lifetime to the next issuance, in the tests or in the concurrent
	// server (task 101313).
	issueMu.Lock()
	defer issueMu.Unlock()

	previous := passport.PersonalAccessTokensExpireIn
	defer func() { passport.PersonalAccessTokensExpireIn = previous }()

	if rememberMe {
		// now()->addMonth(): one calendar month from now.
		now := date.Now(ctx)
		passport.PersonalAccessTokensExpireIn = now.AddDate(0, 1, 0).Sub(now)
	} else {
		passport.PersonalAccessTokensExpireIn = time.Duration(TokenExpirationMinutes(ctx)) * time.Minute
	}

	return passport.Issue(ctx, &user.User, TokenName, []string{"*"})
}

// RefreshToken is the Go port of AuthService::refreshToken: it mints a new
// token, the remember-me flag inferred from the current token's lifetime —
// a token that outlives the configured expiration was a remember-me token,
// the PHP diffInMinutes comparison. The PHP $user->token() reads the
// request's current access token; the Go port takes it as an argument — the
// handler resolves the request's bearer token to its oauth_access_tokens
// row and passes it (see port/packages/auth/deviations.md).
func (s *AuthService) RefreshToken(ctx context.Context, user *User, current *passport.AccessToken) (passport.IssuedToken, error) {
	rememberMe := false
	if current != nil && current.ExpiresAt != nil {
		lifetime := current.ExpiresAt.Sub(current.CreatedAt)
		rememberMe = int(lifetime.Minutes()) > TokenExpirationMinutes(ctx)
	}

	return s.CreateTokenForUser(ctx, user, rememberMe)
}

// The ulams_auth config readers the service calls live in config.go, the
// port of api/packages/auth/src/config.php: tokenExpirationMinutes reads
// the admin-editable key through the contracts.AdministrableConfig
// interface (task 101309), the PHP Config::get(UlamsAuthServiceProvider::
// CONFIG_KEY . '.token_expiration_minutes').