package auth

import (
	"context"
	"errors"
	"math/rand"
	"net/http"
	"strconv"
	"time"

	laravel "go.laravel.com"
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

	event.Dispatch(ctx, ForgotPassword{User: user.User, ReturnURL: returnUrl})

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

	event.Dispatch(ctx, ResetPassword{User: user.User})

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
	if rememberMe {
		// now()->addMonth(): one calendar month from now.
		now := date.Now(ctx)
		passport.PersonalAccessTokensExpireIn = now.AddDate(0, 1, 0).Sub(now)
	} else {
		passport.PersonalAccessTokensExpireIn = time.Duration(tokenExpirationMinutes(ctx)) * time.Minute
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
		rememberMe = int(lifetime.Minutes()) > tokenExpirationMinutes(ctx)
	}

	return s.CreateTokenForUser(ctx, user, rememberMe)
}

// administrableConfig is the slice of the settings package's
// AdministrableConfigService the auth services read: the Go counterpart of
// Laravel's Config::get. The auth package may not import the settings
// package (the import rule), so it resolves the service through the context
// by the interface — laravel.ServicesOf type-asserts, so the settings
// service satisfies it when the settings package is installed. See
// port/packages/auth/deviations.md.
type administrableConfig interface {
	// GetConfig answers the registered config entry for the key: the
	// registration merged with its current value under "value", or an empty
	// map when the key is not registered.
	GetConfig(ctx context.Context, key string) (map[string]any, error)
}

// tokenExpirationMinutes answers ulams_auth.token_expiration_minutes, the
// PHP Config::get(UlamsAuthServiceProvider::CONFIG_KEY .
// '.token_expiration_minutes'): the admin-configurable personal access
// token lifetime. The Go port reads the settings package's
// AdministrableConfigService through the context; when the service is not
// installed, the key is not registered or it carries no value, it answers
// the TokenExpirationEnum default, five minutes (the PHP config.php
// default).
func tokenExpirationMinutes(ctx context.Context) int {
	minutes := int(TokenExpirationShortTime)

	var service administrableConfig
	func() {
		// ServicesOf panics when no service of the type is registered; the
		// auth services run without the settings package too.
		defer func() { _ = recover() }()

		service = laravel.ServicesOf[administrableConfig](ctx)
	}()

	if service == nil {
		return minutes
	}

	entry, err := service.GetConfig(ctx, "ulams_auth.token_expiration_minutes")
	if err != nil {
		return minutes
	}

	value, ok := entry["value"]
	if !ok || value == nil {
		return minutes
	}

	switch typed := value.(type) {
	case int:
		if typed > 0 {
			minutes = typed
		}
	case float64:
		if typed > 0 {
			minutes = int(typed)
		}
	case string:
		if parsed, err := strconv.Atoi(typed); err == nil && parsed > 0 {
			minutes = parsed
		}
	}

	return minutes
}