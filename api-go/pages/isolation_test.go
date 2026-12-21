package pages_test

import (
	"net/http"
	"strconv"
	"testing"

	"app/tenancy/tenancytest"
	"app/tests"
)

// TestPageEndpointsAreInvisibleAcrossTenants is the isolation test every
// new endpoint gets: a page stored on tenant a is invisible to tenant b —
// the lists are empty on b and the page's id and slug answer 404 there. The
// two tenants run on separate databases the tenancytest helper provisions;
// the handlers carry no tenancy code, the Identify middleware binds the
// database.
func TestPageEndpointsAreInvisibleAcrossTenants(t *testing.T) {
	client := tests.New(t)
	a, b := tenancytest.TwoTenants(t, client)

	adminA, tokenA, _ := setupTenant(t, client, a, "Alice", "alice@a.test")
	_, tokenB, _ := setupTenant(t, client, b, "Bob", "bob@b.test")

	created := client.Do(apiRequest(http.MethodPost, "/api/admin/pages", tenancytest.HostA, tokenA, map[string]any{
		"slug":    "about-us",
		"title":   "About us",
		"content": "# About us",
	}))
	created.AssertCreated()
	pageID := created.JSON[pageEnvelope]().Data.ID
	idPath := "/api/admin/pages/" + strconv.FormatInt(pageID, 10)

	// The page is visible on tenant a: both lists carry it, the admin read
	// by id and the front read by slug answer it.
	listA := client.Do(apiRequest(http.MethodGet, "/api/admin/pages", tenancytest.HostA, tokenA, nil))
	listA.AssertOK()
	listA.AssertJSONPath("data.0.slug", "about-us")
	listA.AssertJSONPath("meta.total", 1)

	frontA := client.Do(apiRequest(http.MethodGet, "/api/pages", tenancytest.HostA, "", nil))
	frontA.AssertOK()
	frontA.AssertJSONPath("meta.total", 1)

	readA := client.Do(apiRequest(http.MethodGet, idPath, tenancytest.HostA, tokenA, nil))
	readA.AssertOK()
	readA.AssertJSONPath("data.title", "About us")

	slugA := client.Do(apiRequest(http.MethodGet, "/api/pages/about-us", tenancytest.HostA, "", nil))
	slugA.AssertOK()
	slugA.AssertJSONPath("data.id", pageID)

	// ...and invisible on tenant b: both lists are empty...
	listB := client.Do(apiRequest(http.MethodGet, "/api/admin/pages", tenancytest.HostB, tokenB, nil))
	listB.AssertOK()
	listB.AssertJSONPath("meta.total", 0)

	frontB := client.Do(apiRequest(http.MethodGet, "/api/pages", tenancytest.HostB, "", nil))
	frontB.AssertOK()
	frontB.AssertJSONPath("meta.total", 0)

	// ...the id and the slug answer 404 there...
	readB := client.Do(apiRequest(http.MethodGet, idPath, tenancytest.HostB, tokenB, nil))
	readB.AssertNotFound()

	slugB := client.Do(apiRequest(http.MethodGet, "/api/pages/about-us", tenancytest.HostB, "", nil))
	slugB.AssertNotFound()

	// ...and the update and the delete answer 404 there.
	updateB := client.Do(apiRequest(http.MethodPatch, idPath, tenancytest.HostB, tokenB, map[string]any{
		"title": "Nope",
	}))
	updateB.AssertNotFound()

	deleteB := client.Do(apiRequest(http.MethodDelete, idPath, tenancytest.HostB, tokenB, nil))
	deleteB.AssertNotFound()

	// The page on tenant a is untouched by tenant b's attempts.
	kept := client.Do(apiRequest(http.MethodGet, idPath, tenancytest.HostA, tokenA, nil))
	kept.AssertOK()
	kept.AssertJSONPath("data.title", "About us")
	kept.AssertJSONPath("data.author_id", adminA.ID)
}