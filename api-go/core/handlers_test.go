package core_test

// The core HTTP layer's endpoint tests: the CSP report collector and its
// admin list (CspReportTest, ADR 0044), the health check (HealthCheckTest)
// and the packages list and timezone middleware (CoreControllerTest). The
// helpers set up the tenants the requests go to, the way the bookmarksnotes
// package's helpers do; the PHP tests' makeAdmin/makeStudent/makeInstructor
// become users carrying the matching role.

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"
	laravel "go.laravel.com"
	"go.laravel.com/crypt"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/webtest"

	"app/core"
	"app/models"
	"app/passport"
	"app/permissions"
	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
)

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

// setupTenant prepares tenant for an HTTP test: a fresh Passport key pair, a
// personal access client, a user carrying the given roles and a bearer token
// issued for it. It returns the user with the token and the tenant struct
// carrying the new keys.
func setupTenant(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, name, email string, roles []string) (models.User, string, tenancy.Tenant) {
	t.Helper()

	setPassportKeys(t, client, &tenant)
	tenancy.RegistryFrom(client.Context()).Forget(tenant.APIHost)
	createPersonalAccessClient(t, client, tenant)

	user := createUser(t, client, tenant, name, email)

	if len(roles) > 0 {
		if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
			return permissions.Assign(ctx, &user, roles...)
		}); err != nil {
			t.Fatalf("assigning the roles: %v", err)
		}
	}

	return user, issueToken(t, client, tenant, &user), tenant
}

// newToken creates a user of tenant and returns a bearer token issued for
// it, without granting any role — the user the PHP makeStudent builds for
// the forbidden tests when no role is asserted.
func newToken(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, name, email string, roles []string) string {
	t.Helper()

	_, token, _ := setupTenant(t, client, tenant, name, email, roles)

	return token
}

// setPassportKeys stores a fresh RSA key pair on tenant: the private key PEM
// signs the tokens passport.Issue issues and the public key PEM is what
// passport.Verify checks them against.
func setPassportKeys(t *testing.T, client *laraveltest.Client, tenant *tenancy.Tenant) {
	t.Helper()

	private, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generating the RSA key pair: %v", err)
	}

	privatePEM := string(pem.EncodeToMemory(&pem.Block{
		Type:  "RSA PRIVATE KEY",
		Bytes: x509.MarshalPKCS1PrivateKey(private),
	}))

	der, err := x509.MarshalPKIXPublicKey(&private.PublicKey)
	if err != nil {
		t.Fatalf("marshalling the public key: %v", err)
	}
	publicPEM := string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))

	if err := model.Update(client.Context(), tenant, db.Values{
		"passport_private_key": privatePEM,
		"passport_public_key":  publicPEM,
	}); err != nil {
		t.Fatalf("persisting the %s tenant's passport keys: %v", tenant.Slug, err)
	}

	tenant.PassportPrivateKey = &crypt.Encrypted[string]{Value: privatePEM}
	tenant.PassportPublicKey = &crypt.Encrypted[string]{Value: publicPEM}
}

// createPersonalAccessClient writes the oauth_clients row
// `php artisan passport:client --personal` creates for the tenant.
func createPersonalAccessClient(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant) {
	t.Helper()

	clientID, err := uuid.NewV7()
	if err != nil {
		t.Fatalf("generating the client id: %v", err)
	}

	provider := "users"
	secret := "$2y$10$c2VjcmV0c2VjcmV0c2VjcmV0c2VjcmV0c2VjcmV0c2VjcmV0"
	row := passport.Client{
		ID:           clientID,
		Name:         tenant.Name + " Personal Access Client",
		Secret:       &secret,
		Provider:     &provider,
		RedirectURIs: "[]",
		GrantTypes:   `["personal_access","refresh_token"]`,
	}

	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		return model.Create(ctx, &row)
	}); err != nil {
		t.Fatalf("creating the %s personal access client: %v", tenant.Slug, err)
	}
}

// createUser creates a user in tenant's database and returns it.
func createUser(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, name, email string) models.User {
	t.Helper()

	var user models.User
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		user = models.User{Name: name, Email: &email, FirstName: name, LastName: "Lastname"}

		return model.Create(ctx, &user)
	}); err != nil {
		t.Fatalf("creating the user %s: %v", email, err)
	}

	return user
}

// issueToken issues a personal access token for user in tenant's context.
func issueToken(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, user *models.User) string {
	t.Helper()

	var issued passport.IssuedToken
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		var err error
		issued, err = passport.Issue(ctx, user, "test", []string{"*"})

		return err
	}); err != nil {
		t.Fatalf("issuing the token: %v", err)
	}

	return issued.Token
}

// apiRequest builds a request to path on the given host, carrying token as a
// bearer token when it is not empty and body as a JSON request body when it
// is not nil.
func apiRequest(method, path, host, token string, body any) *http.Request {
	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			panic(err)
		}
		reader = strings.NewReader(string(encoded))
	}

	request := httptest.NewRequest(method, path, reader)
	request.Host = host
	request.Header.Set("Accept", "application/json")
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}

	return request
}

// sendCspReport posts a report to the collector on host with the given
// content type and raw body, the PHP CspReportTest::send helper.
func sendCspReport(t *testing.T, client *laraveltest.Client, host, contentType, body string) *webtest.Response {
	t.Helper()

	request := httptest.NewRequest(http.MethodPost, "/api/csp-report", strings.NewReader(body))
	request.Host = host
	request.Header.Set("Content-Type", contentType)

	return client.Do(request)
}

// legacyReport builds the `application/csp-report` payload the PHP
// CspReportTest::legacy helper builds, with the given overrides.
func legacyReport(overrides map[string]any) string {
	report := map[string]any{
		"document-uri":         "http://coffee.app.localhost:4321/learn/1/2?token=secret#frag",
		"effective-directive":  "frame-src",
		"violated-directive":   "frame-src 'self'",
		"blocked-uri":          "https://tool.example.test/lti/login?login_hint=secret",
	}
	for key, value := range overrides {
		report[key] = value
	}

	encoded, err := json.Marshal(map[string]any{"csp-report": report})
	if err != nil {
		panic(err)
	}

	return string(encoded)
}

// readCspRows reads the tenant's csp_reports rows, the way the PHP tests
// read CspReport::query().
func readCspRows(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant) []core.CspReport {
	t.Helper()

	var rows []core.CspReport
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		var err error
		rows, err = model.Query[core.CspReport]().Get(ctx)

		return err
	}); err != nil {
		t.Fatalf("reading the csp reports: %v", err)
	}

	return rows
}

// createCspRow writes one csp_reports row directly, the way the PHP tests
// create rows with CspReport::query()->create.
func createCspRow(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, row core.CspReport) {
	t.Helper()

	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		return model.Create(ctx, &row)
	}); err != nil {
		t.Fatalf("creating the csp report row: %v", err)
	}
}

// ---------------------------------------------------------------------------
// CspReportTest
// ---------------------------------------------------------------------------

// TestAReportUriReportIsStoredWithoutUrlsOrQueryStrings ports
// CspReportTest::test_a_report_uri_report_is_stored_without_urls_or_query_strings.
func TestAReportUriReportIsStoredWithoutUrlsOrQueryStrings(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	res := sendCspReport(t, client, tenancytest.HostA, "application/csp-report", legacyReport(nil))
	res.AssertNoContent()

	rows := readCspRows(t, client, a)
	if len(rows) != 1 {
		t.Fatalf("stored %d rows, want 1", len(rows))
	}
	row := rows[0]
	if row.Directive != "frame-src" {
		t.Errorf("directive = %q, want frame-src", row.Directive)
	}
	if row.BlockedHost != "tool.example.test" {
		t.Errorf("blocked_host = %q, want tool.example.test", row.BlockedHost)
	}
	if row.DocumentPath != "/learn/1/2" {
		t.Errorf("document_path = %q, want /learn/1/2", row.DocumentPath)
	}
	if row.Count != 1 {
		t.Errorf("count = %d, want 1", row.Count)
	}
	if strings.Contains(row.DocumentPath, "secret") || strings.Contains(row.BlockedHost, "secret") {
		t.Errorf("the row keeps a query string: %+v", row)
	}
}

// TestReportingApiBatchesAreStoredOneRowPerViolation ports
// CspReportTest::test_reporting_api_batches_are_stored_one_row_per_violation.
func TestReportingApiBatchesAreStoredOneRowPerViolation(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	batch := []any{
		map[string]any{"type": "csp-violation", "url": "http://x", "body": map[string]any{
			"documentURL":        "http://coffee.app.localhost/learn/1/2",
			"effectiveDirective": "script-src-elem",
			"blockedURL":         "inline",
		}},
		map[string]any{"type": "csp-violation", "body": map[string]any{
			"documentURL":        "http://coffee.app.localhost/learn/1/2",
			"effectiveDirective": "img-src",
			"blockedURL":         "http://cdn.example.test:8080/a.png",
		}},
		map[string]any{"type": "deprecation", "body": map[string]any{"id": "x"}},
	}
	encoded, err := json.Marshal(batch)
	if err != nil {
		t.Fatal(err)
	}

	res := sendCspReport(t, client, tenancytest.HostA, "application/reports+json", string(encoded))
	res.AssertNoContent()

	rows := readCspRows(t, client, a)
	if len(rows) != 2 {
		t.Fatalf("stored %d rows, want 2", len(rows))
	}

	byDirective := map[string]string{}
	for _, row := range rows {
		byDirective[row.Directive] = row.BlockedHost
	}
	if byDirective["script-src-elem"] != "inline" {
		t.Errorf("script-src-elem blocked_host = %q, want inline", byDirective["script-src-elem"])
	}
	if byDirective["img-src"] != "cdn.example.test:8080" {
		t.Errorf("img-src blocked_host = %q, want cdn.example.test:8080", byDirective["img-src"])
	}
}

// TestRepeatedViolationsAreAggregatedWithACounter ports
// CspReportTest::test_repeated_violations_are_aggregated_with_a_counter.
func TestRepeatedViolationsAreAggregatedWithACounter(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	sendCspReport(t, client, tenancytest.HostA, "application/csp-report", legacyReport(nil)).AssertNoContent()
	sendCspReport(t, client, tenancytest.HostA, "application/csp-report", legacyReport(map[string]any{
		"blocked-uri": "https://tool.example.test/other?x=1",
	})).AssertNoContent()
	sendCspReport(t, client, tenancytest.HostA, "application/csp-report", legacyReport(map[string]any{
		"document-uri": "http://coffee.app.localhost/learn/3/4",
	})).AssertNoContent()

	rows := readCspRows(t, client, a)
	if len(rows) != 2 {
		t.Fatalf("stored %d rows, want 2", len(rows))
	}

	for _, row := range rows {
		if row.DocumentPath == "/learn/1/2" {
			if row.Count != 2 {
				t.Errorf("count = %d, want 2", row.Count)
			}
			if row.LastSeenAt.Before(row.FirstSeenAt) {
				t.Errorf("last_seen_at %v is before first_seen_at %v", row.LastSeenAt, row.FirstSeenAt)
			}

			return
		}
	}
	t.Fatal("no row for /learn/1/2")
}

// TestKeywordAndSchemelessBlockedSourcesAreKeptAsSuch ports
// CspReportTest::test_keyword_and_schemeless_blocked_sources_are_kept_as_such.
func TestKeywordAndSchemelessBlockedSourcesAreKeptAsSuch(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	for _, blocked := range []string{"inline", "eval", "data:text/html;base64,AAAA", "blob:http://x/abc", ""} {
		sendCspReport(t, client, tenancytest.HostA, "application/csp-report", legacyReport(map[string]any{
			"blocked-uri": blocked,
		})).AssertNoContent()
	}

	rows := readCspRows(t, client, a)
	hosts := make([]string, 0, len(rows))
	for _, row := range rows {
		hosts = append(hosts, row.BlockedHost)
	}
	// Sorted, the way the PHP pluck('blocked_host')->orderBy comparison does.
	for i := 1; i < len(hosts); i++ {
		for j := i; j > 0 && hosts[j] < hosts[j-1]; j-- {
			hosts[j], hosts[j-1] = hosts[j-1], hosts[j]
		}
	}

	want := []string{"blob", "data", "eval", "inline"}
	if len(hosts) != len(want) {
		t.Fatalf("blocked hosts = %v, want %v", hosts, want)
	}
	for i := range want {
		if hosts[i] != want[i] {
			t.Fatalf("blocked hosts = %v, want %v", hosts, want)
		}
	}
}

// TestGarbageIsNotStored ports CspReportTest::test_garbage_is_not_stored.
func TestGarbageIsNotStored(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	sendCspReport(t, client, tenancytest.HostA, "application/csp-report", legacyReport(map[string]any{
		"effective-directive": "x'; drop table",
	})).AssertNoContent()
	sendCspReport(t, client, tenancytest.HostA, "application/csp-report", `{"csp-report": {"blocked-uri": "x"}}`).AssertNoContent()
	sendCspReport(t, client, tenancytest.HostA, "application/csp-report", `{"csp-report": "nope"}`).AssertNoContent()
	sendCspReport(t, client, tenancytest.HostA, "application/reports+json", `[{"type": "csp-violation", "body": "nope"}, "x", 5]`).AssertNoContent()

	if rows := readCspRows(t, client, a); len(rows) != 0 {
		t.Fatalf("stored %d rows, want 0", len(rows))
	}
}

// TestLongValuesAreTruncated ports CspReportTest::test_long_values_are_truncated.
func TestLongValuesAreTruncated(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	sendCspReport(t, client, tenancytest.HostA, "application/csp-report", legacyReport(map[string]any{
		"document-uri": "http://coffee.app.localhost/" + strings.Repeat("a", 400),
		"blocked-uri":  "https://" + strings.Repeat("b", 400) + ".example.test/x",
	})).AssertNoContent()

	rows := readCspRows(t, client, a)
	if len(rows) != 1 {
		t.Fatalf("stored %d rows, want 1", len(rows))
	}
	row := rows[0]
	if len(row.DocumentPath) != 255 {
		t.Errorf("document_path length = %d, want 255", len(row.DocumentPath))
	}
	if len(row.BlockedHost) > 255 {
		t.Errorf("blocked_host length = %d, want at most 255", len(row.BlockedHost))
	}
}

// TestAReportRequestIsLimitedToTwentyViolations ports
// CspReportTest::test_a_report_request_is_limited_to_twenty_violations.
func TestAReportRequestIsLimitedToTwentyViolations(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	batch := make([]any, 0, 30)
	for i := 0; i < 30; i++ {
		batch = append(batch, map[string]any{"type": "csp-violation", "body": map[string]any{
			"documentURL":        "http://a.test/p" + strings.Repeat("x", 0) + itoa(i),
			"effectiveDirective": "img-src",
			"blockedURL":         "http://b.test/x",
		}})
	}
	encoded, err := json.Marshal(batch)
	if err != nil {
		t.Fatal(err)
	}

	sendCspReport(t, client, tenancytest.HostA, "application/reports+json", string(encoded)).AssertNoContent()

	if rows := readCspRows(t, client, a); len(rows) != 20 {
		t.Fatalf("stored %d rows, want 20", len(rows))
	}
}

// itoa renders a non-negative int, the strconv.Itoa the batch builder needs.
func itoa(n int) string { return strconv.Itoa(n) }

// TestTheBodySizeContentTypeAndJsonAreChecked ports
// CspReportTest::test_the_body_size_content_type_and_json_are_checked.
func TestTheBodySizeContentTypeAndJsonAreChecked(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	sendCspReport(t, client, tenancytest.HostA, "application/csp-report", strings.Repeat("x", 16*1024+1)).
		AssertStatus(http.StatusRequestEntityTooLarge)
	sendCspReport(t, client, tenancytest.HostA, "text/plain", legacyReport(nil)).
		AssertStatus(http.StatusUnsupportedMediaType)
	sendCspReport(t, client, tenancytest.HostA, "application/csp-report", "not json").
		AssertStatus(http.StatusBadRequest)
	sendCspReport(t, client, tenancytest.HostA, "application/csp-report", `"a string"`).
		AssertStatus(http.StatusBadRequest)

	if rows := readCspRows(t, client, a); len(rows) != 0 {
		t.Fatalf("stored %d rows, want 0", len(rows))
	}
}

// TestTheCollectorIsRateLimitedPerIP ports
// CspReportTest::test_the_collector_is_rate_limited_per_ip.
func TestTheCollectorIsRateLimitedPerIP(t *testing.T) {
	client := tests.New(t)
	tenancytest.TwoTenants(t, client)

	// The framework's throttle is a token bucket that gives one attempt back
	// per second, so a burst slower than the refill lets every request
	// through. Freezing the test clock makes the bucket deterministic: the
	// first 60 attempts drain it and the last two are refused, the fixed
	// window assertion this ports.
	client.Freeze()

	statuses := make([]int, 0, 62)
	for i := 0; i < 62; i++ {
		res := sendCspReport(t, client, tenancytest.HostA, "application/csp-report", legacyReport(nil))
		statuses = append(statuses, res.Status)
	}

	accepted := 0
	for _, status := range statuses {
		if status == http.StatusNoContent {
			accepted++
		}
	}
	if accepted != 60 {
		t.Fatalf("%d requests answered 204, want 60", accepted)
	}
	if statuses[len(statuses)-1] != http.StatusTooManyRequests {
		t.Fatalf("the last status = %d, want 429", statuses[len(statuses)-1])
	}
}

// TestContentOriginsAndSandboxedFramesMayReportWithoutCredentials ports
// CspReportTest::test_content_origins_and_sandboxed_frames_may_report_without_credentials.
func TestContentOriginsAndSandboxedFramesMayReportWithoutCredentials(t *testing.T) {
	client := tests.New(t, laraveltest.Env(map[string]string{
		"APP_ENV":      "production",
		"ORIGIN_CHECK": "true",
		// Production turns on the framework's TrustHosts middleware, which
		// trusts APP_URL's host; the PHP test's default localhost host is the
		// tenant host here, so the tenant host is the trusted one.
		"APP_URL": "http://" + tenancytest.HostA,
	}))
	tenancytest.TwoTenants(t, client)

	// The Origin check exempts the collector: package code on the content
	// origin is the main subject.
	for _, origin := range []string{"http://coffee.content.localhost", "null"} {
		request := httptest.NewRequest(http.MethodPost, "/api/csp-report", strings.NewReader(legacyReport(nil)))
		request.Host = tenancytest.HostA
		request.Header.Set("Content-Type", "application/csp-report")
		request.Header.Set("Origin", origin)

		client.Do(request).AssertNoContent()
	}
}

// TestOnlyAdminsReadTheReports ports
// CspReportTest::test_only_admins_read_the_reports.
func TestOnlyAdminsReadTheReports(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	now := date.Now(client.Context())
	createCspRow(t, client, a, core.CspReport{
		Directive:    "frame-src",
		BlockedHost:  "a.test",
		DocumentPath: "/",
		Count:        3,
		FirstSeenAt:  now,
		LastSeenAt:   now,
	})

	// Anonymous: 401.
	client.Do(apiRequest(http.MethodGet, "/api/admin/csp-reports", tenancytest.HostA, "", nil)).
		AssertStatus(http.StatusUnauthorized)

	// A student and a tutor: 403.
	student := newToken(t, client, a, "Student", "student@a.test", []string{string(core.UserRoleStudent)})
	client.Do(apiRequest(http.MethodGet, "/api/admin/csp-reports", tenancytest.HostA, student, nil)).
		AssertStatus(http.StatusForbidden)

	tutor := newToken(t, client, a, "Tutor", "tutor@a.test", []string{string(core.UserRoleTutor)})
	client.Do(apiRequest(http.MethodGet, "/api/admin/csp-reports", tenancytest.HostA, tutor, nil)).
		AssertStatus(http.StatusForbidden)

	// An admin: 200 with the row.
	_, adminToken, _ := setupTenant(t, client, a, "Admin", "admin@a.test", []string{string(core.UserRoleAdmin)})
	res := client.Do(apiRequest(http.MethodGet, "/api/admin/csp-reports", tenancytest.HostA, adminToken, nil))
	res.AssertOK()
	res.AssertJSONPath("data.0.directive", "frame-src")
	res.AssertJSONPath("data.0.blocked_host", "a.test")
	res.AssertJSONPath("data.0.count", 3)
}

// TestPruneDeletesWhatWasNotSeenForThirtyDays ports
// CspReportTest::test_prune_deletes_what_was_not_seen_for_thirty_days. The
// PHP test runs the csp-reports:prune artisan command, which is not ported
// yet; the service function it calls is proved here directly (deviations.md).
func TestPruneDeletesWhatWasNotSeenForThirtyDays(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	now := date.Now(client.Context())
	createCspRow(t, client, a, core.CspReport{
		Directive: "img-src", BlockedHost: "old.test", DocumentPath: "/", Count: 1,
		FirstSeenAt: now.AddDate(0, 0, -32), LastSeenAt: now.AddDate(0, 0, -31),
	})
	createCspRow(t, client, a, core.CspReport{
		Directive: "img-src", BlockedHost: "fresh.test", DocumentPath: "/", Count: 1,
		FirstSeenAt: now.AddDate(0, 0, -30), LastSeenAt: now.AddDate(0, 0, -29),
	})

	var deleted int64
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		deleted, err = core.PruneCspReports(ctx, 30)

		return err
	}); err != nil {
		t.Fatalf("pruning: %v", err)
	}
	if deleted != 1 {
		t.Fatalf("deleted %d rows, want 1", deleted)
	}

	rows := readCspRows(t, client, a)
	if len(rows) != 1 || rows[0].BlockedHost != "fresh.test" {
		t.Fatalf("remaining rows = %+v, want only fresh.test", rows)
	}
}

// ---------------------------------------------------------------------------
// HealthCheckTest
// ---------------------------------------------------------------------------

// healthCheckBody decodes the health check's envelope.
type healthCheckBody struct {
	Data struct {
		DbStatus    string `json:"db_status"`
		RedisStatus string `json:"redis_status"`
		CpuUsage    string `json:"cpu_usage"`
		Disk        struct {
			FreeSpace       *float64 `json:"free_space"`
			TotalSpace      *float64 `json:"total_space"`
			UsedSpace       *float64 `json:"used_space"`
			PercentageUsage string   `json:"percentage_usage"`
			Status          string   `json:"status"`
		} `json:"disk"`
	} `json:"data"`
}

// TestHealthCheck ports HealthCheckTest::testHealthCheck.
func TestHealthCheck(t *testing.T) {
	client := tests.New(t)
	tenancytest.TwoTenants(t, client)

	res := client.Do(apiRequest(http.MethodGet, "/api/core/health-check", tenancytest.HostA, "", nil))
	res.AssertOK()

	var body healthCheckBody
	if err := json.Unmarshal([]byte(res.Body), &body); err != nil {
		t.Fatalf("decoding the health check: %v", err)
	}

	if body.Data.DbStatus != "OK" {
		t.Errorf("db_status = %q, want OK", body.Data.DbStatus)
	}
	if body.Data.Disk.Status != "OK" {
		t.Errorf("disk.status = %q, want OK", body.Data.Disk.Status)
	}
	if body.Data.Disk.FreeSpace == nil || body.Data.Disk.TotalSpace == nil || body.Data.Disk.UsedSpace == nil {
		t.Errorf("the disk probe left out free/total/used: %+v", body.Data.Disk)
	}
	if body.Data.Disk.PercentageUsage == "" {
		t.Error("the disk probe left out percentage_usage")
	}
}

// ---------------------------------------------------------------------------
// CoreControllerTest
// ---------------------------------------------------------------------------

// packagesBody decodes the packages list envelope.
type packagesBody struct {
	Data map[string]string `json:"data"`
}

// TestPackages ports CoreControllerTest::testPackages.
func TestPackages(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	_, adminToken, _ := setupTenant(t, client, a, "Admin", "admin@a.test", []string{string(core.UserRoleAdmin)})

	res := client.Do(apiRequest(http.MethodGet, "/api/core/packages", tenancytest.HostA, adminToken, nil))
	res.AssertOK()

	var body packagesBody
	if err := json.Unmarshal([]byte(res.Body), &body); err != nil {
		t.Fatalf("decoding the packages list: %v", err)
	}
	if _, ok := body.Data["ulams/core"]; !ok {
		t.Fatalf("the packages list is missing ulams/core: %v", body.Data)
	}
}

// TestSetTimezoneForUsers ports CoreControllerTest::testSetTimezoneForUsers:
// the Current-Timezone header the authenticated client sends is stored on the
// user, so their next request runs in the timezone they last used.
func TestSetTimezoneForUsers(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	user, adminToken, _ := setupTenant(t, client, a, "Admin", "admin@a.test", []string{string(core.UserRoleAdmin)})

	for _, timezone := range []string{"Europe/Warsaw", "America/New_York"} {
		request := apiRequest(http.MethodGet, "/api/core/packages", tenancytest.HostA, adminToken, nil)
		request.Header.Set("Current-Timezone", timezone)

		client.Do(request).AssertOK()

		var stored models.User
		if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
			var err error
			stored, err = model.Query[models.User]().WhereEq("id", user.ID).First(ctx)

			return err
		}); err != nil {
			t.Fatalf("reading the user back: %v", err)
		}
		if stored.CurrentTimezone == nil || *stored.CurrentTimezone != timezone {
			t.Fatalf("current_timezone = %v, want %s", stored.CurrentTimezone, timezone)
		}
	}
}

// TestStatusResource ports BasicEnumTest::testStatus: the Status resource
// renders {"status": true} and {"status": false}, the withoutWrapping
// envelope with no data key.
func TestStatusResource(t *testing.T) {
	encoded, err := json.Marshal(core.StatusResource{Status: true})
	if err != nil {
		t.Fatalf("marshalling the resource: %v", err)
	}
	if string(encoded) != `{"status":true}` {
		t.Errorf("StatusResource{true} rendered %s, want {\"status\":true}", encoded)
	}

	encoded, err = json.Marshal(core.StatusResource{Status: false})
	if err != nil {
		t.Fatalf("marshalling the resource: %v", err)
	}
	if string(encoded) != `{"status":false}` {
		t.Errorf("StatusResource{false} rendered %s, want {\"status\":false}", encoded)
	}
}

// keep the laravel import used when the helpers change.
var _ = laravel.Options{}