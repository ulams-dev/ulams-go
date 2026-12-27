package identity

import (
	"context"
	"net/url"
	"strconv"
	"strings"

	"go.laravel.com/web"
)

// This file ports Ulams\Identity\Services\Saml\SamlContext: where a SAML
// request arrived, the tenant API host the browser used. The SP entity id, the
// ACS and SLO URLs all derive from it, so a message made for another tenant's
// host never validates here.
//
// onelogin/php-saml reads "the current URL" from $_SERVER and process-wide
// statics; the Go port's SAML library (crewjam/saml) takes the current URL as
// an explicit argument, so there is no global state to swap. run() still
// carries the current URL on the context for the duration of one library call,
// the Go counterpart of the PHP run() setting and restoring the request state.

// SamlContext is the Go port of Ulams\Identity\Services\Saml\SamlContext: the
// scheme, host and port a SAML request arrived at. The SP entity id, the ACS
// and SLO URLs all derive from it (plan 4.2, question 4), so a message made
// for another tenant's host never validates here.
type SamlContext struct {
	// Scheme is the request scheme, "http" or "https".
	Scheme string
	// Host is the lower-cased request host, without its port.
	Host string
	// Port is the request port.
	Port int
}

// NewSamlContext builds a SamlContext.
func NewSamlContext(scheme, host string, port int) *SamlContext {
	return &SamlContext{Scheme: scheme, Host: host, Port: port}
}

// SamlContextFromRequest is the Go port of SamlContext::fromRequest: the
// context of the request the browser made. The scheme follows the framework's
// secure detection (TLS or a trusted proxy's X-Forwarded-Proto), the host is
// the request host without its port and the port is the one the Host header
// carries, defaulting to the scheme's default.
func SamlContextFromRequest(r *web.Request) *SamlContext {
	scheme := "http"
	if r.IsSecure() {
		scheme = "https"
	}

	host := r.Hostname()
	port := defaultPortFor(scheme)
	if _, p, found := strings.Cut(r.Host, ":"); found && p != "" {
		if n, err := strconv.Atoi(p); err == nil {
			port = n
		}
	}

	return &SamlContext{Scheme: scheme, Host: strings.ToLower(host), Port: port}
}

// SamlContextFromURL is the Go port of SamlContext::fromUrl: the context a URL
// describes. A missing scheme defaults to https, a missing host to localhost
// and a missing port to the scheme's default.
func SamlContextFromURL(raw string) *SamlContext {
	parts, err := url.Parse(raw)
	if err != nil {
		parts = &url.URL{}
	}

	scheme := strings.ToLower(parts.Scheme)
	if scheme == "" {
		scheme = "https"
	}

	host := strings.ToLower(parts.Hostname())
	if host == "" {
		host = "localhost"
	}

	port := defaultPortFor(scheme)
	if p := parts.Port(); p != "" {
		if n, err := strconv.Atoi(p); err == nil {
			port = n
		}
	}

	return &SamlContext{Scheme: scheme, Host: host, Port: port}
}

// defaultPortFor answers the default port of a scheme: 443 for https, 80
// otherwise.
func defaultPortFor(scheme string) int {
	if scheme == "https" {
		return 443
	}

	return 80
}

// Origin is the Go port of SamlContext::origin: scheme://host[:port], the port
// only when it is not the default of the scheme.
func (c *SamlContext) Origin() string {
	defaultPort := defaultPortFor(c.Scheme)
	if c.Port != defaultPort && c.Port > 0 {
		return c.Scheme + "://" + c.Host + ":" + strconv.Itoa(c.Port)
	}

	return c.Scheme + "://" + c.Host
}

// MetadataURL is the Go port of SamlContext::metadataUrl: the SP metadata URL
// of a provider with the given slug on this host.
func (c *SamlContext) MetadataURL(slug string) string {
	return c.Origin() + c.Path(slug, "metadata")
}

// AcURL is the Go port of SamlContext::acsUrl: the SP assertion consumer
// service URL of a provider with the given slug on this host.
func (c *SamlContext) AcURL(slug string) string {
	return c.Origin() + c.Path(slug, "acs")
}

// SLOURL is the Go port of SamlContext::sloUrl: the SP single logout URL of a
// provider with the given slug on this host.
func (c *SamlContext) SLOURL(slug string) string {
	return c.Origin() + c.Path(slug, "slo")
}

// Path is the Go port of SamlContext::path: the API path of one of a provider's
// SAML endpoints.
func (c *SamlContext) Path(slug, endpoint string) string {
	return "/api/identity/saml/" + slug + "/" + endpoint
}

// currentURLKey is the private context key run() stores the current URL under.
type currentURLKey struct{}

// Run is the Go port of SamlContext::run: it runs a library call that looks at
// the current URL, as if the request had arrived at path on this host. The call
// receives a context carrying the current URL (read with CurrentURL); the
// caller's context is unchanged when the call returns, the Go counterpart of
// the PHP run() restoring $_SERVER and the library statics afterwards.
func (c *SamlContext) Run(ctx context.Context, path string, call func(ctx context.Context) error) error {
	return call(context.WithValue(ctx, currentURLKey{}, c.Origin()+path))
}

// CurrentURL answers the current URL run() stored on the context, or the empty
// string when the context carries none.
func CurrentURL(ctx context.Context) string {
	current, _ := ctx.Value(currentURLKey{}).(string)

	return current
}