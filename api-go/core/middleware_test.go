package core_test

// The core global middleware's endpoint tests: RequestId, EnforceTrustedOrigin,
// ProtectJsonResponses and Idempotency. The PHP tests register their routes
// with Route::any(...) inside setUp and flip config and the app environment
// mid-test; the Go port registers the same routes through a test option and
// builds one client per environment, because the Go middleware read the
// config and the environment once, at registration (see
// port/packages/core/deviations.md). The helpers reuse the handlers_test.go
// tenant setup and the apiRequest builder.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/cache"
	"go.laravel.com/config"
	"go.laravel.com/laraveltest"
	"go.laravel.com/routing"
	"go.laravel.com/str"
	"go.laravel.com/web"
	"go.laravel.com/webtest"

	"app/core"
	"app/passport"
	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
)

// The EnforceTrustedOriginTest origins: the tenant's own apps and its content
// origin, the PHP test's FRONT, ADMIN and CONTENT constants.
const (
	originFront   = "https://coffee.ulams.app"
	originAdmin   = "https://coffee.admin.ulams.app"
	originContent = "https://coffee.content.ulams.app"
	originAPI     = "https://coffee.api.ulams.app"
)

// idemCalls counts the handler calls the IdempotencyTest routes make, the Go
// counterpart of the PHP test's static $calls. Each test builds its own, so
// the counts never leak between tests.
type idemCalls struct {
	n int
}

// withMiddlewareTestRoutes registers the routes the middleware tests need, the
// Go counterpart of the PHP tests' Route::any(...) calls in setUp: the origin
// check's endpoints, the ProtectJsonResponses endpoints and the Idempotency
// counter routes behind passport.Auth (the PHP auth:api guard).
func withMiddlewareTestRoutes(calls *idemCalls) laraveltest.Option {
	return laraveltest.OptionFunc(func(t testing.TB, options *laravel.Options) {
		api := options.Routes.API
		options.Routes.API = func(route *routing.Router, cfg *config.Config) {
			api(route, cfg)

			ok := func(r *web.Request) *web.Response {
				return web.JSON(map[string]any{"ok": true})
			}

			// The EnforceTrustedOriginTest endpoints, registered for every
			// method the way the PHP Route::any does.
			for _, uri := range []string{
				"/test/write",
				"/admin/course-builder/sessions",
				"/admin/files/upload",
				"/scorm/content/abc/track",
				"/liascript/progress/5",
				"/cmi5/fetch",
				"/lti/tool/launch",
				"/payments-gateways/webhook/stripe",
			} {
				route.Any(uri, ok)
			}

			// The ProtectJsonResponsesTest endpoints.
			route.Get("/test/json", func(r *web.Request) *web.Response {
				return web.JSON(map[string]any{"secret": 1})
			})
			route.Get("/test/file", func(r *web.Request) *web.Response {
				res := web.Text("PNG")
				res.Header.Set("Content-Type", "image/png")

				return res
			})
			route.Get("/test/public-json", func(r *web.Request) *web.Response {
				res := web.JSON([]any{})
				res.Header.Set("Cross-Origin-Resource-Policy", "cross-origin")

				return res
			})

			// The IdempotencyTest counter routes, behind passport.Auth the way
			// the PHP routes carry auth:api.
			authed := route.Middleware(passport.Auth)
			authed.Post("/zz/idem", func(r *web.Request) *web.Response {
				calls.n++

				return web.JSON(map[string]any{"n": calls.n, "success": true}).
					WithStatus(http.StatusCreated).
					WithHeader("Location", "/api/zz/idem/1")
			})
			authed.Post("/zz/idem-fail", func(r *web.Request) *web.Response {
				calls.n++
				if calls.n == 1 {
					return web.JSON(map[string]any{"n": calls.n}).WithStatus(http.StatusInternalServerError)
				}

				return web.JSON(map[string]any{"n": calls.n})
			})
			authed.Post("/zz/idem-forbidden", func(r *web.Request) *web.Response {
				calls.n++
				if calls.n == 1 {
					return web.JSON(map[string]any{"n": calls.n}).WithStatus(http.StatusForbidden)
				}

				return web.JSON(map[string]any{"n": calls.n})
			})
			authed.Post("/zz/idem-upload", func(r *web.Request) *web.Response {
				calls.n++

				return web.JSON(map[string]any{"n": calls.n})
			})
		}
	})
}

// originClient builds a test client with the EnforceTrustedOriginTest config:
// the app's own origins and the content origin, in the given environment,
// plus any extra environment the test overrides.
func originClient(t *testing.T, env string, extra map[string]string) *laraveltest.Client {
	t.Helper()

	vars := map[string]string{
		"APP_ENV":        env,
		"APP_URL":        originAPI,
		"FRONTEND_URL":   originFront + "/email",
		"ADMIN_URL":      originAdmin,
		"CONTENT_ORIGIN": originContent,
	}
	for key, value := range extra {
		vars[key] = value
	}

	return tests.New(t,
		laraveltest.Env(vars),
		withMiddlewareTestRoutes(&idemCalls{}),
	)
}

// middlewareRequest builds a request to path on the test tenant's host,
// carrying the given headers.
func middlewareRequest(method, path string, headers map[string]string) *http.Request {
	request := httptest.NewRequest(method, path, nil)
	request.Host = tenancytest.HostA
	request.Header.Set("Accept", "application/json")
	for name, value := range headers {
		request.Header.Set(name, value)
	}

	return request
}

// postJSON posts body as JSON to path on the test tenant's host, carrying
// token as a bearer token and the given headers.
func postJSON(t *testing.T, client *laraveltest.Client, token, path string, body any, headers map[string]string) *webtest.Response {
	t.Helper()

	request := apiRequest(http.MethodPost, path, tenancytest.HostA, token, body)
	for name, value := range headers {
		request.Header.Set(name, value)
	}

	return client.Do(request)
}

// multipartUpload builds a multipart body carrying one file under the "file"
// field, the Go counterpart of UploadedFile::fake()->createWithContent.
func multipartUpload(t *testing.T, fileName, content string) (*bytes.Buffer, string) {
	t.Helper()

	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("file", fileName)
	if err != nil {
		t.Fatalf("creating the multipart file: %v", err)
	}
	if _, err := part.Write([]byte(content)); err != nil {
		t.Fatalf("writing the multipart file: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("closing the multipart writer: %v", err)
	}

	return &body, writer.FormDataContentType()
}

// postMultipart posts a multipart body to path on the test tenant's host,
// carrying token as a bearer token and the given headers.
func postMultipart(t *testing.T, client *laraveltest.Client, token, path string, body *bytes.Buffer, contentType string, headers map[string]string) *webtest.Response {
	t.Helper()

	request := httptest.NewRequest(http.MethodPost, path, body)
	request.Host = tenancytest.HostA
	request.Header.Set("Accept", "application/json")
	request.Header.Set("Content-Type", contentType)
	request.Header.Set("Authorization", "Bearer "+token)
	for name, value := range headers {
		request.Header.Set(name, value)
	}

	return client.Do(request)
}

// isULIDValue reports whether value is a 26-character ULID in any letter case,
// the Go counterpart of the PHP Str::isUlid the RequestIdTest asserts with.
func isULIDValue(value string) bool {
	if len(value) != 26 {
		return false
	}

	const alphabet = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"
	for _, c := range strings.ToUpper(value) {
		if !strings.ContainsRune(alphabet, c) {
			return false
		}
	}

	return true
}

// ---------------------------------------------------------------------------
// RequestIdTest
// ---------------------------------------------------------------------------

// TestRequestIdAValidIdIsEchoed ports RequestIdTest::testAValidIdIsEchoed.
func TestRequestIdAValidIdIsEchoed(t *testing.T) {
	client := tests.New(t, withMiddlewareTestRoutes(&idemCalls{}))
	tenancytest.TwoTenants(t, client)

	uuid := "550e8400-e29b-41d4-a716-446655440000"
	ulid := str.ULID()

	res := client.Do(middlewareRequest(http.MethodGet, "/api/core/health-check", map[string]string{"X-Request-Id": uuid}))
	res.AssertHeader("X-Request-Id", uuid)

	res = client.Do(middlewareRequest(http.MethodGet, "/api/core/health-check", map[string]string{"X-Request-Id": ulid}))
	res.AssertHeader("X-Request-Id", ulid)
}

// TestRequestIdAnInvalidOrMissingIdIsReplacedByAUlid ports
// RequestIdTest::testAnInvalidOrMissingIdIsReplacedByAUlid.
func TestRequestIdAnInvalidOrMissingIdIsReplacedByAUlid(t *testing.T) {
	client := tests.New(t, withMiddlewareTestRoutes(&idemCalls{}))
	tenancytest.TwoTenants(t, client)

	for _, given := range []string{"", "x", "evil\r\nHeader: 1", strings.Repeat("a", 300)} {
		headers := map[string]string{}
		if given != "" {
			headers["X-Request-Id"] = given
		}

		res := client.Do(middlewareRequest(http.MethodGet, "/api/core/health-check", headers))
		id := res.Header.Get("X-Request-Id")
		if !isULIDValue(id) {
			t.Errorf("the replaced request id %q is not a ULID", id)
		}
	}
}

// ---------------------------------------------------------------------------
// EnforceTrustedOriginTest
// ---------------------------------------------------------------------------

// TestEnforceTrustedOriginContentOriginCannotWrite ports
// EnforceTrustedOriginTest::testContentOriginCannotWriteToStudioUploadsOrAnyOtherEndpoint.
func TestEnforceTrustedOriginContentOriginCannotWrite(t *testing.T) {
	client := originClient(t, "production", nil)
	tenancytest.TwoTenants(t, client)

	for _, uri := range []string{"/api/admin/course-builder/sessions", "/api/admin/files/upload", "/api/test/write"} {
		for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
			client.Do(middlewareRequest(method, uri, map[string]string{"Origin": originContent})).
				AssertForbidden()
		}
	}
}

// TestEnforceTrustedOriginContentOriginIsRefusedEvenWhenListedAsTrusted ports
// EnforceTrustedOriginTest::testContentOriginIsRefusedEvenWhenListedAsTrusted.
func TestEnforceTrustedOriginContentOriginIsRefusedEvenWhenListedAsTrusted(t *testing.T) {
	client := originClient(t, "production", map[string]string{
		"TRUSTED_ORIGINS": originContent + ",https://other.content.ulams.app",
	})
	tenancytest.TwoTenants(t, client)

	client.Do(middlewareRequest(http.MethodPost, "/api/test/write", map[string]string{"Origin": originContent})).
		AssertForbidden()
	client.Do(middlewareRequest(http.MethodPost, "/api/test/write", map[string]string{"Origin": "https://other.content.ulams.app"})).
		AssertForbidden()
}

// TestEnforceTrustedOriginOwnAppOriginsPass ports
// EnforceTrustedOriginTest::testOwnAppOriginsPass.
func TestEnforceTrustedOriginOwnAppOriginsPass(t *testing.T) {
	client := originClient(t, "production", nil)
	tenancytest.TwoTenants(t, client)

	for _, origin := range []string{originFront, originAdmin, originAPI} {
		client.Do(middlewareRequest(http.MethodPost, "/api/test/write", map[string]string{"Origin": origin})).
			AssertOK()
	}
}

// TestEnforceTrustedOriginAnotherTenantsOriginsAreRefused ports
// EnforceTrustedOriginTest::testAnotherTenantsOriginsAreRefused.
func TestEnforceTrustedOriginAnotherTenantsOriginsAreRefused(t *testing.T) {
	client := originClient(t, "production", nil)
	tenancytest.TwoTenants(t, client)

	for _, origin := range []string{
		"https://tea.ulams.app",
		"https://tea.admin.ulams.app",
		"http://coffee.ulams.app",
		"https://coffee.ulams.app:8443",
		"https://coffee.ulams.app.evil.example",
	} {
		client.Do(middlewareRequest(http.MethodPost, "/api/test/write", map[string]string{"Origin": origin})).
			AssertForbidden()
	}
}

// TestEnforceTrustedOriginExtraTrustedOriginsAreConfigurable ports
// EnforceTrustedOriginTest::testExtraTrustedOriginsAreConfigurable.
func TestEnforceTrustedOriginExtraTrustedOriginsAreConfigurable(t *testing.T) {
	client := originClient(t, "production", map[string]string{
		"TRUSTED_ORIGINS": "https://partner.example",
	})
	tenancytest.TwoTenants(t, client)

	client.Do(middlewareRequest(http.MethodPost, "/api/test/write", map[string]string{"Origin": "https://partner.example"})).
		AssertOK()
}

// TestEnforceTrustedOriginLocalhostIsTrustedOutsideProductionOnly ports
// EnforceTrustedOriginTest::testLocalhostIsTrustedOutsideProductionOnly. The
// PHP test flips the app environment and the content origin mid-test; the Go
// port reads both at registration, so it builds one client per environment.
func TestEnforceTrustedOriginLocalhostIsTrustedOutsideProductionOnly(t *testing.T) {
	// The production client deliberately gets no tenants. EnforceTrustedOrigin
	// is prepended ahead of the tenancy Identify middleware, so the request
	// below is refused with 403 before any host is resolved to a tenant. The
	// local client does need its tenants, because its requests pass the origin
	// check and reach the handler. Giving both clients tenants would also
	// deadlock: each RefreshDatabase transaction inserts the same unique
	// tenant slug and api_host, and the second client's insert waits on the
	// first client's transaction, which only rolls back when the test ends.
	production := originClient(t, "production", nil)

	production.Do(middlewareRequest(http.MethodPost, "/api/test/write", map[string]string{"Origin": "http://localhost:3000"})).
		AssertForbidden()

	local := originClient(t, "local", map[string]string{
		"CONTENT_ORIGIN": "http://coffee.content.localhost",
	})
	tenancytest.TwoTenants(t, local)

	local.Do(middlewareRequest(http.MethodPost, "/api/test/write", map[string]string{"Origin": "http://localhost:3000"})).
		AssertOK()
	local.Do(middlewareRequest(http.MethodPost, "/api/test/write", map[string]string{"Origin": "http://coffee.app.localhost:4321"})).
		AssertOK()
	// The development content origin is *.localhost too, and still refused.
	local.Do(middlewareRequest(http.MethodPost, "/api/test/write", map[string]string{"Origin": "http://coffee.content.localhost"})).
		AssertForbidden()
	local.Do(middlewareRequest(http.MethodPost, "/api/test/write", map[string]string{"Origin": "http://tea.content.localhost"})).
		AssertForbidden()
}

// TestEnforceTrustedOriginNonBrowserClientsWithoutOriginPass ports
// EnforceTrustedOriginTest::testNonBrowserClientsWithoutOriginPass.
func TestEnforceTrustedOriginNonBrowserClientsWithoutOriginPass(t *testing.T) {
	client := originClient(t, "production", nil)
	tenancytest.TwoTenants(t, client)

	client.Do(middlewareRequest(http.MethodPost, "/api/test/write", nil)).AssertOK()
	client.Do(middlewareRequest(http.MethodPost, "/api/test/write", map[string]string{"Sec-Fetch-Site": "same-origin"})).
		AssertOK()
}

// TestEnforceTrustedOriginWithoutOriginACrossSiteFetchMetadataIsRefused ports
// EnforceTrustedOriginTest::testWithoutOriginACrossSiteFetchMetadataIsRefused.
func TestEnforceTrustedOriginWithoutOriginACrossSiteFetchMetadataIsRefused(t *testing.T) {
	client := originClient(t, "production", nil)
	tenancytest.TwoTenants(t, client)

	for _, site := range []string{"same-site", "cross-site"} {
		client.Do(middlewareRequest(http.MethodPost, "/api/test/write", map[string]string{"Sec-Fetch-Site": site})).
			AssertForbidden()
	}
}

// TestEnforceTrustedOriginOriginNullIsRefusedExceptOnTheExemptEndpoints ports
// EnforceTrustedOriginTest::testOriginNullIsRefusedExceptOnTheExemptEndpoints.
func TestEnforceTrustedOriginOriginNullIsRefusedExceptOnTheExemptEndpoints(t *testing.T) {
	client := originClient(t, "production", nil)
	tenancytest.TwoTenants(t, client)

	client.Do(middlewareRequest(http.MethodPost, "/api/test/write", map[string]string{"Origin": "null"})).
		AssertForbidden()
	client.Do(middlewareRequest(http.MethodPost, "/api/admin/files/upload", map[string]string{"Origin": "null"})).
		AssertForbidden()

	// The sandboxed players authenticate with their scoped tracking token, not
	// with cookies, so the exempt endpoints accept any origin.
	for _, uri := range []string{
		"/api/scorm/content/abc/track",
		"/api/liascript/progress/5",
		"/api/cmi5/fetch",
		"/api/lti/tool/launch",
		"/api/payments-gateways/webhook/stripe",
	} {
		client.Do(middlewareRequest(http.MethodPost, uri, map[string]string{"Origin": "null"})).AssertOK()
		client.Do(middlewareRequest(http.MethodPost, uri, map[string]string{"Origin": originContent})).AssertOK()
	}
}

// TestEnforceTrustedOriginReadsAreNotChecked ports
// EnforceTrustedOriginTest::testReadsAreNotChecked.
func TestEnforceTrustedOriginReadsAreNotChecked(t *testing.T) {
	client := originClient(t, "production", nil)
	tenancytest.TwoTenants(t, client)

	client.Do(middlewareRequest(http.MethodGet, "/api/test/write", map[string]string{"Origin": originContent})).
		AssertOK()
}

// TestEnforceTrustedOriginCheckCanBeSwitchedOff ports
// EnforceTrustedOriginTest::testCheckCanBeSwitchedOff.
func TestEnforceTrustedOriginCheckCanBeSwitchedOff(t *testing.T) {
	client := originClient(t, "production", map[string]string{"ORIGIN_CHECK": "false"})
	tenancytest.TwoTenants(t, client)

	client.Do(middlewareRequest(http.MethodPost, "/api/test/write", map[string]string{"Origin": originContent})).
		AssertOK()
}

// ---------------------------------------------------------------------------
// ProtectJsonResponsesTest
// ---------------------------------------------------------------------------

// TestProtectJsonResponsesJsonAnswersCannotBeEmbeddedByOtherOrigins ports
// ProtectJsonResponsesTest::testJsonAnswersCannotBeEmbeddedByOtherOrigins.
func TestProtectJsonResponsesJsonAnswersCannotBeEmbeddedByOtherOrigins(t *testing.T) {
	client := tests.New(t, withMiddlewareTestRoutes(&idemCalls{}))
	tenancytest.TwoTenants(t, client)

	client.Do(middlewareRequest(http.MethodGet, "/api/test/json", nil)).
		AssertOK().
		AssertHeader("Cross-Origin-Resource-Policy", "same-origin").
		AssertHeader("X-Content-Type-Options", "nosniff")
}

// TestProtectJsonResponsesFilesKeepTheirOwnPolicy ports
// ProtectJsonResponsesTest::testFilesKeepTheirOwnPolicy.
func TestProtectJsonResponsesFilesKeepTheirOwnPolicy(t *testing.T) {
	client := tests.New(t, withMiddlewareTestRoutes(&idemCalls{}))
	tenancytest.TwoTenants(t, client)

	client.Do(middlewareRequest(http.MethodGet, "/api/test/file", nil)).
		AssertHeaderMissing("Cross-Origin-Resource-Policy")

	client.Do(middlewareRequest(http.MethodGet, "/api/test/public-json", nil)).
		AssertHeader("Cross-Origin-Resource-Policy", "cross-origin")
}

// ---------------------------------------------------------------------------
// IdempotencyTest
// ---------------------------------------------------------------------------

// TestIdempotencySameKeyAndBodyReplaysTheStoredResponse ports
// IdempotencyTest::testSameKeyAndBodyReplaysTheStoredResponse.
func TestIdempotencySameKeyAndBodyReplaysTheStoredResponse(t *testing.T) {
	calls := &idemCalls{}
	client := tests.New(t, withMiddlewareTestRoutes(calls))
	a, _ := tenancytest.TwoTenants(t, client)
	_, token, _ := setupTenant(t, client, a, "IdemUser", "idem@core.test", nil)

	headers := map[string]string{"Idempotency-Key": "abc-1"}
	first := postJSON(t, client, token, "/api/zz/idem", map[string]any{"a": 1}, headers)
	first.AssertCreated()

	second := postJSON(t, client, token, "/api/zz/idem", map[string]any{"a": 1}, headers)
	second.AssertCreated()

	if calls.n != 1 {
		t.Errorf("the handler ran %d times, want 1 (the second request replays)", calls.n)
	}
	if first.Body != second.Body {
		t.Errorf("the replayed body %q differs from the stored %q", second.Body, first.Body)
	}
	second.AssertHeader("Idempotent-Replayed", "true")
	second.AssertHeader("Location", "/api/zz/idem/1")
	if first.Header.Get("Idempotent-Replayed") != "" {
		t.Errorf("the first response carries Idempotent-Replayed %q, want it absent", first.Header.Get("Idempotent-Replayed"))
	}
}

// TestIdempotencySameKeyWithAnotherBodyIsAMismatch ports
// IdempotencyTest::testSameKeyWithAnotherBodyIsAMismatch.
func TestIdempotencySameKeyWithAnotherBodyIsAMismatch(t *testing.T) {
	calls := &idemCalls{}
	client := tests.New(t, withMiddlewareTestRoutes(calls))
	a, _ := tenancytest.TwoTenants(t, client)
	_, token, _ := setupTenant(t, client, a, "IdemUser", "idem@core.test", nil)

	headers := map[string]string{"Idempotency-Key": "abc-2"}
	postJSON(t, client, token, "/api/zz/idem", map[string]any{"a": 1}, headers).AssertCreated()

	second := postJSON(t, client, token, "/api/zz/idem", map[string]any{"a": 2}, headers)
	second.AssertStatus(http.StatusUnprocessableEntity)
	second.AssertJSONPath("error", "idempotency_mismatch")

	if calls.n != 1 {
		t.Errorf("the handler ran %d times, want 1 (the mismatch is refused)", calls.n)
	}
}

// TestIdempotencyKeysAreScopedPerUserAndRoute ports
// IdempotencyTest::testKeysAreScopedPerUserAndRoute.
func TestIdempotencyKeysAreScopedPerUserAndRoute(t *testing.T) {
	calls := &idemCalls{}
	client := tests.New(t, withMiddlewareTestRoutes(calls))
	a, _ := tenancytest.TwoTenants(t, client)
	// setupTenant stores a fresh passport key pair every call, so a second
	// call would rotate the keys and invalidate the first user's token. The
	// second user is created and issued a token against the tenant the first
	// call returned, keeping one key pair for both tokens.
	_, tokenA, tenantA := setupTenant(t, client, a, "UserA", "a@core.test", nil)
	userB := createUser(t, client, tenantA, "UserB", "b@core.test")
	tokenB := issueToken(t, client, tenantA, &userB)

	headers := map[string]string{"Idempotency-Key": "shared"}
	postJSON(t, client, tokenA, "/api/zz/idem", map[string]any{}, headers).AssertCreated()
	postJSON(t, client, tokenB, "/api/zz/idem", map[string]any{}, headers).AssertCreated()
	postJSON(t, client, tokenA, "/api/zz/idem-upload", map[string]any{}, headers).AssertOK()

	if calls.n != 3 {
		t.Errorf("the handler ran %d times, want 3 (each user and route scopes the key)", calls.n)
	}
}

// TestIdempotencyWithoutAKeyEveryRequestRuns ports
// IdempotencyTest::testWithoutAKeyEveryRequestRuns.
func TestIdempotencyWithoutAKeyEveryRequestRuns(t *testing.T) {
	calls := &idemCalls{}
	client := tests.New(t, withMiddlewareTestRoutes(calls))
	a, _ := tenancytest.TwoTenants(t, client)
	_, token, _ := setupTenant(t, client, a, "IdemUser", "idem@core.test", nil)

	postJSON(t, client, token, "/api/zz/idem", map[string]any{}, nil).AssertCreated()
	postJSON(t, client, token, "/api/zz/idem", map[string]any{}, nil).AssertCreated()

	if calls.n != 2 {
		t.Errorf("the handler ran %d times, want 2 (no key means no idempotency)", calls.n)
	}
}

// TestIdempotencyAConcurrentDuplicateGets409 ports
// IdempotencyTest::testAConcurrentDuplicateGets409. The PHP test pre-acquires
// the cache lock; the Go port acquires it on the tenant-scoped cache under the
// same base the middleware computes.
func TestIdempotencyAConcurrentDuplicateGets409(t *testing.T) {
	calls := &idemCalls{}
	client := tests.New(t, withMiddlewareTestRoutes(calls))
	a, _ := tenancytest.TwoTenants(t, client)
	user, token, _ := setupTenant(t, client, a, "IdemUser", "idem@core.test", nil)

	// The base the middleware computes: a sha256 of the host, the user, the
	// method, the path and the key.
	base := "idempotency:" + sha256Hex(strings.Join([]string{
		strings.ToLower(tenancytest.HostA),
		strconv.FormatInt(user.ID, 10),
		http.MethodPost,
		"/api/zz/idem",
		"busy",
	}, "|"))

	var held *cache.AtomicLock
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		held = tenancy.Cache(ctx).Lock(base+":lock", 30*time.Second)

		acquired, err := held.Acquire(ctx)
		if err != nil {
			return err
		}
		if !acquired {
			t.Error("the test could not acquire the idempotency lock")
		}

		return nil
	}); err != nil {
		t.Fatalf("acquiring the idempotency lock: %v", err)
	}

	duplicate := postJSON(t, client, token, "/api/zz/idem", map[string]any{}, map[string]string{"Idempotency-Key": "busy"})
	duplicate.AssertStatus(http.StatusConflict)
	duplicate.AssertJSONPath("error", "idempotency_in_progress")

	if calls.n != 0 {
		t.Errorf("the handler ran %d times, want 0 (the duplicate is refused)", calls.n)
	}

	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		_, err := held.Release(ctx)

		return err
	}); err != nil {
		t.Fatalf("releasing the idempotency lock: %v", err)
	}

	postJSON(t, client, token, "/api/zz/idem", map[string]any{}, map[string]string{"Idempotency-Key": "busy"}).
		AssertCreated()
}

// TestIdempotencyServerErrorsAndForbiddenAnswersAreNotStored ports
// IdempotencyTest::testServerErrorsAndForbiddenAnswersAreNotStored.
func TestIdempotencyServerErrorsAndForbiddenAnswersAreNotStored(t *testing.T) {
	calls := &idemCalls{}
	client := tests.New(t, withMiddlewareTestRoutes(calls))
	a, _ := tenancytest.TwoTenants(t, client)
	_, token, _ := setupTenant(t, client, a, "IdemUser", "idem@core.test", nil)

	headers := map[string]string{"Idempotency-Key": "retry-me"}
	postJSON(t, client, token, "/api/zz/idem-fail", map[string]any{}, headers).
		AssertStatus(http.StatusInternalServerError)
	postJSON(t, client, token, "/api/zz/idem-fail", map[string]any{}, headers).AssertOK()

	calls.n = 0
	headers = map[string]string{"Idempotency-Key": "retry-403"}
	postJSON(t, client, token, "/api/zz/idem-forbidden", map[string]any{}, headers).
		AssertStatus(http.StatusForbidden)
	postJSON(t, client, token, "/api/zz/idem-forbidden", map[string]any{}, headers).AssertOK()
}

// TestIdempotencyKeyLengthIsLimitedAndGuestsAreNotAffected ports
// IdempotencyTest::testKeyLengthIsLimitedAndGuestsAreNotAffected.
func TestIdempotencyKeyLengthIsLimitedAndGuestsAreNotAffected(t *testing.T) {
	calls := &idemCalls{}
	client := tests.New(t, withMiddlewareTestRoutes(calls))
	a, _ := tenancytest.TwoTenants(t, client)
	_, token, _ := setupTenant(t, client, a, "IdemUser", "idem@core.test", nil)

	tooLong := postJSON(t, client, token, "/api/zz/idem", map[string]any{}, map[string]string{"Idempotency-Key": strings.Repeat("k", 256)})
	tooLong.AssertStatus(http.StatusUnprocessableEntity)
	tooLong.AssertJSONPath("error", "idempotency_key_invalid")

	postJSON(t, client, token, "/api/zz/idem", map[string]any{}, map[string]string{"Idempotency-Key": strings.Repeat("k", 255)}).
		AssertCreated()
}

// TestIdempotencyUploadsAreComparedByContent ports
// IdempotencyTest::testUploadsAreComparedByContent.
func TestIdempotencyUploadsAreComparedByContent(t *testing.T) {
	calls := &idemCalls{}
	client := tests.New(t, withMiddlewareTestRoutes(calls))
	a, _ := tenancytest.TwoTenants(t, client)
	_, token, _ := setupTenant(t, client, a, "IdemUser", "idem@core.test", nil)

	headers := map[string]string{"Idempotency-Key": "up-1"}

	one, oneType := multipartUpload(t, "a.txt", "hello")
	postMultipart(t, client, token, "/api/zz/idem-upload", one, oneType, headers).AssertOK()

	same, sameType := multipartUpload(t, "a.txt", "hello")
	postMultipart(t, client, token, "/api/zz/idem-upload", same, sameType, headers).
		AssertOK().
		AssertHeader("Idempotent-Replayed", "true")

	other, otherType := multipartUpload(t, "a.txt", "world")
	postMultipart(t, client, token, "/api/zz/idem-upload", other, otherType, headers).
		AssertStatus(http.StatusUnprocessableEntity)

	if calls.n != 1 {
		t.Errorf("the handler ran %d times, want 1 (the same content replays, the other mismatches)", calls.n)
	}

	if core.IdempotencyTTL != 86400*time.Second {
		t.Errorf("IdempotencyTTL = %v, want 86400s", core.IdempotencyTTL)
	}
}

// TestIdempotencyKeysAreScopedPerTenant is the two-tenant check task 101004
// requires: the same Idempotency-Key on two tenants runs twice, because the
// stored response lives on the tenant-scoped cache and the base carries the
// host.
func TestIdempotencyKeysAreScopedPerTenant(t *testing.T) {
	calls := &idemCalls{}
	client := tests.New(t, withMiddlewareTestRoutes(calls))
	a, b := tenancytest.TwoTenants(t, client)
	_, tokenA, _ := setupTenant(t, client, a, "UserA", "a@core.test", nil)
	_, tokenB, _ := setupTenant(t, client, b, "UserB", "b@core.test", nil)

	headers := map[string]string{"Idempotency-Key": "shared-across-tenants"}
	postJSON(t, client, tokenA, "/api/zz/idem", map[string]any{}, headers).AssertCreated()

	// The second request goes to the other tenant's host, carrying that
	// tenant's token: the idempotency base carries the host, so the same key
	// on tenant B is a different key and runs again.
	second := apiRequest(http.MethodPost, "/api/zz/idem", tenancytest.HostB, tokenB, map[string]any{})
	for name, value := range headers {
		second.Header.Set(name, value)
	}
	client.Do(second).AssertCreated()

	if calls.n != 2 {
		t.Errorf("the handler ran %d times, want 2 (the keys are tenant-scoped)", calls.n)
	}
}

// sha256Hex answers the hex sha256 of value, the Go counterpart of the PHP
// hash('sha256', ...) the IdempotencyTest's lock base uses.
func sha256Hex(value string) string {
	sum := sha256.Sum256([]byte(value))

	return hex.EncodeToString(sum[:])
}