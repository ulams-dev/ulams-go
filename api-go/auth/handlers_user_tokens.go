package auth

import (
	"context"
	"errors"
	"slices"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/compat"
	"app/models"
	"app/passport"
	"app/tenancy"
)

// This file ports the auth package's user scoped-token handlers (task
// 101322): TokenController@index, @store and @current
// (api/packages/auth/src/Http/Controllers/TokenController.php, ADR 0074),
// with the three FormRequests' rules (ListTokensRequest,
// CreateTokenRequest, CurrentTokenRequest) and the ApiTokenPolicy@viewAny
// and @create checks the PHP requests' authorize() methods carry. The
// responses go through the compat envelopes with the PHP messages and the
// 201 the PHP sendResponseForResource uses for the created token; the
// resource shapes live in resources.go (apiTokenResource,
// apiTokenCreatedResource). The token services are tasks 101305 and 101306
// and the policies task 101309; this file only wires them to the routes.
//
// The PHP FormRequests carry the policy checks in their authorize()
// methods; the Go port runs the same checks before the validation step,
// the way the package's other handlers do (handlers_avatar.go,
// handlers_profile.go), answering the same 403 the PHP exception handler
// renders. See port/packages/auth/deviations.md.

// --- GET api/auth/tokens ------------------------------------------------------

// ListTokensRequest is the input ListTokensRequest validates into, the Go
// counterpart of Ulams\Auth\Http\Requests\Tokens\ListTokensRequest: the
// include_revoked query parameter, a nullable boolean. The PHP request's
// authorize() checks the ApiTokenPolicy@viewAny against the signed-in user;
// the handler runs the same check before the validation.
type ListTokensRequest struct {
	IncludeRevoked bool `json:"include_revoked"`
}

// Rules validates the input the way ListTokensRequest::rules does: the
// include_revoked parameter a nullable boolean.
func (f *ListTokensRequest) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.IncludeRevoked, rule.Boolean),
	)
}

// ListTokens answers GET api/auth/tokens, the Go port of
// TokenController@index: the signed-in user's scoped tokens behind the PHP
// success envelope with the "Token list" message. The PHP
// sendResponseForResource answers the collection under data; the port
// answers the same shape through compat.OK.
func ListTokens(r *web.Request) *web.Response {
	user := models.CurrentUser(r)

	// The PHP ListTokensRequest::authorize() checks the
	// ApiTokenPolicy@viewAny: every signed-in user lists their own tokens.
	if !ApiTokenCanViewAny() {
		return unauthorized()
	}

	form, err := r.Query[ListTokensRequest]()
	if err != nil {
		return web.Fail(err)
	}

	tokens := NewPersonalAccessTokenService()
	list, err := tokens.ListFor(r, user, form.IncludeRevoked)
	if err != nil {
		return web.Fail(err)
	}

	items := make([]map[string]any, 0, len(list))
	for _, meta := range list {
		items = append(items, apiTokenResource(meta))
	}

	return compat.OK(items, compat.T(r.Context(), "Token list", nil))
}

// --- POST api/auth/tokens -----------------------------------------------------

// CreateTokenRequest is the input CreateTokenRequest validates into, the Go
// counterpart of Ulams\Auth\Http\Requests\Tokens\CreateTokenRequest: the
// token name and scopes (required), the lifetime, kind, agent name, rate
// limit and resource ids (nullable). The PHP request's authorize() checks
// the ApiTokenPolicy@create against the signed-in user; the handler runs
// the same check before the validation.
type CreateTokenRequest struct {
	Name               string   `json:"name"`
	Scopes             []string `json:"scopes"`
	ExpiresInDays      *int     `json:"expires_in_days"`
	Kind               *string  `json:"kind"`
	AgentName          *string  `json:"agent_name"`
	RateLimitPerMinute *int64   `json:"rate_limit_per_minute"`
	ResourceIDs        []string `json:"resource_ids"`

	// maxDays is the lifetime ceiling the expires_in_days rule carries,
	// TokenScopes::maxDays($this->getHost()) in the PHP request. The
	// handler sets it from the request's host before the validation; the
	// binder skips unexported fields, so a client cannot set it.
	maxDays int
}

// Rules validates the input the way CreateTokenRequest::rules does: the
// name required text of at most 100 characters without HTML tags, the
// scopes a non-empty list of at most 40 known scopes or @presets, the
// lifetime an integer within 1..maxDays, the kind one of the
// ApiTokenMeta::KINDS values, the agent name optional text of at most 100
// characters without HTML tags, the rate limit an optional integer within
// 1..6000 and the resource ids an optional list of at most 20 26-character
// alphanumeric ids (ADR 0194).
func (f *CreateTokenRequest) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Name, rule.Required, rule.String, rule.Max(100), NoHtmlTags{}),
		rule.Field(&f.Scopes, rule.Required, rule.Min(1), rule.Max(40),
			rule.Each(rule.Required, rule.String, KnownScope{})),
		rule.Field(&f.ExpiresInDays, rule.Integer, rule.Min(1), rule.Max(f.maxDays)),
		rule.Field(&f.Kind, rule.In(ApiTokenKinds...)),
		rule.Field(&f.AgentName, rule.String, rule.Max(100), NoHtmlTags{}),
		rule.Field(&f.RateLimitPerMinute, rule.Integer, rule.Min(1), rule.Max(6000)),
		rule.Field(&f.ResourceIDs, rule.Min(1), rule.Max(20),
			rule.Each(rule.Required, rule.String, rule.Size(26), rule.Regex(`^[0-9A-Za-z]+$`))),
	)
}

// KnownScope is the Go port of the closure rule the CreateTokenRequest's
// scopes.* rule carries: the value must be one of the TokenScopes::all()
// scopes or the name of an @preset, and an unknown one fails with the PHP
// message "Unknown scope <value>.".
type KnownScope struct{}

// Validate answers the rule's outcome: the field's value must be a known
// scope or an @<preset> name.
func (KnownScope) Validate(ctx context.Context, field validation.Field) error {
	value := field.String()

	known := AllScopes()
	for name := range Presets() {
		known = append(known, "@"+name)
	}

	if !slices.Contains(known, value) {
		return field.Fail("Unknown scope " + value + ".")
	}

	return nil
}

// CreateToken answers POST api/auth/tokens, the Go port of
// TokenController@store: it issues a scoped token for the signed-in user
// through the PersonalAccessTokenService and answers the
// ApiTokenCreatedResource's shape — the token list item plus the secret,
// which is shown exactly once — behind the PHP success envelope with the
// "Token created. Copy it now: it is shown only once." message and the 201
// the PHP sendResponse uses. The PHP catch of the InvalidArgumentException
// answers the sendError 422; the port renders the service's *ServiceError
// the same way (handlers_password.go).
func CreateToken(r *web.Request) *web.Response {
	user := models.CurrentUser(r)

	// The PHP CreateTokenRequest::authorize() checks the
	// ApiTokenPolicy@create: every signed-in user creates their own tokens.
	if !ApiTokenCanCreate() {
		return unauthorized()
	}

	host := tenancy.ResolveHost(r)

	form := CreateTokenRequest{maxDays: MaxDays(r, host)}
	if err := r.ValidateInto(&form); err != nil {
		return web.Fail(err)
	}

	// The PHP $data['expires_in_days'] ?? 90 and $data['kind'] ?? 'cli'
	// defaults, and the $request->header('X-Ulams-Client') === 'cli'
	// creation channel.
	expiresInDays := 90
	if form.ExpiresInDays != nil {
		expiresInDays = *form.ExpiresInDays
	}
	kind := ApiTokenKindCli
	if form.Kind != nil {
		kind = *form.Kind
	}
	createdVia := "admin"
	if r.Header.Get("X-Ulams-Client") == "cli" {
		createdVia = "cli"
	}

	// The PHP TokenContext::resolve($request)?->scopes: the calling
	// token's scopes, the escalation ceiling the service checks against.
	var callerScopes []string
	tokenContext, err := Resolve(r)
	if err != nil {
		return web.Fail(err)
	}
	if tokenContext != nil {
		callerScopes = tokenContext.Scopes
	}

	tokens := NewPersonalAccessTokenService()
	issued, err := tokens.Issue(r, host, user, form.Name, form.Scopes,
		expiresInDays, kind, form.AgentName, createdVia,
		form.RateLimitPerMinute, callerScopes, form.ResourceIDs)

	var serviceErr *ServiceError
	if errors.As(err, &serviceErr) {
		return compat.Error(serviceErr.Status, serviceErr.Message, nil)
	}
	if err != nil {
		return web.Fail(err)
	}

	return compat.OK(apiTokenCreatedResource(issued),
		compat.T(r.Context(), "Token created. Copy it now: it is shown only once.", nil),
	).WithStatus(compat.StatusCreated)
}

// --- GET api/auth/tokens/current ----------------------------------------------

// CurrentToken answers GET api/auth/tokens/current, the Go port of
// TokenController@current: it describes the token the request is
// authenticated with — its id, name, whether it is scoped, its scopes, its
// metadata, its expiry and last use, the signed-in user and the request's
// host — behind the PHP success envelope with the "Current token" message.
// The PHP CurrentTokenRequest carries no rules and its authorize() only
// requires a signed-in user, which the auth:api guard already answers.
//
// The PHP reads the token id off the resolved TokenContext or, for a token
// without an api_token_meta row, off the access token itself
// ($access->oauth_access_token_id); the Go port reads the same id off the
// context or off the bearer token's jti claim, the oauth_access_tokens id
// (token_context.go).
func CurrentToken(r *web.Request) *web.Response {
	user := models.CurrentUser(r)

	tokenContext, err := Resolve(r)
	if err != nil {
		return web.Fail(err)
	}

	tokenID := ""
	if tokenContext != nil {
		tokenID = tokenContext.TokenID
	} else {
		tokenID = jwtClaim(r.BearerToken(), "jti")
	}

	// The PHP Passport::token()->newQuery()->find($tokenId): the token
	// row, or null when the id is unknown.
	var token *passport.AccessToken
	if tokenID != "" {
		found, err := model.Find[passport.AccessToken](r, tokenID)
		if err != nil && !db.IsNotFound(err) {
			return web.Fail(err)
		}
		token = &found
	}

	// The PHP $context?->... nullsafe chains: the scoped token's fields
	// are null without a context, the scopes fall back to ['*'].
	var (
		id         any
		name       any
		scopes     = []string{"*"}
		kind       any
		agentName  any
		createdVia any
		lastUsedAt any
	)
	if tokenID != "" {
		id = tokenID
	}
	if token != nil {
		name = token.Name
	}
	if tokenContext != nil {
		scopes = tokenContext.Scopes
		kind = tokenContext.Meta.Kind
		agentName = tokenContext.Meta.AgentName
		createdVia = tokenContext.Meta.CreatedVia
		lastUsedAt = iso8601Ptr(tokenContext.Meta.LastUsedAt)
	}

	host := tenancy.ResolveHost(r)
	hostKind := "tenant"
	if IsPlatformHost(r, host) {
		hostKind = "platform"
	}

	expiresAt := any(nil)
	if token != nil {
		expiresAt = iso8601Ptr(token.ExpiresAt)
	}

	return compat.OK(map[string]any{
		"id":           id,
		"name":         name,
		"scoped":       tokenContext != nil,
		"scopes":       scopes,
		"kind":         kind,
		"agent_name":   agentName,
		"created_via":  createdVia,
		"expires_at":   expiresAt,
		"last_used_at": lastUsedAt,
		"user": map[string]any{
			"id":    user.ID,
			"name":  user.Name,
			"email": user.Email,
		},
		"host":      host,
		"host_kind": hostKind,
	}, compat.T(r.Context(), "Current token", nil))
}
