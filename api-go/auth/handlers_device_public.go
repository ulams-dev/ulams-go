package auth

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/core"
	"app/tenancy"
)

// This file ports the auth package's two public RFC 8628 device login
// handlers (ADR 0075), the Go counterparts of DeviceAuthController@code and
// DeviceAuthController@token
// (api/packages/auth/src/Http/Controllers/DeviceAuthController.php): the
// device authorization start (POST api/auth/device/code) and the token poll
// (POST api/auth/device/token). Both routes are public — the CLI has no
// credentials yet — and behind the ulams-device-code and ulams-device-token
// throttles (routes.go).
//
// Unlike the package's other endpoints these two answer flat JSON, not the
// compat {success, message, data} envelope: the RFC 8628 shape carries the
// codes and the token directly, and its errors are HTTP 400 {"error": …,
// "error_description": …}. The device authorization itself lives in
// DeviceAuthorizationService (device_authorization_service.go, task 101306);
// the handlers validate their input, call the service and shape the answer.
// See port/packages/auth/deviations.md.

// DeviceGrantType is the Go port of DeviceTokenRequest::GRANT_TYPE, the RFC
// 8628 grant type the token poll may name.
const DeviceGrantType = "urn:ietf:params:oauth:grant-type:device_code"

// deviceErrorDescriptions is the Go port of DeviceAuthController::
// DESCRIPTIONS: the human-readable description the token poll answers next
// to every RFC 8628 error code.
var deviceErrorDescriptions = map[string]string{
	"authorization_pending": "The user has not approved the request yet.",
	"slow_down":             "Poll less often.",
	"access_denied":         "The user denied the request.",
	"expired_token":         "The device code expired, was already used or is unknown.",
}

// DeviceCodeInput is the input DeviceCodeRequest validates into: the device
// authorization start body. The CLI posts its name, the scopes it wants and
// its agent name; the request is public and throttled by IP on the route.
type DeviceCodeInput struct {
	ClientName string   `json:"client_name"`
	Scopes     []string `json:"scopes"`
	Agent      *string  `json:"agent"`
}

// Rules validates the input the way DeviceCodeRequest::rules does: the
// client_name a required string of at most 100 characters, the scopes a
// required list of 1 to 40 known scopes and the agent a nullable string of
// at most 100 characters.
func (f *DeviceCodeInput) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.ClientName, rule.Required, rule.String, rule.Max(100)),
		rule.Field(&f.Scopes, rule.Required, rule.Min(1), rule.Max(40), rule.Each(rule.Required, KnownDeviceScope{})),
		rule.Field(&f.Agent, rule.String, rule.Max(100)),
	)
}

// KnownDeviceScope is the Go port of the DeviceCodeRequest scopes.* closure:
// a requested scope must be a known scope or a known @preset.
type KnownDeviceScope struct{}

// Validate answers the rule's outcome: the value must be one of the known
// scopes or one of the @presets, the PHP in_array check against
// TokenScopes::all() plus the "@"-prefixed preset names.
func (KnownDeviceScope) Validate(ctx context.Context, field validation.Field) error {
	value := field.String()

	for _, known := range AllScopes() {
		if known == value {
			return nil
		}
	}

	for name := range Presets() {
		if "@"+name == value {
			return nil
		}
	}

	return field.Fail("Unknown scope " + value + ".")
}

// DeviceCode answers POST api/auth/device/code, the Go port of
// DeviceAuthController@code: it starts a device authorization through the
// service and answers the RFC 8628 authorization response — the device code,
// the user code, the verification URI the person opens and the poll interval
// — as flat JSON with Cache-Control: no-store. An invalid scope or a
// platform scope on a non-platform host answers the RFC 8628 error
// {"error": "invalid_scope", "error_description": …} with 400, the PHP
// InvalidArgumentException branch.
func DeviceCode(r *web.Request) *web.Response {
	form, err := r.Validate[DeviceCodeInput]()
	if err != nil {
		return web.Fail(err)
	}

	// The PHP passes $request->ip() and $request->userAgent() to the
	// service, which stores them on the row; both are null when the request
	// carries neither, so the port passes nil for an empty value.
	var ip *string
	if v := r.IP(); v != "" {
		ip = &v
	}
	var userAgent *string
	if v := r.UserAgent(); v != "" {
		userAgent = &v
	}

	svc := NewDeviceAuthorizationService()
	started, err := svc.Start(r, tenancy.ResolveHost(r), form.ClientName, form.Scopes, form.Agent, ip, userAgent)
	if err != nil {
		// The PHP catches the service's InvalidArgumentException and
		// answers the RFC 8628 invalid_scope error; the Go service carries
		// the same refusals as *ServiceError. Any other error (a database
		// failure) propagates, the PHP's 500.
		var serviceErr *ServiceError
		if errors.As(err, &serviceErr) {
			return web.JSON(map[string]string{
				"error":             "invalid_scope",
				"error_description": serviceErr.Message,
			}).WithStatus(http.StatusBadRequest)
		}

		return web.Fail(err)
	}

	// The PHP builds the verification URI from config('app.frontend_url')
	// ?: config('app.url'), without its trailing slash.
	security := core.ConfigFrom(r.Context()).Security
	base := security.FrontendURL
	if base == "" {
		base = security.AppURL
	}
	base = strings.TrimRight(base, "/")

	res := web.JSON(map[string]any{
		"device_code":               started.DeviceCode,
		"user_code":                 started.UserCode,
		"verification_uri":          base + "/cli/authorize",
		"verification_uri_complete": base + "/cli/authorize?code=" + started.UserCode,
		"expires_in":                DeviceTTLSeconds,
		"interval":                  DeviceIntervalSeconds,
	})
	res.Header.Set("Cache-Control", "no-store")

	return res
}

// DeviceTokenInput is the input DeviceTokenRequest validates into: the
// token poll body. The CLI posts the device code it was handed and may name
// the RFC 8628 grant type.
type DeviceTokenInput struct {
	DeviceCode string  `json:"device_code"`
	GrantType  *string `json:"grant_type"`
}

// Rules validates the input the way DeviceTokenRequest::rules does: the
// device_code a required string of at most 128 characters and the grant_type
// a nullable value of the RFC 8628 device grant.
func (f *DeviceTokenInput) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.DeviceCode, rule.Required, rule.String, rule.Max(128)),
		rule.Field(&f.GrantType, rule.In(DeviceGrantType)),
	)
}

// DeviceToken answers POST api/auth/device/token, the Go port of
// DeviceAuthController@token: one RFC 8628 token poll. A pending
// authorization answers 400 {"error": "authorization_pending",
// "error_description": …} (or slow_down when polled too fast), a denied one
// answers access_denied and an expired, consumed or unknown code answers
// expired_token; an approved one answers 200 with the collected token. Both
// answers carry Cache-Control: no-store and Pragma: no-cache, the PHP
// headers.
func DeviceToken(r *web.Request) *web.Response {
	form, err := r.Validate[DeviceTokenInput]()
	if err != nil {
		return web.Fail(err)
	}

	svc := NewDeviceAuthorizationService()
	result, err := svc.Poll(r, form.DeviceCode)
	if err != nil {
		return web.Fail(err)
	}

	res := web.JSON(deviceTokenBody(result))
	res.Header.Set("Cache-Control", "no-store")
	res.Header.Set("Pragma", "no-cache")

	if result.Error != "" {
		return res.WithStatus(http.StatusBadRequest)
	}

	return res
}

// deviceTokenBody shapes the poll result the way the PHP controller does:
// an error answers {"error": …, "error_description": …} — the description
// from DeviceAuthController::DESCRIPTIONS, empty for an unknown code — and a
// collected token answers the RFC 8628 token response with the PHP field
// names (access_token, token_type, expires_at, scopes, token_id).
func deviceTokenBody(result DevicePollResult) map[string]any {
	if result.Error != "" {
		return map[string]any{
			"error":             result.Error,
			"error_description": deviceErrorDescriptions[result.Error],
		}
	}

	return map[string]any{
		"access_token": result.AccessToken,
		"token_type":   result.TokenType,
		"expires_at":   iso8601Ptr(result.ExpiresAt),
		"scopes":       result.Scopes,
		"token_id":     result.TokenID,
	}
}