package auth

import (
	"fmt"
	"net/http"
	"regexp"
	"strconv"

	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/compat"
	"app/models"
)

// This file ports the auth package's user scoped-token management handlers
// (task 101323): TokenController@destroy, @update and @usage
// (api/packages/auth/src/Http/Controllers/TokenController.php, ADR 0074),
// with the FormRequests' rules (RevokeTokenRequest, UpdateTokenRequest,
// TokenUsageRequest) and the ApiTokenPolicy@delete, @update and
// @viewUsage checks the PHP requests' authorize() methods carry. The
// responses go through the compat envelopes with the PHP messages; the
// resource shape lives in resources.go (apiTokenResource). The token
// services are tasks 101305 and 101306 and the policies task 101309; this
// file only wires them to the routes.
//
// The PHP FormRequests carry the policy checks in their authorize()
// methods, which run before the validation and resolve the token first:
// the Go port runs the same steps in the same order — resolve the {id}
// route parameter (the 404 for an unknown token precedes the 403 and the
// 422), run the policy check, then validate — the way the package's other
// handlers do (handlers_avatar.go, handlers_profile.go). See
// port/packages/auth/deviations.md.

// --- The {id} route parameter (TokenInRouteRequest) ---------------------------

// tokenIDPattern is the PHP TokenInRouteRequest::tokenMeta()'s preg_match
// pattern: only ids of one to one hundred alphanumeric characters address
// a scoped token; anything else answers the 404.
var tokenIDPattern = regexp.MustCompile(`^[0-9a-zA-Z]{1,100}$`)

// tokenInRoute resolves the {id} route parameter the way the PHP
// TokenInRouteRequest::tokenMeta() does: the id must match the PHP
// pattern, and the PersonalAccessTokenService must find an
// api_token_meta row for it; anything else answers the 404 the PHP
// NotFoundHttpException('Token not found.') renders. The second answer
// is nil when the token resolved; the caller then runs the policy check,
// the PHP authorize() step.
func tokenInRoute(r *web.Request) (*ApiTokenMeta, *web.Response) {
	id := r.PathValue("id")
	if !tokenIDPattern.MatchString(id) {
		return nil, compat.Error(http.StatusNotFound, "Token not found.", nil)
	}

	meta, err := NewPersonalAccessTokenService().Find(r, id)
	if err != nil {
		return nil, web.Fail(err)
	}
	if meta == nil {
		return nil, compat.Error(http.StatusNotFound, "Token not found.", nil)
	}

	return meta, nil
}

// --- DELETE api/auth/tokens/{id} ----------------------------------------------

// RevokeToken answers DELETE api/auth/tokens/{id}, the Go port of
// TokenController@destroy: it revokes the scoped token — the Passport
// token's revoked column, which is all the PHP revoke does — behind the
// PHP success envelope with the "Token revoked" message. The PHP
// RevokeTokenRequest carries no rules and its authorize() checks the
// ApiTokenPolicy@delete: the token's owner or a holder of token_manage.
func RevokeToken(r *web.Request) *web.Response {
	user := models.CurrentUser(r)

	meta, res := tokenInRoute(r)
	if res != nil {
		return res
	}

	// The PHP RevokeTokenRequest::authorize() checks the
	// ApiTokenPolicy@delete: the owner or token_manage.
	allowed, err := ApiTokenCanDelete(r, user, meta)
	if err != nil {
		return web.Fail(err)
	}
	if !allowed {
		return unauthorized()
	}

	if err := NewPersonalAccessTokenService().Revoke(r, meta); err != nil {
		return web.Fail(err)
	}

	return compat.OK(nil, compat.T(r.Context(), "Token revoked", nil))
}

// --- PATCH api/auth/tokens/{id} ------------------------------------------------

// UpdateTokenRequest is the input UpdateTokenRequest validates into, the
// Go counterpart of Ulams\Auth\Http\Requests\Tokens\UpdateTokenRequest:
// the rate_limit_per_minute field — present (even when null), an integer
// within 1..6000. Only the rate limit can change after a token is issued;
// scopes and expiry are fixed at creation. The PHP request's authorize()
// checks the ApiTokenPolicy@update; the handler runs the same check
// before the validation.
type UpdateTokenRequest struct {
	RateLimitPerMinute *int64 `json:"rate_limit_per_minute"`
}

// Rules validates the input the way UpdateTokenRequest::rules does: the
// rate_limit_per_minute field present — the key must be in the request,
// even when null — and an integer within 1..6000 when it carries a value.
func (f *UpdateTokenRequest) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.RateLimitPerMinute, rule.Present, rule.Integer, rule.Min(1), rule.Max(6000)),
	)
}

// UpdateToken answers PATCH api/auth/tokens/{id}, the Go port of
// TokenController@update: it sets (or, with null, clears) the token's
// per-minute rate limit through the PersonalAccessTokenService and
// answers the ApiTokenResource's shape behind the PHP success envelope
// with the "Token updated" message.
func UpdateToken(r *web.Request) *web.Response {
	user := models.CurrentUser(r)

	meta, res := tokenInRoute(r)
	if res != nil {
		return res
	}

	// The PHP UpdateTokenRequest::authorize() checks the
	// ApiTokenPolicy@update: the owner or token_manage.
	allowed, err := ApiTokenCanUpdate(r, user, meta)
	if err != nil {
		return web.Fail(err)
	}
	if !allowed {
		return unauthorized()
	}

	form, err := r.Validate[UpdateTokenRequest]()
	if err != nil {
		return web.Fail(err)
	}

	// The PHP $request->validated()['rate_limit_per_minute'] ?? null: the
	// present rule guarantees the key, and a null clears the limit.
	var rateLimit *int64
	if form.RateLimitPerMinute != nil {
		rateLimit = form.RateLimitPerMinute
	}

	updated, err := NewPersonalAccessTokenService().SetRateLimit(r, meta, rateLimit)
	if err != nil {
		return web.Fail(err)
	}

	return compat.OK(apiTokenResource(*updated), compat.T(r.Context(), "Token updated", nil))
}

// --- GET api/auth/tokens/{id}/usage --------------------------------------------

// TokenUsageRequest is the input the usage endpoint reads, the Go
// counterpart of Ulams\Auth\Http\Requests\Tokens\TokenUsageRequest: the
// days query parameter, a nullable integer within 1..90. The PHP
// request's authorize() checks the ApiTokenPolicy@viewUsage; the handler
// runs the same check before the validation.
type TokenUsageRequest struct {
	Days *int `json:"days"`
}

// Rules validates the input the way TokenUsageRequest::rules does: the
// days parameter an optional integer within 1..90 (MaxUsageDays).
func (f *TokenUsageRequest) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Days, rule.Integer, rule.Min(1), rule.Max(MaxUsageDays)),
	)
}

// TokenUsage answers GET api/auth/tokens/{id}/usage, the Go port of
// TokenController@usage: it answers the token's usage summary — the daily
// counters of the window, their totals and, when the token carries a
// per-minute rate limit, the current window of that limiter — behind the
// PHP success envelope with the "Token usage" message.
func TokenUsage(r *web.Request) *web.Response {
	user := models.CurrentUser(r)

	meta, res := tokenInRoute(r)
	if res != nil {
		return res
	}

	// The PHP TokenUsageRequest::authorize() checks the
	// ApiTokenPolicy@viewUsage: the owner or token_manage.
	allowed, err := ApiTokenCanViewUsage(r, user, meta)
	if err != nil {
		return web.Fail(err)
	}
	if !allowed {
		return unauthorized()
	}

	// The PHP TokenUsageRequest validates the days parameter (nullable,
	// integer, min:1, max:90) and the controller reads
	// (int) $request->input('days', 30). The framework's r.Query is
	// lenient for optional fields — it drops a parameter that fails a
	// rule or does not parse and keeps the default instead of answering
	// the 422 the PHP FormRequest does — so the port checks the raw
	// parameter against the same rules first.
	if values, sent := r.URL.Query()["days"]; sent && values[0] != "" {
		if res := checkUsageDays(values[0]); res != nil {
			return res
		}
	}

	form, err := r.Query[TokenUsageRequest]()
	if err != nil {
		return web.Fail(err)
	}

	// The PHP (int) $request->input('days', 30): the default when the
	// parameter is absent. days= — which the PHP
	// ConvertEmptyStringsToNull middleware turns into null — casts to 0,
	// which TokenUsage::summary clamps to 1.
	days := 30
	if form.Days != nil {
		days = *form.Days
	} else if _, sent := r.URL.Query()["days"]; sent {
		days = 1
	}

	summary, err := SummarizeUsage(r, meta, days)
	if err != nil {
		return web.Fail(err)
	}

	return compat.OK(summary, compat.T(r.Context(), "Token usage", nil))
}

// checkUsageDays validates the raw days parameter the way the
// TokenUsageRequest rules do (integer, min:1, max:90) and answers the 422
// the PHP FormRequest does, with the same messages.
func checkUsageDays(raw string) *web.Response {
	days, err := strconv.Atoi(raw)
	if err != nil {
		return web.Invalid("days", "The days must be an integer.")
	}
	if days < 1 {
		return web.Invalid("days", "The days must be at least 1.")
	}
	if days > MaxUsageDays {
		return web.Invalid("days", fmt.Sprintf("The days must be at most %d.", MaxUsageDays))
	}

	return nil
}