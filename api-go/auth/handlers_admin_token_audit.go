package auth

import (
	"fmt"
	"strconv"
	"time"

	"go.laravel.com/model"
	"go.laravel.com/pagination"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/compat"
	"app/models"
)

// This file ports the auth package's admin token audit handlers
// (task 101325): TokenAdminController@usage, @audit and @agentAudit
// (api/packages/auth/src/Http/Controllers/Admin/TokenAdminController.php,
// ADR 0074), with the TokenUsageRequest, TokenAuditRequest and
// AgentAuditListRequest rules and the ApiTokenPolicy@viewUsage,
// @viewAudit and @manage checks the PHP requests' authorize() methods
// carry. The responses go through the compat envelopes with the PHP
// messages; the AgentAuditResource shape lives in resources.go
// (agentAuditResource). The TokenUsage support class and the
// AgentAuditLog model are tasks 101305 and 101301 and the policies
// task 101309; this file only wires them to the routes.
//
// The PHP FormRequests carry the policy checks in their authorize()
// methods, which run before the validation and resolve the token first:
// the Go port runs the same steps in the same order — resolve the {id}
// route parameter (the 404 for an unknown token precedes the 403 and the
// 422), run the policy check, then validate — the way the package's
// other handlers do (handlers_user_token_manage.go,
// handlers_admin_tokens.go). See port/packages/auth/deviations.md.

// --- GET api/admin/tokens/{id}/usage -------------------------------------------

// AdminTokenUsage answers GET api/admin/tokens/{id}/usage, the Go port of
// TokenAdminController@usage. The PHP admin controller and the user
// TokenController carry the same usage body — the same TokenUsageRequest,
// the same ApiTokenPolicy@viewUsage check (the token's owner or a holder
// of token_manage) and the same "Token usage" response — so the port
// answers it with the user handler (handlers_user_token_manage.go), the
// way the admin destroy and update delegate to the user handlers.
func AdminTokenUsage(r *web.Request) *web.Response {
	return TokenUsage(r)
}

// --- GET api/admin/tokens/{id}/audit -------------------------------------------

// TokenAuditRequest is the input the audit endpoint reads, the Go
// counterpart of Ulams\Auth\Http\Requests\Tokens\TokenAuditRequest: the
// per_page and page query parameters, nullable integers. The PHP request
// extends TokenInRouteRequest and its authorize() checks the
// ApiTokenPolicy@viewAudit; the handler runs the same check before the
// validation.
type TokenAuditRequest struct {
	PerPage *int `json:"per_page"`
	Page    *int `json:"page"`
}

// Rules validates the input the way TokenAuditRequest::rules does: the
// per_page an optional integer within 1..200 and the page an optional
// integer of at least 1.
func (f *TokenAuditRequest) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.PerPage, rule.Integer, rule.Min(1), rule.Max(200)),
		rule.Field(&f.Page, rule.Integer, rule.Min(1)),
	)
}

// AdminTokenAudit answers GET api/admin/tokens/{id}/audit, the Go port of
// TokenAdminController@audit: one page of the token's agent audit log
// rows, newest first, behind the PHP pagination envelope with the "Token
// audit log" message. The PHP sendResponseForResource wraps the
// paginator in the sendResponseWithMeta envelope; the port answers the
// same shape through compat.Paginated.
func AdminTokenAudit(r *web.Request) *web.Response {
	user := models.CurrentUser(r)

	meta, res := tokenInRoute(r)
	if res != nil {
		return res
	}

	// The PHP TokenAuditRequest::authorize() checks the
	// ApiTokenPolicy@viewAudit: the owner or token_manage.
	allowed, err := ApiTokenCanViewAudit(r, user, meta)
	if err != nil {
		return web.Fail(err)
	}
	if !allowed {
		return unauthorized()
	}

	// The PHP TokenAuditRequest validates the query parameters (per_page
	// nullable integer 1..200, page nullable integer min:1) and the
	// controller reads (int) $request->input('per_page', 50). The
	// framework's r.Query is lenient for optional fields — it drops a
	// parameter that fails a rule instead of answering the 422 the PHP
	// FormRequest does — so the port checks the raw parameters first, the
	// way the admin list's checkAdminListQuery does.
	if res := checkTokenAuditQuery(r); res != nil {
		return res
	}

	form, err := r.Query[TokenAuditRequest]()
	if err != nil {
		return web.Fail(err)
	}

	// The PHP (int) $request->input('per_page', 50) — the audit default
	// is 50, not the compat.DefaultPerPage the other endpoints carry —
	// and the paginate()'s page parameter, 1 when absent.
	perPage := 50
	if form.PerPage != nil {
		perPage = *form.PerPage
	}

	page := 1
	if form.Page != nil {
		page = *form.Page
	}

	paginator, err := model.Query[AgentAuditLog]().
		WhereEq("token_id", meta.TokenID).
		OrderByDesc("id").
		Paginate(r, pagination.Page{Number: page, Size: perPage})
	if err != nil {
		return web.Fail(err)
	}

	return compat.Paginated(r, paginator.Map(func(row AgentAuditLog) map[string]any {
		return agentAuditResource(row)
	}), compat.T(r.Context(), "Token audit log", nil))
}

// checkTokenAuditQuery validates the raw query parameters the way the
// TokenAuditRequest rules do and answers the 422 the PHP FormRequest
// does, with the same messages. An empty value reads as null, the way the
// PHP ConvertEmptyStringsToNull middleware turns it.
func checkTokenAuditQuery(r *web.Request) *web.Response {
	query := r.URL.Query()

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

// --- GET api/admin/agent-audit --------------------------------------------------

// AgentAuditListRequest is the input the agent audit endpoint reads, the
// Go counterpart of Ulams\Auth\Http\Requests\Tokens\
// AgentAuditListRequest: the token_id, user_id, from, to, per_page and
// page query parameters, all nullable. The PHP request's authorize()
// checks the ApiTokenPolicy@manage against the signed-in user; the
// handler runs the same check before the validation.
type AgentAuditListRequest struct {
	TokenID *string `json:"token_id"`
	UserID  *int64  `json:"user_id"`
	From    *string `json:"from"`
	To      *string `json:"to"`
	PerPage *int    `json:"per_page"`
	Page    *int    `json:"page"`
}

// Rules validates the input the way AgentAuditListRequest::rules does:
// the token_id an optional string of at most 100 characters, the user_id
// an optional integer of at least 1, the from and to optional dates, the
// per_page an optional integer within 1..200 and the page an optional
// integer of at least 1. The PHP after_or_equal:from cross-check runs in
// checkAgentAuditQuery instead of the framework's rule.AfterOrEqual: the
// framework's rule fails when the compared field is absent, the PHP rule
// passes (see port/packages/auth/deviations.md).
func (f *AgentAuditListRequest) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.TokenID, rule.String, rule.Max(100)),
		rule.Field(&f.UserID, rule.Integer, rule.Min(1)),
		rule.Field(&f.From, rule.Date),
		rule.Field(&f.To, rule.Date),
		rule.Field(&f.PerPage, rule.Integer, rule.Min(1), rule.Max(200)),
		rule.Field(&f.Page, rule.Integer, rule.Min(1)),
	)
}

// AgentAudit answers GET api/admin/agent-audit, the Go port of
// TokenAdminController@agentAudit: one page of the tenant's agent audit
// log, newest first, optionally narrowed to one token and one user and to
// a creation window, behind the PHP pagination envelope with the "Agent
// audit log" message.
func AgentAudit(r *web.Request) *web.Response {
	user := models.CurrentUser(r)

	// The PHP AgentAuditListRequest::authorize() checks the
	// ApiTokenPolicy@manage: the user may read the whole agent audit log
	// when it holds token_manage.
	allowed, err := ApiTokenCanManage(r, user)
	if err != nil {
		return web.Fail(err)
	}
	if !allowed {
		return unauthorized()
	}

	// The PHP FormRequest validates the six query parameters and answers
	// the 422 for an invalid one; the port checks the raw parameters
	// first, the way the admin list's checkAdminListQuery does.
	if res := checkAgentAuditQuery(r); res != nil {
		return res
	}

	form, err := r.Query[AgentAuditListRequest]()
	if err != nil {
		return web.Fail(err)
	}

	// The PHP $request->filled($column) checks: a present, non-empty
	// parameter narrows the query; an absent or empty one is no filter.
	// The from and to bound the created_at column the way the PHP
	// $request->date() reads do — a date string the database compares
	// against the timestamp.
	query := model.Query[AgentAuditLog]().OrderByDesc("id")

	if form.TokenID != nil {
		query = query.WhereEq("token_id", *form.TokenID)
	}
	if form.UserID != nil {
		query = query.WhereEq("user_id", *form.UserID)
	}
	if form.From != nil {
		query = query.Where("created_at", ">=", *form.From)
	}
	if form.To != nil {
		query = query.Where("created_at", "<=", *form.To)
	}

	// The PHP (int) $request->input('per_page', 50) — the audit default
	// is 50 — and the paginate()'s page parameter, 1 when absent.
	perPage := 50
	if form.PerPage != nil {
		perPage = *form.PerPage
	}

	page := 1
	if form.Page != nil {
		page = *form.Page
	}

	paginator, err := query.Paginate(r, pagination.Page{Number: page, Size: perPage})
	if err != nil {
		return web.Fail(err)
	}

	return compat.Paginated(r, paginator.Map(func(row AgentAuditLog) map[string]any {
		return agentAuditResource(row)
	}), compat.T(r.Context(), "Agent audit log", nil))
}

// checkAgentAuditQuery validates the raw query parameters the way the
// AgentAuditListRequest rules do and answers the 422 the PHP FormRequest
// does, with the same messages. An empty value reads as null, the way the
// PHP ConvertEmptyStringsToNull middleware turns it.
func checkAgentAuditQuery(r *web.Request) *web.Response {
	query := r.URL.Query()

	// token_id: nullable, string, max:100.
	if raw, ok := query["token_id"]; ok && raw[0] != "" {
		if len(raw[0]) > 100 {
			return web.Invalid("token_id", "The token id may not be greater than 100 characters.")
		}
	}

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

	// from and to: nullable, date. The PHP after_or_equal:from
	// cross-check runs here too, and only when both dates are present:
	// the framework's rule.AfterOrEqual fails when the compared field is
	// absent, the PHP rule passes (compare against null), so the port
	// compares the two dates only when both carry one.
	var from, to time.Time
	var hasFrom, hasTo bool
	if raw, ok := query["from"]; ok && raw[0] != "" {
		value, err := time.Parse(time.DateOnly, raw[0])
		if err != nil {
			return web.Invalid("from", "The from is not a valid date.")
		}
		from, hasFrom = value, true
	}
	if raw, ok := query["to"]; ok && raw[0] != "" {
		value, err := time.Parse(time.DateOnly, raw[0])
		if err != nil {
			return web.Invalid("to", "The to is not a valid date.")
		}
		to, hasTo = value, true
	}
	if hasFrom && hasTo && to.Before(from) {
		return web.Invalid("to", fmt.Sprintf("The to must be a date after or equal to %s.", query["from"][0]))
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