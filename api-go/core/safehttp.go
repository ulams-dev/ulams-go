package core

// The one HTTP client for URLs that tenants and authors register (LTI
// endpoints, Git hosts, web pages, ADR 0032). It refuses to be turned
// against the internal network:
//
//   - https only (AllowInsecure lifts it for local development,
//     InsecureHosts for named test hosts);
//   - A and AAAA records are resolved and every address must be public: no
//     private, loopback, link-local (169.254/16 including the metadata
//     address), CGNAT 100.64/10, 0.0.0.0/8, ULA fc00::/7, multicast,
//     documentation or IPv4-mapped / NAT64 addresses of those;
//   - the checked address is pinned for the connection (the
//     CURLOPT_RESOLVE counterpart: a custom DialContext dials the pinned
//     address), so DNS cannot change between the check and the request, and
//     the check runs on every redirect hop;
//   - redirects are off unless a maximum is given, and then never leave the
//     host of the first URL;
//   - the response is cut off while streaming when it exceeds MaxBytes;
//   - an optional allow-list of hosts per tenant.
//
// The Go port of api/packages/core/src/Http/SafeHttp.php: Guzzle becomes
// net/http, the static resolver hook becomes UseResolver, and
// UnsafeUrlException becomes *UnsafeUrlError (deviations.md).

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// UnsafeUrlError is a URL or response the safe HTTP client refused (SSRF
// protection, size cap). The message is safe to show. The Go port of
// api/packages/core/src/Http/UnsafeUrlException.php.
type UnsafeUrlError struct {
	Message string
}

func (e *UnsafeUrlError) Error() string { return e.Message }

// SafeHTTPOptions configures the SSRF guard. It is the Go counterpart of
// the PHP client()/check() options array.
type SafeHTTPOptions struct {
	// AllowInsecure lifts the https-only rule and the address checks for
	// every host (the PHP allow_insecure).
	AllowInsecure bool
	// InsecureHosts names the hosts the checks skip (the PHP
	// insecure_hosts): a named test host such as the compose Gitea.
	InsecureHosts []string
	// AllowedHosts is the optional per-tenant allow-list (the PHP
	// allowed_hosts): when it is not empty, only these hosts pass.
	AllowedHosts []string
	// MaxRedirects is how many redirects the client follows; zero keeps
	// redirects off (the PHP max_redirects).
	MaxRedirects int
	// MaxBytes cuts the response off past this many bytes; zero lifts the
	// cap (the PHP max_bytes).
	MaxBytes int
	// Timeout is the whole-request timeout; zero defaults to 30s (the PHP
	// timeout).
	Timeout time.Duration
	// ConnectTimeout is the connection timeout; zero defaults to 10s (the
	// PHP connect_timeout).
	ConnectTimeout time.Duration
	// Label names what is being checked in the error messages; empty
	// defaults to "URLs" (the PHP label).
	Label string
	// Exception builds the error to answer with; nil answers
	// *UnsafeUrlError (the PHP exception option: a caller can ask for its
	// own type, LTI keeps LtiRequestException).
	Exception func(message string) error
	// Dial overrides how the client's transport opens connections; nil uses
	// a net.Dialer with ConnectTimeout. Tests use it to answer without a
	// network and to observe the pinned address.
	Dial func(ctx context.Context, network, address string) (net.Conn, error)
}

// label answers the label the error messages carry.
func (o SafeHTTPOptions) label() string {
	if o.Label == "" {
		return "URLs"
	}

	return o.Label
}

// fail answers the error the options ask for: the caller's own type when it
// supplied one, *UnsafeUrlError otherwise (the PHP SafeHttp::fail).
func (o SafeHTTPOptions) fail(message string) error {
	if o.Exception != nil {
		return o.Exception(message)
	}

	return &UnsafeUrlError{Message: message}
}

// resolverHook replaces DNS in tests; nil restores the system resolver. It
// is the PHP SafeHttp::$resolver.
var resolverHook struct {
	sync.RWMutex
	resolver func(host string) []string
}

// UseResolver replaces DNS resolution in Check: the closure answers the
// addresses of a host, an empty slice answers a host that does not resolve.
// A nil resolver restores the system resolver. The Go port of
// SafeHttp::useResolver; SafeHttpTest drives the guard through it without a
// network.
func UseResolver(resolver func(host string) []string) {
	resolverHook.Lock()
	defer resolverHook.Unlock()

	resolverHook.resolver = resolver
}

// resolve answers the addresses of a host: the resolver hook when one is
// set, the system resolver otherwise. The Go port of SafeHttp::resolve.
func resolve(host string) []string {
	resolverHook.RLock()
	resolver := resolverHook.resolver
	resolverHook.RUnlock()

	if resolver != nil {
		return resolver(host)
	}

	ips, err := net.LookupIP(host)
	if err != nil {
		return nil
	}

	addresses := make([]string, 0, len(ips))
	for _, ip := range ips {
		addresses = append(addresses, ip.String())
	}

	return addresses
}

// Check validates a URL and answers the pin that pins the checked address
// for the connection — "host:port:address", the CURLOPT_RESOLVE entry the
// PHP check answers — or the empty string when the checks are disabled for
// this host. It answers *UnsafeUrlError (or the options' own error type)
// when the URL is refused. The Go port of SafeHttp::check.
func Check(rawURL string, opts SafeHTTPOptions) (string, error) {
	pin, _, err := checkInternal(rawURL, opts)

	return pin, err
}

// checkInternal validates a URL the way Check does and also answers the dial
// address the connection is pinned to — "address:port", what the transport's
// DialContext dials instead of resolving the host again. The pin is the
// CURLOPT_RESOLVE counterpart; the dial address is its Go use.
func checkInternal(rawURL string, opts SafeHTTPOptions) (pin string, dialAddr string, err error) {
	parts, err := url.Parse(rawURL)
	if err != nil {
		return "", "", opts.fail("Invalid URL: " + rawURL)
	}

	scheme := strings.ToLower(parts.Scheme)
	rawHost := parts.Host
	bareHost := strings.ToLower(parts.Hostname())
	if bareHost == "" || !slices.Contains([]string{"http", "https"}, scheme) || parts.User != nil {
		return "", "", opts.fail("Invalid URL: " + rawURL)
	}

	allowed := make([]string, 0, len(opts.AllowedHosts))
	for _, h := range opts.AllowedHosts {
		allowed = append(allowed, strings.ToLower(h))
	}
	if len(allowed) > 0 && !slices.Contains(allowed, bareHost) {
		return "", "", opts.fail(fmt.Sprintf("%s may only use the hosts your admin allowed; %s is not one of them.", opts.label(), bareHost))
	}

	insecure := slices.Contains(opts.InsecureHosts, bareHost)
	if opts.AllowInsecure || insecure {
		return "", "", nil
	}
	if scheme != "https" {
		return "", "", opts.fail(fmt.Sprintf("%s must use https: %s", opts.label(), rawURL))
	}

	var addresses []string
	if ip := net.ParseIP(bareHost); ip != nil {
		addresses = []string{ip.String()}
	} else {
		addresses = resolve(bareHost)
	}
	if len(addresses) == 0 {
		return "", "", opts.fail("Cannot resolve " + rawHost)
	}
	for _, address := range addresses {
		if !IsPublic(address) {
			return "", "", opts.fail(fmt.Sprintf("%s must not point to private addresses: %s", opts.label(), rawURL))
		}
	}

	port := parts.Port()
	if port == "" {
		port = "443"
	}

	return bareHost + ":" + port + ":" + addresses[0], net.JoinHostPort(addresses[0], port), nil
}

// IsPublic reports whether an address is public: not private, loopback,
// link-local, CGNAT, multicast, documentation, unspecified or IPv4-mapped /
// NAT64 of those. The Go port of SafeHttp::isPublic.
func IsPublic(address string) bool {
	ip := net.ParseIP(address)
	if ip == nil {
		return false
	}

	if v4 := ip.To4(); v4 != nil {
		return isPublicV4(v4)
	}

	v6 := ip.To16()
	if v6 == nil {
		return false
	}

	// IPv4-mapped (::ffff:a.b.c.d) and NAT64 (64:ff9b::/96) carry an IPv4
	// address: it must be public.
	if isIPv4Mapped(v6) {
		return isPublicV4(v6[12:16])
	}
	if isNAT64(v6) {
		return isPublicV4(v6[12:16])
	}

	// The unspecified address (::) and the loopback (::1).
	if isUnspecifiedOrLoopback(v6) {
		return false
	}

	first, second := v6[0], v6[1]
	// ULA fc00::/7, multicast ff00::/8, link-local fe80::/10 and the old
	// site-local fec0::/10.
	if first&0xfe == 0xfc || first == 0xff ||
		(first == 0xfe && second&0xc0 == 0x80) ||
		(first == 0xfe && second&0xc0 == 0xc0) {
		return false
	}

	// Documentation 2001:db8::/32.
	if first == 0x20 && second == 0x01 && v6[2] == 0x0d && v6[3] == 0xb8 {
		return false
	}

	return true
}

// isIPv4Mapped reports whether a 16-byte address is ::ffff:a.b.c.d.
func isIPv4Mapped(v6 []byte) bool {
	for _, b := range v6[:10] {
		if b != 0 {
			return false
		}
	}

	return v6[10] == 0xff && v6[11] == 0xff
}

// isNAT64 reports whether a 16-byte address is in 64:ff9b::/96.
func isNAT64(v6 []byte) bool {
	prefix := []byte{0x00, 0x64, 0xff, 0x9b, 0, 0, 0, 0, 0, 0, 0, 0}

	return string(v6[:12]) == string(prefix)
}

// isUnspecifiedOrLoopback reports whether a 16-byte address is :: or ::1.
func isUnspecifiedOrLoopback(v6 []byte) bool {
	for _, b := range v6[:15] {
		if b != 0 {
			return false
		}
	}

	return v6[15] == 0 || v6[15] == 1
}

// isPublicV4 reports whether a 4-byte IPv4 address is public. The Go port
// of SafeHttp::isPublicV4: PHP's FILTER_FLAG_NO_PRIV_RANGE |
// FILTER_FLAG_NO_RES_RANGE plus the explicit 0/8, CGNAT 100.64/10 and
// 224-and-above refusals.
func isPublicV4(v4 []byte) bool {
	a, b := int(v4[0]), int(v4[1])

	switch {
	case a == 0: // 0.0.0.0/8, "this network"
		return false
	case a == 10: // 10.0.0.0/8, private
		return false
	case a == 127: // 127.0.0.0/8, loopback
		return false
	case a == 172 && b >= 16 && b <= 31: // 172.16.0.0/12, private
		return false
	case a == 192 && b == 168: // 192.168.0.0/16, private
		return false
	case a == 169 && b == 254: // 169.254.0.0/16, link-local (the metadata address)
		return false
	case a == 100 && b >= 64 && b <= 127: // 100.64.0.0/10, CGNAT
		return false
	case a >= 224: // 224.0.0.0/4, multicast and reserved
		return false
	default:
		return true
	}
}

// HostOf answers the lower-cased host of a URL, the PHP SafeHttp::hostOf.
func HostOf(rawURL string) string {
	parts, err := url.Parse(rawURL)
	if err != nil {
		return ""
	}

	return strings.ToLower(parts.Hostname())
}

// ---------------------------------------------------------------------------
// The client
// ---------------------------------------------------------------------------

// Client returns an *http.Client carrying the SSRF guard: every request and
// every redirect hop is checked, the checked address is pinned for the
// connection, redirects stay on the host of the first URL and the response
// is cut off past MaxBytes. The Go port of SafeHttp::client; the PHP
// handler argument has no counterpart — tests hand the guard a transport of
// their own through NewGuardTransport.
func Client(opts SafeHTTPOptions) *http.Client {
	dialer := opts.Dial
	if dialer == nil {
		timeout := opts.ConnectTimeout
		if timeout == 0 {
			timeout = 10 * time.Second
		}
		dialer = (&net.Dialer{Timeout: timeout}).DialContext
	}

	// The dialer pins the checked address: when the guard stored the dial
	// address of the checked URL in the request context, the connection goes
	// to the pinned address instead of resolving the host again, so DNS
	// cannot change between the check and the request.
	pinnedDial := func(ctx context.Context, network, address string) (net.Conn, error) {
		if pinned, ok := ctx.Value(dialAddrKey{}).(string); ok && pinned != "" {
			address = pinned
		}

		return dialer(ctx, network, address)
	}

	transport := &guardTransport{
		base: &http.Transport{
			DialContext: pinnedDial,
		},
		opts: opts,
	}

	client := &http.Client{Transport: transport}
	timeout := opts.Timeout
	if timeout == 0 {
		timeout = 30 * time.Second
	}
	client.Timeout = timeout

	maxRedirects := opts.MaxRedirects
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if maxRedirects == 0 {
			// Redirects are off unless a maximum is given.
			return http.ErrUseLastResponse
		}
		if len(via) >= maxRedirects {
			return http.ErrUseLastResponse
		}

		return nil
	}

	return client
}

// pinKey is the private context key the guard stores the pin under; tests
// read it to prove the checked address was pinned for the connection.
type pinKey struct{}

// dialAddrKey is the private context key the guard stores the pinned dial
// address under; the transport's DialContext reads it to dial the checked
// address instead of resolving the host again.
type dialAddrKey struct{}

// guardTransport is the SSRF guard as an http.RoundTripper: it wraps a base
// transport, checks every request against the options, pins the checked
// address for the connection and cuts the response off past MaxBytes. It is
// the Go counterpart of the PHP ulams_ssrf_guard handler-stack middleware.
type guardTransport struct {
	base http.RoundTripper
	opts SafeHTTPOptions

	mu        sync.Mutex
	firstHost string
}

// NewGuardTransport wraps a base transport with the SSRF guard. Tests use it
// to run the guard against a transport of their own (an httptest server's,
// a fake one) without a network.
func NewGuardTransport(base http.RoundTripper, opts SafeHTTPOptions) http.RoundTripper {
	return &guardTransport{base: base, opts: opts}
}

// RoundTrip checks the request, pins the checked address for the connection
// and cuts the response off past MaxBytes. The check runs on every hop, the
// way the PHP guard middleware runs on every request the client makes.
func (t *guardTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	host := strings.ToLower(req.URL.Hostname())

	t.mu.Lock()
	if t.firstHost == "" {
		t.firstHost = host
	}
	firstHost := t.firstHost
	t.mu.Unlock()

	// The redirect host lock: with redirects on, a hop never leaves the
	// host of the first URL.
	if t.opts.MaxRedirects > 0 && host != firstHost {
		return nil, t.opts.fail("The server redirected to another host (" + host + ").")
	}

	pin, dialAddr, err := checkInternal(req.URL.String(), t.opts)
	if err != nil {
		return nil, err
	}
	if pin != "" {
		req = req.WithContext(context.WithValue(req.Context(), pinKey{}, pin))
		req = req.WithContext(context.WithValue(req.Context(), dialAddrKey{}, dialAddr))
	}

	resp, err := t.base.RoundTrip(req)
	if err != nil {
		return nil, err
	}

	if t.opts.MaxBytes > 0 {
		if resp.ContentLength > int64(t.opts.MaxBytes) {
			_ = resp.Body.Close()

			return nil, t.opts.fail("The response is larger than " + strconv.Itoa(t.opts.MaxBytes) + " bytes.")
		}
		resp.Body = &cappedBody{
			Reader: io.LimitReader(resp.Body, int64(t.opts.MaxBytes)+1),
			max:    t.opts.MaxBytes,
			fail:   t.opts,
		}
	}

	return resp, nil
}

// cappedBody cuts a response off while it is read: past MaxBytes it answers
// the guard's error, the way the PHP PROGRESS callback throws while the
// response streams.
type cappedBody struct {
	Reader io.Reader
	max    int
	fail   SafeHTTPOptions

	read int
}

func (b *cappedBody) Read(p []byte) (int, error) {
	n, err := b.Reader.Read(p)
	b.read += n
	if b.read > b.max {
		return n, b.fail.fail("The response is larger than " + strconv.Itoa(b.max) + " bytes.")
	}

	return n, err
}

func (b *cappedBody) Close() error {
	if closer, ok := b.Reader.(io.Closer); ok {
		return closer.Close()
	}

	return nil
}