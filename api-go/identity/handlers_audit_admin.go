package identity

import (
	"slices"
	"strconv"
	"uuid"

	"go.laravel.com/model"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/compat"
)

// This file ports the identity audit admin handlers of the identity package
// (api/packages/identity/src/Http/Controllers/Admin/AuditController.php):
// the audit trail list and the hash-chain verification, behind the auth:api
// middleware, the ulams-identity-admin throttle and the identity_audit_read
// permission the controller's authorizeRead checks. The audit log service
// (Record and Verify) is task 101402; this file only wires it to the routes.
// See port/packages/identity/deviations.md.
//
// The permission is checked inside the controller in PHP
// ($request->user()->can(...), an AccessDeniedHttpException on failure); the
// port runs the same check through the permissions.Require middleware on the
// routes, which answers the generic "This action is unauthorized." 403 (the
// precedent of deviation 27).

// --- the input struct ----------------------------------------------------------

// AuditListRequest is the input the PHP index() validates into: the action
// filter (one of the known action codes), the provider filter (a uuid), the
// page cursor (an id; the entries older than it) and the page size (1..200,
// 50 when absent). All four are optional query parameters.
type AuditListRequest struct {
	Action     *string `json:"action"`
	ProviderID *string `json:"provider_id"`
	BeforeID   *int64  `json:"before_id"`
	Limit      *int    `json:"limit"`
}

// Rules validates the input the way the PHP rules do: the action an optional
// known action code, the provider id an optional uuid, the cursor an optional
// integer of at least 1 and the page size an optional integer within 1..200.
func (f *AuditListRequest) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Action, rule.String, rule.In(Actions...)),
		rule.Field(&f.ProviderID, rule.UUID),
		rule.Field(&f.BeforeID, rule.Integer, rule.Min(1)),
		rule.Field(&f.Limit, rule.Integer, rule.Min(1), rule.Max(200)),
	)
}

// checkAuditQuery validates the raw query parameters the way the PHP
// $request->validate does and answers the 422 the PHP validation does, with
// the same messages. The framework's r.Query is lenient for optional fields —
// it drops a parameter that fails a rule instead of answering the 422 — so
// the port checks the raw parameters first, the way the auth package's admin
// token audit does. An empty value reads as null, the way the PHP
// ConvertEmptyStringsToNull middleware turns it.
func checkAuditQuery(r *web.Request) *web.Response {
	query := r.URL.Query()

	// action: nullable string in the known action codes.
	if raw, ok := query["action"]; ok && raw[0] != "" {
		if !slices.Contains(Actions, raw[0]) {
			return web.Invalid("action", "The selected action is invalid.")
		}
	}

	// provider_id: nullable uuid.
	if raw, ok := query["provider_id"]; ok && raw[0] != "" {
		if _, err := uuid.Parse(raw[0]); err != nil {
			return web.Invalid("provider_id", "The provider id must be a valid UUID.")
		}
	}

	// before_id: nullable integer min:1.
	if raw, ok := query["before_id"]; ok && raw[0] != "" {
		value, err := strconv.ParseInt(raw[0], 10, 64)
		if err != nil {
			return web.Invalid("before_id", "The before id must be an integer.")
		}
		if value < 1 {
			return web.Invalid("before_id", "The before id must be at least 1.")
		}
	}

	// limit: nullable integer 1..200.
	if raw, ok := query["limit"]; ok && raw[0] != "" {
		value, err := strconv.Atoi(raw[0])
		if err != nil {
			return web.Invalid("limit", "The limit must be an integer.")
		}
		if value < 1 {
			return web.Invalid("limit", "The limit must be at least 1.")
		}
		if value > 200 {
			return web.Invalid("limit", "The limit must not be greater than 200.")
		}
	}

	return nil
}

// --- the row resource ----------------------------------------------------------

// auditEntryResource maps one audit row the way the PHP controller's map
// does: the fields the API shows — id, actor, actor_id, provider_id, action,
// subject_type, subject_id, data, ip, created_at and hash. The user_agent,
// request_id and prev_hash columns stay out, the PHP map leaving them.
func auditEntryResource(row *IdentityAudit) map[string]any {
	out := map[string]any{
		"id":           row.ID,
		"actor":        row.Actor,
		"actor_id":     row.ActorID,
		"provider_id":  row.ProviderID,
		"action":       row.Action,
		"subject_type": row.SubjectType,
		"subject_id":   row.SubjectID,
		"data":         nil,
		"ip":           row.IP,
		"created_at":   iso8601Time(row.CreatedAt),
		"hash":         row.Hash,
	}

	if row.Data != nil {
		out["data"] = row.Data.V
	}

	return out
}

// --- the handlers ---------------------------------------------------------------

// AdminAuditIndex answers GET api/admin/identity/audit, the Go port of
// AuditController@index: the tenant's identity audit trail, newest first,
// narrowed by the optional action, provider and cursor filters and capped by
// the optional limit (50 when absent). Each row carries the fields the PHP
// controller maps. The rows live in the tenant's own database, so another
// tenant's audit trail never appears here.
func AdminAuditIndex(r *web.Request) *web.Response {
	if res := checkAuditQuery(r); res != nil {
		return res
	}

	form, err := r.Query[AuditListRequest]()
	if err != nil {
		return web.Fail(err)
	}

	// The PHP (int) ($data['limit'] ?? 50): 50 when absent.
	limit := 50
	if form.Limit != nil {
		limit = *form.Limit
	}

	query := model.Query[IdentityAudit]().
		When(form.Action != nil, func(q *model.Builder[IdentityAudit]) *model.Builder[IdentityAudit] {
			return q.WhereEq("action", *form.Action)
		}).
		When(form.ProviderID != nil, func(q *model.Builder[IdentityAudit]) *model.Builder[IdentityAudit] {
			return q.WhereEq("provider_id", *form.ProviderID)
		}).
		When(form.BeforeID != nil, func(q *model.Builder[IdentityAudit]) *model.Builder[IdentityAudit] {
			return q.Where("id", "<", *form.BeforeID)
		}).
		OrderByDesc("id").
		Limit(limit)

	rows, err := query.Get(r)
	if err != nil {
		return web.Fail(err)
	}

	items := make([]map[string]any, 0, len(rows))
	for i := range rows {
		items = append(items, auditEntryResource(&rows[i]))
	}

	// The PHP sendResponse carries the empty default message.
	return compat.OK(items, "")
}

// AdminAuditVerify answers GET api/admin/identity/audit/verify, the Go port
// of AuditController@verify: it recomputes the hash chain of the tenant's
// identity audit trail through the audit log service and answers the
// {ok, checked, broken_id, reason} result behind the PHP success envelope.
func AdminAuditVerify(r *web.Request) *web.Response {
	result, err := Verify(r)
	if err != nil {
		return web.Fail(err)
	}

	return compat.OK(result, "")
}