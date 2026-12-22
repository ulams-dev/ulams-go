package core

// ADR 0032: the shared SSRF-safe client, against a fake resolver (no
// network). The Go port of api/packages/core/tests/Http/SafeHttpTest.php:
// the MockHandler becomes a fake base transport, the resolver closure drives
// UseResolver, and UnsafeUrlException becomes *UnsafeUrlError.

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// roundTripFunc adapts a function to http.RoundTripper, the Go counterpart
// of the Guzzle MockHandler the PHP tests answer with.
type roundTripFunc func(req *http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

// dns installs a resolver answering the given hosts, the PHP dns() helper.
func dns(hosts map[string][]string) {
	UseResolver(func(host string) []string { return hosts[host] })
}

// assertRefused runs Check and fails the test unless it refuses the URL, the
// PHP assertRefused helper.
func assertRefused(t *testing.T, url string, opts SafeHTTPOptions) {
	t.Helper()

	if _, err := Check(url, opts); err == nil {
		t.Fatalf("%s was accepted, want a refusal", url)
	}
}

// assertPin runs Check and fails the test unless it answers the given pin.
func assertPin(t *testing.T, url string, opts SafeHTTPOptions, want string) {
	t.Helper()

	got, err := Check(url, opts)
	if err != nil {
		t.Fatalf("checking %s: %v", url, err)
	}
	if got != want {
		t.Fatalf("checking %s: pin = %q, want %q", url, got, want)
	}
}

// assertNoPin runs Check and fails the test unless it answers no pin (the
// checks disabled for the host).
func assertNoPin(t *testing.T, url string, opts SafeHTTPOptions) {
	t.Helper()

	got, err := Check(url, opts)
	if err != nil {
		t.Fatalf("checking %s: %v", url, err)
	}
	if got != "" {
		t.Fatalf("checking %s: pin = %q, want none", url, got)
	}
}

// TestAddressLiteralsInEveryPrivateRangeAreRefused ports
// SafeHttpTest::testAddressLiteralsInEveryPrivateRangeAreRefused.
func TestAddressLiteralsInEveryPrivateRangeAreRefused(t *testing.T) {
	t.Cleanup(func() { UseResolver(nil) })

	for _, url := range []string{
		"https://127.0.0.1/x", "https://10.0.0.5/x", "https://172.16.0.1/x", "https://192.168.1.1/x",
		"https://169.254.169.254/latest/meta-data", "https://100.64.0.1/x", "https://0.0.0.0/x",
		"https://[::1]/x", "https://[::]/x", "https://[::ffff:10.0.0.1]/x", "https://[::ffff:169.254.169.254]/x",
		"https://[fc00::1]/x", "https://[fd12:3456::1]/x", "https://[fe80::1]/x", "https://[ff02::1]/x",
		"https://[64:ff9b::a00:1]/x", "https://224.0.0.1/x", "https://240.0.0.1/x",
	} {
		assertRefused(t, url, SafeHTTPOptions{})
	}

	assertPin(t, "https://1.1.1.1/x", SafeHTTPOptions{}, "1.1.1.1:443:1.1.1.1")
	assertPin(t, "https://[2606:4700:4700::1111]:8443/x", SafeHTTPOptions{}, "2606:4700:4700::1111:8443:2606:4700:4700::1111")
}

// TestOnlyHttpsAndPlainHostsAreAccepted ports
// SafeHttpTest::testOnlyHttpsAndPlainHostsAreAccepted.
func TestOnlyHttpsAndPlainHostsAreAccepted(t *testing.T) {
	t.Cleanup(func() { UseResolver(nil) })
	dns(map[string][]string{"example.com": {"93.184.216.34"}})

	assertRefused(t, "http://example.com/x", SafeHTTPOptions{})
	assertRefused(t, "ftp://example.com/x", SafeHTTPOptions{})
	assertRefused(t, "file:///etc/passwd", SafeHTTPOptions{})
	assertRefused(t, "https://user:pass@example.com/x", SafeHTTPOptions{})
	assertRefused(t, "https:///nohost", SafeHTTPOptions{})
}

// TestANameThatResolvesToAPrivateAddressIsRefusedEvenWhenOtherRecordsArePublic
// ports SafeHttpTest::testANameThatResolvesToAPrivateAddressIsRefusedEvenWhenOtherRecordsArePublic.
func TestANameThatResolvesToAPrivateAddressIsRefusedEvenWhenOtherRecordsArePublic(t *testing.T) {
	t.Cleanup(func() { UseResolver(nil) })
	dns(map[string][]string{
		"good.example":   {"93.184.216.34"},
		"rebind.example": {"93.184.216.34", "10.0.0.7"},
		"v6.example":     {"2606:4700::1", "fd00::5"},
		"void.example":   {},
	})

	assertPin(t, "https://good.example/x", SafeHTTPOptions{}, "good.example:443:93.184.216.34")
	assertRefused(t, "https://rebind.example/x", SafeHTTPOptions{})
	assertRefused(t, "https://v6.example/x", SafeHTTPOptions{})
	assertRefused(t, "https://void.example/x", SafeHTTPOptions{})
}

// TestHostLists ports SafeHttpTest::testHostLists.
func TestHostLists(t *testing.T) {
	t.Cleanup(func() { UseResolver(nil) })
	dns(map[string][]string{
		"docs.example.dev":  {"93.184.216.34"},
		"other.example.dev": {"93.184.216.35"},
	})

	assertRefused(t, "https://other.example.dev/x", SafeHTTPOptions{AllowedHosts: []string{"docs.example.dev"}})
	assertPin(t, "https://docs.example.dev/x", SafeHTTPOptions{AllowedHosts: []string{"DOCS.example.dev"}}, "docs.example.dev:443:93.184.216.34")

	// A named insecure host (the compose Gitea of the tests) and the
	// development switch skip the checks.
	assertNoPin(t, "http://gitea:3000/x", SafeHTTPOptions{InsecureHosts: []string{"gitea"}})
	assertNoPin(t, "http://moodle:8080/x", SafeHTTPOptions{AllowInsecure: true})
	assertRefused(t, "http://other:3000/x", SafeHTTPOptions{InsecureHosts: []string{"gitea"}})
}

// TestTheCheckedAddressIsPinnedForTheConnection ports
// SafeHttpTest::testTheCheckedAddressIsPinnedForTheConnection: the guard
// pins the checked address for the connection, the CURLOPT_RESOLVE entry the
// PHP test reads back.
func TestTheCheckedAddressIsPinnedForTheConnection(t *testing.T) {
	t.Cleanup(func() { UseResolver(nil) })
	dns(map[string][]string{"good.example": {"93.184.216.34"}})

	var seenPin string
	base := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		seenPin, _ = req.Context().Value(pinKey{}).(string)

		return &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader("ok")),
			Header:     http.Header{},
		}, nil
	})

	guard := NewGuardTransport(base, SafeHTTPOptions{})
	req, err := http.NewRequest(http.MethodGet, "https://good.example/path", nil)
	if err != nil {
		t.Fatal(err)
	}

	resp, err := guard.RoundTrip(req)
	if err != nil {
		t.Fatalf("round trip: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	if string(body) != "ok" {
		t.Fatalf("body = %q, want ok", body)
	}
	if seenPin != "good.example:443:93.184.216.34" {
		t.Fatalf("pin = %q, want good.example:443:93.184.216.34", seenPin)
	}
}

// TestRequestsToPrivateAddressesNeverReachTheHandler ports
// SafeHttpTest::testRequestsToPrivateAddressesNeverReachTheHandler.
func TestRequestsToPrivateAddressesNeverReachTheHandler(t *testing.T) {
	t.Cleanup(func() { UseResolver(nil) })
	dns(map[string][]string{"intranet.example": {"10.1.2.3"}})

	called := false
	base := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		called = true

		return &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader("secret")),
			Header:     http.Header{},
		}, nil
	})

	guard := NewGuardTransport(base, SafeHTTPOptions{})
	req, err := http.NewRequest(http.MethodGet, "https://intranet.example/admin", nil)
	if err != nil {
		t.Fatal(err)
	}

	_, err = guard.RoundTrip(req)

	var unsafe *UnsafeUrlError
	if !errors.As(err, &unsafe) {
		t.Fatalf("error = %v, want *UnsafeUrlError", err)
	}
	if called {
		t.Fatal("the private request reached the handler")
	}
}

// TestRedirectsAreOffByDefault ports SafeHttpTest::testRedirectsAreOffByDefault.
func TestRedirectsAreOffByDefault(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/elsewhere", http.StatusFound)
	}))
	t.Cleanup(server.Close)

	client := Client(SafeHTTPOptions{AllowInsecure: true})
	resp, err := client.Get(server.URL + "/x")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusFound {
		t.Fatalf("status = %d, want 302 (the redirect was followed)", resp.StatusCode)
	}
}

// TestEveryRedirectHopIsCheckedAndMustStayOnTheHost ports
// SafeHttpTest::testEveryRedirectHopIsCheckedAndMustStayOnTheHost.
func TestEveryRedirectHopIsCheckedAndMustStayOnTheHost(t *testing.T) {
	t.Cleanup(func() { UseResolver(nil) })
	dns(map[string][]string{
		"good.example":  {"93.184.216.34"},
		"other.example": {"93.184.216.99"},
		"evil.example":  {"10.0.0.1"},
	})

	// A redirect that stays on the host is followed.
	sameHost := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/old" {
			http.Redirect(w, r, "/new", http.StatusMovedPermanently)

			return
		}
		_, _ = io.WriteString(w, "moved")
	}))
	t.Cleanup(sameHost.Close)

	okClient := Client(SafeHTTPOptions{AllowInsecure: true, MaxRedirects: 3})
	resp, err := okClient.Get(sameHost.URL + "/old")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(body) != "moved" {
		t.Fatalf("body = %q, want moved", body)
	}

	// A redirect to another host is refused. The dial maps every address to
	// the test server so the redirect hop reaches it.
	otherHost := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://other.example/x", http.StatusFound)
	}))
	t.Cleanup(otherHost.Close)
	dialTo := func(ctx context.Context, network, address string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, otherHost.Listener.Addr().String())
	}

	otherClient := Client(SafeHTTPOptions{AllowInsecure: true, MaxRedirects: 3, Dial: dialTo})
	_, err = otherClient.Get("http://good.example/old")

	var unsafe *UnsafeUrlError
	if !errors.As(err, &unsafe) {
		t.Fatalf("error = %v, want *UnsafeUrlError", err)
	}
	if !strings.Contains(unsafe.Message, "another host") {
		t.Fatalf("message = %q, want it to mention another host", unsafe.Message)
	}

	// A redirect to a private host is refused too. The host lock answers
	// first, the way the PHP guard middleware checks the host before the
	// address, so the error is the redirect refusal; the first hop runs over
	// plain HTTP against the test server, the redirect hop never connects.
	privateHost := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://evil.example/x", http.StatusFound)
	}))
	t.Cleanup(privateHost.Close)
	dialToPrivate := func(ctx context.Context, network, address string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, privateHost.Listener.Addr().String())
	}

	privateClient := Client(SafeHTTPOptions{AllowInsecure: true, MaxRedirects: 3, Dial: dialToPrivate})
	_, err = privateClient.Get("http://good.example/old")
	if !errors.As(err, &unsafe) {
		t.Fatalf("error = %v, want *UnsafeUrlError", err)
	}
}

// TestALargeResponseIsCutOff ports SafeHttpTest::testALargeResponseIsCutOff.
func TestALargeResponseIsCutOff(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "999999")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, strings.Repeat("x", 2000))
	}))
	t.Cleanup(server.Close)

	client := Client(SafeHTTPOptions{AllowInsecure: true, MaxBytes: 1000})
	resp, err := client.Get(server.URL + "/big")
	if err == nil {
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if !strings.Contains(string(body), "larger than 1000 bytes") && len(body) <= 1000 {
			t.Fatalf("the large response was read: %d bytes", len(body))
		}
		// The cap may surface while the body is read instead of on the
		// round trip; either way the message names the cap.
		if err == nil && len(body) > 1000 {
			t.Fatalf("body = %d bytes, want it cut off at 1000", len(body))
		}

		return
	}

	var unsafe *UnsafeUrlError
	if !errors.As(err, &unsafe) {
		t.Fatalf("error = %v, want *UnsafeUrlError", err)
	}
	if !strings.Contains(unsafe.Message, "larger than 1000 bytes") {
		t.Fatalf("message = %q, want it to name the cap", unsafe.Message)
	}
}

// domainError stands in for the caller's own exception type, the
// \DomainException the PHP test asks for.
type domainError struct{ Message string }

func (e *domainError) Error() string { return e.Message }

// TestACallerCanAskForItsOwnExceptionType ports
// SafeHttpTest::testACallerCanAskForItsOwnExceptionType.
func TestACallerCanAskForItsOwnExceptionType(t *testing.T) {
	t.Cleanup(func() { UseResolver(nil) })

	_, err := Check("http://example.com", SafeHTTPOptions{
		Exception: func(m string) error { return &domainError{Message: m} },
	})

	var domain *domainError
	if !errors.As(err, &domain) {
		t.Fatalf("error = %v (%T), want *domainError", err, err)
	}
}