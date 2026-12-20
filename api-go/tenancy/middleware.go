package tenancy

import (
	"context"
	"net/http"
	"strings"

	"go.laravel.com/log"
	"go.laravel.com/web"
)

// ResolveHost returns the host a request arrived at: the first value of the
// X-Forwarded-Host header, or the Host header when there is none, lower-cased
// and without its port. The PHP middleware (RejectUnknownHost::hostOf) reads
// the same two headers; it does not lower-case, because its env-file lookup is
// case-sensitive, while the Go port matches database values.
func ResolveHost(r *web.Request) string {
	host := ""
	if forwarded, _, _ := strings.Cut(r.Header.Get("X-Forwarded-Host"), ","); forwarded != "" {
		host = forwarded
	}
	if strings.TrimSpace(host) == "" {
		host = r.Host
	}

	return normalizeHost(host)
}

// normalizeHost lower-cases host and strips a trailing ":port", the same way
// the PHP middleware's preg_replace('/:\d+$/', '', $host) does.
func normalizeHost(host string) string {
	host = strings.ToLower(strings.TrimSpace(host))

	if colon := strings.LastIndexByte(host, ':'); colon >= 0 {
		if port := host[colon+1:]; port != "" && strings.Trim(port, "0123456789") == "" {
			host = host[:colon]
		}
	}

	return host
}

// contextKey is the private key the Identify middleware stores the tenant
// under; From reads it back.
type contextKey struct{}

// Identify resolves the tenant a request's host belongs to, stores it in the
// request's context where tenancy.From reads it, and binds the tenant's
// database connection so every query the request makes runs on the tenant
// database. A host that is neither a platform host nor an active tenant's host
// gets the same 404 JSON the PHP RejectUnknownHost middleware answers:
// {"success": false, "message": "Unknown host."}. The liveness probe (/up)
// touches no tenant data, so any host may ask.
type Identify struct {
	pkg *Package
}

func (m Identify) Handle(r *web.Request, next web.Next) *web.Response {
	if !m.pkg.config.EnforceKnownHosts {
		return next(r)
	}

	if r.URL.Path == "/up" {
		return next(r)
	}

	host := ResolveHost(r)
	if m.pkg.isPlatformHost(host) {
		return next(r)
	}

	tenant, found, err := RegistryFrom(r).Lookup(r, host)
	if err != nil {
		return web.Fail(err)
	}
	if !found || !tenant.Active() {
		return unknownHost()
	}

	// The tenant is resolved on the platform connection; bind the tenant's own
	// database to the request from here on, so handlers never choose a
	// connection themselves. The tenant's id also travels as a hidden context
	// value, which the queue carries into every job dispatched from the
	// request, and the slug joins the request's log lines.
	ctx := context.WithValue(r.Context(), contextKey{}, tenant)
	ctx = withTenantID(ctx, tenant)
	ctx = log.With(ctx, "tenant", tenant.Slug)
	ctx, err = m.pkg.pools.Connection(ctx, tenant)
	if err != nil {
		return web.Fail(err)
	}

	return next(r.WithContext(ctx))
}

func unknownHost() *web.Response {
	return web.JSON(map[string]any{
		"success": false,
		"message": "Unknown host.",
	}).WithStatus(http.StatusNotFound)
}

// From returns the tenant the Identify middleware resolved for the request or
// context ctx carries. The second result is false on platform hosts, which
// belong to no tenant.
func From(ctx context.Context) (Tenant, bool) {
	tenant, ok := ctx.Value(contextKey{}).(Tenant)

	return tenant, ok
}