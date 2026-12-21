package tags_test

import (
	"net/http"
	"strconv"
	"testing"

	"app/tenancy/tenancytest"
	"app/tests"
)

// TestTagEndpointsAreInvisibleAcrossTenants is the isolation test every
// endpoint gets: a tag stored on tenant a is invisible to tenant b — the
// lists are empty on b and the tag's id answers 404 there, on the show and
// the destroy endpoint alike. The two tenants run on separate databases the
// tenancytest helper provisions; the handlers carry no tenancy code, the
// Identify middleware binds the database. (The model-level isolation test
// in models_test.go carries the shorter name.)
func TestTagEndpointsAreInvisibleAcrossTenants(t *testing.T) {
	client := tests.New(t)
	a, b := tenancytest.TwoTenants(t, client)
	t.Setenv("ULAMS_TAGS_TAG_MODEL_MAP", `{"test":"test"}`)

	_, tokenA, _ := setupTenant(t, client, a, "Alice", "alice@a.test")
	_, tokenB, _ := setupTenant(t, client, b, "Bob", "bob@b.test")

	// A tag stored on tenant a through the create endpoint.
	created := client.Do(apiRequest(http.MethodPost, "/api/admin/tags", tenancytest.HostA, tokenA, map[string]any{
		"model_type": "test",
		"model_id":   1,
		"tags":       []map[string]any{{"title": "A's tag"}},
	}))
	created.AssertOK()
	tagID := created.JSON[tagsEnvelope]().Data[0].ID

	// ... is visible on tenant a: every list carries it and the id answers.
	listA := client.Do(apiRequest(http.MethodGet, "/api/tags", tenancytest.HostA, "", nil))
	listA.AssertOK()
	listA.AssertJSONPath("data.0.title", "A's tag")

	uniqueA := client.Do(apiRequest(http.MethodGet, "/api/tags/unique", tenancytest.HostA, "", nil))
	uniqueA.AssertOK()
	uniqueA.AssertJSONPath("data.0.title", "A's tag")

	uniqueAdminA := client.Do(apiRequest(http.MethodGet, "/api/admin/tags/unique", tenancytest.HostA, tokenA, nil))
	uniqueAdminA.AssertOK()
	uniqueAdminA.AssertJSONPath("data.0.title", "A's tag")

	showA := client.Do(apiRequest(http.MethodGet, "/api/admin/tags/"+strconv.FormatInt(tagID, 10), tenancytest.HostA, tokenA, nil))
	showA.AssertOK()
	showA.AssertJSONPath("data.id", tagID)

	// ... and invisible on tenant b: every list is empty there.
	listB := client.Do(apiRequest(http.MethodGet, "/api/tags", tenancytest.HostB, "", nil))
	listB.AssertOK()
	listB.AssertJSONCount("data", 0)

	uniqueB := client.Do(apiRequest(http.MethodGet, "/api/tags/unique", tenancytest.HostB, "", nil))
	uniqueB.AssertOK()
	uniqueB.AssertJSONCount("data", 0)

	uniqueAdminB := client.Do(apiRequest(http.MethodGet, "/api/admin/tags/unique", tenancytest.HostB, tokenB, nil))
	uniqueAdminB.AssertOK()
	uniqueAdminB.AssertJSONCount("data", 0)

	// The tag's id answers 404 on b, on the show and the destroy endpoint
	// alike.
	showB := client.Do(apiRequest(http.MethodGet, "/api/admin/tags/"+strconv.FormatInt(tagID, 10), tenancytest.HostB, tokenB, nil))
	showB.AssertNotFound()

	destroyB := client.Do(apiRequest(http.MethodDelete, "/api/admin/tags", tenancytest.HostB, tokenB, map[string]any{
		"tags": []int64{tagID},
	}))
	destroyB.AssertNotFound()
	destroyB.AssertJSONPath("message", "Tag not found")

	// The tag survives on a; b never held one.
	if n := countTags(t, client, a); n != 1 {
		t.Errorf("tenant a holds %d tags, want 1", n)
	}
	if n := countTags(t, client, b); n != 0 {
		t.Errorf("tenant b holds %d tags, want 0", n)
	}
}
