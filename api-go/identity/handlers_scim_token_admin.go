package identity

import (
	"encoding/json"
	"errors"
	"net/http"

	"go.laravel.com/model"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/auth"
	"app/compat"
	"app/tenancy"
)

// This file ports the SCIM token admin handlers of the identity package
// (api/packages/identity/src/Http/Controllers/Admin/ScimTokenController.php):
// the token list, the create and the revoke of one identity provider's SCIM
// tokens, behind the auth:api middleware, the ulams-identity-admin throttle
// and the identity_scim_manage permission the controller's authorizeManage
// checks. The SCIM token service (issue, list, find, revoke) is task 101409;
// this file only wires it to the routes. See
// port/packages/identity/deviations.md.
//
// The permission is checked inside the controller in PHP
// ($request->user()->can(...), an AccessDeniedHttpException on failure); the
// port runs the same check through the permissions.Require middleware on the
// routes, which answers the generic "This action is unauthorized." 403 (the
// precedent of deviation 27).

// --- the input struct ----------------------------------------------------------

// StoreScimToken is the input the PHP store() validates into: the token name
// (required, 1..100 characters) and the lifetime (optional integer within
// 1..365 days, 365 when absent).
type StoreScimToken struct {
	Name          string `json:"name"`
	ExpiresInDays *int   `json:"expires_in_days"`
}

// Rules validates the input the way the PHP rules do: the name a required
// string of 1..100 characters, the lifetime an optional integer within
// 1..365 days. The pointer keeps the absent key apart from an explicit
// value; the handler reads the absent one as 365, the PHP default.
func (f *StoreScimToken) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Name, rule.Required, rule.String, rule.Min(1), rule.Max(100)),
		rule.Field(&f.ExpiresInDays, rule.Integer, rule.Min(1), rule.Max(365)),
	)
}

// --- the token resources -------------------------------------------------------

// scimTokenResource is the Go port of ApiTokenResource::toArray
// (api/packages/auth/src/Http/Resources/ApiTokenResource.php): a scoped
// token as shown in lists. The secret is never part of it: it is returned
// once, by the create call (scimTokenCreatedResource). The auth package
// carries the same resource unexported (auth.apiTokenResource), so this file
// carries the same shape; the JSON is identical — the precedent of the
// package-local login resource (deviation 25).
func scimTokenResource(meta auth.ApiTokenMeta) map[string]any {
	token := meta.Token

	out := map[string]any{
		"id":                    meta.TokenID,
		"name":                  nil,
		"scopes":                []string{},
		"kind":                  meta.Kind,
		"agent_name":            meta.AgentName,
		"created_via":           meta.CreatedVia,
		"rate_limit_per_minute": meta.RateLimitPerMinute,
		"resource_ids":          nil,
		"user_id":               nil,
		"created_at":            nil,
		"expires_at":            nil,
		"last_used_at":          iso8601Ptr(meta.LastUsedAt),
		"last_used_ip":          meta.LastUsedIP,
		"revoked":               false,
	}

	if meta.ResourceIDs != nil {
		out["resource_ids"] = meta.ResourceIDs.V
	}

	if token == nil {
		return out
	}

	out["name"] = token.Name

	// The PHP array_values((array) ($token?->scopes ?? [])): the token row's
	// scopes column, a JSON array.
	if token.Scopes != nil {
		var scopes []string
		if err := json.Unmarshal([]byte(*token.Scopes), &scopes); err == nil {
			out["scopes"] = scopes
		}
	}

	if token.UserID != nil {
		out["user_id"] = *token.UserID
	}

	out["created_at"] = iso8601Time(token.CreatedAt)
	out["expires_at"] = iso8601Ptr(token.ExpiresAt)
	out["revoked"] = token.Revoked

	return out
}

// scimTokenCreatedResource is the Go port of ApiTokenCreatedResource::toArray
// (api/packages/auth/src/Http/Resources/ApiTokenCreatedResource.php): the
// create response — the token list item plus the secret, which is shown
// exactly once. The PHP's `+` array union appends the token key to the list
// item; the port sets it on the list item's map.
func scimTokenCreatedResource(issued auth.IssuedToken) map[string]any {
	out := scimTokenResource(issued.Meta)
	out["token"] = issued.Secret

	return out
}

// --- the handlers ---------------------------------------------------------------

// AdminScimTokenIndex answers GET
// api/admin/identity/providers/{provider}/scim-tokens, the Go port of
// ScimTokenController@index: the provider's SCIM tokens, active and revoked,
// newest first, each in the ApiTokenResource shape — the secret is never
// listed. A missing or non-uuid provider answers the 404 the PHP find() does.
// The tokens live in the tenant's own database, so another tenant's tokens
// never appear here.
func AdminScimTokenIndex(r *web.Request) *web.Response {
	provider, err := model.FromRoute[IdentityProvider](r, "provider")
	if err != nil {
		return web.Fail(err)
	}

	tokens := NewScimTokenService()
	list, err := tokens.List(r, &provider)
	if err != nil {
		return web.Fail(err)
	}

	items := make([]map[string]any, 0, len(list))
	for _, meta := range list {
		items = append(items, scimTokenResource(meta))
	}

	// The PHP sendResponse carries the "SCIM tokens" message.
	return compat.OK(items, compat.T(r.Context(), "SCIM tokens", nil))
}

// AdminScimTokenStore answers POST
// api/admin/identity/providers/{provider}/scim-tokens, the Go port of
// ScimTokenController@store: it loads the route provider, validates the
// input, issues the token through the SCIM token service and answers the
// ApiTokenCreatedResource shape — the token list item plus the secret, shown
// once — behind the PHP success envelope with the 201. The service's 422
// (two tokens already active, a lifetime outside 1..365) answers the PHP
// sendError envelope: the message without a data key.
func AdminScimTokenStore(r *web.Request) *web.Response {
	provider, err := model.FromRoute[IdentityProvider](r, "provider")
	if err != nil {
		return web.Fail(err)
	}

	form, err := r.Validate[StoreScimToken]()
	if err != nil {
		return web.Fail(err)
	}

	// The PHP (int) ($data['expires_in_days'] ?? 365): 365 when absent.
	days := 365
	if form.ExpiresInDays != nil {
		days = *form.ExpiresInDays
	}

	tokens := NewScimTokenService()
	issued, err := tokens.Issue(r, tenancy.ResolveHost(r), &provider, form.Name, days)
	if err != nil {
		// The PHP catches the InvalidArgumentException (two tokens already
		// active, a lifetime outside the cap) and answers sendError 422.
		var serviceErr *auth.ServiceError
		if errors.As(err, &serviceErr) {
			return compat.Error(serviceErr.Status, serviceErr.Message, nil)
		}

		return web.Fail(err)
	}

	return compat.OK(scimTokenCreatedResource(issued),
		compat.T(r.Context(), "SCIM token created. Copy it now: it is shown only once.", nil)).
		WithStatus(compat.StatusCreated)
}

// AdminScimTokenDestroy answers DELETE
// api/admin/identity/providers/{provider}/scim-tokens/{token}, the Go port of
// ScimTokenController@destroy: it loads the route provider, finds the SCIM
// token with the route id among the provider's tokens (the PHP abort_if 404
// when no token carries it), revokes it through the SCIM token service — the
// revocation is an audit row — and answers the PHP sendSuccess confirmation
// envelope: the message without a data key.
func AdminScimTokenDestroy(r *web.Request) *web.Response {
	provider, err := model.FromRoute[IdentityProvider](r, "provider")
	if err != nil {
		return web.Fail(err)
	}

	tokens := NewScimTokenService()
	meta, err := tokens.Find(r, &provider, r.PathValue("token"))
	if err != nil {
		return web.Fail(err)
	}
	if meta == nil {
		return web.Abort(http.StatusNotFound)
	}

	if err := tokens.Revoke(r, &provider, meta); err != nil {
		return web.Fail(err)
	}

	return compat.OK(nil, compat.T(r.Context(), "SCIM token revoked.", nil))
}