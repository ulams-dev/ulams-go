package auth

import (
	"context"
	"crypto/rand"
	"log/slog"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/event"
	"go.laravel.com/hash"

	"app/core"
	"app/passport"
	"app/permissions"
)

// This file ports Ulams\Auth\Services\SocialAccountService
// (api/packages/auth/src/Services/SocialAccountService.php) and its contract
// (Services/Contracts/SocialAccountServiceContract.php): the social login
// flow. StartLogin validates the return URL against the tenant allow-list
// and starts a login hand-off state under the social protocol;
// HandleCallback consumes the state, fetches the provider user through the
// SocialiteClient interface (socialite.go, the real client is task 101313),
// finds or creates the user — the pre-user flow fills the missing data
// later — links the social account, fires AccountRegistered /
// AccountConfirmed and answers the return URL with the one-time code or the
// error reason; Exchange redeems the one-time code PKCE-style and mints the
// Passport token when the login is complete; CompleteData completes a
// pre-user's missing data. The PHP service takes its collaborators by
// container injection; the Go port builds them in NewSocialAccountService
// and takes the Socialite client by argument. Every function takes
// context.Context first, so the tenant's database flows through. See
// port/packages/auth/deviations.md.

const (
	// SocialProtocol is the Go port of SocialAccountService::PROTOCOL: the
	// login hand-off protocol the social flow starts its state under.
	SocialProtocol = "social"

	// TokenExpirationTime is the Go port of SocialAccountService::
	// TOKEN_EXPIRATION_TIME: the minutes a pre-user token lives. A pre-user
	// older than this answers *TokenExpiredError from CompleteData.
	TokenExpirationTime = 10
)

// SocialExchangeResult is the Go shape of the PHP exchange()'s return array
// {complete: bool, pre_user_token?: string, token?: PersonalAccessTokenResult}.
type SocialExchangeResult struct {
	// Complete reports whether the login finished: true carries the
	// Passport token, false the pre-user token of an incomplete sign-up.
	Complete bool

	// PreUserToken is the pre-user token when Complete is false, the token
	// CompleteData completes the sign-up with.
	PreUserToken *string

	// Token is the Passport token when Complete is true.
	Token *passport.IssuedToken
}

// SocialAccountService is the Go port of
// Ulams\Auth\Services\SocialAccountService.
type SocialAccountService struct {
	socialite   SocialiteClient
	handoff     *LoginHandoffService
	users       *UserService
	userRepo    *UserRepository
	socialRepo  *SocialAccountRepository
	preUserRepo *PreUserRepository
	auth        *AuthService
}

// NewSocialAccountService builds the service over the package's repositories
// and services, the Go counterpart of the container's injection; the
// Socialite client is the outbound HTTP the callback exchanges the code
// through (socialite.go).
func NewSocialAccountService(socialite SocialiteClient) *SocialAccountService {
	return &SocialAccountService{
		socialite:   socialite,
		handoff:     NewLoginHandoffService(),
		users:       NewUserService(),
		userRepo:    NewUserRepository(),
		socialRepo:  NewSocialAccountRepository(),
		preUserRepo: NewPreUserRepository(),
		auth:        NewAuthService(),
	}
}

// StartLogin is the Go port of SocialAccountService::startLogin: it
// validates the return URL against the tenant allow-list — the default
// landing page when the caller carries none — and starts the login hand-off
// state under the social protocol. An un-allow-listed URL answers
// *InvalidReturnUrlError, the PHP InvalidReturnUrlException.
func (s *SocialAccountService) StartLogin(ctx context.Context, provider, host string, returnUrl *string, challenge string) (string, error) {
	policy := NewReturnUrlPolicy(ctx)

	returnTo := policy.Default(ctx)
	if returnUrl != nil {
		returnTo = *returnUrl
	}
	if !policy.IsAllowed(returnTo) {
		return "", NewInvalidReturnUrlError()
	}

	return s.handoff.StartState(ctx, SocialProtocol, provider, host, returnTo, challenge, nil)
}

// HandleCallback is the Go port of SocialAccountService::handleCallback: it
// consumes the hand-off state, fetches the provider user through the
// Socialite client, finds or creates the user (the pre-user flow fills the
// missing data later), links the social account, fires AccountRegistered /
// AccountConfirmed and answers the allow-listed return URL with the one-time
// code (or the error reason), never a token. The PHP version reads the
// callback's code from the request through Socialite; the Go port takes it
// as an argument — the handler (task 101309) reads it from the request (see
// port/packages/auth/deviations.md).
func (s *SocialAccountService) HandleCallback(ctx context.Context, provider string, state, code *string, host string, providerError *string) (string, error) {
	handoffState, err := s.handoff.ConsumeState(ctx, state, SocialProtocol, provider, host)
	if err != nil {
		return "", err
	}
	returnTo := handoffState.ReturnTo

	if providerError != nil {
		return withQuery(returnTo, url.Values{"error": []string{"provider_denied"}}), nil
	}

	socialUser, err := s.socialite.UserFromCallback(ctx, provider, code)
	if err != nil {
		// report($e): the callback failure is logged; the browser is sent
		// back with the generic reason.
		slog.ErrorContext(ctx, "The social provider callback failed.", "provider", provider, "error", err)

		return withQuery(returnTo, url.Values{"error": []string{"provider_failed"}}), nil
	}

	providerID := socialUser.ID
	var email *string
	if socialUser.Email != nil {
		lowered := strings.ToLower(strings.TrimSpace(*socialUser.Email))
		email = &lowered
	}
	verified := socialUser.Verified

	var user *User
	socialAccount, err := s.socialRepo.FindByProviderAndProviderId(ctx, provider, providerID)
	if err != nil {
		return "", err
	}
	if socialAccount != nil {
		// The framework has no lazy loading: the account's user is read
		// through the repository, the PHP $socialAccount->user. A missing
		// user row leaves user nil and falls through to the pre-user flow,
		// the PHP $socialAccount->user being null.
		user, err = s.userRepo.Find(ctx, socialAccount.UserID)
		if err != nil {
			return "", err
		}
	} else if email != nil {
		existing, err := s.userRepo.FindByEmail(ctx, *email)
		if err != nil {
			return "", err
		}

		if existing != nil {
			mayLink, err := s.mayLinkByEmail(ctx, provider, existing, *email, verified)
			if err != nil {
				return "", err
			}
			if !mayLink {
				return withQuery(returnTo, url.Values{"error": []string{"link_required"}}), nil
			}

			user, err = s.claimExistingUser(ctx, existing, verified)
			if err != nil {
				return "", err
			}
		} else {
			created, err := s.createUser(ctx, socialUser, *email, verified)
			if err != nil {
				return "", err
			}
			user = &created
		}

		if err := s.linkSocialAccount(ctx, user, provider, providerID); err != nil {
			return "", err
		}
	}

	if user != nil {
		if !user.EmailVerified() {
			// never vouch for an address the provider did not vouch for:
			// the person confirms it by e-mail
			event.Dispatch(ctx, AccountRegistered{User: user.User, ReturnURL: &returnTo})

			return withQuery(returnTo, url.Values{"error": []string{"email_unverified"}}), nil
		}
		if !user.IsActive {
			return withQuery(returnTo, url.Values{"error": []string{"account_unavailable"}}), nil
		}

		loginCode, err := s.handoff.IssueCode(ctx, handoffState, LoginHandoffKindLogin, &user.ID, nil, socialiteRememberMe(ctx))
		if err != nil {
			return "", err
		}

		return withQuery(returnTo, url.Values{"code": []string{loginCode}, "complete": []string{"true"}}), nil
	}

	// No account and no e-mail to link by: the pre-user flow — the person
	// completes the missing data later with the pre-user token.
	preUser, err := s.createPreUser(ctx, provider, socialUser)
	if err != nil {
		return "", err
	}

	completeCode, err := s.handoff.IssueCode(ctx, handoffState, LoginHandoffKindComplete, nil, &preUser.Token, false)
	if err != nil {
		return "", err
	}

	return withQuery(returnTo, url.Values{"code": []string{completeCode}, "complete": []string{"false"}}), nil
}

// Exchange is the Go port of SocialAccountService::exchange: it redeems the
// one-time code (PKCE style — the secret verifier only the front end's
// server holds) and answers the login result: the pre-user token when the
// sign-up is incomplete, the Passport token when it is complete. The
// Passport token follows the PHP createTokenForUser lifetimes — one calendar
// month for a remember-me login, the ulams_auth.token_expiration_minutes
// default otherwise.
func (s *SocialAccountService) Exchange(ctx context.Context, code, verifier, host string) (*SocialExchangeResult, error) {
	row, err := s.handoff.RedeemCode(ctx, &code, &verifier, host)
	if err != nil {
		return nil, err
	}

	if row.Kind == LoginHandoffKindComplete {
		result := SocialExchangeResult{}
		if row.Payload != nil {
			result.PreUserToken = &row.Payload.Value
		}

		return &result, nil
	}

	var user *User
	if row.UserID != nil {
		user, err = s.userRepo.Find(ctx, *row.UserID)
		if err != nil {
			return nil, err
		}
	}
	if user == nil || !user.EmailVerified() || !user.IsActive {
		return nil, NewLoginHandoffError(LoginHandoffUnknown)
	}

	token, err := s.auth.CreateTokenForUser(ctx, user, row.RememberMe)
	if err != nil {
		return nil, err
	}

	return &SocialExchangeResult{Complete: true, Token: &token}, nil
}

// CompleteData is the Go port of SocialAccountService::completeData: it
// completes a pre-user's missing data — the e-mail address typed by whoever
// holds the pre-user token — and creates the account, links the social
// identity and burns the pre-user. The address is confirmed by e-mail, not
// assumed: the verified flag stays false. A pre-user older than
// TokenExpirationTime minutes answers *TokenExpiredError, the PHP
// TokenExpiredException.
func (s *SocialAccountService) CompleteData(ctx context.Context, token, email string, returnUrl *string) error {
	preUser, err := s.preUserRepo.FindByToken(ctx, token)
	if err != nil {
		return err
	}

	if !preUser.CreatedAt.After(date.Now(ctx).Add(-time.Duration(TokenExpirationTime) * time.Minute)) {
		return NewTokenExpiredError("")
	}

	user, err := s.users.Create(ctx, UserSaveDto{
		FirstName: derefString(preUser.FirstName),
		LastName:  derefString(preUser.LastName),
		IsActive:  true,
		Roles:     []string{string(core.UserRoleStudent)},
		Email:     &email,
		Verified:  false,
	})
	if err != nil {
		return err
	}

	event.Dispatch(ctx, AccountRegistered{User: user.User, ReturnURL: returnUrl})

	if _, err := s.socialRepo.Create(ctx, map[string]any{
		"user_id":     user.ID,
		"provider":    preUser.Provider,
		"provider_id": preUser.ProviderID,
	}); err != nil {
		return err
	}

	if _, err := s.preUserRepo.Delete(ctx, preUser.ID); err != nil {
		return err
	}

	return nil
}

// mayLinkByEmail is the Go port of SocialAccountService::mayLinkByEmail: an
// existing local account is linked by e-mail only when the provider vouches
// for the address (email_verified), the domain is one the provider is
// authoritative for (ulams_auth.social_login.trusted_domains) and the
// account is not privileged (admin or tutor) nor a superadmin. Everything
// else needs the owner to sign in with the password (or an admin to link).
func (s *SocialAccountService) mayLinkByEmail(ctx context.Context, provider string, existing *User, email string, providerVerified bool) (bool, error) {
	if !providerVerified || strings.ToLower(derefString(existing.Email)) != email {
		return false, nil
	}

	// Str::after($email, '@'): the whole string when it carries no "@".
	_, domain, found := strings.Cut(email, "@")
	if !found {
		domain = email
	}
	if !slices.Contains(trustedDomainsFor(provider), domain) {
		return false, nil
	}

	for _, super := range superadminEmails {
		if strings.ToLower(super) == email {
			return false, nil
		}
	}

	isAdmin, err := permissions.HasRole(ctx, &existing.User, string(core.UserRoleAdmin))
	if err != nil {
		return false, err
	}
	if isAdmin {
		return false, nil
	}

	isTutor, err := permissions.HasRole(ctx, &existing.User, string(core.UserRoleTutor))
	if err != nil {
		return false, err
	}

	return !isTutor, nil
}

// claimExistingUser is the Go port of SocialAccountService::claimExistingUser:
// the provider proved the e-mail address belongs to the person who is signing
// in. If the local account never confirmed it, somebody else may have
// registered it with a password of their own (pre-hijacking): drop that
// password and every token before the real owner takes over.
func (s *SocialAccountService) claimExistingUser(ctx context.Context, user *User, providerVerified bool) (*User, error) {
	if user.EmailVerified() || !providerVerified {
		return user, nil
	}

	// The PHP drops the password with forceFill(['password' => null]) —
	// the PHP schema declares users.password nullable. The Go scaffold's
	// users.password is NOT NULL, so the port stores an unusable random
	// hash instead: the same effect, the old password no longer works and
	// the real owner sets a new one with "forgot password" — the pattern
	// the DisarmLegacySocialPasswordsCommand uses (see
	// port/packages/auth/deviations.md).
	disarmed, err := hash.Make(ctx, randomAlphanumeric(64))
	if err != nil {
		return nil, err
	}

	updated, err := s.userRepo.Update(ctx, map[string]any{"password": disarmed}, user.ID)
	if err != nil {
		return nil, err
	}
	user = &updated

	if err := passport.RevokeAll(ctx, user.ID); err != nil {
		return nil, err
	}

	if err := s.users.markEmailAsVerified(ctx, user); err != nil {
		return nil, err
	}

	event.Dispatch(ctx, AccountConfirmed{User: user.User})

	return user, nil
}

// linkSocialAccount is the Go port of SocialAccountService::linkSocialAccount:
// it stores the social identity; a parallel callback of the same identity
// that won the unique-index race is not an error, the account is linked
// already.
func (s *SocialAccountService) linkSocialAccount(ctx context.Context, user *User, provider, providerID string) error {
	_, err := s.socialRepo.Create(ctx, map[string]any{
		"user_id":     user.ID,
		"provider":    provider,
		"provider_id": providerID,
	})
	if db.IsUniqueViolation(err) {
		return nil
	}

	return err
}

// createUser is the Go port of SocialAccountService::createUser: no password
// — a social account signs in through its provider, or sets one with "forgot
// password".
func (s *SocialAccountService) createUser(ctx context.Context, socialUser *ProviderUser, email string, verified bool) (User, error) {
	firstName, lastName := splitSocialName(socialUser.Name)

	return s.users.Create(ctx, UserSaveDto{
		FirstName: firstName,
		LastName:  lastName,
		IsActive:  true,
		Roles:     []string{string(core.UserRoleStudent)},
		Email:     &email,
		Verified:  verified,
	})
}

// createPreUser is the Go port of SocialAccountService::createPreUser: the
// pre-user row that carries the un-linked social identity until the person
// completes the missing data with its token.
func (s *SocialAccountService) createPreUser(ctx context.Context, provider string, socialUser *ProviderUser) (*PreUser, error) {
	firstName, lastName := splitSocialName(socialUser.Name)

	preUser, err := s.preUserRepo.Create(ctx, map[string]any{
		"first_name":  firstName,
		"last_name":   lastName,
		"provider":    provider,
		"provider_id": socialUser.ID,
		"token":       randomAlphanumeric(32),
	})
	if err != nil {
		return nil, err
	}

	return &preUser, nil
}

// trustedDomainsFor answers the trusted domains of the provider, the Go port
// of Config::get(UlamsAuthServiceProvider::CONFIG_KEY .
// '.social_login.trusted_domains.' . $provider). The config is read at
// registration (package.go); an unknown provider trusts nothing, the PHP
// Config::get default of [].
func trustedDomainsFor(provider string) []string {
	return socialTrustedDomains[provider]
}

// trustedDomains merges the base domain with the comma-separated env list,
// the Go port of the PHP config's
// array_values(array_unique(array_merge(['gmail.com'], array_filter(
// array_map('trim', explode(',', strtolower(env(...)))))))): lower-cased,
// trimmed, empties dropped, duplicates removed.
func trustedDomains(base, envValue string) []string {
	domains := []string{base}
	seen := map[string]bool{base: true}

	for _, part := range strings.Split(strings.ToLower(envValue), ",") {
		part = strings.TrimSpace(part)
		if part == "" || seen[part] {
			continue
		}
		seen[part] = true
		domains = append(domains, part)
	}

	return domains
}

// socialiteRememberMe answers ulams_auth.socialite_remember_me, the PHP
// Config::get(UlamsAuthServiceProvider::CONFIG_KEY .
// '.socialite_remember_me', false): whether a social login's token is a
// remember-me token. The Go port reads the settings package's
// AdministrableConfigService through the context the way
// tokenExpirationMinutes does; when the service is not installed, the key is
// not registered or it carries no value, the PHP config default false
// answers.
func socialiteRememberMe(ctx context.Context) bool {
	var service administrableConfig
	func() {
		// ServicesOf panics when no service of the type is registered; the
		// auth services run without the settings package too.
		defer func() { _ = recover() }()

		service = laravel.ServicesOf[administrableConfig](ctx)
	}()

	if service == nil {
		return false
	}

	entry, err := service.GetConfig(ctx, "ulams_auth.socialite_remember_me")
	if err != nil {
		return false
	}

	value, ok := entry["value"]
	if !ok || value == nil {
		return false
	}

	switch typed := value.(type) {
	case bool:
		return typed
	case string:
		parsed, err := strconv.ParseBool(typed)

		return err == nil && parsed
	}

	return false
}

// splitSocialName is the Go port of SocialAccountService::splitSocialName:
// the first word of the provider's display name is the first name,
// everything after it the last name.
func splitSocialName(name string) (string, string) {
	firstName := name
	if i := strings.Index(name, " "); i >= 0 {
		firstName = name[:i]
	}
	firstName = strings.TrimSpace(firstName)

	// Str::after($name, $firstName): everything after the first occurrence,
	// the whole name when it does not occur.
	i := strings.Index(name, firstName)
	if i < 0 {
		return firstName, strings.TrimSpace(name)
	}

	return firstName, strings.TrimSpace(name[i+len(firstName):])
}

// withQuery is the Go port of SocialAccountService::withQuery: it adds the
// parameters to the query of an allow-listed URL, keeping its fragment (hash
// routers).
func withQuery(rawURL string, params url.Values) string {
	fragment := ""
	if pos := strings.Index(rawURL, "#"); pos >= 0 {
		fragment = rawURL[pos:]
		rawURL = rawURL[:pos]
	}

	separator := "?"
	if strings.Contains(rawURL, "?") {
		separator = "&"
	}

	return rawURL + separator + params.Encode() + fragment
}

// randomAlphanumeric answers n random characters from the PHP Str::random
// alphabet (A-Za-z0-9), the Go counterpart of Str::random(n).
func randomAlphanumeric(n int) string {
	const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"

	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		panic(err)
	}

	for i, b := range buf {
		buf[i] = alphabet[int(b)%len(alphabet)]
	}

	return string(buf)
}

// derefString answers the string a pointer carries, "" when nil.
func derefString(s *string) string {
	if s == nil {
		return ""
	}

	return *s
}