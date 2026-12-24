package auth_test

import (
	"context"
	"strings"
	"testing"

	"go.laravel.com/laraveltest"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"

	"app/auth"
	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
)

// This file proves the return-URL policy (ReturnUrlPolicy, the Go port of
// Ulams\Auth\Support\ReturnUrlPolicy) and the AllowedReturnUrl validation
// rule: the origin allow-list of the tenant's own apps, the control-char and
// backslash refusals, the default landing page and the rule's failure
// message.

// returnUrlClient builds the test client with the tenant's own apps.
func returnUrlClient(t *testing.T) *laraveltest.Client {
	t.Helper()

	return tests.New(t, laraveltest.Env(map[string]string{
		"FRONTEND_URL": "https://front.test",
		"ADMIN_URL":    "https://admin.test",
		"APP_URL":      "https://api.test",
	}))
}

// TestReturnUrlPolicyAllowList proves the allow-list: an origin of the
// tenant's own apps passes, another site, a content origin, userinfo, a
// control character, a backslash, an empty URL and an over-long URL fail.
func TestReturnUrlPolicyAllowList(t *testing.T) {
	client := returnUrlClient(t)
	a, _ := tenancytest.TwoTenants(t, client)

	allowed := []string{
		"https://front.test/callback",
		"https://front.test",
		"https://admin.test/reset?x=1",
		"https://api.test/landing",
	}
	refused := []string{
		"https://evil.test/",                          // another site
		"https://content.front.test/x",                // a content origin never matches
		"https://user:pass@front.test/",               // userinfo
		"https://front.test\n/callback",               // a newline inside the URL
		"https://front.test\t/callback",               // a tab inside the URL
		`https://front.test\@evil.test/`,              // a backslash: browsers read it as a slash
		"",                                            // empty
		strings.Repeat("a", 2049),                     // over 2048 bytes
		"front.test/callback",                         // no scheme
		"https://",                                    // no host
	}

	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		policy := auth.NewReturnUrlPolicy(ctx)

		for _, rawURL := range allowed {
			if !policy.IsAllowed(rawURL) {
				t.Errorf("the allowed URL %q was refused", rawURL)
			}
		}
		for _, rawURL := range refused {
			if policy.IsAllowed(rawURL) {
				t.Errorf("the refused URL %q was allowed", rawURL)
			}
		}

		return nil
	}); err != nil {
		t.Fatalf("the allow-list check: %v", err)
	}
}

// TestReturnUrlPolicyDefault proves the default landing page: the tenant's
// FRONTEND_URL without its trailing slash plus /authentication.
func TestReturnUrlPolicyDefault(t *testing.T) {
	client := tests.New(t, laraveltest.Env(map[string]string{
		"FRONTEND_URL": "https://front.test/",
	}))
	a, _ := tenancytest.TwoTenants(t, client)

	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		policy := auth.NewReturnUrlPolicy(ctx)

		if got := policy.Default(ctx); got != "https://front.test/authentication" {
			t.Errorf("the default = %q, want %q", got, "https://front.test/authentication")
		}

		return nil
	}); err != nil {
		t.Fatalf("the default: %v", err)
	}
}

// returnUrlForm carries the return URL the rule validates.
type returnUrlForm struct {
	ReturnURL string `json:"return_url"`
}

func (f *returnUrlForm) Rules() validation.Rules {
	return validation.For(f, rule.Field(&f.ReturnURL, auth.AllowedReturnUrl{}))
}

// TestAllowedReturnUrlRule proves the rule: an allowed URL passes, a
// refused one fails with the PHP message.
func TestAllowedReturnUrlRule(t *testing.T) {
	client := returnUrlClient(t)
	a, _ := tenancytest.TwoTenants(t, client)

	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		// The allowed URL passes.
		form := returnUrlForm{ReturnURL: "https://front.test/callback"}
		failed, err := validation.Validate(ctx, &form)
		if err != nil {
			t.Fatalf("validating: %v", err)
		}
		if len(failed) != 0 {
			t.Errorf("the allowed URL failed with %v, want it to pass", failed.Messages("return_url"))
		}

		// The refused URL fails with the PHP message.
		form = returnUrlForm{ReturnURL: "https://evil.test/"}
		failed, err = validation.Validate(ctx, &form)
		if err != nil {
			t.Fatalf("validating: %v", err)
		}
		messages := failed.Messages("return_url")
		if len(messages) == 0 {
			t.Fatal("the refused URL passed, want the rule to fail")
		}
		if messages[0] != "The return URL is not allowed for this site." {
			t.Errorf("the failure message = %q, want the PHP message", messages[0])
		}

		return nil
	}); err != nil {
		t.Fatalf("the rule check: %v", err)
	}
}