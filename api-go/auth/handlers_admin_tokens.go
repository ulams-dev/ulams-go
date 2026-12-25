package auth

import (
	"slices"
	"strconv"
	"strings"

	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/compat"
	"app/models"
)

// This file ports the auth package's admin scoped-token handlers
// (task 101324): TokenAdminController@index, @destroy and @update
// (api/packages/auth/src/Http/Controllers/Admin/TokenAdminController.php,
// ADR 0074), with the AdminListTokensRequest's rules and the
// ApiTokenPolicy@manage, @delete and @update checks the PHP requests'
// authorize() methods carry. The responses go through the compat
// envelopes with the PHP messages; the resource shape lives in
// resources.go (apiTokenResource). The token services are tasks 101305
// and 101306 and the policies task 101309; this file only wires them to
// the routes.
//
// The PHP TokenAdminController@destroy and @update carry the same bodies
// as the user TokenController@destroy and @update — the same
// RevokeTokenRequest and UpdateTokenRequest, the same ApiTokenPolicy
// checks (the token's owner or a holder of token_manage) and the same
// responses — so the port answers them with the handlers_user_token_manage.go
// handlers; only the admin list is new. See
// port/packages/auth/deviations.md.

// --- GET api/admin/tokens ------------------------------------------------------

// adminListKinds is the set the AdminListTokensRequest's kind rule
// carries: the ApiTokenMeta::KINDS values plus the scim kind, the
// [...ApiTokenMeta::KINDS, ApiTokenMeta::KIND_SCIM] the PHP rule names.
var adminListKinds = append(slices.Clone(ApiTokenKinds), ApiTokenKindScim)

// AdminListTokensRequest is the input AdminListTokens validates into, the
// Go counterpart of Ulams\Auth\Http\Requests\Tokens\
// AdminListTokensRequest: the user_id, kind, include_revoked, per_page
// and page query parameters, all nullable. The PHP request's authorize()
// checks the ApiTokenPolicy@manage against the signed-in user; the
// handler runs the same check before the validation.
type AdminListTokensRequest struct {
	UserID         *int64  `json:"user_id"`
	Kind           *string `json:"kind"`
	IncludeRevoked bool    `json:"include_revoked"`
	PerPage        *int    `json:"per_page"`
	Page           *int    `json:"page"`
}

// Rules validates the input the way AdminListTokensRequest::rules does:
// the user_id an optional integer of at least 1, the kind one of the
// token kinds, the include_revoked an optional boolean, the per_page an
// optional integer within 1..200 and the page an optional integer of at
// least 1.
func (f *AdminListTokensRequest) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.UserID, rule.Integer, rule.Min(1)),
		rule.Field(&f.Kind, rule.In(adminListKinds...)),
		rule.Field(&f.IncludeRevoked, rule.Boolean),
		rule.Field(&f.PerPage, rule.Integer, rule.Min(1), rule.Max(200)),
		rule.Field(&f.Page, rule.Integer, rule.Min(1)),
	)
}

// AdminListTokens answers GET api/admin/tokens, the Go port of
// TokenAdminController@index: one page of every user's scoped tokens of
// the tenant, newest first, optionally narrowed to one user and one kind,
// behind the PHP pagination envelope with the "Token list" message. The
// PHP sendResponseForResource wraps the paginator in the
// sendResponseWithMeta envelope; the port answers the same shape through
// compat.Paginated.
func AdminListTokens(r *web.Request) *web.Response {
	user := models.CurrentUser(r)

	// The PHP AdminListTokensRequest::authorize() checks the
	// ApiTokenPolicy@manage: the user may list every user's tokens when
	// it holds token_manage.
	allowed, err := ApiTokenCanManage(r, user)
	if err != nil {
		return web.Fail(err)
	}
	if !allowed {
		return unauthorized()
	}

	// The PHP FormRequest validates the query parameters and answers the
	// 422 for an invalid one; the framework's r.Query is lenient for
	// optional fields — it drops a parameter that fails a rule instead of
	// answering the 422 — so the port checks the raw parameters first,
	// the way the usage handler's checkUsageDays does.
	if res := checkAdminListQuery(r); res != nil {
		return res
	}

	form, err := r.Query[AdminListTokensRequest]()
	if err != nil {
		return web.Fail(err)
	}

	// The PHP $request->filled('user_id') ? (int) $request->input('user_id') : null
	// and $request->input('kind'): the validation above guarantees a
	// present parameter carries a value, and an absent or empty one stays
	// nil — no filter.
	var userID *int64
	if form.UserID != nil {
		userID = form.UserID
	}

	var kind *string
	if form.Kind != nil {
		kind = form.Kind
	}

	// The PHP (int) $request->input('per_page', 25) — the admin list's
	// default is 25, not the compat.DefaultPerPage the other endpoints
	// carry — and the paginate()'s page parameter, 1 when absent.
	perPage := 25
	if form.PerPage != nil {
		perPage = *form.PerPage
	}

	page := 1
	if form.Page != nil {
		page = *form.Page
	}

	paginator, err := NewPersonalAccessTokenService().PaginateAll(r, userID, kind, form.IncludeRevoked, perPage, page)
	if err != nil {
		return web.Fail(err)
	}

	return compat.Paginated(r, paginator.Map(func(meta ApiTokenMeta) map[string]any {
		return apiTokenResource(meta)
	}), compat.T(r.Context(), "Token list", nil))
}

// checkAdminListQuery validates the raw query parameters the way the
// AdminListTokensRequest rules do and answers the 422 the PHP FormRequest
// does, with the same messages. An empty value reads as null, the way the
// PHP ConvertEmptyStringsToNull middleware turns it.
func checkAdminListQuery(r *web.Request) *web.Response {
	query := r.URL.Query()

	// user_id: nullable, integer, min:1.
	if raw, ok := query["user_id"]; ok && raw[0] != "" {
		value, err := strconv.ParseInt(raw[0], 10, 64)
		if err != nil {
			return web.Invalid("user_id", "The user id must be an integer.")
		}
		if value < 1 {
			return web.Invalid("user_id", "The user id must be at least 1.")
		}
	}

	// kind: nullable, one of the token kinds.
	if raw, ok := query["kind"]; ok && raw[0] != "" {
		if !slices.Contains(adminListKinds, raw[0]) {
			return web.Invalid("kind", "The selected kind is invalid.")
		}
	}

	// include_revoked: nullable, boolean. The accepted set matches the
	// PHP boolean rule and the framework's binder; the rule.Boolean in
	// the struct's Rules carries the framework's narrower set, which the
	// bound values always satisfy.
	if raw, ok := query["include_revoked"]; ok && raw[0] != "" {
		switch strings.ToLower(raw[0]) {
		case "1", "true", "on", "yes", "0", "false", "off", "no":
		default:
			return web.Invalid("include_revoked", "The include revoked must be true or false.")
		}
	}

	// per_page: nullable, integer, min:1, max:200.
	if raw, ok := query["per_page"]; ok && raw[0] != "" {
		value, err := strconv.Atoi(raw[0])
		if err != nil {
			return web.Invalid("per_page", "The per page must be an integer.")
		}
		if value < 1 {
			return web.Invalid("per_page", "The per page must be at least 1.")
		}
		if value > 200 {
			return web.Invalid("per_page", "The per page must be at most 200.")
		}
	}

	// page: nullable, integer, min:1.
	if raw, ok := query["page"]; ok && raw[0] != "" {
		value, err := strconv.Atoi(raw[0])
		if err != nil {
			return web.Invalid("page", "The page must be an integer.")
		}
		if value < 1 {
			return web.Invalid("page", "The page must be at least 1.")
		}
	}

	return nil
}

// --- DELETE api/admin/tokens/{id} ----------------------------------------------

// AdminRevokeToken answers DELETE api/admin/tokens/{id}, the Go port of
// TokenAdminController@destroy. The PHP admin controller and the user
// TokenController carry the same destroy body — the same
// RevokeTokenRequest, the same ApiTokenPolicy@delete check (the token's
// owner or a holder of token_manage) and the same "Token revoked"
// response — so the port answers it with the user handler.
func AdminRevokeToken(r *web.Request) *web.Response {
	return RevokeToken(r)
}

// --- PATCH api/admin/tokens/{id} ------------------------------------------------

// AdminUpdateToken answers PATCH api/admin/tokens/{id}, the Go port of
// TokenAdminController@update. The PHP admin controller and the user
// TokenController carry the same update body — the same
// UpdateTokenRequest, the same ApiTokenPolicy@update check (the token's
// owner or a holder of token_manage) and the same "Token updated"
// response — so the port answers it with the user handler.
func AdminUpdateToken(r *web.Request) *web.Response {
	return UpdateToken(r)
}