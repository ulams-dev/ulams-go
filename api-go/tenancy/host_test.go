package tenancy_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"go.laravel.com/web"

	"app/tenancy"
)

func TestResolveHost(t *testing.T) {
	tests := []struct {
		name    string
		host    string
		headers map[string]string
		want    string
	}{
		{name: "the host header", host: "acme.localhost", want: "acme.localhost"},
		{name: "the port is stripped", host: "acme.localhost:8080", want: "acme.localhost"},
		{name: "the host is lower-cased", host: "Acme.LOCAL:8080", want: "acme.local"},
		{name: "the forwarded host wins", host: "caddy", headers: map[string]string{"X-Forwarded-Host": "acme.localhost"}, want: "acme.localhost"},
		{name: "the forwarded host loses its port", host: "caddy", headers: map[string]string{"X-Forwarded-Host": "acme.localhost:8080"}, want: "acme.localhost"},
		{name: "a forwarded list keeps its first value", host: "caddy", headers: map[string]string{"X-Forwarded-Host": "first.localhost, second.localhost"}, want: "first.localhost"},
		{name: "an empty forwarded host falls back", host: "acme.localhost", headers: map[string]string{"X-Forwarded-Host": ""}, want: "acme.localhost"},
		{name: "a bracketed IPv6 host keeps its brackets", host: "[::1]:8080", want: "[::1]"},
		{name: "a trailing colon is not a port", host: "acme.localhost:", want: "acme.localhost:"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodGet, "/api/version", nil)
			request.Host = tt.host
			for name, value := range tt.headers {
				request.Header.Set(name, value)
			}

			// ResolveHost parses the host off the request as it arrived. The
			// kernel's proxy handling (which rewrites Host and strips forwarded
			// headers from untrusted peers) is exercised through the application
			// in tenancy_test.go, so this test wraps the request directly.
			if got := tenancy.ResolveHost(&web.Request{Request: request}); got != tt.want {
				t.Errorf("ResolveHost = %q, want %q", got, tt.want)
			}
		})
	}
}