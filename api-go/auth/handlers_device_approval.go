package auth

import (
	"errors"
	"net/http"
	"time"

	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/compat"
	"app/models"
	"app/tenancy"
)

// This file ports the auth package's three RFC 8628 device login approval
// handlers (ADR 0075), the Go counterparts of DeviceAuthController@show,
// @approve and @deny (api/packages/auth/src/Http/Controllers/
// DeviceAuthController.php): the pending device request read (GET
// api/auth/device/requests/{user_code}), the approval (POST …/approve) and
// the denial (POST …/deny). All three are used by the approval page in the
// web app with the signed-in user's login token and answer in the usual
// {success, message, data} envelope; they sit behind the auth:api guard and
// the ulams-device-approve throttle (routes.go).
//
// The PHP FormRequests (Device/DeviceRequestInRouteRequest and its three
// subclasses) carry the policy checks in their authorize() methods, which
// run before the validation and resolve the pending request first: the Go
// port runs the same steps in the same order — resolve the {user_code}
// route parameter to the pending, unexpired authorization (the 404 for an
// unknown or expired code precedes the 403 and the 422), run the
// DeviceAuthorizationPolicy check (the isPending gate, policies.go), then
// validate — the way the package's other handlers do. The device
// authorization itself lives in DeviceAuthorizationService
// (device_authorization_service.go, task 101306); this file only wires it
// to the routes. See port/packages/auth/deviations.md.

// The expiry constants of DeviceAuthController: DEFAULT_EXPIRY_DAYS and
// EXPIRY_OPTIONS. The approval page offers the expiry options the token
// lifetime ceiling admits; the default lifetime is the smaller of the two.
const (
	// DeviceDefaultExpiryDays is DeviceAuthController::DEFAULT_EXPIRY_DAYS.
	DeviceDefaultExpiryDays = 90
)

// DeviceExpiryOptions is the Go port of DeviceAuthController::EXPIRY_OPTIONS:
// the expiry options the approval page offers, in days.
var DeviceExpiryOptions = []int{7, 30, 90}

// deviceRequestInRoute resolves the {user_code} route parameter the way the
// PHP DeviceRequestInRouteRequest::authorization() does: the pending,
// unexpired authorization for the user code as typed (any case, with or
// without the dash), or the 404 the PHP NotFoundHttpException('This code is
// unknown or has expired.') renders. The policy argument is the
// DeviceAuthorizationPolicy check the PHP authorize() method runs against
// the resolved authorization (the isPending gate); a denied one answers the
// 403 the PHP AccessDeniedHttpException renders. The second answer is nil
// when the request resolved and passed the policy; the caller then validates
// its input, the PHP FormRequest's validation step.
func deviceRequestInRoute(r *web.Request, policy func(*DeviceAuthorization) bool) (*DeviceAuthorization, *web.Response) {
	authorization, err := NewDeviceAuthorizationService().FindPendingByUserCode(r, r.PathValue("user_code"))
	if err != nil {
		return nil, web.Fail(err)
	}
	if authorization == nil {
		return nil, compat.Error(http.StatusNotFound, "This code is unknown or has expired.", nil)
	}

	if !policy(authorization) {
		return nil, unauthorized()
	}

	return authorization, nil
}

// deviceUserCodeDisplay formats a normalized user code the way the PHP show
// handler does: substr($code, 0, 4) . '-' . substr($code, 4), the XXXX-XXXX
// form. PHP's substr answers the whole string for a short one and the empty
// string past its end, so a code of four letters or fewer keeps the trailing
// dash.
func deviceUserCodeDisplay(normalized string) string {
	if len(normalized) <= 4 {
		return normalized + "-"
	}

	return normalized[:4] + "-" + normalized[4:]
}

// deviceExpiryOptions filters DeviceExpiryOptions the way the PHP show
// handler does: array_filter(EXPIRY_OPTIONS, fn ($d) => $d <= maxDays()),
// re-indexed — the expiry options the token lifetime ceiling admits.
func deviceExpiryOptions(maxDays int) []int {
	options := make([]int, 0, len(DeviceExpiryOptions))
	for _, days := range DeviceExpiryOptions {
		if days <= maxDays {
			options = append(options, days)
		}
	}

	return options
}

// --- GET api/auth/device/requests/{user_code} ----------------------------------

// ShowDeviceRequest answers GET api/auth/device/requests/{user_code}, the Go
// port of DeviceAuthController@show: the pending device request behind the
// PHP success envelope with the "Device request" message — the normalized
// user code, the client and agent names, the requested scopes, the IP and
// user agent the start carried, the timestamps, the seconds left until the
// expiry and the expiry options the token lifetime ceiling admits. The PHP
// ShowDeviceRequestRequest carries no rules and its authorize() checks the
// DeviceAuthorizationPolicy@view (the isPending gate); the handler runs the
// same check before it answers.
func ShowDeviceRequest(r *web.Request) *web.Response {
	authorization, res := deviceRequestInRoute(r, DeviceAuthorizationCanView)
	if res != nil {
		return res
	}

	// The PHP reads TokenScopes::maxDays() without a host, which falls back
	// to request()->getHost(); the port passes the request's host.
	host := tenancy.ResolveHost(r)
	maxDays := MaxDays(r, host)

	return compat.OK(map[string]any{
		"user_code":               deviceUserCodeDisplay(NormalizeUserCode(r.PathValue("user_code"))),
		"client_name":             authorization.ClientName,
		"agent_name":              authorization.AgentName,
		"requested_scopes":        authorization.RequestedScopes.V,
		"ip":                      authorization.IP,
		"user_agent":              authorization.UserAgent,
		"created_at":              iso8601(authorization.CreatedAt),
		"expires_at":              iso8601(authorization.ExpiresAt),
		"expires_in":              max(0, int(time.Until(authorization.ExpiresAt).Seconds())),
		"expiry_options_days":     deviceExpiryOptions(maxDays),
		"default_expires_in_days": min(DeviceDefaultExpiryDays, maxDays),
		"max_expires_in_days":     maxDays,
	}, compat.T(r.Context(), "Device request", nil))
}

// --- POST api/auth/device/requests/{user_code}/approve --------------------------

// ApproveDeviceRequestInput is the input ApproveDeviceRequest validates
// into, the Go counterpart of Ulams\Auth\Http\Requests\Device\
// ApproveDeviceRequestRequest: the approved scopes (required, 1 to 40 known
// scopes) and the lifetime in days (nullable). The PHP request's authorize()
// checks the DeviceAuthorizationPolicy@approve; the handler runs the same
// check before the validation.
type ApproveDeviceRequestInput struct {
	Scopes        []string `json:"scopes"`
	ExpiresInDays *int     `json:"expires_in_days"`

	// maxDays is the lifetime ceiling the expires_in_days rule carries,
	// TokenScopes::maxDays($this->getHost()) in the PHP request. The
	// handler sets it from the request's host before the validation; the
	// binder skips unexported fields, so a client cannot set it.
	maxDays int
}

// Rules validates the input the way ApproveDeviceRequestRequest::rules does:
// the scopes a required list of 1 to 40 known scopes — the PHP in: rule
// against TokenScopes::all(), which carries no @presets — and the lifetime
// an integer within 1..maxDays.
func (f *ApproveDeviceRequestInput) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Scopes, rule.Required, rule.Min(1), rule.Max(40),
			rule.Each(rule.Required, rule.String, rule.In(AllScopes()...))),
		rule.Field(&f.ExpiresInDays, rule.Integer, rule.Min(1), rule.Max(f.maxDays)),
	)
}

// ApproveDeviceRequest answers POST api/auth/device/requests/{user_code}/approve,
// the Go port of DeviceAuthController@approve: it approves the pending
// device request — the service mints a scoped token for the approver with
// the approved ∩ requested scopes — behind the PHP success envelope with the
// "Approved. The CLI collects its token on the next poll." message and the
// row's status, the approved scopes and the token id. The PHP
// ApproveDeviceRequestRequest carries the policy check in its authorize()
// (the DeviceAuthorizationPolicy@approve, the isPending gate), which runs
// before the validation. The PHP catch of the InvalidArgumentException
// answers the sendError 422; the port renders the service's *ServiceError
// the same way (handlers_user_tokens.go).
func ApproveDeviceRequest(r *web.Request) *web.Response {
	authorization, res := deviceRequestInRoute(r, DeviceAuthorizationCanApprove)
	if res != nil {
		return res
	}

	host := tenancy.ResolveHost(r)

	form := ApproveDeviceRequestInput{maxDays: MaxDays(r, host)}
	if err := r.ValidateInto(&form); err != nil {
		return web.Fail(err)
	}

	// The PHP (int) ($request->input('expires_in_days') ?:
	// min(self::DEFAULT_EXPIRY_DAYS, TokenScopes::maxDays())): a missing or
	// zero lifetime falls back to the default, the smaller of the two.
	expiresInDays := min(DeviceDefaultExpiryDays, form.maxDays)
	if form.ExpiresInDays != nil && *form.ExpiresInDays != 0 {
		expiresInDays = *form.ExpiresInDays
	}

	row, err := NewDeviceAuthorizationService().Approve(r, host, authorization,
		models.CurrentUser(r), form.Scopes, expiresInDays)

	var serviceErr *ServiceError
	if errors.As(err, &serviceErr) {
		return compat.Error(serviceErr.Status, serviceErr.Message, nil)
	}
	if err != nil {
		return web.Fail(err)
	}

	var approvedScopes []string
	if row.ApprovedScopes != nil {
		approvedScopes = row.ApprovedScopes.V
	}

	return compat.OK(map[string]any{
		"status":   row.Status,
		"scopes":   approvedScopes,
		"token_id": row.TokenID,
	}, compat.T(r.Context(), "Approved. The CLI collects its token on the next poll.", nil))
}

// --- POST api/auth/device/requests/{user_code}/deny -----------------------------

// DenyDeviceRequest answers POST api/auth/device/requests/{user_code}/deny,
// the Go port of DeviceAuthController@deny: it denies the pending device
// request behind the PHP success envelope with the "Denied" message and the
// row's status. The PHP DenyDeviceRequestRequest carries no rules and its
// authorize() checks the DeviceAuthorizationPolicy@deny (the isPending
// gate); the handler runs the same check before it answers. The PHP catch
// of the InvalidArgumentException answers the sendError 422; the port
// renders the service's *ServiceError the same way.
func DenyDeviceRequest(r *web.Request) *web.Response {
	authorization, res := deviceRequestInRoute(r, DeviceAuthorizationCanDeny)
	if res != nil {
		return res
	}

	row, err := NewDeviceAuthorizationService().Deny(r, authorization)

	var serviceErr *ServiceError
	if errors.As(err, &serviceErr) {
		return compat.Error(serviceErr.Status, serviceErr.Message, nil)
	}
	if err != nil {
		return web.Fail(err)
	}

	return compat.OK(map[string]any{
		"status": row.Status,
	}, compat.T(r.Context(), "Denied", nil))
}