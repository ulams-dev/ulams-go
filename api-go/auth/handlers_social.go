package auth

import (
	"errors"
	"net/http"
	"time"

	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/compat"
)

// This file ports the auth package's social login handlers (task 101316):
// AuthApiController@socialRedirect, @socialCallback, @socialExchange and
// @completeSocialData (api/packages/auth/src/Http/Controllers/
// AuthApiController.php), with the four FormRequests' rules (SocialAuthRequest,
// SocialCallbackRequest, SocialExchangeRequest, CompleteSocialDataRequest).
// Each handler is a func(r *web.Request) *web.Response the routes register
// (routes.go); the responses go through the compat envelopes with the PHP
// messages and status codes. The social account service and the Socialite
// client are tasks 101308 and 101315; this file only wires them to the HTTP
// layer. See port/packages/auth/deviations.md.

// Socialite is the outbound Socialite HTTP the social handlers build their
// SocialAccountService over, the Go counterpart of the
// Laravel\Socialite\Facades\Socialite facade the PHP controller calls
// (Socialite::driver($provider)). The real client is the default; the
// handler tests replace it with a fake, the Go counterpart of the PHP tests'
// Mockery mock of the SocialiteManager.
var Socialite SocialiteClient = NewSocialiteClient()

// --- GET api/auth/social/{provider} ------------------------------------------

// SocialAuthInput is the input SocialAuthRequest validates into: the start
// of a social login. The provider is the route parameter the PHP request
// merges into the input (prepareForValidation); the handler sets it from the
// route before validating.
type SocialAuthInput struct {
	Provider  string  `json:"provider"`
	ReturnURL *string `json:"return_url"`
	Challenge string  `json:"challenge"`
}

// Rules validates the input the way SocialAuthRequest::rules does: the
// provider one of facebook or google, the return_url a nullable allowed URL
// of at most 2048 characters (sometimes — a nil field skips the rules), the
// challenge a required string in the hand-off challenge format.
func (f *SocialAuthInput) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Provider, rule.Required, rule.String, rule.In("facebook", "google")),
		rule.Field(&f.ReturnURL, rule.String, rule.Max(2048), AllowedReturnUrl{}),
		rule.Field(&f.Challenge, rule.Required, rule.String, rule.Regex(ChallengePattern)),
	)
}

// SocialRedirect answers GET api/auth/social/{provider}, the Go port of
// AuthApiController@socialRedirect: it starts the login hand-off state
// through the social account service and redirects the browser to the
// provider's authorization URL carrying the signed state. An un-allow-listed
// return URL answers the PHP controller's sendError envelope with the 422 it
// maps the InvalidReturnUrlException to.
func SocialRedirect(r *web.Request) *web.Response {
	form := SocialAuthInput{Provider: r.PathValue("provider")}
	readSocialQuery(r, &form.ReturnURL, &form.Challenge)

	if res := socialValidate(r, &form); res != nil {
		return res
	}

	service := NewSocialAccountService(Socialite)
	state, err := service.StartLogin(r, form.Provider, r.Host, form.ReturnURL, form.Challenge)
	if err != nil {
		// The PHP controller maps the InvalidReturnUrlException the service
		// throws to sendError($e->getMessage(), 422); the validation rule
		// above usually catches it first, this is the second line.
		var invalidReturn *InvalidReturnUrlError
		if errors.As(err, &invalidReturn) {
			return compat.Error(invalidReturn.Status, invalidReturn.Message, nil)
		}

		return web.Fail(err)
	}

	// The PHP Socialite::driver($provider)->stateless()->with(['state' =>
	// $state])->redirect(): the provider's authorization URL carrying the
	// signed, single-use hand-off state.
	authURL, err := Socialite.AuthorizationURL(r, form.Provider, state)
	if err != nil {
		return web.Fail(err)
	}

	return web.Redirect(authURL)
}

// --- GET api/auth/social/{provider}/callback ---------------------------------

// SocialCallbackInput is the input SocialCallbackRequest validates into: the
// provider's redirect back to us. The provider is the route parameter the PHP
// request merges into the input; the handler sets it from the route before
// validating. The signed state is checked by the service, not here.
type SocialCallbackInput struct {
	Provider string  `json:"provider"`
	State    *string `json:"state"`
	Error    *string `json:"error"`
}

// Rules validates the input the way SocialCallbackRequest::rules does: the
// provider one of facebook or google, the state a nullable string of at most
// 256 characters, the error a nullable string of at most 255 characters.
func (f *SocialCallbackInput) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Provider, rule.Required, rule.String, rule.In("facebook", "google")),
		rule.Field(&f.State, rule.String, rule.Max(256)),
		rule.Field(&f.Error, rule.String, rule.Max(255)),
	)
}

// SocialCallback answers GET api/auth/social/{provider}/callback, the Go
// port of AuthApiController@socialCallback: it hands the signed state, the
// provider's code and the provider error to the social account service,
// which consumes the state, fetches the provider user and answers the
// allow-listed return URL with the one-time code (or the error reason). A
// state the service refuses answers the PHP controller's sendError envelope
// with the 400 it maps the LoginHandoffException to; without a valid state
// there is no trusted place to send the browser to.
func SocialCallback(r *web.Request) *web.Response {
	form := SocialCallbackInput{Provider: r.PathValue("provider")}
	query := r.URL.Query()
	if v := query.Get("state"); v != "" {
		form.State = &v
	}
	if v := query.Get("error"); v != "" {
		form.Error = &v
	}

	if res := socialValidate(r, &form); res != nil {
		return res
	}

	// The PHP service reads the callback's code from the request through
	// Socialite; the Go service takes it as an argument, so the handler reads
	// it here (see port/packages/auth/deviations.md).
	var code *string
	if v := query.Get("code"); v != "" {
		code = &v
	}

	service := NewSocialAccountService(Socialite)
	returnURL, err := service.HandleCallback(r, form.Provider, form.State, code, r.Host, form.Error)
	if err != nil {
		var handoffErr *LoginHandoffError
		if errors.As(err, &handoffErr) {
			return compat.Error(http.StatusBadRequest,
				compat.T(r.Context(), "The login attempt is invalid or has expired. Start again.", nil), nil)
		}

		return web.Fail(err)
	}

	return web.Redirect(returnURL).
		WithHeader("Cache-Control", "no-store").
		WithHeader("Referrer-Policy", "no-referrer")
}

// --- POST api/auth/social/exchange --------------------------------------------

// SocialExchangeInput is the input SocialExchangeRequest validates into: the
// redemption of a one-time login code together with the verifier of the
// browser that started the login.
type SocialExchangeInput struct {
	Code     string `json:"code"`
	Verifier string `json:"verifier"`
}

// Rules validates the input the way SocialExchangeRequest::rules does: the
// code a required string of at most 64 characters, the verifier a required
// string in the hand-off verifier format.
func (f *SocialExchangeInput) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Code, rule.Required, rule.String, rule.Max(64)),
		rule.Field(&f.Verifier, rule.Required, rule.String, rule.Regex(VerifierPattern)),
	)
}

// socialExchangeIncomplete is the data shape of the PHP exchange()'s
// incomplete branch: ['complete' => false, 'pre_user_token' => ...].
type socialExchangeIncomplete struct {
	Complete     bool   `json:"complete"`
	PreUserToken string `json:"pre_user_token"`
}

// socialExchangeComplete is the data shape of the PHP exchange()'s complete
// branch: ['complete' => true] merged with the LoginResource's fields.
type socialExchangeComplete struct {
	Complete  bool       `json:"complete"`
	Token     string     `json:"token"`
	ExpiresAt *time.Time `json:"expires_at"`
}

// SocialExchange answers POST api/auth/social/exchange, the Go port of
// AuthApiController@socialExchange: it redeems the one-time code PKCE-style
// through the social account service. A code the service refuses answers the
// PHP controller's sendError envelope with the 400 it maps the
// LoginHandoffException to. An incomplete sign-up answers the pre-user token;
// a complete login answers the Passport token behind the login resource, with
// the no-store cache header the PHP response carries.
func SocialExchange(r *web.Request) *web.Response {
	form, err := r.Validate[SocialExchangeInput]()
	if err != nil {
		return web.Fail(err)
	}

	service := NewSocialAccountService(Socialite)
	result, err := service.Exchange(r, form.Code, form.Verifier, r.Host)
	if err != nil {
		var handoffErr *LoginHandoffError
		if errors.As(err, &handoffErr) {
			return compat.Error(http.StatusBadRequest,
				compat.T(r.Context(), "The login code is invalid or has expired. Start again.", nil), nil)
		}

		return web.Fail(err)
	}

	if !result.Complete {
		return compat.OK(socialExchangeIncomplete{
			Complete:     false,
			PreUserToken: derefString(result.PreUserToken),
		}, compat.T(r.Context(), "More details are needed to finish signing up", nil))
	}

	issued := newLoginResource(*result.Token)

	return compat.OK(socialExchangeComplete{
		Complete:  true,
		Token:     issued.Token,
		ExpiresAt: issued.ExpiresAt,
	}, compat.T(r.Context(), "Login successful", nil)).
		WithHeader("Cache-Control", "no-store")
}

// --- POST api/auth/social/complete/{token} ------------------------------------

// CompleteSocialDataInput is the input CompleteSocialDataRequest validates
// into: the completion of a pre-user's missing data. The token is the route
// parameter the PHP request merges into the input; the handler sets it from
// the route before validating.
type CompleteSocialDataInput struct {
	Email     string  `json:"email"`
	Token     string  `json:"token"`
	ReturnURL *string `json:"return_url"`
}

// Rules validates the input the way CompleteSocialDataRequest::rules does:
// the email a required e-mail address of at most 255 characters that no user
// holds yet, the token a required string of at most 255 characters that
// exists in the pre_users table, the return_url a nullable allowed URL of at
// most 2048 characters (sometimes — a nil field skips the rules).
func (f *CompleteSocialDataInput) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Email, rule.Required, rule.String, rule.Email, rule.Max(255), rule.Unique("users", "email")),
		rule.Field(&f.Token, rule.Required, rule.String, rule.Max(255), rule.Exists("pre_users", "token")),
		rule.Field(&f.ReturnURL, rule.String, rule.Max(2048), AllowedReturnUrl{}),
	)
}

// CompleteSocialData answers POST api/auth/social/complete/{token}, the Go
// port of AuthApiController@completeSocialData: it completes a pre-user's
// missing data through the social account service — the e-mail address typed
// by whoever holds the pre-user token — and creates the account. An expired
// pre-user token answers the PHP controller's sendError envelope with the
// status the AuthException carries (the TokenExpiredException, 400).
func CompleteSocialData(r *web.Request) *web.Response {
	form, err := r.Bind[CompleteSocialDataInput]()
	if err != nil {
		return web.Fail(err)
	}
	form.Token = r.PathValue("token")

	if res := socialValidate(r, &form); res != nil {
		return res
	}

	service := NewSocialAccountService(Socialite)
	if err := service.CompleteData(r, form.Token, form.Email, form.ReturnURL); err != nil {
		// The PHP controller maps the AuthException the service throws to
		// sendError($e->getMessage(), $e->getCode()); the Go errors carry
		// the status the PHP exception renders. The service's only
		// AuthException is the TokenExpiredException; the concrete errors
		// embed auth.AuthError as a value, which errors.As cannot match
		// through, so the port matches the subtype (see
		// port/packages/auth/deviations.md).
		var expired *TokenExpiredError
		if errors.As(err, &expired) {
			return compat.Error(expired.Status, expired.Message, nil)
		}

		return web.Fail(err)
	}

	return compat.OK(nil, compat.T(r.Context(), "The data has been completed. Verification email has been sent.", nil))
}

// --- shared helpers ------------------------------------------------------------

// readSocialQuery fills the return URL and the challenge of the social
// redirect input from the query string. An absent or empty return_url stays
// nil, the PHP ConvertEmptyStringsToNull middleware's null the service's
// input() default then replaces with the tenant's landing page.
func readSocialQuery(r *web.Request, returnUrl **string, challenge *string) {
	query := r.URL.Query()
	if v := query.Get("return_url"); v != "" {
		*returnUrl = &v
	}
	*challenge = query.Get("challenge")
}

// socialValidate validates a form the handler filled from the route and the
// query string and answers the PHP FormRequest's 422 when it fails: the
// Laravel validation shape the PHP exception handler renders,
// {"message": ..., "errors": {field: [...]}}. It answers nil when the form
// passes. The framework's r.Query answers a 400 for a failed required field
// and drops a failing optional one; the PHP FormRequest answers 422 for both,
// so the port validates the filled struct directly (see
// port/packages/auth/deviations.md).
func socialValidate[T any](r *web.Request, form *T) *web.Response {
	errs, err := validation.Validate(r, form)
	if err != nil {
		return web.Fail(err)
	}
	if len(errs) > 0 {
		return compat.Error(http.StatusUnprocessableEntity, "The given data was invalid.", errs)
	}

	return nil
}