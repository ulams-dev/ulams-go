package auth

import (
	"context"
	"fmt"
	"net/url"
	"strings"

	"go.laravel.com/config"
	"go.laravel.com/httpclient"
)

// This file ports the outbound Socialite HTTP the auth package's social
// login needs: the Go counterpart of the laravel/socialite driver calls
// Socialite::driver($provider)->stateless()->user() that
// SocialAccountService::handleCallback makes (api/packages/auth/src/
// Services/SocialAccountService.php). The SocialiteClient interface
// (socialite.go) is the seam the service and its tests work against; this
// file is the real Google/Facebook implementation behind it.
//
// laravel/socialite has no maintained Go counterpart the port adopts: the
// OAuth2 authorization-code exchange is a single form POST and the provider
// user fetch is a single GET, so the client is built on the framework's
// HTTP client (go.laravel.com/httpclient) — the context's client, so the
// tests fake it with httpclienttest, never a global one — and the standard
// library. See port/DEPENDENCIES.md and port/packages/auth/deviations.md.
//
// The provider endpoints, scopes and request shapes are the
// laravel/socialite v5 defaults for the two providers the ULAMS social
// login offers. The credentials read the services.<provider>.* config the
// way the PHP code does: the tenant's admin-editable value first (the
// settings package's per-tenant override of config('services.<provider>.*'),
// the PHP AdministrableConfigService's Config::set), then the environment
// defaults api/config/services.php reads (GOOGLE_CLIENT_ID and friends,
// loaded at registration by loadSocialiteConfig).

// The provider endpoints, the laravel/socialite v5 defaults.
const (
	googleAuthorizeURL = "https://accounts.google.com/o/oauth2/v2/auth"
	googleTokenURL     = "https://oauth2.googleapis.com/token"
	googleUserURL      = "https://openidconnect.googleapis.com/v1/userinfo"

	facebookVersion      = "v19.0"
	facebookAuthorizeURL = "https://www.facebook.com/" + facebookVersion + "/dialog/oauth"
	facebookTokenURL     = "https://graph.facebook.com/" + facebookVersion + "/oauth/access_token"
	facebookUserURL      = "https://graph.facebook.com/" + facebookVersion + "/me"

	// facebookUserFields are the graph API fields the Facebook user fetch
	// asks for: the identity the PHP service consumes (the id, the name,
	// the e-mail). Socialite's Facebook provider asks for more profile
	// fields it never maps into the user the service reads; the port asks
	// for the three it needs (see port/packages/auth/deviations.md).
	facebookUserFields = "id,name,email"
)

// The PHP config/services.php redirect defaults: the callback URLs the
// provider consoles carry, on the local front end.
const (
	defaultGoogleRedirect   = "http://localhost:1000/api/auth/social/google/callback"
	defaultFacebookRedirect = "http://localhost:1000/api/auth/social/facebook/callback"
)

// The socialite provider credentials, the env reads api/config/services.php
// makes. loadSocialiteConfig fills them at registration, the way
// loadStaticConfig reads the package's other static config; the tenant's
// admin-editable services.<provider>.* values override them at call time
// (socialiteConfigFor).
var (
	socialGoogleClientID     string
	socialGoogleClientSecret string
	socialGoogleRedirect     string

	socialFacebookClientID     string
	socialFacebookClientSecret string
	socialFacebookRedirect     string
)

// loadSocialiteConfig reads the socialite credentials from the
// environment. Package.Register's loadStaticConfig calls it; every call
// re-reads the environment, so the registration stays idempotent.
func loadSocialiteConfig(env *config.Env) {
	socialGoogleClientID = env.String("GOOGLE_CLIENT_ID")
	socialGoogleClientSecret = env.String("GOOGLE_CLIENT_SECRET")
	socialGoogleRedirect = env.String("CALLBACK_URL_GOOGLE", defaultGoogleRedirect)

	socialFacebookClientID = env.String("FACEBOOK_CLIENT_ID")
	socialFacebookClientSecret = env.String("FACEBOOK_CLIENT_SECRET")
	socialFacebookRedirect = env.String("CALLBACK_URL_FACEBOOK", defaultFacebookRedirect)
}

// SocialiteError is a failure of the outbound Socialite HTTP: an unknown
// provider, a provider without credentials, a missing code, a refused code
// exchange or a failed user fetch. The PHP side throws Socialite's
// InvalidStateException / InvalidRequestException or lets the HTTP client's
// exception through; SocialAccountService::handleCallback catches any
// Throwable and answers the provider_failed redirect, and the Go service
// catches any error the same way (social_account_service.go).
type SocialiteError struct {
	// Provider is the social provider the failure happened for.
	Provider string
	// Reason describes the failure.
	Reason string
	// Err is the underlying error, when there is one.
	Err error
}

// Error answers the message.
func (e *SocialiteError) Error() string {
	if e.Err != nil {
		return fmt.Sprintf("socialite %s: %s: %s", e.Provider, e.Reason, e.Err)
	}

	return fmt.Sprintf("socialite %s: %s", e.Provider, e.Reason)
}

// Unwrap answers the underlying error.
func (e *SocialiteError) Unwrap() error { return e.Err }

// SocialiteHTTPClient is the SocialiteClient implementation: the outbound
// Socialite HTTP built on the framework's HTTP client, the Go counterpart
// of the laravel/socialite manager the PHP container injects. It carries no
// state: every call reads the credentials from the context's tenant and
// sends its requests through the context's HTTP client.
type SocialiteHTTPClient struct{}

// NewSocialiteClient returns the client. The handler task wires it into
// NewSocialAccountService the way the PHP container injects the
// SocialiteManager.
func NewSocialiteClient() *SocialiteHTTPClient { return &SocialiteHTTPClient{} }

// The client implements the interface the service and its tests use.
var _ SocialiteClient = (*SocialiteHTTPClient)(nil)

// socialiteConfig carries one provider's credentials: the client id, the
// client secret and the redirect URI, the services.<provider>.* config.
type socialiteConfig struct {
	clientID     string
	clientSecret string
	redirect     string
}

// socialiteConfigFor answers the provider's credentials. The tenant's
// admin-editable services.<provider>.* values come first — the settings
// package's per-tenant override of config('services.<provider>.*'), the
// PHP AdministrableConfigService's Config::set — then the environment
// defaults api/config/services.php reads, loaded at registration. An
// unknown provider answers the error the PHP SocialiteManager answers for
// an unsupported driver; missing credentials answer an error naming the
// config keys.
func socialiteConfigFor(ctx context.Context, provider string) (socialiteConfig, error) {
	var env socialiteConfig

	switch provider {
	case "google":
		env = socialiteConfig{
			clientID:     socialGoogleClientID,
			clientSecret: socialGoogleClientSecret,
			redirect:     socialGoogleRedirect,
		}
	case "facebook":
		env = socialiteConfig{
			clientID:     socialFacebookClientID,
			clientSecret: socialFacebookClientSecret,
			redirect:     socialFacebookRedirect,
		}
	default:
		return socialiteConfig{}, &SocialiteError{
			Provider: provider,
			Reason:   "unsupported driver",
		}
	}

	cfg := env
	if value, ok := administrableString(ctx, "services."+provider+".client_id"); ok {
		cfg.clientID = *value
	}
	if value, ok := administrableString(ctx, "services."+provider+".client_secret"); ok {
		cfg.clientSecret = *value
	}
	if value, ok := administrableString(ctx, "services."+provider+".redirect"); ok {
		cfg.redirect = *value
	}

	if cfg.clientID == "" || cfg.clientSecret == "" {
		return socialiteConfig{}, &SocialiteError{
			Provider: provider,
			Reason: fmt.Sprintf(
				"the provider has no credentials (services.%s.client_id / services.%s.client_secret)",
				provider, provider,
			),
		}
	}

	return cfg, nil
}

// administrableString answers the tenant's admin-editable string value for
// the key, the PHP Config::get of a settings key: false when the settings
// package is not installed, the key carries no value or the value is not a
// string, and the caller falls back to the environment default.
func administrableString(ctx context.Context, key string) (*string, bool) {
	value, ok := administrableValue(ctx, key).(string)
	if !ok {
		return nil, false
	}

	return &value, true
}

// socialiteScopes answers the provider's default scopes, the
// laravel/socialite providers' getDefaultScopes: Google asks openid,
// profile and email (space separated), Facebook email and public_profile
// (comma separated).
func socialiteScopes(provider string) string {
	if provider == "google" {
		return "openid profile email"
	}

	return "email,public_profile"
}

// socialiteTokenURL answers the provider's token endpoint.
func socialiteTokenURL(provider string) string {
	if provider == "google" {
		return googleTokenURL
	}

	return facebookTokenURL
}

// AuthorizationURL is the Go port of the Socialite authorization URL
// (AbstractProvider::getAuthorizationUrl): the provider's login page with
// the client id, the redirect URI, the response type, the scopes and the
// state. The state is the signed, single-use hand-off state the service
// started — not the provider session's, the PHP
// Socialite::driver($provider)->stateless()->with(['state' => $state]).
func (c *SocialiteHTTPClient) AuthorizationURL(ctx context.Context, provider, state string) (string, error) {
	cfg, err := socialiteConfigFor(ctx, provider)
	if err != nil {
		return "", err
	}

	authorizeURL := facebookAuthorizeURL
	if provider == "google" {
		authorizeURL = googleAuthorizeURL
	}

	// The query carries the same parameters the PHP provider builds
	// (client_id, redirect_uri, scope, response_type, state); the Go
	// url.Values encodes them in alphabetical order, which the providers
	// accept the same (see port/packages/auth/deviations.md).
	query := url.Values{
		"client_id":     {cfg.clientID},
		"redirect_uri":  {cfg.redirect},
		"response_type": {"code"},
		"scope":         {socialiteScopes(provider)},
		"state":         {state},
	}

	return authorizeURL + "?" + query.Encode(), nil
}

// UserFromCallback is the Go port of Socialite::driver($provider)->
// stateless()->user(): it exchanges the callback's code for an access
// token and fetches the provider user with it. A missing code answers the
// error the PHP Socialite answers (InvalidStateException: the "code"
// parameter is required); a provider failure answers *SocialiteError, which
// SocialAccountService::HandleCallback turns into the provider_failed
// redirect.
func (c *SocialiteHTTPClient) UserFromCallback(ctx context.Context, provider string, code *string) (*ProviderUser, error) {
	cfg, err := socialiteConfigFor(ctx, provider)
	if err != nil {
		return nil, err
	}

	if code == nil || *code == "" {
		return nil, &SocialiteError{
			Provider: provider,
			Reason:   `the "code" parameter is required`,
		}
	}

	accessToken, err := c.exchangeCode(ctx, provider, cfg, *code)
	if err != nil {
		return nil, err
	}

	return c.fetchUser(ctx, provider, accessToken)
}

// socialiteTokenResponse is the token endpoint's answer: the access token
// and the expiry the providers send. The ULAMS flow stores no provider
// token — the PHP service reads the user's identity only — so the client
// uses the access token for the user fetch and drops the rest.
type socialiteTokenResponse struct {
	AccessToken string `json:"access_token"`
	TokenType   string `json:"token_type"`
	ExpiresIn   *int   `json:"expires_in"`
}

// exchangeCode posts the code for an access token, the PHP
// AbstractProvider::accessToken: the form the Socialite provider sends
// (client_id, client_secret, redirect_uri, code, grant_type).
func (c *SocialiteHTTPClient) exchangeCode(ctx context.Context, provider string, cfg socialiteConfig, code string) (string, error) {
	form := url.Values{
		"client_id":     {cfg.clientID},
		"client_secret": {cfg.clientSecret},
		"redirect_uri":  {cfg.redirect},
		"code":          {code},
		"grant_type":    {"authorization_code"},
	}

	res, err := httpclient.Form(form).Post(ctx, socialiteTokenURL(provider))
	if err != nil {
		return "", &SocialiteError{Provider: provider, Reason: "the token exchange failed", Err: err}
	}

	if res.Failed() {
		return "", &SocialiteError{
			Provider: provider,
			Reason:   fmt.Sprintf("the token exchange answered %d: %s", res.Status, socialiteErrorBody(res)),
		}
	}

	token, err := res.JSON[socialiteTokenResponse]()
	if err != nil {
		return "", &SocialiteError{Provider: provider, Reason: "the token exchange answered no JSON", Err: err}
	}

	if token.AccessToken == "" {
		return "", &SocialiteError{Provider: provider, Reason: "the token exchange carried no access token"}
	}

	return token.AccessToken, nil
}

// fetchUser fetches the provider user with the access token, the PHP
// AbstractProvider::getUser: Google's OIDC userinfo endpoint with the
// bearer token, Facebook's graph API with the fields the identity needs.
// The raw answer feeds the ProviderUser mapping.
func (c *SocialiteHTTPClient) fetchUser(ctx context.Context, provider, accessToken string) (*ProviderUser, error) {
	var (
		res *httpclient.Response
		err error
	)

	switch provider {
	case "google":
		res, err = httpclient.Token(accessToken).Get(ctx, googleUserURL)
	case "facebook":
		res, err = httpclient.Query(url.Values{"fields": {facebookUserFields}}).
			Token(accessToken).
			Get(ctx, facebookUserURL)
	}
	if err != nil {
		return nil, &SocialiteError{Provider: provider, Reason: "the user fetch failed", Err: err}
	}

	if res.Failed() {
		return nil, &SocialiteError{
			Provider: provider,
			Reason:   fmt.Sprintf("the user fetch answered %d: %s", res.Status, socialiteErrorBody(res)),
		}
	}

	raw, err := res.JSON[map[string]any]()
	if err != nil {
		return nil, &SocialiteError{Provider: provider, Reason: "the user fetch answered no JSON", Err: err}
	}

	return socialiteProviderUser(provider, raw), nil
}

// socialiteProviderUser maps the provider's raw answer to the ProviderUser
// the service consumes: the provider id (Google's sub, Facebook's id), the
// e-mail, the name and the verification flag. The PHP service reads
// getId(), getEmail() and getName(), and providerVerifiesEmail reads the
// raw email_verified, then verified_email, flag with filter_var
// FILTER_VALIDATE_BOOLEAN; the mapping applies the same.
func socialiteProviderUser(provider string, raw map[string]any) *ProviderUser {
	idField := "id"
	if provider == "google" {
		idField = "sub"
	}

	user := &ProviderUser{
		ID:       socialiteRawString(raw, idField),
		Name:     socialiteRawString(raw, "name"),
		Verified: socialiteVerified(raw),
	}

	// An absent or empty e-mail stays nil: the PHP service's `if ($email)`
	// treats both as no e-mail.
	if email := socialiteRawString(raw, "email"); email != "" {
		user.Email = &email
	}

	return user
}

// socialiteRawString answers the raw answer's string field, empty when the
// provider sent none.
func socialiteRawString(raw map[string]any, field string) string {
	value, _ := raw[field].(string)

	return value
}

// socialiteVerified applies the PHP providerVerifiesEmail mapping: the raw
// email_verified, then verified_email, flag with filter_var
// FILTER_VALIDATE_BOOLEAN. Facebook reports neither, so it never vouches
// for an address — the PHP config's comment says the same.
func socialiteVerified(raw map[string]any) bool {
	value, ok := raw["email_verified"]
	if !ok || value == nil {
		value, ok = raw["verified_email"]
	}
	if !ok || value == nil {
		return false
	}

	switch typed := value.(type) {
	case bool:
		return typed
	case string:
		switch strings.ToLower(typed) {
		case "1", "true", "on", "yes":
			return true
		}

		return false
	case float64:
		return typed != 0
	}

	return false
}

// socialiteErrorBody answers the start of the response body for an error
// message, the way the framework's HTTP error reports name the response.
func socialiteErrorBody(res *httpclient.Response) string {
	body := res.Text()
	if len(body) > 200 {
		body = body[:200]
	}

	return body
}