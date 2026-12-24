package auth

import (
	"errors"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"go.laravel.com/rate"
	"go.laravel.com/web"
)

// EnforceTokenScopes is the Go port of
// Ulams\Auth\Http\Middleware\EnforceTokenScopes (ADR 0074): it enforces the
// scopes of a scoped personal access token. Only tokens with an
// api_token_meta row are affected; login, LTI and demo tokens behave as
// before.
//
// GET/HEAD need `<area>:read`, everything else `<area>:write`; `*` passes. A
// route that is not in the token-scopes map is denied (fail closed). Scopes
// only narrow: the user's own permissions are still checked by the route's
// policies. A token limited to resources (resource_ids) can call only routes
// that name a resource in the map, and only one of its own.
type EnforceTokenScopes struct{}

// Handle enforces the token's scopes, its resource limits and its per-token
// rate limit. A request without a scoped token passes untouched.
func (EnforceTokenScopes) Handle(r *web.Request, next web.Next) *web.Response {
	tc, err := Resolve(r)
	if err != nil {
		return web.Fail(err)
	}
	if tc == nil {
		return next(r)
	}

	// Cache the resolved context for the rest of the request, the PHP
	// request-attribute bag's cache: RecordAgentAudit's post-response work
	// and any handler that needs the token's resource ids (the PHP
	// 'ulams.token_resource_ids' attribute) reads it back through Resolve.
	r = r.WithContext(WithTokenContext(r, tc))

	route := r.Route()

	var requirement *ScopeRequirement
	if route.URI != "" {
		requirement = Requirement(route.URI, r.Method)
	}

	area := ""
	if requirement != nil {
		area = requirement.Area
	}

	// Share the area with RecordAgentAudit, the PHP
	// 'ulams.scope_area' request attribute: the audit middleware reads it
	// after the response to decide whether a read is audited.
	if state, ok := r.Value(auditStateKey{}).(*auditState); ok {
		state.area = area
	}

	// A SCIM token belongs to one provider's service user: it is for the
	// identity provider's provisioning client and nothing else, so it never
	// reaches the public, admin or learner API (ADR 0121).
	if tc.Meta.Kind == ApiTokenKindScim && area != "scim" {
		return deny("A SCIM token can only be used on the SCIM endpoints.", "scope_forbidden", nil)
	}
	if area == "none" {
		return deny("This endpoint cannot be used with an API token. Sign in with your account instead.", "scope_forbidden", nil)
	}
	if area != "public" {
		if requirement == nil {
			return deny("This endpoint is not available to scoped API tokens.", "scope_unmapped", nil)
		}
		if !Allows(tc.Scopes, area, requirement.Write) {
			level := "read"
			if requirement.Write {
				level = "write"
			}
			needed := area + ":" + level

			return deny("This token lacks the "+needed+" scope.", "scope_missing", []string{needed})
		}
	}

	if area != "public" && tc.Meta.ResourceIDs != nil && len(tc.Meta.ResourceIDs.V) > 0 &&
		!withinResources(r, requirement.Resource, tc.Meta.ResourceIDs.V) {
		return deny("This token is limited to specific resources and cannot call this endpoint or resource.", "resource_limited", nil)
	}

	// The per-token rate limit, the PHP RateLimiter::tooManyAttempts/hit on
	// the EnforceKey. rate.Attempt records the attempt and checks the limit
	// in one step.
	if limit := tc.Meta.RateLimitPerMinute; limit != nil {
		if _, err := rate.Attempt(r, EnforceKeyFor(tc.TokenID), rate.PerMinute(int(*limit))); err != nil {
			var tooMany *rate.TooManyAttemptsError
			if !errors.As(err, &tooMany) {
				return web.Fail(err)
			}

			// The PHP 'ulams.rate_limited' attribute: the usage counters
			// count the request as rate_limited, not as an error.
			if state, ok := r.Value(auditStateKey{}).(*auditState); ok {
				state.rateLimited = true
			}

			return web.JSON(map[string]any{
				"success": false,
				"message": "This token exceeded its rate limit.",
				"error":   "rate_limited",
			}).WithStatus(http.StatusTooManyRequests).
				WithHeader("Retry-After", strconv.Itoa(max(int(math.Ceil(tooMany.RetryAfter.Seconds())), 1)))
		}
	}

	return next(r)
}

// withinResources is the Go port of the PHP EnforceTokenScopes::
// withinResources: a limited token passes on a route that names a resource
// (Param, with the optional Prefix the id carries in the URL) when that
// resource is one of its own. Optional lets the routes of the same family
// that name none (a service document, a metadata document) through; they
// must filter what they show by the token themselves.
func withinResources(r *web.Request, resource *ScopeResource, allowed []string) bool {
	if resource == nil {
		return false
	}

	value := r.PathValue(resource.Param)
	if value == "" {
		return resource.Optional
	}

	if resource.Prefix != "" {
		if !strings.HasPrefix(value, resource.Prefix) {
			return false
		}
		value = strings.TrimPrefix(value, resource.Prefix)
	}

	return slices.Contains(allowed, value)
}

// deny is the Go port of the PHP EnforceTokenScopes::deny: the
// {"success": false, "message": ..., "error": ..., "required": [...]}
// envelope with a 403. The required list serializes as [] when empty, the
// way PHP's empty array does.
func deny(message, code string, required []string) *web.Response {
	if required == nil {
		required = []string{}
	}

	return web.JSON(map[string]any{
		"success":  false,
		"message":  message,
		"error":    code,
		"required": required,
	}).WithStatus(http.StatusForbidden)
}
