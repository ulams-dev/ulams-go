package tenancy_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/webtest"

	"app/tenancy"
)

// The platform template API's endpoints (task 101117), proved over HTTP on
// the platform host: the CRUD cycle over the TenantTemplates service, the
// invalid-template refusals, the settings that never leave the handler and
// the platform analogue of the isolation test. The helpers of
// platform_tenants_test.go (generatePlatformKeys, newPlatformClient,
// platformUser, platformGet) set the platform up; this file adds the
// request builder the write endpoints need.

// platformSend sends method to path as the given host, carrying token as a
// bearer token when it is not empty and body as a JSON request body when it
// is not nil.
func platformSend(t *testing.T, client *laraveltest.Client, method, path, host, token string, body any) *webtest.Response {
	t.Helper()

	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("encoding the request body: %v", err)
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

	return client.Do(request)
}

// countTemplates answers the number of template rows of the platform
// database.
func countTemplates(ctx context.Context, t *testing.T, client *laraveltest.Client) int {
	t.Helper()

	count, err := model.Query[tenancy.TenantTemplate]().Count(ctx)
	if err != nil {
		t.Fatalf("counting the templates: %v", err)
	}

	return count
}

// TestPlatformTemplateCrudWithoutExposingSettings walks the template
// endpoints: create answers the 201 with the template under data, a second
// store answers the 200 of the update, the list and the show read the
// template back, an unknown slug answers the 404, and the delete removes it
// — the encrypted settings never appear in any answer.
func TestPlatformTemplateCrudWithoutExposingSettings(t *testing.T) {
	keys := generatePlatformKeys(t)
	client := newPlatformClient(t, keys)

	ctx, cancel := context.WithTimeout(client.Context(), 60*time.Second)
	defer cancel()

	_, token := platformUser(ctx, t, client, keys, true)

	// Store creates the template: the 201 carries it under data, with the
	// settings' key names and not their values.
	created := platformSend(t, client, http.MethodPost, "/api/platform/templates", platformHost, token, map[string]any{
		"slug":   "policy-academy",
		"name":   "Policy academy",
		"theme":  "coffee",
		"accent": "#C2552D",
		"users":  2,
		"env":    map[string]string{"AI_DRIVER": "fake"},
	})
	created.AssertCreated()

	body := created.JSON[map[string]any]()
	if body["success"] != true {
		t.Errorf("the envelope success is %v, want true", body["success"])
	}
	if body["message"] != "Tenant template created" {
		t.Errorf("the envelope message is %v, want %q", body["message"], "Tenant template created")
	}
	data, ok := body["data"].(map[string]any)
	if !ok {
		t.Fatalf("the envelope data is %T, want an object", body["data"])
	}
	if data["slug"] != "policy-academy" {
		t.Errorf("the template slug is %v, want policy-academy", data["slug"])
	}
	if data["name"] != "Policy academy" {
		t.Errorf("the template name is %v, want %q", data["name"], "Policy academy")
	}
	if data["theme"] != "coffee" || data["accent"] != "#C2552D" {
		t.Errorf("the template lost its theme/accent: %v", data)
	}
	if data["users"] != float64(2) {
		t.Errorf("the template users is %v, want 2", data["users"])
	}
	envKeys, ok := data["env_override_keys"].([]any)
	if !ok || len(envKeys) != 1 || envKeys[0] != "AI_DRIVER" {
		t.Errorf("the template env_override_keys are %v, want [AI_DRIVER]", data["env_override_keys"])
	}
	// The settings' values never leave the handler.
	if strings.Contains(created.Body, "fake") {
		t.Errorf("the created answer carries the settings value: %s", created.Body)
	}

	// A second store changes the given fields of the template: the 200
	// carries the updated template, the fields the request left out alone.
	updated := platformSend(t, client, http.MethodPost, "/api/platform/templates", platformHost, token, map[string]any{
		"slug":  "policy-academy",
		"theme": "nightsky",
	})
	updated.AssertOK()

	body = updated.JSON[map[string]any]()
	if body["message"] != "Tenant template updated" {
		t.Errorf("the envelope message is %v, want %q", body["message"], "Tenant template updated")
	}
	data, ok = body["data"].(map[string]any)
	if !ok {
		t.Fatalf("the envelope data is %T, want an object", body["data"])
	}
	if data["theme"] != "nightsky" {
		t.Errorf("the template theme is %v, want nightsky", data["theme"])
	}
	if data["accent"] != "#C2552D" {
		t.Errorf("the update dropped the accent: %v", data)
	}

	// The list answers the whole collection under the envelope.
	list := platformGet(t, client, "/api/platform/templates", platformHost, token)
	list.AssertOK()

	body = list.JSON[map[string]any]()
	if body["message"] != "Tenant templates" {
		t.Errorf("the envelope message is %v, want %q", body["message"], "Tenant templates")
	}
	items, ok := body["data"].([]any)
	if !ok || len(items) != 1 {
		t.Fatalf("the list answers %v, want one item", body["data"])
	}

	// The show reads the template back.
	show := platformGet(t, client, "/api/platform/templates/policy-academy", platformHost, token)
	show.AssertOK()

	body = show.JSON[map[string]any]()
	if body["message"] != "Tenant template" {
		t.Errorf("the envelope message is %v, want %q", body["message"], "Tenant template")
	}
	data, ok = body["data"].(map[string]any)
	if !ok {
		t.Fatalf("the envelope data is %T, want an object", body["data"])
	}
	if data["name"] != "Policy academy" {
		t.Errorf("the template name is %v, want %q", data["name"], "Policy academy")
	}

	// An unknown slug answers the 404 the PHP find() throws.
	missing := platformGet(t, client, "/api/platform/templates/nope", platformHost, token)
	missing.AssertStatus(http.StatusNotFound)
	missing.AssertExactJSON(map[string]any{
		"success": false,
		"message": "Tenant template not found.",
	})

	// The delete removes the template; the second delete answers the 404.
	deleted := platformSend(t, client, http.MethodDelete, "/api/platform/templates/policy-academy", platformHost, token, nil)
	deleted.AssertOK()

	body = deleted.JSON[map[string]any]()
	if body["message"] != "Tenant template removed" {
		t.Errorf("the envelope message is %v, want %q", body["message"], "Tenant template removed")
	}
	data, ok = body["data"].(map[string]any)
	if !ok || data["slug"] != "policy-academy" {
		t.Errorf("the delete data is %v, want {\"slug\": \"policy-academy\"}", body["data"])
	}

	deletedAgain := platformSend(t, client, http.MethodDelete, "/api/platform/templates/policy-academy", platformHost, token, nil)
	deletedAgain.AssertStatus(http.StatusNotFound)

	if count := countTemplates(ctx, t, client); count != 0 {
		t.Errorf("the platform database holds %d templates, want 0", count)
	}
}

// TestPlatformTemplatesRefuseInvalidInput proves the PHP
// PlatformTemplateApiTest's invalid-template refusals: every invalid body
// answers the 422 and nothing is stored.
func TestPlatformTemplatesRefuseInvalidInput(t *testing.T) {
	keys := generatePlatformKeys(t)
	client := newPlatformClient(t, keys)

	ctx, cancel := context.WithTimeout(client.Context(), 60*time.Second)
	defer cancel()

	_, token := platformUser(ctx, t, client, keys, true)

	for _, body := range []map[string]any{
		{},
		{"slug": "Bad Slug"},
		{"slug": "ok-slug", "accent": "red"},
		{"slug": "ok-slug", "users": 99},
		{"slug": "ok-slug", "name": "<b>"},
		{"slug": "ok-slug", "env": map[string]string{"DB_PASSWORD": "x"}},
		{"slug": "ok-slug", "env": map[string]string{"AI_DRIVER": ""}},
		// A non-string value: PHP's closure refuses it with is_string; the
		// port's map[string]string field fails the JSON bind instead, and
		// the bind error answers the same 422 (deviations.md).
		{"slug": "ok-slug", "env": map[string]any{"AI_DRIVER": 5}},
	} {
		res := platformSend(t, client, http.MethodPost, "/api/platform/templates", platformHost, token, body)
		res.AssertStatus(http.StatusUnprocessableEntity)
	}

	if count := countTemplates(ctx, t, client); count != 0 {
		t.Errorf("the platform database holds %d templates, want 0", count)
	}
}

// TestPlatformTemplatesNeverExposeTheSettings proves the encrypted
// env_overrides column stays inside the handler: neither the settings'
// values nor the column name appear in the create, show or list answers.
func TestPlatformTemplatesNeverExposeTheSettings(t *testing.T) {
	keys := generatePlatformKeys(t)
	client := newPlatformClient(t, keys)

	ctx, cancel := context.WithTimeout(client.Context(), 60*time.Second)
	defer cancel()

	_, token := platformUser(ctx, t, client, keys, true)

	created := platformSend(t, client, http.MethodPost, "/api/platform/templates", platformHost, token, map[string]any{
		"slug": "secret-academy",
		"env":  map[string]string{"AI_DRIVER": "top-secret-value"},
	})
	created.AssertCreated()

	for _, res := range []*webtest.Response{
		created,
		platformGet(t, client, "/api/platform/templates/secret-academy", platformHost, token),
		platformGet(t, client, "/api/platform/templates", platformHost, token),
	} {
		if strings.Contains(res.Body, "top-secret-value") {
			t.Errorf("an answer carries the settings value: %s", res.Body)
		}
		if strings.Contains(res.Body, "env_overrides") {
			t.Errorf("an answer carries the env_overrides column: %s", res.Body)
		}
	}
}

// TestPlatformTemplateSlugPatternRefusals proves the route's slug
// constraint: the PHP route restricts {slug} to '[a-z][a-z0-9-]{1,38}', so
// a slug outside the pattern answers the routing 404 before the middleware
// runs, while a hyphenated slug — one the group's tenant-slug constraint
// would refuse — reaches the handler.
func TestPlatformTemplateSlugPatternRefusals(t *testing.T) {
	keys := generatePlatformKeys(t)
	client := newPlatformClient(t, keys)

	ctx, cancel := context.WithTimeout(client.Context(), 60*time.Second)
	defer cancel()

	_, token := platformUser(ctx, t, client, keys, true)

	for _, slug := range []string{"Policy", "a", "policy_academy", "policy-academy-too-long-" + strings.Repeat("x", 30)} {
		platformGet(t, client, "/api/platform/templates/"+slug, platformHost, token).
			AssertStatus(http.StatusNotFound)
		platformSend(t, client, http.MethodDelete, "/api/platform/templates/"+slug, platformHost, token, nil).
			AssertStatus(http.StatusNotFound)
	}

	// A hyphenated slug passes the constraint and reaches the handler,
	// which answers the 404 of the unknown template.
	platformGet(t, client, "/api/platform/templates/policy-academy", platformHost, token).
		AssertStatus(http.StatusNotFound).
		AssertExactJSON(map[string]any{
			"success": false,
			"message": "Tenant template not found.",
		})
}

// TestPlatformTemplateApiAnswers404OnATenantHost proves the platform
// analogue of the two-tenant isolation test: the template requests on a
// tenant host answer the EnsurePlatformApi 404 before authentication, so a
// tenant never sees the platform template API.
func TestPlatformTemplateApiAnswers404OnATenantHost(t *testing.T) {
	keys := generatePlatformKeys(t)
	client := newPlatformClient(t, keys)

	ctx, cancel := context.WithTimeout(client.Context(), 60*time.Second)
	defer cancel()

	createPlatformTenant(ctx, t, client, "acme", "acme.localhost", nil, nil)
	_, token := platformUser(ctx, t, client, keys, true)

	// The PHP test's calls list: the methods the routes actually carry. A
	// method the path has no route for answers the routing 405 in PHP and
	// in the port alike.
	for _, call := range []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/platform/templates"},
		{http.MethodPost, "/api/platform/templates"},
		{http.MethodGet, "/api/platform/templates/policy-academy"},
		{http.MethodDelete, "/api/platform/templates/policy-academy"},
	} {
		// On the tenant host the request answers the 404 even with a valid
		// platform token: EnsurePlatformApi runs before passport.Auth.
		var body any
		if call.method == http.MethodPost {
			body = map[string]any{"slug": "policy-academy"}
		}
		platformSend(t, client, call.method, call.path, "acme.localhost", token, body).
			AssertStatus(http.StatusNotFound).
			AssertExactJSON(map[string]any{
				"success": false,
				"message": "Not found.",
			})
	}
}