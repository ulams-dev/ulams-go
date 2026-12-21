package bookmarksnotes_test

import (
	"net/http"
	"strconv"
	"testing"

	"app/tenancy/tenancytest"
	"app/tests"
)

// TestBookmarksAreInvisibleAcrossTenants is the isolation test every new
// endpoint gets: a bookmark stored on tenant a is invisible to tenant b —
// the list is empty on b and the bookmark's id answers 404 on the member
// routes there. The two tenants run on separate databases the tenancytest
// helper provisions; the handlers carry no tenancy code, the Identify
// middleware binds the database.
func TestBookmarksAreInvisibleAcrossTenants(t *testing.T) {
	client := tests.New(t)
	a, b := tenancytest.TwoTenants(t, client)

	_, tokenA, _ := setupTenant(t, client, a, "Alice", "alice@a.test")
	_, tokenB, _ := setupTenant(t, client, b, "Bob", "bob@b.test")

	created := client.Do(apiRequest(http.MethodPost, "/api/bookmarks", tenancytest.HostA, tokenA, bookmarkPayload(nil)))
	created.AssertCreated()
	bookmarkID := created.JSON[bookmarkEnvelope]().Data.ID

	// The bookmark is visible on tenant a...
	listA := client.Do(apiRequest(http.MethodGet, "/api/bookmarks", tenancytest.HostA, tokenA, nil))
	listA.AssertOK()
	listA.AssertJSONCount("data", 1)
	listA.AssertJSONPath("meta.total", 1)

	// ...and invisible on tenant b: the list is empty...
	listB := client.Do(apiRequest(http.MethodGet, "/api/bookmarks", tenancytest.HostB, tokenB, nil))
	listB.AssertOK()
	listB.AssertJSONCount("data", 0)
	listB.AssertJSONPath("meta.total", 0)

	// ...the update of the bookmark's id answers 404 there...
	missingUpdate := client.Do(apiRequest(http.MethodPatch, "/api/bookmarks/"+strconv.FormatInt(bookmarkID, 10), tenancytest.HostB, tokenB, bookmarkPayload(nil)))
	missingUpdate.AssertNotFound()

	// ...and so does the delete.
	missingDelete := client.Do(apiRequest(http.MethodDelete, "/api/bookmarks/"+strconv.FormatInt(bookmarkID, 10), tenancytest.HostB, tokenB, nil))
	missingDelete.AssertNotFound()

	// The bookmark survives on tenant a.
	stillThere := client.Do(apiRequest(http.MethodGet, "/api/bookmarks", tenancytest.HostA, tokenA, nil))
	stillThere.AssertOK()
	stillThere.AssertJSONCount("data", 1)
}

// TestAdminBookmarksAreInvisibleAcrossTenants is the isolation test for the
// four admin endpoints: a bookmark stored on tenant a through the admin
// create is invisible to tenant b — the admin list is empty on b and the
// bookmark's id answers 404 on b's update and delete there. The two tenants
// run on separate databases the tenancytest helper provisions; the handlers
// carry no tenancy code, the Identify middleware binds the database.
func TestAdminBookmarksAreInvisibleAcrossTenants(t *testing.T) {
	client := tests.New(t)
	a, b := tenancytest.TwoTenants(t, client)

	_, tokenA, _ := setupAdmin(t, client, a, "AdminA", "admina@a.test")
	_, tokenB, _ := setupAdmin(t, client, b, "AdminB", "adminb@b.test")
	student := createUserWithNames(t, client, a, "Student", "student@a.test")

	created := client.Do(apiRequest(http.MethodPost, "/api/admin/bookmarks", tenancytest.HostA, tokenA,
		bookmarkPayload(map[string]any{"user_id": student.ID})))
	created.AssertCreated()
	bookmarkID := created.JSON[bookmarkEnvelope]().Data.ID

	// The bookmark is visible on tenant a's admin list...
	listA := client.Do(apiRequest(http.MethodGet, "/api/admin/bookmarks", tenancytest.HostA, tokenA, nil))
	listA.AssertOK()
	listA.AssertJSONCount("data", 1)
	listA.AssertJSONPath("meta.total", 1)

	// ...and invisible on tenant b: the admin list is empty...
	listB := client.Do(apiRequest(http.MethodGet, "/api/admin/bookmarks", tenancytest.HostB, tokenB, nil))
	listB.AssertOK()
	listB.AssertJSONCount("data", 0)
	listB.AssertJSONPath("meta.total", 0)

	// ...the update of the bookmark's id answers 404 there...
	missingUpdate := client.Do(apiRequest(http.MethodPatch, "/api/admin/bookmarks/"+strconv.FormatInt(bookmarkID, 10), tenancytest.HostB, tokenB,
		bookmarkPayload(map[string]any{"user_id": student.ID})))
	missingUpdate.AssertNotFound()

	// ...and so does the delete.
	missingDelete := client.Do(apiRequest(http.MethodDelete, "/api/admin/bookmarks/"+strconv.FormatInt(bookmarkID, 10), tenancytest.HostB, tokenB, nil))
	missingDelete.AssertNotFound()

	// The bookmark survives on tenant a.
	stillThere := client.Do(apiRequest(http.MethodGet, "/api/admin/bookmarks", tenancytest.HostA, tokenA, nil))
	stillThere.AssertOK()
	stillThere.AssertJSONCount("data", 1)
}
