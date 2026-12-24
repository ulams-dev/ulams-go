package auth

import (
	"context"
	"net/url"
	"regexp"
	"strings"

	"go.laravel.com/config"

	"app/core"
)

// This file ports Ulams\Auth\Support\ReturnUrlPolicy
// (api/packages/auth/src/Support/ReturnUrlPolicy.php): where a login may
// send the browser back to — the tenant's own apps (FRONTEND_URL, ADMIN_URL,
// APP_URL and TRUSTED_ORIGINS, plus localhost outside production), compared
// by exact origin, the same list the origin check of the API uses. Content
// origins never match. Reused by every redirect-based login (social, OIDC,
// SAML). The PHP policy receives the core EnforceTrustedOrigin middleware
// through the container; the Go port builds it from the registered core
// config and the application environment (see
// port/packages/auth/deviations.md).

// ReturnUrlPolicy is the Go port of Ulams\Auth\Support\ReturnUrlPolicy.
type ReturnUrlPolicy struct {
	origins core.EnforceTrustedOrigin
}

// NewReturnUrlPolicy builds the policy for the tenant the context carries.
func NewReturnUrlPolicy(ctx context.Context) *ReturnUrlPolicy {
	return &ReturnUrlPolicy{
		origins: core.NewEnforceTrustedOrigin(core.ConfigFrom(ctx), config.From(ctx).App.Env),
	}
}

// returnUrlForbiddenChars is the PHP policy's
// /[\x00-\x20\x7f\\\\]/: browsers treat a backslash like a slash and ignore
// tabs and newlines inside a URL, so parsers and browsers can disagree about
// the host; the policy refuses the whole class.
var returnUrlForbiddenChars = regexp.MustCompile(`[\x00-\x20\x7f\\]`)

// IsAllowed is the Go port of ReturnUrlPolicy::isAllowed: whether the URL is
// a plain http(s) URL without userinfo whose exact origin is one of the
// tenant's trusted origins.
func (p *ReturnUrlPolicy) IsAllowed(rawURL string) bool {
	if rawURL == "" || len(rawURL) > 2048 {
		return false
	}
	if returnUrlForbiddenChars.MatchString(rawURL) {
		return false
	}

	u, err := url.Parse(rawURL)
	if err != nil || u.Scheme == "" || u.Host == "" || u.User != nil {
		return false
	}

	origin := strings.ToLower(u.Scheme + "://" + u.Host)

	return p.origins.IsTrusted(origin)
}

// Default is the Go port of ReturnUrlPolicy::default: the default landing
// page of the tenant's front end for a login, app.frontend_url without its
// trailing slash plus /authentication.
func (p *ReturnUrlPolicy) Default(ctx context.Context) string {
	return strings.TrimRight(core.ConfigFrom(ctx).Security.FrontendURL, "/") + "/authentication"
}